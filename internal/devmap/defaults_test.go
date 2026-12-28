package devmap

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
)

const spaceDefaults = `
defaults:
  kill_switch: true
  split_tunnel: off
  dns: {upstream: [192.0.2.53]}
  apps: [org.example.a, org.example.b]
  link_redial_interval_ms: 0
  transports:
    udp: {wakeup_limit_seconds: 5, idle_check: {min: 30s, max: 1m}}
    reality: {wakeup_limit_seconds: 6}
    pigeon: {wakeup_limit_seconds: 7}
  lan: false
`

// written are the options with a value, and a star at a node's own.
func written(all []Option) string {
	var out []string
	for _, o := range all {
		if o.Value != "" {
			text := o.Key + "=" + o.Value
			if o.Own {
				text += "*"
			}
			out = append(out, text)
		}
	}
	return strings.Join(out, "\n")
}

func TestANodeHasItsOwnDefaultsAndTheSpacesForTheRest(t *testing.T) {
	spec := strings.Replace(editSpec, "  - name: \"laptop\"\n", "  - name: \"laptop\"\n    defaults: {kill_switch: false, transports: {reality: {idle_check: {min: 5s, max: 10s}}}}\n", 1)
	f := newFixture(t, "spec.yaml", []byte(spec+spaceDefaults), map[string]string{"ADDR": "192.0.2.10"})
	_, sections, _ := f.sections(t, 1)
	const udp = "link_redial_interval_ms=0\ntransports.udp.wakeup_limit_seconds=5\ntransports.udp.idle_check=30s-1m"
	options := f.spec.NodeOptions()
	for node, want := range map[string]string{
		"laptop": "kill_switch=off*\nsplit_tunnel=off\ndns.upstream=192.0.2.53\napps=org.example.a, org.example.b\nlink_redial_interval_ms=0\n" +
			"transports.reality.wakeup_limit_seconds=6\ntransports.reality.idle_check=5s-10s*\ntransports.udp.wakeup_limit_seconds=5\ntransports.udp.idle_check=30s-1m",
		// no member's, and only of the transports that its links have
		"server-1": "link_redial_interval_ms=0\ntransports.reality.wakeup_limit_seconds=6\ntransports.udp.wakeup_limit_seconds=5\ntransports.udp.idle_check=30s-1m",
		"server-3": udp,
	} {
		got := options[f.spec.node(node)]
		if written(got) != want {
			t.Errorf("%s:\n%s", node, written(got))
		}
		if inMap := written(optionsOf(sections[node].Node.Defaults, nil, false)); inMap != strings.ReplaceAll(want, "*", "") {
			t.Errorf("%s in the map:\n%s", node, inMap)
		}
		if member := slices.ContainsFunc(got, func(o Option) bool { return o.Key == "connect_on_boot" }); member != (node == "laptop") {
			t.Errorf("%s is offered a member's options: %v", node, member)
		}
	}
	if n := f.spec.Nodes[f.spec.node("phone")]; !n.LAN {
		t.Error("the default for LAN switched it off on a node")
	}
	if got := written(f.spec.SpaceOptions()); !strings.HasPrefix(got, "lan=off*\nkill_switch=on*\n") || !strings.Contains(got, "transports.pigeon.wakeup_limit_seconds=7*") {
		t.Errorf("the space:\n%s", got)
	}
}

// A node's own goes ahead of the space's, and one that runs closed off, whose links others
// need, gets none.
func TestLinksThatSuspendAreADefault(t *testing.T) {
	spec := strings.Replace(editSpec, "  - name: \"laptop\"\n", "  - name: \"laptop\"\n    defaults: {suspend_idle_links: false}\n", 1)
	f := newFixture(t, "spec.yaml", []byte(spec+"\ndefaults: {suspend_idle_links: true}\n"), map[string]string{"ADDR": "192.0.2.10"})
	_, sections, _ := f.sections(t, 1)
	for node, want := range map[string]*bool{"laptop": new(false), "phone": new(true), "server-1": nil} {
		if got := sections[node].Node.Defaults.SuspendIdleLinks; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", node, got, want)
		}
	}
}

