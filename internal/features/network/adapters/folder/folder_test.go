package folder

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"
	kernelsqlite "github.com/KucherenkoIvan/go-kernel/sqlite"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/example"
	sqliteadapter "github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/sqlite"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/edit"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/shared/infra/storage"
)

type admin struct {
	t   *testing.T
	dir string
	db  *kernelsqlite.Client
	*Folder
}

func newAdmin(t *testing.T, spec string) *admin {
	t.Helper()
	dir := t.TempDir()
	if err := example.New(dir, spec); err != nil {
		t.Fatal(err)
	}
	db, err := storage.Open(t.Context(), filepath.Join(dir, "db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	f, err := New(dir, sqliteadapter.New(db), nil)
	if err != nil {
		t.Fatal(err)
	}
	return &admin{t, dir, db, f}
}

func (o *admin) get() *domain.Space {
	o.t.Helper()
	s, err := o.Get(context.Background(), ddd.NoTransaction)
	if err != nil {
		o.t.Fatal(err)
	}
	return s
}

func (o *admin) try(act domain.Action) error {
	o.t.Helper()
	s := o.get()
	if err := act(s); err != nil {
		return err
	}
	return o.Save(context.Background(), ddd.NoTransaction, s)
}

func (o *admin) do(acts ...domain.Action) {
	o.t.Helper()
	for i, act := range acts {
		if err := o.try(act); err != nil {
			o.t.Fatalf("action %d: %s", i, reason(err))
		}
	}
}

func reason(err error) string {
	var r *domain.Refusal
	if errors.As(err, &r) {
		return r.Reason
	}
	return fmt.Sprint(err)
}

func (o *admin) text() string { return o.file("spec.yaml") }

func (o *admin) file(name string) string {
	o.t.Helper()
	b, err := os.ReadFile(filepath.Join(o.dir, name))
	if err != nil {
		o.t.Fatal(err)
	}
	return string(b)
}

func (o *admin) write(text string) {
	o.t.Helper()
	if err := os.WriteFile(filepath.Join(o.dir, "spec.yaml"), []byte(text), 0o600); err != nil {
		o.t.Fatal(err)
	}
}

func (o *admin) id(name string) domain.NodeID {
	o.t.Helper()
	for _, n := range o.view().Nodes {
		if n.Name == name {
			return n.ID
		}
	}
	o.t.Fatalf("no %s", name)
	return ""
}

// view is what the page shows.
func (o *admin) view() edit.View {
	o.t.Helper()
	m, err := o.Canvas(o.t.Context(), ddd.NoTransaction)
	if err != nil {
		o.t.Fatal(err)
	}
	v, s := edit.NewView(m, domain.Health{}, time.Now()), o.get().Snapshot()
	same := edit.NewView(domain.CanvasReadModel{
		Folder: s.Folder, Draft: s.Draft, Positions: s.Positions, CanUndo: len(s.Past) > 0, CanRedo: len(s.Future) > 0,
	}, domain.Health{}, time.Now())
	if !reflect.DeepEqual(v, same) {
		o.t.Errorf("the canvas shows\n%+v\nand the space is\n%+v", v, same)
	}
	return v
}

func (o *admin) node(id domain.NodeID) edit.NodeView {
	o.t.Helper()
	v := o.view()
	i := slices.IndexFunc(v.Nodes, func(n edit.NodeView) bool { return n.ID == id })
	if i < 0 {
		o.t.Fatalf("no %s", id)
	}
	return v.Nodes[i]
}

// unseen says that the draft has more than the canvas shows.
func (o *admin) unseen() bool { return slices.Contains(o.lines(), "· spec.yaml other settings") }

// wantBuildable fails when no map can be made of the draft, or it has more than the canvas shows.
func (o *admin) wantBuildable(what string) {
	o.t.Helper()
	if v := o.view(); v.CantBuild != "" || o.unseen() {
		o.t.Errorf("%s: %q, %q\n%s", what, v.CantBuild, o.lines(), o.text())
	}
}

func (o *admin) lines() []string {
	o.t.Helper()
	all := []string{}
	for _, c := range o.view().Changes {
		line := c.Sign
		for _, w := range c.Words {
			line += " " + w.Text
		}
		all = append(all, line)
	}
	return all
}

func (o *admin) wantLines(want ...string) {
	o.t.Helper()
	if got := o.lines(); !slices.Equal(got, want) {
		o.t.Errorf("changes\n got %q\nwant %q\n%s", got, want, o.text())
	}
}

func TestTheFolderIsWhatTheCanvasShows(t *testing.T) {
	o := newAdmin(t, example.Spec)
	v := o.view()
	o.wantLines()
	if v.CantBuild != "" || len(v.CutOff)+len(v.Reconnect) > 0 || v.Name != "example" || len(v.Maps) != 1 {
		t.Errorf("%+v", v)
	}
	if len(v.Nodes) != 5 || len(v.Links) != 7 || len(v.Talks) != 3 || v.Nodes[0].IPv4 == "" {
		t.Errorf("%+v", v)
	}
	if o.text() != example.Spec {
		t.Error("looking at it wrote the spec")
	}
}

func TestAnEditChangesItsLinesOnly(t *testing.T) {
	type swap = [2]string
	o := newAdmin(t, example.Spec)
	laptop, nas, home, relay := o.id("laptop"), o.id("nas"), o.id("relay-home"), o.id("relay")
	for name, test := range map[string]struct {
		edit domain.Edit
		want []swap
	}{
		"address": {domain.SetAddress(relay, "203.0.113.1"), []swap{{"reality://198.51.100.7:443", "reality://203.0.113.1:443"}, {"udp://198.51.100.7:443", "udp://203.0.113.1:443"}}},
		"order": {domain.RaiseTransport(domain.Between(nas, home), "reality"), []swap{{"  - {name: far, exit_node: relay}\n",
			"  - {name: far, exit_node: relay}\n\nlinks:\n  - between: [nas, relay-home]\n    transports: [reality, udp]\n"}}},
		"stays open": {domain.SetSuspend(domain.Between(nas, home), "false"), []swap{{"  - {name: far, exit_node: relay}\n",
			"  - {name: far, exit_node: relay}\n\nlinks:\n  - between: [nas, relay-home]\n    suspend: false\n"}}},
		"exit":    {domain.SetExit(nas, relay), []swap{{"{name: nas}", "{name: nas, exit: far, chains: [home]}"}}},
		"no exit": {domain.SetExit(laptop, ""), []swap{{"# this machine\n", "# this machine\n    tunnel: false\n"}}},
		"site":    {domain.AddSite(home, "example.net"), []swap{{"  - default", "  - domain-suffix:example.net -> chain:home\n  - default"}}},
		"direct":  {domain.AddSite("", "example.com"), []swap{{"example.com -> chain:far", "example.com -> direct"}}},
		"no site": {domain.RemoveSite("example.com"), []swap{{"  - domain-suffix:example.com -> chain:far\n", ""}}},
		"no talk": {domain.SwitchTalk(domain.Between(laptop, nas)), []swap{{"  - [laptop, relay-home, nas]\n", ""}, {"  - [laptop, relay, nas]\n", ""}}},
		"link":    {domain.Unlink(domain.Between(nas, relay)), []swap{{"  - [nas, relay]\n", ""}, {"  - [laptop, relay, nas]\n", ""}, {"  - [desktop, relay, nas]\n", "  - [nas, relay-home, relay]\n"}}}, // for the sites
		"the space's default": {domain.SetDefault("", "transports.udp.idle_check", "30s-1m"), []swap{{"  - {name: far, exit_node: relay}\n",
			"  - {name: far, exit_node: relay}\ndefaults:\n  transports: {udp: {idle_check: {min: 30s, max: 1m}}}\n"}}},
		"a node's default": {domain.SetDefault(nas, "kill_switch", "on"), []swap{{"{name: nas}", "{name: nas, defaults: {kill_switch: true}}"}}},
		"rename":           {domain.Rename(nas, "attic"), []swap{{"{name: nas}", "{name: attic}"}, {"[nas,", "[attic,"}, {"[nas,", "[attic,"}, {", nas]", ", attic]"}, {", nas]", ", attic]"}, {", nas]", ", attic]"}, {", nas]", ", attic]"}}},
	} {
		want := example.Spec
		for _, s := range test.want {
			want = strings.Replace(want, s[0], s[1], 1)
		}
		o.do(domain.Do(test.edit))
		if got := o.text(); got != want {
			t.Errorf("%s:\n%s", name, got)
		}
		if n := len(o.lines()); n != 1 {
			t.Errorf("%s: %q", name, o.lines())
		}
		// taken back line by line, nothing is left of it
		o.do(func(s *domain.Space) error { return s.TakeBack(o.view().Changes[0].ID) })
		if got := o.text(); got != example.Spec {
			t.Fatalf("%s, taken back:\n%s", name, got)
		}
	}
}

func TestWhomADefaultReaches(t *testing.T) {
	o := newAdmin(t, example.Spec)
	set := func(name, key, value string) domain.Action {
		if name == "" {
			return domain.Do(domain.SetDefault("", key, value))
		}
		return domain.Do(domain.SetDefault(o.id(name), key, value))
	}
	const wakeUp = "transports.udp.wakeup_limit_seconds"
	has := func(name, key string) edit.DefaultView {
		t.Helper()
		for _, d := range o.node(o.id(name)).Defaults {
			if d.Key == key {
				return d
			}
		}
		return edit.DefaultView{}
	}
	o.do(set("", "kill_switch", "on"), set("nas", "kill_switch", "off"), set("", "kill_switch", "off"), set("", "kill_switch", "on"))
	o.wantLines("+ kill switch on for laptop, desktop", "+ nas kill switch off")
	if l, n, r := has("laptop", "kill_switch"), has("nas", "kill_switch"), has("relay", "kill_switch"); l.Value != "on" || l.Own || !l.Changed || n.Value != "off" || !n.Own || r.Key != "" {
		t.Errorf("%+v, %+v, %+v", l, n, r)
	}
	o.do(set("nas", "kill_switch", ""))
	o.wantLines("+ kill switch on for laptop, desktop, nas")
	if n := has("nas", "kill_switch"); n.Value != "on" || n.Own {
		t.Errorf("set back: %+v", n)
	}
	o.do(set("", "kill_switch", ""), set("", "egress", "on"))
	o.wantLines("+ egress on for new nodes")
	for _, n := range o.view().Nodes {
		if slices.ContainsFunc(n.Defaults, func(d edit.DefaultView) bool { return d.Changed || d.Key == "egress" }) {
			t.Errorf("a default for new nodes shows on %+v", n)
		}
	}

	// the two ends of a link need the same timings
	o.do((*domain.Space).TakeAllBack, set("", wakeUp, "5"), set("nas", wakeUp, "7"))
	if n, r := has("nas", wakeUp), has("relay", wakeUp); !slices.Equal(n.Unlike, []string{"relay-home 5", "relay 5"}) || !slices.Equal(r.Unlike, []string{"nas 7"}) {
		t.Errorf("%+v, %+v", n, r)
	}
	if l := has("laptop", wakeUp); len(l.Unlike) > 0 {
		t.Errorf("%+v", l)
	}

	for _, act := range []domain.Action{set("relay", "kill_switch", "on"), set("nas", "egress", "on"), set("", "exit", "far"), set("nas", wakeUp, "31")} {
		before := o.text()
		if err := o.try(act); err == nil || o.text() != before {
			t.Errorf("%v\n%s", err, o.text())
		}
	}

	// nas has a timing of its own for a transport that none of its links has
	o = newAdmin(t, strings.Replace(example.Spec, "{name: nas}", "{name: nas, defaults: {transports: {pigeon: {wakeup_limit_seconds: 7}}}}", 1)+
		"\ndefaults: {transports: {pigeon: {wakeup_limit_seconds: 5}}}\n")
	o.do(set("", "transports.pigeon.idle_check", "30s-1m"))
	o.wantLines("+ pigeon idle check 30s-1m for no node")
}

// The canvas shows no transport that the builder doesn't know, and its edits leave
// it there.
func TestEditsKeepAnUnknownTransport(t *testing.T) {
	const spec = `nodes:
  - {name: laptop}
  - {name: nas}
  - name: relay
    lan: false
    tunnel: false
    endpoints:
      - {transport: pigeon, settings: loft-7}
      - udp://198.51.100.7:443
      - {transport: dove, address: "198.51.100.8:4600"}
    ingress: true
  - name: relay-home
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.10:443]
    ingress: true
paths:
  - [laptop, relay]
  - [nas, relay-home]
`
	o := newAdmin(t, spec)
	o.wantLines()
	o.do(domain.Do(domain.SetAddress(o.id("relay"), "203.0.113.1")))
	moved := strings.Replace(spec, "198.51.100.7", "203.0.113.1", 1)
	if o.text() != moved {
		t.Errorf("a new address:\n%s", o.text())
	}
	nas, relay := o.id("nas"), o.id("relay")
	o.do(func(s *domain.Space) error { return s.Pull(domain.Physical, nas, relay) })
	if want := moved + "  - [nas, relay]\n"; o.text() != want {
		t.Errorf("a new link:\n%s", o.text())
	}
}

func TestEditsKeepAP2PLink(t *testing.T) {
	const link = "links:\n  - {between: [laptop, relay], transports: [%s]}\n"
	spec := strings.NewReplacer("rules:\n", fmt.Sprintf(link, "p2p, reality, udp")+"  - {between: [laptop, desktop], transports: [p2p]}\nrules:\n",
		"  - [laptop, relay-home, desktop]\n", "  - [laptop, desktop]\n  - [laptop, relay-home, desktop]\n",
		"{name: example}", "{name: example, stun: [\"198.51.100.9:3478\"], nostr: [\"wss://198.51.100.9\"]}").Replace(example.Spec)
	o := newAdmin(t, spec)
	o.wantLines()
	o.write(strings.Replace(spec, `stun: ["198.51.100.9:3478"]`, "stun: off", 1))
	o.wantLines("− STUN servers 198.51.100.9:3478")
	o.do(func(s *domain.Space) error { return s.TakeBack("default::stun") })
	if o.text() != spec {
		t.Errorf("the space's own STUN server is back as\n%s", o.text())
	}
	o.write(spec)
	laptop, relay := o.id("laptop"), o.id("relay")
	o.do(domain.Do(domain.SetAddress(relay, "203.0.113.1")), domain.Do(domain.RaiseTransport(domain.Between(laptop, relay), "reality")))
	want := strings.NewReplacer("198.51.100.7", "203.0.113.1", "p2p, reality, udp", "reality, p2p, udp").Replace(spec)
	if v := o.view(); o.text() != want || v.CantBuild != "" {
		t.Errorf("%q\n%s", v.CantBuild, o.text())
	}
}

// sparse is the example without talks and sites: its map leaves out the devices'
// links to relay, whose exit they have no use for.
var sparse = regexp.MustCompile(`(?m)^  - (\[\w+, [\w-]+, \w+\]|domain-suffix.*)\n`).ReplaceAllString(example.Spec, "")

// kinds has rules that the canvas shows as the spec writes them.
var kinds = strings.Replace(example.Spec, "rules:\n", "rules:\n  - cidr:203.0.113.0/24 -> chain:far\n  - domain:www.example.net -> chain:home\n", 1)

// picks lets a member pick an exit, and keeps a transport for when the other fails.
var picks = strings.NewReplacer(
	"{name: desktop}", "{name: desktop, exits: [far]}",
	"\nrules:\n", "\nlinks:\n  - {between: [laptop, relay], transports: [reality], fallback: [udp]}\n  - {between: [desktop, relay], transports: [udp], fallback: [reality]}\n"+
		"  - {between: [relay-home, relay], transports: [reality], fallback: [udp], by_egress_interface: [reality]}\nrules:\n",
).Replace(example.Spec)

// What the canvas doesn't show of them stays through its edits, until it goes with
// what it names.
func TestEditsKeepWhatAMemberMayPick(t *testing.T) {
	o := newAdmin(t, picks)
	laptop, desktop, nas, home, relay := o.id("laptop"), o.id("desktop"), o.id("nas"), o.id("relay-home"), o.id("relay")
	kept := func(what string, want ...string) {
		t.Helper()
		for _, text := range want {
			if !strings.Contains(o.text(), text) {
				t.Errorf("%s: no %q in\n%s", what, text, o.text())
			}
		}
		o.wantBuildable(what)
	}
	const fallback = "transports: [reality], fallback: [udp]}"
	o.do(domain.Do(domain.SetExit(nas, relay)), domain.Do(domain.Rename(relay, "far-away")))
	kept("other edits", "exits: [far]", fallback)
	o.do(domain.Do(domain.RaiseTransport(domain.Between(laptop, relay), "udp")))
	if kept("raised", "transports: [udp, reality]}"); strings.Contains(o.text(), fallback) {
		t.Errorf("a fallback that goes first:\n%s", o.text())
	}
	o.do((*domain.Space).Undo)
	o.do(domain.Do(domain.RaiseTransport(domain.Between(home, relay), "udp")))
	kept("raised between servers", "transports: [udp, reality], by_egress_interface: [reality]}")
	o.do((*domain.Space).Undo)
	// Nothing else sends the desktop there, so its link was the only way.
	o.do(domain.Do(domain.RemoveSite("example.com")), domain.Do(domain.RemoveSite("example.org")))
	kept("no site goes there", "exits: [far]", fallback)
	o.do(domain.Do(domain.Unlink(domain.Between(desktop, relay))))
	kept("the way to the exit goes", fallback)
	if strings.Contains(o.text(), "exits: [far]") {
		t.Errorf("an exit without a way to it:\n%s", o.text())
	}
	o.do((*domain.Space).Undo, domain.Do(domain.Remove(relay)))
	kept("the exit goes")
	if strings.Contains(o.text(), "[far") {
		t.Errorf("the exit is gone:\n%s", o.text())
	}
	o.do((*domain.Space).TakeAllBack)
	if o.text() != picks {
		t.Errorf("%s", o.text())
	}
	// The canvas shows neither, so it says that the draft has more.
	for _, edit := range []*strings.Replacer{strings.NewReplacer("exits: [far]", "exits: [home]"), strings.NewReplacer("[reality], fallback: [udp]", "[reality, udp]"), strings.NewReplacer(", by_egress_interface: [reality]", "")} {
		o.write(edit.Replace(picks))
		if v := o.view(); !o.unseen() || v.CantBuild != "" {
			t.Errorf("%q, %q", v.CantBuild, o.lines())
		}
	}
}

func TestARuleOfAnotherKind(t *testing.T) {
	o := newAdmin(t, kinds)
	home, relay := o.id("relay-home"), o.id("relay")
	sites := map[domain.NodeID][]string{}
	for _, e := range o.view().ExitNodes {
		sites[e.Server] = append(sites[e.Server], e.Sites...)
	}
	if want := (map[domain.NodeID][]string{relay: {"cidr:203.0.113.0/24", "example.com", "example.org"}, home: {"domain:www.example.net"}}); !reflect.DeepEqual(sites, want) {
		t.Errorf("%+v", sites)
	}
	// all of example.net but that one name: the first match wins
	o.do(domain.Do(domain.AddSite(relay, "example.net")))
	if !strings.Contains(o.text(), "  - domain:www.example.net -> chain:home\n  - domain-suffix:example.com -> chain:far\n  - domain-suffix:example.org -> chain:far\n  - domain-suffix:example.net -> chain:far\n") {
		t.Errorf("%s", o.text())
	}
	o.do((*domain.Space).Undo, domain.Do(domain.RemoveSite("cidr:203.0.113.0/24")))
	if o.text() != strings.Replace(kinds, "  - cidr:203.0.113.0/24 -> chain:far\n", "", 1) {
		t.Errorf("%s", o.text())
	}
	o.wantLines("· example.com, example.org through relay")
	o.do(domain.Do(domain.Remove(relay)))
	if strings.Contains(o.text(), "chain:far") || !strings.Contains(o.text(), "domain:www.example.net -> chain:home") || o.view().CantBuild != "" {
		t.Errorf("%s\n%s", o.view().CantBuild, o.text())
	}
	o.do((*domain.Space).TakeAllBack)
	if o.text() != kinds {
		t.Errorf("%s", o.text())
	}
}

func TestADirectSite(t *testing.T) {
	const hand = "rules:\n  - domain:www.example.net -> direct # by hand\n  - domain-suffix:net -> block\n  - cidr:203.0.113.0/24 -> direct\n"
	spec := strings.Replace(example.Spec, "rules:\n", hand, 1)
	o := newAdmin(t, spec)
	relay := o.id("relay")
	direct := func() (sites []string) {
		for _, e := range o.view().ExitNodes {
			if e.Server == "" {
				sites = append(sites, e.Sites...)
			}
		}
		return sites
	}
	if got := direct(); got != nil {
		t.Errorf("what isn't a site is shown as one: %q", got)
	}
	texts := []string{spec}
	for _, step := range []struct {
		edit domain.Edit
		rule string
		line string
	}{
		{domain.AddSite("", " Example.NET"), "example.net -> direct", "· example.net direct"},
		{domain.AddSite(relay, "example.net"), "example.net -> chain:far", "· example.net, example.com, example.org through relay"},
		{domain.AddSite("", "example.net"), "example.net -> direct", "· example.net direct"},
	} {
		o.do(domain.Do(step.edit))
		want := strings.Replace(spec, "# by hand\n", "# by hand\n  - domain-suffix:"+step.rule+"\n", 1)
		if o.text() != want {
			t.Errorf("%s", o.text())
		}
		if v := o.view(); v.CantBuild != "" || len(v.CutOff) > 0 {
			t.Errorf("%q, %q", v.CantBuild, v.CutOff)
		}
		o.wantLines(step.line)
		texts = append(texts, o.text())
	}
	for i := len(texts) - 2; i >= 0; i-- {
		if o.do((*domain.Space).Undo); o.text() != texts[i] {
			t.Errorf("undo %d:\n%s", i, o.text())
		}
	}

	// one step takes it from the server, and its one line gives it back
	o.do(domain.Do(domain.AddSite("", "example.com")))
	o.wantLines("· example.com direct")
	o.do(domain.Do(domain.RemoveSite("example.org")))
	o.wantLines("· no sites through relay", "· example.com direct")
	o.do(func(s *domain.Space) error { return s.TakeBack("sites:") }, func(s *domain.Space) error { return s.TakeBack("sites:" + string(relay)) })
	if o.text() != spec {
		t.Errorf("%s", o.text())
	}

	// somebody else puts it where another rule has the say
	o.do(domain.Do(domain.AddSite("", "example.net")))
	if err := example.Build(o.dir); err != nil {
		t.Fatal(err)
	}
	const rule = "  - domain-suffix:example.net -> direct\n"
	o.write(strings.Replace(strings.Replace(o.text(), rule, "", 1), "  - cidr:", rule+"  - cidr:", 1))
	if o.get(); !o.unseen() {
		t.Error("a site behind the rule that blocks it is no change")
	}
}

func TestOfTwoRulesForASiteTheFirstCounts(t *testing.T) {
	const first, second = "  - domain-suffix:example.com -> chain:far\n", "  - domain-suffix:example.com -> direct\n"
	o := newAdmin(t, strings.Replace(example.Spec, first, first+second, 1))
	if exits := o.view().ExitNodes; len(exits) != 2 {
		t.Errorf("%+v", exits)
	}
	o.do(domain.Do(domain.RemoveSite("example.com")))
	if o.text() != strings.Replace(example.Spec, first, "", 1) {
		t.Errorf("%s", o.text())
	}
	o.wantLines("· example.org through relay")
}

// Before there is a server, and with no rules.
func TestADirectSiteWithoutAServer(t *testing.T) {
	const spec = "nodes:\n  - {name: laptop}\n  - {name: desktop}\n  - {name: nas}\n"
	o := newAdmin(t, spec)
	o.do(domain.Do(domain.AddSite("", "example.net")))
	if v := o.view(); v.CantBuild != "" || len(v.ExitNodes) != 1 {
		t.Errorf("%q, %+v", v.CantBuild, v.ExitNodes)
	}
	if err := example.Build(o.dir); err != nil {
		t.Errorf("%v\n%s", err, o.text())
	}
}

func TestALinkStaysInTheMapWithoutItsExit(t *testing.T) {
	o := newAdmin(t, sparse)
	nas, desktop, home, relay := o.id("nas"), o.id("desktop"), o.id("relay-home"), o.id("relay")
	o.do(domain.Do(domain.SetExit(nas, relay)))
	moved := strings.Replace(sparse, "{name: nas}", "{name: nas, exit: far, chains: [home]}", 1)
	if o.text() != moved {
		t.Errorf("%s", o.text())
	}
	if v := o.view(); len(v.CutOff) > 0 || v.CantBuild != "" {
		t.Errorf("%q, %q", v.CutOff, v.CantBuild)
	}
	o.wantLines("· nas internet through relay")
	o.do(domain.Do(domain.Unlink(domain.Between(nas, home)))) // its chain needs a path
	if v := o.view(); len(v.CutOff) != 1 || v.CantBuild != "" || strings.Contains(o.text(), "chains: [home]") {
		t.Errorf("%q, %q\n%s", v.CutOff, v.CantBuild, o.text())
	}
	o.do((*domain.Space).Undo, domain.Do(domain.SetExit(nas, home)))
	if o.text() != sparse {
		t.Errorf("%s", o.text())
	}

	// once it is in the live map, the same goes for the way back, and for a site's
	o.do(domain.Do(domain.SetExit(nas, relay)), domain.Do(domain.AddSite(relay, "example.com")))
	if err := example.Build(o.dir); err != nil {
		t.Fatal(err)
	}
	o.do(domain.Do(domain.SetExit(nas, home)), domain.Do(domain.RemoveSite("example.com")))
	if v := o.view(); len(v.CutOff) > 0 || o.unseen() || strings.Count(o.text(), "far]") != 3 {
		t.Errorf("%q, %q\n%s", v.CutOff, o.lines(), o.text())
	}
	// a link drawn anew is one in the map
	o.do(domain.Do(domain.Unlink(domain.Between(desktop, relay))))
	if n := strings.Count(o.text(), "far]"); n != 2 {
		t.Errorf("%d devices keep it\n%s", n, o.text())
	}
	o.do(func(s *domain.Space) error { return s.Pull(domain.Physical, desktop, relay) })
	if n := strings.Count(o.text(), "far]"); n != 3 {
		t.Errorf("%d devices have it\n%s", n, o.text())
	}
}

func TestADeviceWhoseExitGoesTakesTheSpaces(t *testing.T) {
	spec := strings.Replace(example.Spec, "{name: nas}", "{name: nas, exit: far}", 1)
	spec = strings.Replace(spec, "  - [nas, relay-home]\n", "", 1)
	o := newAdmin(t, spec)
	nas, home, relay := o.id("nas"), o.id("relay-home"), o.id("relay")
	exit := func() domain.NodeID { return o.node(nas).ExitNode }
	o.do(domain.Do(domain.Remove(relay)))
	if exit() != home || strings.Count(o.text(), "tunnel: false") != 1 || o.view().CantBuild != "" {
		t.Errorf("%q, %s\n%s", exit(), o.view().CantBuild, o.text())
	}
	o.do(func(s *domain.Space) error { return s.TakeBack("node:" + string(relay)) })
	if exit() != relay || o.text() != spec {
		t.Errorf("%q\n%s", exit(), o.text())
	}
	o.do(domain.Do(domain.Remove(home))) // the space's own
	if desktop := o.node(o.id("desktop")); exit() != relay || desktop.ExitNode != "" {
		t.Errorf("%q, %+v", exit(), desktop)
	}
	o.do((*domain.Space).TakeAllBack)
	o.wantLines()
}

func TestAnEarlierMapBringsItsVariables(t *testing.T) {
	spec := strings.ReplaceAll(example.Spec, "198.51.100.7", "${RELAY}")
	t.Setenv("RELAY", "198.51.100.7")
	o := newAdmin(t, spec)
	if err := os.Unsetenv("RELAY"); err != nil { // the app was started without it
		t.Fatal(err)
	}
	o.do(domain.Do(domain.SetAddress(o.id("relay"), "203.0.113.1")))
	if err := example.Build(o.dir); err != nil {
		t.Fatal(err)
	}
	o.do(func(s *domain.Space) error { return s.Restore(1) })
	if v := o.view(); v.CantBuild != "" || o.text() != spec {
		t.Errorf("%q\n%s", v.CantBuild, o.text())
	}
	o.wantLines("· relay address 198.51.100.7")
}

// TestRandomEdits checks after each that the spec says what was wanted, and that
// undo leads back through the very same texts.
func TestRandomEdits(t *testing.T) {
	seeds := uint64(10) // 100 were tried
	if testing.Short() {
		seeds = 2
	}
	for seed := range seeds {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 7))
			spec := []string{example.Spec, sparse, kinds, picks}[seed%4]
			o := newAdmin(t, spec)
			texts, done := []string{o.text()}, 0
			for range 40 {
				v := o.view()
				there := slices.DeleteFunc(v.Nodes, func(n edit.NodeView) bool { return n.State == edit.Gone })
				pick := func() domain.NodeID { return there[r.IntN(len(there))].ID }
				a, b := pick(), pick()
				option := [][]string{{"kill_switch", "on", "off", ""}, {"split_tunnel", "off", ""}, {"dns.upstream", "192.0.2.53, 2001:db8::53", ""}, {"egress", "on", ""},
					{"link_redial_interval_ms", "0", "500", ""}, {"transports.udp.idle_check", "30s-1m", "5s-5s", ""}, {"transports.udp.wakeup_limit_seconds", "5", ""}}[r.IntN(7)]
				acts := map[string]domain.Action{
					"remove": domain.Do(domain.Remove(a)), "unlink": domain.Do(domain.Unlink(domain.Between(a, b))),
					"exit": domain.Do(domain.SetExit(a, b)), "no exit": domain.Do(domain.SetExit(a, "")), "talk": domain.Do(domain.SwitchTalk(domain.Between(a, b))),
					"address":   domain.Do(domain.SetAddress(a, fmt.Sprintf("192.0.2.%d", 1+r.IntN(200)))),
					"port":      domain.Do(domain.SetPort(a, fmt.Sprint(1000+r.IntN(9)))),
					"site":      domain.Do(domain.AddSite(a, fmt.Sprintf("s%d.example.net", r.IntN(4)))),
					"direct":    domain.Do(domain.AddSite("", fmt.Sprintf("s%d.example.net", r.IntN(4)))),
					"no site":   domain.Do(domain.RemoveSite("s1.example.net")),
					"no rule":   domain.Do(domain.RemoveSite("domain:www.example.net")),
					"rename":    domain.Do(domain.Rename(a, fmt.Sprintf("m%d", r.IntN(9)))),
					"transport": domain.Do(domain.SwitchTransport(domain.Between(a, b), "udp")),
					"raise":     domain.Do(domain.RaiseTransport(domain.Between(a, b), "udp")),
					"suspend":   domain.Do(domain.SetSuspend(domain.Between(a, b), []string{"", "true", "false"}[r.IntN(3)])),
					"link":      func(s *domain.Space) error { return s.Pull(domain.Physical, a, b) },
					"pull":      func(s *domain.Space) error { return s.Pull(domain.Overlay, a, b) },
					"device":    edit.Add(nil, new(domain.NodeID)),
					"default":   domain.Do(domain.SetDefault([]domain.NodeID{"", a}[r.IntN(2)], option[0], option[1+r.IntN(len(option)-1)])),
					"back": func(s *domain.Space) error {
						if len(v.Changes) > 0 {
							return s.TakeBack(v.Changes[r.IntN(len(v.Changes))].ID)
						}
						return nil
					},
				}
				names := make([]string, 0, len(acts))
				for name := range acts {
					names = append(names, name)
				}
				slices.Sort(names)
				name := names[r.IntN(len(names))]
				before := o.text()
				if len(there) < 3 && name == "remove" {
					continue
				}
				err := o.try(acts[name])
				var refused *ports.RefusedError
				var taken *ports.KeyTakenError
				if ddd.IsDomainError(err) || errors.As(err, &refused) || errors.As(err, &taken) {
					if refused != nil && refused.Reason == "change it in spec.yaml" {
						t.Errorf("%s: %s", name, refused.Reason)
					}
					if o.text() != before {
						t.Fatalf("%s was refused, and the spec is another", name)
					}
					continue
				}
				if err != nil {
					t.Fatalf("%s: %v", name, err)
				}
				now := o.get().Snapshot()
				if now.Broken != "" || o.get().CheckSeen() != nil {
					t.Fatalf("%s: %+v", name, now)
				}
				if len(now.Past) > done {
					done, texts = len(now.Past), append(texts, o.text())
				}
				// with the default exit gone, a device that was outside stays there: said, and not drawn
				gone := strings.Contains(o.text(), "default -> direct")
				for _, line := range o.lines() {
					if strings.Contains(line, "other settings") && !gone {
						t.Fatalf("%s left something behind that the canvas can't show: %q\n%s", name, o.lines(), o.text())
					}
				}
			}
			for i := len(texts) - 2; i >= 0; i-- {
				o.do((*domain.Space).Undo)
				if o.text() != texts[i] {
					t.Fatalf("undo %d leads to another text", i)
				}
			}
			for i := 1; i < len(texts); i++ {
				o.do((*domain.Space).Redo)
				if o.text() != texts[i] {
					t.Fatalf("redo %d leads to another text", i)
				}
			}
			o.do((*domain.Space).TakeAllBack)
			if o.text() != spec || len(o.lines()) > 0 {
				t.Errorf("all taken back, and still %q", o.lines())
			}
			if public, _ := filepath.Glob(filepath.Join(o.dir, "keys", "*.pub")); len(public) != 6 {
				t.Errorf("%q", public)
			}
		})
	}
}

