package devmap

import (
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

const editSpec = `# σπίτι
space: {name: home}
lists:
- {name: dm, file: dm.geoip}

nodes:
  - name: server-1   # the way in
    lan: false
    tunnel: false # nobody sits at it
    endpoints: ["udp://${ADDR}:4500", 'reality://${ADDR}:443'] # both
    reality: {target: 192.0.2.80:443, server_names: [www.example.net]}
    ingress: true
    relay: true
    egress: true
  # hidden
  - {name: server-2, lan: false, tunnel: false, endpoints: ["udp://[2001:db8::2]:4500"], relay: true, ingress: true}
  - {name: server-3, lan: false, tunnel: false, endpoints: ["udp://203.0.113.3:4500"], egress: true}
  - name: "laptop"
    lists: [dm]
  - name: phone
    lists:
      - dm

# who reaches whom
paths:
  - [laptop, server-1]
  - [laptop, [server-1, server-2], server-3]  # δύο δρόμοι
  - - phone
    - server-1
  - [phone, {fastest: [server-1, server-2]}, server-3]
  - [laptop, server-1, phone]
rules:
  - geoip:dm -> direct
  - domain-suffix:example.com -> chain:exit2 # work
  - default -> chain:exit2
chains:
  - {name: exit2, exit_node: server-3}
# the end`

func editFixture(t *testing.T) *Spec {
	t.Helper()
	return newFixture(t, "spec.yaml", []byte(editSpec), map[string]string{"ADDR": "192.0.2.10"}).spec
}

// diff is the lines that went and those that came.
func diff(was, now string) string {
	a, b := strings.Split(was, "\n"), strings.Split(now, "\n")
	var out []string
	for i, text := range [][]string{a, b} {
		for _, line := range text {
			if !slices.Contains([][]string{b, a}[i], line) {
				out = append(out, "-+"[i:i+1]+strings.TrimPrefix(line, "  "))
			}
		}
	}
	return strings.Join(out, "\n")
}

func TestWhereANewSiteGoes(t *testing.T) {
	const site = "domain-suffix:shop.example -> chain:exit2"
	for name, test := range map[string]struct{ rules, want []string }{
		"in front of what covers it": {
			[]string{"domain-suffix:example -> direct", "domain-suffix:example.com -> chain:exit2"},
			[]string{site, "domain-suffix:example -> direct", "domain-suffix:example.com -> chain:exit2"},
		},
		"in place of the same name past the space": {
			[]string{"domain-suffix:shop.example -> direct"},
			[]string{site},
		},
		"behind names under it": {
			[]string{"domain-suffix:ads.shop.example -> block", "domain:www.shop.example -> direct", "domain-suffix:example -> direct"},
			[]string{"domain-suffix:ads.shop.example -> block", "domain:www.shop.example -> direct", site, "domain-suffix:example -> direct"},
		},
		"in front of a rule for the name alone": {
			[]string{"domain:shop.example -> block", "domain-suffix:example.com -> chain:exit2"},
			[]string{site, "domain:shop.example -> block", "domain-suffix:example.com -> chain:exit2"},
		},
		"moved from behind what covers it": {
			[]string{"domain-suffix:example -> direct", "domain-suffix:shop.example -> chain:exit2"},
			[]string{site, "domain-suffix:example -> direct"},
		},
	} {
		spec := strings.Replace(editSpec, "  - geoip:dm -> direct\n  - domain-suffix:example.com -> chain:exit2 # work\n", "  - "+strings.Join(test.rules, "\n  - ")+"\n", 1)
		s, err := newFixture(t, "spec.yaml", []byte(spec), map[string]string{"ADDR": "192.0.2.10"}).spec.SetSite("shop.example", "server-3")
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range s.Rules {
			if r.Match.Kind != netmap.MatchDefault {
				got = append(got, r.String())
			}
		}
		if !slices.Equal(got, test.want) {
			t.Errorf("%s: %q", name, got)
		}
	}
	if _, err := editFixture(t).SetSite("cidr:203.0.113.0/24", "server-3"); err == nil {
		t.Error("a rule of another kind was put somewhere")
	}
	names := strings.Replace(editSpec, "rules:\n", "rules:\n  - domain:shop.example -> chain:exit2\n  - domain:www.shop.example -> chain:exit2\n", 1)
	if s, err := newFixture(t, "spec.yaml", []byte(names), map[string]string{"ADDR": "192.0.2.10"}).spec.SetSite("shop.example", ""); err == nil {
		t.Errorf("no connection to the site meets its rule:\n%s", s.Source)
	}
}

// What the admin sets is what a connection to the site meets first in the built map, and
// the rules written by hand are as they were.
func TestASiteIsMetFirst(t *testing.T) {
	const hand = `  # mine
  - local -> direct
  - domain:www.shop.example -> block   # not that one
  - geoip:dm -> chain:exit2 # home
  - domain-suffix:example.org -> chain:exit2
  - 'domain-suffix:example -> chain:exit2'
  - domain:shop.example -> block
`
	const other = "  - domain-suffix:example.com -> chain:exit2 # work\n"
	for name, rules := range map[string]string{
		"no rule of its own":   hand + other,
		"one that nothing met": hand + other + "  - domain-suffix:shop.example -> chain:exit2 # late\n",
		"two of its own":       hand + "  - domain-suffix:shop.example -> direct\n" + other + "  - domain-suffix:shop.example -> chain:exit2\n",
	} {
		s := newFixture(t, "spec.yaml", []byte(strings.Replace(editSpec, "  - geoip:dm -> direct\n"+other, rules, 1)), map[string]string{"ADDR": "192.0.2.10"}).spec
		// first is where a connection to a site at an address of the list goes.
		first := func(site string) string {
			_, sections, _ := newFixture(t, "spec.yaml", []byte(s.Source), s.Vars).sections(t, 1)
			for _, r := range sections["laptop"].Rules {
				switch m := r.Match; {
				case m.Kind == netmap.MatchGeoIP, m.Kind == netmap.MatchDefault, m.Kind == netmap.MatchDomain && m.Value == site,
					m.Kind == netmap.MatchDomainSuffix && strings.HasSuffix("."+site, "."+m.Value):
					return r.Action.String()
				}
			}
			return ""
		}
		check := func(step, want string) {
			t.Helper()
			if a, b, www := first("shop.example"), first("a.shop.example"), first("www.shop.example"); a != want || b != want || www != "block" {
				t.Errorf("%s, %s: %s, %s, and www %s\n%s", name, step, a, b, www, s.Source)
			}
			rest := slices.DeleteFunc(strings.SplitAfter(s.Source, "\n"), func(line string) bool { return strings.Contains(line, "domain-suffix:shop.example") })
			if text := strings.Join(rest, ""); !strings.Contains(text, "rules:\n"+hand+other+"  - default -> chain:exit2\n") {
				t.Errorf("%s, %s: the others changed\n%s", name, step, text)
			}
		}
		for _, step := range []struct {
			name, want string
			edit       func() (*Spec, error)
		}{
			{"direct", "direct", func() (*Spec, error) { return s.SetSite("shop.example", "") }},
			{"through a server", "chain:server-1", func() (*Spec, error) { return s.SetSite("shop.example", "server-1") }},
			{"direct again", "direct", func() (*Spec, error) { return s.SetSite("shop.example", "") }},
			{"taken away", "chain:exit2", func() (*Spec, error) { return s.RemoveSite("shop.example") }},
		} {
			next, err := step.edit()
			if err != nil {
				t.Fatal(err)
			}
			s = next
			check(step.name, step.want)
			if step.name == "direct" && strings.Contains(rules, "# late") != strings.Contains(s.Source, "shop.example -> direct # late") {
				t.Errorf("its comment is gone\n%s", s.Source)
			}
		}
	}
}

func ap(s string) netip.AddrPort { return netip.MustParseAddrPort(s) }

func TestAnEditChangesOnlyItsLines(t *testing.T) {
	type result = func(s *Spec) (*Spec, error)
	moved := []Address{{Transport: "udp", AddrPort: ap("192.0.2.11:4500")}, {Transport: "reality", AddrPort: ap("192.0.2.11:443")}}
	for name, test := range map[string]struct {
		edit result
		want string
	}{
		"a name": {func(s *Spec) (*Spec, error) { return s.Rename("server-1", "relay") }, `
-- name: server-1   # the way in
-- [laptop, server-1]
-- [laptop, [server-1, server-2], server-3]  # δύο δρόμοι
-  - server-1
-- [phone, {fastest: [server-1, server-2]}, server-3]
-- [laptop, server-1, phone]
+- name: relay   # the way in
+- [laptop, relay]
+- [laptop, [relay, server-2], server-3]  # δύο δρόμοι
+  - relay
+- [phone, {fastest: [relay, server-2]}, server-3]
+- [laptop, relay, phone]`},
		"a quoted name": {func(s *Spec) (*Spec, error) { return s.Rename("phone", "mine") }, `
-- name: phone
-- - phone
-- [phone, {fastest: [server-1, server-2]}, server-3]
-- [laptop, server-1, phone]
+- name: mine
+- - mine
+- [mine, {fastest: [server-1, server-2]}, server-3]
+- [laptop, server-1, mine]`},
		"an exit goes": {func(s *Spec) (*Spec, error) { return s.Remove("server-3") }, `
-- {name: server-3, lan: false, tunnel: false, endpoints: ["udp://203.0.113.3:4500"], egress: true}
-- [laptop, [server-1, server-2], server-3]  # δύο δρόμοι
-- [phone, {fastest: [server-1, server-2]}, server-3]
-- domain-suffix:example.com -> chain:exit2 # work
-- default -> chain:exit2
-- {name: exit2, exit_node: server-3}
+- default -> direct`},
		"a relay in lists goes": {func(s *Spec) (*Spec, error) { return s.Remove("server-2") }, `
-- {name: server-2, lan: false, tunnel: false, endpoints: ["udp://[2001:db8::2]:4500"], relay: true, ingress: true}
-- [laptop, [server-1, server-2], server-3]  # δύο δρόμοι
-- [phone, {fastest: [server-1, server-2]}, server-3]
+- [laptop, [server-1], server-3]  # δύο δρόμοι
+- [phone, {fastest: [server-1]}, server-3]`},
		"another exit": {func(s *Spec) (*Spec, error) { return s.SetExit("phone", "server-1") }, `
+  exit: server-1
+- name: server-1
+  exit_node: server-1`},
		"the exit it has":  {func(s *Spec) (*Spec, error) { return s.SetExit("phone", "server-3") }, ""},
		"no exit":          {func(s *Spec) (*Spec, error) { return s.SetExit("phone", "") }, "+  tunnel: false"},
		"a site":           {func(s *Spec) (*Spec, error) { return s.SetSite("example.org", "server-3") }, "+- domain-suffix:example.org -> chain:exit2"},
		"no site":          {func(s *Spec) (*Spec, error) { return s.RemoveSite("example.com") }, "-- domain-suffix:example.com -> chain:exit2 # work"},
		"no talk":          {func(s *Spec) (*Spec, error) { return s.SetTalk("phone", "laptop", false) }, "-- [laptop, server-1, phone]"},
		"a second server":  {func(s *Spec) (*Spec, error) { return s.Link("phone", "server-2") }, "+- [phone, server-2]\n+- [phone, server-2, laptop]"},
		"a link of a list": {func(s *Spec) (*Spec, error) { return s.Unlink("laptop", "server-2") }, "-- [laptop, [server-1, server-2], server-3]  # δύο δρόμοι\n+- [laptop, [server-1], server-3]  # δύο δρόμοι"},
		"transports": {func(s *Spec) (*Spec, error) { return s.SetTransports("laptop", "server-1", []string{"reality"}) }, `
+links:
+- between: [laptop, server-1]
+  transports: [reality]`},
		"an address": {func(s *Spec) (*Spec, error) { return s.SetEndpoints("server-1", moved) }, `
-  endpoints: ["udp://${ADDR}:4500", 'reality://${ADDR}:443'] # both
+  endpoints: ["udp://192.0.2.11:4500", 'reality://192.0.2.11:443'] # both`},
		"an address beside the old one": {func(s *Spec) (*Spec, error) {
			return s.SetEndpoints("server-1", slices.Concat(moved, s.Nodes[0].Endpoints))
		}, `
-  endpoints: ["udp://${ADDR}:4500", 'reality://${ADDR}:443'] # both
+  endpoints: [udp://192.0.2.11:4500, reality://192.0.2.11:443, "udp://${ADDR}:4500", 'reality://${ADDR}:443'] # both`},
		"a node": {func(s *Spec) (*Spec, error) {
			return s.AddNode("new", netmap.Switches{Ingress: true, Egress: true}, Listening{
				[]Address{{Transport: "reality", AddrPort: ap("[2001:db8::7]:443")}}, ap("[2001:db8::80]:443"), "www.example.net",
			})
		}, `
+- name: new
+  tunnel: false
+  endpoints: ["reality://[2001:db8::7]:443"]
+  reality: {target: "[2001:db8::80]:443", server_names: [www.example.net]}`},
		"a node on the LAN": {func(s *Spec) (*Spec, error) { return s.AddNode("new", netmap.Switches{LAN: true}, Listening{}) }, `
+- name: new
+  tunnel: false`},
		"a server copied back": {func(s *Spec) (*Spec, error) {
			without, err := s.Remove("server-1")
			if err != nil {
				return nil, err
			}
			return without.CopyNode(s, "server-1", nil)
		}, `
-- [laptop, server-1]
-- [laptop, [server-1, server-2], server-3]  # δύο δρόμοι
-- - phone
-  - server-1
-- [phone, {fastest: [server-1, server-2]}, server-3]
-- [laptop, server-1, phone]
+- [laptop, [server-2], server-3]  # δύο δρόμοι
+- [phone, {fastest: [server-2]}, server-3]`},
	} {
		s := editFixture(t)
		out, err := test.edit(s)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		} else if got := diff(s.Source, out.Source); got != strings.TrimPrefix(test.want, "\n") {
			t.Errorf("%s:\n%s", name, got)
		}
	}
}

