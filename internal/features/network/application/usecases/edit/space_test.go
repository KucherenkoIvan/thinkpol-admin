package edit_test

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

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/edit"
	. "github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// small has five machines, as maps 1 and 2; nas joined with the second.
func small() *Space {
	server := func(id, addr string) Node {
		n := Node{ID: NodeID(id), Name: id, ClosedOff: true, Icon: "server", Switches: Switches{Ingress: true, Egress: true}, Camouflage: "www.example.net"}
		for _, transport := range []string{"reality", "udp"} {
			n.Endpoints = append(n.Endpoints, Endpoint{Transport: transport, Addr: netip.MustParseAddr(addr), Port: 443})
		}
		return n
	}
	device := func(id string) Node {
		return Node{ID: NodeID(id), Name: id, Switches: Switches{LAN: true, Tunnel: true}, Icon: "laptop", ExitNode: "relay-home"}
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
	n.Source = "two"
	folder := Folder{Name: "example", Text: n.Source, Shown: n, Maps: []Map{{Version: 1, First: 100, Last: 100, Network: n}}}
	before := RestoreSpace(SpaceSnapshot{Folder: folder}, now)
	if err := before.Edit(Remove("nas")); err != nil {
		panic(err)
	}
	first := before.Snapshot().Draft
	first.Source = "one"
	folder.Maps = []Map{{Version: 2, First: 200, Last: 210, Network: n}, {Version: 1, First: 100, Last: 100, Network: first}}
	return RestoreSpace(SpaceSnapshot{Folder: folder}, now)
}

// with is the space saved, and read when its folder says something else.
func with(t *testing.T, s *Space, change func(*Folder)) *Space {
	t.Helper()
	state := s.Snapshot()
	if state.Draft.Source == "" { // the folder writes one for each draft
		written++
		state.Draft.Source = fmt.Sprint("written ", written)
	}
	state.Text, state.Shown = state.Draft.Source, state.Draft.Joined()
	body, err := json.Marshal(state.Saved)
	if err != nil {
		t.Fatal(err)
	}
	change(&state.Folder)
	read := func() SpaceSnapshot {
		state.Saved = Saved{}
		if err := json.Unmarshal(body, &state.Saved); err != nil {
			t.Fatal(err)
		}
		return state
	}
	was := edit.NewView(model(read()), Health{}, now)
	s = RestoreSpace(read(), now)
	if v := view(s); !reflect.DeepEqual(was, v) {
		t.Fatalf("the canvas shows\n%+v\nand the space is\n%+v", was, v)
	}
	return s
}

func model(s SpaceSnapshot) CanvasReadModel {
	return CanvasReadModel{Folder: s.Folder, Draft: s.Draft, Positions: s.Positions, Computer: s.Computer, CanUndo: len(s.Past) > 0, CanRedo: len(s.Future) > 0}
}

// canvas is what the canvas is drawn from once the space is saved.
func canvas(s *Space) CanvasReadModel {
	state := s.Snapshot()
	if state.Broken == "" {
		state.Text, state.Shown = state.Draft.Source, state.Draft.Joined()
	}
	for _, n := range state.Draft.Nodes { // the map has the places of the open invites
		if n.Invite != nil && !n.Invite.Over {
			state.Places = append(slices.Clone(state.Places), Place{Node: n.Invite.Place, Until: now.Add(time.Hour)})
		}
	}
	return model(state)
}

var written int

func reread(t *testing.T, s *Space) *Space { return with(t, s, func(*Folder) {}) }

func view(s *Space) edit.View { return edit.NewView(canvas(s), Health{}, now) }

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
	var id NodeID
	do(t, s, edit.Add(nil, &id))
	return id
}

// lines are the list of changes as the admin reads it.
func lines(s *Space) []string {
	all := []string{}
	for _, c := range view(s).Changes {
		line := c.Sign
		for _, w := range c.Words {
			line += " " + w.Text
		}
		all = append(all, line)
	}
	return all
}

func wantLines(t *testing.T, s *Space, want ...string) {
	t.Helper()
	if got := lines(s); !slices.Equal(got, want) {
		t.Errorf("changes\n got %q\nwant %q", got, want)
	}
}

func node(t *testing.T, s *Space, h Health, id NodeID) edit.NodeView {
	t.Helper()
	for _, n := range edit.NewView(canvas(s), h, now).Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no %s", id)
	return edit.NodeView{}
}

