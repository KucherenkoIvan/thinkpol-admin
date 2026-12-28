package devmap

import (
	"errors"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

const twoServers = `nodes:
  - {name: a, lan: false, tunnel: false, relay: true}
  - name: b
    lan: false
    tunnel: false
    ingress: true
    link_mtu: 1420
    endpoints: ['udp://192.0.2.2:443', 'reality://192.0.2.2:443', {transport: pigeon, address: '192.0.2.2:443'}]
    reality: {target: 192.0.2.80:443, server_names: [www.example.net]}
paths:
  - [a, b]
links:
`

func TestSpecErrorsNameTheirLocation(t *testing.T) {
	const nodes = "nodes:\n  - name: s\n    lan: false\n    tunnel: false\n    endpoints: [udp://192.0.2.1:4500]\n    ingress: true\n  - {name: d}\n"
	const entryList = "nodes:\n  - {name: d}\n  - {name: s1, lan: false, tunnel: false, ingress: true, relay: true}\n  - {name: s2, lan: false, tunnel: false, ingress: true}\n" +
		"  - {name: s3, lan: false, tunnel: false, relay: true}\n  - {name: x, lan: false, tunnel: false, egress: true}\n"
	tests := []struct {
		name, spec string
		want       []string
	}{
		{"syntax", "nodes: [\n", []string{"spec.yaml:1:"}},
		{"unknown field", "nodes:\n  - name: a\n    colour: red\n", []string{`spec.yaml:3:5: unknown field "colour"`}},
		{"unknown top-level field", "nodez: []\n", []string{`spec.yaml:1:1: unknown field "nodez"`}},
		{"node without a name", "nodes:\n  - {}\n", []string{"spec.yaml:2:5: node without a name"}},
		{"bad name", "nodes:\n  - name: Dev_A\n", []string{`spec.yaml:2:11: node name "Dev_A"`}},
		{"reserved name", "nodes:\n  - name: space\n", []string{`spec.yaml:2:11: node name "space" is reserved`}},
		{"duplicate name", "nodes:\n  - name: a\n  - name: a\n", []string{`spec.yaml:3:11: node "a" is declared twice`}},
		{"kind", "nodes:\n  - name: a\n    kind: server\n", []string{`spec.yaml:3:5: unknown field "kind"`}},
		{"name is a list", "nodes:\n  - name: [a]\n", []string{"spec.yaml:2:11: expected a single value"}},
		{"ipv4 network not a network address", "space:\n  ipv4: 100.64.1.1/24\n" + nodes, []string{"spec.yaml:2:9: space ipv4 100.64.1.1/24 is not a network address (100.64.1.0/24 is)"}},
		{"ipv4 network outside cgnat", "space:\n  ipv4: 10.0.0.0/8\n" + nodes, []string{"spec.yaml:2:9: space ipv4 10.0.0.0/8 is not inside 100.64.0.0/10"}},
		{"ipv6 network not a /48", "space:\n  ipv6: fd00::/64\n" + nodes, []string{"spec.yaml:2:9: space ipv6 fd00::/64 is not a /48 inside fd00::/8"}},
		{"ipv6 network not ULA", "space:\n  ipv6: 2001:db8::/48\n" + nodes, []string{"is not a /48 inside fd00::/8"}},
		{"fixed ipv4 outside", "space:\n  ipv4: 100.64.0.0/24\nnodes:\n  - name: a\n    ipv4: 100.64.1.1\n", []string{"spec.yaml:5:11: a: ipv4 100.64.1.1 is not a host address in 100.64.0.0/24"}},
		{"fixed ipv4 is the network", "space: {ipv4: 100.64.0.0/24}\nnodes:\n  - name: a\n    ipv4: 100.64.0.0\n", []string{"spec.yaml:4:11: a: ipv4 100.64.0.0 is not a host address"}},
		{"fixed ipv4 taken", "space: {ipv4: 100.64.0.0/24}\nnodes:\n  - name: a\n    ipv4: 100.64.0.9\n  - name: b\n    ipv4: 100.64.0.9\n", []string{"spec.yaml:6:11: b: ipv4 100.64.0.9 is taken by a"}},
		{"fixed ipv4 without network", "nodes:\n  - name: a\n    ipv4: 100.64.0.9\n", []string{"spec.yaml:3:11: a: a fixed ipv4 needs the space's ipv4 network"}},
		{"fixed ipv6 without network", "nodes:\n  - name: a\n    ipv6: fd00::9\n", []string{"spec.yaml:3:11: a: a fixed ipv6 needs the space's ipv6 network"}},
		{"endpoint host name", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints:\n      - udp://relay.example.com:4500\n", []string{`spec.yaml:6:9: a: endpoint "udp://relay.example.com:4500": "relay.example.com:4500" is not an IP literal`}},
		{"endpoint without transport", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [192.0.2.1:4500]\n", []string{"spec.yaml:5:17: a: endpoint \"192.0.2.1:4500\": write transport://ip:port"}},
		{"link_mtu too small", "nodes:\n  - name: a\n    link_mtu: 500\n", []string{`spec.yaml:3:15: a: link_mtu "500": want 756 to 65535`}},
		{"link_mtu not a number", "nodes:\n  - name: a\n    link_mtu: big\n", []string{`spec.yaml:3:15: a: link_mtu "big": want 756 to 65535`}},
		{"link_mtu leaves udp less than the overlay's minimum", "nodes:\n  - name: a\n    link_mtu: 755\n", []string{`spec.yaml:3:15: a: link_mtu "755": want 756 to 65535`}},
		{"endpoint unknown transport", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [tcp://192.0.2.1:4500]\n", []string{`unknown transport "tcp" (known: reality, udp`}},
		{"mistyped transport", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [realty://192.0.2.1:443]\n", []string{`spec.yaml:5:17: a: endpoint "realty://192.0.2.1:443": unknown transport "realty" (known: reality, udp`}},
		{"a known transport written as an unknown one", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [{transport: udp}]\n", []string{`spec.yaml:5:18: a: endpoint of udp: write udp://ip:port`}},
		{"an unknown transport at a host name", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [{transport: pigeon, address: 'relay.example.com:4600'}]\n", []string{`spec.yaml:5:18: a: endpoint "relay.example.com:4600"`, "is not an IP literal"}},
		{"no address and no transport", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [{settings: x}]\n", []string{`spec.yaml:5:18: transport is missing`}},
		{"no address, twice", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [{transport: pigeon}, {transport: pigeon, settings: x}]\n", []string{`endpoint pigeon:// is listed twice`}},
		{"endpoint unspecified", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [udp://0.0.0.0:4500]\n", []string{"spec.yaml:5:17: a: endpoint udp://0.0.0.0:4500 has no address to dial"}},
		{"endpoint zone", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: ['udp://[fe80::1%eth0]:4500']\n", []string{"no zones"}},
		{"endpoint mapped", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: ['udp://[::ffff:192.0.2.1]:4500']\n", []string{"not IPv4-mapped IPv6"}},
		{"endpoint port 0", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [udp://192.0.2.1:0]\n", []string{"port 0"}},
		{"endpoint twice", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints:\n      - udp://192.0.2.1:4500\n      - udp://192.0.2.1:4500\n", []string{"spec.yaml:7:9: a: endpoint udp://192.0.2.1:4500 is listed twice"}},
		{"endpoint without listener", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [udp://192.0.2.1:4500]\n    listen: []\n", []string{"spec.yaml:2:5: a: endpoint udp://192.0.2.1:4500 has no udp listener of its address family"}},
		{"endpoint without listener of its family", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: ['udp://[2001:db8::1]:4500']\n    listen: [udp://0.0.0.0:4500]\n", []string{"spec.yaml:6:14: a: endpoint udp://[2001:db8::1]:4500 has no udp listener of its address family"}},
		{"reality endpoints without settings", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [reality://192.0.2.1:443]\n", []string{"spec.yaml:2:5: a: reality endpoints need reality: {target: ip:port, server_names: [...]}"}},
		{"reality settings without endpoints", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [udp://192.0.2.1:4500]\n    reality: {target: 192.0.2.9:443, server_names: [www.example.net]}\n", []string{"spec.yaml:6:15: a: reality settings without reality endpoints"}},
		{"reality without a target", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [reality://192.0.2.1:443]\n    reality: {server_names: [www.example.net]}\n", []string{"spec.yaml:6:15: a: reality: target is missing"}},
		{"reality target a host name", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [reality://192.0.2.1:443]\n    reality: {target: www.example.net:443, server_names: [www.example.net]}\n", []string{"spec.yaml:6:23: a: reality target: ", "nodes never resolve names"}},
		{"reality target unspecified", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [reality://192.0.2.1:443]\n    reality: {target: 0.0.0.0:443, server_names: [www.example.net]}\n", []string{"spec.yaml:6:23: a: reality target: ", "no address or port"}},
		{"reality without server names", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [reality://192.0.2.1:443]\n    reality: {target: 192.0.2.9:443}\n", []string{"spec.yaml:6:15: a: reality: server_names is missing"}},
		{"reality server name twice", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: [reality://192.0.2.1:443]\n    reality: {target: 192.0.2.9:443, server_names: [x.example.net, x.example.net]}\n", []string{`a: reality: server name "x.example.net" is listed twice`}},
		{"reality without endpoints", "nodes:\n  - name: a\n    reality: {target: 192.0.2.9:443, server_names: [www.example.net]}\n", []string{"spec.yaml:3:15: a: reality settings without reality endpoints"}},
		{"unset variable", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: ['udp://${NOPE}:4500']\n", []string{"spec.yaml:5:17: ${NOPE} is not set"}},
		{"malformed variable", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    endpoints: ['udp://${1X}:4500']\n", []string{"spec.yaml:5:17: malformed variable"}},
		{"path of one", nodes + "paths:\n  - [d]\n", []string{"spec.yaml:9:5: a path needs at least two nodes"}},
		{"path not a list", nodes + "paths:\n  - d > s\n", []string{"spec.yaml:9:5: a path is a list of node names"}},
		{"path unknown node", nodes + "paths:\n  - [d, x]\n", []string{`spec.yaml:9:9: unknown node "x"`}},
		{"path repeats a node", nodes + "paths:\n  - [d, s, d]\n", []string{"spec.yaml:9:12: d appears twice in one path"}},
		{"a path's end is a list", nodes + "paths:\n  - [d, [s]]\n", []string{"spec.yaml:9:9: a path's end is one node"}},
		{"empty list in a path", nodes + "paths:\n  - [d, [], s]\n", []string{"spec.yaml:9:9: an empty list of nodes"}},
		{"every member is checked", entryList + "paths:\n  - [d, [s1, s2, s3], x]\n", []string{
			"spec.yaml:8:14: s2 has relay off", "spec.yaml:8:18: s3 has ingress off, so d can't connect to it"}},
		{"a member twice", entryList + "paths:\n  - [d, [s1, s1], x]\n", []string{"spec.yaml:8:14: s1 appears twice in one path"}},
		{"fastest past the entries", entryList + "paths:\n  - [d, s1, {fastest: [s2]}, x]\n", []string{"spec.yaml:8:14: fastest is for the hop right after a member's node"}},
		{"fastest from a server", entryList + "paths:\n  - [x, {fastest: [s1, s2]}, d]\n", []string{"spec.yaml:8:10: fastest is for the hop right after a member's node"}},
		{"fastest of none", entryList + "paths:\n  - [d, {fastest: []}, x]\n", []string{"spec.yaml:8:10: an empty list of nodes"}},
		{"a list under another key", entryList + "paths:\n  - [d, {nearest: [s1, s2]}, x]\n", []string{`unknown field "nearest"`}},
		{"a list holds a path written before", entryList + "paths:\n  - [d, s1, x]\n  - [d, [s1], x]\n", []string{"spec.yaml:9:5: same path as line 8"}},
		{"path through a member's node", nodes + "  - name: e\npaths:\n  - [s, d, e]\n", []string{"spec.yaml:10:9: d has relay off, so no path goes through it"}},
		{"path through a server without relay", nodes + "  - name: e\npaths:\n  - [d, s, e]\n", []string{"spec.yaml:10:9: s has relay off, so no path goes through it"}},
		{"relay not a boolean", "nodes:\n  - name: s\n    lan: false\n    tunnel: false\n    relay: on\n", []string{`spec.yaml:5:12: s: relay "on" is neither true nor false`}},
		{"path through a relay at home that lets nobody in", nodes + "  - {name: h, relay: true}\n  - {name: e}\npaths:\n  - [d, h, e]\n", []string{"spec.yaml:11:9: h has ingress off, so d can't connect to it"}},
		{"same path twice", nodes + "paths:\n  - [d, s]\n  - [d, s]\n", []string{"spec.yaml:10:5: same path as line 9"}},
		{"same path reversed", nodes + "paths:\n  - [d, s]\n  - [s, d]\n", []string{"spec.yaml:10:5: same path as line 9, reversed"}},
		{"list without a name", "lists:\n  - file: ru.geoip\n" + nodes, []string{"spec.yaml:2:5: list without a name"}},
		{"list without a file", "lists:\n  - name: ru\n" + nodes, []string{"spec.yaml:2:5: list ru: file is missing"}},
		{"bad list name", "lists:\n  - {name: RU_1, file: x}\n" + nodes, []string{`spec.yaml:2:12: list name "RU_1": use 1-32`}},
		{"list twice", "lists:\n  - {name: ru, file: a}\n  - {name: ru, file: b}\n" + nodes, []string{`spec.yaml:3:12: list "ru" is declared twice`}},
		{"list field", "lists:\n  - {name: ru, file: a, kind: geoip}\n" + nodes, []string{`unknown field "kind"`}},
		{"node names an unknown list", "nodes:\n  - name: d\n    lists: [ru]\n", []string{`spec.yaml:3:13: d: unknown list "ru"`}},
		{"node names a list twice", "lists:\n  - {name: ru, file: a}\nnodes:\n  - name: d\n    lists: [ru, ru]\n", []string{`spec.yaml:5:17: d: list "ru" is named twice`}},
		{"ingress not a boolean", "nodes:\n  - name: s\n    lan: false\n    tunnel: false\n    ingress: yes\n", []string{`spec.yaml:5:14: s: ingress "yes" is neither true nor false`}},
		{"egress not a boolean", "nodes:\n  - name: s\n    lan: false\n    tunnel: false\n    egress: [true]\n", []string{"spec.yaml:5:13: expected a single value"}},
		{"egress with lan and tunnel on", "nodes:\n  - name: d\n    egress: true\n", []string{"spec.yaml:3:13: d: egress needs a node that runs closed off, so with lan: false and tunnel: false"}},
		{"egress with tunnel on", "nodes:\n  - name: d\n    egress: true\n    lan: false\n", []string{"spec.yaml:3:13: d: egress needs a node that runs closed off"}},
		{"a member's node dials one with ingress off", "nodes:\n  - {name: s, lan: false, tunnel: false, endpoints: ['udp://192.0.2.1:4500']}\n  - {name: d}\npaths:\n  - [d, s]\n  - [s, d]\n",
			[]string{"spec.yaml:5:9: s has ingress off, so d can't connect to it", "spec.yaml:6:6: s has ingress off, so d can't connect to it"}},
		{"a hidden node beside one without ingress, relay and egress", "nodes:\n  - {name: s, lan: false, tunnel: false, relay: true}\n  - {name: e, lan: false, tunnel: false, endpoints: ['udp://192.0.2.1:4500']}\npaths:\n  - [e, s]\n",
			[]string{"spec.yaml:5:9: s has ingress off, so e can't connect to it"}},
		{"space name not a label", "space:\n  name: Home\n" + nodes, []string{`spec.yaml:2:9: space name "Home"`}},
		// Node names are overlay names, checked once (netmap.CheckLabel,
		// by keyfile.CheckName): a name no overlay name can take is refused with
		// or without a space name.
		{"node name with a trailing dash", "nodes:\n  - name: d-\n", []string{"spec.yaml:2:11: node name \"d-\""}},
		{"rule unparsable", nodes + "rules:\n  - everything -> direct\n", []string{"spec.yaml:9:5: rule:"}},
		{"rule with an unknown chain", nodes + "rules:\n  - default -> chain:nl\n", []string{"spec.yaml:9:5: rule default -> chain:nl: no chain nl"}},
		{"rule with an undeclared list", nodes + "rules:\n  - geoip:ru -> direct\n  - default -> block\n", []string{"spec.yaml:9:5: rule geoip:ru -> direct: no list ru"}},
		{"rule with a geosite list", nodes + "rules:\n  - geosite:ru -> direct\n  - default -> block\n", []string{"spec.yaml:9:5: rule geosite:ru -> direct: geosite lists aren't in specs yet"}},
		{"last rule not default", nodes + "rules:\n  - local -> direct\n", []string{"spec.yaml:9:5: the last rule must match default"}},
		{"chain exit without egress", nodes + "chains:\n  - {name: nl, exit_node: s}\n", []string{"spec.yaml:9:27: chain nl: s has egress off"}},
		{"node with an unknown chain", nodes + "  - {name: b, chains: [nl]}\n", []string{`b: unknown chain "nl"`}},
		{"node offers an unknown exit", nodes + "  - {name: b, exits: [nl]}\n", []string{`b: unknown chain "nl"`}},
		{"an exit with tunnel off", nodes + "  - {name: b, lan: false, tunnel: false, exit: nl}\n", []string{"b: an exit with tunnel: false"}},
		{"only a fallback", nodes + "paths:\n  - [d, s]\nlinks:\n  - {between: [d, s], fallback: [udp]}\n", []string{"spec.yaml:11:6: links: transports is missing"}},
		{"a suspend that says nothing", nodes + "paths:\n  - [d, s]\nlinks:\n  - {between: [d, s], suspend: idle}\n", []string{`spec.yaml:11:32: links: suspend "idle" is neither true nor false`}},
		{"a fallback beside suspend", nodes + "paths:\n  - [d, s]\nlinks:\n  - {between: [d, s], fallback: [udp], suspend: true}\n", []string{"spec.yaml:11:6: links: transports is missing"}},
		{"an egress interface beside suspend", twoServers + "  - {between: [a, b], by_egress_interface: [reality], suspend: false}\n", []string{"links: transports is missing"}},
		{"an endpoint of p2p", "nodes:\n  - {name: s, lan: false, tunnel: false, endpoints: [{transport: p2p}]}\n", []string{"spec.yaml:2:55: s: p2p has no endpoint"}},
		{"a p2p link between two that run closed off", nodes + "  - {name: e, lan: false, tunnel: false, egress: true}\npaths:\n  - [e, s]\nlinks:\n  - {between: [e, s], transports: [udp, p2p]}\n", []string{"spec.yaml:12:41: links: e dials, and one that runs closed off doesn't by p2p"}},
		{"a transport that is its own fallback", nodes + "paths:\n  - [d, s]\nlinks:\n  - {between: [d, s], transports: [udp], fallback: [udp]}\n", []string{"links: udp is there twice"}},
		{"a member's node by an egress interface", nodes + "paths:\n  - [d, s]\nlinks:\n  - {between: [d, s], transports: [udp], by_egress_interface: [udp]}\n", []string{"spec.yaml:11:64: links: d dials, and only a node that runs closed off has an egress interface"}},
		{"udp by an egress interface without link_mtu", twoServers + "  - {between: [a, b], transports: [udp], by_egress_interface: [udp]}\n", []string{"needs link_mtu on a"}},
		{"by an egress interface twice", twoServers + "  - {between: [a, b], transports: [reality], by_egress_interface: [reality, reality]}\n", []string{"links: reality is there twice"}},
		{"by an egress interface with no such endpoint", twoServers + "  - {between: [a, b], transports: [udp], by_egress_interface: [tls]}\n", []string{"links: b has no tls endpoint"}},
		{"a plugin by an egress interface", twoServers + "  - {between: [a, b], transports: [udp], by_egress_interface: [pigeon]}\n", []string{"links: pigeon can't leave by the egress interface"}},
		{"one address by both ways", twoServers + "  - {between: [a, b], transports: [reality], by_egress_interface: [reality]}\n", []string{"links: reality leaves by the egress interface and pigeon doesn't, both to 192.0.2.2:443"}},
		{"chain exit unknown", nodes + "chains:\n  - {name: nl, exit_node: x}\n", []string{`spec.yaml:9:27: chain nl: unknown node "x"`}},
		{"chain without an exit", nodes + "chains:\n  - {name: nl}\n", []string{"spec.yaml:9:6: chain nl: exit_node is missing"}},
		{"preset unknown list", nodes + "presets:\n  domestic: ru\n", []string{"spec.yaml:9:13: presets: no list ru"}},
		{"preset unknown chain", nodes + "presets:\n  chain: nl\n", []string{"spec.yaml:9:10: presets: no chain nl"}},
		{"chain name invalid", nodes + "chains:\n  - {name: NL, exit_node: s}\n", []string{`spec.yaml:9:12: chain name "NL"`}},
		{"a default no option has", "nodes:\n  - name: a\n    defaults:\n      exit: nl\n", []string{`spec.yaml:4:7: unknown field "exit"`}},
		{"defaults of the wrong kind", "nodes:\n  - name: a\n    defaults:\n      kill_switch: on\n      link_redial_interval_ms: 1s\n      transports: {udp: {idle_check: {min: 5, max: 1m}}}\n",
			[]string{`spec.yaml:4:20: a: defaults: kill_switch "on" is neither true nor false`, `spec.yaml:5:32: a: defaults: link_redial_interval_ms "1s" is not a whole number`, `spec.yaml:6:44: a: defaults: transports.udp.idle_check "5" is not a duration`}},
		{"defaults out of bounds", "nodes:\n  - name: a\n    defaults:\n      split_tunnel: all\n      dns: {upstream: [resolver.example.net]}\n      link_redial_interval_ms: 3600001\n      transports:\n        udp: {wakeup_limit_seconds: 4294967295, idle_check: {min: 5s}}\n        P2P: {wakeup_limit_seconds: 1}\n",
			[]string{"spec.yaml:4:21: a: defaults: no node can use this split_tunnel", "spec.yaml:5:24: a: defaults: no node can use this dns.upstream", "spec.yaml:6:32: a: defaults: no node can use this link_redial_interval_ms",
				"spec.yaml:8:37: a: defaults: no node can use this transports.udp.wakeup_limit_seconds", "spec.yaml:8:67: a: defaults: no node can use this transports.udp.idle_check", "a: defaults: no node can use this transports.P2P "}},
		{"a member's defaults on a node that runs closed off", "nodes:\n  - name: a\n    lan: false\n    tunnel: false\n    relay: true\n    defaults: {kill_switch: false, connect_on_boot: true, allow_local_network: true, split_tunnel: space, dns: {upstream: [192.0.2.53]}, apps: [org.example.a]}\n",
			[]string{"spec.yaml:6:29: a: defaults: kill_switch is a member's to choose, and a node that runs closed off has none", "defaults: connect_on_boot is", "defaults: allow_local_network is", "defaults: split_tunnel is", "defaults: dns.upstream is", "defaults: apps is"}},
		{"the space's defaults", nodes + "defaults:\n  kill_switch: on\n  lan: maybe\n  exit: nl\n", []string{`unknown field "exit"`}},
		{"the space's defaults of the wrong kind", nodes + "defaults:\n  kill_switch: on\n  lan: maybe\n  split_tunnel: all\n", []string{`spec.yaml:9:16: space: defaults: kill_switch "on" is neither`, `spec.yaml:10:8: space: defaults: lan "maybe" is neither`}},
		{"the space's defaults out of bounds", nodes + "defaults:\n  split_tunnel: all\n", []string{"spec.yaml:9:17: space: defaults: no node can use this split_tunnel"}},
		{"an app that is none", nodes + "defaults:\n  apps: [org.example.a, browser]\n", []string{"spec.yaml:9:25: space: defaults: no node can use this apps"}},
		{"stun neither on nor off", nodes + "space:\n  stun: maybe\n", []string{`spec.yaml:9:9: space stun is "maybe"`}},
		{"stun servers without a port", nodes + "space:\n  stun: [stun.example.net, 'stun.example.net:0', ':3478', 'wss://example.net', '[2001:db8::1]:3478']\n", []string{"spec.yaml:9:10: space stun:", "spec.yaml:9:28: space stun:", "spec.yaml:9:50: space stun:", "spec.yaml:9:59: space stun:", "spec.yaml:9:80: space stun:"}},
		{"nostr relays that are none", nodes + "space:\n  nostr:\n    - ws://relay.example.net\n    - relay.example.net\n    - wss://[2001:db8::1]\n    - wss://example.net\n    - wss://example.net\n", []string{"spec.yaml:10:7: space nostr:", "spec.yaml:11:7: space nostr:", "spec.yaml:12:7: space nostr:", "spec.yaml:14:7: space nostr: wss://example.net is listed twice"}},
		{"several errors at once", "nodes:\n  - name: a\n    lan: maybe\n  - name: b\n    egress: true\n", []string{"spec.yaml:3:10: a: lan", "spec.yaml:5:13: b: egress needs"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ParseSpec("spec.yaml", []byte(tt.spec), func(string) (string, bool) { return "", false })
			if err == nil {
				t.Fatal("spec accepted")
			}
			for _, w := range tt.want {
				if !strings.Contains(err.Error(), w) {
					t.Errorf("error %q\nwant it to contain %q", err, w)
				}
			}
		})
	}
}

// An unset variable is one error, not one more for the value it leaves.
func TestUnsetVariableIsOneError(t *testing.T) {
	_, err := ParseSpec("spec.yaml", []byte("nodes:\n  - name: a\n    lan: ${LAN}\n"), nil)
	if err == nil || err.Error() != "spec.yaml:3:10: ${LAN} is not set" {
		t.Fatalf("err %v", err)
	}
}

func TestVariablesFillValues(t *testing.T) {
	spec := "nodes:\n  - name: s\n    lan: false\n    tunnel: false\n    endpoints:\n      - udp://${V4}:4500\n      - 'udp://[${V6}]:${PORT}'\n"
	vars := map[string]string{"V4": "192.0.2.7", "V6": "2001:db8::7", "PORT": "4501"}
	s, err := ParseSpec("spec.yaml", []byte(spec), func(n string) (string, bool) { v, ok := vars[n]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	got := s.Nodes[0].Endpoints
	want := []Address{
		{Transport: "udp", AddrPort: netip.MustParseAddrPort("192.0.2.7:4500")},
		{Transport: "udp", AddrPort: netip.MustParseAddrPort("[2001:db8::7]:4501")},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("endpoints %v, want %v", got, want)
	}
}

func TestListenersFollowEndpoints(t *testing.T) {
	spec := `nodes:
  - name: s
    lan: false
    tunnel: false
    endpoints:
      - udp://192.0.2.1:4500
      - udp://192.0.2.2:4500
      - udp://[2001:db8::1]:4501
  - name: t
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.3:4500]
    listen: [udp://192.0.2.3:4500]
`
	s, err := ParseSpec("spec.yaml", []byte(spec), nil)
	if err != nil {
		t.Fatal(err)
	}
	derived := []Address{
		{Transport: "udp", AddrPort: netip.MustParseAddrPort("0.0.0.0:4500")},
		{Transport: "udp", AddrPort: netip.MustParseAddrPort("[::]:4501")},
	}
	if got := s.Nodes[0].Listeners; !slices.Equal(got, derived) {
		t.Errorf("derived listeners %v, want %v", got, derived)
	}
	if got := s.Nodes[1].Listeners; !slices.Equal(got, []Address{{Transport: "udp", AddrPort: netip.MustParseAddrPort("192.0.2.3:4500")}}) {
		t.Errorf("written listeners %v", got)
	}
}

// A member's machine has a public port as a server has: it is dialed there, and goes on
// learning what a member's machine learns.
func TestAMembersMachineWithAPublicPort(t *testing.T) {
	const spec = `nodes:
  - name: m
    ingress: true
    endpoints: [udp://192.0.2.1:4500]
  - name: a
paths:
  - [a, m]
`
	_, secs, _ := newFixture(t, "spec.yaml", []byte(spec), nil).sections(t, 1)
	m, a := secs["m"], secs["a"]
	if ls := m.Node.Listeners; len(ls) != 1 || ls[0].Address != netip.MustParseAddrPort("0.0.0.0:4500") || !m.Node.LAN || !m.Node.Tunnel {
		t.Errorf("m listens on %+v, with %+v", ls, m.Node.Switches)
	}
	if len(m.Inbound) != 1 || len(m.Links) != 0 || len(a.Links) != 1 || a.Links[0].Endpoints[0].Address != netip.MustParseAddrPort("192.0.2.1:4500") {
		t.Errorf("m lets in %+v and dials %+v, a dials %+v", m.Inbound, m.Links, a.Links)
	}
}

func TestWhoDials(t *testing.T) {
	spec := `nodes:
  - name: dev
  - name: s2
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.2:4500]
    ingress: true
    relay: true
  - name: s1
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.1:4500]
    ingress: true
paths:
  - [s1, dev]
  - [dev, s2, s1]
`
	s, err := ParseSpec("spec.yaml", []byte(spec), nil)
	if err != nil {
		t.Fatal(err)
	}
	// dev has no endpoints and dials both servers; of the two servers, the
	// one declared first (s2) dials.
	links, err := Links(s)
	want := []Link{{From: 0, To: 2}, {From: 0, To: 1}, {From: 1, To: 2}}
	if err != nil || !slices.Equal(links, want) {
		t.Fatalf("links %v, %v; want %v", links, err, want)
	}
}

func TestAddressesAssignedInOrderAroundFixedOnes(t *testing.T) {
	spec := `space:
  ipv4: 100.64.7.0/29
  ipv6: fd01:2:3::/48
nodes:
  - {name: a}
  - {name: b, ipv4: 100.64.7.1, ipv6: "fd01:2:3::2"}
  - {name: c}
`
	f := newFixture(t, "spec.yaml", []byte(spec), nil)
	_, secs, _ := f.sections(t, 1)
	for name, want := range map[string][2]string{
		"a": {"100.64.7.2", "fd01:2:3::1"},
		"b": {"100.64.7.1", "fd01:2:3::2"},
		"c": {"100.64.7.3", "fd01:2:3::3"},
	} {
		n := secs[name].Node
		if n.IPv4.String() != want[0] || n.IPv6.String() != want[1] {
			t.Errorf("%s: %v %v, want %v", name, n.IPv4, n.IPv6, want)
		}
	}

	full := "space:\n  ipv4: 100.64.7.0/30\nnodes:\n  - {name: a}\n  - {name: b}\n  - {name: c}\n"
	f = newFixture(t, "spec.yaml", []byte(full), nil)
	if _, _, err := Plan(f.spec, f.keys, 1, nil); err == nil || !strings.Contains(err.Error(), "spec.yaml:6:6: c: no address left in 100.64.7.0/30: name a bigger network") {
		t.Fatalf("err %v", err)
	}
}

// Without a network in the spec the map uses the space's own.
func TestNetworksComeFromTheSpace(t *testing.T) {
	f := labFixture(t)
	_, secs, _ := f.sections(t, 1)
	if got := secs["server-1"].Node.IPv6Network; got != f.space.IPv6Network || !f.space.IPv6Network.Contains(secs["device-a"].Node.IPv6) {
		t.Fatalf("network %v, want %v", got, f.space.IPv6Network)
	}
	if got, want := secs["server-1"].Node.IPv4Network, IPv4Network(f.space.ID); got != want || !want.Contains(secs["device-a"].Node.IPv4) {
		t.Fatalf("network %v, want %v", got, want)
	}
	f = referenceFixture(t)
	_, secs, _ = f.sections(t, 1)
	if got := secs["server-1"].Node.IPv6Network; got != netip.MustParsePrefix("fd12:3456:789a::/48") {
		t.Fatalf("the spec's network is %v", got)
	}
	if got := secs["server-1"].Node.IPv4Network; got != netmap.CGNAT {
		t.Fatalf("the spec's network is %v", got)
	}
}

func TestReadLists(t *testing.T) {
	abs, err := filepath.Abs("/abs/by.geoip")
	if err != nil {
		t.Fatal(err)
	}
	spec := "lists:\n  - {name: ru, file: lists/ru.geoip}\n  - {name: by, file: " + abs + "}\n" +
		"nodes:\n  - name: d\n    lists: [by, ru]\n  - name: s\n    lan: false\n    tunnel: false\n    ingress: true\n    endpoints: [udp://192.0.2.1:4500]\npaths:\n  - [d, s]\n"
	s, err := ParseSpec("specs/spec.yaml", []byte(spec), nil)
	if err != nil {
		t.Fatal(err)
	}
	var read []string
	if err := ReadLists(s, func(path string) ([]byte, error) { read = append(read, path); return testList(path) }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(read, []string{filepath.FromSlash("specs/lists/ru.geoip"), abs}) {
		t.Errorf("read %v", read)
	}
	f := fixture{spec: s}
	f.space, _ = NewSpaceKeys(nil)
	f.nodes = map[string]keyfile.NodeKeys{}
	f.keys = Keys{Space: f.space.ID, IPv6Network: f.space.IPv6Network, Signing: f.space.Signing, RecoveryKey: f.space.Trust().RecoveryKey, Nodes: map[string]NodePublic{}}
	for _, n := range s.Nodes {
		k := keyfile.NewNodeKeys()
		f.nodes[n.Name], f.keys.Nodes[n.Name] = k, public(k)
	}
	m, secs, _ := f.sections(t, 1)
	if h := m.Header().Blobs; len(h) != 2 || h[0].Name != "" || h[0] != unnamed(s.Lists[0].Ref) || h[1] != unnamed(s.Lists[1].Ref) {
		t.Errorf("header blobs %+v", h)
	}
	if b := secs["d"].Blobs; len(b) != 2 || b[0] != s.Lists[1].Ref || b[1] != s.Lists[0].Ref || b[0].Name != "by" {
		t.Errorf("d's blobs %+v", b)
	}
	if b := secs["s"].Blobs; len(b) != 0 {
		t.Errorf("s's blobs %+v", b)
	}

	for name, read := range map[string]func(string) ([]byte, error){
		"unreadable":   func(string) ([]byte, error) { return nil, errors.New("no such file") },
		"not a list":   func(string) ([]byte, error) { return []byte("junk"), nil },
		"same content": func(string) ([]byte, error) { return testList("x") },
	} {
		s, _ := ParseSpec("spec.yaml", []byte(spec), nil)
		if err := ReadLists(s, read); err == nil || !strings.Contains(err.Error(), "spec.yaml:") {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Two lists of 9 MiB: together past what a node that runs closed off holds (the size is
	// checked before the content).
	nine := func(string) ([]byte, error) { return make([]byte, 9<<20), nil }
	tooMuch, _ := ParseSpec("spec.yaml", []byte(spec), nil)
	if err := ReadLists(tooMuch, nine); err == nil || !strings.Contains(err.Error(), "list by: the lists together pass 16777216 bytes") {
		t.Errorf("lists past the total: %v", err)
	}
	unread, _ := ParseSpec("spec.yaml", []byte(spec), nil)
	if _, _, err := Plan(unread, f.keys, 1, nil); err == nil || !strings.Contains(err.Error(), "not read") {
		t.Errorf("planning unread lists: %v", err)
	}
}

func unnamed(r netmap.BlobRef) netmap.BlobRef { r.Name = ""; return r }

func TestWhichNodesRunClosedOff(t *testing.T) {
	for switches, want := range map[string]bool{
		"":                                       false,
		"lan: false":                             false,
		"lan: false, tunnel: false":              false,
		"lan: false, tunnel: false, relay: true": true,
		`lan: false, tunnel: false, listen: ["udp://0.0.0.0:4500"]`:    true,
		`lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:45"]`: true,
	} {
		s, err := ParseSpec("spec.yaml", []byte("nodes:\n  - {name: a, "+switches+"}\n"), nil)
		if err != nil || s.Nodes[0].RunsClosedOff() != want {
			t.Errorf("%s: want %v, %v", switches, want, err)
		}
	}
}
