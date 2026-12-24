package domain_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/example"
	. "github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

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

func add(t *testing.T, s *Space, kind Kind) NodeID {
	t.Helper()
	id, err := s.Add(kind, nil)
	if err != nil {
		t.Fatal(reason(err))
	}
	return id
}

// lines are the list of changes as the owner reads it.
func lines(s Space) []string {
	all := []string{}
	for _, c := range s.View(Health{}).Changes {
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
	for _, n := range s.View(h).Nodes {
		if n.ID == id {
			return n
		}
	}
	t.Fatalf("no %s", id)
	return NodeView{}
}

// finish has every machine that can take the live map.
func finish(t *testing.T, s *Space) {
	t.Helper()
	for _, id := range s.Behind() {
		do(t, s, func(s *Space) error { return s.Took(id, s.Maps[0].Version) })
	}
	do(t, s, (*Space).FinishPublishing)
}

func publish(t *testing.T, s *Space) {
	t.Helper()
	do(t, s, func(s *Space) error { return s.Publish(now) })
	finish(t, s)
}

func TestEveryChangeIsListedAndCanBeTakenBack(t *testing.T) {
	pair, relays := Between("nas", "relay"), Between("relay", "relay-home")
	for _, test := range []struct {
		acts []Action
		want []string
	}{
		{[]Action{Do(Rename("desktop", "desk"))}, []string{"· desktop name desk"}},
		{[]Action{Do(SetAddress("relay", "2001:db8::9"))}, []string{"· relay address 2001:db8::9"}},
		{[]Action{Do(SetAddress("relay", "203.0.113.1")), (*Space).KeepOldAddresses}, []string{"· relay address 203.0.113.1 and 198.51.100.7"}},
		{[]Action{Do(SetPort("relay", "8443")), Do(SetCamouflage("relay", "www.example.com"))},
			[]string{"· relay port 8443", "· relay camouflage www.example.com"}},
		{[]Action{Do(Unlink(pair))}, []string{"− nas – relay link"}},
		{[]Action{Do(RaiseTransport(pair, "udp"))}, []string{"· nas – relay udp, then reality"}},
		{[]Action{Do(SwitchTransport(relays, "udp"))}, []string{"· relay – relay-home reality"}},
		{[]Action{Do(SwitchTransport(pair, "udp")), Do(SwitchTransport(pair, "reality"))}, []string{"· nas – relay off"}},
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
		{[]Action{func(s *Space) error { _, err := s.Add(Server, nil); return err }}, []string{"+ server server"}},
	} {
		t.Run(strings.Join(test.want, ", "), func(t *testing.T) {
			s := example.Small(now)
			live, err := json.Marshal(s.Maps)
			if err != nil {
				t.Fatal(err)
			}
			do(t, &s, test.acts...)
			wantLines(t, s, test.want...)

			for left := s.View(Health{}).Changes; len(left) > 0; left = s.View(Health{}).Changes {
				do(t, &s, func(s *Space) error { return s.TakeBack(left[0].ID) })
				if now := s.View(Health{}).Changes; len(now) >= len(left) {
					t.Fatalf("taking %s back leaves %q", left[0].ID, lines(s))
				}
			}
			if v := s.View(Health{}); len(v.Reconnect)+len(v.CutOff) > 0 || len(v.Links) != 7 || len(v.Talks) != 3 || len(v.Routes) != 6 {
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
		"a site is a name like example.com":              {SetCamouflage("relay", "example"), AddSite("relay", "https://example.com"), AddSite("relay", "a b.com"), AddSite("relay", "")},
		"it already goes through relay":                  {AddSite("relay-home", "example.com"), AddSite("relay", "EXAMPLE.com")},
		"only a server has this":                         {SetAddress("nas", "192.0.2.1"), SetPort("nas", "1"), AddSite("nas", "example.net"), DropOldAddress("nas")},
		"only a device's traffic goes out":               {SetExit("relay", "relay-home")},
		"only two devices talk":                          {SwitchTalk(Between("nas", "relay")), SwitchTalk(Between("nas", "nas"))},
		"not_found": {Rename("x", "y"), Remove("x"), SetAddress("x", "192.0.2.1"), Unlink(Between("nas", "laptop")), RaiseTransport(Between("nas", "relay"), "reality"),
			RaiseTransport(Between("nas", "relay"), "quic"), SwitchTransport(Between("nas", "relay"), "quic"), SetExit("nas", "laptop"), SetExit("nas", "x"), SwitchTalk(ParsePair("nas~x")), SwitchTalk(ParsePair(""))},
	}
	s := example.Small(now)
	before, _ := json.Marshal(s)
	for want, all := range edits {
		for i, edit := range all {
			if err := s.Edit(edit); err == nil || reason(err) != want {
				t.Errorf("%s, %d: %v", want, i, reason(err))
			}
		}
	}
	for want, all := range map[string][]Action{
		"nothing to publish": {func(s *Space) error { return s.Publish(now) }},
		"too far":            {func(s *Space) error { return s.Move("nas", Place{X: 1e7}) }},
		"not_found": {
			func(s *Space) error { return s.Move("x", Place{}) },
			func(s *Space) error { _, err := s.Add("toaster", nil); return err },
			func(s *Space) error { return s.TakeBack("name:nas") },
			func(s *Space) error { return s.Restore(9) },
			func(s *Space) error { return s.Approve("nas", now) },
			func(s *Space) error { return s.Decline("nas") },
			func(s *Space) error { return s.NewInvite("x") },
			func(s *Space) error { return s.InviteWasOpened("nas", "") },
			func(s *Space) error { return s.Took("x", 12) },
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
	for len(s.Draft.Nodes) < 30 {
		add(t, &s, Device)
	}
	if _, err := s.Add(Device, nil); err == nil {
		t.Error("a 31st machine")
	}
}

func TestWhatALineWouldDo(t *testing.T) {
	s := example.Small(now)
	id := add(t, &s, Device)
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
		{Overlay, "nas", id, "nas ↔ laptop-2", true},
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
		s := example.Small(now)
		drafts := []Network{s.Draft}
		pick := func() NodeID { return s.Draft.Nodes[r.IntN(len(s.Draft.Nodes))].ID }
		for range 40 {
			a, b := pick(), pick()
			acts := []Action{
				Do(Remove(a)), Do(Unlink(Between(a, b))), Do(SetExit(a, b)), Do(SwitchTalk(Between(a, b))),
				Do(SetAddress(a, fmt.Sprintf("192.0.2.%d", 1+r.IntN(200)))), (*Space).KeepOldAddresses, Do(DropOldAddress(a)),
				Do(AddSite(a, fmt.Sprintf("s%d.example.com", r.IntN(4)))), Do(RemoveSite(a, "s1.example.com")),
				Do(Rename(a, fmt.Sprintf("m%d", r.IntN(9)))), Do(SwitchTransport(Between(a, b), "udp")), Do(RaiseTransport(Between(a, b), "udp")),
				func(s *Space) error { return s.Pull(Physical, a, b) }, func(s *Space) error { return s.Pull(Overlay, a, b) },
				func(s *Space) error { _, err := s.Add(Kind([]Kind{Server, Device}[r.IntN(2)]), nil); return err },
				func(s *Space) error {
					if c := s.View(Health{}).Changes; len(c) > 0 {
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
		if v := s.View(Health{}); len(v.Changes)+len(v.CutOff)+len(v.Reconnect) > 0 {
			t.Fatalf("seed %d: all taken back, and still %q", seed, lines(s))
		}
	}
}

func TestUndoHasAnEnd(t *testing.T) {
	s := example.Small(now)
	for i := range 50 + 10 {
		do(t, &s, Do(SetPort("relay", fmt.Sprint(1000+i))))
	}
	steps := 0
	for ; s.View(Health{}).CanUndo; steps++ {
		do(t, &s, (*Space).Undo)
	}
	if steps != 50 {
		t.Errorf("%d steps back", steps)
	}
	do(t, &s, Do(Rename("nas", "attic")))
	if s.View(Health{}).CanRedo {
		t.Error("a new edit, and Redo still goes to the old one")
	}
	do(t, &s, Do(Rename("nas", "attic")), Do(DropOldAddress("relay")), (*Space).Undo)
	if s.View(Health{}).CanUndo {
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
	if err != nil {
		t.Fatal(err)
	}
	return again
}

// whole checks that nothing in the network names what isn't there.
func whole(t *testing.T, n Network) {
	t.Helper()
	ids, names, chains := map[NodeID]Kind{}, map[string]bool{}, map[string]bool{"": true}
	for _, o := range n.Nodes {
		if ids[o.ID] != "" || names[o.Name] {
			t.Fatalf("%s is there twice", o.Name)
		}
		ids[o.ID], names[o.Name] = o.Kind, true
	}
	for _, c := range n.Chains {
		chains[c.Name] = true
		if ids[c.Hops[0][0]] != Server {
			t.Fatalf("chain %+v", c)
		}
	}
	for _, o := range n.Nodes {
		if !chains[o.Chain] {
			t.Fatalf("%s uses chain %s", o.Name, o.Chain)
		}
	}
	sites := map[string]bool{}
	for _, r := range n.Rules {
		if !chains[r.Chain] || sites[r.Site] {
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

func TestWhoIsCutOff(t *testing.T) {
	kitchen := func(s *Space) { // a device with one link
		do(t, s, Do(Unlink(Between("nas", "relay-home"))), func(s *Space) error { return s.Publish(now) }, (*Space).FinishPublishing)
	}
	for name, test := range map[string]struct {
		edit              Edit
		reconnect, cutOff []string
		movedAway         bool
	}{
		"a name":                           {Rename("relay", "far"), []string{}, []string{}, false},
		"a camouflage":                     {SetCamouflage("relay", "example.com"), []string{}, []string{}, false},
		"a port":                           {SetPort("relay", "1"), []string{"laptop – relay", "desktop – relay", "nas – relay", "relay – relay-home"}, []string{"nas", "relay"}, false},
		"an address":                       {SetAddress("relay", "192.0.2.99"), []string{"laptop – relay", "desktop – relay", "nas – relay", "relay – relay-home"}, []string{"nas", "relay"}, true},
		"the only link":                    {Unlink(Between("nas", "relay")), []string{}, []string{"nas"}, false},
		"one of two":                       {Unlink(Between("laptop", "relay")), []string{}, []string{}, false},
		"an exit":                          {SetExit("nas", "relay"), []string{}, []string{}, false},
		"the order":                        {RaiseTransport(Between("laptop", "relay"), "udp"), []string{"laptop – relay"}, []string{}, false},
		"the server":                       {Remove("relay"), []string{}, []string{"nas"}, false},
		"the machine new maps go out from": {Remove("laptop"), []string{}, []string{"desktop", "nas", "relay-home", "relay"}, false},
	} {
		s := example.Small(now)
		kitchen(&s)
		do(t, &s, Do(test.edit))
		v := s.View(Health{})
		if !slices.Equal(v.Reconnect, test.reconnect) || !slices.Equal(v.CutOff, test.cutOff) || v.MovedAway != test.movedAway {
			t.Errorf("%s: reconnect %q, cut off %q, %v", name, v.Reconnect, v.CutOff, v.MovedAway)
		}
	}
}

func TestANewAddressBesideTheOldOne(t *testing.T) {
	s := example.Small(now)
	do(t, &s, Do(SetAddress("relay", "192.0.2.99")), (*Space).KeepOldAddresses)
	if v := s.View(Health{}); len(v.CutOff)+len(v.Reconnect) > 0 || node(t, s, Health{}, "relay").OldAddress != "198.51.100.7" {
		t.Fatalf("cut off %q", v.CutOff)
	}
	if was := node(t, s, Health{}, "relay").Settings[0].Was; was != "" {
		t.Errorf("%s is shown as replaced and as kept", was)
	}
	port := reread(t, s)
	do(t, &port, Do(SetPort("relay", "8443")))
	if port.View(Health{}).MovedAway {
		t.Error("the old address wouldn't help with another port")
	}
	publish(t, &s)
	do(t, &s, Do(SetAddress("relay", "192.0.2.100")))
	wantLines(t, s, "· relay address 192.0.2.100 and 198.51.100.7")
	do(t, &s, (*Space).Undo)
	do(t, &s, Do(DropOldAddress("relay")))
	wantLines(t, s, "− relay address 198.51.100.7")
	if v := s.View(Health{}); len(v.CutOff) > 0 {
		t.Errorf("cut off %q", v.CutOff)
	}
	do(t, &s, Do(SetAddress("relay", "192.0.2.99")))
	wantLines(t, s, "− relay address 198.51.100.7")
	publish(t, &s)
	if n := node(t, s, Health{}, "relay"); n.OldAddress != "" || n.Has != 14 {
		t.Errorf("%+v", n)
	}
}

func TestADeviceJoins(t *testing.T) {
	s := example.Small(now)
	id := add(t, &s, Device)
	says := func(want string) {
		t.Helper()
		if got := node(t, s, Health{}, id).Network; got != want {
			t.Fatalf("it says %q, want %q", got, want)
		}
		if other := lines(s); len(other) > 0 {
			t.Fatalf("a device that hasn't joined is a change: %q", other)
		}
	}
	says("no link")
	do(t, &s, func(s *Space) error { return s.Pull(Overlay, id, "nas") })
	says("no link")
	do(t, &s, func(s *Space) error { return s.Pull(Physical, id, "relay") })
	says("making a link")
	made := func(s *Space) error { return s.InviteMade(id, "thinkpol://join/x", now) }
	do(t, &s, made)
	says("waiting")
	do(t, &s, func(s *Space) error { return s.Pull(Physical, "relay-home", id) }) // the link must name this one too
	says("making a link")
	do(t, &s, made, func(s *Space) error { return s.InviteHasExpired(id) })
	says("link expired")
	do(t, &s, func(s *Space) error { return s.NewInvite(id) }, made, func(s *Space) error { return s.InviteWasOpened(id, "123 456") })
	if n := node(t, s, Health{}, id); n.Code != "123 456" || n.Invite != "opened" {
		t.Fatalf("%+v", n)
	}
	do(t, &s, Do(Unlink(Between(id, "relay"))), Do(Unlink(Between(id, "relay-home"))))
	says("no link")
	if n := node(t, s, Health{}, id); n.Invite != "" {
		t.Errorf("it can't be approved, and the card asks: %+v", n)
	}
	do(t, &s, (*Space).Undo, (*Space).Undo)
	do(t, &s, func(s *Space) error { return s.Decline(id) })
	says("link expired")
	do(t, &s, func(s *Space) error { return s.NewInvite(id) }, made, func(s *Space) error { return s.InviteWasOpened(id, "1") })
	do(t, &s, Do(SetExit(id, "relay")))

	// Publish leaves it out, Approve sends nothing but it.
	do(t, &s, Do(Rename("nas", "attic")))
	wantLines(t, s, "· nas name attic")
	after := reread(t, s)
	publish(t, &after)
	if v := after.View(Health{}); v.Machines != 5 || !node(t, after, Health{}, id).Waiting {
		t.Errorf("%d machines", v.Machines)
	}
	do(t, &s, func(s *Space) error { return s.Approve(id, now) })
	wantLines(t, s, "· nas name attic")
	v := s.View(Health{})
	if v.Machines != 6 || !v.Publishing || v.Version != 12 || v.Maps[0].Title != "laptop-2" || s.Maps[0].Network.Nodes[2].Name != "nas" {
		t.Errorf("%+v", v)
	}
	says = func(want string) {
		t.Helper()
		if n := node(t, s, Health{}, id); n.Network != want {
			t.Errorf("it says %q", n.Network)
		}
	}
	says("connecting")
	for _, act := range []Action{func(s *Space) error { return s.Publish(now) }, func(s *Space) error { return s.Approve(id, now) }} {
		if act(&s) == nil {
			t.Error("two maps at once")
		}
	}
	finish(t, &s)
	says("")
	if v := s.View(Health{}); v.Version != 13 || v.UpToDate != 6 || v.Publishing {
		t.Errorf("%+v", v)
	}
	whole(t, s.Maps[0].Network)
}

func TestADeviceOnlyJoinsThroughAPublishedServer(t *testing.T) {
	s := example.Small(now)
	id, server := add(t, &s, Device), add(t, &s, Server)
	do(t, &s, func(s *Space) error { return s.Pull(Physical, id, server) },
		func(s *Space) error { return s.InviteMade(id, "", now) }, func(s *Space) error { return s.InviteWasOpened(id, "1") })
	if err := s.Approve(id, now); reason(err) != "it has no link to a published server" {
		t.Error(err)
	}
	publish(t, &s)
	do(t, &s, func(s *Space) error { return s.Approve(id, now) })
}

func TestWhatWasTakenOutComesBackWhole(t *testing.T) {
	s := example.Small(now)
	do(t, &s, Do(Remove("relay")), func(s *Space) error { return s.TakeBack("node:relay") })
	wantLines(t, s)

	pair := Between("nas", "relay")
	do(t, &s, Do(RaiseTransport(pair, "udp")))
	publish(t, &s)
	do(t, &s, Do(Unlink(pair)), func(s *Space) error { return s.Pull(Physical, "nas", "relay") })
	wantLines(t, s)
}

func TestGoingBackKeepsWhoIsWaiting(t *testing.T) {
	s := example.Small(now)
	id := add(t, &s, Device)
	do(t, &s, func(s *Space) error { return s.Pull(Physical, id, "relay") }, Do(SetExit(id, "relay")), Do(Rename("nas", "attic")))
	for _, back := range []Action{(*Space).TakeAllBack, func(s *Space) error { return s.Restore(10) }} {
		do(t, &s, back)
		if n := node(t, s, Health{}, id); !n.Waiting || n.Exit != "relay" || n.Network != "making a link" {
			t.Errorf("%+v", n)
		}
	}
}

func TestAReplacementDoesNotMeetTheOldMachine(t *testing.T) {
	s := example.Small(now)
	do(t, &s, Do(Remove("desktop")))
	id := add(t, &s, Device)
	do(t, &s, Do(Rename(id, "desktop")), func(s *Space) error { return s.Pull(Physical, id, "relay") },
		func(s *Space) error { return s.InviteMade(id, "", now) }, func(s *Space) error { return s.InviteWasOpened(id, "1") })
	approve := func(s *Space) error { return s.Approve(id, now) }
	if err := approve(&s); reason(err) != "there would be two machines named desktop" {
		t.Error(err)
	}
	if err := s.TakeBack("node:desktop"); err == nil {
		t.Error("the old one is back beside it")
	}
	publish(t, &s)
	next := add(t, &s, Device)
	do(t, &s, approve)
	if was, now := s.Maps[2].Network.Nodes[1], s.Draft.Nodes[len(s.Draft.Nodes)-1]; now.ID != next || now.IPv4 == was.IPv4 {
		t.Errorf("%s has the address of %s, which may come back", now.Name, was.Name)
	}
}

func TestAnEarlierMap(t *testing.T) {
	s := example.Small(now)
	do(t, &s, func(s *Space) error { return s.Restore(10) })
	wantLines(t, s, "− desktop", "· no sites through relay")
	do(t, &s, (*Space).Undo)
	wantLines(t, s)
	do(t, &s, Do(Remove("desktop")))
	publish(t, &s)
	if s.Has["desktop"] != 0 {
		t.Error("a removed machine is still counted")
	}
	// it has been in before, so it needs no new link to come back
	do(t, &s, func(s *Space) error { return s.Restore(12) })
	if n := node(t, s, Health{}, "desktop"); n.Waiting || n.State != New {
		t.Errorf("%+v", n)
	}
	publish(t, &s)
	if v := s.View(Health{}); v.UpToDate != 5 || v.Version != 14 {
		t.Errorf("%+v", v)
	}
	if v := s.View(Health{}); v.CanUndo {
		t.Error("undo past a publish")
	}
}

func TestAMachineThatLostItsWayInStaysBehind(t *testing.T) {
	s := example.Small(now)
	do(t, &s, Do(Unlink(Between("nas", "relay-home"))))
	publish(t, &s)
	do(t, &s, Do(SetAddress("relay", "192.0.2.99")), func(s *Space) error { return s.Publish(now) })
	if behind := s.Behind(); !slices.Equal(behind, []NodeID{"laptop", "desktop", "relay-home"}) {
		t.Fatalf("%q", behind)
	}
	finish(t, &s)
	do(t, &s, Do(Rename("laptop", "mine")))
	publish(t, &s)
	if s.Has["nas"] != 13 || s.Has["relay"] != 13 || s.Has["laptop"] != 15 {
		t.Errorf("%v", s.Has)
	}
	do(t, &s, Do(SetAddress("relay", "198.51.100.7")))
	publish(t, &s)
	if s.Has["nas"] != 16 {
		t.Errorf("the way in is back: %v", s.Has)
	}
}

func TestTrouble(t *testing.T) {
	s := example.Small(now)
	silent := func(id NodeID) Health { return Health{Silent: map[NodeID]time.Time{id: now}} }
	link := func(h Health, id string) LinkView {
		links := s.View(h).Links
		return links[slices.IndexFunc(links, func(l LinkView) bool { return l.ID == id })]
	}

	v := s.View(silent("relay"))
	if len(v.Alarms) != 1 || v.Alarms[0].On != "relay" || !slices.Equal(v.Alarms[0].Affects, []string{"example.com", "example.org"}) || v.Online != 4 {
		t.Errorf("a server is silent: %+v", v.Alarms)
	}
	if l := link(silent("relay"), "nas~relay"); l.Trouble != Broken || l.Alone || l.Transports[0].Says != "no answer" {
		t.Errorf("%+v", l)
	}
	v = s.View(silent("nas"))
	if n := node(t, s, silent("nas"), "nas"); len(v.Alarms) != 0 || n.Trouble != Off || n.Network != "offline" || n.Since != now.UnixMilli() {
		t.Errorf("a device is switched off: %+v, %+v", v.Alarms, n)
	}
	if l := link(silent("nas"), "nas~relay"); l.Trouble != Off {
		t.Errorf("%+v", l)
	}

	both := silent("nas")
	both.Silent["relay"] = now
	if l := link(both, "nas~relay"); l.Trouble != Off {
		t.Errorf("a switched off device has no broken links: %+v", l)
	}

	h := Health{Down: map[Pair]time.Time{Between("nas", "relay-home"): now}}
	v = s.View(h)
	if len(v.Alarms) != 1 || v.Alarms[0].Name != "nas – relay-home" || v.Alarms[0].Affects[0] != "nas goes through relay" || !link(h, "nas~relay-home").Alone {
		t.Errorf("a link is down: %+v", v.Alarms)
	}
	off := reread(t, s)
	do(t, &off, Do(SwitchTransport(Between("nas", "relay"), "reality")), Do(SwitchTransport(Between("nas", "relay"), "udp")))
	publish(t, &off)
	if got := off.View(h).Alarms[0].Affects[0]; got != "nas is cut off" {
		t.Error("its other link is switched off: ", got)
	}
	do(t, &off, Do(Unlink(Between("nas", "relay-home"))))
	if cut := off.View(Health{}).CutOff; !slices.Equal(cut, []string{"nas"}) {
		t.Errorf("cut off %q", cut)
	}

	do(t, &off, Do(SetExit("nas", "relay-home")), Do(RemoveSite("relay", "example.com")), Do(RemoveSite("relay", "example.org")))
	publish(t, &off)
	if body, err := json.Marshal(off.View(silent("relay")).Alarms); err != nil || strings.Contains(string(body), "null") {
		t.Errorf("the page can't read %s, %v", body, err)
	}
	h.Down[Between("nas", "relay")] = now
	if got := s.View(h).Alarms[0].Affects[0]; got != "nas is cut off" {
		t.Error(got)
	}
}

func TestWhereTrafficLeaves(t *testing.T) {
	s := example.Small(now)
	for id, want := range map[NodeID]string{"nas": "via relay-home", "relay-home": "exit for 3", "relay": "exit for 3"} {
		if got := node(t, s, Health{}, id).Overlay; got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
	do(t, &s, Do(SetExit("nas", "relay")), Do(SetExit("laptop", "")), Do(RemoveSite("relay", "example.org")))
	for id, want := range map[NodeID]string{"nas": "via relay", "laptop": "no internet", "relay-home": "exit for 1", "relay": "exit for 1"} {
		if got := node(t, s, Health{}, id).Overlay; got != want {
			t.Errorf("%s: %q", id, got)
		}
	}
	v := s.View(Health{})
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

func TestPlaces(t *testing.T) {
	s := example.Large(now)
	v := s.View(Health{})
	if v.Machines != 28 || len(v.Links) != 54 {
		t.Fatalf("%d machines, %d links", v.Machines, len(v.Links))
	}
	do(t, &s, func(s *Space) error { return s.Move("nas", Place{X: 5, Y: 6}) }, Do(Remove("nas")))
	add(t, &s, Server)
	add(t, &s, Device)
	do(t, &s, (*Space).Arrange)
	seen := map[Place]NodeID{}
	for _, n := range s.Draft.Nodes {
		if other, taken := seen[s.Places[n.ID]]; taken {
			t.Errorf("%s and %s lie on each other", n.ID, other)
		}
		seen[s.Places[n.ID]] = n.ID
	}
	do(t, &s, (*Space).Undo, (*Space).Undo, (*Space).Undo)
	if n := node(t, s, Health{}, "nas"); n.X != 5 || n.Y != 6 {
		t.Errorf("it came back at %v, %v", n.X, n.Y)
	}
}
