package devmap

import (
	"reflect"
	"slices"
	"testing"

	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

// The computer is linked to near and, for a chain it has no use for, to far. Behind near
// are inner and, over it, last; alone hangs on far, which forwards nothing.
const telemetrySpec = `nodes:
  - {name: near, lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:4500"], ingress: true, relay: true, egress: true}
  - {name: far, lan: false, tunnel: false, endpoints: ["udp://192.0.2.2:4500"], ingress: true, egress: true}
  - {name: inner, lan: false, tunnel: false, endpoints: ["udp://192.0.2.3:4500"], ingress: true, relay: true}
  - {name: last, lan: false, tunnel: false, endpoints: ["udp://192.0.2.4:4500"], egress: true}
  - {name: alone, lan: false, tunnel: false, endpoints: ["udp://192.0.2.5:4500"], egress: true}
  - {name: computer}
  - {name: phone}
paths:
  - [computer, near]
  - [computer, far]
  - [phone, near]
  - [phone, near, inner, last]
  - [phone, far]
  - [far, alone]
rules:
  - default -> chain:out
chains:
  - {name: out, exit_node: near}
  - {name: other, exit_node: far}
`

func (b *builder) planned(computer string) map[string]netmap.Section {
	b.t.Helper()
	secrets := NewSecrets(b.f.keys.Space, day0, nil)
	secrets.computer = b.f.keys.Nodes[computer].ID
	c, names, err := Plan(b.f.spec, b.f.keys, 1, secrets)
	if err != nil {
		b.t.Fatal(err)
	}
	all := map[string]netmap.Section{}
	for _, r := range c.Recipients {
		all[names[r.Section.Node.ID]] = r.Section
	}
	return all
}

func peersOf(b *builder, s netmap.Section) (names []string) {
	for _, p := range s.Peers {
		names = append(names, b.f.keys.nameOf(p.ID))
	}
	slices.Sort(names)
	return names
}

func TestTheAdminsComputerHasAPathToWhoTellsIt(t *testing.T) {
	b := newBuilder(t)
	b.spec(telemetrySpec)
	without, with := b.planned(""), b.planned("computer")
	if got := peersOf(b, without["computer"]); !slices.Equal(got, []string{"near"}) {
		t.Fatalf("before: %v", got)
	}
	if got, want := peersOf(b, with["computer"]), []string{"far", "inner", "last", "near"}; !slices.Equal(got, want) {
		t.Errorf("the computer's peers: %v, want %v", got, want)
	}
	if !reflect.DeepEqual(with["computer"].Chains, without["computer"].Chains) || !reflect.DeepEqual(with["computer"].Presets, without["computer"].Presets) ||
		!reflect.DeepEqual(with["computer"].Rules, without["computer"].Rules) {
		t.Error("the computer's exits changed")
	}
	if !reflect.DeepEqual(peersOf(b, with["phone"]), peersOf(b, without["phone"])) {
		t.Error("the phone got a peer")
	}
	for name, was := range without {
		for _, r := range was.Routes {
			if !slices.ContainsFunc(with[name].Routes, func(o netmap.Route) bool { return reflect.DeepEqual(o, r) }) {
				t.Errorf("%s: the route to %s changed", name, b.f.keys.nameOf(r.Destination))
			}
		}
	}
}

// The way to c over a would have b send some of the phone's packets for the computer to a.
func TestAPathForTelemetryMovesNobodysRoute(t *testing.T) {
	b := newBuilder(t)
	b.spec(`nodes:
  - {name: a, lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:4500"], ingress: true, relay: true}
  - {name: b, lan: false, tunnel: false, endpoints: ["udp://192.0.2.2:4500"], ingress: true, relay: true}
  - {name: c, lan: false, tunnel: false, endpoints: ["udp://192.0.2.3:4500"], ingress: true, relay: true}
  - {name: d, lan: false, tunnel: false, endpoints: ["udp://192.0.2.4:4500"], egress: true}
  - {name: computer}
  - {name: phone}
paths:
  - [computer, a]
  - [phone, b, computer]
  - [phone, b, a, d]
  - [a, b, c]
`)
	without, with := b.planned(""), b.planned("computer")
	if got, want := peersOf(b, with["computer"]), []string{"a", "b", "c", "d", "phone"}; !slices.Equal(got, want) {
		t.Errorf("the computer's peers: %v, want %v", got, want)
	}
	for name, was := range without {
		for _, r := range was.Routes {
			if !slices.ContainsFunc(with[name].Routes, func(o netmap.Route) bool { return reflect.DeepEqual(o, r) }) {
				t.Errorf("%s: the route to %s changed", name, b.f.keys.nameOf(r.Destination))
			}
		}
	}
}

func TestTheAppsKeyIsInTheMapOfWhoTellsIt(t *testing.T) {
	b := newBuilder(t)
	b.spec(telemetrySpec)
	build(b, day0)
	key := func() netmap.NodePrivateKey {
		s, err := readSecrets(b.opts.KeysDir+"/"+SecretsFile, b.f.keys.Space, day0)
		if err != nil {
			t.Fatal(err)
		}
		return s.appKey
	}
	first := key()
	m, err := netmap.Verify(readFile(t, b.opts.Out), b.f.space.Trust())
	if err != nil {
		t.Fatal(err)
	}
	for name, k := range b.f.nodes {
		if b.f.spec.node(name) < 0 {
			continue
		}
		s, err := m.Open(k.Map)
		if err != nil {
			t.Fatal(err)
		}
		if n := s.Node; (n.Ingress || n.Relay || n.Egress) != (s.TelemetryKey == first.Public()) {
			t.Errorf("%s: telemetry key %v", name, s.TelemetryKey)
		}
	}
	build(b, day0.Add(31*day)) // which replaces the links' secrets
	if key() != first {
		t.Error("the next map has another key")
	}
}

// Commands and join links make maps without a word on who the admin is.
func TestTheNextMapKeepsTheComputersPaths(t *testing.T) {
	b := newBuilder(t)
	b.spec(telemetrySpec)
	b.opts.Computer = b.f.keys.Nodes["computer"].ID
	build(b, day0)
	b.opts.Computer = netmap.NodeID{}
	build(b, day0.Add(day))
	m, err := netmap.Verify(readFile(t, b.opts.Out), b.f.space.Trust())
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.Open(b.f.nodes["computer"].Map)
	if err != nil {
		t.Fatal(err)
	}
	if got := peersOf(b, s); !slices.Contains(got, "inner") {
		t.Errorf("the computer's peers: %v", got)
	}
}
