package devmap

import (
	"bytes"
	"crypto/ed25519"
	"flag"
	"fmt"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/linksettings"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

var update = flag.Bool("update", false, "rewrite the golden files")

// Each spec's map, built, verified and opened with every node's key, prints
// as its golden file: the header, then every node's section as inspect
// shows it. Review a changed golden file as a change to what nodes know.
func TestGolden(t *testing.T) {
	for _, tt := range []struct {
		golden string
		f      func(*testing.T) fixture
	}{
		{"reference.golden", referenceFixture},
		{"m0.golden", labFixture},
	} {
		t.Run(tt.golden, func(t *testing.T) {
			f := tt.f(t)
			m, secs, names := f.sections(t, 7)
			var b bytes.Buffer
			if err := DescribeHeader(&b, m); err != nil {
				t.Fatal(err)
			}
			for _, n := range f.spec.Nodes {
				b.WriteString("\n# section of " + n.Name + "\n")
				if err := DescribeSection(&b, secs[n.Name], names); err != nil {
					t.Fatal(err)
				}
			}
			path := filepath.Join("testdata", tt.golden)
			if *update {
				if err := os.WriteFile(path, b.Bytes(), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if want := readFile(t, path); !bytes.Equal(b.Bytes(), want) {
				t.Errorf("output differs from %s (go test ./internal/devmap -run TestGolden -update):\n%s", path, b.String())
			}
		})
	}
}

// A node's section names exactly the nodes it shares a path with as an end
// (its peers), its neighbours on paths (its links, first and next hops),
// and the ends of the paths it relays on (its routes); and a link's secret
// is in its two ends' sections only.
func TestSectionsHoldOnlyWhatTheirNodeNeeds(t *testing.T) {
	for _, f := range []fixture{referenceFixture(t), labFixture(t)} {
		_, secs, names := f.sections(t, 1)
		id := map[string]netmap.NodeID{}
		for nid, name := range names {
			id[name] = nid
		}
		peers, neighbours, dests := map[string]set{}, map[string]set{}, map[string]set{}
		for _, n := range f.spec.Nodes {
			peers[n.Name], neighbours[n.Name], dests[n.Name] = set{}, set{}, set{}
		}
		for _, p := range f.spec.Paths {
			name := func(i int) string { return f.spec.Nodes[p.Nodes[i]].Name }
			last := len(p.Nodes) - 1
			peers[name(0)].add(id[name(last)])
			peers[name(last)].add(id[name(0)])
			for i := range p.Nodes {
				if i > 0 {
					neighbours[name(i)].add(id[name(i-1)])
				}
				if i < last {
					neighbours[name(i)].add(id[name(i+1)])
				}
				if i > 0 && i < last {
					dests[name(i)].add(id[name(0)], id[name(last)])
				}
			}
		}

		holders := map[string][]string{}
		for name, s := range secs {
			gotPeers, gotAdjacent, gotDests := set{}, set{}, set{}
			for _, p := range s.Peers {
				gotPeers.add(p.ID)
				for _, h := range p.Paths {
					if !neighbours[name][h.FirstHop] {
						t.Errorf("%s: first hop %s is not a neighbour", name, names.Of(h.FirstHop))
					}
				}
			}
			credentials := map[string]bool{}
			for _, l := range s.Links {
				gotAdjacent.add(l.Peer)
				for _, e := range l.Endpoints {
					credentials[string(e.Credential)] = true
				}
			}
			for _, in := range s.Inbound {
				gotAdjacent.add(in.Peer)
				credentials[string(in.Credential)] = true
			}
			for _, r := range s.Routes {
				gotDests.add(r.Destination)
				for _, h := range r.NextHops {
					if !neighbours[name][h] {
						t.Errorf("%s: next hop %s is not a neighbour", name, names.Of(h))
					}
				}
			}
			for c := range credentials {
				holders[c] = append(holders[c], name)
			}
			if !maps.Equal(gotPeers, peers[name]) || !maps.Equal(gotAdjacent, neighbours[name]) || !maps.Equal(gotDests, dests[name]) {
				t.Errorf("%s: peers %v, adjacent %v, routes %v; want %v, %v, %v",
					name, gotPeers, gotAdjacent, gotDests, peers[name], neighbours[name], dests[name])
			}
		}
		for _, h := range holders {
			if len(h) != 2 || !neighbours[h[0]][id[h[1]]] {
				t.Errorf("a link secret is held by %v, want exactly the link's two ends", h)
			}
		}
		links, err := Links(f.spec)
		if err != nil {
			t.Fatal(err)
		}
		want := 0
		for _, l := range links {
			want += len(f.spec.TransportsOf(l))
		}
		if len(holders) != want {
			t.Errorf("%d link secrets, want one per link and transport it tries: %d", len(holders), want)
		}
	}
}

type set map[netmap.NodeID]bool

func (s set) add(ids ...netmap.NodeID) {
	for _, id := range ids {
		s[id] = true
	}
}

// Paths between the same ends are alternatives in the order written, which
// is what failover follows; relays merge next hops the same way.
func TestFirstHopsFollowPathOrder(t *testing.T) {
	f := referenceFixture(t)
	_, secs, names := f.sections(t, 1)
	byName := func(name string) netmap.NodeID {
		for id, n := range names {
			if n == name {
				return id
			}
		}
		t.Fatalf("no %s", name)
		return netmap.NodeID{}
	}
	for _, p := range secs["device-a"].Peers {
		if p.ID != byName("device-b") {
			continue
		}
		got := []netmap.NodeID{}
		for _, h := range p.Paths {
			got = append(got, h.FirstHop)
		}
		if want := []netmap.NodeID{byName("device-b"), byName("server-1"), byName("server-2")}; !slices.Equal(got, want) {
			t.Fatalf("device-a's first hops to device-b %v, want itself, then server-1, then server-2", got)
		}
		return
	}
	t.Fatal("device-a has no peer device-b")
}

// A list stands for each of its members in the order written, at every node that
// chooses, and each member is linked to all of its neighbours.
func TestListsInAPath(t *testing.T) {
	const spec = `nodes:
  - {name: d}
  - {name: entry1, lan: false, tunnel: false, endpoints: ['udp://192.0.2.1:4500'], ingress: true, relay: true}
  - {name: entry2, lan: false, tunnel: false, endpoints: ['udp://192.0.2.2:4500'], ingress: true, relay: true}
  - {name: mid1, lan: false, tunnel: false, endpoints: ['udp://192.0.2.3:4500'], relay: true}
  - {name: mid2, lan: false, tunnel: false, endpoints: ['udp://192.0.2.4:4500'], relay: true}
  - {name: exit2, lan: false, tunnel: false, endpoints: ['udp://192.0.2.5:4500'], egress: true}
paths:
  - [d, [entry2, entry1], [mid1, mid2], exit2]
`
	_, secs, names := newFixture(t, "spec.yaml", []byte(spec), nil).sections(t, 1)
	list := func(ids []netmap.NodeID) string {
		var out []string
		for _, id := range ids {
			out = append(out, names[id])
		}
		return strings.Join(out, " ")
	}
	got := map[string]string{}
	for at, sec := range secs {
		for _, p := range sec.Peers {
			var hops []netmap.NodeID
			for _, h := range p.Paths {
				hops = append(hops, h.FirstHop)
			}
			got[at+" to "+names[p.ID]] = list(hops)
		}
		for _, r := range sec.Routes {
			got[at+" to "+names[r.Destination]] = list(r.NextHops)
		}
		var links []netmap.NodeID
		for _, l := range sec.Links {
			links = append(links, l.Peer)
		}
		got[at+" dials"] = list(links)
	}
	want := map[string]string{
		"d to exit2": "entry2 entry1", "exit2 to d": "mid1 mid2",
		"entry1 to exit2": "mid1 mid2", "entry2 to exit2": "mid1 mid2", "entry1 to d": "d", "entry2 to d": "d",
		"mid1 to exit2": "exit2", "mid2 to exit2": "exit2", "mid1 to d": "entry2 entry1", "mid2 to d": "entry2 entry1",
		"d dials": "entry2 entry1", "entry1 dials": "mid1 mid2", "entry2 dials": "mid1 mid2", "mid1 dials": "exit2", "mid2 dials": "exit2", "exit2 dials": "",
	}
	if !maps.Equal(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

// The two ends of a path with a fastest entry know of it, and of the relays only
// the one whose next hop is an entry, which follows the device.
func TestAFastestEntryInAPath(t *testing.T) {
	const spec = `nodes:
  - {name: d}
  - {name: other}
  - {name: entry1, lan: false, tunnel: false, endpoints: ['udp://192.0.2.1:4500'], ingress: true, relay: true}
  - {name: entry2, lan: false, tunnel: false, endpoints: ['udp://192.0.2.2:4500'], ingress: true, relay: true}
  - {name: mid1, lan: false, tunnel: false, endpoints: ['udp://192.0.2.3:4500'], relay: true}
  - {name: mid2, lan: false, tunnel: false, endpoints: ['udp://192.0.2.4:4500'], relay: true}
  - {name: exit2, lan: false, tunnel: false, endpoints: ['udp://192.0.2.5:4500'], egress: true}
paths:
  - [d, {fastest: [entry2, entry1]}, mid1, mid2, exit2]
  - [other, [entry2, entry1], mid1, mid2, exit2]
`
	_, secs, names := newFixture(t, "spec.yaml", []byte(spec), nil).sections(t, 1)
	var got []string
	for at, sec := range secs {
		for _, p := range sec.Peers {
			if p.Fastest {
				got = append(got, at+" to "+names[p.ID])
			}
			if p.Follow {
				got = append(got, at+" follows "+names[p.ID])
			}
			if at == "d" && (len(p.Paths) != 2 || names[p.Paths[0].FirstHop] != "entry2") {
				t.Errorf("d's first hops are %v, want the list as written", p.Paths)
			}
		}
		for _, r := range sec.Routes {
			if r.Follow {
				got = append(got, at+" follows "+names[r.Destination])
			}
		}
	}
	slices.Sort(got)
	if want := []string{"d to exit2", "exit2 follows d", "mid1 follows d"}; !slices.Equal(got, want) {
		t.Fatalf("got %v, want %v", got, want)
	}
}

// A node keeps its id and addresses while its keys stay the same.
func TestRebuildKeepsIdentities(t *testing.T) {
	f := labFixture(t)
	a, err := Build(f.spec, f.keys, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := Build(f.spec, f.keys, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	ma, _ := netmap.Verify(a, f.space.Trust())
	mb, _ := netmap.Verify(b, f.space.Trust())
	if err := netmap.Accept(ma, mb); err != nil {
		t.Fatalf("a node on the first build doesn't take the second: %v", err)
	}
	for name, k := range f.nodes {
		sa, err := ma.Open(k.Map)
		if err != nil {
			t.Fatal(err)
		}
		sb, err := mb.Open(k.Map)
		if err != nil {
			t.Fatal(err)
		}
		if sa.Node.ID != sb.Node.ID || sa.Node.IPv4 != sb.Node.IPv4 || sa.Node.IPv6 != sb.Node.IPv6 {
			t.Errorf("%s changed identity across builds", name)
		}
	}
}

func TestASpecWithoutNodesMakesNoMap(t *testing.T) {
	s, err := ParseSpec("spec.yaml", []byte(NewSpecText("home")), nil)
	if err != nil || s.SpaceName != "home" {
		t.Fatalf("%+v, %v", s, err)
	}
	if _, _, err := Plan(s, labFixture(t).keys, 1, nil); err == nil || err.Error() != "spec.yaml: no nodes" {
		t.Error(err)
	}
}

func TestPlanNeedsEveryNodesKeys(t *testing.T) {
	f := labFixture(t)
	delete(f.keys.Nodes, "device-b")
	pos := f.spec.Nodes[2].Pos
	if _, _, err := Plan(f.spec, f.keys, 1, nil); err == nil || err.Error() != fmt.Sprintf("m0.yaml:%d:%d: device-b: no public keys", pos.Line, pos.Col) {
		t.Fatalf("err %v", err)
	}
	f = labFixture(t)
	f.keys.Nodes["device-b"] = f.keys.Nodes["device-a"]
	if _, _, err := Plan(f.spec, f.keys, 1, nil); err == nil || err.Error() != fmt.Sprintf("m0.yaml:%d:%d: device-b: has the same keys as device-a", pos.Line, pos.Col) {
		t.Fatalf("err %v", err)
	}
	f = labFixture(t)
	b := f.keys.Nodes["device-b"]
	b.ID = f.keys.Nodes["device-a"].ID
	f.keys.Nodes["device-b"] = b
	if _, _, err := Plan(f.spec, f.keys, 1, nil); err == nil || err.Error() != fmt.Sprintf("m0.yaml:%d:%d: device-b: has the same node id as device-a", pos.Line, pos.Col) {
		t.Fatalf("err %v", err)
	}
}

func TestReferenceIsTheFormat(t *testing.T) {
	// Every field the parser knows appears in the reference spec.
	for _, field := range []string{"space:", "ipv4:", "ipv6:", "stun:", "nostr:", "lists:", "file:", "nodes:", "name:", "lan:", "tunnel:", "endpoints:", "listen:", "reality:", "target:", "server_names:", "ingress:", "relay:", "egress:", "paths:", "rules:", "chains: [", "chains:", "exit:", "exits:", "links:", "between:", "transports:", "fallback:", "by_egress_interface:", "presets:", "domestic:", "chain:",
		"defaults:", "kill_switch:", "split_tunnel:", "allow_local_network:", "connect_on_boot:", "dns:", "link_redial_interval_ms:", "suspend_idle_links:", "wakeup_limit_seconds:", "idle_check:"} {
		if !bytes.Contains([]byte(Reference), []byte("\n"+field)) && !bytes.Contains([]byte(Reference), []byte(" "+field)) {
			t.Errorf("reference spec lacks %s", field)
		}
	}
}

const fourServers = `nodes:
  - {name: a}
  - {name: b}
  - {name: c}
  - name: s1
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.1:4500]
    ingress: true
    relay: true
  - name: s2
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.2:4500]
    ingress: true
    relay: true
`

// Two paths crossing the same relays in opposite directions would let s1
// and s2 hand a packet for b back and forth.
func TestForwardingLoopsAreRefused(t *testing.T) {
	spec := fourServers + "paths:\n  - [a, s1, s2, b]\n  - [c, s2, s1, b]\n"
	f := newFixture(t, "spec.yaml", []byte(spec), nil)
	_, _, err := Plan(f.spec, f.keys, 1, nil)
	if err == nil || !strings.Contains(err.Error(), "spec.yaml:19:5: the paths on lines 18 and 19 make a forwarding loop toward b: s1 → s2 → s1") {
		t.Fatalf("err %v", err)
	}

	// The same relays in the same direction, or toward different
	// destinations, are fine.
	for _, paths := range []string{
		"  - [a, s1, s2, b]\n  - [c, s1, s2, b]\n",
		"  - [a, s1, s2, b]\n  - [c, s2, s1, a]\n",
		"  - [a, s1, s2, b]\n  - [a, s2, b]\n  - [c, s2, s1, a]\n",
	} {
		f := newFixture(t, "spec.yaml", []byte(fourServers+"paths:\n"+paths), nil)
		if _, _, err := Plan(f.spec, f.keys, 1, nil); err != nil {
			t.Errorf("%q: %v", paths, err)
		}
	}
}

// A relay sends everything for one node to one next server, which drops what
// comes from a node it doesn't know.
func TestPathsThatCutEachOtherOffAreRefused(t *testing.T) {
	const nodes = `nodes:
  - {name: phone}
  - {name: laptop}
  - {name: e1, lan: false, tunnel: false, endpoints: ['udp://192.0.2.1:4500'], ingress: true, relay: true}
  - {name: e2, lan: false, tunnel: false, endpoints: ['udp://192.0.2.2:4500'], ingress: true, relay: true}
  - {name: m1, lan: false, tunnel: false, endpoints: ['udp://192.0.2.3:4500'], ingress: true, relay: true}
  - {name: m2, lan: false, tunnel: false, endpoints: ['udp://192.0.2.4:4500'], ingress: true, relay: true}
  - {name: m3, lan: false, tunnel: false, endpoints: ['udp://192.0.2.5:4500'], relay: true}
  - {name: x1, lan: false, tunnel: false, endpoints: ['udp://192.0.2.6:4500'], ingress: true, egress: true}
  - {name: x2, lan: false, tunnel: false, endpoints: ['udp://192.0.2.7:4500'], ingress: true, egress: true}
paths:
`
	for _, tt := range []struct {
		name  string
		paths []string
		want  []string // what the error names; nil: the map builds
	}{
		{"another server each", []string{"phone, e1, m1, x1", "laptop, e1, m2, x1"}, []string{"spec.yaml:13:5", "phone", "laptop", "e1", "m1", "m2", "x1"}},
		{"written from the exit", []string{"x1, m1, e1, phone", "x1, m2, e1, laptop"}, []string{"e1", "m1", "m2"}},
		{"one of the other's list", []string{"phone, e1, [m1, m2], x1", "laptop, e1, m1, x1"}, []string{"spec.yaml:13:5", "m2"}},
		{"one goes straight to the exit", []string{"phone, e1, x1", "laptop, e1, m1, x1"}, []string{"e1", "m1"}},
		{"on the way back to a device", []string{"phone, e1, m1, x1", "phone, e2, m1, x2"}, []string{"m1", "e1", "e2", "x1", "x2"}},
		{"past a server that knows the device", []string{"phone, e1, m1, x1", "laptop, e1, m2, m3, x1", "phone, m2, x2", "laptop, m1, x2"}, []string{"m3"}},
		{"the next server is only linked to the device", []string{"phone, e1, m1, x1", "laptop, e1, m2, x1", "phone, m2", "laptop, m1"}, []string{"m1", "m2"}},

		{"the same list", []string{"phone, e1, [m1, m2], x1", "laptop, e1, [m1, m2], x1"}, nil},
		{"the same list in another order", []string{"phone, e1, [m1, m2], x1", "laptop, e1, [m2, m1], x1"}, nil},
		{"one of two entries", []string{"phone, [e1, e2], m1, x1", "laptop, e1, m1, x1"}, nil},
		{"several paths of one device", []string{"phone, e1, m1, x1", "phone, e1, m2, x1", "phone, e2, x1"}, nil},
		{"other entries", []string{"phone, e1, m1, x1", "laptop, e2, m2, x1"}, nil},
		{"other exits", []string{"phone, e1, m1, x1", "laptop, e1, m2, x2"}, nil},
		{"a fastest entry", []string{"phone, {fastest: [e1, e2]}, [m1, m2], x1", "laptop, [e2, e1], [m1, m2], x1"}, nil},
		{"device to device", []string{"phone, [e1, e2], laptop", "phone, e1, x1", "laptop, e2, x1"}, nil},
		{"the next server has the device on another path", []string{"phone, e1, m1, x1", "laptop, e1, m2, x1", "phone, m2, x2", "laptop, m1, x2"}, nil},
		{"a path's end relays for the other end", []string{"phone, e1, m1, x1", "phone, m1, e1"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture(t, "spec.yaml", []byte(nodes+"  - ["+strings.Join(tt.paths, "]\n  - [")+"]\n"), nil)
			_, _, err := Plan(f.spec, f.keys, 1, nil)
			if (err != nil) != (tt.want != nil) {
				t.Fatalf("err %v", err)
			}
			for _, want := range tt.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err %v, want %q in it", err, want)
				}
			}
		})
	}
}

// What `tpol-admin map inspect` shows of a member's section never has the address
// of a node with ingress off, even one reached through relays; the switches reach
// each node's own section.
func TestMembersNodesNeverSeeOneWithIngressOff(t *testing.T) {
	f := referenceFixture(t)
	_, secs, names := f.sections(t, 1)
	hidden := 0
	for _, n := range f.spec.Nodes {
		if got := secs[n.Name].Node.Switches; got != n.Switches {
			t.Errorf("%s: section has %+v, spec %+v", n.Name, got, n.Switches)
		}
		if n.LANOrTunnel() || n.Ingress {
			continue
		}
		hidden++
		for _, d := range f.spec.Nodes {
			if !d.LANOrTunnel() {
				continue
			}
			var b bytes.Buffer
			if err := DescribeSection(&b, secs[d.Name], names); err != nil {
				t.Fatal(err)
			}
			for _, e := range n.Endpoints {
				if strings.Contains(b.String(), e.AddrPort.Addr().String()) {
					t.Errorf("%s's section has %s's address %v:\n%s", d.Name, n.Name, e.AddrPort.Addr(), b.String())
				}
			}
		}
	}
	if hidden == 0 {
		t.Fatal("the reference spec has no server with ingress off")
	}
}

func TestDevicesCantBeLinked(t *testing.T) {
	f := newFixture(t, "spec.yaml", []byte(fourServers+"paths:\n  - [a, b]\n"), nil)
	if _, _, err := Plan(f.spec, f.keys, 1, nil); err == nil || err.Error() != "spec.yaml:18:9: neither a nor b has endpoints, so only a p2p link can link them: list it in links" {
		t.Fatalf("err %v", err)
	}
}

// Every device's section gets the space's rules and chains, so a device
// without a path to a chain's exit can't be planned.
func TestDevicesNeedAPathToEveryChainsExit(t *testing.T) {
	spec := `nodes:
  - {name: a}
  - {name: b}
  - name: s
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.1:4500]
    ingress: true
    relay: true
    egress: true
paths:
  - [a, s]
  - [b, s, a]
rules:
  - default -> chain:out
chains:
  - {name: out, exit_node: s}
`
	f := newFixture(t, "spec.yaml", []byte(spec), nil)
	if _, _, err := Plan(f.spec, f.keys, 1, nil); err == nil || !strings.Contains(err.Error(), "b: no path to s, the exit node of chain out") {
		t.Fatalf("err %v", err)
	}
}

// A member's machine is an exit node for the others. Its own traffic, which would leave from
// itself, goes direct, and those who only talk to it still have their way to it.
func TestAMembersMachineIsAnExitNode(t *testing.T) {
	spec := `nodes:
  - {name: home, egress: true}
  - {name: a}
  - {name: b, exit: far}
  - {name: s, lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:4500"], ingress: true, relay: true, egress: true}
paths:
  - [home, s]
  - [a, s]
  - [b, s]
  - [a, s, home]
  - [b, s, home]
rules:
  - domain-suffix:example.com -> chain:far
  - default -> chain:home
chains:
  - {name: home, exit_node: home}
  - {name: far, exit_node: s}
presets: {chain: home}
`
	f := newFixture(t, "spec.yaml", []byte(spec), nil)
	_, secs, _ := f.sections(t, 1)
	for name, want := range map[string]struct{ chains, exits []string }{
		"home": {[]string{"far"}, nil}, "a": {[]string{"home", "far"}, []string{"home"}}, "b": {[]string{"far"}, []string{"far"}},
	} {
		if s := secs[name]; !slices.Equal(chainNames(s), want.chains) || !slices.Equal(s.Presets.Exits, want.exits) {
			t.Errorf("%s: chains %v, exits %v", name, chainNames(s), s.Presets.Exits)
		}
	}
	home := secs["home"]
	if n := len(home.Rules); !home.Node.Egress || !home.Node.Tunnel || n != 2 || home.Rules[0].Action != netmap.ToChain("far") || home.Rules[1].Action.Kind != netmap.ActionDirect {
		t.Errorf("home: %+v, rules %v", home.Node.Switches, home.Rules)
	}
	if !slices.ContainsFunc(secs["b"].Peers, func(p netmap.Peer) bool { return p.ID == f.keys.Nodes["home"].ID }) {
		t.Error("b has another exit node and lost its way to home")
	}
}

// The map has the ways to a member's machine that lets traffic out, for its default exit and for
// a site's, and says who comes for that alone; a path between the two in the spec says that
// they talk.
func TestWhoOnlyComesForAMembersExit(t *testing.T) {
	spec := `nodes:
  - {name: home, egress: true}
  - {name: attic, egress: true}
  - {name: a}
  - {name: b, exit: far}
  - {name: c, tunnel: false}
  - {name: s, lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:4500"], ingress: true, relay: true, egress: true}
  - {name: s2, lan: false, tunnel: false, endpoints: ["udp://192.0.2.2:4500"], ingress: true, relay: true}
paths:
  - [home, s]
  - [home, s2]
  - [attic, s]
  - [a, s]
  - [a, s2]
  - [b, s]
  - [c, s]
rules:
  - domain-suffix:example.com -> chain:attic
  - default -> chain:home
chains:
  - {name: home, exit_node: home}
  - {name: attic, exit_node: attic}
  - {name: far, exit_node: s}
presets: {chain: home}
`
	check := func(what, spec string, want map[string][]string) {
		t.Helper()
		f := newFixture(t, "spec.yaml", []byte(spec), nil)
		_, secs, names := f.sections(t, 1)
		for name, sec := range secs {
			if name[0] == 's' {
				continue
			}
			var got []string
			for _, p := range sec.Peers {
				if name := names[p.ID]; p.ExitOnly {
					got = append(got, name+" exit")
				} else if name[0] != 's' {
					got = append(got, name)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, want[name]) {
				t.Errorf("%s: %s has the peers %q, want %q", what, name, got, want[name])
			}
		}
		if hops := secs["a"].Peers[slices.IndexFunc(secs["a"].Peers, func(p netmap.Peer) bool { return names[p.ID] == "home" })].Paths; len(hops) != 2 {
			t.Errorf("%s: a has %d ways to home, want one through each server", what, len(hops))
		}
	}
	// home and attic go out through each other: each comes for the other's exit alone.
	want := map[string][]string{
		"home": {"a exit", "attic exit"}, "attic": {"a exit", "b exit", "home exit"}, "a": {"attic", "home"}, "b": {"attic"},
	}
	check("nobody talks", spec, want)
	want["home"] = []string{"a", "attic exit"}
	check("a and home talk", strings.Replace(spec, "rules:", "  - [a, s, home]\n  - [a, s2, home]\nrules:", 1), want)
	want["home"], want["c"] = []string{"a exit", "attic exit", "c"}, []string{"home"}
	check("c talks to home and goes out by itself", strings.Replace(spec, "rules:", "  - [c, s, home]\nrules:", 1), want)

	cut := newFixture(t, "spec.yaml", []byte(strings.Replace(spec, "  - [attic, s]\n", "", 1)), nil)
	if _, _, err := Plan(cut.spec, cut.keys, 1, nil); err == nil || !strings.Contains(err.Error(), "no path to attic, the exit node of chain attic") {
		t.Errorf("no way to an exit: %v", err)
	}
}

// A geoip rule goes to every device, so every device names its list.
func TestDevicesNeedTheListsOfGeoIPRules(t *testing.T) {
	spec := `lists:
  - {name: dm, file: dm.geoip}
nodes:
  - {name: a, lists: [dm]}
  - {name: b}
  - name: s
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.1:4500]
    ingress: true
    egress: true
paths:
  - [a, s]
  - [b, s]
rules:
  - geoip:dm -> direct
  - default -> chain:out
chains:
  - {name: out, exit_node: s}
`
	f := newFixture(t, "spec.yaml", []byte(spec), nil)
	if _, _, err := Plan(f.spec, f.keys, 1, nil); err == nil || !strings.Contains(err.Error(), "b: rule geoip:dm -> direct needs the list") {
		t.Fatalf("err %v", err)
	}
	f = newFixture(t, "spec.yaml", []byte(strings.Replace(spec, "{name: b}", "{name: b, lists: [dm]}", 1)), nil)
	if _, err := Build(f.spec, f.keys, 1, nil); err != nil {
		t.Fatal(err)
	}
}

func TestVersions(t *testing.T) {
	f := labFixture(t)
	for _, v := range []uint64{0, netmap.MaxVersion + 1} {
		if _, err := Build(f.spec, f.keys, v, nil); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("map version %d: must be from 1 to %d", v, uint64(netmap.MaxVersion))) {
			t.Errorf("version %d: %v", v, err)
		}
	}
	if _, err := Build(f.spec, f.keys, netmap.MaxVersion, nil); err != nil {
		t.Fatal(err)
	}

	now := time.Unix(1_800_000_000, 0)
	future, err := Build(f.spec, f.keys, 1_900_000_000, nil)
	if err != nil {
		t.Fatal(err)
	}
	past, err := Build(f.spec, f.keys, 5, nil)
	if err != nil {
		t.Fatal(err)
	}
	foreign := labFixture(t)
	foreign.keys.Signing = ed25519.NewKeyFromSeed(make([]byte, 32))
	other, err := Build(foreign.spec, foreign.keys, 1_900_000_000, nil)
	if err != nil {
		t.Fatal(err)
	}
	trust := f.keys.Trust()
	for name, tt := range map[string]struct {
		previous []byte
		want     uint64
	}{
		"no map":          {nil, 1_800_000_000},
		"older map":       {past, 1_800_000_000},
		"newer map":       {future, 1_900_000_001},
		"another space's": {other, 1_800_000_000},
		"not a map":       {[]byte("junk"), 1_800_000_000},
	} {
		if got := NextVersion(now, tt.previous, trust); got != tt.want {
			t.Errorf("%s: %d, want %d", name, got, tt.want)
		}
	}
	if !bytes.Equal(trust.SigningKey, f.space.Trust().SigningKey) || !bytes.Equal(trust.RecoveryKey, f.space.Trust().RecoveryKey) || trust.SpaceID != f.space.ID {
		t.Fatal("Keys.Trust differs from the space's")
	}
}

// Names go where a member sees them and rules where a tunnel follows them: a seized
// machine tells no more than it needs.
func TestTheSwitchesSayWhatANodeLearns(t *testing.T) {
	const spec = `space: {name: home}
nodes:
  - {name: both}
  - {name: friend, ingress: true}
  - {name: lan, tunnel: false}
  - {name: tunnel, lan: false}
  - {name: neither, lan: false, tunnel: false}
  - {name: entry, lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:4500"], ingress: true, relay: true}
  - {name: exit, lan: false, tunnel: false, endpoints: ["udp://192.0.2.2:4500"], egress: true}
paths:
  - [both, entry, exit]
  - [both, entry, friend]
  - [friend, both]
  - [friend, entry, exit]
  - [lan, entry, exit]
  - [tunnel, entry, exit]
  - [neither, entry, exit]
links: [{between: [both, friend], transports: [p2p]}]
rules: [default -> chain:exit2]
chains: [{name: exit2, exit_node: exit}]
presets: {chain: exit2}
`
	_, secs, names := newFixture(t, "spec.yaml", []byte(spec), nil).sections(t, 1)
	for node, want := range map[string]struct {
		named, rules bool
		dials        []string
	}{
		"both":    {true, true, []string{"entry", "friend"}}, // friend has ingress on
		"friend":  {true, true, []string{"entry"}},
		"lan":     {true, false, []string{"entry"}},
		"tunnel":  {true, true, []string{"entry"}},
		"neither": {false, false, []string{"entry"}},
		"entry":   {false, false, []string{"exit"}},
		"exit":    {false, false, nil},
	} {
		s := secs[node]
		var dials []string
		for _, l := range s.Links {
			dials = append(dials, names[l.Peer])
		}
		if slices.Sort(dials); !slices.Equal(dials, want.dials) {
			t.Errorf("%s dials %v, want %v", node, dials, want.dials)
		}
		named := func(p netmap.Peer) bool { return p.Name != "" }
		if (s.SpaceName != "") != want.named || (s.Node.Name != "") != want.named || slices.ContainsFunc(s.Peers, named) != want.named {
			t.Errorf("%s: the space is %q to it, it is %q itself, its peers are %+v", node, s.SpaceName, s.Node.Name, s.Peers)
		}
		if (len(s.Rules) > 0) != want.rules || (len(s.Chains) > 0) != want.rules || (s.Presets.Chain != "") != want.rules {
			t.Errorf("%s has rules %v, chains %v, presets %+v", node, s.Rules, s.Chains, s.Presets)
		}
	}
	if s := secs["friend"]; len(s.Inbound) != 1 || s.Inbound[0].Transport != "p2p" || !s.Node.AcceptsInbound(s.Inbound[0]) {
		t.Errorf("friend lets in %+v", s.Inbound)
	}
}

// Inspect marks a device's link that a server with ingress off refuses: no
// map Build makes has one, but a map is read as it is.
func TestInspectMarksRefusedLinks(t *testing.T) {
	s := netmap.Section{
		MinReader: 1,
		Node:      netmap.NodeSettings{ID: netmap.NodeID{1}, Switches: netmap.Switches{Egress: true}},
		Inbound: []netmap.InboundLink{
			{Peer: netmap.NodeID{2}, WithoutIngress: true, Transport: "udp", Credential: []byte{1}},
			{Peer: netmap.NodeID{3}, Transport: "udp", Credential: []byte{2}},
		},
	}
	var b bytes.Buffer
	if err := DescribeSection(&b, s, Names{}); err != nil {
		t.Fatal(err)
	}
	out := b.String()
	for _, want := range []string{
		"ingress: off, relay: off, egress: on, lan: off, tunnel: off\nmin reader: 1\n",
		"0200000000000000, needs no ingress\n",
		"0300000000000000 (refused: ingress off)\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
}

// A transport the builder doesn't know goes into the map where the spec lists it,
// with an address or without, its settings as they are written.
func TestATransportTheBuilderDoesntKnow(t *testing.T) {
	spec := `nodes:
  - name: s
    lan: false
    tunnel: false
    endpoints:
      - udp://192.0.2.1:4500
      - {transport: pigeon, settings: "loft=${LOFT}"}
      - {transport: dove, address: "192.0.2.2:4600", settings: cote}
    ingress: true
  - {name: a}
paths:
  - [a, s]
`
	for listen, listens := range map[string]string{"": "loft=7", "    listen: [udp://0.0.0.0:4500, {transport: pigeon, settings: perch}, {transport: dove, address: '0.0.0.0:4600', settings: cote}]\n": "perch"} {
		f := newFixture(t, "spec.yaml", []byte(strings.Replace(spec, "    ingress", listen+"    ingress", 1)), map[string]string{"LOFT": "7"})
		_, secs, _ := f.sections(t, 1)
		eps := secs["a"].Links[0].Endpoints
		if len(eps) != 3 || eps[1].Transport != "pigeon" || eps[1].Address.IsValid() || string(eps[1].Settings) != "loft=7" || len(eps[1].Credential) != 32 {
			t.Errorf("endpoints %+v", eps)
		}
		if e := eps[len(eps)-1]; e.Transport != "dove" || e.Address != netip.MustParseAddrPort("192.0.2.2:4600") || string(e.Settings) != "cote" {
			t.Errorf("endpoint %+v, want the dove's", e)
		}
		s := secs["s"]
		ls := s.Node.Listeners
		if l := ls[len(ls)-1]; l.Transport != "dove" || l.Address != netip.MustParseAddrPort("0.0.0.0:4600") || string(l.Settings) != "cote" {
			t.Errorf("listener %+v, want the dove's", l)
		}
		if l := ls[1]; len(ls) != 3 || l.Transport != "pigeon" || l.Address.IsValid() || string(l.Settings) != listens {
			t.Errorf("listeners %+v, want the pigeon's with %q", ls, listens)
		}
		if !slices.ContainsFunc(s.Inbound, func(in netmap.InboundLink) bool {
			return in.Transport == "pigeon" && bytes.Equal(in.Credential, eps[1].Credential)
		}) {
			t.Errorf("inbound %+v, want the pigeon's credential", s.Inbound)
		}
	}
}

// home is behind a home router: nothing dials it but the ways that its ends open.
const homeSpec = `nodes:
  - {name: relay, lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:4500"], ingress: true, relay: true}
  - {name: home, lan: false, tunnel: false, ingress: true}
  - {name: a}
paths:
  - [a, home]
  - [a, relay, home]
links:
  - {between: [a, home], transports: [p2p]}
`

func TestAP2PLink(t *testing.T) {
	_, secs, _ := newFixture(t, "spec.yaml", []byte(homeSpec), nil).sections(t, 1)
	home := secs["home"]
	link := secs["a"].Links[0]
	if link.Peer != home.Node.ID || len(link.Endpoints) != 1 || len(home.Links) != 1 {
		t.Fatalf("links %+v, home's %+v", secs["a"].Links, home.Links)
	}
	e := link.Endpoints[0]
	if ask, err := linksettings.ParseP2PDial("", e.Credential, e.Settings); err != nil || e.Transport != "p2p" || e.Address.IsValid() || ask != home.Node.IPv4 {
		t.Errorf("endpoint %+v: %v", e, err)
	}
	if in := home.Inbound; len(in) != 1 || in[0].Peer != secs["a"].Node.ID || in[0].Transport != "p2p" || !bytes.Equal(in[0].Credential, e.Credential) {
		t.Errorf("home's inbound %+v", in)
	}

	between := "links:\n  - {between: [a, s], transports: [%s]}\n"
	_, secs, _ = newFixture(t, "spec.yaml", []byte(pairSpec+fmt.Sprintf(between, "reality, p2p, udp")), nil).sections(t, 1)
	var order []string
	for _, e := range secs["a"].Links[0].Endpoints {
		order = append(order, e.Transport)
	}
	if !slices.Equal(order, []string{"reality", "p2p", "udp"}) || len(secs["b"].Links[0].Endpoints) != 2 {
		t.Errorf("a tries %v, b %+v", order, secs["b"].Links)
	}

	// Each server leads to the other, and a has only a p2p link to both.
	loop := strings.NewReplacer("  - [a, relay, home]\n", "  - [a, relay, home]\n  - [a, home, relay]\n  - [a, relay]\n", "ingress: true}\n  - {name: a", "ingress: true, relay: true}\n  - {name: a").Replace(homeSpec) +
		"  - {between: [a, relay], transports: [p2p]}\n"
	// b is behind home, with or without a way there by the relay.
	behind := strings.NewReplacer("home, lan: false, tunnel: false, ingress: true}", "home, lan: false, tunnel: false, ingress: true, relay: true}\n  - {name: b}",
		"  - [a, relay, home]\n", "  - [a, relay, home]\n  - [b, relay, home]\n  - [b, home]\n  - [a, home, b]\n",
		"links:\n", "links:\n  - {between: [b, home], transports: [p2p]}\n").Replace(homeSpec)
	newFixture(t, "spec.yaml", []byte(strings.Replace(behind, "links:", "  - [a, relay, b]\nlinks:", 1)), nil).sections(t, 1)
	for name, test := range map[string]struct{ spec, want string }{
		"no other path to what is behind it":    {behind, "paths: a and b need another path"},
		"nothing else in the link":              {pairSpec + fmt.Sprintf(between, "p2p"), "a and s find a p2p link"},
		"no path to the server itself":          {strings.NewReplacer("  - [a, home]\n", "", "[a, home], transports: [p2p]", "[a, relay], transports: [p2p, udp]").Replace(homeSpec), "a and relay find a p2p link"},
		"a suspended link of two relays":        {strings.Replace(loop, "home], transports: [p2p]}", "home], transports: [p2p]}\n  - {between: [relay, home], suspend: true}", 1), "relay and home can't suspend their link"},
		"each needs the other":                  {loop, "a and relay find a p2p link"},
		"a server without endpoints and no p2p": {strings.Replace(homeSpec, "links:\n  - {between: [a, home], transports: [p2p]}\n", "", 1), "neither a nor home has endpoints"},
	} {
		f := newFixture(t, "spec.yaml", []byte(test.spec), nil)
		if _, _, err := Plan(f.spec, f.keys, 1, nil); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestALinksSuspendIsItsDialers(t *testing.T) {
	const links = "  - {between: [phone, s2], suspend: false}\n  - {between: [s1, a], transports: [udp], suspend: true}\n  - {between: [b, s1], transports: [udp]}\n"
	_, secs, _ := newFixture(t, "spec.yaml", []byte(cutSpec+"links:\n"+links), nil).sections(t, 1)
	for node, want := range map[string]string{"phone": "false", "a": "true", "b": "none"} {
		got, l := "none", secs[node].Links[0]
		if l.Suspend != nil {
			got = strconv.FormatBool(*l.Suspend)
		}
		if got != want || len(l.Endpoints) != 1 {
			t.Errorf("%s: %s, want %s, by %+v", node, got, want, l.Endpoints)
		}
	}
}

const twoDevices = `nodes:
  - {name: relay, lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:4500"], ingress: true, relay: true}
  - {name: b}
  - {name: a}
paths:
  - [a, b]
  - [a, relay, b]
links:
  - {between: [a, b], transports: [p2p]}
`

// Of two devices the first in nodes dials, and both know the other for a device.
func TestAP2PLinkBetweenDevices(t *testing.T) {
	_, secs, _ := newFixture(t, "spec.yaml", []byte(twoDevices), nil).sections(t, 1)
	a, b, relay := secs["a"], secs["b"], secs["relay"]
	to := func(s netmap.Section, peer netmap.NodeID) (eps []netmap.Endpoint) {
		for _, l := range s.Links {
			if l.Peer == peer {
				eps = append(eps, l.Endpoints...)
			}
		}
		return eps
	}
	dials := to(b, a.Node.ID)
	if len(dials) != 1 || len(to(a, b.Node.ID)) != 0 {
		t.Fatalf("b dials %+v, a %+v", dials, to(a, b.Node.ID))
	}
	if ask, err := linksettings.ParseP2PDial("", dials[0].Credential, dials[0].Settings); err != nil || ask != a.Node.IPv4 {
		t.Errorf("b asks %v (%v), want a's address in the space", ask, err)
	}
	if in := a.Inbound; len(in) != 1 || in[0].Peer != b.Node.ID || !in[0].WithoutIngress || !bytes.Equal(in[0].Credential, dials[0].Credential) {
		t.Errorf("a's inbound %+v", in)
	}
	for name, s := range map[string]netmap.Section{"a": a, "b": b, "relay": relay} {
		for _, p := range s.Peers {
			if p.Sleeps != (p.ID != relay.Node.ID) {
				t.Errorf("%s: peer %+v", name, p)
			}
			if name != "relay" && p.Sleeps && !slices.Equal(p.Paths, []netmap.Path{{FirstHop: p.ID}, {FirstHop: relay.Node.ID}}) {
				t.Errorf("%s reaches the other by %+v", name, p.Paths)
			}
		}
	}

	for name, test := range map[string]struct{ spec, want string }{
		"no way without it": {strings.Replace(twoDevices, "  - [a, relay, b]\n", "", 1), "b and a find a p2p link"},
		"no link":           {strings.Replace(twoDevices, "links:\n  - {between: [a, b], transports: [p2p]}\n", "", 1), "neither a nor b has endpoints"},
		"through a device":  {strings.Replace(twoDevices, "  - [a, b]\n", "  - [a, b]\n  - [a, b, relay]\n", 1), "b has relay off, so no path goes through it"},
	} {
		if _, err := ParseSpec("spec.yaml", []byte(test.spec), nil); err != nil {
			if !strings.Contains(err.Error(), test.want) {
				t.Errorf("%s: %v", name, err)
			}
			continue
		}
		f := newFixture(t, "spec.yaml", []byte(test.spec), nil)
		if _, _, err := Plan(f.spec, f.keys, 1, nil); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// No server: b and a reach each other through two members' machines, which let them in.
const homesOnly = `space: {stun: ["192.0.2.9:3478"], nostr: ["wss://192.0.2.9"]}
nodes:
  - {name: h1, ingress: true, relay: true}
  - {name: h2, tunnel: false, ingress: true, relay: true, link_mtu: 1400}
  - {name: a}
  - {name: b}
paths:
  - [a, h1]
  - [b, h2]
  - [h1, h2]
  - [a, h1, h2]
  - [b, h2, h1]
  - [a, h1, h2, b]
links:
  - {between: [a, h1], transports: [p2p]}
  - {between: [b, h2], transports: [p2p]}
  - {between: [h1, h2], transports: [p2p]}
`

func TestASpaceOfMembersMachinesAlone(t *testing.T) {
	_, secs, _ := newFixture(t, "spec.yaml", []byte(homesOnly), nil).sections(t, 1)
	id := func(name string) netmap.NodeID { return secs[name].Node.ID }
	for from, to := range map[string]string{"a": "h1", "b": "h2", "h1": "h2"} { // who lets others in is dialed
		if l := secs[from].Links; len(l) != 1 || l[0].Peer != id(to) {
			t.Errorf("%s dials %+v, want %s", from, l, to)
		}
	}
	if len(secs["h2"].Links) > 0 {
		t.Errorf("h2 dials %+v", secs["h2"].Links)
	}
	for name, s := range secs {
		if !slices.Equal(s.Outside.STUN, []netip.AddrPort{netip.MustParseAddrPort("192.0.2.9:3478")}) || len(s.Outside.NostrRelays) != 1 {
			t.Errorf("%s turns to %+v", name, s.Outside)
		}
		for _, p := range s.Peers {
			if letsIn := p.ID == id("h1") || p.ID == id("h2"); p.Sleeps == letsIn {
				t.Errorf("%s: peer %+v", name, p)
			}
		}
	}
	h2 := secs["h2"]
	if i := slices.IndexFunc(h2.Routes, func(r netmap.Route) bool { return r.Destination == id("a") }); i < 0 || !slices.Equal(h2.Routes[i].NextHops, []netmap.NodeID{id("h1")}) {
		t.Errorf("h2 relays by %+v", h2.Routes)
	}
	if got, want := secs["a"].Node.MaxOverlayMTU, uint32(linksettings.OverlayMTU(linksettings.P2P, 1400)); got != want { //nolint:gosec // an MTU
		t.Errorf("a's packets are up to %d, want %d, for the link between the relays", got, want)
	}

	for name, test := range map[string]struct{ from, to, want string }{
		"no STUN":                {`stun: ["192.0.2.9:3478"], `, "", "a and h1 find a p2p link"},
		"no Nostr relay":         {`, nostr: ["wss://192.0.2.9"]`, "", "a and h1 find a p2p link"},
		"a list":                 {"nodes:\n", "lists:\n  - {name: dm, file: dm.blob}\nnodes:\n", "hands them on"},
		"a link's ends no peers": {"  - [h1, h2]\n", "", "h1 and h2 find a p2p link"},
		"nobody lets in":         {"  - [a, h1]\n", "  - [a, h1]\n  - [a, b]\n", "neither a nor b has endpoints"},
	} {
		f := newFixture(t, "spec.yaml", []byte(strings.Replace(homesOnly, test.from, test.to, 1)), nil)
		if _, _, err := Plan(f.spec, f.keys, 1, nil); err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
	both := strings.NewReplacer("  - [a, h1]\n", "  - [a, h1]\n  - [a, b]\n", "links:\n", "links:\n  - {between: [a, b], transports: [p2p]}\n")
	f := newFixture(t, "spec.yaml", []byte(both.Replace(homesOnly)), nil)
	if _, _, err := Plan(f.spec, f.keys, 1, nil); err != nil { // through h1 and h2 they ask each other
		t.Error(err)
	}
}

// A link's network MTU in the map is the smaller link_mtu of its two
// ends, on the dialer's endpoints and the listener's inbound link alike;
// a link of nodes that set none leaves it 0, the transport's default.
func TestLinksTakeTheSmallerLinkMTUOfTheirEnds(t *testing.T) {
	spec := `nodes:
  - name: s
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.1:4500, reality://192.0.2.1:443]
    reality: {target: 192.0.2.80:443, server_names: [www.example.net]}
    ingress: true
    link_mtu: 1450
  - {name: a, link_mtu: 1400}
  - {name: b, link_mtu: 1500}
  - {name: c}
paths:
  - [a, s]
  - [b, s]
  - [c, s]
`
	f := newFixture(t, "spec.yaml", []byte(spec), nil)
	_, secs, _ := f.sections(t, 1)
	for dev, want := range map[string]uint32{"a": 1400, "b": 1450, "c": 1450} {
		for _, l := range secs[dev].Links {
			for _, e := range l.Endpoints {
				if e.LinkMTU != want {
					t.Errorf("%s's %s endpoint: link MTU %d, want %d", dev, e.Transport, e.LinkMTU, want)
				}
			}
		}
		id := f.keys.Nodes[dev].ID
		for _, in := range secs["s"].Inbound {
			if in.Peer == id && in.LinkMTU != want {
				t.Errorf("s's %s link from %s: link MTU %d, want %d", in.Transport, dev, in.LinkMTU, want)
			}
		}
	}
	f = newFixture(t, "spec.yaml", []byte(strings.ReplaceAll(spec, "link_mtu: 1450", "egress: false")), nil)
	_, secs, _ = f.sections(t, 1)
	if e := secs["c"].Links[0].Endpoints[0]; e.LinkMTU != 0 {
		t.Errorf("c's link, neither end setting link_mtu: %d, want 0", e.LinkMTU)
	}
}

// Relaying is explicit: a node inside a path needs relay: true, and its
// section then has the switch on and its routes; a node only at paths'
// ends has neither.
func TestRelayIsExplicit(t *testing.T) {
	spec := `nodes:
  - {name: a}
  - {name: b}
  - name: s1
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.1:4500]
    ingress: true
    relay: ${S1_RELAY}
  - name: s2
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.2:4500]
    ingress: true
    relay: true
paths:
  - [a, s1, b]
  - [b, s2]
`
	off := map[string]string{"S1_RELAY": "false"}
	if _, err := ParseSpec("spec.yaml", []byte(spec), func(k string) (string, bool) { v, ok := off[k]; return v, ok }); err == nil ||
		!strings.Contains(err.Error(), "spec.yaml:17:9: s1 has relay off, so no path goes through it") {
		t.Fatalf("a path through s1 with relay off: err %v", err)
	}

	f := newFixture(t, "spec.yaml", []byte(spec), map[string]string{"S1_RELAY": "true"})
	contents, names, err := Plan(f.spec, f.keys, 1, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range contents.Recipients {
		n := r.Section.Node
		switch name := names[n.ID]; name {
		case "s1":
			if !n.Relay || len(r.Section.Routes) == 0 {
				t.Errorf("s1: relay %v, %d routes; want relay and routes", n.Relay, len(r.Section.Routes))
			}
		case "s2":
			if !n.Relay || len(r.Section.Routes) != 0 {
				t.Errorf("s2: relay %v, %d routes; want relay as written, no routes", n.Relay, len(r.Section.Routes))
			}
		case "a", "b":
			if n.Relay {
				t.Errorf("%s: relay on a member's node", name)
			}
		default:
			t.Errorf("unknown recipient %v", n.ID)
		}
	}
}

// Two chains with exits of their own, and a third only device b is allowed.
const chainsSpec = `nodes:
  - {name: a}
  - {name: b, chains: [exit3]}
  - name: entry
    lan: false
    tunnel: false
    endpoints: [reality://192.0.2.1:443]
    reality: {target: 192.0.2.80:443, server_names: [www.example.net]}
    ingress: true
    relay: true
  - name: middle
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.2:4500]
    relay: true
  - name: exit2
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.3:4500]
    egress: true
  - name: exit1
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.4:4500]
    egress: true
  - name: exit3
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.5:4500]
    egress: true
paths:
  - [a, entry, middle, exit2]
  - [b, entry, middle, exit2]
  - [a, entry, exit1]
  - [b, entry, exit1]
  - [a, entry, exit3]
  - [b, entry, exit3]
rules:
  - cidr:203.0.113.0/24 -> chain:exit1
  - default -> direct
chains:
  - {name: exit2, exit_node: exit2}
  - {name: exit1, exit_node: exit1}
  - {name: exit3, exit_node: exit3}
presets:
  chain: exit2
`

func chainNames(s netmap.Section) []string {
	var out []string
	for _, c := range s.Chains {
		out = append(out, c.Name)
	}
	return out
}

// A seized device gives away only the exits it uses: nothing in its section says
// that another one exists, and that exit doesn't know the device either.
func TestADeviceGetsOnlyItsChains(t *testing.T) {
	f := newFixture(t, "spec.yaml", []byte(chainsSpec), nil)
	_, secs, _ := f.sections(t, 1)
	for dev, want := range map[string][]string{"a": {"exit2", "exit1"}, "b": {"exit2", "exit1", "exit3"}} {
		if got := chainNames(secs[dev]); !slices.Equal(got, want) {
			t.Errorf("%s has chains %v, want %v", dev, got, want)
		}
	}
	section := func(name string) []byte { return fmt.Appendf(nil, "%+v", secs[name]) }
	// How many of a node's id, key and two addresses a section holds.
	mentions := func(in, of string) int {
		found := 0
		k, n, text := f.keys.Nodes[of], secs[of].Node, section(in)
		for _, v := range []any{k.ID, k.WireGuard, n.IPv4, n.IPv6} {
			if bytes.Contains(text, fmt.Appendf(nil, "%+v", v)) {
				found++
			}
		}
		return found
	}
	for _, c := range []struct {
		in, of string
		want   int
	}{{"a", "exit3", 0}, {"exit3", "a", 0}, {"b", "exit3", 4}, {"exit3", "b", 4}, {"a", "middle", 0}, {"a", "exit2", 4}} {
		if got := mentions(c.in, c.of); got != c.want {
			t.Errorf("%s's section holds %d of %s's id, key and addresses, want %d", c.in, got, c.of, c.want)
		}
	}
	if bytes.Contains(section("a"), []byte("192.0.2.5")) {
		t.Error("a's section has exit3's address")
	}
	if p := secs["middle"].Peers; len(p) != 0 {
		t.Errorf("the middle relay has WireGuard peers: %v", p)
	}
}

// A member may pick what the device's exits name, after its usual exit, and no
// other chain it has; without a usual exit there is nothing to pick.
func TestTheExitsADeviceOffers(t *testing.T) {
	for name, c := range map[string]struct {
		device, presets string
		exits, chains   []string
	}{
		"named":              {"exits: [exit3, exit1]", "chain: exit2", []string{"exit2", "exit3", "exit1"}, []string{"exit2", "exit1", "exit3"}},
		"none named":         {"chains: [exit3]", "chain: exit2", []string{"exit2"}, []string{"exit2", "exit1", "exit3"}},
		"the usual one too":  {"exits: [exit3, exit2]", "chain: exit2", []string{"exit2", "exit3"}, []string{"exit2", "exit1", "exit3"}},
		"an exit of its own": {"exit: exit3, exits: [exit2]", "chain: exit2", []string{"exit3", "exit2"}, []string{"exit2", "exit1", "exit3"}},
		"no usual one":       {"exits: [exit3]", "", nil, []string{"exit1"}},
		"tunnel off":         {"tunnel: false, exits: [exit3]", "chain: exit2", nil, nil},
	} {
		spec := strings.NewReplacer("{name: a}", "{name: a, "+c.device+"}", "\n  chain: exit2", "\n  "+c.presets).Replace(chainsSpec)
		_, secs, _ := newFixture(t, "spec.yaml", []byte(spec), nil).sections(t, 1)
		if a := secs["a"]; !slices.Equal(a.Presets.Exits, c.exits) || !slices.Equal(chainNames(a), c.chains) {
			t.Errorf("%s: exits %v of chains %v, want %v of %v", name, a.Presets.Exits, chainNames(a), c.exits, c.chains)
		}
	}
}

// Both ends try a fallback last, and the dialer's map says what it is.
func TestAFallbackComesLast(t *testing.T) {
	_, sections, _ := newFixture(t, "spec.yaml", []byte(editSpec+`
links:
  - {between: [server-1, laptop], transports: [reality], fallback: [udp]}
`), map[string]string{"ADDR": "192.0.2.10"}).sections(t, 1)
	tried := func(device string) (out []string) {
		for _, e := range sections[device].Links[0].Endpoints {
			out = append(out, fmt.Sprint(e.Transport, " ", e.FallbackOnly))
		}
		return out
	}
	if got := tried("laptop"); !slices.Equal(got, []string{"reality false", "udp true"}) {
		t.Errorf("laptop tries %v", got)
	}
	if got := tried("phone"); !slices.Equal(got, []string{"udp false", "reality false"}) {
		t.Errorf("phone tries %v", got)
	}
}

// A transport by the egress interface is marked in the map of the node that dials. One
// that the link has off stays off.
func TestATransportByTheEgressInterface(t *testing.T) {
	spec := strings.NewReplacer("relay: true}", "relay: true, link_mtu: 1300}", "address: '192.0.2.2:443'", "address: '192.0.2.2:80'").Replace(twoServers)
	for order, want := range map[string]string{
		"transports: [reality, udp], by_egress_interface: [reality]":      "reality true, udp false",
		"transports: [udp], by_egress_interface: [reality, udp]":          "udp true",
		"transports: [udp], fallback: [reality], by_egress_interface: []": "udp false, reality false",
	} {
		_, sections, _ := newFixture(t, "spec.yaml", []byte(spec+"  - {between: [b, a], "+order+"}\n"), nil).sections(t, 1)
		var got []string
		for _, e := range sections["a"].Links[0].Endpoints {
			got = append(got, fmt.Sprint(e.Transport, " ", e.ByEgressInterface))
		}
		if got := strings.Join(got, ", "); got != want {
			t.Errorf("%s: %s, want %s", order, got, want)
		}
	}
}

// A preset's chain reaches the devices of a space that has no rules of its own.
func TestPresetsNeedNoSpaceRules(t *testing.T) {
	spec := strings.Replace(chainsSpec, "rules:\n  - cidr:203.0.113.0/24 -> chain:exit1\n  - default -> direct\n", "", 1)
	_, secs, _ := newFixture(t, "spec.yaml", []byte(spec), nil).sections(t, 1)
	if got := chainNames(secs["a"]); !slices.Equal(got, []string{"exit2"}) || secs["a"].Presets.Chain != "exit2" {
		t.Errorf("a has chains %v, presets %+v", got, secs["a"].Presets)
	}
}

// Both ends of a path keep to what the servers' links between them carry: a
// relay drops a longer packet without a word back.
func TestPathEndsKnowTheMTUOfTheServersLinks(t *testing.T) {
	_, secs, _ := newFixture(t, "spec.yaml", []byte(chainsSpec), nil).sections(t, 1)
	for name, want := range map[string]uint32{"a": 1280, "entry": 0, "middle": 0, "exit2": 1280, "exit1": 0} {
		if got := secs[name].Node.MaxOverlayMTU; got != want {
			t.Errorf("%s: %d, want %d", name, got, want)
		}
	}
	narrow := strings.Replace(chainsSpec, "udp://192.0.2.3:4500]", "udp://192.0.2.3:4500]\n    link_mtu: 1400", 1)
	_, secs, _ = newFixture(t, "spec.yaml", []byte(narrow), nil).sections(t, 1)
	if got := secs["a"].Node.MaxOverlayMTU; got != 1220 {
		t.Errorf("a with a narrower last link: %d, want 1220", got)
	}
	if got := secs["exit2"].Node.MaxOverlayMTU; got != 1280 {
		t.Errorf("exit2, whose own link is the narrower one: %d, want 1280", got)
	}
}

// With broadcasts on, the members' computers that talk to each other hear each other: no
// server, no phone, and nobody that only comes for an exit.
func TestWhoHearsWhom(t *testing.T) {
	const spec = `nodes:
  - {name: s, lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:4500"], ingress: true, relay: true, egress: true}
  - {name: a}
  - {name: b}
  - {name: c, tunnel: false}
  - {name: my-phone}
  - {name: galaxy, defaults: {apps: [org.example.app]}}
  - {name: home, egress: true}
paths:
  - [a, s]
  - [home, s]
  - [a, s, b]
  - [a, s, c]
  - [a, s, my-phone]
  - [a, s, galaxy]
  - [b, s, c]
rules:
  - default -> chain:home
chains:
  - {name: home, exit_node: home}
`
	all := map[string][]string{"a": {"b", "c"}, "b": {"a", "c"}, "c": {"a", "b"}}
	for space, want := range map[string]map[string][]string{"broadcasts: true": all, "broadcasts: false": nil, "name: example": nil} {
		f := newFixture(t, "spec.yaml", []byte("space: {"+space+"}\n"+spec), nil)
		_, secs, names := f.sections(t, 1)
		for name, sec := range secs {
			var got []string
			for _, p := range sec.Peers {
				if p.Hears {
					got = append(got, names[p.ID])
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, want[name]) {
				t.Errorf("%s: %s and %q hear each other, want %q", space, name, got, want[name])
			}
		}
	}
	if _, err := ParseSpec("spec.yaml", []byte("space: {broadcasts: everywhere}\n"+spec), nil); err == nil {
		t.Error("broadcasts that are neither true nor false are taken")
	}
}
