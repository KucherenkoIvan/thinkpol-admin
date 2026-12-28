package example

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/grpckit"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/durationpb"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/KucherenkoIvan/thinkpol-vpn/join"
	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
	localapiv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/localapi/v1"
	"github.com/KucherenkoIvan/thinkpol-vpn/telemetry"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
)

// Thinkpol answers on laptop as the installed one does. The servers take a map
// as soon as it has one, unless they are down.
type Thinkpol struct {
	localapiv1.UnimplementedLocalServiceServer
	dir   string
	began time.Time

	mu      sync.Mutex
	trust   netmap.Trust // of no space: it is in none yet
	me      keyfile.NodeKeys
	changed chan struct{} // closed on a change
	header  uint64
	own     netmap.Section
	env     []byte
	has     map[string]uint64    // the servers' map versions, by id
	down    map[string]time.Time // servers, by id: laptop has no way to them
	cut     map[string]time.Time // links, by both ends' ids
	problem map[string]string    // servers', by id
	records map[string][]telemetry.Record
	waiting map[string]map[string][]byte
	off     bool
	refuses bool
	other   bool // it runs another space
	closed  bool // its config.json allows no ingress and no relay
	Handed  int  // maps
}

type refusal struct {
	ddd.DomainError
	code string
}

func (r *refusal) Error() string { return r.code }

// Listen serves the local API of the machine whose folder dir is. Without a space there it
// is in none.
func Listen(dir, socket string) (*Thinkpol, *grpc.Server, error) {
	t := &Thinkpol{
		dir: dir, began: time.Now(), changed: make(chan struct{}),
		has: map[string]uint64{}, down: map[string]time.Time{}, cut: map[string]time.Time{}, problem: map[string]string{}, records: map[string][]telemetry.Record{}, waiting: map[string]map[string][]byte{},
	}
	keys := filepath.Join(dir, "keys")
	if _, err := os.Stat(keys); err == nil {
		env, err := os.ReadFile(filepath.Join(dir, "map.bin"))
		if err == nil {
			t.trust, err = devmap.ReadTrust(filepath.Join(keys, devmap.TrustFile))
		}
		if err == nil {
			t.me, err = devmap.ReadNodeKey(filepath.Join(keys, keyfile.NodeKeyFile("laptop")))
		}
		if err == nil {
			_, err = t.HandInMap(context.Background(), &localapiv1.HandInMapRequest{Map: env})
		}
		if err != nil {
			return nil, nil, err
		}
	}
	lis, err := ListenAt(socket)
	if err != nil {
		return nil, nil, err
	}
	srv := grpckit.NewServer()
	localapiv1.RegisterLocalServiceServer(srv, t)
	go func() { _ = srv.Serve(lis) }()
	return t, srv, nil
}

func (t *Thinkpol) change(f func()) {
	t.mu.Lock()
	defer t.mu.Unlock()
	f()
	for _, l := range t.own.Links {
		if id := l.Peer.String(); t.down[id].IsZero() {
			t.has[id] = t.header
		}
	}
	t.record()
	close(t.changed)
	t.changed = make(chan struct{})
}

// Section is what the last map says to a node.
func (t *Thinkpol) Section(name string) (netmap.Section, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.open(t.env, name)
}

func (t *Thinkpol) open(env []byte, name string) (netmap.Section, error) {
	m, err := netmap.Verify(env, t.trust)
	if err != nil {
		return netmap.Section{}, err
	}
	if name == "" {
		return m.Open(t.me.Map)
	}
	k, err := devmap.ReadNodeKey(filepath.Join(t.dir, "keys", keyfile.NodeKeyFile(name)))
	if err != nil {
		return netmap.Section{}, err
	}
	return m.Open(k.Map)
}

func (t *Thinkpol) id(name string) string {
	k, err := devmap.ReadNodeKey(filepath.Join(t.dir, "keys", keyfile.NodeKeyFile(name)))
	if err != nil {
		return ""
	}
	return k.ID.String()
}

// Down cuts laptop's connection to a server, and Up ends that for all.
func (t *Thinkpol) Down(server string) { t.change(func() { t.down[t.id(server)] = time.Now() }) }
func (t *Thinkpol) Up() {
	t.change(func() {
		t.down, t.off = map[string]time.Time{}, false
		clear(t.cut)
		clear(t.problem)
	})
}