func TestEveryChangeIsListedAndCanBeTakenBack(t *testing.T) {
	pair, relays := Between("nas", "relay"), Between("relay", "relay-home")
	for _, test := range []struct {
		acts []Action
		want []string
	}{
		{[]Action{Do(Rename("desktop", "desk"))}, []string{"· desktop name desk"}},
		{[]Action{Do(SetAddress("relay", "2001:db8::9"))}, []string{"· relay address 2001:db8::9"}},
		{[]Action{Do(SetPort("relay", "8443"))}, []string{"· relay port 8443"}},
		{[]Action{Do(Unlink(pair))}, []string{"− nas – relay link"}},
		{[]Action{Do(RaiseTransport(pair, "udp"))}, []string{"· nas – relay udp, then reality"}},
		{[]Action{Do(SwitchTransport(relays, "udp"))}, []string{"· relay – relay-home reality"}},
		{[]Action{Do(SetSuspend(pair, "true"))}, []string{"· nas – relay suspends when idle"}},
		{[]Action{Do(SetSuspend(pair, "false")), Do(RaiseTransport(pair, "udp"))}, []string{"· nas – relay udp, then reality, stays open"}},
		{[]Action{Do(SetSuspend(pair, "true")), Do(SetSuspend(pair, ""))}, []string{}},
		{[]Action{Do(SetExit("nas", "relay"))}, []string{"· nas internet through relay"}},
		{[]Action{Do(SetExit("nas", ""))}, []string{"− nas internet through relay-home"}},
		{[]Action{Do(SwitchTalk(Between("nas", "laptop")))}, []string{"− laptop ↔ nas"}},
		{[]Action{Do(AddSite("relay", " Example.NET "))}, []string{"· example.com, example.org, example.net through relay"}},
		{[]Action{Do(AddSite("relay-home", "example.net"))}, []string{"· example.net through relay-home"}},
		{[]Action{Do(RemoveSite("example.com")), Do(RemoveSite("example.org"))}, []string{"· no sites through relay"}},
		{[]Action{Do(RemoveSite("example.com")), Do(RemoveSite("example.org")), Do(SwitchOff("relay", "egress"))},
			[]string{"− relay egress", "· no sites through relay"}},
		{[]Action{Do(AddSite("", "example.net"))}, []string{"· example.net direct"}},
		// it went through relay, and this is one change
		{[]Action{Do(AddSite("", "example.com"))}, []string{"· example.com direct"}},
		{[]Action{Do(AddSite("", "example.com")), Do(RemoveSite("example.org"))}, []string{"· no sites through relay", "· example.com direct"}},
		{[]Action{Do(AddSite("", "example.com")), Do(AddSite("relay-home", "example.com"))}, []string{"· example.com through relay-home"}},
		{[]Action{Do(Remove("nas"))}, []string{"− nas"}},
		{[]Action{Do(Remove("relay"))}, []string{"− relay", "· no sites through relay"}},
		{[]Action{Do(Remove("relay-home"))}, []string{"− relay-home", "− laptop internet through relay-home",
			"− desktop internet through relay-home", "− nas internet through relay-home"}},
	} {
		t.Run(strings.Join(test.want, ", "), func(t *testing.T) {
			s := small()
			live := fmt.Sprintf("%+v", s.Snapshot().Maps)
			do(t, s, test.acts...)
			wantLines(t, s, test.want...)

			for left := view(s).Changes; len(left) > 0; left = view(s).Changes {
				do(t, s, func(s *Space) error { return s.TakeBack(left[0].ID) })
				if now := view(s).Changes; len(now) >= len(left) {
					t.Fatalf("taking %s back leaves %q", left[0].ID, lines(s))
				}
			}
			if v := view(s); len(v.Reconnect)+len(v.CutOff) > 0 || len(v.Links) != 7 || len(v.Talks) != 3 || len(v.Routes) != 6 {
				t.Errorf("not as it was: %+v", v)
			}
			if after := fmt.Sprintf("%+v", s.Snapshot().Maps); after != live {
				t.Error("an edit changed a published map")
			}
		})
	}
}

func TestRefusals(t *testing.T) {
	edits := map[string][]Edit{
		"a name is lowercase letters, digits and dashes": {Rename("nas", ""), Rename("nas", "My NAS"), Rename("nas", "-a"), Rename("nas", strings.Repeat("a", 64))},
		"there would be two nodes named relay":           {Rename("nas", "relay")},
		"an address is an IP address":                    {SetAddress("relay", ""), SetAddress("relay", "example.com"), SetAddress("relay", "0.0.0.0"), SetAddress("relay", "fe80::1%en0"), SetAddress("relay", "::ffff:192.0.2.1")},
		"a port is 1 to 65535":                           {SetPort("relay", "0"), SetPort("relay", "65536"), SetPort("relay", "-1"), SetPort("relay", "https")},
		"a site is a name like example.com":              {AddSite("relay", "https://example.com"), AddSite("relay", "a b.com"), AddSite("relay", "")},
		"it already goes through relay":                  {AddSite("relay-home", "example.com"), AddSite("relay", "EXAMPLE.com")},
		"one has to stay on": {func(n *Network) error {
			_ = SwitchTransport(Between("nas", "relay"), "udp")(n)
			return SwitchTransport(Between("nas", "relay"), "reality")(n)
		}},
		"others get through both":          {SetSuspend(Between("relay", "relay-home"), "true")},
		"its listen is set in the spec":    {SetPort("relay-home", "8443")},
		"only a server has this":           {SetAddress("nas", "192.0.2.1"), SetPort("nas", "1"), DropOldAddress("nas")},
		"only a device's traffic goes out": {SetExit("relay", "relay-home")},
		"laptop lets no traffic out":       {SetExit("nas", "laptop"), AddSite("laptop", "example.net")},
		"only two devices talk":            {SwitchTalk(Between("nas", "relay")), SwitchTalk(Between("nas", "nas"))},
		"not_found": {Rename("x", "y"), Remove("x"), SetAddress("x", "192.0.2.1"), Unlink(Between("nas", "laptop")), RaiseTransport(Between("nas", "relay"), "reality"),
			RaiseTransport(Between("nas", "relay"), "quic"), SwitchTransport(Between("nas", "relay"), "quic"), SetSuspend(Between("nas", "relay"), "idle"), SetExit("nas", "x"), SwitchTalk(ParsePair("nas~x")), SwitchTalk(ParsePair(""))},
	}
	s := small()
	before, _ := json.Marshal(s.Snapshot())
	for want, all := range edits {
		for i, edit := range all {
			if err := s.Edit(edit); err == nil || reason(err) != want {
				t.Errorf("%s, %d: %v", want, i, reason(err))
			}
		}
	}
	for want, all := range map[string][]Action{
		"too far": {func(s *Space) error { return s.Move("nas", Position{X: 1e7}) }},
		"not_found": {
			func(s *Space) error { return s.Move("x", Position{}) },
			func(s *Space) error { return s.TakeBack("name:nas") },
			func(s *Space) error { return s.Restore(9) },
			func(s *Space) error { _, _, err := s.Waiting("nas"); return err },
			func(s *Space) error { return s.Pull(Physical, "nas", "nas") },
			func(s *Space) error { return s.Pull(Physical, "nas", "x") },
		},
	} {
		for i, act := range all {
			if err := act(s); err == nil || reason(err) != want {
				t.Errorf("%s, %d: %v", want, i, reason(err))
			}
		}
	}
	if after, _ := json.Marshal(s.Snapshot()); string(after) != string(before) {
		t.Error("something refused changed the space")
	}
}

