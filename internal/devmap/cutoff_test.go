package devmap

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// Two servers that aren't peers: device a carries maps between them. phone has
// one server, exit is reached through s1, and nothing reaches c.
const cutSpec = `nodes:
  - {name: s1, lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:4500"], ingress: true, relay: true}
  - {name: s2, lan: false, tunnel: false, endpoints: ["udp://192.0.2.2:4500"], ingress: true, relay: true}
  - {name: exit, lan: false, tunnel: false, endpoints: ["udp://192.0.2.3:4500"], egress: true}
  - {name: a}
  - {name: b}
  - {name: phone}
  - {name: c}
paths:
  - [a, s1]
  - [a, s2]
  - [b, s1]
  - [phone, s2]
  - [a, s1, exit]
`

const realityOnlySpec = `nodes:
  - name: s
    lan: false
    tunnel: false
    endpoints: [reality://192.0.2.1:443]
    reality: {target: 192.0.2.80:443, server_names: [www.example.net]}
    ingress: true
  - {name: a}
  - {name: b}
paths:
  - [a, s]
  - [b, s]
`

const pigeonSpec = `nodes:
  - name: s
    lan: false
    tunnel: false
    endpoints: [{transport: pigeon, settings: loft-7}]
    ingress: true
  - {name: a}
paths:
  - [a, s]
`

// homeWithUDP's home can be dialed, and is only by a.
var homeWithUDP = strings.NewReplacer("{name: home, lan: false, tunnel: false,", `{name: home, lan: false, tunnel: false, endpoints: ["udp://192.0.2.2:4500"],`, "  - [a, relay, home]\n", "  - [a, relay]\n", "[p2p]", "[p2p, udp]").Replace(homeSpec)

// refused are the names in the error's list, in order; nil if err is nil.
func refused(t *testing.T, err error) []string {
	t.Helper()
	if err == nil {
		return nil
	}
	var names []string
	for _, m := range regexp.MustCompile(`(?m)^  (\S+) `).FindAllStringSubmatch(err.Error(), -1) {
		names = append(names, m[1])
	}
	if names == nil {
		t.Fatalf("refused for another reason: %v", err)
	}
	return names
}