// Cut ends the link between two nodes, and Stop all links of a server: nobody hears it.
func (t *Thinkpol) Cut(a, b string) {
	t.change(func() { t.cut[pair(t.id(a), t.id(b))] = time.Now() })
}

func (t *Thinkpol) Stop(server string) {
	t.change(func() {
		id := t.id(server)
		t.down[id] = time.Now()
		s, _ := t.open(t.env, server)
		for _, other := range neighbors(s) {
			t.cut[pair(id, other.String())] = time.Now()
		}
	})
}

// Ails has a server tell a problem, and none with an empty one.
func (t *Thinkpol) Ails(server, problem string) {
	t.change(func() { t.problem[t.id(server)] = problem })
}

func pair(a, b string) string { return min(a, b) + "~" + max(a, b) }

func neighbors(s netmap.Section) (all []netmap.NodeID) {
	for _, l := range s.Links {
		all = append(all, l.Peer)
	}
	for _, l := range s.Inbound {
		if !slices.Contains(all, l.Peer) {
			all = append(all, l.Peer)
		}
	}
	return all
}

// record has the servers keep what changed, as the installed ones do some seconds later.
func (t *Thinkpol) record() {
	for _, name := range []string{"relay-home", "relay"} {
		r, _, ok := t.telemetry(name, false)
		if !ok {
			continue
		}
		id := r.Node.String()
		kept := t.records[id]
		if n := len(kept); n == 0 || !slices.Equal(kept[n-1].Links, r.Links) || !slices.Equal(kept[n-1].Problems, r.Problems) {
			t.records[id] = append(kept, r)
		}
	}
}

func (t *Thinkpol) telemetry(server string, figures bool) (r telemetry.Record, app netmap.NodePublicKey, ok bool) {
	s, err := t.open(t.env, server)
	if err != nil || s.TelemetryKey.IsZero() {
		return r, app, false
	}
	r = telemetry.Record{Node: s.Node.ID, At: time.Now()}
	if problem := t.problem[r.Node.String()]; problem != "" {
		r.Problems = []string{problem}
	}
	for i, id := range neighbors(s) {
		l := telemetry.Link{Neighbor: id, State: telemetry.Up, Since: t.began, Transport: "udp"}
		if at, cut := t.cut[pair(r.Node.String(), id.String())]; cut {
			l = telemetry.Link{Neighbor: id, State: telemetry.Down, Since: at, LastFailure: "no_answer"}
		} else if figures {
			sent := uint64(time.Since(t.began).Seconds() * 400_000 * float64(i+1)) //nolint:gosec // never negative
			l.Figures = &telemetry.Figures{RoundTrip: time.Duration(12*(i+1)) * time.Millisecond, BytesOut: sent}
		}
		r.Links = append(r.Links, l)
	}
	return r, s.TelemetryKey, true
}

// Off is what the owner of this machine does with one press.
func (t *Thinkpol) Off() { t.change(func() { t.off = true }) }

// Ask has a new machine open a link; both screens show the join code.
func (t *Thinkpol) Ask(text string) (code string, err error) {
	link, err := join.ParseLink(strings.TrimSpace(text))
	if err != nil {
		return "", err
	}
	k := keyfile.NewNodeKeys()
	sealed, err := join.Request{WireGuardKey: k.WireGuard.Public(), MapKey: k.Map.Public(), Host: "tablet", System: "Android 17", Version: "0.5.0", LAN: true, Tunnel: true}.Seal(link.Admin)
	if err != nil {
		return "", err
	}
	for _, server := range []string{"relay-home", "relay", ""} { // the last is this computer
		s, err := t.Section(server)
		if err != nil {
			continue
		}
		for _, p := range s.Places {
			if string(p.Credential) == string(link.Server.Credential) {
				t.change(func() { t.waiting[s.Node.ID.String()] = map[string][]byte{p.Node.String(): sealed} })
				return join.Code(link.Space, link.Server.Credential, k.WireGuard.Public(), k.Map.Public()), nil
			}
		}
	}
	return "", errors.New("no server has a place for it")
}

func (t *Thinkpol) inSpace() bool { return t.trust.SigningKey != nil }

func (t *Thinkpol) MakeKeys(context.Context, *localapiv1.MakeKeysRequest) (*localapiv1.MakeKeysResponse, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.me.ID.IsZero() {
		t.me = keyfile.NewNodeKeys()
	}
	public := keyfile.NodePublic().Text("Id and public keys", map[keyfile.Field]string{
		keyfile.NodeID(): t.me.ID.String(), keyfile.MapPublicKey(): t.me.Map.Public().String(), keyfile.WireGuardPublicKey(): t.me.WireGuard.Public().String(),
	})
	return &localapiv1.MakeKeysResponse{NodePublic: public}, nil
}

