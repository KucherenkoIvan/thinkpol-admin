package main

import (
	"context"
	"crypto/ecdh"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	"github.com/KucherenkoIvan/go-kernel/grpckit"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/KucherenkoIvan/thinkpol-vpn/join"
	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/linksettings"
	"github.com/KucherenkoIvan/thinkpol-vpn/lists"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
	localapiv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/localapi/v1"
	transportv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/transport/v1"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/example"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/links"
)

const linkSpec = `# my space
space: {name: home}
lists:
  - {name: ru, file: ru.geoip}
nodes:
  - name: server-1   # the way in
    lan: false
    tunnel: false
    endpoints: ["udp://${ADDR}:4500", "reality://${ADDR}:443"]
    reality: {target: 192.0.2.80:443, server_names: [www.example.net]}
    ingress: true
    relay: true
  - {name: server-2, lan: false, tunnel: false, endpoints: ["udp://198.51.100.2:4500"], ingress: true, relay: true}
  - {name: server-3, lan: false, tunnel: false, endpoints: ["udp://203.0.113.3:4500"], egress: true}
  - {name: laptop, lists: [ru]}
  - {name: phone, lists: [ru]}
  - name: tablet
    lists: [ru]

# who reaches whom
paths:
  - [laptop, server-1]
  - [laptop, server-2]
  - [phone, server-1]
  - [laptop, server-1, phone]
  - [laptop, server-1, server-3]
  - [phone, server-1, server-3]
  - [tablet, server-2, server-3]
  - [laptop, server-1, server-2]
rules:
  - geoip:ru -> direct
  - default -> chain:nl
chains:
  - {name: nl, exit_node: server-3}
`

// space is a folder with its map built and sent, and the installed thinkpol, the
// servers behind it included, played by the test over a real socket.
type space struct {
	localapiv1.UnimplementedLocalServiceServer
	t      *testing.T
	dir    string
	socket string
	trust  netmap.Trust

	mu      sync.Mutex
	changed chan struct{} // closed on a change
	version uint64        // of the map in use
	handed  uint64
	env     []byte
	waiting map[string][]byte // sealed, by place
	seen    []string
	broken  bool // HandInMap fails
}

type refusal struct {
	ddd.DomainError
	code string
}

func (r *refusal) Error() string { return r.code }

func newSpace(t *testing.T) *space {
	t.Helper()
	dir, err := os.MkdirTemp("", "tp") // short: a socket's path has a limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	s := &space{t: t, dir: dir, socket: example.Socket(filepath.Join(dir, "api")), waiting: map[string][]byte{}, changed: make(chan struct{})}
	t.Chdir(dir)
	t.Setenv("ADDR", "192.0.2.10")
	s.list(24)
	s.write("spec.yaml", linkSpec)
	mustRunCLI(t, "space", "keygen")
	nodeKeys(t, "keys", "server-1", "server-2", "server-3", "laptop", "phone", "tablet")
	s.trust = devmapTrust(t, "keys")

	lis, err := example.ListenAt(s.socket)
	if err != nil {
		t.Fatal(err)
	}
	srv := grpckit.NewServer()
	localapiv1.RegisterLocalServiceServer(srv, s)
	go func() { _ = srv.Serve(lis) }()
	t.Cleanup(srv.Stop)

	mustRunCLI(t, "map", "build", "spec.yaml")
	mustRunCLI(t, "map", "send", "-socket", s.socket)
	return s
}

func (s *space) write(name, text string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.dir, name), []byte(text), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

func (s *space) read(name string) string {
	return string(readTestFile(s.t, filepath.Join(s.dir, name)))
}

func (s *space) list(bits int) {
	var b lists.Builder
	if err := b.AddPrefix(netip.PrefixFrom(netip.MustParseAddr("192.0.2.0"), bits)); err != nil {
		s.t.Fatal(err)
	}
	set, _ := b.Build()
	s.write("ru.geoip", string(set.Blob()))
}

func (s *space) change(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
	close(s.changed)
	s.changed = make(chan struct{})
}