func TestAMapThatCutsNodesOff(t *testing.T) {
	const s1, s2, exit = "192.0.2.1:4500", "192.0.2.2:4500", "192.0.2.3:4500"
	for _, tt := range []struct {
		name    string
		spec    string
		replace []string // old, new, …
		cut     []string
		mention string // what the message has to name
	}{
		{name: "nothing changes", spec: cutSpec},
		{"a device's only server moves", cutSpec, []string{s2, "192.0.2.9:4500"}, []string{"s2", "phone"}, "s2"},
		{"a server gets one more address", cutSpec, []string{`"udp://` + s2 + `"`, `"udp://192.0.2.9:4500", "udp://` + s2 + `"`}, nil, ""},
		{"a server beside others moves", cutSpec, []string{s1, "192.0.2.9:4500"}, []string{"s1", "exit", "b"}, "s1"},
		{"a relayed server moves", cutSpec, []string{exit, "192.0.2.9:4500"}, []string{"exit"}, "exit"},
		{"the space falls into two", cutSpec, []string{"  - [a, s2]\n", ""}, []string{"s2", "phone"}, "s2"},
		{"the only server leaves", cutSpec, []string{"  - {name: s2, lan: false, tunnel: false, endpoints: [\"udp://" + s2 + "\"], ingress: true, relay: true}\n", "", "  - [a, s2]\n", "", "[phone, s2]", "[phone, s1]"}, []string{"phone"}, "s2"},
		{"a device leaves", cutSpec, []string{"  - {name: b}\n", "", "  - [b, s1]\n", ""}, nil, ""},
		{"the device between two servers leaves", cutSpec, []string{"  - {name: a}\n", "", "  - [a, s1]\n", "", "  - [a, s2]\n", "", "  - [a, s1, exit]\n", ""}, []string{"s2", "exit", "phone"}, "a"},
		{"a device is added first", cutSpec, []string{"nodes:\n", "nodes:\n  - {name: new}\n", "paths:\n", "paths:\n  - [new, s1]\n"}, nil, ""},
		{"a device's address in the space changes", cutSpec, []string{"nodes:\n", "space: {ipv4: 100.64.0.0/10}\nnodes:\n", "{name: phone}", "{name: phone, ipv4: 100.64.0.77}"}, []string{"phone"}, "ipv4: 100.106.230.6"},
		{"two linked servers swap places", cutSpec + "  - [s1, s2]\n", []string{"{name: s1,", "{name: s2,", s1, s2, "{name: s2,", "{name: s1,", s2, s1}, nil, ""},
		{"reality: another name", realityOnlySpec, []string{"[www.example.net]", "[www.example.com]"}, []string{"a", "b"}, "s"},
		{"reality: one more name", realityOnlySpec, []string{"[www.example.net]", "[www.example.net, www.example.com]"}, nil, ""},
		{"reality: a new name first, unknown to the old map", realityOnlySpec, []string{"[www.example.net]", "[www.example.com, www.example.net]"}, []string{"a", "b"}, "s"},
		{"reality: the old name goes at once", strings.Replace(realityOnlySpec, "[www.example.net]", "[www.example.net, www.example.com]", 1), []string{"[www.example.net, www.example.com]", "[www.example.com]"}, []string{"a", "b"}, "s"},
		{"a path between two servers carries nothing", cutSpec + "  - [s1, s2]\n", []string{"  - [a, s2]\n", ""}, []string{"s2", "phone"}, "s2"},
		{"reality beside udp: another name", strings.Replace(realityOnlySpec, "[reality:", "[udp://192.0.2.1:4500, reality:", 1), []string{"[www.example.net]", "[www.example.com]"}, nil, ""},
		{"a transport without an address: other settings", pigeonSpec, []string{"loft-7", "loft-8"}, []string{"a"}, "settings"},
		{"a transport without an address: one more endpoint", pigeonSpec, []string{"endpoints: [", "endpoints: [udp://192.0.2.1:4500, "}, nil, ""},
		{"an address changes beside a transport without one", strings.Replace(pigeonSpec, "endpoints: [", "endpoints: [udp://192.0.2.1:4500, ", 1), []string{"192.0.2.1", "192.0.2.9"}, []string{"a"}, "address"},
		{"the same, listed after it", strings.Replace(pigeonSpec, "loft-7}", "loft-7}, udp://192.0.2.1:4500", 1), []string{"192.0.2.1", "192.0.2.9"}, []string{"a"}, "address"},
		{"an unknown transport: another address", strings.Replace(pigeonSpec, "settings", "address: '192.0.2.1:4600', settings", 1), []string{"192.0.2.1", "192.0.2.9"}, []string{"a"}, "address"},
		{"an unknown transport with an address: other settings", strings.Replace(pigeonSpec, "settings", "address: '192.0.2.1:4600', settings", 1), []string{"loft-7", "loft-8"}, []string{"a"}, "settings"},
		{"a transport of a link goes", pairSpec, []string{"paths:", "links: [{between: [s, a], transports: [udp]}]\npaths:"}, nil, ""},
		{"a link turns to the other transport", pairSpec + "links: [{between: [a, s], transports: [udp]}]\n", []string{"[udp]", "[reality]"}, []string{"a"}, "transport"},
		{"a p2p link is added", pairSpec, []string{"paths:", "links: [{between: [s, a], transports: [p2p, udp]}]\npaths:"}, nil, ""},
		{"only one stays, without its server", pairSpec, []string{pairSpec, "nodes: [{name: a}]\n"}, nil, ""},
		{"only one stays, without the home computer it met", homesSpec, []string{homesSpec, "nodes: [{name: a}]\n"}, nil, ""},
		{"only the p2p link of a link stays", homeWithUDP, []string{"[p2p, udp]", "[p2p]", "  - [a, home]\n", "  - [a, home]\n  - [a, relay, home]\n"}, []string{"home"}, "a"},
		{"a p2p link goes", homeSpec, []string{"  - [a, home]\n", "", "links:\n  - {between: [a, home], transports: [p2p]}\n", ""}, nil, ""},
		{"the only link of a home computer goes", homesSpec, []string{"  - [a, s]\n", "", "links:\n  - {between: [a, s], transports: [p2p]}\n", ""}, []string{"a"}, "link to s"},
		{"home computers get other Nostr relays", homesSpec, []string{"192.0.2.17", "192.0.2.18"}, []string{"a"}, "Nostr"},
		{"home computers get one more Nostr relay", homesSpec, []string{`["wss://192.0.2.17"]`, `["wss://192.0.2.18", "wss://192.0.2.17"]`}, nil, ""},
		{"a home computer gets an address too", homesSpec, []string{"tunnel: false, ingress: true}", `lan: false, tunnel: false, ingress: true, endpoints: ["udp://192.0.2.1:4500"]}`, "[p2p]", "[p2p, udp]"}, nil, ""},
		{"home computers get other STUN servers", homesSpec, []string{"192.0.2.7:3478", "192.0.2.6:3478"}, nil, ""},
		{"a device with an exit loses its only path", strings.Replace(realityOnlySpec, "ingress: true", "ingress: true\n    egress: true", 1) + "rules: [default -> chain:x]\nchains: [{name: x, exit_node: s}]\n", []string{"  - [b, s]\n", ""}, []string{"b"}, "path"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			b := newBuilder(t)
			b.spec(tt.spec)
			if _, err := b.at(day0, false, false); err != nil {
				t.Fatal(err)
			}
			mapBefore, file := readFile(t, b.opts.Out), b.file()
			b.spec(strings.NewReplacer(tt.replace...).Replace(tt.spec))
			ahead, err := LookAhead(b.f.spec, b.f.keys, b.opts.KeysDir, day0.Add(day))
			if err != nil {
				t.Fatal(err)
			}
			var foreseen []string
			for _, c := range ahead.CutOff {
				foreseen = append(foreseen, c.Name)
			}
			if !slices.Equal(foreseen, tt.cut) {
				t.Errorf("foreseen %v, want %v", foreseen, tt.cut)
			}
			_, err = b.at(day0.Add(day), false, false)
			if got := refused(t, err); !slices.Equal(got, tt.cut) {
				t.Fatalf("cut off %v, want %v: %v", got, tt.cut, err)
			}
			if err == nil {
				return
			}
			if !strings.Contains(err.Error(), tt.mention) {
				t.Errorf("no word of %q: %v", tt.mention, err)
			}
			if !bytes.Equal(mapBefore, readFile(t, b.opts.Out)) || !bytes.Equal(file, b.file()) {
				t.Error("the refused build changed a file")
			}

			// Only its own flag forces it, and the next map is compared with
			// the forced one.
			if _, err := b.at(day0.Add(day), true, true); err == nil {
				t.Error("a forced rotation cut nodes off")
			}
			b.opts.AllowCutOff = true
			built, err := b.at(day0.Add(day), false, false)
			if err != nil || !slices.Equal(built.CutOff, tt.cut) {
				t.Fatalf("forced: cut off %v, %v", built.CutOff, err)
			}
			b.opts.AllowCutOff = false
			if _, err := b.at(day0.Add(2*day), false, false); err != nil {
				t.Errorf("the same spec after the forced map: %v", err)
			}
		})
	}
}