// Refuse has it take no map.
func (t *Thinkpol) Refuse(maps bool) { t.change(func() { t.refuses = maps }) }

// Allow is what its owner does with tpol config allow; a new one allows nothing.
func (t *Thinkpol) Allow(ingress bool) { t.change(func() { t.closed = !ingress }) }

// Forget is what a new installation of thinkpol is like.
func (t *Thinkpol) Forget() {
	t.change(func() { t.trust, t.me, t.header, t.own = netmap.Trust{}, keyfile.NodeKeys{}, 0, netmap.Section{} })
}

// Elsewhere has it run another space, and its member can go back.
func (t *Thinkpol) Elsewhere(runs bool) { t.change(func() { t.other = runs }) }

func (t *Thinkpol) HandInFirstMap(ctx context.Context, req *localapiv1.HandInFirstMapRequest) (*localapiv1.HandInFirstMapResponse, error) {
	dir, err := os.MkdirTemp("", "tp")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	file := filepath.Join(dir, devmap.TrustFile)
	if err := os.WriteFile(file, req.GetSpacePublic(), 0o600); err != nil {
		return nil, err
	}
	trust, err := devmap.ReadTrust(file)
	t.mu.Lock()
	switch in := t.inSpace(); {
	case in && trust.SpaceID == t.trust.SpaceID:
		t.mu.Unlock()
		return nil, &refusal{code: "already_in_space"}
	case err != nil, t.refuses:
		t.mu.Unlock()
		return nil, &refusal{code: "map_refused"}
	}
	t.trust, t.other = trust, false
	t.mu.Unlock()
	resp, err := t.HandInMap(ctx, &localapiv1.HandInMapRequest{Map: req.GetMap()})
	if err != nil {
		t.change(func() { t.trust = netmap.Trust{} })
		return nil, err
	}
	return &localapiv1.HandInFirstMapResponse{Version: resp.GetVersion()}, nil
}

func (t *Thinkpol) HandInMap(_ context.Context, req *localapiv1.HandInMapRequest) (*localapiv1.HandInMapResponse, error) {
	m, err := netmap.Verify(req.GetMap(), t.trust)
	if err != nil {
		return nil, &refusal{code: "map_refused"}
	}
	own, err := t.open(req.GetMap(), "")
	version := m.Header().Version
	if err != nil {
		return nil, &refusal{code: "map_refused"}
	}
	if t.mu.Lock(); t.other {
		t.mu.Unlock()
		return nil, &refusal{code: "space_not_active"}
	} else if version < t.header {
		t.mu.Unlock()
		return nil, &refusal{code: "map_not_newer"}
	}
	t.env, t.Handed = req.GetMap(), t.Handed+1
	first := t.header == 0
	t.mu.Unlock()
	take := func() { t.change(func() { t.header, t.own = version, own }) }
	if first {
		take()
	} else { // the installed one looks for it every few seconds
		time.AfterFunc(100*time.Millisecond, take)
	}
	return &localapiv1.HandInMapResponse{Version: version}, nil
}

