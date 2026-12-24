package domain_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/netip"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	. "github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// small has five machines, as maps 1 and 2; nas joined with the second.
func small() Space {
	server := func(id, addr string) Node {
		n := Node{ID: NodeID(id), Name: id, Kind: Server, Icon: "server", Ingress: true, Egress: true, Camouflage: "www.example.net"}
		for _, transport := range []string{"reality", "udp"} {
			n.Endpoints = append(n.Endpoints, Endpoint{Transport: transport, Addr: netip.MustParseAddr(addr), Port: 443})
		}
		return n
	}
	device := func(id string) Node {
		return Node{ID: NodeID(id), Name: id, Kind: Device, Icon: "laptop", Exit: "relay-home"}
	}
	n := Network{
		Nodes: []Node{device("laptop"), device("desktop"), device("nas"), server("relay-home", "192.0.2.10"), server("relay", "198.51.100.7")},
		Rules: []Rule{{Site: "example.com", Server: "relay"}, {Site: "example.org", Server: "relay"}},
		Talks: []Pair{Between("laptop", "nas"), Between("laptop", "desktop"), Between("desktop", "nas")},
	}
	n.Nodes[3].OwnListen = true
	for _, ends := range [][2]NodeID{{"laptop", "relay-home"}, {"laptop", "relay"}, {"desktop", "relay-home"}, {"desktop", "relay"},
		{"nas", "relay-home"}, {"nas", "relay"}, {"relay-home", "relay"}} {
		n.Links = append(n.Links, Link{Pair: Between(ends[0], ends[1]), Transports: []Transport{{Name: "reality"}, {Name: "udp"}}})
	}
	first, err := func() (Network, error) { s := Space{Draft: n}; err := s.Edit(Remove("nas")); return s.Draft, err }()
	if err != nil {
		panic(err)
	}
	n.Source, first.Source = "two", "one"
	s := Space{Name: "example", Draft: n, Maps: []Map{{Version: 2, First: 200, Last: 210, Network: n}, {Version: 1, First: 100, Last: 100, Network: first}}}
	s.Placed()
	return s
}

func do(t *testing.T, s *Space, acts ...Action) {
	t.Helper()
	for i, act := range acts {
		if err := act(s); err != nil {
			t.Fatalf("action %d: %v", i, reason(err))
		}
	}
}

func reason(err error) string {
	var r *Refusal
	if errors.As(err, &r) {
		return r.Reason
	}
	return fmt.Sprint(err)
}

func add(t *testing.T, s *Space) NodeID {
	t.Helper()
	id, err := s.Add(nil)
	if err != nil {
		t.Fatal(reason(err))
	}
	return id
}

// lines are the list of changes as the owner reads it.
func lines(s Space) []string {
	all := []string{}
	for _, c := range s.View(Health{}, now).Changes {
		line := c.Sign
		for _, w := range c.Words {
			line += " " + w.Text
		}
		all = append(all, line)
	}
	return all
}

func wantLines(t *testing.T, s Space, want ...string) {
	t.Helper()
	if got := lines(s); !slices.Equal(got, want) {
		t.Errorf("changes\n got %q\nwant %q", got, want)
	}
}

func node(t *testing.T, s Space, h Health, id NodeID) NodeView {
	t.Helper()
	for _, n := range s.View(h, now).Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no %s", id)
	return NodeView{}
}

// keepOld is what the owner is offered when the new address cuts somebody off.
func keepOld(s *Space) error {
	s.Ahead.CutOff = []CutOff{{ID: "nas", Reason: "relay moved"}}
	defer func() { s.Ahead = Ahead{} }()
	return s.KeepOldAddresses()
}