// nobody listens to the events.
type nobody struct{}

func (nobody) Publish(context.Context, ddd.Transaction, ...ddd.DomainEvent) error { return nil }

func TestAHandEditWins(t *testing.T) {
	o := newAdmin(t, example.Spec)
	nas := o.id("nas")
	o.do(domain.Do(domain.Rename(nas, "attic")))
	s := o.get()
	if err := domain.Do(domain.Rename(nas, "cellar"))(s); err != nil {
		t.Fatal(err)
	}
	byHand := strings.Replace(o.text(), "# rented until May", "# rented until June", 1)
	o.write(byHand)
	if err := o.Save(context.Background(), ddd.NoTransaction, s); err == nil || o.text() != byHand {
		t.Fatalf("%v\n%s", err, o.text())
	}
	if s = o.get(); s.CheckSeen() == nil || o.view().CanUndo {
		t.Errorf("reread %v, undo %v", s.CheckSeen(), o.view().CanUndo)
	}
	// an act meant for what was there before is refused once
	acts, rename := edit.NewCommands(o.db, o, o, nil, nobody{}), domain.Do(domain.Rename(nas, "cellar"))
	if err := acts.Act(t.Context(), rename); reason(err) != "spec.yaml was changed, look again" || o.text() != byHand {
		t.Errorf("%v\n%s", err, o.text())
	}
	if err := acts.Act(t.Context(), rename); err != nil {
		t.Error(err)
	}
	if got := o.text(); got != strings.ReplaceAll(strings.ReplaceAll(byHand, "attic", "cellar"), "in the cellar", "in the attic") {
		t.Errorf("%s", got)
	}

	// what the canvas doesn't know is a change, and can be taken back
	o.do((*domain.Space).TakeAllBack)
	o.write(strings.Replace(o.text(), "    relay: true\n", "    relay: true\n    link_mtu: 1400\n", 1))
	o.wantLines("· spec.yaml other settings")
	o.do((*domain.Space).TakeIn, func(s *domain.Space) error { return s.TakeBack("spec:") })
	if o.text() != example.Spec {
		t.Errorf("%s", o.text())
	}
	// a comment is no change, and what says nothing new is left where it is
	o.write("# mine\n" + strings.Replace(o.text(), "{name: desktop}", "{name: desktop, chains: [home]}", 1))
	o.do((*domain.Space).TakeIn, domain.Do(domain.Rename(nas, "attic")))
	if !strings.Contains(o.text(), "chains: [home]") {
		t.Errorf("%s", o.text())
	}
}

