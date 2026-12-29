// Package thinkpol is the thinkpol installed on this computer: what it knows of
// the live network, and the way for a new map to go out.
package thinkpol

import (
	"cmp"
	"context"
	"maps"
	"math"
	"net/netip"
	"os"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	localapiv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/localapi/v1"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/links"
)

const (
	statusEvery = 2 * time.Second
	answerTime  = 10 * time.Second
	sampleEvery = 90 * time.Second
	samplesKept = 40 // an hour of them
)

type Machines struct {
	api     localapiv1.LocalServiceClient
	folder  ports.LiveMap
	changed func()

	mu      sync.Mutex
	health  domain.Health
	sent    time.Time
	samples map[domain.Pair][]float64
	sampled time.Time

	status  *localapiv1.Status
	came    time.Time // the status
	rates   map[string]float64
	servers map[string]*localapiv1.WatchServersResponse
	told    map[domain.NodeID]domain.Telemetry
	pages   int       // that are open
	close   int       // of them, those that look at one node
	asked   time.Time // since when the nodes say it again and again
	asks    map[string]domain.JoinRequest
	self    domain.NodeID
}

// New calls changed when Health has something else to say.
func New(api localapiv1.LocalServiceClient, folder ports.LiveMap, changed func()) *Machines {
	return &Machines{
		api: api, folder: folder, changed: changed,
		health: domain.Health{Problem: "asking thinkpol"}, samples: map[domain.Pair][]float64{},
	}
}

func (m *Machines) Health(context.Context) (domain.Health, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	h := m.health // its maps are replaced and never written
	h.LetsOut = runtime.GOOS == "linux"
	return h, nil
}

func (m *Machines) Samples(_ context.Context, link domain.Pair) ([]float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]float64{}, m.samples[link]...), nil
}

// Watch counts: the next status, in two seconds at most, has the nodes asked or left alone.
// One that stops counts for a status more, as a page that turns to a Health tab comes back.
func (m *Machines) Watch(closely bool) (stop func()) {
	count := func(by int) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.pages += by; closely {
			m.close += by
		}
	}
	count(1)
	return sync.OnceFunc(func() { time.AfterFunc(statusEvery, func() { count(-1) }) })
}

// Send gives thinkpol the last map, from where it spreads by itself.
func (m *Machines) Send(ctx context.Context) error {
	env, err := os.ReadFile(m.folder.MapFile())
	if err != nil {
		return &ports.FailedError{Reason: "not sent: there is no map.bin"}
	}
	h, _ := m.Health(ctx)
	var trust []byte
	if h.Joins {
		if trust, err = m.folder.Trust(); err != nil {
			return err
		}
	}
	before := m.sentAt(time.Now()) // a first map's answer comes once thinkpol has left the space before
	if h.Joins {
		err = links.HandInFirst(ctx, m.api, trust, env)
	} else {
		_, err = links.HandIn(ctx, m.api, env)
	}
	if err != nil {
		m.sentAt(before)
		return &ports.FailedError{Reason: "not sent: " + short(err)}
	}
	return nil
}

func (m *Machines) MakeKeys(ctx context.Context) ([]byte, error) {
	public, err := links.MakeKeys(ctx, m.api)
	if err != nil {
		return nil, &ports.RefusedError{Reason: short(err)}
	}
	return public, nil
}

func (m *Machines) Sent() { m.sentAt(time.Now()) }

func (m *Machines) sentAt(at time.Time) (before time.Time) {
	m.mu.Lock()
	before, m.sent, m.health.Sent = m.sent, at, at
	m.mu.Unlock()
	m.changed()
	return before
}

func short(err error) string {
	text, _, _ := strings.Cut(err.Error(), " (")
	return text
}

// Run follows thinkpol until ctx ends.
func (m *Machines) Run(ctx context.Context) error {
	for {
		err := m.follow(ctx)
		if ctx.Err() != nil {
			return nil
		}
		m.mu.Lock()
		m.status, m.servers, m.told, m.asks, m.self, m.asked = nil, nil, nil, nil, "", time.Time{}
		if !m.health.Joins || time.Since(m.sent) > domain.SpreadTime { // or it is changing to the space
			m.health = domain.Health{Problem: short(links.Explain(err)), Sent: m.sent}
		}
		m.mu.Unlock()
		m.changed()
		select {
		case <-time.After(statusEvery):
		case <-ctx.Done():
			return nil
		}
	}
}