func (s *space) GetStatus(context.Context, *localapiv1.GetStatusRequest) (*localapiv1.GetStatusResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := &localapiv1.Status{SpaceId: s.trust.SpaceID.String(), MapVersion: s.version, DataPlane: &localapiv1.DataPlane{}}
	for _, id := range s.seen {
		st.DataPlane.Peers = append(st.DataPlane.Peers, &localapiv1.Peer{NodeId: id, LastHandshake: timestamppb.Now()})
	}
	return &localapiv1.GetStatusResponse{Status: st}, nil
}

func (s *space) HandInMap(_ context.Context, req *localapiv1.HandInMapRequest) (*localapiv1.HandInMapResponse, error) {
	m, err := netmap.Verify(req.GetMap(), s.trust)
	if err != nil || s.broken {
		return nil, &refusal{code: "map_refused"}
	}
	v := m.Header().Version
	if v < s.handed {
		return nil, &refusal{code: "map_not_newer"}
	}
	s.change(func() { s.handed, s.env = v, req.GetMap() })
	return &localapiv1.HandInMapResponse{Version: v}, nil
}

// WatchStatus is where a map comes into use: some time after it was handed in.
func (s *space) WatchStatus(_ *localapiv1.WatchStatusRequest, stream localapiv1.LocalService_WatchStatusServer) error {
	for range 2 {
		st, _ := s.GetStatus(stream.Context(), nil)
		if err := stream.Send(&localapiv1.WatchStatusResponse{Status: st.GetStatus()}); err != nil {
			return err
		}
		s.change(func() { s.version = s.handed })
	}
	return nil
}

func (s *space) WatchServers(req *localapiv1.WatchServersRequest, stream localapiv1.LocalService_WatchServersServer) error {
	for {
		s.mu.Lock()
		changed := s.changed
		r := &localapiv1.WatchServersResponse{Server: req.GetServers()[0], MapVersion: s.version}
		for place, sealed := range s.waiting {
			r.Waiting = append(r.Waiting, &localapiv1.WaitingJoinRequest{Place: place, Sealed: sealed})
		}
		s.mu.Unlock()
		if err := stream.Send(r); err != nil {
			return err
		}
		select {
		case <-changed:
		case <-stream.Context().Done():
			return nil
		}
	}
}

func (s *space) section(node string) netmap.Section {
	s.t.Helper()
	k, err := devmap.ReadNodeKey(filepath.Join(s.dir, "keys", keyfile.NodeKeyFile(node)))
	if err != nil {
		s.t.Fatal(err)
	}
	return s.open(k)
}

func (s *space) open(k keyfile.NodeKeys) netmap.Section {
	s.t.Helper()
	m, err := netmap.Verify(s.env, s.trust)
	if err != nil {
		s.t.Fatal(err)
	}
	sec, err := m.Open(k.Map)
	if err != nil {
		s.t.Fatal(err)
	}
	return sec
}

func (s *space) sections() map[string]netmap.Section {
	out := map[string]netmap.Section{}
	for _, n := range []string{"server-1", "server-2", "server-3", "laptop", "phone", "tablet"} {
		out[n] = s.section(n)
	}
	return out
}

func (s *space) cli(args ...string) string {
	s.t.Helper()
	return mustRunCLI(s.t, append(args, "-socket", s.socket)...)
}

func (s *space) refused(want string, args ...string) {
	s.t.Helper()
	code, _, stderr := runCLI(s.t, append(args, "-socket", s.socket)...)
	if code == 0 || !strings.Contains(stderr, want) {
		s.t.Errorf("tpol-admin %s: exit %d, want a refusal with %q, got %s", strings.Join(args, " "), code, want, stderr)
	}
}

func (s *space) links() links.Space {
	conn, err := links.Dial(s.socket)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { _ = conn.Close() })
	return links.Space{KeysDir: "keys", Map: "map.bin", Spec: "spec.yaml", Thinkpol: localapiv1.NewLocalServiceClient(conn)}
}