func TestABrokenSpec(t *testing.T) {
	o := newAdmin(t, example.Spec)
	nas := o.id("nas")
	o.do(domain.Do(domain.Rename(nas, "attic")))
	good := o.text()
	broken := strings.Replace(good, "ingress: true", "ingress: perhaps", 1)
	o.write(broken)
	v := o.view()
	if !strings.HasPrefix(v.CantBuild, "spec.yaml, line 13: ") || strings.Contains(v.CantBuild, "\n") || len(v.Nodes) != 5 {
		t.Fatalf("%q, %d machines", v.CantBuild, len(v.Nodes))
	}
	if err := o.try(domain.Do(domain.Rename(nas, "cellar"))); reason(err) != v.CantBuild {
		t.Error(err)
	}
	o.do(func(s *domain.Space) error { return s.Move(nas, domain.Position{X: 7}) })
	if o.text() != broken {
		t.Error("moving a card wrote the spec")
	}
	if err := os.Remove(filepath.Join(o.dir, "spec.yaml")); err != nil {
		t.Fatal(err)
	}
	if v = o.view(); v.CantBuild == "" || strings.Contains(v.CantBuild, o.dir) {
		t.Errorf("%q", v.CantBuild)
	}
	o.write(good)
	if v = o.view(); v.CantBuild != "" || o.node(nas).X != 7 {
		t.Errorf("%+v", v)
	}
}