// An exit is called as its machine, also where another has the name. One with a name of
// its own keeps it.
func TestAnExitIsRenamedWithItsMachine(t *testing.T) {
	const text = `nodes:
  - {name: a, lan: false, tunnel: false, endpoints: ["udp://192.0.2.1:4500"], ingress: true, egress: true}
  - {name: b, lan: false, tunnel: false, endpoints: ["udp://192.0.2.2:4500"], ingress: true, egress: true}
  - {name: x, exit: a-exit, chains: [a], exits: [a, own]}
paths:
  - [x, a]
  - [x, b]
rules:
  - domain-suffix:example.com -> chain:own
  - domain-suffix:${SITE} -> chain:a # work
  - domain-suffix:example.net -> chain:${EXIT}
  - default -> chain:a
chains:
  - {name: a, exit_node: a}
  - {name: a-exit, exit_node: a}
  - {name: own, exit_node: a}
  - {name: c, exit_node: b}
lists:
  - {name: dm, file: dm.geoip}
presets: {domestic: dm, chain: a}
`
	s := newFixture(t, "spec.yaml", []byte(text), map[string]string{"SITE": "example.org", "EXIT": "a"}).spec
	long := strings.Repeat("n", 33) // a machine may have such a name, a chain may not
	for now, want := range map[string][2]string{"new": {"new", "new-exit"}, "c": {"c-exit", "c-exit-exit"}, long: {"a", "a-exit"}} {
		got, err := s.Rename("a", now)
		if err != nil {
			t.Fatalf("%s: %v", now, err)
		}
		name, second := want[0], want[1]
		if n := got.Nodes[2]; got.Chains[0].Name != name || got.Chains[1].Name != second || got.Chains[2].Name != "own" || got.Chains[3].Name != "c" ||
			n.Exit != second || !slices.Equal(n.Chains, []int{0}) || !slices.Equal(n.Exits, []int{0, 2}) || got.Presets.Chain != name ||
			got.Rules[0].Action.Chain != "own" || got.Rules[1].Action.Chain != name || got.Rules[2].Action.Chain != name || got.DefaultChain() != name || !strings.Contains(got.Source, "${SITE} -> chain:"+name+" # work") {
			t.Errorf("%s:\n%s", now, got.Source)
		}
	}
}