// machine opens a link as a joining machine does, and returns its keys and join code.
func (s *space) machine(text, server string, lan, tunnel bool) (keyfile.NodeKeys, string) {
	s.t.Helper()
	link, err := join.ParseLink(strings.TrimSpace(text))
	if err != nil {
		s.t.Fatal(err)
	}
	k := keyfile.NewNodeKeys()
	sealed, err := join.Request{
		WireGuardKey: k.WireGuard.Public(), MapKey: k.Map.Public(), Host: "olyas-mac", System: "macOS 15", Version: "0.5.0", Name: "book",
		LAN: lan, Tunnel: tunnel,
	}.Seal(link.Admin)
	if err != nil {
		s.t.Fatal(err)
	}
	places := s.section(server).Places
	i := slices.IndexFunc(places, func(p netmap.Place) bool { return string(p.Credential) == string(link.Server.Credential) })
	if i < 0 {
		s.t.Fatalf("%s has no place for the link", server)
	}
	k.ID = places[i].Node
	s.change(func() { s.waiting[k.ID.String()] = sealed })
	return k, join.Code(link.Space, link.Server.Credential, k.WireGuard.Public(), k.Map.Public())
}

// without drops what a section has of a node.
func without(s netmap.Section, id netmap.NodeID) netmap.Section {
	s.Peers = slices.DeleteFunc(slices.Clone(s.Peers), func(p netmap.Peer) bool { return p.ID == id })
	s.Inbound = slices.DeleteFunc(slices.Clone(s.Inbound), func(in netmap.InboundLink) bool { return in.Peer == id })
	if s.Places = slices.DeleteFunc(slices.Clone(s.Places), func(p netmap.Place) bool { return p.Node == id }); len(s.Places) == 0 {
		s.Places = nil
	}
	return withoutRoute(s, id)
}

func withoutRoute(s netmap.Section, to netmap.NodeID) netmap.Section {
	s.Routes = slices.DeleteFunc(slices.Clone(s.Routes), func(r netmap.Route) bool { return r.Destination == to })
	return s
}

// spoilDraft leaves nothing of the folder as it was published.
func (s *space) spoilDraft() {
	s.t.Helper()
	s.write("spec.yaml", strings.Replace(linkSpec, "udp://203.0.113.3:4500", "udp://203.0.113.33:4500", 1))
	s.list(25)
	if err := os.Remove("keys/phone.pub"); err != nil {
		s.t.Fatal(err)
	}
	k := keyfile.NewNodeKeys()
	if err := devmap.WriteNodePublic("keys", "phone", devmap.NodePublic{ID: k.ID, Map: k.Map.Public(), WireGuard: k.WireGuard.Public()}); err != nil {
		s.t.Fatal(err)
	}
	s.t.Setenv("ADDR", "192.0.2.99")
}

