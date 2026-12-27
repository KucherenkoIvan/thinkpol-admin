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
}

func newBeginner(t *testing.T) *beginner {
	t.Helper()
	root, err := os.MkdirTemp("", "tp") // short: a socket's path has a limit
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	b, dir, socket := &beginner{there: &computer{Machine: example.MachineAt(root, "rented")}}, filepath.Join(root, "space"), filepath.Join(root, "api")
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

	b.ok(b.there.Set("", ""))
	b.ok(b.begins.Name(t.Context(), "home"))
	key, err := b.begins.RecoveryKey()
	b.ok(err)
	b.ok(b.begins.HaveRecoveryKey(key.Space))
	b.healthy(func(h domain.Health) bool { return h.NoSpace })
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