// The order of a link's transports and whether it suspends share an entry, and each
// comes and goes without the other.
func TestALinksEntryKeepsWhatElseItSays(t *testing.T) {
	first := editFixture(t)
	suspend := func(s *Spec, to string) (*Spec, error) { return s.SetSuspend("server-1", "laptop", to) }
	order := func(s *Spec, to string) (*Spec, error) {
		return s.SetTransports("laptop", "server-1", strings.Fields(to))
	}
	s := first
	for i, step := range []struct {
		edit     func(*Spec, string) (*Spec, error)
		to, want string
	}{
		{suspend, "", ""},
		{suspend, "true", "suspend: true"},
		{order, "reality udp", "suspend: true, transports: [reality, udp]"},
		{suspend, "false", "suspend: false, transports: [reality, udp]"},
		{order, "udp reality", "suspend: false"},
		{order, "reality", "suspend: false, transports: [reality]"},
		{suspend, "", "transports: [reality]"},
		{suspend, "true", "transports: [reality], suspend: true"},
		{order, "udp reality", "suspend: true"},
		{suspend, "", ""},
	} {
		next, err := step.edit(s, step.to)
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		s = next
		_, entry, _ := strings.Cut(diff(first.Source, s.Source), "]\n+  ")
		if got := strings.ReplaceAll(entry, "\n+  ", ", "); got != step.want {
			t.Errorf("step %d: %q, want %q", i, got, step.want)
		}
	}
	if len(s.Orders) > 0 {
		t.Errorf("left: %+v", s.Orders)
	}
}