func TestEveryChangeIsListedAndCanBeTakenBack(t *testing.T) {
	pair, relays := Between("nas", "relay"), Between("relay", "relay-home")
	for _, test := range []struct {
		acts []Action
		want []string
	}{
		{[]Action{Do(Rename("desktop", "desk"))}, []string{"· desktop name desk"}},
		{[]Action{Do(SetAddress("relay", "2001:db8::9"))}, []string{"· relay address 2001:db8::9"}},
		{[]Action{Do(SetAddress("relay", "203.0.113.1")), keepOld}, []string{"· relay address 203.0.113.1 and 198.51.100.7"}},
		{[]Action{Do(SetPort("relay", "8443"))}, []string{"· relay port 8443"}},
		{[]Action{Do(Unlink(pair))}, []string{"− nas – relay link"}},
		{[]Action{Do(RaiseTransport(pair, "udp"))}, []string{"· nas – relay udp, then reality"}},
		{[]Action{Do(SwitchTransport(relays, "udp"))}, []string{"· relay – relay-home reality"}},
		{[]Action{Do(SetExit("nas", "relay"))}, []string{"· nas internet through relay"}},
		{[]Action{Do(SetExit("nas", ""))}, []string{"− nas internet through relay-home"}},
		{[]Action{Do(SwitchTalk(Between("nas", "laptop")))}, []string{"− laptop ↔ nas"}},
		{[]Action{Do(AddSite("relay", " Example.NET "))}, []string{"· example.com, example.org, example.net through relay"}},
		{[]Action{Do(AddSite("relay-home", "example.net"))}, []string{"· example.net through relay-home"}},
		{[]Action{Do(RemoveSite("relay", "example.com")), Do(RemoveSite("relay", "example.org"))}, []string{"· no sites through relay"}},
		{[]Action{Do(Remove("nas"))}, []string{"− nas"}},
		{[]Action{Do(Remove("relay"))}, []string{"− relay", "· no sites through relay"}},
		{[]Action{Do(Remove("relay-home"))}, []string{"− relay-home", "− laptop internet through relay-home",
			"− desktop internet through relay-home", "− nas internet through relay-home"}},
	} {
		t.Run(strings.Join(test.want, ", "), func(t *testing.T) {
			s := small()
			live, err := json.Marshal(s.Maps)
			if err != nil {
				t.Fatal(err)
			}
			do(t, &s, test.acts...)
			wantLines(t, s, test.want...)

			for left := s.View(Health{}, now).Changes; len(left) > 0; left = s.View(Health{}, now).Changes {
				do(t, &s, func(s *Space) error { return s.TakeBack(left[0].ID) })
				if now := s.View(Health{}, now).Changes; len(now) >= len(left) {
					t.Fatalf("taking %s back leaves %q", left[0].ID, lines(s))
				}
			}
			if v := s.View(Health{}, now); len(v.Reconnect)+len(v.CutOff) > 0 || len(v.Links) != 7 || len(v.Talks) != 3 || len(v.Routes) != 6 {
				t.Errorf("not as it was: %+v", v)
			}
			if after, _ := json.Marshal(s.Maps); string(after) != string(live) {
				t.Error("an edit changed a published map")
			}
		})
	}
}