func TestWhatALineWouldDo(t *testing.T) {
	s := small()
	id := add(t, s)
	do(t, s, Do(Unlink(Between("nas", "relay"))))
	for _, test := range []struct {
		layer    Layer
		from, to NodeID
		says     string
		can      bool
	}{
		{Physical, id, "nas", "nas lets no devices in", false},
		{Physical, "laptop", "nas", "only to a server", false},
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
		pulls, err := edit.NewPulls(canvas(s), test.layer, test.from, now)
		if err != nil || len(pulls) != 5 {
			t.Fatalf("%v, %v", pulls, err)
		}
		i := slices.IndexFunc(pulls, func(p edit.Pull) bool { return p.To == test.to })
		if pulls[i].Says != test.says || pulls[i].Can != test.can {
			t.Errorf("%s to %s: %+v", test.from, test.to, pulls[i])
		}
		after := reread(t, s)
		err = after.Pull(test.layer, test.from, test.to)
		if test.can && (err != nil || slices.Equal(lines(after), lines(s)) && test.from != id && test.to != id) {
			t.Errorf("%s: %v, changes %q", test.says, err, lines(after))
		}
		if !test.can && reason(err) != test.says {
			t.Errorf("%s: refused with %q", test.says, reason(err))
		}
	}
	// a computer that lets devices in takes one that waits, and no other
	home := reread(t, s)
	home = with(t, home, func(f *Folder) {
		f.Shown = f.Shown.Clone()
		f.Shown.Node("nas").Switches = Switches{Ingress: true, LAN: true}
	})
	if err := reread(t, home).Pull(Physical, "nas", id); err == nil {
		t.Error("a line to a computer that nobody finds")
	}
	home = with(t, home, func(f *Folder) {
		f.Shown = f.Shown.Clone()
		f.Shown.Defaults = []Default{{Key: "stun", Value: "on", Own: true}, {Key: "nostr", Value: "on", Own: true}}
	})
	if device, server, yes := home.Invites(Physical, "nas", id); !yes || device.ID != id || server.ID != "nas" {
		t.Errorf("a line to a computer with ingress invites %v to %v: %t", device.ID, server.ID, yes)
	}
	if err := reread(t, home).Pull(Physical, "laptop", "nas"); reason(err) != "only to a server" {
		t.Errorf("a line between two members' computers: %v", err)
	}
	// a link the live map has comes back as it was there
	s = with(t, s, func(f *Folder) {
		live := f.Maps[0].Network.Clone()
		live.Link(Between("nas", "relay")).Transports = []Transport{{Name: "udp"}, {Name: "reality", Off: true}}
		f.Maps = []Map{{Version: 2, First: 200, Last: 210, Network: live}}
	})
	do(t, s, func(s *Space) error { return s.Pull(Physical, "relay", "nas") })
	wantLines(t, s)
	if _, err := edit.NewPulls(canvas(s), Overlay, "x", now); err == nil {
		t.Error("a line from nowhere")
	}
}

// Two devices that talk have LAN, which stays on until they don't.
func TestTalksNeedLAN(t *testing.T) {
	s := small()
	if err := s.Edit(SwitchHere("laptop", "lan")); reason(err) != "devices still talk to laptop" {
		t.Errorf("LAN off under a talk: %v", err)
	}
	do(t, s, Do(SwitchTalk(Between("laptop", "nas"))), Do(SwitchTalk(Between("laptop", "desktop"))), Do(SwitchHere("laptop", "lan")))
	if s.Snapshot().Draft.Node("laptop").LAN {
		t.Error("LAN stays on")
	}
	do(t, s, Do(SwitchTalk(Between("laptop", "nas"))))
	if !s.Snapshot().Draft.Node("laptop").LAN {
		t.Error("a talk without LAN")
	}
}

// This computer may let traffic out if it runs Linux, with LAN off as well.
func TestThisComputerAsAnExitNode(t *testing.T) {
	s := small()
	shown := func(h Health) (names []Switch) {
		h.Self = "laptop"
		for _, o := range node(t, s, h, "laptop").Switches {
			names = append(names, o.Name)
		}
		return names
	}
	if mac, linux := shown(Health{}), shown(Health{LetsOut: true}); slices.Contains(mac, "egress") || !slices.Contains(linux, "egress") {
		t.Errorf("elsewhere it has %q, on Linux %q", mac, linux)
	}
	do(t, s, Do(SwitchHere("laptop", "egress")))
	do(t, s, Do(SwitchTalk(Between("laptop", "nas"))), Do(SwitchTalk(Between("laptop", "desktop"))), Do(SwitchHere("laptop", "lan")))
	if !slices.Contains(shown(Health{}), "egress") {
		t.Error("egress is on and can't be turned off")
	}
	do(t, s, Do(SetExit("nas", "laptop")))
	if err := s.Edit(SwitchHere("laptop", "egress")); reason(err) != "traffic still goes out through laptop" {
		t.Errorf("egress off: %v", err)
	}
	if n := s.Snapshot().Draft; slices.Contains(n.Talks, Between("laptop", "nas")) || n.Node("laptop").LAN {
		t.Errorf("nas goes out there, and they talk: %v", n.Talks)
	}
	do(t, s, Do(AddSite("laptop", "example.net")))
	for _, r := range view(s).Routes {
		if r.Sites && r.Server == "laptop" && r.Device == "laptop" {
			t.Error("its own sites go through itself")
		}
	}
}