func TestTheSwitchesOfANodeThatWasAdded(t *testing.T) {
	s := editFixture(t)
	at := Listening{[]Address{{Transport: "reality", AddrPort: ap("[2001:db8::7]:443")}}, ap("[2001:db8::80]:443"), "www.example.net"}
	begun, err := s.AddNode("new", netmap.Switches{Relay: true}, Listening{})
	if err != nil {
		t.Fatal(err)
	}
	text := begun.Source
	for _, step := range []struct{ on, off string }{
		{"lan", ""}, {"ingress", "lan"}, {"egress", "relay"}, {"relay", "ingress"}, {"", "egress"},
	} {
		n := begun.Nodes[len(begun.Nodes)-1]
		now := n.Switches
		for _, o := range []struct {
			name string
			is   *bool
		}{{"ingress", &now.Ingress}, {"relay", &now.Relay}, {"egress", &now.Egress}, {"lan", &now.LAN}} {
			*o.is = *o.is && o.name != step.off || o.name == step.on
		}
		if begun, err = begun.SetSwitches("new", now, at); err != nil {
			t.Fatalf("%+v: %v", step, err)
		}
		n = begun.Nodes[len(begun.Nodes)-1]
		if n.Switches != now || (len(n.Endpoints) > 0) != now.Ingress || strings.Contains(begun.Source[strings.Index(begun.Source, "name: new"):], "2001:db8::80") != now.Ingress {
			t.Errorf("%+v: %+v\n%s", step, n, begun.Source)
		}
	}
	if diff(text, begun.Source) != "" {
		t.Error(diff(text, begun.Source))
	}
}