func TestARenameMovesThePublicFileOnly(t *testing.T) {
	o := newAdmin(t, example.Spec)
	nas, key, public := o.id("nas"), o.file("keys/nas.key"), o.file("keys/nas.pub")
	o.do(domain.Do(domain.Rename(nas, "attic")))
	if _, err := os.Stat(filepath.Join(o.dir, "keys/nas.pub")); err == nil || o.file("keys/nas.key") != key || o.id("attic") != nas {
		t.Errorf("%v", err)
	}
	if o.view().CantBuild != "" {
		t.Error(o.view().CantBuild)
	}
	o.do((*domain.Space).Undo)
	if got := o.file("keys/nas.pub"); !reflect.DeepEqual(strings.Split(got, "\n")[1:], strings.Split(public, "\n")[1:]) {
		t.Errorf("%s", got)
	}
	// two that swap their names
	desktop := o.id("desktop")
	o.do(domain.Do(domain.Rename(nas, "x")), domain.Do(domain.Rename(desktop, "nas")), domain.Do(domain.Rename(nas, "desktop")))
	if o.id("nas") != desktop || o.id("desktop") != nas {
		t.Error("they didn't")
	}
	o.do((*domain.Space).TakeAllBack)
	if o.id("nas") != nas || o.id("desktop") != desktop || o.text() != example.Spec {
		t.Error("they are not back")
	}

	if err := os.Rename(filepath.Join(o.dir, "keys/desktop.pub"), filepath.Join(o.dir, "keys/old.pub")); err != nil {
		t.Fatal(err)
	}
	err := edit.NewCommands(o.db, o, o, nil, nobody{}).Act(t.Context(), domain.Do(domain.Rename(nas, "old")))
	if code, _ := ddd.DomainErrorCode(err); code != "key_taken" || reason(err) != "keys/old.pub is another machine's" {
		t.Errorf("%s, %s", code, reason(err))
	}
}