// What config.json refuses comes with the status of the map that asks for it.
func TestNoInviteBeforeTheMapIsHere(t *testing.T) {
	home := Network{Nodes: []Node{{ID: "home", Name: "home", Switches: Switches{LAN: true, Ingress: true}}}, Defaults: []Default{{Key: "stun", Value: "on", Own: true}, {Key: "nostr", Value: "on", Own: true}}}
	m := Map{Last: 2, Network: home}
	for _, tt := range []struct {
		health Health
		want   string
	}{
		{Health{Self: "home", Builds: map[NodeID]uint64{"home": 1}}, "a map is on its way"},
		{Health{}, "home isn't connected"}, // thinkpol has just started
		{Health{Self: "laptop", Builds: map[NodeID]uint64{"laptop": 2}}, "home isn't connected"},
		{Health{Self: "home", Builds: map[NodeID]uint64{"home": 2}, Refuses: Switches{Ingress: true}}, "thinkpol on this computer doesn't allow ingress yet"},
		{Health{Self: "home", Builds: map[NodeID]uint64{"home": 2}}, ""},
	} {
		if err := m.CheckInvite("home", tt.health); tt.want == "" && err != nil || tt.want != "" && reason(err) != tt.want {
			t.Errorf("%+v: %v, want %q", tt.health, err, tt.want)
		}
	}
}

func TestTheNextMapGoesOutFromTheSpaceOnly(t *testing.T) {
	last := Map{Version: 1, Last: 2, Network: Network{Nodes: []Node{{ID: "home"}}}}
	joins := Health{Self: "home", Joins: true, Builds: map[NodeID]uint64{"home": 0}}
	sent := joins
	sent.Sent = now
	for _, tt := range []struct {
		last   Map
		health Health
		want   string
	}{
		{last, joins, "this computer isn't in this space"},
		{last, sent, "a map is on its way"},
		{last, Health{Self: "home"}, ""},
		{last, Health{Problem: "thinkpol is off"}, "thinkpol is off"},
		{Map{}, joins, ""},
	} {
		if err := tt.health.CheckNext(tt.last, now); tt.want == "" && err != nil || tt.want != "" && reason(err) != tt.want {
			t.Errorf("%+v: %v, want %q", tt.health, err, tt.want)
		}
	}
}

// TestUndo runs edits at random, and checks what must hold after each.
func TestUndo(t *testing.T) {
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 1))
		s := small()
		drafts := []Network{s.Snapshot().Draft}
		pick := func() NodeID { n := s.Snapshot().Draft.Nodes; return n[r.IntN(len(n))].ID }
		for range 40 {
			a, b := pick(), pick()
			acts := []Action{
				Do(Remove(a)), Do(Unlink(Between(a, b))), Do(SetExit(a, b)), Do(SwitchTalk(Between(a, b))),
				Do(SetAddress(a, fmt.Sprintf("192.0.2.%d", 1+r.IntN(200)))), (*Space).KeepOldAddresses, Do(DropOldAddress(a)),
				Do(AddSite(a, fmt.Sprintf("s%d.example.com", r.IntN(4)))), Do(RemoveSite("s1.example.com")),
				Do(AddSite("", fmt.Sprintf("s%d.example.com", r.IntN(4)))),
				Do(Rename(a, fmt.Sprintf("m%d", r.IntN(9)))), Do(SwitchTransport(Between(a, b), "udp")), Do(RaiseTransport(Between(a, b), "udp")),
				func(s *Space) error { return s.Pull(Physical, a, b) }, func(s *Space) error { return s.Pull(Overlay, a, b) },
				edit.Add(nil, new(NodeID)),
				func(s *Space) error {
					if c := view(s).Changes; len(c) > 0 {
						return s.TakeBack(c[r.IntN(len(c))].ID)
					}
					return nil
				},
			}
			if err := acts[r.IntN(len(acts))](s); err != nil {
				continue
			}
			s = with(t, s, func(f *Folder) { f.Ahead.CutOff = []CutOff{{ID: "nas"}} }) // so that old addresses may be kept
			state := s.Snapshot()
			if len(state.Past) == len(drafts) {
				drafts = append(drafts, state.Draft)
			}
			if len(state.Draft.Nodes) < 2 {
				break
			}
			whole(t, state.Draft)
		}
		s = with(t, s, func(f *Folder) { f.Ahead = Ahead{} })
		for i := len(drafts) - 1; i > 0; i-- {
			if !reflect.DeepEqual(s.Snapshot().Draft, drafts[i]) {
				t.Fatalf("seed %d: draft %d differs after undo", seed, i)
			}
			do(t, s, (*Space).Undo)
		}
		wantLines(t, s)
		do(t, s, (*Space).Undo) // nothing left, nothing happens
		for i := 1; i < len(drafts); i++ {
			do(t, s, (*Space).Redo)
			if !reflect.DeepEqual(s.Snapshot().Draft, drafts[i]) {
				t.Fatalf("seed %d: draft %d differs after redo", seed, i)
			}
		}
		do(t, s, (*Space).TakeAllBack)
		if v := view(s); len(v.Changes)+len(v.CutOff)+len(v.Reconnect) > 0 {
			t.Fatalf("seed %d: all taken back, and still %q", seed, lines(s))
		}
	}
}

func TestUndoHasAnEnd(t *testing.T) {
	s := small()
	for i := range 50 + 10 {
		do(t, s, Do(SetPort("relay", fmt.Sprint(1000+i))))
	}
	steps := 0
	for ; view(s).CanUndo; steps++ {
		do(t, s, (*Space).Undo)
	}
	if steps != 50 {
		t.Errorf("%d steps back", steps)
	}
	do(t, s, Do(Rename("nas", "attic")))
	if view(s).CanRedo {
		t.Error("a new edit, and Redo still goes to the old one")
	}
	do(t, s, Do(Rename("nas", "attic")), Do(DropOldAddress("relay")), (*Space).Undo)
	if view(s).CanUndo {
		t.Error("an edit that changed nothing is a step")
	}
}