func TestSetOption(t *testing.T) {
	type set struct{ node, key, value string }
	for name, test := range map[string]struct {
		sets []set
		want string
	}{
		"the space's first": {[]set{{"", "kill_switch", "on"}}, `
+defaults:
+kill_switch: true`},
		"more of the space's": {[]set{{"", "tunnel", "off"}, {"", "transports.udp.idle_check", "30s-1m"}, {"", "transports.udp.wakeup_limit_seconds", "5"}, {"", "dns.upstream", "192.0.2.53, 2001:db8::53,[2001:db8::54]:5353"}}, `
+defaults:
+tunnel: false
+transports: {udp: {idle_check: {min: 30s, max: 1m}, wakeup_limit_seconds: 5}}
+dns: {upstream: [192.0.2.53, "2001:db8::53", "[2001:db8::54]:5353"]}`},
		"the public servers": {[]set{{"", "stun", "on"}, {"", "nostr", "on"}, {"", "stun", ""}}, `
-space: {name: home}
+space: {name: home, nostr: on}`},
		"a node's": {[]set{{"phone", "split_tunnel", "domestic-direct"}, {"phone", "link_redial_interval_ms", "0"}}, `
+  defaults: {split_tunnel: domestic-direct, link_redial_interval_ms: 0}`},
		"a node's in flow":             {[]set{{"server-3", "transports.udp.wakeup_limit_seconds", "5"}}, "\n-- {name: server-3, lan: false, tunnel: false, endpoints: [\"udp://203.0.113.3:4500\"], egress: true}\n+- {name: server-3, lan: false, tunnel: false, endpoints: [\"udp://203.0.113.3:4500\"], egress: true, defaults: {transports: {udp: {wakeup_limit_seconds: 5}}}}"},
		"apps":                         {[]set{{"", "apps", "org.example.a,Org.example.b_2"}, {"phone", "apps", "org.example.c"}, {"", "apps", ""}}, "\n+  defaults: {apps: [\"org.example.c\"]}"},
		"set twice":                    {[]set{{"phone", "kill_switch", "on"}, {"phone", "kill_switch", "off"}}, "\n+  defaults: {kill_switch: false}"},
		"set and taken away":           {[]set{{"", "transports.udp.idle_check", "30s-1m"}, {"server-3", "transports.udp.idle_check", "5s-10s"}, {"server-3", "transports.udp.idle_check", ""}, {"", "transports.udp.idle_check", ""}}, ""},
		"one of two taken away":        {[]set{{"", "dns.upstream", "192.0.2.53"}, {"", "lan", "on"}, {"", "dns.upstream", ""}}, "\n+defaults:\n+lan: true"},
		"one of two timings taken off": {[]set{{"phone", "transports.udp.idle_check", "30s-1m"}, {"phone", "transports.udp.wakeup_limit_seconds", "5"}, {"phone", "transports.udp.idle_check", ""}}, "\n+  defaults: {transports: {udp: {wakeup_limit_seconds: 5}}}"},
	} {
		s := editFixture(t)
		was := s.Source
		for _, o := range test.sets {
			out, err := s.SetOption(o.node, o.key, o.value)
			if err != nil {
				t.Fatalf("%s: %+v: %v", name, o, err)
			}
			s = out
		}
		if got := diff(was, s.Source); got != strings.TrimPrefix(test.want, "\n") {
			t.Errorf("%s:\n%s", name, got)
		}
		if test.want == "" && strings.TrimSpace(s.Source) != strings.TrimSpace(was) {
			t.Errorf("%s leaves %q", name, strings.TrimPrefix(s.Source, was))
		}
	}
}

func TestSetOptionRefusesWhatNoNodeTakes(t *testing.T) {
	s := editFixture(t)
	for _, o := range []struct{ key, value string }{
		{"kill_switch", "maybe"}, {"split_tunnel", "all"}, {"dns.upstream", "resolver.example.net"}, {"dns.upstream", ","},
		{"link_redial_interval_ms", "-1"}, {"link_redial_interval_ms", "3600001"}, {"link_redial_interval_ms", "null"}, {"tunnel", "~"},
		{"transports.udp.wakeup_limit_seconds", "31"}, {"transports.udp.wakeup_limit_seconds", "5 # five"}, {"transports.udp.idle_check", "30s"}, {"transports.udp.idle_check", "1m-30s"},
		{"dns.upstream", "${ADDR}"}, {"split_tunnel", "off\nnodes: []"}, {"dns.upstream", `"], x: ["`},
		{"apps", "browser"}, {"apps", ","}, {"apps", "org.example.a org.example.b"}, {"apps", `org.example.a"], x: ["`},
	} {
		out, err := s.SetOption("phone", o.key, o.value)
		if o.key == "tunnel" {
			out, err = s.SetOption("", o.key, o.value)
		}
		var refused *Refusal
		if !errors.As(err, &refused) {
			t.Errorf("%s %q: %v, %v", o.key, o.value, err, out)
		}
	}
}