func TestALinkFromMadeToApproved(t *testing.T) {
	s := newSpace(t)
	before := s.sections()
	s.spoilDraft()

	text := s.cli("link", "new", "olya", "-via", "server-1")
	link, err := join.ParseLink(text)
	if err != nil {
		t.Fatalf("%q: %v", text, err)
	}
	after := s.sections()
	entry := after["server-1"]
	if len(entry.Places) != 1 {
		t.Fatalf("server-1 has places %v", entry.Places)
	}
	place := entry.Places[0]
	entry.Places = nil
	after["server-1"] = entry
	if !reflect.DeepEqual(before, after) {
		t.Error("the link's map changes more than its place")
	}
	// The link opens the place at the published server, whose key it has.
	dial, err := linksettings.ParseRealityDial(link.Server.Address.String(), link.Server.Credential, link.Server.Settings)
	if err != nil {
		t.Fatal(err)
	}
	if link.Server.Address.String() != "192.0.2.10:443" || place.Transport != linksettings.Reality ||
		string(place.Credential) != string(link.Server.Credential) || !place.Until.Equal(link.Until) || link.Space != s.trust.SpaceID {
		t.Errorf("link %+v doesn't open place %+v", link, place)
	}
	listener := entry.Node.Listeners[slices.IndexFunc(entry.Node.Listeners, func(l netmap.Listener) bool { return l.Transport == linksettings.Reality })]
	key, err := ecdh.X25519().NewPrivateKey(realityKey(t, listener.Settings))
	if err != nil {
		t.Fatal(err)
	}
	if !dial.ServerKey.Equal(key.PublicKey()) {
		t.Error("the link has another key than the server's")
	}
	if out := s.cli("link", "list"); !strings.Contains(out, "olya, through server-1: open until") {
		t.Errorf("list: %s", out)
	}
	s.refused("no machine has used", "link", "approve", "olya", "000 000")

	k, code := s.machine(text, "server-1", true, true)
	out := s.cli("link", "list")
	for _, want := range []string{code, "olyas-mac", "macOS 15", "0.5.0", `"book"`, "lan on, tunnel on"} {
		if !strings.Contains(out, want) {
			t.Errorf("list doesn't show %s:\n%s", want, out)
		}
	}
	other := "000 000"
	if code == other {
		other = "111 111"
	}
	draft, folder := s.read("spec.yaml"), s.read("map.bin")
	s.refused("another join code", "link", "approve", "olya", other)
	if s.read("spec.yaml") != draft || s.read("map.bin") != folder {
		t.Error("a refused approval changed the folder")
	}

	digits := strings.Fields(code)
	s.cli("link", "approve", "olya", digits[0], digits[1], "-name", "olya-mac")
	after = s.sections()
	in := after["server-1"].Inbound[slices.IndexFunc(after["server-1"].Inbound, func(in netmap.InboundLink) bool {
		return in.Peer == k.ID && in.Transport == linksettings.Reality
	})]
	if in.Previous != nil || string(in.Credential) == string(link.Server.Credential) {
		t.Errorf("the link's secret connects a node: %+v", in)
	}
	if pl := after["server-1"].Places; len(pl) != 1 || pl[0].Node != k.ID || string(pl[0].Credential) != string(link.Server.Credential) ||
		pl[0].Until.Before(time.Now().Add(devmap.LinkLife-time.Minute)) {
		t.Errorf("the waiting machine can't hear that it is approved: %+v", pl)
	}
	// Nothing led from server-1 to the tablet before.
	tablet := after["tablet"].Node.ID
	after["server-1"] = withoutRoute(after["server-1"], tablet)
	for n, sec := range after {
		if !reflect.DeepEqual(before[n], without(sec, k.ID)) {
			t.Errorf("%s's section changes in more than the new machine", n)
		}
	}
	own := s.open(k)
	peers := map[string][]netmap.Path{}
	for _, p := range own.Peers {
		peers[p.Name] = p.Paths
	}
	entryID := after["server-1"].Node.ID
	for _, name := range []string{"server-1", "server-3", "laptop", "phone", "tablet"} {
		if !reflect.DeepEqual(peers[name], []netmap.Path{{FirstHop: entryID}}) {
			t.Errorf("olya-mac's paths to %s: %v", name, peers[name])
		}
	}
	if len(peers) != 5 || own.Node.Name != "olya-mac" || own.Node.ID != place.Node || !reflect.DeepEqual(own.Rules, before["laptop"].Rules) || len(own.Blobs) != 1 {
		t.Errorf("olya-mac's section: %+v", own)
	}
	if own.Links[0].Endpoints[1].Previous != nil {
		t.Error("the machine has its link's secret in its map too")
	}
	s.refused("approved already", "link", "decline", "olya-mac")

	// The spec keeps what its author wrote, and builds a map with the machine.
	want := strings.Replace(draft, "    lists: [ru]\n\n# who", "    lists: [ru]\n  - name: olya-mac\n    lists: [ru]\n\n# who", 1)
	want = strings.Replace(want, "rules:\n", "  - [olya-mac, server-1]\n  - [olya-mac, server-1, server-3]\n  - [olya-mac, server-1, laptop]\n  - [olya-mac, server-1, phone]\n  - [olya-mac, server-1, server-2, tablet]\nrules:\n", 1)
	if got := s.read("spec.yaml"); got != want {
		t.Errorf("spec.yaml is now\n%s\nwant\n%s", got, want)
	}
	t.Setenv("ADDR", "192.0.2.10")
	s.write("spec.yaml", strings.Replace(want, "203.0.113.33", "203.0.113.3", 1))
	if out := mustRunCLI(t, "map", "build", "spec.yaml"); strings.Contains(out, "olya") {
		t.Errorf("the next map: %s", out)
	}
	s.refused("wasn't sent", "link", "new", "ivan", "-via", "server-1")
	s.cli("map", "send")
	if got := s.open(k); got.Node.IPv4 != own.Node.IPv4 || string(got.Links[0].Endpoints[1].Credential) != string(own.Links[0].Endpoints[1].Credential) {
		t.Error("the next map changes the machine's address or secret")
	}

	if out := s.cli("link", "list"); !strings.Contains(out, "olya-mac, through server-1: approved, not seen") {
		t.Errorf("list: %s", out)
	}
	s.change(func() { s.seen = []string{k.ID.String()} })
	if out := s.cli("link", "list"); !strings.Contains(out, "connected\n") {
		t.Errorf("list: %s", out)
	}
}

