package devmap

import (
	"slices"
	"strings"
	"testing"
)

const deviceSpec = `nodes:
  - {name: in-1, lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:4500"], ingress: true, relay: true}
  - {name: in-2, lan: false, tunnel: false, endpoints: ["udp://192.0.2.2:4500"], ingress: true, relay: true}
  - {name: mid, lan: false, tunnel: false, endpoints: ["udp://192.0.2.3:4500"], relay: true}
  - {name: out, lan: false, tunnel: false, endpoints: ["udp://192.0.2.4:4500"], egress: true}
  - {name: alone, lan: false, tunnel: false, endpoints: ["udp://192.0.2.5:4500"], ingress: true, egress: true}
  - {name: a}
  - {name: b}
  - {name: c, chains: [spare]}
  - {name: quiet, lan: false}
paths:
  - [a, in-1, [mid, in-2], out]
  - [b, in-2, out]
  - [quiet, in-1, [mid, in-2], out]
  - [c, alone]
  - [c, in-2, out]
  # - [c, in-1]

# the rules
rules: [default -> chain:exit2]
chains:
  - {name: exit2, exit_node: out}
  - {name: spare, exit_node: alone}
`

func parseDeviceSpec(t *testing.T, text string) *Spec {
	t.Helper()
	s, err := ParseSpec("spec.yaml", []byte(text), nil)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestAddedDevicesPaths(t *testing.T) {
	for _, tc := range []struct {
		server      string
		tunnel      bool
		settings    string
		paths       []string
		unreachable []string
	}{
		// The exit both ways in-1 has to it, devices of in-1 directly and of in-2
		// through it; nothing leads to one whose lan is off.
		{"in-1", true, "", []string{"[new, in-1]", "[new, in-1, mid, out]", "[new, in-1, in-2, out]", "[new, in-1, a]", "[new, in-1, in-2, b]", "[new, in-1, in-2, c]"}, nil},
		{"in-1", false, "tunnel: false", []string{"[new, in-1]", "[new, in-1, a]", "[new, in-1, in-2, b]", "[new, in-1, in-2, c]"}, nil},
		// A server that doesn't relay, and is the exit of another chain.
		{"alone", false, "tunnel: false", []string{"[new, alone]"}, []string{"a", "b", "c"}},
	} {
		s := parseDeviceSpec(t, deviceSpec)
		got, unreachable, err := s.AddDevice(Device{Name: "new", Server: tc.server, LAN: true, Tunnel: tc.tunnel})
		if err != nil {
			t.Errorf("%s: %v", tc.server, err)
			continue
		}
		var added []string
		for line := range strings.Lines(got.Source) {
			if !strings.Contains(deviceSpec, line) {
				added = append(added, strings.TrimPrefix(strings.TrimSpace(line), "- "))
			}
		}
		want := []string{"name: new"}
		if tc.settings != "" {
			want = append(want, tc.settings)
		}
		if want = append(want, tc.paths...); !slices.Equal(added, want) || !slices.Equal(unreachable, tc.unreachable) {
			t.Errorf("%s: added %q, not reached %q\nwant %q, %q", tc.server, added, unreachable, want, tc.unreachable)
		}
		f := newFixture(t, "spec.yaml", []byte(got.Source), nil)
		if _, _, err := Plan(f.spec, f.keys, 1, nil); err != nil {
			t.Errorf("%s: no map can be built: %v", tc.server, err)
		}
	}
}

// Its server is its only way to a map, so the map has to keep the path to it.
func TestAnAddedDeviceKeepsItsServerAsAPeer(t *testing.T) {
	text := strings.Replace(deviceSpec, "ingress: true, egress: true}", "ingress: true, egress: true, relay: true}", 1)
	text = strings.Replace(text, "  - [c, alone]\n", "  - [c, alone]\n  - [a, alone, out]\n", 1)
	for _, tunnel := range []bool{true, false} {
		s := parseDeviceSpec(t, text)
		got, _, err := s.AddDevice(Device{Name: "new", Server: "alone", LAN: true, Tunnel: tunnel})
		if err != nil {
			t.Fatal(err)
		}
		_, sections, names := newFixture(t, "spec.yaml", []byte(got.Source), nil).sections(t, 1)
		var peers []string
		for _, p := range sections["new"].Peers {
			peers = append(peers, names[p.ID])
		}
		if !slices.Contains(peers, "alone") {
			t.Errorf("tunnel %t: peers %v", tunnel, peers)
		}
	}
}

// A longer way to c than to b makes s2 send packets of b to s3, which does not know b.
func TestAnAddedDevicesWaysAreTheShortest(t *testing.T) {
	const text = `nodes:
  - {name: s1, lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:4500"], ingress: true, relay: true}
  - {name: s3, lan: false, tunnel: false, endpoints: ["udp://192.0.2.3:4500"], ingress: true, relay: true}
  - {name: s2, lan: false, tunnel: false, endpoints: ["udp://192.0.2.2:4500"], ingress: true, relay: true}
  - {name: x}
  - {name: b}
  - {name: c}
paths:
  - [x, s3, s2, c]
  - [x, s1, s2]
  - [x, s1, s3]
  - [b, s2]
`
	got, _, err := parseDeviceSpec(t, text).AddDevice(Device{Name: "new", Server: "s1", LAN: true})
	if err != nil {
		t.Fatal(err)
	}
	f := newFixture(t, "spec.yaml", []byte(got.Source), nil)
	if _, _, err := Plan(f.spec, f.keys, 1, nil); err != nil {
		t.Error(err)
	}
}

func TestAddDeviceKeepsTheText(t *testing.T) {
	s := parseDeviceSpec(t, deviceSpec)
	got, _, err := s.AddDevice(Device{Name: "new", Server: "in-2", LAN: false, Tunnel: true})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(deviceSpec, "lan: false}\n", "lan: false}\n  - name: new\n    lan: false\n", 1)
	want = strings.Replace(want, "  # - [c, in-1]\n", "  # - [c, in-1]\n  - [new, in-2]\n  - [new, in-2, out]\n", 1)
	if got.Source != want {
		t.Errorf("got\n%s\nwant\n%s", got.Source, want)
	}
	// The last key of the file, without a line end, and lists that aren't indented.
	text := "paths:\n- [a, s]\n# nodes\nnodes:\n- {name: a}\n- {name: s, lan: false, tunnel: false, ingress: true, endpoints: [\"udp://192.0.2.1:1\"]}"
	got, _, err = parseDeviceSpec(t, text).AddDevice(Device{Name: "new", Server: "s", LAN: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(text, "s]\n", "s]\n- [new, s]\n", 1) + "\n- name: new\n  tunnel: false\n"; got.Source != want {
		t.Errorf("got\n%s\nwant\n%s", got.Source, want)
	}
}

func TestDevicesThatCantBeAdded(t *testing.T) {
	for want, tc := range map[string]struct {
		text string
		d    Device
	}{
		"has a node a already": {deviceSpec, Device{Name: "a", Server: "in-1", LAN: true}},
		"has no server in-9":   {deviceSpec, Device{Name: "new", Server: "in-9", LAN: true}},
		"has ingress off":      {deviceSpec, Device{Name: "new", Server: "mid", LAN: true}},
		"no way from alone":    {deviceSpec, Device{Name: "new", Server: "alone", Tunnel: true}},
		"no default exit":      {strings.Replace(deviceSpec, "chain:exit2]", "direct]", 1), Device{Name: "new", Server: "in-2", Tunnel: true}},
	} {
		if _, _, err := parseDeviceSpec(t, tc.text).AddDevice(tc.d); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}

// homeAndExit is a home computer that others join at, beside a server that is the exit.
const homeAndExit = `space: {name: home, stun: ["192.0.2.7:3478"], nostr: ["wss://192.0.2.17"]}
nodes:
  - {name: home, ingress: true, exit: out}
  - {name: out, lan: false, tunnel: false, endpoints: ["udp://192.0.2.4:4500"], ingress: true, relay: true, egress: true}
paths:
  - [home, out]
chains: [{name: out, exit_node: out}]
rules: [default -> direct]
`

func TestADeviceJoinsAtAHomeComputerBesideAnExit(t *testing.T) {
	relays := strings.Replace(homeAndExit, "name: home, ingress: true,", "name: home, ingress: true, relay: true,", 1)
	for _, tc := range []struct {
		name, text  string
		lan, tunnel bool
		paths       int // the device's
	}{
		{"LAN", homeAndExit, true, false, 1},
		{"LAN at a relay", relays, true, false, 1},
		{"both at a relay", relays, true, true, 2},
	} {
		s := parseDeviceSpec(t, tc.text)
		d := Device{Name: "new", Server: "home", LAN: tc.lan, Tunnel: tc.tunnel}
		if tc.tunnel {
			d.Exit = "out"
		}
		got, unreachable, err := s.AddDevice(d)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		if len(got.Paths) != len(s.Paths)+tc.paths || len(unreachable) > 0 {
			t.Errorf("%s: not reached %q\n%s", tc.name, unreachable, got.Source)
		}
		f := newFixture(t, "spec.yaml", []byte(got.Source), nil)
		if _, _, err := Plan(f.spec, f.keys, 1, nil); err != nil {
			t.Errorf("%s: no map can be built: %v", tc.name, err)
		}
	}
}

// What NoWayOut finds is what AddDevice refuses.
func TestNoWayOut(t *testing.T) {
	const site = "rules: [domain-suffix:example.com -> chain:far, default -> chain:exit2]"
	far := strings.NewReplacer("rules: [default -> chain:exit2]", site, "chains:\n", "chains:\n  - {name: far, exit_node: alone}\n").Replace(deviceSpec)
	for _, tc := range []struct{ text, server, exit, want string }{
		{homeAndExit, "home", "out", "out"},
		{strings.Replace(homeAndExit, "ingress: true, exit", "ingress: true, relay: true, exit", 1), "home", "out", ""},
		{homeAndExit, "out", "out", ""},
		{homeAndExit, "out", "home", "home"}, // it lets nothing out
		{deviceSpec, "in-1", "out", ""},
		{far, "in-1", "out", "alone"}, // a site's exit
	} {
		s := parseDeviceSpec(t, tc.text)
		if got := s.NoWayOut(tc.server, tc.exit); got != tc.want {
			t.Errorf("%s to %s: %q, want %q", tc.server, tc.exit, got, tc.want)
		}
		if _, _, err := s.AddDevice(Device{Name: "new", Server: tc.server, LAN: true, Tunnel: true, Exit: tc.exit}); (err != nil) != (tc.want != "") {
			t.Errorf("%s to %s: %v", tc.server, tc.exit, err)
		}
	}
}