// The maps go out from the admin's computer: without a server it is the others that are cut
// off from it, but for those that find it by themselves.
func TestTheLastServerGoes(t *testing.T) {
	const s = `  - {name: s, lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:4500"], ingress: true}` + "\n"
	const spec = `space: {name: home, stun: ["192.0.2.7:3478"], nostr: ["wss://192.0.2.17"]}
nodes:
  - {name: home, ingress: true}
` + s + `  - {name: phone}
  - {name: far, ingress: true}
  - {name: tablet}
links: [{between: [phone, home], transports: [p2p]}, {between: [tablet, far], transports: [p2p]}]
paths:
  - [phone, home]
  - [tablet, far]
  - [home, s]
  - [far, s]
`
	without := strings.NewReplacer(s, "", "  - [home, s]\n", "", "  - [far, s]\n", "")
	for _, tt := range []struct {
		name, computer, next string
		cut                  []string
	}{
		{"from the home computer", "home", without.Replace(spec), []string{"far", "tablet"}},
		{"from nobody knows where", "", without.Replace(spec), []string{"home", "phone", "far", "tablet"}},
		{"from a phone, which the home computer never asks", "phone", without.Replace(spec), []string{"home", "far", "tablet"}},
		{"another stays alone", "home", "nodes: [{name: far}]\n", []string{"far"}},
		{"a server stays without the computer", "home", strings.Replace(spec, "  - [home, s]\n", "", 1), []string{"home", "phone"}},
		{"a server stays without the computer, a phone", "phone", strings.Replace(spec, "  - [home, s]\n", "", 1), []string{"home", "phone"}},
	} {
		b := newBuilder(t)
		b.spec(spec)
		if tt.computer != "" {
			b.opts.Computer = b.f.keys.Nodes[tt.computer].ID
		}
		if _, err := b.at(day0, false, false); err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		b.spec(tt.next)
		if _, err := b.at(day0.Add(day), false, false); !slices.Equal(refused(t, err), tt.cut) {
			t.Errorf("%s: want %v cut off: %v", tt.name, tt.cut, err)
		}
	}
}