func realityKey(t *testing.T, settings []byte) []byte {
	t.Helper()
	var pb transportv1.RealityListenSettings
	if err := proto.Unmarshal(settings, &pb); err != nil {
		t.Fatal(err)
	}
	return pb.GetPrivateKey()
}

func TestTheSwitchesOfAMachine(t *testing.T) {
	s := newSpace(t)
	names := func(sec netmap.Section) (out []string) {
		for _, p := range sec.Peers {
			out = append(out, p.Name)
		}
		slices.Sort(out)
		return out
	}

	k, code := s.machine(s.cli("link", "new", "tv", "-via", "server-1"), "server-1", true, true)
	s.cli("link", "approve", "tv", code, "-lan", "false")
	tv := s.open(k)
	if got := names(tv); !slices.Equal(got, []string{"server-1", "server-3"}) || len(tv.Rules) == 0 {
		t.Errorf("lan off: peers %v, rules %v", got, tv.Rules)
	}

	k, code = s.machine(s.cli("link", "new", "nas", "-via", "server-1"), "server-1", true, false)
	s.refused("nothing to connect to", "link", "approve", "nas", code, "-lan=false")
	s.cli("link", "approve", "nas", code)
	nas := s.open(k)
	if got := names(nas); !slices.Equal(got, []string{"laptop", "phone", "server-1", "tablet"}) || len(nas.Rules)+len(nas.Chains) > 0 {
		t.Errorf("tunnel off: peers %v, rules %v, chains %v", got, nas.Rules, nas.Chains)
	}
	mustRunCLI(t, "map", "build", "spec.yaml")
	s.cli("map", "send")
	if got := s.open(k); !reflect.DeepEqual(names(got), names(nas)) || len(got.Rules) > 0 {
		t.Errorf("the map built from the spec gives nas %v", names(got))
	}
}

func TestARemovedMachinesNameIsFree(t *testing.T) {
	s := newSpace(t)
	spec := s.read("spec.yaml")
	join := func() keyfile.NodeKeys {
		t.Helper()
		k, code := s.machine(s.cli("link", "new", "tv", "-via", "server-1"), "server-1", true, true)
		s.cli("link", "approve", "tv", code)
		return k
	}
	old := join()
	s.write("spec.yaml", spec)
	s.refused("a node tv already", "link", "new", "tv", "-via", "server-1") // the space still has it
	mustRunCLI(t, "map", "build", "-force", "spec.yaml")
	s.cli("map", "send")
	now := join()
	pub, err := devmap.ReadNodePublic("keys/tv.pub")
	if err != nil || pub.ID != now.ID || pub.Map != now.Map.Public() {
		t.Errorf("tv has the keys of %v: %v", pub.ID, err)
	}
	mustRunCLI(t, "map", "build", "spec.yaml")
	s.cli("map", "send")
	s.open(now)
	m, err := netmap.Verify(s.env, s.trust)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Open(old.Map); err == nil {
		t.Error("the removed machine is back")
	}
	nodeKeys(t, "keys", "radio")
	s.refused("never in the space", "link", "new", "radio", "-via", "server-1")
}

func TestDeclinedAndEndedLinks(t *testing.T) {
	s := newSpace(t)
	text := s.cli("link", "new", "olya", "-via", "server-2")
	s.refused("an open join link already", "link", "new", "olya", "-via", "server-1")
	_, code := s.machine(text, "server-2", true, true)
	s.cli("link", "decline", "olya")
	if places := s.section("server-2").Places; len(places) != 1 || !places[0].Declined {
		t.Errorf("a declined machine isn't told: %+v", places)
	}
	s.refused("declined already", "link", "approve", "olya", code)

	s.cli("link", "new", "olya", "-via", "server-2") // another try, under the same name
	sp, ctx := s.links(), context.Background()
	states := func(now time.Time) (out []links.State) {
		all, err := sp.List(ctx, now)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range all {
			out = append(out, l.State)
		}
		return out
	}
	now := time.Now()
	if got := states(now); !slices.Equal(got, []links.State{links.Declined, links.Open}) {
		t.Errorf("states %v", got)
	}
	over := now.Add(devmap.LinkLife + time.Hour)
	if got := states(over); !slices.Equal(got, []links.State{links.Declined, links.Ended}) {
		t.Errorf("states after the end %v", got)
	}
	if _, err := sp.Decline(ctx, over, "olya"); err == nil || !strings.Contains(err.Error(), "ended") {
		t.Errorf("declining an ended link: %v", err)
	}
	if _, _, err := sp.New(ctx, over, "ivan", "server-1"); err != nil {
		t.Fatal(err)
	}
	if places := s.section("server-2").Places; len(places) > 0 {
		t.Errorf("ended places are still in the map: %+v", places)
	}
}