func TestRefusals(t *testing.T) {
	edits := map[string][]Edit{
		"a name is lowercase letters, digits and dashes": {Rename("nas", ""), Rename("nas", "My NAS"), Rename("nas", "-a"), Rename("nas", strings.Repeat("a", 64))},
		"there would be two machines named relay":        {Rename("nas", "relay")},
		"an address is an IP address":                    {SetAddress("relay", ""), SetAddress("relay", "example.com"), SetAddress("relay", "0.0.0.0"), SetAddress("relay", "fe80::1%en0"), SetAddress("relay", "::ffff:192.0.2.1")},
		"a port is 1 to 65535":                           {SetPort("relay", "0"), SetPort("relay", "65536"), SetPort("relay", "-1"), SetPort("relay", "https")},
		"a site is a name like example.com":              {AddSite("relay", "https://example.com"), AddSite("relay", "a b.com"), AddSite("relay", "")},
		"it already goes through relay":                  {AddSite("relay-home", "example.com"), AddSite("relay", "EXAMPLE.com")},
		"one has to stay on": {func(n *Network) error {
			_ = SwitchTransport(Between("nas", "relay"), "udp")(n)
			return SwitchTransport(Between("nas", "relay"), "reality")(n)
		}},
		"its listen is set in the spec":    {SetPort("relay-home", "8443")},
		"only a server has this":           {SetAddress("nas", "192.0.2.1"), SetPort("nas", "1"), AddSite("nas", "example.net"), DropOldAddress("nas")},
		"only a device's traffic goes out": {SetExit("relay", "relay-home")},
		"only two devices talk":            {SwitchTalk(Between("nas", "relay")), SwitchTalk(Between("nas", "nas"))},
		"not_found": {Rename("x", "y"), Remove("x"), SetAddress("x", "192.0.2.1"), Unlink(Between("nas", "laptop")), RaiseTransport(Between("nas", "relay"), "reality"),
			RaiseTransport(Between("nas", "relay"), "quic"), SwitchTransport(Between("nas", "relay"), "quic"), SetExit("nas", "laptop"), SetExit("nas", "x"), SwitchTalk(ParsePair("nas~x")), SwitchTalk(ParsePair(""))},
	}
	s := small()
	before, _ := json.Marshal(s)
	for want, all := range edits {
		for i, edit := range all {
			if err := s.Edit(edit); err == nil || reason(err) != want {
				t.Errorf("%s, %d: %v", want, i, reason(err))
			}
		}
	}
	for want, all := range map[string][]Action{
		"too far": {func(s *Space) error { return s.Move("nas", Place{X: 1e7}) }},
		"not_found": {
			func(s *Space) error { return s.Move("x", Place{}) },
			func(s *Space) error { return s.TakeBack("name:nas") },
			func(s *Space) error { return s.Restore(9) },
			func(s *Space) error { _, _, err := s.Waiting("nas"); return err },
			func(s *Space) error { return s.Pull(Physical, "nas", "nas") },
			func(s *Space) error { return s.Pull(Physical, "nas", "x") },
		},
	} {
		for i, act := range all {
			if err := act(&s); err == nil || reason(err) != want {
				t.Errorf("%s, %d: %v", want, i, reason(err))
			}
		}
	}
	if after, _ := json.Marshal(s); string(after) != string(before) {
		t.Error("something refused changed the space")
	}
}

func TestWhatALineWouldDo(t *testing.T) {
	s := small()
	id := add(t, &s)
	do(t, &s, Do(Unlink(Between("nas", "relay"))))
	for _, test := range []struct {
		layer    Layer
		from, to NodeID
		says     string
		can      bool
	}{
		{Physical, id, "nas", "only to a server", false},
		{Physical, "laptop", "relay", "already linked", false},
		{Physical, id, "relay", "link laptop-2 – relay", true},
		{Physical, "relay", id, "link relay – laptop-2", true},
		{Physical, "nas", "relay", "link nas – relay", true},
		{Overlay, "relay", "relay-home", "chains: later", false},
		{Overlay, "laptop", "relay-home", "already goes there", false},
		{Overlay, "relay", "laptop", "laptop: internet through relay", true},
		{Overlay, id, "relay", "laptop-2: internet through relay", true},
		{Overlay, "laptop", "nas", "already talk", false},
		{Overlay, "nas", id, "it hasn't joined", false},
	} {
		pulls, err := s.Pulls(test.layer, test.from)
		if err != nil || len(pulls) != 5 {
			t.Fatalf("%v, %v", pulls, err)
		}
		i := slices.IndexFunc(pulls, func(p Pull) bool { return p.To == test.to })
		if pulls[i].Says != test.says || pulls[i].Can != test.can {
			t.Errorf("%s to %s: %+v", test.from, test.to, pulls[i])
		}
		after := s
		err = after.Pull(test.layer, test.from, test.to)
		if test.can && (err != nil || slices.Equal(lines(after), lines(s)) && test.from != id && test.to != id) {
			t.Errorf("%s: %v, changes %q", test.says, err, lines(after))
		}
		if !test.can && reason(err) != test.says {
			t.Errorf("%s: refused with %q", test.says, reason(err))
		}
	}
	// a link the live map has comes back as it was there
	do(t, &s, func(s *Space) error { return s.Pull(Physical, "relay", "nas") })
	wantLines(t, s)
	if _, err := s.Pulls(Overlay, "x"); err == nil {
		t.Error("a line from nowhere")
	}
}