// whole checks that nothing in the network names what isn't there.
func whole(t *testing.T, n Network) {
	t.Helper()
	names := map[string]bool{}
	closedOff := func(id NodeID) bool { return n.Node(id) != nil && n.Node(id).ClosedOff }
	device := func(id NodeID) bool { return n.Node(id) != nil && !n.Node(id).ClosedOff }
	ids := map[NodeID]bool{}
	for _, o := range n.Nodes {
		if ids[o.ID] || names[o.Name] {
			t.Fatalf("%s is there twice", o.Name)
		}
		ids[o.ID], names[o.Name] = true, true
	}
	for _, o := range n.Nodes {
		if o.ExitNode != "" && !n.Node(o.ExitNode).Egress {
			t.Fatalf("%s leaves from %s", o.Name, o.ExitNode)
		}
	}
	sites := map[string]bool{}
	for _, r := range n.Rules {
		if r.Server != "" && !closedOff(r.Server) || sites[r.Site] {
			t.Fatalf("rule %+v", r)
		}
		sites[r.Site] = true
	}
	for _, l := range n.Links {
		if !ids[l.A] || !ids[l.B] || device(l.A) && device(l.B) {
			t.Fatalf("link %s", l)
		}
	}
	for _, p := range n.Talks {
		if !device(p.A) || !device(p.B) {
			t.Fatalf("%s talk", p)
		}
	}
}