func TestARemovedNodesNameIsFreeOnceItIsOut(t *testing.T) {
	o := newAdmin(t, example.Spec)
	keys := func(name string) string {
		_, keys, _ := strings.Cut(o.file("keys/"+name+".pub"), "\n") // after the comment, which has a name
		return keys
	}
	nas, desktop := o.id("nas"), o.id("desktop")
	nasKeys, desktopKeys := keys("nas"), keys("desktop")
	k := keyfile.NewNodeKeys()
	machine := keyfile.NodePublic().Text("", map[keyfile.Field]string{
		keyfile.NodeID(): k.ID.String(), keyfile.MapPublicKey(): k.Map.Public().String(), keyfile.WireGuardPublicKey(): k.WireGuard.Public().String(),
	})
	rename := domain.Do(domain.Rename(desktop, "nas"))
	refused := func(what string, err error) {
		t.Helper()
		if no := (*ports.RefusedError)(nil); !errors.As(err, &no) || no.Reason != "nas is in the space until you publish" {
			t.Errorf("%s: %v", what, err)
		}
	}

	o.do(domain.Do(domain.Remove(nas)))
	refused("a rename before the map is out", o.try(rename))
	refused("a machine before the map is out", o.AddPublic("nas", machine))
	o.do((*domain.Space).Undo)
	if o.id("nas") != nas || keys("nas") != nasKeys {
		t.Error("undo didn't bring it back")
	}
	o.do(domain.Do(domain.Remove(nas)))
	if err := example.Build(o.dir); err != nil {
		t.Fatal(err)
	}

	o.do(func(s *domain.Space) error { return s.Restore(1) })
	if taken := (*ports.KeyTakenError)(nil); !errors.As(o.AddPublic("nas", machine), &taken) {
		t.Error("the name of a node that is back in the draft is free")
	}
	o.do((*domain.Space).Undo)

	o.do(rename)
	if keys("nas") != desktopKeys || o.id("nas") != desktop {
		t.Error("the name leads to the removed node's keys")
	}
	o.do(func(s *domain.Space) error { return s.Restore(1) })
	if o.id("nas") != nas || keys("nas") != nasKeys || keys("desktop") != desktopKeys {
		t.Error("the earlier map didn't bring them back")
	}
	if v := o.view(); v.CantBuild != "" {
		t.Error(v.CantBuild)
	}
	o.do((*domain.Space).TakeAllBack)

	if err := o.AddPublic("nas", machine); err != nil {
		t.Fatal(err)
	}
	if taken := (*ports.KeyTakenError)(nil); !errors.As(o.try(rename), &taken) {
		t.Error("the only copy of a machine's keys isn't in the way")
	}
	if !strings.Contains(o.file("keys/nas.pub"), k.ID.String()) {
		t.Error("it is gone")
	}
}