// TestUndo runs edits at random, and checks what must hold after each.
func TestUndo(t *testing.T) {
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 1))
		s := small()
		drafts := []Network{s.Draft}
		pick := func() NodeID { return s.Draft.Nodes[r.IntN(len(s.Draft.Nodes))].ID }
		for range 40 {
			a, b := pick(), pick()
			acts := []Action{
				Do(Remove(a)), Do(Unlink(Between(a, b))), Do(SetExit(a, b)), Do(SwitchTalk(Between(a, b))),
				Do(SetAddress(a, fmt.Sprintf("192.0.2.%d", 1+r.IntN(200)))), keepOld, Do(DropOldAddress(a)),
				Do(AddSite(a, fmt.Sprintf("s%d.example.com", r.IntN(4)))), Do(RemoveSite(a, "s1.example.com")),
				Do(Rename(a, fmt.Sprintf("m%d", r.IntN(9)))), Do(SwitchTransport(Between(a, b), "udp")), Do(RaiseTransport(Between(a, b), "udp")),
				func(s *Space) error { return s.Pull(Physical, a, b) }, func(s *Space) error { return s.Pull(Overlay, a, b) },
				func(s *Space) error { _, err := s.Add(nil); return err },
				func(s *Space) error {
					if c := s.View(Health{}, now).Changes; len(c) > 0 {
						return s.TakeBack(c[r.IntN(len(c))].ID)
					}
					return nil
				},
			}
			err := acts[r.IntN(len(acts))](&s)
			if err == nil && len(s.Past) == len(drafts) {
				drafts = append(drafts, s.Draft)
			}
			if len(s.Draft.Nodes) < 2 {
				break
			}
			whole(t, s.Draft)
			s = reread(t, s)
		}
		for i := len(drafts) - 1; i > 0; i-- {
			if !reflect.DeepEqual(s.Draft, drafts[i]) {
				t.Fatalf("seed %d: draft %d differs after undo", seed, i)
			}
			do(t, &s, (*Space).Undo)
		}
		wantLines(t, s)
		do(t, &s, (*Space).Undo) // nothing left, nothing happens
		for i := 1; i < len(drafts); i++ {
			do(t, &s, (*Space).Redo)
			if !reflect.DeepEqual(s.Draft, drafts[i]) {
				t.Fatalf("seed %d: draft %d differs after redo", seed, i)
			}
		}
		do(t, &s, (*Space).TakeAllBack)
		if v := s.View(Health{}, now); len(v.Changes)+len(v.CutOff)+len(v.Reconnect) > 0 {
			t.Fatalf("seed %d: all taken back, and still %q", seed, lines(s))
		}
	}
}

func TestUndoHasAnEnd(t *testing.T) {
	s := small()
	for i := range 50 + 10 {
		do(t, &s, Do(SetPort("relay", fmt.Sprint(1000+i))))
	}
	steps := 0
	for ; s.View(Health{}, now).CanUndo; steps++ {
		do(t, &s, (*Space).Undo)
	}
	if steps != 50 {
		t.Errorf("%d steps back", steps)
	}
	do(t, &s, Do(Rename("nas", "attic")))
	if s.View(Health{}, now).CanRedo {
		t.Error("a new edit, and Redo still goes to the old one")
	}
	do(t, &s, Do(Rename("nas", "attic")), Do(DropOldAddress("relay")), (*Space).Undo)
	if s.View(Health{}, now).CanUndo {
		t.Error("an edit that changed nothing is a step")
	}
}