// Of two servers, the first in the spec dials.
func TestServersThatSwapPlacesAreCutOff(t *testing.T) {
	x := `  - {name: x, lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:4500"]}` + "\n"
	y := `  - {name: y, lan: false, tunnel: false, endpoints: ["udp://192.0.2.2:4500"], ingress: true, relay: true}` + "\n"
	rest := "  - {name: d}\npaths:\n  - [d, y, x]\n  - [d, y]\n"
	b := newBuilder(t)
	b.spec("nodes:\n" + x + y + rest)
	if _, err := b.at(day0, false, false); err != nil {
		t.Fatal(err)
	}
	b.spec("nodes:\n" + y + x + rest)
	if _, err := b.at(day0.Add(day), false, false); !slices.Equal(refused(t, err), []string{"x"}) {
		t.Errorf("want x cut off: %v", err)
	}
}

func TestAServerMovesInTwoMaps(t *testing.T) {
	b := newBuilder(t)
	const old, moved = `"udp://192.0.2.2:4500"`, `"udp://192.0.2.9:4500"`
	for _, endpoints := range []string{old, moved + ", " + old, moved} {
		b.spec(strings.Replace(cutSpec, old, endpoints, 1))
		if _, err := b.at(day0, false, false); err != nil {
			t.Fatalf("%s: %v", endpoints, err)
		}
	}
}

// Nodes keep their addresses in the space when one before them leaves, and
// neither that one nor a node with new keys counts as cut off.
func TestRemovedAndReissuedNodesStopNothing(t *testing.T) {
	b := newBuilder(t)
	b.build(day0)
	b.spec(strings.NewReplacer("  - {name: a}\n", "", "  - [a, s]\n", "").Replace(pairSpec))
	built, err := b.at(day0.Add(day), false, false)
	if err != nil || !slices.Equal(built.Removed, []string{"a"}) {
		t.Fatalf("removed %v, %v", built.Removed, err)
	}
	b.spec(pairSpec)
	b.reissue("a")
	if built, err := b.at(day0.Add(2*day), false, false); err != nil || len(built.Removed) != 0 {
		t.Errorf("a is back: removed %v, %v", built.Removed, err)
	}
	b.reissue("a")
	if built, err := b.at(day0.Add(3*day), false, false); err != nil || len(built.Removed) != 0 {
		t.Errorf("new keys for a: removed %v, %v", built.Removed, err)
	}
	b.reissue("s")
	if _, err := b.at(day0.Add(4*day), false, false); !slices.Equal(refused(t, err), []string{"a", "b"}) {
		t.Errorf("new keys for the only server: %v", err)
	}
}

func TestASecretsFileWithoutTheLastMapStopsNothing(t *testing.T) {
	b := newBuilder(t)
	b.build(day0)
	path := filepath.Join(b.opts.KeysDir, SecretsFile)
	data := regexp.MustCompile(`(?s),\s*"last-map": .*\}`).ReplaceAll(b.file(), []byte("}"))
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	b.spec(strings.ReplaceAll(pairSpec, "192.0.2.1:", "192.0.2.9:"))
	if _, err := b.at(day0.Add(day), false, false); err != nil {
		t.Error(err)
	}

	bad := regexp.MustCompile(`(?s)"paths": \[.*\]`).ReplaceAll(b.file(), []byte(`"paths": [[]]`))
	if err := os.WriteFile(path, bad, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := b.at(day0.Add(day), false, false); err == nil {
		t.Error("read a file with an empty path")
	}
}
