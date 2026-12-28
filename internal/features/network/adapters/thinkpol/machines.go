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
	codes   map[string]string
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
	return m.health, nil // its maps are replaced and never written
}

func (m *Machines) Samples(_ context.Context, link domain.Pair) ([]float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]float64{}, m.samples[link]...), nil
}

// Send gives thinkpol the last map, from where it spreads by itself.
func (m *Machines) Send(ctx context.Context) error {
	env, err := os.ReadFile(m.folder.MapFile())
	if err != nil {
		return &ports.FailedError{Reason: "not sent: there is no map.bin"}
	}
	if h, _ := m.Health(ctx); h.Joins {
		var trust []byte
		if trust, err = m.folder.Trust(); err != nil {
			return err
		}
		err = links.HandInFirst(ctx, m.api, trust, env)
	} else {
		_, err = links.HandIn(ctx, m.api, env)
	}
	if err != nil {
		return &ports.FailedError{Reason: "not sent: " + short(err)}
	}
	m.Sent()
	return nil
}

func (m *Machines) MakeKeys(ctx context.Context) ([]byte, error) {
	public, err := links.MakeKeys(ctx, m.api)
	if err != nil {
		return nil, &ports.RefusedError{Reason: short(err)}
	}
	return public, nil
}

func (m *Machines) Sent() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.sent = time.Now()
	m.health.Sent = m.sent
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
		m.status, m.servers, m.codes, m.self = nil, nil, nil, ""
		m.health = domain.Health{Problem: short(links.Explain(err)), Sent: m.sent}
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
}

// follow reads the status until that fails, and beside it asks who this computer
// is and how the servers are, anew when the question is another.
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
		m.mu.Unlock()
		now := question{st.GetMapVersion(), st.GetDataPlane().GetInterface(), strings.Join(servers, " ")}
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
			m.self, m.servers, m.codes = "", nil, nil
		}
		maps.DeleteFunc(m.servers, func(id string, _ *localapiv1.WatchServersResponse) bool { return !slices.Contains(servers, id) })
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
			m.ask(asking, now, servers)
		}()
	}
}

// reachable are the space's servers that this computer has a path to, itself among
// them: about another one thinkpol answers nothing at all.
func reachable(st *localapiv1.Status, live ports.Live, self domain.NodeID) []string {
	var ids []string
	if slices.Contains(live.Servers, self) {
		ids = append(ids, string(self))
	}
	for _, p := range st.GetDataPlane().GetPeers() {
		if slices.Contains(live.Servers, domain.NodeID(p.GetNodeId())) && !slices.Contains(ids, p.GetNodeId()) {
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
	stream, err := m.api.WatchServers(ctx, &localapiv1.WatchServersRequest{Servers: servers})
	var asking map[string][]byte
	for err == nil {
		var r *localapiv1.WatchServersResponse
		if r, err = stream.Recv(); err != nil {
			return
		}
		m.mu.Lock()
		if m.servers == nil {
			m.servers = map[string]*localapiv1.WatchServersResponse{}
		}
		m.servers[r.GetServer()] = r
		sealed := map[string][]byte{}
		for _, r := range m.servers {
			for _, w := range r.GetWaiting() {
				sealed[w.GetPlace()] = w.GetSealed()
			}
		}
		if !reflect.DeepEqual(sealed, asking) { // a code takes a second to make
			m.mu.Unlock()
			codes, err := m.folder.Codes(sealed)
			if m.mu.Lock(); err == nil {
				m.codes, asking = codes, sealed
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
	now := time.Now()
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
	h := domain.Health{Newer: m.status.GetSpaceId() == live.Space && m.status.GetMapVersion() > live.Version, Self: m.self, Problem: problem(m.status, live), Codes: m.codes, Sent: m.sent}
	runs := live.Space != "" && m.status.GetSpaceId() == live.Space
	if h.Joins = h.Problem == "" && !runs; h.Joins { // its addresses are another space's
		h.Self = ""
	}
	for _, r := range m.status.GetHealth().GetRejected() {
		if r.GetReason() == "switch_not_allowed" {
			h.Refuses = h.Refuses.With(domain.Switch(r.GetItem()), true)
		}
	}
	if runs && h.Refuses != (domain.Switches{}) && live.Asks[m.self] != (domain.Switches{}) {
		h.Allow = allow(runtime.GOOS, live.Asks[m.self].Names())
	}
	if runs && h.Problem == "" {
		h.Builds, h.Links = map[domain.NodeID]uint64{}, map[domain.Pair]domain.LinkHealth{}
		for id, r := range m.servers {
			h.Builds[domain.NodeID(id)] = r.GetMapVersion()
		}
		if m.self != "" {
			h.Builds[m.self] = m.status.GetMapVersion()
			m.links(h.Links)
		}
	}
	// A map on its way is shown for a time.
	other := !reflect.DeepEqual(h, m.health) || time.Since(m.sent) < domain.SpreadTime+2*statusEvery
	m.health = h
	m.mu.Unlock()
	if other {
		m.changed()
	}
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
	case "windows": // in a PowerShell that runs as administrator
		return command + "; Restart-Service thinkpol"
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
		return "thinkpol is off on this computer"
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
		l := domain.LinkHealth{Up: n.GetUp() || n.GetSuspended(), Traffic: m.rates[n.GetNodeId()]}
		was, known := m.health.Links[pair]
		switch {
		case n.GetUp():
			l.Since = n.GetUpSince().AsTime()
		case known && was.Up:
			l.Since = now
		case known:
			l.Since = was.Since
		}
		for _, t := range n.GetLinks() {
			if t.GetActive() {
				l.Transport = t.GetTransport()
			}
		}
		all[pair] = l
		if sample {
			delay := 0.0
			if n.GetUp() {
				delay = float64(n.GetRtt().AsDuration().Microseconds()) / 1000
			}
			kept := append(m.samples[pair], delay)
			m.samples[pair] = kept[max(0, len(kept)-samplesKept):]
		}
	}
}