// reread is the space saved and read.
func reread(t *testing.T, s Space) (again Space) {
	t.Helper()
	body, err := json.Marshal(s)
	if err == nil {
		err = json.Unmarshal(body, &again)
	}
	again.Maps, again.Name = s.Maps, s.Name // the folder's
	again.Maps = s.Maps
	if err != nil {
		t.Fatal(err)
	}
	return again
}

// whole checks that nothing in the network names what isn't there.
func whole(t *testing.T, n Network) {
	t.Helper()
	ids, names := map[NodeID]Kind{"": Server}, map[string]bool{}
	for _, o := range n.Nodes {
		if ids[o.ID] != "" || names[o.Name] {
			t.Fatalf("%s is there twice", o.Name)
		}
		ids[o.ID], names[o.Name] = o.Kind, true
	}
	for _, o := range n.Nodes {
		if ids[o.Exit] != Server {
			t.Fatalf("%s leaves from %s", o.Name, o.Exit)
		}
	}
	sites := map[string]bool{}
	for _, r := range n.Rules {
		if r.Server == "" || ids[r.Server] != Server || sites[r.Site] {
			t.Fatalf("rule %+v", r)
		}
		sites[r.Site] = true
	}
	for _, l := range n.Links {
		if ids[l.A] == "" || ids[l.B] == "" || ids[l.A] == Device && ids[l.B] == Device {
			t.Fatalf("link %s", l)
		}
	}
	for _, p := range n.Talks {
		if ids[p.A] != Device || ids[p.B] != Device {
			t.Fatalf("%s talk", p)
		}
	}
}