func TestLinksAreRefused(t *testing.T) {
	s := newSpace(t)
	for _, r := range [][]string{
		{"-via is missing", "olya"},
		{"no server server-9", "olya", "-via", "server-9"},
		{"a new machine can't connect", "olya", "-via", "server-3"},
		{"a new machine can't connect", "olya", "-via", "laptop"},
		{"a node phone already", "phone", "-via", "server-1"},
		{"node name", "Olya!", "-via", "server-1"},
	} {
		s.refused(r[0], append([]string{"link", "new"}, r[1:]...)...)
	}
	s.refused("no join link was made", "link", "decline", "olya")
	// Left from a machine that was taken out.
	s.write("keys/old.pub", "")
	s.refused("keys/old.pub", "link", "new", "old", "-via", "server-1")

	// Another shell, without the variables of map build's.
	if err := os.Unsetenv("ADDR"); err != nil {
		t.Fatal(err)
	}
	_, code := s.machine(s.cli("link", "new", "olya", "-via", "server-2"), "server-2", true, true)
	s.refused("a node phone already", "link", "approve", "olya", code, "-name", "phone")
	s.cli("link", "new", "oleg", "-via", "server-1")
	s.refused("an open join link already", "link", "approve", "olya", code, "-name", "oleg")
	spec := s.read("spec.yaml")
	s.write("spec.yaml", strings.ReplaceAll(spec, "server-2", "server-5"))
	s.refused("no server server-2", "link", "approve", "olya", code)
	if _, err := os.Stat("keys/olya.pub"); err == nil {
		t.Error("a refused approval left the machine's keys behind")
	}
	s.write("spec.yaml", spec)

	t.Setenv("ADDR", "192.0.2.10")

	// Two commands at once: the second is refused.
	p, err := devmap.OpenPublished("keys", "map.bin", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s.refused("another tpol-admin", "link", "decline", "olya")
	if code, _, stderr := runCLI(t, "map", "build", "spec.yaml"); code == 0 || !strings.Contains(stderr, "another tpol-admin") {
		t.Errorf("map build beside a link command: %s", stderr)
	}
	p.Close()

	// The link's server leaves the space.
	var without []string
	for line := range strings.Lines(spec) {
		if !strings.Contains(line, "server-2") {
			without = append(without, line)
		}
	}
	s.write("spec.yaml", strings.Replace(strings.Join(without, ""), "rules:", "  - [tablet, server-1, server-3]\nrules:", 1))
	mustRunCLI(t, "map", "build", "-force", "spec.yaml")
	s.cli("map", "send")
	s.refused("gone from the space", "link", "approve", "olya", code)
	if out := s.cli("link", "list"); !strings.Contains(out, "gone from the space") {
		t.Errorf("list: %s", out)
	}
	s.cli("link", "new", "ivan", "-via", "server-1")

	// A map that thinkpol doesn't take is kept, and sent later.
	s.broken = true
	s.refused("map send", "link", "decline", "ivan")
	s.broken = false
	s.refused("wasn't sent", "link", "decline", "ivan")
	s.cli("map", "send")
	s.refused("declined already", "link", "decline", "ivan")

	// A map published elsewhere.
	s.change(func() { s.version, s.handed = s.version+1, s.handed+1 })
	s.refused("newer map", "link", "new", "eva", "-via", "server-1")
	s.trust.SpaceID = netmap.SpaceID{1}
	s.refused("another space than this folder's, home", "link", "new", "eva", "-via", "server-1")
	s.socket += "-gone"
	s.refused("isn't installed on this computer, or is off", "link", "new", "eva", "-via", "server-1")
}