// question is what the answers beside the status depend on.
type question struct {
	version      uint64
	tun, servers string
	now          bool
}

// follow reads the status until that fails, and beside it asks who this computer
// is and, while a page is open, how the servers are, anew when the question is another.
func (m *Machines) follow(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stream, err := m.api.WatchStatus(ctx, &localapiv1.WatchStatusRequest{Interval: durationpb.New(statusEvery)})
	if err != nil {
		return err
	}
	var asked question
	stop, ended := func() {}, make(chan struct{})
	close(ended)
	defer func() { stop(); <-ended }()
	for {
		r, err := stream.Recv()
		if err != nil {
			return err
		}
		st, live := r.GetStatus(), m.folder.Live()
		m.mu.Lock()
		servers := reachable(st, live, m.self)
		var ask []string
		if m.pages > 0 {
			ask = servers
		}
		closely := len(ask) > 0 && (m.close > 0 || m.health.Suspicious(live.Servers))
		m.mu.Unlock()
		now := question{st.GetMapVersion(), st.GetDataPlane().GetInterface(), strings.Join(ask, " "), closely}
		again := now != asked
		select {
		case <-ended: // it failed, or nothing was asked yet
			again = true
		default:
		}
		if again {
			stop()
			<-ended // before what it learned is forgotten
		}
		m.mu.Lock()
		if now.tun != asked.tun {
			m.self, m.servers, m.told, m.asks = "", nil, nil, nil
		}
		maps.DeleteFunc(m.servers, func(id string, _ *localapiv1.WatchServersResponse) bool { return !slices.Contains(servers, id) })
		// After a sleep it takes the nodes a while to answer again.
		if slept := wall().Sub(m.came).Abs() > 5*statusEvery; !closely {
			m.asked = time.Time{}
		} else if !asked.now || slept || now.tun != asked.tun {
			m.asked = wall()
		}
		m.took(st)
		m.show(live)
		if !again {
			continue
		}
		asked, ended = now, make(chan struct{})
		asking, enough := context.WithCancel(ctx)
		stop = enough
		go func() {
			defer close(ended)
			m.ask(asking, now, ask)
		}()
	}
}

// reachable are the space's nodes that tell and that this computer has a path to, itself among
// them: about another one thinkpol answers nothing at all.
func reachable(st *localapiv1.Status, live ports.Live, self domain.NodeID) []string {
	var ids []string
	if slices.Contains(live.Telling, self) {
		ids = append(ids, string(self))
	}
	for _, p := range st.GetDataPlane().GetPeers() {
		if slices.Contains(live.Telling, domain.NodeID(p.GetNodeId())) && !slices.Contains(ids, p.GetNodeId()) {
			ids = append(ids, p.GetNodeId())
		}
	}
	slices.Sort(ids)
	return ids
}

func (m *Machines) ask(ctx context.Context, q question, servers []string) {
	if q.tun != "" && m.whoAmI(ctx) != nil {
		return
	}
	if len(servers) == 0 {
		<-ctx.Done()
		return
	}
	stream, err := m.api.WatchServers(ctx, &localapiv1.WatchServersRequest{Servers: servers, Now: q.now})
	var asking map[string][]byte
	for err == nil {
		var r *localapiv1.WatchServersResponse
		if r, err = stream.Recv(); err != nil {
			return
		}
		id, came := domain.NodeID(r.GetServer()), wall()
		records, locked, err := m.folder.Records(id, r.GetRecords())
		made, madeLocked, madeErr := m.folder.Records(id, [][]byte{r.GetNow()})
		m.mu.Lock()
		if m.servers == nil {
			m.servers, m.told = map[string]*localapiv1.WatchServersResponse{}, map[domain.NodeID]domain.Telemetry{}
		}
		m.servers[r.GetServer()] = r
		if err == nil && madeErr == nil { // or it is the folder's trouble, not the node's
			var latest *domain.Record
			if len(made) > 0 {
				latest = &made[0]
			}
			told := m.told[id].With(records, latest, came)
			if madeLocked || locked && latest == nil {
				told = told.Locked()
			}
			m.told[id] = told
		}
		sealed := map[string][]byte{}
		for _, r := range m.servers {
			for _, w := range r.GetWaiting() {
				sealed[w.GetPlace()] = w.GetSealed()
			}
		}
		if !reflect.DeepEqual(sealed, asking) { // a code takes a second to make
			m.mu.Unlock()
			asks, err := m.folder.Requests(sealed)
			if m.mu.Lock(); err == nil {
				m.asks, asking = asks, sealed
			}
		}
		m.show(m.folder.Live())
	}
}