// What the canvas writes in turn, the builder takes, and it can be undone.
func TestEditsOfWhatEditsWrote(t *testing.T) {
	s := editFixture(t)
	step := func(out *Spec, err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		s = out
	}
	step(s.SetTransports("phone", "server-1", []string{"reality", "udp"}))
	step(s.SetTransports("phone", "server-1", []string{"udp"}))
	step(s.Rename("phone", "mobile"))
	step(s.SetExit("mobile", "server-1"))
	step(s.SetSite("example.com", "server-1"))
	step(s.SetExit("mobile", ""))
	step(s.SetTalk("laptop", "mobile", false))
	f := newFixture(t, "spec.yaml", []byte(s.Source), s.Vars)
	_, sections, _ := f.sections(t, 1)
	if got := sections["mobile"]; len(got.Rules) > 0 || len(got.Links) != 2 || len(got.Links[0].Endpoints) != 1 || got.Links[0].Endpoints[0].Transport != "udp" {
		t.Errorf("%+v", got)
	}
	step(s.SetTransports("server-1", "mobile", []string{"udp", "reality"}))
	step(s.SetExit("mobile", "server-3"))
	step(s.Rename("mobile", "phone"))
	step(s.SetTalk("phone", "laptop", true))
	step(s.SetSite("example.com", "server-3"))
	want := `-- [laptop, server-1, phone]
+- [phone, server-1, laptop]
+- [phone, server-2, laptop]
+- name: server-1
+  exit_node: server-1
+links:`
	if got := diff(editSpec, s.Source); got != want {
		t.Error(got)
	}
}