// A machine that was set up is a node like those that the admin wrote.
func TestAMachineInTheSpec(t *testing.T) {
	o := newAdmin(t, example.Spec)
	setUp := func(name string, on domain.Switches) domain.NodeID {
		t.Helper()
		var bare domain.NodeID
		o.do(edit.AddMachine(nil, &bare))
		o.do(domain.Do(domain.Rename(bare, name)))
		before := o.text()
		o.do(domain.SetMachine(bare, func(m *domain.Machine) error {
			m.Picked, m.Address, m.Site, m.Target = on, netip.MustParseAddr("2001:db8::5"), "www.example.net", netip.MustParseAddrPort("[2001:db8::80]:443")
			return nil
		}))
		if o.text() != before {
			t.Errorf("a machine that isn't set up is in the spec\n%s", o.text())
		}
		k := keyfile.NewNodeKeys()
		dir := t.TempDir()
		if err := devmap.WriteNodePublic(dir, name, devmap.NodePublic{ID: k.ID, Map: k.Map.Public(), WireGuard: k.WireGuard.Public()}); err != nil {
			t.Fatal(err)
		}
		file, err := os.ReadFile(filepath.Join(dir, keyfile.NodePublicFile(name)))
		if err != nil {
			t.Fatal(err)
		}
		id, err := o.NodeOf(file)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 { // again is the same
			if err := o.AddPublic(name, file); err != nil {
				t.Fatal(err)
			}
		}
		o.do(domain.SetUp(bare, id, on))
		o.wantBuildable(name)
		return id
	}
	hidden := setUp("hidden", domain.Switches{Relay: true})
	o.wantLines("+ hidden server")
	server := setUp("server", domain.Switches{Ingress: true, Relay: true, Egress: true})
	home := setUp("home", domain.Switches{LAN: true, Ingress: true, Egress: true})
	if n := o.get().Snapshot().Draft.Node(home); n.ClosedOff || n.Tunnel || len(n.Endpoints) != 1 {
		t.Errorf("home is %+v", n)
	}
	if err := o.try(domain.Do(domain.SwitchOff(home, "lan"))); err == nil {
		t.Error("a member's machine becomes a server with one press, which its config.json doesn't have")
	}
	if err := o.AddPublic("server", []byte(o.file("keys/relay.pub"))); err == nil {
		t.Error("another machine's keys went into a file that is taken")
	}

	laptop := o.id("laptop")
	o.do(func(s *domain.Space) error { return s.Pull(domain.Physical, laptop, server) })
	o.wantBuildable("a link")
	if err := o.try(domain.Do(domain.SwitchOff(server, "ingress"))); err == nil || reason(err) != "devices are still linked to server" {
		t.Errorf("ingress off: %v", reason(err))
	}
	for _, name := range []domain.Switch{"relay", "egress"} {
		o.do(domain.Do(domain.SwitchOff(server, name)))
		o.wantBuildable(string(name) + " off")
	}
	if err := o.try(domain.Do(domain.SwitchOff(hidden, "relay"))); err == nil || reason(err) != "one has to stay on" {
		t.Errorf("the last switch: %v", reason(err))
	}
	for off, want := range map[domain.Switch]string{
		"ingress": "devices are still linked to relay", "relay": "devices still talk through relay", "egress": "traffic still goes out through relay",
	} {
		if err := o.try(domain.Do(domain.SwitchOff(o.id("relay"), off))); err == nil || reason(err) != want {
			t.Errorf("%s off: %s", off, reason(err))
		}
	}
	for len(o.get().Snapshot().Past) > 0 {
		o.do((*domain.Space).Undo)
		o.wantBuildable("undone")
	}
}