func TestWhereTrafficLeaves(t *testing.T) {
	s := small()
	for id, want := range map[NodeID]string{"nas": "via relay-home", "relay-home": "exit for 3", "relay": "exit for 3"} {
		if got := node(t, s, Health{}, id).Overlay; got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
	do(t, &s, Do(SetExit("nas", "relay")), Do(SetExit("laptop", "")), Do(RemoveSite("relay", "example.org")))
	for id, want := range map[NodeID]string{"nas": "via relay", "laptop": "direct", "relay-home": "exit for 1", "relay": "exit for 1"} {
		if got := node(t, s, Health{}, id).Overlay; got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
	v := s.View(Health{}, now)
	want := []Exit{
		{Server: "relay-home", Sites: []string{}, State: Live}, {Server: "relay", Sites: []string{}, State: New},
		{Server: "relay", Sites: []string{"example.com"}, State: Changed},
	}
	if !reflect.DeepEqual(v.Exits, want) {
		t.Errorf("%+v", v.Exits)
	}
	for _, r := range v.Routes {
		if r.Device == "laptop" && !r.Sites && r.State != Gone || r.Device == "nas" && !r.Sites && r.State != New {
			t.Errorf("%+v", r)
		}
	}
}

func TestWhatWasTakenOutComesBackWhole(t *testing.T) {
	s := small()
	do(t, &s, Do(Remove("relay")), func(s *Space) error { return s.TakeBack("node:relay") })
	wantLines(t, s)
	do(t, &s, Do(Unlink(Between("nas", "relay"))), func(s *Space) error { return s.Pull(Physical, "nas", "relay") })
	wantLines(t, s)
}

func TestADeviceJoins(t *testing.T) {
	s := small()
	id := add(t, &s)
	h := Health{Codes: map[NodeID]string{}}
	says := func(want string) {
		t.Helper()
		if got := node(t, s, h, id).Network; got != want {
			t.Fatalf("it says %q, want %q", got, want)
		}
		if other := lines(s); len(other) > 0 {
			t.Fatalf("a device that hasn't joined is a change: %q", other)
		}
	}
	says("no link")
	if _, _, yes := s.Invites(Physical, id, "nas"); yes {
		t.Error("an invite to a device")
	}
	device, server, yes := s.Invites(Physical, "relay", id)
	if !yes || device.ID != id || server.ID != "relay" {
		t.Fatalf("%v, %v, %v", device, server, yes)
	}
	do(t, &s, func(s *Space) error {
		return s.Invited(id, "relay", Invite{Name: "laptop-2", Place: "abc", URL: "thinkpol://x"})
	})
	says("waiting")
	if s.View(h, now).CanUndo {
		t.Error("undo leaves a link that works")
	}
	if err := s.Pull(Physical, id, "relay-home"); reason(err) != "one link until it joins" {
		t.Error(err)
	}
	h.Codes["abc"] = "123 456"
	if n := node(t, s, h, id); n.Code != "123 456" || n.Invite != "opened" {
		t.Fatalf("%+v", n)
	}
	do(t, &s, Do(SetExit(id, "relay")))
	for _, back := range []Action{(*Space).TakeAllBack, func(s *Space) error { return s.Restore(1) }} {
		do(t, &s, back)
		if n := node(t, s, h, id); !n.Waiting || n.Exit != "relay" || n.Invite != "opened" {
			t.Errorf("%+v", n)
		}
	}
	if n := s.Draft.Joined(); len(n.Nodes) != 4 || len(n.Links) != 5 {
		t.Errorf("%+v", n)
	}
	do(t, &s, (*Space).Undo)

	place := s.Places[id]
	s.Draft.Nodes[len(s.Draft.Nodes)-1].Invite.Over = true
	says("link expired")
	s.Joined(id, "abc")
	if s.Places["abc"] != place || len(s.Draft.Nodes) != 5 {
		t.Errorf("%+v", s)
	}
	whole(t, s.Draft)
}

func TestAnEarlierMap(t *testing.T) {
	s := small()
	do(t, &s, func(s *Space) error { return s.Restore(1) })
	wantLines(t, s, "− nas")
	if s.Draft.Source != "one" {
		t.Error("the spec isn't the one it was")
	}
	do(t, &s, (*Space).Undo)
	wantLines(t, s)
	if s.Draft.Source != "two" {
		t.Error("undo doesn't lead back to the same text")
	}
}

func TestWhatTheCanvasDoesNotShowIsAChangeToo(t *testing.T) {
	s := small()
	s.Ahead.Unseen = true
	wantLines(t, s, "· spec.yaml other settings")
	take := func(s *Space) error { return s.TakeBack("spec:") }
	if err := take(&s); reason(err) != "take it back in the file" {
		t.Error(err)
	}
	s.Ahead.Seen = "plain"
	if do(t, &s, take); s.Draft.Source != "plain" {
		t.Errorf("%q", s.Draft.Source)
	}
	s.Broken = "spec.yaml, line 3: what"
	for _, act := range []Action{take, (*Space).Undo, Do(Rename("nas", "attic"))} {
		if err := act(&s); reason(err) != s.Broken {
			t.Error(err)
		}
	}
	do(t, &s, func(s *Space) error { return s.Move("nas", Place{}) })
}

func TestWhatMayBePublished(t *testing.T) {
	well := func() Health {
		return Health{Self: "laptop", Builds: map[NodeID]uint64{"laptop": 210, "relay": 210}}
	}
	for want, test := range map[string]func(s *Space, h *Health) (anyway bool){
		"nothing to publish":                 func(s *Space, _ *Health) bool { return s.Undo() != nil },
		"<nil>":                              func(*Space, *Health) bool { return false },
		"thinkpol is off":                    func(_ *Space, h *Health) bool { h.Problem = "thinkpol is off"; return true },
		"this machine isn't connected":       func(_ *Space, h *Health) bool { h.Self = ""; return true },
		"a map is on its way":                func(_ *Space, h *Health) bool { h.Sent, h.Builds["relay"] = now, 100; return true },
		"no path":                            func(s *Space, _ *Health) bool { s.Ahead.Problem = "no path"; return true },
		"this machine would leave the space": func(s *Space, _ *Health) bool { return s.Edit(Remove("laptop")) == nil },
		"this machine would be cut off": func(s *Space, _ *Health) bool {
			s.Ahead.CutOff = []CutOff{{ID: "desktop"}, {ID: "laptop"}}
			return true
		},
		"it would cut off desktop, attic": func(s *Space, _ *Health) bool {
			s.Ahead.CutOff = []CutOff{{ID: "desktop"}, {ID: "nas"}}
			return false
		},
	} {
		s, h := small(), well()
		do(t, &s, Do(Rename("nas", "attic")))
		anyway := test(&s, &h)
		if err := s.CheckPublish(h, now, anyway); reason(err) != want {
			t.Errorf("%q, want %q", reason(err), want)
		}
	}
	s, h := small(), well()
	do(t, &s, Do(Rename("nas", "attic")))
	s.Ahead.CutOff = []CutOff{{ID: "nas"}}
	if err := s.CheckPublish(h, now, true); err != nil {
		t.Errorf("anyway: %v", reason(err))
	}
	// the last map was never sent, so that is what Publish does
	s, h = small(), well()
	h.Builds["laptop"] = 205
	if err := s.CheckPublish(h, now, false); err != nil || !s.View(h, now).Unsent {
		t.Errorf("%v", reason(err))
	}
}

func TestOnlyWhatThisMachineKnowsIsShown(t *testing.T) {
	s := small()
	v := s.View(Health{Problem: "thinkpol is off"}, now)
	if v.Machines != 5 || v.Known+v.Online+v.UpToDate+len(v.Alarms) != 0 || v.Problem == "" {
		t.Errorf("%+v", v)
	}
	mine, other := Between("laptop", "relay"), Between("laptop", "relay-home")
	h := Health{
		Self: "laptop", Builds: map[NodeID]uint64{"laptop": 205, "relay": 100, "relay-home": 999},
		Links: map[Pair]LinkHealth{mine: {Up: true, Transport: "udp"}, other: {Since: now}},
	}
	v = s.View(h, now)
	if v.Known != 3 || v.Online != 2 || v.UpToDate != 2 {
		t.Errorf("known %d, online %d, up to date %d", v.Known, v.Online, v.UpToDate)
	}
	for id, want := range map[NodeID]int{"laptop": 2, "relay": 1, "relay-home": 0, "nas": 0} {
		if got := node(t, s, h, id).Has; got != want {
			t.Errorf("%s has map %d, want %d", id, got, want)
		}
	}
	if len(v.Alarms) != 1 || v.Alarms[0].Name != "laptop – relay-home" || !slices.Equal(v.Alarms[0].Affects, []string{"laptop goes through relay"}) {
		t.Errorf("%+v", v.Alarms)
	}
	for _, l := range v.Links {
		says := map[string]string{mine.String(): "ready in use", other.String(): "no answer no answer"}[l.ID]
		if got := l.Transports[0].Says + " " + l.Transports[1].Says; strings.TrimSpace(got) != says {
			t.Errorf("%s: %q, want %q", l.ID, got, says)
		}
	}
}

func TestPlaces(t *testing.T) {
	s := small()
	do(t, &s, func(s *Space) error { return s.Move("nas", Place{X: 5, Y: 6}) }, Do(Remove("nas")))
	for range 20 {
		add(t, &s)
	}
	do(t, &s, (*Space).Arrange)
	seen := map[Place]NodeID{}
	for _, n := range s.Draft.Nodes {
		if other, taken := seen[s.Places[n.ID]]; taken {
			t.Errorf("%s and %s lie on each other", n.ID, other)
		}
		seen[s.Places[n.ID]] = n.ID
	}
	for range 21 {
		do(t, &s, (*Space).Undo)
	}
	if n := node(t, s, Health{}, "nas"); n.X != 5 || n.Y != 6 {
		t.Errorf("it came back at %v, %v", n.X, n.Y)
	}
}