// An edit leaves no exit to pick that went, and a fallback stays one until it is put
// before a transport that isn't.
func TestEditsKeepExitsAndFallbacks(t *testing.T) {
	const more = `
links:
  - {between: [laptop, server-1], transports: [udp], fallback: [reality, pigeon]}`
	spec := strings.NewReplacer(`'reality://${ADDR}:443'] # both`, `'reality://${ADDR}:443', {transport: pigeon}, {transport: dove}]`,
		"    lists: [dm]\n", "    lists: [dm]\n    exits: [near, exit2]\n",
		"  - {name: exit2, exit_node: server-3}\n", "  - {name: exit2, exit_node: server-3}\n  - {name: near, exit_node: server-1}\n").Replace(editSpec) + more
	parse := func(text string) *Spec {
		t.Helper()
		return newFixture(t, "spec.yaml", []byte(text), map[string]string{"ADDR": "192.0.2.10"}).spec
	}
	exits := func(s *Spec) (names []string) {
		for _, i := range s.Nodes[s.node("laptop")].Exits {
			names = append(names, s.Chains[i].Name)
		}
		return names
	}
	s := parse(spec)
	out, err := s.Remove("server-3")
	if err != nil {
		t.Fatal(err)
	}
	if got := exits(out); !slices.Equal(got, []string{"near"}) {
		t.Errorf("with server-3 gone the laptop offers %v", got)
	}

	for _, c := range []struct{ order, regular, fallback []string }{
		{[]string{"udp", "pigeon", "reality"}, []string{"udp"}, []string{"pigeon", "reality"}},
		{[]string{"udp", "reality"}, []string{"udp"}, []string{"reality"}},
		{[]string{"udp"}, []string{"udp"}, nil},
		{[]string{"reality", "udp", "pigeon"}, []string{"reality", "udp"}, []string{"pigeon"}},
		{[]string{"reality", "pigeon"}, []string{"reality"}, []string{"pigeon"}},
		{[]string{"udp", "reality", "pigeon", "dove"}, []string{"udp"}, []string{"reality", "pigeon", "dove"}},
		{[]string{"udp", "dove", "reality"}, []string{"udp", "dove"}, []string{"reality"}},
	} {
		out, err := s.SetTransports("laptop", "server-1", c.order)
		if err != nil {
			t.Errorf("%v: %v", c.order, err)
			continue
		}
		if o := out.Orders[0]; !slices.Equal(o.Transports, c.regular) || !slices.Equal(o.Fallback, c.fallback) {
			t.Errorf("%v: %v, then %v; want %v, then %v", c.order, o.Transports, o.Fallback, c.regular, c.fallback)
		}
	}
	// In the endpoints' order again, but for a fallback it still says something.
	if s, err = s.SetTransports("laptop", "server-1", []string{"udp", "reality", "pigeon", "dove"}); err != nil || len(s.Orders) != 1 {
		t.Errorf("%v: %v", err, s.Orders)
	}
	if s, err = s.SetTransports("laptop", "server-1", []string{"udp"}); err == nil {
		s, err = s.SetTransports("laptop", "server-1", []string{"udp", "reality", "pigeon", "dove"})
	}
	if err != nil || len(s.Orders) != 0 {
		t.Errorf("%v: %v", err, s.Orders)
	}
}

