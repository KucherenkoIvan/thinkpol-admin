package network_test

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	localapiv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/localapi/v1"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/example"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/thinkpol"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/begin"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/edit"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/setup"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/links"
)

// beginner is an admin whose space has nothing but its keys.
type beginner struct {
	*admin
	there *computer
	here  *example.Thinkpol
	*thinkpol.Machines
	begins *begin.Commands
	key    ports.RecoveryKey
}

func newBeginner(t *testing.T) *beginner {
	t.Helper()
	b := newNobody(t)
	b.begun()
	return b
}

// begun names the space and has its keys made.
func (b *beginner) begun() {
	b.t.Helper()
	t := b.t
	b.ok(b.there.Set("", ""))
	b.ok(b.begins.Name(t.Context(), "home"))
	var err error
	b.key, err = b.begins.RecoveryKey()
	b.ok(err)
	b.ok(b.begins.HaveRecoveryKey(b.key.Space))
	b.healthy(func(h domain.Health) bool { return h.Joins })
}

// newNobody has an empty folder, and a thinkpol that is in no space.
func newNobody(t *testing.T) *beginner {
	t.Helper()
	root, err := os.MkdirTemp("", "tp") // short: a socket's path has a limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	b, dir, socket := &beginner{there: &computer{Machine: example.MachineAt(root, "rented")}}, filepath.Join(root, "space"), example.Socket(filepath.Join(root, "api"))
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	here, srv, err := example.Listen(dir, socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(srv.Stop)
	conn, err := links.Dial(socket)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	b.here = here
	b.admin = newAdminIn(t, dir, localapiv1.NewLocalServiceClient(conn), func(string) ports.Shell { return b.there }, func(a *admin) ports.Machines {
		b.Machines = thinkpol.New(localapiv1.NewLocalServiceClient(conn), a, a.tell)
		return b.Machines
	})
	b.begins = begin.NewCommands(b.admin, b.admin, b.admin, b.Machines, b.edits, b.tell)
	t.Cleanup(b.Watch(false)) // a page is open
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() { _ = b.Run(ctx); close(ended) }()
	t.Cleanup(func() { stop(); <-ended })
	return b
}

func (b *beginner) healthy(is func(domain.Health) bool) {
	b.t.Helper()
	timeout := time.AfterFunc(20*time.Second, func() { h, _ := b.Health(b.t.Context()); panic(h) })
	defer timeout.Stop()
	for {
		if h, _ := b.Health(b.t.Context()); is(h) {
			return
		}
		<-b.told
	}
}

func inSpace(h domain.Health) bool { return !h.Joins && h.Self != "" }

// drawn is all but Publish: one machine, and this computer with its traffic through it.
func (b *beginner) drawn() (server domain.NodeID) {
	b.t.Helper()
	b.ok(b.setups.SetUp(b.t.Context(), b.asked("root@rented")))
	server = b.until(func(v setup.MachineView) bool { return v.Card == "ready" }).Node
	b.ok(b.begins.AddComputer(b.t.Context(), domain.Switches{Tunnel: true}))
	b.link(server)
	b.ok(b.edits.Act(b.t.Context(), domain.Do(domain.SetExit(b.node("laptop"), server))))
	return server
}

// Once this computer has the map its traffic may go nowhere but through the machine.
func TestTheFirstMapComesHereLast(t *testing.T) {
	b := newBeginner(t)
	server := b.drawn()
	var early atomic.Bool
	b.out.asked = func() { // the last step there
		if h, _ := b.Health(t.Context()); !h.Joins || b.here.Handed > 0 {
			early.Store(true)
		}
	}
	b.publish()
	b.healthy(inSpace)
	if early.Load() {
		t.Error("this computer had the map before the machine answered")
	}
	b.until(idle)
	trust, err := devmap.ReadTrust(filepath.Join(b.dir, "keys", devmap.TrustFile))
	b.ok(err)
	if section, err := b.there.MapThere(trust); err != nil || len(section.Inbound) != 1 {
		t.Errorf("the map there: %v, %+v", err, section)
	}
	own, err := b.here.Section("")
	if err != nil || !own.Node.Tunnel || own.Node.LAN || len(own.Links) != 1 || own.Links[0].Peer.String() != string(server) {
		t.Errorf("the map here: %v, %+v", err, own)
	}
	if len(b.space().Maps) != 1 || b.here.Handed != 1 {
		t.Errorf("%d maps, %d handed in", len(b.space().Maps), b.here.Handed)
	}
}

// A space made here has no default exit node.
func TestADeviceGetsTheTunnelThroughTheOnlyWayOut(t *testing.T) {
	b := newBeginner(t)
	server := b.drawn()
	b.ok(b.edits.Act(t.Context(), domain.Do(domain.Rename(server, "relay"))))
	b.publish()
	b.healthy(func(h domain.Health) bool { return inSpace(h) && h.Builds[server] == b.space().Last().Last })
	var device domain.NodeID
	b.ok(b.edits.Act(t.Context(), edit.Add(nil, &device)))
	b.ok(b.edits.Pull(t.Context(), domain.Physical, device, server))
	invite := b.space().Draft.Node(device).Invite
	var k keyfile.NodeKeys // the servers that Ask plays have theirs in the folder
	b.ok(json.Unmarshal([]byte(b.there.Keys()), &k))
	b.ok(os.WriteFile(filepath.Join(b.dir, "keys", keyfile.NodeKeyFile("relay")), []byte(keyfile.NodeKey().Text("", map[keyfile.Field]string{
		keyfile.NodeID(): k.ID.String(), keyfile.MapPrivateKey(): hex.EncodeToString(k.Map[:]), keyfile.WireGuardPrivateKey(): hex.EncodeToString(k.WireGuard[:]),
	})), 0o600))
	code, err := b.here.Ask(invite.URL)
	b.ok(err)
	b.healthy(func(h domain.Health) bool { return h.Requests[string(invite.Place)].Tunnel })
	b.ok(b.edits.Approve(t.Context(), device, code, domain.Switches{LAN: true, Tunnel: true}))
	if n := b.space().Last().Network.Node(b.node("laptop-2")); n == nil || !n.Tunnel || n.ExitNode != server {
		t.Errorf("it is in the map as %+v", n)
	}
}

// A link that nobody has a use for just now is no trouble.
func TestASuspendedLinkIsNotDown(t *testing.T) {
	b := newBeginner(t)
	server := b.drawn()
	link := domain.Between(b.node("laptop"), server)
	b.ok(b.edits.Act(t.Context(), domain.Do(domain.SetSuspend(link, "true"))))
	b.publish()
	b.healthy(inSpace)
	if h, _ := b.Health(t.Context()); len(h.Links) != 1 || !h.Links[link].Up {
		t.Errorf("%+v", h.Links)
	}
}

// What a space without a map has as defaults is in the first one, and on the nodes added
// before and after a change as each was added.
func TestTheDefaultsOfANewSpace(t *testing.T) {
	b := newBeginner(t)
	set := func(key, value string) {
		t.Helper()
		b.ok(b.edits.Act(t.Context(), domain.Do(domain.SetDefault("", key, value))))
	}
	for _, on := range []string{"relay", "egress", "lan", "tunnel"} {
		set(on, "on")
	}
	set("kill_switch", "on")
	set("link_redial_interval_ms", "500")
	set("transports.p2p.idle_check", "30s-1m") // no link has it yet
	// with the first two on, a machine reached over SSH is taken for a server
	bare := b.bare()
	if got := b.space().Machines[bare].Picked; got != (domain.Switches{Relay: true, Egress: true}) {
		t.Errorf("a machine has %+v", got)
	}
	set("relay", "off")
	set("egress", "")
	if got := b.space().Machines[bare].Picked; got != (domain.Switches{Relay: true, Egress: true}) {
		t.Errorf("a changed default left a machine with %+v", got)
	}
	next := b.bare()
	if got := b.space().Machines[next].Picked; got != (domain.Switches{LAN: true}) {
		t.Errorf("the next machine has %+v", got)
	}
	set("tunnel", "off")
	// a device's switches are those that it asks for as it joins
	var device domain.NodeID
	b.ok(b.edits.Act(t.Context(), edit.Add(nil, &device)))
	if got := b.space().Draft.Node(device).Switches; got != (domain.Switches{Tunnel: true}) {
		t.Errorf("a device has %+v", got)
	}
	set("tunnel", "")
	set("lan", "")
	b.ok(b.edits.Act(t.Context(), (*domain.Space).TakeAllBack))
	if s := b.space(); len(domain.Changes(domain.Network{}, s.Draft)) > 0 || !strings.Contains(s.Text, "kill_switch: true") {
		t.Errorf("all taken back:\n%s", s.Text)
	}

	for _, n := range b.space().Draft.Nodes {
		b.ok(b.edits.Act(t.Context(), domain.Do(domain.Remove(n.ID))))
	}
	b.drawn()
	for _, c := range domain.Changes(domain.Network{}, b.space().Draft) {
		if c.What == domain.DefaultChange {
			t.Errorf("before the first map the list has %s", c.ID())
		}
	}
	b.publish()
	b.healthy(inSpace)
	own, err := b.here.Section("")
	if d := own.Node.Defaults; err != nil || d.KillSwitch == nil || !*d.KillSwitch || d.RedialInterval == nil {
		t.Errorf("%v, %+v", err, d)
	}
	trust, err := devmap.ReadTrust(filepath.Join(b.dir, "keys", devmap.TrustFile))
	b.ok(err)
	if there, err := b.there.MapThere(trust); err != nil || there.Node.Defaults.KillSwitch != nil || there.Node.Defaults.RedialInterval == nil {
		t.Errorf("%v, %+v", err, there.Node.Defaults)
	}
}

func TestAFirstPublishThatIsCutOff(t *testing.T) {
	b := newBeginner(t)
	b.drawn()
	b.there.fails = &ports.ShellError{Kind: ports.NotReached}
	b.publish()
	b.stage(setup.Stopped)
	if h, _ := b.Health(t.Context()); !h.Joins {
		t.Fatal("this computer has the map, and the machine doesn't")
	}
	maps := len(b.space().Maps)
	b.there.fails = nil
	b.publish() // Send, on the page
	b.healthy(inSpace)
	if now := len(b.space().Maps); now != maps {
		t.Errorf("sent again, there are %d maps and not %d", now, maps)
	}
}

// Set up goes on by itself too, up to this computer.
func TestSetUpEndsAFirstPublishThatWasCutOff(t *testing.T) {
	b := newBeginner(t)
	server := b.drawn()
	b.there.fails = &ports.ShellError{Kind: ports.NotReached}
	b.publish()
	b.stage(setup.Stopped)
	b.there.fails = nil
	b.ok(b.setups.SetUp(t.Context(), server))
	b.healthy(inSpace)
}

// A map that isn't out yet is no reason to send it: what was changed since goes with the
// next one, which every machine needs again.
func TestTheFirstMapIsChangedBeforeItIsOut(t *testing.T) {
	b := newBeginner(t)
	server := b.drawn()
	b.here.Refuse(true)
	b.publish()
	b.until(idle)
	b.ok(b.edits.Act(t.Context(), domain.Do(domain.SetExit(b.node("laptop"), ""))))
	b.here.Refuse(false)
	b.publish()
	b.healthy(inSpace)
	state := b.space()
	if len(state.Maps) != 2 || state.Machines[server].HasMap != state.Last().Last {
		t.Errorf("%d maps, the machine has %d, the last is %d", len(state.Maps), state.Machines[server].HasMap, state.Last().Last)
	}
}

func TestThisComputerLostItsKeys(t *testing.T) {
	b := newBeginner(t)
	b.drawn()
	b.here.Forget() // thinkpol was installed anew
	b.publish()
	b.until(idle)
	if err := b.edits.Publish(t.Context(), false); !strings.Contains(reason(err), "remove it and add it again") {
		t.Fatal(reason(err))
	}
	b.ok(b.edits.Act(t.Context(), domain.Do(domain.Remove(b.node("laptop")))))
	b.ok(b.begins.AddComputer(t.Context(), domain.Switches{LAN: true}))
	state := b.space()
	b.ok(b.edits.Pull(t.Context(), domain.Physical, state.Computer, b.node("rented")))
	b.publish()
	b.healthy(inSpace)
	if h, _ := b.Health(t.Context()); h.Self != state.Computer {
		t.Errorf("this computer is %s, not %s", h.Self, state.Computer)
	}
}

// Thinkpol was installed anew before there was a map: the file of its first keys is still there.
func TestThisComputerIsAddedWithOtherKeys(t *testing.T) {
	b := newBeginner(t)
	b.ok(b.begins.AddComputer(t.Context(), domain.Switches{LAN: true}))
	b.ok(b.edits.Act(t.Context(), domain.Do(domain.Remove(b.node("laptop")))))
	b.here.Forget()
	b.ok(b.begins.AddComputer(t.Context(), domain.Switches{LAN: true}))
	state := b.space()
	if len(state.Draft.Nodes) != 1 || state.Draft.Nodes[0].ID != state.Computer {
		t.Errorf("%+v, this computer is %s", state.Draft.Nodes, state.Computer)
	}
}

// The app was cut off when it had kept what the map is built from, and not the map yet.
func TestABuildThatWasCutOff(t *testing.T) {
	b := newBeginner(t)
	b.drawn()
	b.there.fails = &ports.ShellError{Kind: ports.NotReached}
	b.publish()
	b.stage(setup.Stopped)
	b.there.fails = nil
	b.ok(os.Remove(filepath.Join(b.dir, "map.bin")))
	b.publish()
	b.healthy(inSpace)
}

// Nothing here is a server: a second computer comes in through this one.
func TestASpaceWithoutAServer(t *testing.T) {
	b := newBeginner(t)
	b.here.Allow(false)
	b.twoHomes()
}

// added is a device that is linked to nothing.
func (b *beginner) added() (id domain.NodeID) {
	b.t.Helper()
	b.ok(b.edits.Act(b.t.Context(), edit.Add(nil, &id)))
	return id
}

func (b *beginner) twoHomes() {
	t := b.t
	act := func(says string, a domain.Action) {
		t.Helper()
		if err := b.edits.Act(t.Context(), a); err != nil && reason(err) != says || err == nil && says != "" {
			t.Fatalf("%v, not %q", err, says)
		}
	}
	pull := func(says string, device domain.NodeID) {
		t.Helper()
		if err := b.edits.Pull(t.Context(), domain.Physical, device, b.node("laptop")); err != nil && !strings.Contains(reason(err), says) || err == nil && says != "" {
			t.Fatalf("%v, not %q", err, says)
		}
	}
	b.ok(b.begins.AddComputer(t.Context(), domain.Switches{Tunnel: true}))
	me := b.node("laptop")
	press := func(name domain.Switch) domain.Action { return domain.Do(domain.SwitchHere(me, name)) }
	act("ingress needs lan", press("ingress"))
	act("", press("lan"))
	act("relay needs ingress", press("relay"))
	act("", press("ingress"))
	act("ingress needs lan", press("lan"))
	var device domain.NodeID
	act("", edit.Add(nil, &device))
	pull("turn both on", device)
	act("", domain.Do(domain.SetDefault("", "stun", "on")))
	pull("turn both on", device)
	act("", domain.Do(domain.SetDefault("", "nostr", "on")))
	pull("publish", device) // nobody has the ingress yet
	b.publish()
	b.healthy(func(h domain.Health) bool { return inSpace(h) && h.Refuses.Ingress })
	if h, _ := b.Health(t.Context()); !strings.Contains(h.Allow, "tpol config allow +ingress") || strings.Contains(h.Allow, "relay") {
		t.Errorf("to run here: %q", h.Allow)
	}
	pull("doesn't allow ingress", device)
	b.here.Allow(true)
	b.healthy(func(h domain.Health) bool { return h.Allow == "" })
	pull("", device)
	b.healthy(func(h domain.Health) bool { return h.Builds[me] == b.space().Last().Last })
	act("", domain.Do(domain.SetDefault("", "stun", "")))
	if err := b.edits.Publish(t.Context(), true); reason(err) != "laptop-2 is still to join at laptop" {
		t.Errorf("a map that ends a link in use: %q", reason(err))
	}
	act("", (*domain.Space).Undo)
	act("devices are still linked to laptop", press("ingress"))
	canvas, err := b.Canvas(t.Context(), ddd.NoTransaction)
	b.ok(err)
	for _, s := range edit.NewView(canvas, domain.Health{}, time.Now()).Nodes[0].Switches {
		if s.Name == "ingress" && (!s.On || s.Cant != "devices are still linked to laptop") {
			t.Errorf("%+v", s)
		}
	}
	b.here.Off()
	b.healthy(func(h domain.Health) bool { return h.Problem != "" })
	for what, err := range map[string]error{
		"pull": b.edits.Pull(t.Context(), domain.Physical, b.added(), me), "new invite": b.edits.NewInvite(t.Context(), device),
		"approve": b.edits.Approve(t.Context(), device, "", domain.Switches{LAN: true}), "decline": b.edits.Decline(t.Context(), device),
		"remove": b.edits.Cut(t.Context(), domain.Remove(device)), "publish": b.edits.Publish(t.Context(), false),
	} {
		if reason(err) != "this computer isn't connected" {
			t.Errorf("%s: %v", what, reason(err))
		}
	}
	act("", (*domain.Space).Undo)
	b.here.Up()
	b.healthy(func(h domain.Health) bool { return h.Builds[me] == b.space().Last().Last })
	invite := b.space().Draft.Node(device).Invite
	if invite == nil || invite.URL == "" {
		t.Fatalf("no link: %+v", invite)
	}
	code, err := b.here.Ask(invite.URL) // as its own thinkpol would
	b.ok(err)
	b.healthy(func(h domain.Health) bool {
		return h.Requests[string(invite.Place)] == domain.JoinRequest{Code: code, LAN: true, Tunnel: true}
	})
	if err := b.edits.Approve(t.Context(), device, code, domain.Switches{}); reason(err) != "switch one on" {
		t.Errorf("approved with nothing on: %v", reason(err))
	}
	if err := b.edits.Approve(t.Context(), device, code, domain.Switches{LAN: true, Tunnel: true}); err == nil {
		t.Error("a tunnel that leads nowhere")
	}
	b.ok(b.edits.Approve(t.Context(), device, code, domain.Switches{LAN: true}))
	own, err := b.here.Section("")
	if err != nil || len(own.Inbound) != 1 {
		t.Fatalf("the map here: %v, %+v", err, own)
	}
	if n := b.space().Draft.Node(b.node("laptop-2")); n.Tunnel || !n.LAN {
		t.Errorf("the second computer has %+v", n.Switches)
	}

	ahead := func() edit.View {
		t.Helper()
		canvas, err := b.Canvas(t.Context(), ddd.NoTransaction)
		b.ok(err)
		return edit.NewView(canvas, domain.Health{}, time.Now())
	}
	for _, outside := range []string{"stun", "nostr"} { // it would never hear of the next map
		act("", domain.Do(domain.SetDefault("", outside, "")))
		if ahead().CantBuild == "" {
			t.Errorf("a map without %s, which the second computer comes in by", outside)
		}
		act("", (*domain.Space).Undo)
	}
	act("devices are still linked to laptop", press("ingress"))
	act("", domain.Do(domain.Unlink(domain.Between(me, b.node("laptop-2")))))
	act("", press("ingress"))
	if v := ahead(); v.CantBuild != "" || !slices.Equal(v.CutOff, []string{"laptop-2"}) {
		t.Errorf("without its link: cut off %q, %q", v.CutOff, v.CantBuild)
	}
}

// It is in another space as this one begins, and leaves it for this one with the first map.
func TestThisComputerRunsAnotherSpace(t *testing.T) {
	b := newNobody(t)
	b.here.Elsewhere(true)
	b.begun()
	b.ok(b.begins.AddComputer(t.Context(), domain.Switches{LAN: true}))
	b.publish()
	b.healthy(inSpace)

	b.here.Elsewhere(true)
	b.healthy(func(h domain.Health) bool { return strings.HasSuffix(h.Problem, "switch to home") })
	b.ok(b.edits.Act(t.Context(), domain.Do(domain.Rename(b.node("laptop"), "desk"))))
	if err := b.edits.Publish(t.Context(), false); !strings.Contains(reason(err), "switch to home") {
		t.Errorf("published: %v", err)
	}
	b.here.Elsewhere(false)
	b.healthy(inSpace)
	b.publish()
}

func TestNoInviteFromOutsideTheSpace(t *testing.T) {
	b := newBeginner(t)
	server := b.drawn()
	b.publish()
	b.healthy(inSpace)
	var device domain.NodeID
	b.ok(b.edits.Act(t.Context(), edit.Add(nil, &device)))
	b.here.Forget()
	b.healthy(func(h domain.Health) bool { return h.Joins })
	began := time.Now()
	if err := b.edits.Pull(t.Context(), domain.Physical, device, server); reason(err) == "" || time.Since(began) > 5*time.Second {
		t.Errorf("after %v: %v", time.Since(began), err)
	}
}
