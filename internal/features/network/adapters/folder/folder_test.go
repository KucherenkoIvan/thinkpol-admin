package folder

import (
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/example"
	sqliteadapter "github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/sqlite"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/shared/infra/storage"
)

type owner struct {
	t   *testing.T
	dir string
	*Folder
}

func newOwner(t *testing.T, spec string) *owner {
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
	f, err := New(dir, sqliteadapter.NewSpaceRepository(db), nil)
	if err != nil {
		t.Fatal(err)
	}
	return &owner{t, dir, f}
}

func (o *owner) get() domain.Space {
	o.t.Helper()
	s, err := o.Get(context.Background(), ddd.NoTransaction)
	if err != nil {
		o.t.Fatal(err)
	}
	return s
}

func (o *owner) try(act domain.Action) error {
	o.t.Helper()
	s := o.get()
	if err := act(&s); err != nil {
		return err
	}
	return o.Save(context.Background(), ddd.NoTransaction, s)
}

func (o *owner) do(acts ...domain.Action) {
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

func (o *owner) text() string { return o.file("spec.yaml") }

func (o *owner) file(name string) string {
	o.t.Helper()
	b, err := os.ReadFile(filepath.Join(o.dir, name))
	if err != nil {
		o.t.Fatal(err)
	}
	return string(b)
}

func (o *owner) write(text string) {
	o.t.Helper()
	if err := os.WriteFile(filepath.Join(o.dir, "spec.yaml"), []byte(text), 0o600); err != nil {
		o.t.Fatal(err)
	}
}

func (o *owner) id(name string) domain.NodeID {
	o.t.Helper()
	s := o.get()
	for _, n := range slices.Concat(s.Draft.Nodes, s.Maps[0].Network.Nodes) {
		if n.Name == name {
			return n.ID
		}
	}
	o.t.Fatalf("no %s", name)
	return ""
}

func (o *owner) lines() []string {
	o.t.Helper()
	s := o.get()
	all := []string{}
	for _, c := range s.View(domain.Health{}, time.Now()).Changes {
		line := c.Sign
		for _, w := range c.Words {
			line += " " + w.Text
		}
		all = append(all, line)
	}
	return all
}

func (o *owner) wantLines(want ...string) {
	o.t.Helper()
	if got := o.lines(); !slices.Equal(got, want) {
		o.t.Errorf("changes\n got %q\nwant %q\n%s", got, want, o.text())
	}
}

func TestTheFolderIsWhatTheCanvasShows(t *testing.T) {
	o := newOwner(t, example.Spec)
	s := o.get()
	o.wantLines()
	if s.Ahead.Problem != "" || len(s.Ahead.CutOff)+len(s.Ahead.Reconnect) > 0 || s.Name != "example" || len(s.Maps) != 1 {
		t.Errorf("%+v", s)
	}
	v := s.View(domain.Health{}, time.Now())
	if len(v.Nodes) != 5 || len(v.Links) != 7 || len(v.Talks) != 3 || v.Nodes[0].IPv4 == "" {
		t.Errorf("%+v", v)
	}
	if o.text() != example.Spec {
		t.Error("looking at it wrote the spec")
	}
}

func TestAnEditChangesItsLinesOnly(t *testing.T) {
	type swap = [2]string
	o := newOwner(t, example.Spec)
	laptop, nas, home, relay := o.id("laptop"), o.id("nas"), o.id("relay-home"), o.id("relay")
	for name, test := range map[string]struct {
		edit domain.Edit
		want []swap
	}{
		"address": {domain.SetAddress(relay, "203.0.113.1"), []swap{{"reality://198.51.100.7:443", "reality://203.0.113.1:443"}, {"udp://198.51.100.7:443", "udp://203.0.113.1:443"}}},
		"order": {domain.RaiseTransport(domain.Between(nas, home), "reality"), []swap{{"  - {name: far, exit: relay}\n",
			"  - {name: far, exit: relay}\n\nlinks:\n  - between: [nas, relay-home]\n    transports: [reality, udp]\n"}}},
		"exit":    {domain.SetExit(nas, relay), []swap{{"{name: nas, kind: device}", "{name: nas, kind: device, exit: far, chains: [home]}"}}},
		"no exit": {domain.SetExit(laptop, ""), []swap{{"    kind: device\n", "    kind: device\n    tunnel: false\n"}}},
		"site":    {domain.AddSite(home, "example.net"), []swap{{"  - default", "  - domain-suffix:example.net -> chain:home\n  - default"}}},
		"no site": {domain.RemoveSite(relay, "example.com"), []swap{{"  - domain-suffix:example.com -> chain:far\n", ""}}},
		"no talk": {domain.SwitchTalk(domain.Between(laptop, nas)), []swap{{"  - [laptop, relay-home, nas]\n", ""}, {"  - [laptop, relay, nas]\n", ""}}},
		"link":    {domain.Unlink(domain.Between(nas, relay)), []swap{{"  - [nas, relay]\n", ""}, {"  - [laptop, relay, nas]\n", ""}, {"  - [desktop, relay, nas]\n", "  - [nas, relay-home, relay]\n"}}}, // for the sites
		"rename":  {domain.Rename(nas, "attic"), []swap{{"{name: nas,", "{name: attic,"}, {"[nas,", "[attic,"}, {"[nas,", "[attic,"}, {", nas]", ", attic]"}, {", nas]", ", attic]"}, {", nas]", ", attic]"}, {", nas]", ", attic]"}}},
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
		o.do(func(s *domain.Space) error { return s.TakeBack(s.View(domain.Health{}, time.Now()).Changes[0].ID) })
		if got := o.text(); got != example.Spec {
			t.Fatalf("%s, taken back:\n%s", name, got)
		}
	}
}

// The canvas shows no transport that the builder doesn't know, and its edits leave
// it there.
func TestEditsKeepAnUnknownTransport(t *testing.T) {
	const spec = `nodes:
  - {name: laptop, kind: device}
  - {name: nas, kind: device}
  - name: relay
    kind: server
    endpoints:
      - {transport: pigeon, settings: loft-7}
      - udp://198.51.100.7:443
      - {transport: dove, address: "198.51.100.8:4600"}
    ingress: true
  - name: relay-home
    kind: server
    endpoints: [udp://192.0.2.10:443]
    ingress: true
paths:
  - [laptop, relay]
  - [nas, relay-home]
`
	o := newOwner(t, spec)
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
	o := newOwner(t, spec)
	o.wantLines()
	o.write(strings.Replace(spec, `stun: ["198.51.100.9:3478"]`, "stun: off", 1))
	if s := o.get(); !s.Ahead.Unseen || s.Ahead.Problem != "" {
		t.Errorf("without the STUN server: %+v", s.Ahead)
	}
	o.write(spec)
	laptop, relay := o.id("laptop"), o.id("relay")
	o.do(domain.Do(domain.SetAddress(relay, "203.0.113.1")), domain.Do(domain.RaiseTransport(domain.Between(laptop, relay), "reality")))
	want := strings.NewReplacer("198.51.100.7", "203.0.113.1", "p2p, reality, udp", "reality, p2p, udp").Replace(spec)
	if s := o.get(); o.text() != want || s.Ahead.Problem != "" {
		t.Errorf("%+v\n%s", s.Ahead, o.text())
	}
}

// sparse is the example without talks and sites: its map leaves out the devices'
// links to relay, whose exit they have no use for.
var sparse = regexp.MustCompile(`(?m)^  - (\[\w+, [\w-]+, \w+\]|domain-suffix.*)\n`).ReplaceAllString(example.Spec, "")

// kinds has rules that the canvas shows as the spec writes them.
var kinds = strings.Replace(example.Spec, "rules:\n", "rules:\n  - cidr:203.0.113.0/24 -> chain:far\n  - domain:www.example.net -> chain:home\n", 1)

// picks lets a member pick an exit, and keeps a transport for when the other fails.
var picks = strings.NewReplacer(
	"{name: desktop, kind: device}", "{name: desktop, kind: device, exits: [far]}",
	"\nrules:\n", "\nlinks:\n  - {between: [laptop, relay], transports: [reality], fallback: [udp]}\n  - {between: [desktop, relay], transports: [udp], fallback: [reality]}\n"+
		"  - {between: [relay-home, relay], transports: [reality], fallback: [udp], by_exit_interface: [reality]}\nrules:\n",
).Replace(example.Spec)

// What the canvas doesn't show of them stays through its edits, until it goes with
// what it names.
func TestEditsKeepWhatAMemberMayPick(t *testing.T) {
	o := newOwner(t, picks)
	laptop, desktop, nas, home, relay := o.id("laptop"), o.id("desktop"), o.id("nas"), o.id("relay-home"), o.id("relay")
	kept := func(what string, want ...string) {
		t.Helper()
		for _, text := range want {
			if !strings.Contains(o.text(), text) {
				t.Errorf("%s: no %q in\n%s", what, text, o.text())
			}
		}
		if s := o.get(); s.Ahead.Problem != "" || s.Ahead.Unseen {
			t.Errorf("%s: %+v", what, s.Ahead)
		}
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
	kept("raised between servers", "transports: [udp, reality], by_exit_interface: [reality]}")
	o.do((*domain.Space).Undo)
	// Nothing else sends the desktop there, so its link was the only way.
	o.do(domain.Do(domain.RemoveSite(relay, "example.com")), domain.Do(domain.RemoveSite(relay, "example.org")))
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
	for _, edit := range []*strings.Replacer{strings.NewReplacer("exits: [far]", "exits: [home]"), strings.NewReplacer("[reality], fallback: [udp]", "[reality, udp]"), strings.NewReplacer(", by_exit_interface: [reality]", "")} {
		o.write(edit.Replace(picks))
		if s := o.get(); !s.Ahead.Unseen || s.Ahead.Problem != "" {
			t.Errorf("%+v", s.Ahead)
		}
	}
}

func TestARuleOfAnotherKind(t *testing.T) {
	o := newOwner(t, kinds)
	home, relay := o.id("relay-home"), o.id("relay")
	want := []domain.Rule{{Site: "cidr:203.0.113.0/24", Server: relay}, {Site: "domain:www.example.net", Server: home}, {Site: "example.com", Server: relay}, {Site: "example.org", Server: relay}}
	if got := o.get().Draft.Rules; !slices.Equal(got, want) {
		t.Errorf("%+v", got)
	}
	// all of example.net but that one name: the first match wins
	o.do(domain.Do(domain.AddSite(relay, "example.net")))
	if !strings.Contains(o.text(), "  - domain:www.example.net -> chain:home\n  - domain-suffix:example.com -> chain:far\n  - domain-suffix:example.org -> chain:far\n  - domain-suffix:example.net -> chain:far\n") {
		t.Errorf("%s", o.text())
	}
	o.do((*domain.Space).Undo, domain.Do(domain.RemoveSite(relay, "cidr:203.0.113.0/24")))
	if o.text() != strings.Replace(kinds, "  - cidr:203.0.113.0/24 -> chain:far\n", "", 1) {
		t.Errorf("%s", o.text())
	}
	o.wantLines("· example.com, example.org through relay")
	o.do(domain.Do(domain.Remove(relay)))
	if strings.Contains(o.text(), "chain:far") || !strings.Contains(o.text(), "domain:www.example.net -> chain:home") || o.get().Ahead.Problem != "" {
		t.Errorf("%s\n%s", o.get().Ahead.Problem, o.text())
	}
	o.do((*domain.Space).TakeAllBack)
	if o.text() != kinds {
		t.Errorf("%s", o.text())
	}
}

func TestALinkStaysInTheMapWithoutItsExit(t *testing.T) {
	o := newOwner(t, sparse)
	nas, desktop, home, relay := o.id("nas"), o.id("desktop"), o.id("relay-home"), o.id("relay")
	o.do(domain.Do(domain.SetExit(nas, relay)))
	moved := strings.Replace(sparse, "{name: nas, kind: device}", "{name: nas, kind: device, exit: far, chains: [home]}", 1)
	if o.text() != moved {
		t.Errorf("%s", o.text())
	}
	if ahead := o.get().Ahead; len(ahead.CutOff) > 0 || ahead.Problem != "" {
		t.Errorf("%+v", ahead)
	}
	o.wantLines("· nas internet through relay")
	o.do(domain.Do(domain.Unlink(domain.Between(nas, home)))) // its chain needs a path
	if s := o.get(); len(s.Ahead.CutOff) != 1 || s.Ahead.Problem != "" || strings.Contains(o.text(), "chains: [home]") {
		t.Errorf("%+v\n%s", s.Ahead, o.text())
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
	o.do(domain.Do(domain.SetExit(nas, home)), domain.Do(domain.RemoveSite(relay, "example.com")))
	if s := o.get(); len(s.Ahead.CutOff) > 0 || s.Ahead.Unseen || strings.Count(o.text(), "far]") != 3 {
		t.Errorf("%+v\n%s", s.Ahead, o.text())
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
	spec := strings.Replace(example.Spec, "{name: nas, kind: device}", "{name: nas, kind: device, exit: far}", 1)
	spec = strings.Replace(spec, "  - [nas, relay-home]\n", "", 1)
	o := newOwner(t, spec)
	nas, home, relay := o.id("nas"), o.id("relay-home"), o.id("relay")
	exit := func() domain.NodeID { n, _ := node(o.get().Draft, nas); return n.Exit }
	o.do(domain.Do(domain.Remove(relay)))
	if exit() != home || strings.Contains(o.text(), "tunnel: false") || o.get().Ahead.Problem != "" {
		t.Errorf("%q, %s\n%s", exit(), o.get().Ahead.Problem, o.text())
	}
	o.do(func(s *domain.Space) error { return s.TakeBack("node:" + string(relay)) })
	if exit() != relay || o.text() != spec {
		t.Errorf("%q\n%s", exit(), o.text())
	}
	o.do(domain.Do(domain.Remove(home))) // the space's own
	if desktop, _ := node(o.get().Draft, o.id("desktop")); exit() != relay || desktop.Exit != "" {
		t.Errorf("%q, %+v", exit(), desktop)
	}
	o.do((*domain.Space).TakeAllBack)
	o.wantLines()
}

func TestAnEarlierMapBringsItsVariables(t *testing.T) {
	spec := strings.ReplaceAll(example.Spec, "198.51.100.7", "${RELAY}")
	t.Setenv("RELAY", "198.51.100.7")
	o := newOwner(t, spec)
	if err := os.Unsetenv("RELAY"); err != nil { // the app was started without it
		t.Fatal(err)
	}
	o.do(domain.Do(domain.SetAddress(o.id("relay"), "203.0.113.1")))
	if err := example.Build(o.dir); err != nil {
		t.Fatal(err)
	}
	o.do(func(s *domain.Space) error { return s.Restore(1) })
	if s := o.get(); s.Broken != "" || o.text() != spec {
		t.Errorf("%q\n%s", s.Broken, o.text())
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
			o := newOwner(t, spec)
			texts, done := []string{o.text()}, 0
			for range 40 {
				s := o.get()
				pick := func() domain.NodeID { return s.Draft.Nodes[r.IntN(len(s.Draft.Nodes))].ID }
				a, b := pick(), pick()
				acts := map[string]domain.Action{
					"remove": domain.Do(domain.Remove(a)), "unlink": domain.Do(domain.Unlink(domain.Between(a, b))),
					"exit": domain.Do(domain.SetExit(a, b)), "no exit": domain.Do(domain.SetExit(a, "")), "talk": domain.Do(domain.SwitchTalk(domain.Between(a, b))),
					"address":   domain.Do(domain.SetAddress(a, fmt.Sprintf("192.0.2.%d", 1+r.IntN(200)))),
					"port":      domain.Do(domain.SetPort(a, fmt.Sprint(1000+r.IntN(9)))),
					"site":      domain.Do(domain.AddSite(a, fmt.Sprintf("s%d.example.net", r.IntN(4)))),
					"no site":   domain.Do(domain.RemoveSite(a, "s1.example.net")),
					"no rule":   domain.Do(domain.RemoveSite(a, "domain:www.example.net")),
					"rename":    domain.Do(domain.Rename(a, fmt.Sprintf("m%d", r.IntN(9)))),
					"transport": domain.Do(domain.SwitchTransport(domain.Between(a, b), "udp")),
					"raise":     domain.Do(domain.RaiseTransport(domain.Between(a, b), "udp")),
					"link":      func(s *domain.Space) error { return s.Pull(domain.Physical, a, b) },
					"pull":      func(s *domain.Space) error { return s.Pull(domain.Overlay, a, b) },
					"device":    func(s *domain.Space) error { _, err := s.Add(nil); return err },
					"back": func(s *domain.Space) error {
						if c := s.View(domain.Health{}, time.Now()).Changes; len(c) > 0 {
							return s.TakeBack(c[r.IntN(len(c))].ID)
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
				if len(s.Draft.Nodes) < 3 && name == "remove" {
					continue
				}
				err := o.try(acts[name])
				var refused *domain.Refusal
				var none *domain.NotFoundError
				if errors.As(err, &refused) || errors.As(err, &none) {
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
				now := o.get()
				if now.Broken != "" || now.Reread {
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

func TestAHandEditWins(t *testing.T) {
	o := newOwner(t, example.Spec)
	nas := o.id("nas")
	o.do(domain.Do(domain.Rename(nas, "attic")))
	s := o.get()
	if err := domain.Do(domain.Rename(nas, "cellar"))(&s); err != nil {
		t.Fatal(err)
	}
	byHand := strings.Replace(o.text(), "# rented until May", "# rented until June", 1)
	o.write(byHand)
	if err := o.Save(context.Background(), ddd.NoTransaction, s); err == nil || o.text() != byHand {
		t.Fatalf("%v\n%s", err, o.text())
	}
	if s = o.get(); !s.Reread || len(s.Past) > 0 {
		t.Errorf("reread %v, %d to undo", s.Reread, len(s.Past))
	}
	o.do(func(*domain.Space) error { return nil }, domain.Do(domain.Rename(nas, "cellar")))
	if got := o.text(); got != strings.ReplaceAll(strings.ReplaceAll(byHand, "attic", "cellar"), "in the cellar", "in the attic") {
		t.Errorf("%s", got)
	}

	// what the canvas doesn't know is a change, and can be taken back
	o.do((*domain.Space).TakeAllBack)
	o.write(strings.Replace(o.text(), "    relay: true\n", "    relay: true\n    link_mtu: 1400\n", 1))
	o.wantLines("· spec.yaml other settings")
	o.do(func(*domain.Space) error { return nil }, func(s *domain.Space) error { return s.TakeBack("spec:") })
	if o.text() != example.Spec {
		t.Errorf("%s", o.text())
	}
	// a comment is no change, and what says nothing new is left where it is
	o.write("# mine\n" + strings.Replace(o.text(), "{name: desktop, ", "{name: desktop, chains: [home], ", 1))
	o.do(func(*domain.Space) error { return nil }, domain.Do(domain.Rename(nas, "attic")))
	if !strings.Contains(o.text(), "chains: [home]") {
		t.Errorf("%s", o.text())
	}
}

func TestABrokenSpec(t *testing.T) {
	o := newOwner(t, example.Spec)
	nas := o.id("nas")
	o.do(domain.Do(domain.Rename(nas, "attic")))
	good := o.text()
	broken := strings.Replace(good, "ingress: true", "ingress: perhaps", 1)
	o.write(broken)
	s := o.get()
	if !strings.HasPrefix(s.Broken, "spec.yaml, line 13: ") || strings.Contains(s.Broken, "\n") || len(s.Draft.Nodes) != 5 {
		t.Fatalf("%q, %d machines", s.Broken, len(s.Draft.Nodes))
	}
	if err := o.try(domain.Do(domain.Rename(nas, "cellar"))); reason(err) != s.Broken {
		t.Error(err)
	}
	if _, err := o.Invite(t.Context(), domain.Node{Name: "tablet"}, domain.Node{ID: o.id("relay")}); reason(err) != s.Broken {
		t.Error(err) // its link would be lost
	}
	o.do(func(s *domain.Space) error { return s.Move(nas, domain.Place{X: 7}) })
	if o.text() != broken {
		t.Error("moving a card wrote the spec")
	}
	if err := os.Remove(filepath.Join(o.dir, "spec.yaml")); err != nil {
		t.Fatal(err)
	}
	if s = o.get(); s.Broken == "" || strings.Contains(s.Broken, o.dir) {
		t.Errorf("%q", s.Broken)
	}
	o.write(good)
	if s = o.get(); s.Broken != "" || s.Places[nas].X != 7 {
		t.Errorf("%+v", s)
	}
}

func TestARenameMovesThePublicFileOnly(t *testing.T) {
	o := newOwner(t, example.Spec)
	nas, key, public := o.id("nas"), o.file("keys/nas.key"), o.file("keys/nas.pub")
	o.do(domain.Do(domain.Rename(nas, "attic")))
	if _, err := os.Stat(filepath.Join(o.dir, "keys/nas.pub")); err == nil || o.file("keys/nas.key") != key || o.id("attic") != nas {
		t.Errorf("%v", err)
	}
	if o.get().Ahead.Problem != "" {
		t.Error(o.get().Ahead.Problem)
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
	if err := o.try(domain.Do(domain.Rename(nas, "old"))); reason(err) != "keys/old.pub is another machine's" {
		t.Error(reason(err))
	}
}
