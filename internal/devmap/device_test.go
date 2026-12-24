package devmap

import (
	"slices"
	"strings"
	"testing"
)

const deviceSpec = `nodes:
  - {name: in-1, kind: server, endpoints: ["udp://192.0.2.1:4500"], ingress: true, relay: true}
  - {name: in-2, kind: server, endpoints: ["udp://192.0.2.2:4500"], ingress: true, relay: true}
  - {name: mid, kind: server, endpoints: ["udp://192.0.2.3:4500"], relay: true}
  - {name: out, kind: server, endpoints: ["udp://192.0.2.4:4500"], egress: true}
  - {name: alone, kind: server, endpoints: ["udp://192.0.2.5:4500"], ingress: true, egress: true}
  - {name: a, kind: device}
  - {name: b, kind: device}
  - {name: c, kind: device, chains: [spare]}
  - {name: quiet, kind: device, overlay: false}
paths:
  - [a, in-1, [mid, in-2], out]
  - [b, in-2, out]
  - [quiet, in-1, [mid, in-2], out]
  - [c, alone]
  - [c, in-2, out]
  # - [c, in-1]

# the rules
rules: [default -> chain:nl]
chains:
  - {name: nl, exit: out}
  - {name: spare, exit: alone}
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
		// through it; nothing leads to one whose overlay is off.
		{"in-1", true, "", []string{"[new, in-1]", "[new, in-1, mid, out]", "[new, in-1, in-2, out]", "[new, in-1, a]", "[new, in-1, in-2, b]", "[new, in-1, in-2, c]"}, nil},
		{"in-1", false, "tunnel: false", []string{"[new, in-1]", "[new, in-1, a]", "[new, in-1, in-2, b]", "[new, in-1, in-2, c]"}, nil},
		// A server that doesn't relay, and is the exit of another chain.
		{"alone", false, "tunnel: false", []string{"[new, alone]"}, []string{"a", "b", "c"}},
	} {
		s := parseDeviceSpec(t, deviceSpec)
		got, unreachable, err := s.AddDevice(Device{Name: "new", Server: tc.server, Overlay: true, Tunnel: tc.tunnel})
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
		want := []string{"name: new", "kind: device"}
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
		got, _, err := s.AddDevice(Device{Name: "new", Server: "alone", Overlay: true, Tunnel: tunnel})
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
  - {name: s1, kind: server, endpoints: ["udp://192.0.2.1:4500"], ingress: true, relay: true}
  - {name: s3, kind: server, endpoints: ["udp://192.0.2.3:4500"], ingress: true, relay: true}
  - {name: s2, kind: server, endpoints: ["udp://192.0.2.2:4500"], ingress: true, relay: true}
  - {name: x, kind: device}
  - {name: b, kind: device}
  - {name: c, kind: device}
paths:
  - [x, s3, s2, c]
  - [x, s1, s2]
  - [x, s1, s3]
  - [b, s2]
`
	got, _, err := parseDeviceSpec(t, text).AddDevice(Device{Name: "new", Server: "s1", Overlay: true})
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
	got, _, err := s.AddDevice(Device{Name: "new", Server: "in-2", Overlay: false, Tunnel: true})
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(deviceSpec, "overlay: false}\n", "overlay: false}\n  - name: new\n    kind: device\n    overlay: false\n", 1)
	want = strings.Replace(want, "  # - [c, in-1]\n", "  # - [c, in-1]\n  - [new, in-2]\n  - [new, in-2, out]\n", 1)
	if got.Source != want {
		t.Errorf("got\n%s\nwant\n%s", got.Source, want)
	}
	// The last key of the file, without a line end, and lists that aren't indented.
	text := "paths:\n- [a, s]\n# nodes\nnodes:\n- {name: a, kind: device}\n- {name: s, kind: server, ingress: true, endpoints: [\"udp://192.0.2.1:1\"]}"
	got, _, err = parseDeviceSpec(t, text).AddDevice(Device{Name: "new", Server: "s", Overlay: true})
	if err != nil {
		t.Fatal(err)
	}
	if want := strings.Replace(text, "s]\n", "s]\n- [new, s]\n", 1) + "\n- name: new\n  kind: device\n  tunnel: false\n"; got.Source != want {
		t.Errorf("got\n%s\nwant\n%s", got.Source, want)
	}
}

func TestDevicesThatCantBeAdded(t *testing.T) {
	for want, tc := range map[string]struct {
		text string
		d    Device
	}{
		"has a node a already":        {deviceSpec, Device{Name: "a", Server: "in-1", Overlay: true}},
		"has no server in-9":          {deviceSpec, Device{Name: "new", Server: "in-9", Overlay: true}},
		"has ingress off":             {deviceSpec, Device{Name: "new", Server: "mid", Overlay: true}},
		"no way from alone":           {deviceSpec, Device{Name: "new", Server: "alone", Tunnel: true}},
		"no default exit":             {strings.Replace(deviceSpec, "chain:nl]", "direct]", 1), Device{Name: "new", Server: "in-2", Tunnel: true}},
		"one item a line, each after": {"nodes: [{name: a, kind: device}, {name: s, kind: server, ingress: true, endpoints: [\"udp://192.0.2.1:1\"]}]\npaths:\n  - [a, s]\n", Device{Name: "new", Server: "s", Overlay: true}},
	} {
		if _, _, err := parseDeviceSpec(t, tc.text).AddDevice(tc.d); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want %q, got %v", want, err)
		}
	}
}