func (t *Thinkpol) status() *localapiv1.Status {
	st := &localapiv1.Status{Mode: localapiv1.Mode_MODE_TUNNEL}
	if t.inSpace() {
		st.Spaces = append(st.Spaces, &localapiv1.Space{Id: t.trust.SpaceID.String(), Active: !t.other})
	}
	if t.other {
		st.SpaceId, st.MapVersion = strings.Repeat("0", 31)+"1", 7
		st.Spaces = append(st.Spaces, &localapiv1.Space{Id: st.SpaceId, Name: "work", Active: true})
	}
	if t.other || !t.inSpace() {
		return st
	}
	st.SpaceId, st.MapVersion = t.trust.SpaceID.String(), t.header
	if t.off {
		return st
	}
	st.Health = &localapiv1.Health{}
	for name, on := range map[string]bool{"ingress": t.own.Node.Ingress, "relay": t.own.Node.Relay} {
		if on && t.closed {
			st.Health.Rejected = append(st.Health.Rejected, &localapiv1.Skip{Item: name, Reason: "switch_not_allowed"})
		}
	}
	st.DataPlane = &localapiv1.DataPlane{Interface: "tun0"}
	for _, p := range t.own.Peers {
		st.DataPlane.Peers = append(st.DataPlane.Peers, &localapiv1.Peer{NodeId: p.ID.String()})
	}
	for i, l := range t.own.Links {
		n := &localapiv1.Neighbor{NodeId: l.Peer.String()}
		if l.Suspend != nil && *l.Suspend { // nobody uses this computer
			n.State = localapiv1.NeighborState_NEIGHBOR_STATE_SUSPENDED
			if i > 0 {
				n.State = localapiv1.NeighborState_NEIGHBOR_STATE_NEVER_USED
			}
		} else if at := t.down[n.NodeId]; !at.IsZero() {
			n.State, n.DownSince = localapiv1.NeighborState_NEIGHBOR_STATE_DOWN, timestamppb.New(at)
		} else {
			n.State, n.UpSince, n.Rtt = localapiv1.NeighborState_NEIGHBOR_STATE_UP, timestamppb.New(t.began), durationpb.New(time.Duration(20*(i+1))*time.Millisecond)
			sent := uint64(time.Since(t.began).Seconds() * 400_000) //nolint:gosec // never negative
			n.Links = []*localapiv1.Link{{Transport: l.Endpoints[0].Transport, Active: true, Up: true, BytesOut: sent}}
		}
		st.DataPlane.Neighbors = append(st.DataPlane.Neighbors, n)
	}
	return st
}

func (t *Thinkpol) GetStatus(context.Context, *localapiv1.GetStatusRequest) (*localapiv1.GetStatusResponse, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return &localapiv1.GetStatusResponse{Status: t.status()}, nil
}

func (t *Thinkpol) WatchStatus(req *localapiv1.WatchStatusRequest, stream localapiv1.LocalService_WatchStatusServer) error {
	for {
		t.mu.Lock()
		st, changed := t.status(), t.changed
		t.mu.Unlock()
		if err := stream.Send(&localapiv1.WatchStatusResponse{Status: st}); err != nil {
			return err
		}
		select {
		case <-changed: // the installed one waits for its interval
		case <-time.After(max(req.GetInterval().AsDuration(), time.Second)):
		case <-stream.Context().Done():
			return nil
		}
	}
}

func (t *Thinkpol) Diagnose(context.Context, *localapiv1.DiagnoseRequest) (*localapiv1.DiagnoseResponse, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	at := netip.PrefixFrom(t.own.Node.IPv4, t.own.Node.IPv4Network.Bits()).String()
	return &localapiv1.DiagnoseResponse{Diagnostics: &localapiv1.Diagnostics{Tun: &localapiv1.DiagInterface{Name: "tun0", Addresses: []string{at}}}}, nil
}

func (t *Thinkpol) WatchServers(req *localapiv1.WatchServersRequest, stream localapiv1.LocalService_WatchServersServer) error {
	told := map[string]int{} // records
	for {
		t.mu.Lock()
		changed := t.changed
		var answers []*localapiv1.WatchServersResponse
		for _, id := range req.GetServers() {
			if id != t.own.Node.ID.String() && !slices.ContainsFunc(t.own.Peers, func(p netmap.Peer) bool { return p.ID.String() == id }) {
				t.mu.Unlock()
				return &refusal{code: "unknown_node"}
			}
			if !t.down[id].IsZero() || t.off { // it says nothing
				continue
			}
			r := &localapiv1.WatchServersResponse{Server: id, MapVersion: t.has[id]}
			for place, sealed := range t.waiting[id] {
				r.Waiting = append(r.Waiting, &localapiv1.WaitingJoinRequest{Place: place, Sealed: sealed})
			}
			for _, name := range []string{"relay-home", "relay"} {
				now, app, ok := t.telemetry(name, true)
				if !ok || now.Node.String() != id {
					continue
				}
				for _, kept := range t.records[id][told[id]:] {
					sealed, _ := kept.Seal(app)
					r.Records = append(r.Records, sealed)
				}
				if told[id] = len(t.records[id]); req.GetNow() {
					r.Now, _ = now.Seal(app)
				}
			}
			answers = append(answers, r)
		}
		t.mu.Unlock()
		for _, r := range answers {
			if err := stream.Send(r); err != nil {
				return err
			}
		}
		var again <-chan time.Time
		if req.GetNow() {
			again = time.After(10 * time.Second)
		}
		select {
		case <-changed:
		case <-again:
		case <-stream.Context().Done():
			return nil
		}
	}
}