// whoAmI finds this computer in the map by its overlay addresses.
func (m *Machines) whoAmI(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	r, err := m.api.Diagnose(ctx, &localapiv1.DiagnoseRequest{})
	if err != nil {
		return err
	}
	live := m.folder.Live()
	for _, text := range r.GetDiagnostics().GetTun().GetAddresses() {
		if at, err := netip.ParsePrefix(text); err == nil && live.Nodes[at.Addr()] != "" {
			m.mu.Lock()
			m.self = live.Nodes[at.Addr()]
			m.show(live)
			return nil
		}
	}
	return nil
}

// took counts what went over each link since the status before, and samples them.
func (m *Machines) took(st *localapiv1.Status) {
	m.rates = map[string]float64{}
	now := wall()
	bytes := func(st *localapiv1.Status, id string) (sum uint64) {
		for _, n := range st.GetDataPlane().GetNeighbors() {
			for _, l := range n.GetLinks() {
				if n.GetNodeId() == id {
					sum += l.GetBytesIn() + l.GetBytesOut()
				}
			}
		}
		return sum
	}
	for _, n := range st.GetDataPlane().GetNeighbors() {
		before, after := bytes(m.status, n.GetNodeId()), bytes(st, n.GetNodeId())
		if before > 0 && after > before { // a connection that ended took its count along
			mbits := float64(after-before) * 8 / 1e6 / now.Sub(m.came).Seconds()
			m.rates[n.GetNodeId()] = math.Round(mbits*10) / 10
		}
	}
	m.status, m.came = st, now
}

// show makes what Health says from all that is known, and unlocks.
func (m *Machines) show(live ports.Live) {
	h := domain.Health{Newer: m.status.GetSpaceId() == live.Space && m.status.GetMapVersion() > live.Version, Self: m.self, Problem: problem(m.status, live), Requests: m.asks, Sent: m.sent}
	runs := live.Space != "" && m.status.GetSpaceId() == live.Space
	if h.Joins = h.Problem == "" && !runs; h.Joins { // its addresses are another space's
		h.Self = ""
	}
	for _, r := range m.status.GetHealth().GetRejected() {
		if r.GetReason() == "switch_not_allowed" {
			h.Refuses = h.Refuses.With(domain.Switch(r.GetItem()), true)
		}
	}
	if runs && h.Refuses != (domain.Switches{}) && m.self != "" {
		h.Allow = allow(runtime.GOOS, h.Refuses.Names())
	}
	if runs && h.Problem == "" {
		h.Builds, h.Links = map[domain.NodeID]uint64{}, map[domain.Pair]domain.LinkHealth{}
		for id, r := range m.servers {
			h.Builds[domain.NodeID(id)] = r.GetMapVersion()
		}
		h.Asked, h.Telemetry = m.asked, maps.Clone(m.told)
		if m.self != "" {
			h.Builds[m.self] = m.status.GetMapVersion()
			m.links(h.Links)
			if h.Telemetry == nil {
				h.Telemetry = map[domain.NodeID]domain.Telemetry{}
			}
			h.Telemetry[m.self] = m.own(h.Telemetry[m.self], h.Links)
		}
	}
	// A map on its way is shown for a time, and what the nodes said gets old.
	other := !reflect.DeepEqual(h, m.health) || time.Since(m.sent) < domain.SpreadTime+2*statusEvery || !m.asked.IsZero()
	m.health = h
	m.mu.Unlock()
	if other {
		m.changed()
	}
}