// The endpoints' own order needs no entry in links, but the way out does.
func TestAnEditKeepsTheWayOut(t *testing.T) {
	spec := strings.Replace(twoServers, "address: '192.0.2.2:443'", "address: '192.0.2.2:80'", 1) +
		"  - {between: [a, b], transports: [reality], fallback: [udp], by_egress_interface: [reality]}\n"
	s := newFixture(t, "spec.yaml", []byte(spec), nil).spec
	out, err := s.SetTransports("a", "b", []string{"udp", "reality", "pigeon"})
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Orders) != 1 || !slices.Equal(out.Orders[0].ByEgressInterface, []string{"reality"}) {
		t.Errorf("links after the edit: %+v", out.Orders)
	}
}

func TestAnExitOfItsOwn(t *testing.T) {
	s, err := editFixture(t).SetExit("phone", "server-1")
	if err != nil {
		t.Fatal(err)
	}
	_, sections, _ := newFixture(t, "spec.yaml", []byte(s.Source), s.Vars).sections(t, 1)
	last := func(name string) string { r := sections[name].Rules; return r[len(r)-1].String() }
	if last("phone") != "default -> chain:server-1" || last("laptop") != "default -> chain:exit2" || sections["phone"].Presets.Chain != "server-1" {
		t.Errorf("phone %s, laptop %s", last("phone"), last("laptop"))
	}
	for _, chain := range sections["laptop"].Chains {
		if chain.Name != "exit2" {
			t.Errorf("laptop knows of the chain %s", chain.Name)
		}
	}
	out, _, err := s.AddDevice(Device{Name: "tablet", Server: "server-2", Tunnel: true, Exit: "server-2"})
	if err == nil {
		t.Errorf("server-2 is no exit: %s", diff(s.Source, out.Source))
	}
	if s, _, err = s.AddDevice(Device{Name: "tablet", Server: "server-1", Tunnel: true, Exit: "server-1"}); err != nil {
		t.Fatal(err)
	}
	if n := s.Nodes[s.node("tablet")]; s.ExitOf(n) != "server-1" {
		t.Errorf("%+v", n)
	}
	f := newFixture(t, "spec.yaml", []byte(s.Source), s.Vars)
	if _, _, err := Plan(f.spec, f.keys, 1, nil); err != nil {
		t.Error(err)
	}
}

func TestTheFirstOfTwoSitesIsTheOneUnderTheOther(t *testing.T) {
	s, err := editFixture(t).SetSite("mail.example.com", "server-1")
	if err != nil {
		t.Fatal(err)
	}
	if mail, all := strings.Index(s.Source, ":mail.example.com"), strings.Index(s.Source, ":example.com"); mail > all {
		t.Errorf("mail.example.com goes where example.com does:\n%s", s.Source)
	}
}

// Its traffic doesn't go past the space only because it was cut off.
func TestADeviceWithoutAPathSendsNothingOutside(t *testing.T) {
	s, err := editFixture(t).Unlink("phone", "server-1")
	if err == nil {
		s, err = s.Unlink("phone", "server-2")
	}
	if err != nil {
		t.Fatal(err)
	}
	_, sections, _ := newFixture(t, "spec.yaml", []byte(s.Source), s.Vars).sections(t, 1)
	phone := sections["phone"]
	if len(phone.Rules) != len(s.Rules) || phone.Rules[len(phone.Rules)-1].String() != "default -> block" || len(phone.Chains) > 0 || !reflect.DeepEqual(phone.Presets, netmap.RulePresets{}) {
		t.Errorf("%v, %+v", phone.Rules, phone.Presets)
	}
}
