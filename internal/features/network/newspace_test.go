package network_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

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
	b.ok(b.there.Set("", ""))
	b.ok(b.begins.Name(t.Context(), "home"))
	var err error
	b.key, err = b.begins.RecoveryKey()
	b.ok(err)
	b.ok(b.begins.HaveRecoveryKey(b.key.Space))
	b.healthy(func(h domain.Health) bool { return h.NoSpace })
	return b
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
	b.admin = newAdminIn(t, dir, func(string) ports.Shell { return b.there }, func(a *admin) ports.Machines {
		b.Machines = thinkpol.New(localapiv1.NewLocalServiceClient(conn), a, a.tell)
		return b.Machines
	})
	b.begins = begin.NewCommands(b.admin, b.admin, b.admin, b.Machines, b.edits, b.tell)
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

func inSpace(h domain.Health) bool { return !h.NoSpace && h.Self != "" }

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
		if h, _ := b.Health(t.Context()); !h.NoSpace || b.here.Handed > 0 {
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
	// LAN and tunnel don't run beside the first two on a machine reached over SSH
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
	if h, _ := b.Health(t.Context()); !h.NoSpace {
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