// wall is the time that goes on while this computer sleeps.
func wall() time.Time { return time.Now().Round(0) }

// own is this computer's word, which is in the status, with the figures while they are looked at.
func (m *Machines) own(t domain.Telemetry, links map[domain.Pair]domain.LinkHealth) domain.Telemetry {
	now := domain.Record{Links: map[domain.NodeID]domain.LinkRecord{}, Problems: m.status.GetHealth().GetProblems()}
	for _, n := range m.status.GetDataPlane().GetNeighbors() {
		id := domain.NodeID(n.GetNodeId())
		l := links[domain.Between(m.self, id)]
		r := domain.LinkRecord{State: domain.LinkUp, Since: l.Since, Transport: l.Transport, Failure: n.GetLastFailure()}
		if !m.asked.IsZero() {
			r.Delay, r.Speed = n.GetRtt().AsDuration(), l.Traffic
		}
		switch n.GetState() {
		case localapiv1.NeighborState_NEIGHBOR_STATE_SUSPENDED:
			r.State = domain.LinkSuspended
		case localapiv1.NeighborState_NEIGHBOR_STATE_DOWN:
			r.State = domain.LinkDown
		case localapiv1.NeighborState_NEIGHBOR_STATE_NEVER_USED, localapiv1.NeighborState_NEIGHBOR_STATE_CONNECTING:
			continue // a record has no words for them
		}
		now.Links[id] = r
	}
	if !m.asked.IsZero() {
		now.At = m.came
	}
	t.Heard, t.Unreadable, t.Latest, t.Ahead = now.At, false, &now, new(time.Duration)
	return t
}

// allow is for config.json, which thinkpol reads when it starts. The plus keeps what this
// computer's other spaces need.
func allow(goos string, switches []domain.Switch) string {
	names := make([]string, len(switches))
	for i, name := range switches {
		names[i] = string(name)
	}
	command := "tpol config allow +" + strings.Join(names, ",")
	switch goos {
	case "windows": // in either of its terminals
		return `powershell -Command "` + command + `; Restart-Service thinkpol"`
	case "darwin":
		return "sudo " + command + " && sudo launchctl kickstart -k system/org.thinkpol.agent"
	}
	return "sudo " + command + " && sudo systemctl restart thinkpol"
}

func problem(st *localapiv1.Status, live ports.Live) string {
	switch {
	case st.GetIsolation() != "":
		return "thinkpol here runs closed off"
	case live.Space == "" || st.GetSpaceId() != live.Space:
		if slices.ContainsFunc(st.GetSpaces(), func(s *localapiv1.Space) bool { return s.GetId() == live.Space }) {
			return "thinkpol here doesn't run this space: switch to " + cmp.Or(live.Name, live.Space)
		}
		return "" // it takes a first map
	case st.GetRemoved():
		return "this computer isn't in the space"
	case st.GetDataPlane() == nil:
		return "this computer isn't connected"
	}
	return ""
}

func (m *Machines) links(all map[domain.Pair]domain.LinkHealth) {
	now := time.Now()
	sample := now.Sub(m.sampled) >= sampleEvery
	if sample {
		m.sampled = now
	}
	for _, n := range m.status.GetDataPlane().GetNeighbors() {
		pair := domain.Between(m.self, domain.NodeID(n.GetNodeId()))
		l := domain.LinkHealth{Up: n.GetState() != localapiv1.NeighborState_NEIGHBOR_STATE_DOWN, Traffic: m.rates[n.GetNodeId()]}
		if since := cmp.Or(n.GetUpSince(), n.GetDownSince()); since != nil {
			l.Since = since.AsTime()
		}
		for _, t := range n.GetLinks() {
			if t.GetActive() {
				l.Transport = t.GetTransport()
			}
		}
		all[pair] = l
		if sample {
			delay := 0.0
			if n.GetState() == localapiv1.NeighborState_NEIGHBOR_STATE_UP {
				delay = float64(n.GetRtt().AsDuration().Microseconds()) / 1000
			}
			kept := append(m.samples[pair], delay)
			m.samples[pair] = kept[max(0, len(kept)-samplesKept):]
		}
	}
}