// A member's machine is an exit node on the canvas as well: for a device's traffic and for
// sites, without a talk, which goes on and off beside it. It stays where its own traffic went
// before.
func TestAMembersMachineIsAnExitNode(t *testing.T) {
	o := newAdmin(t, strings.Replace(example.Spec, "{name: nas}", "{name: nas, egress: true}", 1))
	o.wantBuildable("egress on a member's machine")
	laptop, nas, desktop := o.id("laptop"), o.id("nas"), o.id("desktop")
	draft := func() domain.Network { return o.get().Snapshot().Draft }
	if err := o.try(domain.Do(domain.SetExit(nas, nas))); err == nil {
		t.Error("it is its own exit node")
	}
	if n := draft().Node(nas); n.ClosedOff || !n.Egress || !n.LAN || !n.Tunnel {
		t.Errorf("nas is %+v", n)
	}
	for _, name := range []string{"laptop", "desktop"} {
		if pair := domain.Between(o.id(name), nas); slices.Contains(draft().Talks, pair) {
			o.do(domain.Do(domain.SwitchTalk(pair)))
		}
	}
	o.do(domain.Do(domain.SetExit(laptop, nas)))
	o.wantBuildable("an exit node at home")
	wantTalks := func(when string, want ...domain.Pair) {
		t.Helper()
		var got []domain.Pair
		for _, p := range draft().Talks {
			if p.Has(nas) {
				got = append(got, p)
			}
		}
		if !slices.Equal(got, want) || draft().Node(laptop).ExitNode != nas {
			t.Errorf("%s: laptop leaves by %s, %v talk to nas", when, draft().Node(laptop).ExitNode, got)
		}
	}
	wantTalks("an exit node at home")
	o.do(domain.Do(domain.SwitchTalk(domain.Between(laptop, nas))))
	o.wantBuildable("they talk")
	wantTalks("they talk", domain.Between(laptop, nas))
	o.do(domain.Do(domain.SwitchTalk(domain.Between(laptop, nas))))
	o.wantBuildable("they don't talk")
	wantTalks("they don't talk")
	o.do(domain.Do(domain.SwitchOff(nas, "lan")))
	o.wantBuildable("an exit node without LAN")
	o.do(domain.Do(domain.AddSite(nas, "example.net")))
	o.wantBuildable("a site through it")
	wantTalks("a site through it")
	if sites := draft().SitesThrough(nas); !slices.Equal(sites, []string{"example.net"}) || draft().Node(desktop).ExitNode == nas {
		t.Errorf("sites %v through it, desktop leaves by %s", sites, draft().Node(desktop).ExitNode)
	}
	if err := o.try(domain.Do(domain.SwitchOff(nas, "egress"))); err == nil {
		t.Error("egress can be turned off while the laptop leaves there")
	}
	o.do(domain.Do(domain.SetExit(laptop, o.id("relay"))))
	o.wantBuildable("another exit node")
	if err := o.try(domain.Do(domain.SwitchOff(nas, "egress"))); err == nil {
		t.Error("egress can be turned off while a site goes there")
	}
	o.do(domain.Do(domain.RemoveSite("example.net")))
	o.do(domain.Do(domain.SwitchOff(nas, "egress")))
	o.wantBuildable("egress off")
}