func TestWhereTrafficLeaves(t *testing.T) {
	s := small()
	for id, want := range map[NodeID]string{"nas": "via relay-home", "relay-home": "exit node for 3", "relay": "exit node for 3"} {
		if got := node(t, s, Health{}, id).Overlay; got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
	do(t, s, Do(SetExit("nas", "relay")), Do(SetExit("laptop", "")), Do(RemoveSite("example.org")))
	for id, want := range map[NodeID]string{"nas": "via relay", "laptop": "direct", "relay-home": "exit node for 1", "relay": "exit node for 1"} {
		if got := node(t, s, Health{}, id).Overlay; got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
	v := view(s)
	want := []edit.ExitNode{
		{Server: "relay-home", Sites: []string{}, State: edit.Live}, {Server: "relay", Sites: []string{}, State: edit.New},
		{Server: "relay", Sites: []string{"example.com"}, State: edit.Changed},
	}
	if !reflect.DeepEqual(v.ExitNodes, want) {
		t.Errorf("%+v", v.ExitNodes)
	}
	for _, r := range v.Routes {
		if r.Device == "laptop" && !r.Sites && r.State != edit.Gone || r.Device == "nas" && !r.Sites && r.State != edit.New {
			t.Errorf("%+v", r)
		}
	}
}

func TestWhatWasTakenOutComesBackWhole(t *testing.T) {
	s := small()
	do(t, s, Do(Remove("relay")), Do(AddSite("", "example.com")), func(s *Space) error { return s.TakeBack("node:relay") })
	wantLines(t, s, "· example.com direct") // but for what was changed since
	do(t, s, (*Space).TakeAllBack)
	do(t, s, Do(Remove("relay")), func(s *Space) error { return s.TakeBack("node:relay") })
	wantLines(t, s)
	do(t, s, Do(Unlink(Between("nas", "relay"))), func(s *Space) error { return s.Pull(Physical, "nas", "relay") })
	wantLines(t, s)
}

func TestADeviceJoins(t *testing.T) {
	s := small()
	id := add(t, s)
	h := Health{Requests: map[string]JoinRequest{}}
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
	do(t, s, func(s *Space) error {
		return s.Invited(id, "relay", Invite{Name: "laptop-2", Place: "abc", URL: "thinkpol://x"})
	})
	says("waiting")
	if edit.NewView(canvas(s), h, now).CanUndo {
		t.Error("undo leaves a link that works")
	}
	if err := s.Pull(Physical, id, "relay-home"); reason(err) != "one link until it joins" {
		t.Error(err)
	}
	h.Requests["abc"] = JoinRequest{Code: "123 456", Tunnel: true}
	if n := node(t, s, h, id); n.JoinCode != "123 456" || n.Invite != "opened" || n.AsksLAN || !n.AsksTunnel || !n.HasExit {
		t.Fatalf("%+v", n)
	}
	n := s.Snapshot().Draft
	ways := func(want ...NodeID) {
		t.Helper()
		if got := n.WaysOut(id); !slices.Equal(got, want) {
			t.Errorf("ways out: %q, want %q", got, want)
		}
	}
	ways("relay-home", "relay")
	n.Default = "relay-home"
	ways("relay-home")
	do(t, s, Do(SetExit(id, "relay")))
	n = s.Snapshot().Draft
	ways("relay")
	n.Default = "relay-home"
	ways("relay")
	for _, test := range []struct {
		exit  NodeID
		noWay map[NodeID]NodeID
		want  string
	}{
		{"relay", map[NodeID]NodeID{"relay-home": "relay-home"}, ""},
		{"relay-home", map[NodeID]NodeID{"relay-home": "relay-home"}, "relay-home"},
		{"relay", map[NodeID]NodeID{"relay": "relay-home"}, "relay-home"}, // a site goes there
		{"", map[NodeID]NodeID{"relay-home": "relay-home"}, ""},           // one of the two will do
		{"", map[NodeID]NodeID{"relay-home": "relay-home", "relay": "relay"}, "relay-home, relay"},
	} {
		m := canvas(s)
		m.Ahead.NoWay, m.Draft.Node(id).ExitNode = map[NodeID]map[NodeID]NodeID{"relay": test.noWay}, test.exit
		v := edit.NewView(m, h, now)
		i := slices.IndexFunc(v.Nodes, func(n edit.NodeView) bool { return n.ID == id })
		if got := v.Nodes[i]; got.NoWay != test.want || !got.HasExit {
			t.Errorf("through %q: no way to %q, want %q", test.exit, got.NoWay, test.want)
		}
	}
	do(t, s, Do(SetExit(id, "relay")))
	for _, back := range []Action{(*Space).TakeAllBack, func(s *Space) error { return s.Restore(1) }} {
		do(t, s, back)
		if n := node(t, s, h, id); !n.Waiting || n.ExitNode != "relay" || n.Invite != "opened" {
			t.Errorf("%+v", n)
		}
	}
	if n := s.Snapshot().Draft.Joined(); len(n.Nodes) != 4 || len(n.Links) != 5 {
		t.Errorf("%+v", n)
	}
	do(t, s, (*Space).Undo)

	at := s.Snapshot().Positions[id]
	place := Place{Node: "abc", Until: now.Add(time.Hour)}
	folder := func(place ...Place) func(*Folder) { return func(f *Folder) { f.Places = place } }
	s = with(t, s, folder(place))
	says("")
	for _, over := range [][]Place{{}, {{Node: "abc", Until: now}}, {{Node: "abc", Until: place.Until, Declined: true}}} {
		s = with(t, s, folder(over...))
		says("invite expired")
	}
	place.Approved = true
	m := canvas(s)
	m.Places = []Place{place}
	if first, second := edit.NewView(m, h, now), edit.NewView(m, h, now); !reflect.DeepEqual(first, second) {
		t.Errorf("looking at it changed\n%+v\nto\n%+v", first, second)
	}
	m.Positions = nil
	if v := edit.NewView(m, h, now); len(v.Nodes) != 5 {
		t.Errorf("%+v", v.Nodes)
	}
	s = with(t, s, folder(place))
	if state := s.Snapshot(); state.Positions["abc"] != at || len(state.Draft.Nodes) != 5 || len(state.Past) > 0 {
		t.Errorf("%+v", state.Saved)
	}
	whole(t, s.Snapshot().Draft)
}

func TestAnEarlierMap(t *testing.T) {
	s := small()
	do(t, s, func(s *Space) error { return s.Restore(1) })
	wantLines(t, s, "− nas")
	if s.Snapshot().Draft.Source != "one" {
		t.Error("the spec isn't the one it was")
	}
	do(t, s, (*Space).Undo)
	wantLines(t, s)
	if s.Snapshot().Draft.Source != "two" {
		t.Error("undo doesn't lead back to the same text")
	}
}

func TestWhatTheCanvasDoesNotShowIsAChangeToo(t *testing.T) {
	s := small()
	s = with(t, s, func(f *Folder) { f.Ahead.Unseen = true })
	wantLines(t, s, "· spec.yaml other settings")
	take := func(s *Space) error { return s.TakeBack("spec:") }
	if err := take(s); reason(err) != "take it back in the file" {
		t.Error(err)
	}
	s = with(t, s, func(f *Folder) { f.Ahead = Ahead{Unseen: true, Seen: "plain"} })
	if do(t, s, take); s.Snapshot().Draft.Source != "plain" {
		t.Errorf("%q", s.Snapshot().Draft.Source)
	}
	const broken = "spec.yaml, line 3: what"
	s = with(t, s, func(f *Folder) { f.Text, f.Broken = "nodes: [", broken })
	for _, act := range []Action{take, (*Space).Undo, Do(Rename("nas", "attic"))} {
		if err := act(s); reason(err) != broken {
			t.Error(err)
		}
	}
	do(t, s, func(s *Space) error { return s.Move("nas", Position{}) })
}

func TestWhatMayBePublished(t *testing.T) {
	well := func() Health {
		return Health{Self: "laptop", Builds: map[NodeID]uint64{"laptop": 210, "relay": 210}}
	}
	cutOff := func(ids ...NodeID) func(*Folder) {
		return func(f *Folder) {
			for _, id := range ids {
				f.Ahead.CutOff = append(f.Ahead.CutOff, CutOff{ID: id})
			}
		}
	}
	for want, test := range map[string]struct {
		act    Action
		folder func(*Folder)
		health func(*Health)
		anyway bool
	}{
		"<nil>":                               {},
		"nothing to publish":                  {act: (*Space).Undo},
		"thinkpol is off":                     {health: func(h *Health) { h.Problem = "thinkpol is off" }, anyway: true},
		"this computer isn't connected":       {health: func(h *Health) { h.Self = "" }, anyway: true},
		"a map is on its way":                 {health: func(h *Health) { h.Sent, h.Builds["relay"] = now, 100 }, anyway: true},
		"no path":                             {folder: func(f *Folder) { f.Ahead.Problem = "no path" }, anyway: true},
		"line 3: what":                        {folder: func(f *Folder) { f.Broken = "line 3: what" }, anyway: true},
		"this computer would leave the space": {act: Do(Remove("laptop")), anyway: true},
		"this computer would be cut off":      {folder: cutOff("desktop", "laptop"), anyway: true},
		"it would cut off desktop, attic":     {folder: cutOff("desktop", "nas")},
	} {
		s, h := small(), well()
		do(t, s, Do(Rename("nas", "attic")))
		if test.act != nil {
			do(t, s, test.act)
		}
		if test.folder != nil {
			s = with(t, s, test.folder)
		}
		if test.health != nil {
			test.health(&h)
		}
		if err := s.CheckPublish(h, now, test.anyway); reason(err) != want {
			t.Errorf("%q, want %q", reason(err), want)
		}
		// what no press can change is said before one
		said := edit.NewView(canvas(s), h, now).CantGoOut
		if whatever := want == "this computer would leave the space" || want == "this computer would be cut off"; (said == want) != whatever || !whatever && said != "" {
			t.Errorf("%s: the view says %q", want, said)
		}
	}
	s, h := small(), well()
	do(t, s, Do(Rename("nas", "attic")))
	if err := with(t, s, cutOff("nas")).CheckPublish(h, now, true); err != nil {
		t.Errorf("anyway: %v", reason(err))
	}
	// the last map was never sent, so that is what Publish does
	h.Builds["laptop"] = 205
	if err := small().CheckPublish(h, now, false); err != nil || !edit.NewView(canvas(s), h, now).Unsent {
		t.Errorf("%v", reason(err))
	}
	// one that the folder doesn't say any more is not what was looked at
	s = reread(t, s)
	state := s.Snapshot()
	if s.CheckUnchanged(state.Text, "") != nil || s.CheckUnchanged("another", "") == nil || s.CheckUnchanged(state.Text, "gone") == nil {
		t.Error("a map of another spec than the one that was checked")
	}
}

func TestTheFirstMapInTheView(t *testing.T) {
	outside := Health{Self: "laptop", Joins: true}
	folder := small().Snapshot().Folder
	folder.Maps = nil
	begun := func(computer NodeID) CanvasReadModel {
		return canvas(RestoreSpace(SpaceSnapshot{Folder: folder, Saved: Saved{Computer: computer}}, now))
	}
	if v := edit.NewView(begun(""), Health{Joins: true}, now); v.Lacks != ThisComputer || v.Version != 0 || len(v.Changes) == 0 {
		t.Errorf("lacks %q with %d changes, version %d", v.Lacks, len(v.Changes), v.Version)
	}
	if v := edit.NewView(begun("laptop"), outside, now); v.Lacks != "" || v.Unsent {
		t.Errorf("lacks %q, unsent %t", v.Lacks, v.Unsent)
	}
	folder.Maps = []Map{{Version: 1, First: 100, Last: 100, Network: folder.Shown}}
	v := edit.NewView(begun("laptop"), outside, now)
	if v.Lacks != "" || !v.Unsent || v.Known+v.Online != 0 {
		t.Errorf("lacks %q, unsent %t, %d known, %d online", v.Lacks, v.Unsent, v.Known, v.Online)
	}
}

func TestWhatMayBePublishedFirst(t *testing.T) {
	for want, test := range map[string]struct {
		self     NodeID
		linked   bool
		machines []NodeID
	}{
		"<nil>":                              {"laptop", true, []NodeID{"relay", "relay-home"}},
		"add this computer first":            {"another", true, []NodeID{"relay", "relay-home"}},
		"link this computer to a node first": {"laptop", false, []NodeID{"relay", "relay-home"}},
		"set up relay here first":            {"laptop", true, []NodeID{"relay-home"}},
	} {
		folder, saved := small().Snapshot().Folder, Saved{Computer: "laptop", Machines: map[NodeID]Machine{}}
		folder.Maps = nil
		if !test.linked {
			folder.Shown.Links = nil
		}
		for _, id := range test.machines {
			saved.Machines[id] = Machine{SSH: "root@" + string(id)}
		}
		s := RestoreSpace(SpaceSnapshot{Folder: folder, Saved: saved}, now)
		if err := s.CheckPublish(Health{Self: test.self, Joins: true}, now, false); reason(err) != want {
			t.Errorf("%q, want %q", reason(err), want)
		}
	}
}

func TestTheOldAddressBesideTheNewOne(t *testing.T) {
	s := small()
	do(t, s, Do(SetAddress("relay", "203.0.113.1")), (*Space).KeepOldAddresses)
	if wantLines(t, s, "· relay address 203.0.113.1"); view(s).MovedAway {
		t.Error("nobody is cut off")
	}
	s = with(t, s, func(f *Folder) { f.Ahead.CutOff = []CutOff{{ID: "nas", Reason: "relay moved"}} })
	if v := view(s); !v.MovedAway || node(t, s, Health{}, "nas").Network != "relay moved" {
		t.Errorf("%+v", v)
	}
	do(t, s, (*Space).KeepOldAddresses)
	wantLines(t, s, "· relay address 203.0.113.1 and 198.51.100.7")
	do(t, s, func(s *Space) error { return s.TakeBack("address:relay") })
	wantLines(t, s)
}

// Somebody else's text wins, and what is asked meanwhile is refused once.
func TestTheFolderSaysSomethingElse(t *testing.T) {
	s := small()
	id := add(t, s)
	do(t, s, Do(Rename("nas", "attic")))
	s = with(t, s, func(f *Folder) { f.Text, f.Shown = "one", f.Maps[1].Network })
	if v := view(s); v.CanUndo || !slices.Equal(lines(s), []string{"− nas"}) || !node(t, s, Health{}, id).Waiting {
		t.Errorf("%q, %+v", lines(s), v)
	}
	if err := s.CheckSeen(); reason(err) != "spec.yaml was changed, look again" {
		t.Error(err)
	}
	if err := reread(t, s).CheckSeen(); err != nil {
		t.Error(err)
	}
	// with a text that says no network the last draft stays
	do(t, s, Do(Remove("desktop")))
	s = with(t, s, func(f *Folder) { f.Text, f.Broken, f.Shown = "nodes: [", "what", f.Maps[1].Network })
	if v := view(s); !v.CanUndo || v.CantBuild != "what" || !slices.Equal(lines(s), []string{"− desktop", "− nas"}) || s.CheckSeen() != nil {
		t.Errorf("%q, %+v", lines(s), v)
	}
	if _, err := s.NameInMap("relay"); reason(err) != "what" {
		t.Error(err) // the link would be lost
	}
}

func TestAServerThatADeviceJoinsBy(t *testing.T) {
	s := small()
	do(t, s, Do(Rename("relay", "far")))
	for id, want := range map[NodeID]string{"relay-home": "<nil>", "relay": "publish far first", "x": "not_found"} {
		if name, err := s.NameInMap(id); reason(err) != want || err == nil && name != string(id) {
			t.Errorf("%s: %q, %v", id, name, reason(err))
		}
	}
}

func TestWhatChangesTheSpaceIsAnEvent(t *testing.T) {
	s := small()
	s.PopEvents()
	for name, act := range map[string]Action{
		"edit": Do(Rename("nas", "attic")), "undo": (*Space).Undo, "redo": (*Space).Redo, "move": func(s *Space) error { return s.Move("nas", Position{}) },
		"arrange": edit.Arrange, "add": edit.Add(nil, new(NodeID)), "published": Published(MapPublished{}), "take in": (*Space).TakeIn,
	} {
		s := small()
		do(t, s, Do(SetPort("relay", "8443")), Do(SetPort("relay", "8444")), (*Space).Undo)
		s.PopEvents()
		if do(t, s, act); len(s.PopEvents()) == 0 {
			t.Errorf("%s: no event", name)
		}
	}
	if do(t, s, Do(Rename("nas", "nas")), (*Space).Undo); len(s.PopEvents()) > 0 {
		t.Error("an event, and nothing changed")
	}
}

func TestOnlyWhatThisMachineKnowsIsShown(t *testing.T) {
	s := small()
	v := edit.NewView(canvas(s), Health{Problem: "thinkpol is off"}, now)
	if v.NodeCount != 5 || v.Known+v.Online+v.UpToDate+len(v.Alarms) != 0 || v.Problem == "" {
		t.Errorf("%+v", v)
	}
	mine, other := Between("laptop", "relay"), Between("laptop", "relay-home")
	h := Health{
		Self: "laptop", Builds: map[NodeID]uint64{"laptop": 205, "relay": 100, "relay-home": 999},
		Links: map[Pair]LinkHealth{mine: {Up: true, Transport: "udp"}, other: {Since: now}},
	}
	v = edit.NewView(canvas(s), h, now)
	if v.Known != 3 || v.Online != 2 || v.UpToDate != 2 {
		t.Errorf("known %d, online %d, up to date %d", v.Known, v.Online, v.UpToDate)
	}
	for id, want := range map[NodeID]int{"laptop": 2, "relay": 1, "relay-home": 0, "nas": 0} {
		if got := node(t, s, h, id).Has; got != want {
			t.Errorf("%s has map %d, want %d", id, got, want)
		}
	}
	for state, want := range map[LinkState]int{LinkUp: 3, LinkSuspended: 3, LinkDown: 2} { // nas tells nobody its map
		h.Telemetry = map[NodeID]Telemetry{"laptop": {Latest: &Record{Links: map[NodeID]LinkRecord{"nas": {State: state}}}}}
		if got := edit.NewView(canvas(s), h, now); got.Online != want || got.Known != 3 {
			t.Errorf("nas is %s: %d online, want %d, of %d known", state, got.Online, want, got.Known)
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

func TestOnlyAServerIsWrongOnTheCanvas(t *testing.T) {
	m := canvas(small())
	m.Maps[0].Network.Nodes[2].Switches = Switches{Ingress: true, LAN: true} // nas is a member's machine that lets others in
	told := func(links map[NodeID]LinkRecord, problems ...string) Telemetry {
		return Telemetry{}.With(nil, &Record{At: now, Links: links, Problems: problems}, now)
	}
	h := Health{Self: "laptop", Asked: now.Add(-time.Hour), Telemetry: map[NodeID]Telemetry{"nas": told(nil, "apply_failed"), "relay": told(nil, "apply_failed")}}
	of := map[NodeID]edit.NodeView{}
	v := edit.NewView(m, h, now)
	for _, n := range v.Nodes {
		of[n.ID] = n
	}
	if of["relay"].Wrong == "" || len(v.Alarms) != 1 || of["nas"].Wrong != "" || len(of["nas"].Health.Problems) != 1 {
		t.Errorf("relay %+v, nas %+v, %+v", of["relay"], of["nas"], v.Alarms)
	}
	h.Telemetry["relay"] = told(nil, "worker_restarted")
	if v = edit.NewView(m, h, now); len(v.Alarms) != 0 {
		t.Errorf("a restart that is over: %+v", v.Alarms)
	}
	own := Between("laptop", "nas")
	m.Maps[0].Network.Links = append(m.Maps[0].Network.Links, Link{Pair: own})
	h.Links = map[Pair]LinkHealth{own: {}}
	h.Telemetry = map[NodeID]Telemetry{"relay": told(map[NodeID]LinkRecord{"nas": {State: LinkDown, Since: now.Add(-time.Minute)}})}
	v = edit.NewView(m, h, now)
	for _, n := range v.Nodes {
		if n.ID == "nas" && (n.Wrong != "" || n.Health.Says != "off" || n.Health.Since == 0) || len(v.Alarms) != 0 {
			t.Errorf("%+v, %+v", n, v.Alarms)
		}
	}
}

func TestPositions(t *testing.T) {
	s := small()
	do(t, s, func(s *Space) error { return s.Move("nas", Position{X: 5, Y: 6}) }, Do(Remove("nas")))
	for range 20 {
		add(t, s)
	}
	do(t, s, edit.Arrange)
	seen := map[Position]NodeID{}
	for _, n := range view(s).Nodes {
		at := Position{X: n.X, Y: n.Y}
		if other, taken := seen[at]; taken && n.State != edit.Gone {
			t.Errorf("%s and %s lie on each other", n.ID, other)
		}
		seen[at] = n.ID
	}
	for range 21 {
		do(t, s, (*Space).Undo)
	}
	if n := node(t, s, Health{}, "nas"); n.X != 5 || n.Y != 6 {
		t.Errorf("it came back at %v, %v", n.X, n.Y)
	}
	// Below the last card there is room for one that the spec brings, as far as it is.
	do(t, s, func(s *Space) error { return s.Move("nas", Position{Y: 1_000_000}) })
	s = with(t, s, func(f *Folder) {
		f.Shown.Nodes = append(f.Shown.Nodes, Node{ID: "camera", Name: "camera", Switches: Switches{Tunnel: true}})
	})
	if n := node(t, s, Health{}, "camera"); n.Y <= 1_000_000 {
		t.Errorf("the camera is at %v, %v", n.X, n.Y)
	}
}