func TestAMembersMachineThatLetsOthersInIsNoServer(t *testing.T) {
	o := newAdmin(t, `nodes:
  - {name: laptop}
  - name: desktop
    endpoints: [udp://198.51.100.7:443]
    ingress: true
  - name: relay
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.10:443]
    ingress: true
paths:
  - [laptop, desktop]
  - [laptop, relay]
`)
	o.wantLines()
	live, desktop, relay := o.Live(), o.id("desktop"), o.id("relay")
	if !slices.Equal(live.Telling, []domain.NodeID{desktop, relay}) || !slices.Equal(live.Servers, []domain.NodeID{relay}) {
		t.Errorf("desktop %s, relay %s: %+v", desktop, relay, live)
	}
}

// The exit of a node is named after its machine, and has another name in the map that the node
// is copied back from. It is copied where the spec was written by hand.
func TestANodeComesBackAfterItsExitWasRenamed(t *testing.T) {
	o := newAdmin(t, example.Spec)
	desktop, relay := o.id("desktop"), o.id("relay")
	o.write(strings.NewReplacer("chain:far", "chain:relay", "name: far", "name: relay", "{name: desktop}", "{name: desktop, exit: relay}").Replace(example.Spec))
	if err := example.Build(o.dir); err != nil {
		t.Fatal(err)
	}
	o.write(o.text() + "# by hand\n")
	o.do(domain.Do(domain.Rename(relay, "away")), domain.Do(domain.Remove(desktop)))
	if strings.Contains(o.text(), "chain:relay") || !strings.Contains(o.text(), "{name: away, exit_node: away}") {
		t.Errorf("the exit kept its name:\n%s", o.text())
	}
	o.do(func(s *domain.Space) error { return s.TakeBack(o.view().Changes[1].ID) }) // the desktop is gone
	if n := o.node(desktop); o.view().CantBuild != "" || n.ExitNode != relay || !strings.Contains(o.text(), "exit: away") {
		t.Errorf("%q\n%q\n%s", n.ExitNode, o.lines(), o.text())
	}
}

// Approve adds a device to the last map's spec and to the draft, so both need the way.
func TestWhereAWayOutIsMissing(t *testing.T) {
	o := newAdmin(t, example.AtHome)
	laptop, relay := o.id("laptop"), o.id("relay")
	want := func(what string, no domain.NodeID) {
		t.Helper()
		if got := o.get().Snapshot().Ahead.NoWay[laptop][relay]; got != no {
			t.Errorf("%s: no way to %q, want %q", what, got, no)
		}
	}
	want("nothing relays", relay)
	o.do(domain.Do(domain.SwitchHere(laptop, "relay")))
	want("only in the draft", relay)
	if err := example.Build(o.dir); err != nil {
		t.Fatal(err)
	}
	want("published", "")
	o.do(domain.Do(domain.Rename(relay, "away")))
	want("under another name in the draft", "")
	o.do(domain.Do(domain.SwitchHere(laptop, "relay")))
	want("only in the last map", relay)
}
