package network_test

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	localapiv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/localapi/v1"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/example"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/folder"
	sqliteadapter "github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/sqlite"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/ssh"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/edit"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/setup"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/shared/infra/storage"
)

func TestMain(m *testing.M) {
	example.StandIn()
	os.Exit(m.Run())
}

// admin has a space, and sets machines up for it.
type admin struct {
	t   *testing.T
	dir string
	*folder.Folder
	edits  *edit.Commands
	setups *setup.Commands
	views  *setup.Queries
	told   chan struct{}
	out    *outside
	// published is the last event of a map.
	published ddd.DomainEvent
}

// The network where a machine is: nothing keeps its port from others.
type outside struct {
	closed atomic.Bool
	asked  func() // how it answers
}

func (o *outside) Reached(context.Context, netip.AddrPort) bool { return !o.closed.Load() }

func (o *outside) AnswersAs(context.Context, netip.AddrPort, string) error {
	if o.asked != nil {
		o.asked()
	}
	return nil
}

type binaries struct{}

func (binaries) Thinkpol(arch string) ([]byte, error) { return []byte("thinkpol for " + arch), nil }

// alone has nobody to send maps to: they are out once they are built.
type alone struct{ a *admin }

func (o alone) Health(context.Context) (domain.Health, error) {
	return domain.Health{Self: o.a.node("laptop")}, nil
}
func (alone) Watch(bool) func() { return func() {} }
func (alone) Samples(context.Context, domain.Pair) ([]float64, error) {
	return nil, nil
}
func (alone) MakeKeys(context.Context) ([]byte, error) { return nil, nil }
func (alone) Send(context.Context) error               { return nil }
func (alone) Sent()                                    {}

// tell has until look again.
func (a *admin) tell() {
	select {
	case a.told <- struct{}{}:
	default:
	}
}

// Publish is where the space's changes are told.
func (a *admin) Publish(ctx context.Context, tx ddd.Transaction, events ...ddd.DomainEvent) error {
	for _, e := range events {
		if e.EventName() == domain.MapPublishedEventName {
			a.published = e
		}
	}
	ddd.AfterCommit(ctx, tx, func(context.Context) { a.tell() })
	return nil
}

func newAdmin(t *testing.T, shell func(dir string) ports.Shell) *admin {
	t.Helper()
	dir := t.TempDir()
	if err := example.New(dir, example.Spec); err != nil {
		t.Fatal(err)
	}
	return newAdminIn(t, dir, nil, shell, func(a *admin) ports.Machines { return alone{a} })
}

func newAdminIn(t *testing.T, dir string, api localapiv1.LocalServiceClient, shell func(dir string) ports.Shell, here func(*admin) ports.Machines) *admin {
	t.Helper()
	a := &admin{t: t, dir: dir, told: make(chan struct{}, 1), out: &outside{}}
	db, err := storage.Open(t.Context(), filepath.Join(a.dir, "tpol-admin.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if a.Folder, err = folder.New(a.dir, sqliteadapter.New(db), api); err != nil {
		t.Fatal(err)
	}
	a.edits = edit.NewCommands(db, a, a, here(a), a)
	a.setups = setup.NewCommands(a, a.edits, shell(a.dir), a, binaries{}, a.out, a.tell)
	a.views = setup.NewQueries(a, a.setups)
	ctx, stop := context.WithCancel(context.Background())
	ended := make(chan struct{})
	go func() { _ = a.setups.Run(ctx); close(ended) }()
	t.Cleanup(func() { stop(); <-ended })
	return a
}

func (a *admin) ok(err error) {
	a.t.Helper()
	if err != nil {
		a.t.Fatal(reason(err))
	}
}

func reason(err error) string {
	var r *domain.Refusal
	if errors.As(err, &r) {
		return r.Reason
	}
	var f *domain.Failure
	if errors.As(err, &f) {
		return f.Reason
	}
	return fmt.Sprint(err)
}

func (a *admin) space() domain.SpaceSnapshot {
	a.t.Helper()
	s, err := a.Get(context.Background(), ddd.NoTransaction)
	a.ok(err)
	return s.Snapshot()
}

func (a *admin) node(name string) domain.NodeID {
	a.t.Helper()
	nodes := a.space().Draft.Nodes
	return nodes[slices.IndexFunc(nodes, func(n domain.Node) bool { return n.Name == name })].ID
}

func (a *admin) machines() []setup.MachineView {
	a.t.Helper()
	all, err := a.views.Machines(context.Background())
	a.ok(err)
	return all
}

// until waits for the machine added last to be as wanted.
func (a *admin) until(is func(setup.MachineView) bool) setup.MachineView {
	a.t.Helper()
	_, _, line, _ := runtime.Caller(1)
	timeout := time.AfterFunc(20*time.Second, func() { panic(fmt.Sprintf("line %d: it never came, there is %+v", line, a.machines())) })
	defer timeout.Stop()
	for {
		if all := a.machines(); len(all) > 0 && is(all[len(all)-1]) {
			return all[len(all)-1]
		}
		<-a.told
	}
}

func (a *admin) stage(want setup.Stage) setup.MachineView {
	a.t.Helper()
	return a.until(func(v setup.MachineView) bool { return v.Stage == want })
}

func (a *admin) bare() domain.NodeID {
	a.t.Helper()
	var id domain.NodeID
	a.ok(a.edits.Act(a.t.Context(), edit.AddMachine(nil, &id)))
	return id
}

// connected has looked at the machine.
func (a *admin) connected(address string) domain.NodeID {
	a.t.Helper()
	id := a.bare()
	a.ok(a.setups.Connect(a.t.Context(), id, address))
	a.stage(setup.Found)
	return id
}

func (a *admin) pick(id domain.NodeID, names ...domain.Switch) {
	a.t.Helper()
	for _, name := range names {
		a.ok(a.setups.Switch(a.t.Context(), id, name))
	}
}

func canSetUp(v setup.MachineView) bool { return v.CanSetUp }

// asked is a machine found and told all, to be set up as a server.
func (a *admin) asked(address string) domain.NodeID {
	a.t.Helper()
	id := a.connected(address)
	a.pick(id, "ingress", "relay", "egress")
	a.ok(a.setups.Set(a.t.Context(), id, domain.SetSite("www.example.net")))
	a.until(canSetUp)
	return id
}

func (a *admin) publish() {
	a.t.Helper()
	a.ok(a.edits.Publish(a.t.Context(), true))
	a.ok(a.setups.Published(a.t.Context(), a.published))
}

// link has a device reach the node.
func (a *admin) link(id domain.NodeID) {
	a.t.Helper()
	a.ok(a.edits.Pull(a.t.Context(), domain.Physical, a.node("laptop"), id))
}

func idle(v setup.MachineView) bool { return v.Stage == setup.Idle }

// computer runs the commands on the stand-in for a machine without an ssh between, and
// breaks the connection at one of them: before it runs, or after.
type computer struct {
	example.Machine
	ran, cut int
	after    bool
	fails    error
	others   map[string]example.Machine // by address, beside this one
	off      string                     // the address of one that doesn't answer
}

func (c *computer) Addresses() []string                          { return nil }
func (c *computer) Accept(context.Context, string, string) error { return nil }

func (c *computer) Run(_ context.Context, address string, command ports.Command) (string, error) {
	if c.fails != nil {
		return "", c.fails
	}
	if address == c.off {
		return "", &ports.ShellError{Kind: ports.NotReached}
	}
	if c.ran++; c.ran == c.cut && !c.after {
		return "", &ports.ShellError{Kind: ports.NotReached}
	}
	m, other := c.others[address]
	if !other {
		m = c.Machine
	}
	out, err := m.Run(command.Script, command.Args, command.Input)
	if c.ran == c.cut {
		return "", &ports.ShellError{Kind: ports.NotReached}
	}
	if err != nil {
		err = &ports.ShellError{Kind: ports.CommandFailed, Says: err.Error()}
	}
	return out, err
}

func newComputer(t *testing.T) (*computer, *admin) {
	t.Helper()
	c := &computer{}
	return c, newAdmin(t, func(dir string) ports.Shell {
		c.Machine = example.MachineAt(dir, "rented")
		if err := c.Set("", ""); err != nil {
			t.Fatal(err)
		}
		return c
	})
}

func TestAMachineBecomesANodeOverSSH(t *testing.T) {
	var there example.SSH
	a := newAdmin(t, func(dir string) (shell ports.Shell) {
		var err error
		if there, err = example.Machines(dir); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", there.Path)
		s := ssh.New(there.Config, filepath.Join(dir, "known_hosts"))
		t.Cleanup(s.Close)
		return s
	})
	m := example.MachineAt(a.dir, "rented")
	if known := a.views.Addresses(); !slices.Contains(known, "rented") {
		t.Errorf("offered: %q", known)
	}
	bare := a.asked("root@rented")
	if m.Changes() != "/var/lib/thinkpol-setup/thinkpol" {
		t.Errorf("the look changed %q", m.Changes())
	}
	if n := a.space(); len(domain.Changes(n.Maps[0].Network, n.Draft)) > 0 {
		t.Error("a machine that isn't set up is in the list of changes")
	}
	a.ok(a.setups.SetUp(t.Context(), bare))
	v := a.until(func(v setup.MachineView) bool { return v.Card == "ready" })

	node := a.space().Draft.Node(v.Node)
	at := netip.MustParseAddr("203.0.113.5")
	want := domain.Node{ID: v.Node, Name: "rented", IPv4: node.IPv4, ClosedOff: true, Icon: "server", Switches: domain.Switches{Ingress: true, Relay: true, Egress: true},
		Endpoints: []domain.Endpoint{{Transport: "reality", Addr: at, Port: 443}}, Camouflage: "www.example.net", Target: netip.MustParseAddrPort("192.0.2.80:443"),
		Defaults: node.Defaults}
	if fmt.Sprintf("%+v", *node) != fmt.Sprintf("%+v", want) {
		t.Errorf("the draft has\n%+v\nand not\n%+v", *node, want)
	}
	if m.Allowed() != "egress,ingress,relay" {
		t.Errorf("config.json allows %q", m.Allowed())
	}

	a.link(v.Node)
	a.publish()
	v = a.until(func(v setup.MachineView) bool { return v.Stage == setup.Stopped || idle(v) && v.Card == "" })
	if v.Stage == setup.Stopped {
		t.Fatalf("%+v", v)
	}
	trust, err := devmap.ReadTrust(filepath.Join(a.dir, "keys", devmap.TrustFile))
	a.ok(err)
	if section, err := m.MapThere(trust); err != nil || len(section.Inbound) != 1 {
		t.Errorf("the map there: %v, %+v", err, section)
	}

	before := m.Changes()
	a.ok(a.setups.SetUp(t.Context(), v.Node))
	a.until(idle)
	if m.Changes() != before {
		t.Errorf("set up again, it changed %q", strings.TrimPrefix(m.Changes(), before))
	}
	noSecrets(t, filepath.Join(a.dir, "keys"), m.Log())
}

var long = regexp.MustCompile(`[A-Za-z0-9+/=_-]{32,}`)

// noSecrets looks for the keys in all that ssh was given, in every way to write them.
func noSecrets(t *testing.T, keys, sent string) {
	t.Helper()
	files, err := os.ReadDir(keys)
	if err != nil {
		t.Fatal(err)
	}
	public, secret := "", map[string]string{}
	for _, f := range files {
		if f.IsDir() {
			continue // maps that are out
		}
		text, err := os.ReadFile(filepath.Join(keys, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(f.Name(), ".pub") {
			public += string(text)
			continue
		}
		for _, value := range long.FindAllString(string(text), -1) {
			secret[value] = f.Name()
		}
	}
	found := 0
	for value, file := range secret {
		if strings.Contains(public, value) {
			continue
		}
		found++
		ways := []string{value}
		for _, code := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
			if raw, err := code.DecodeString(value); err == nil {
				ways = append(ways, string(raw), hex.EncodeToString(raw), base64.StdEncoding.EncodeToString(raw), base64.RawURLEncoding.EncodeToString(raw))
			}
		}
		for _, way := range ways {
			if strings.Contains(sent, way) {
				t.Errorf("a key of %s went to the machine", file)
			}
		}
	}
	if found < 7 { // the space's, the recovery key and one of each node
		t.Errorf("only %d keys were looked for", found)
	}
}

// Wherever the connection breaks, going on makes the same node of the machine.
func TestASetUpCutOffAnywhereGoesOn(t *testing.T) {
	for _, after := range []bool{false, true} {
		t.Run(fmt.Sprint("after the command: ", after), func(t *testing.T) {
			t.Parallel()
			for cut := 1; ; cut++ {
				c, a := newComputer(t)
				id := a.asked("root@rented")
				c.ran, c.cut, c.after = 0, cut, after
				a.ok(a.setups.SetUp(t.Context(), id))
				resting := func(v setup.MachineView) bool { return v.Stage != setup.SettingUp && v.Stage != setup.Connecting }
				v := a.until(resting)
				whole := c.ran < cut
				if !whole {
					if v.Card == "ready" && c.Allowed() != "egress,ingress,relay" {
						t.Errorf("cut off at command %d, it is said to be ready", cut)
					}
					if live := a.space(); v.Stage != setup.Refused && v.Bare && len(live.Draft.Nodes) != 6 {
						t.Errorf("cut off at command %d, the draft has %d nodes", cut, len(live.Draft.Nodes))
					}
					if v.Stage == setup.Refused {
						a.ok(a.setups.Connect(t.Context(), v.Node, "root@rented"))
						a.until(canSetUp)
					}
					keys := c.Keys()
					a.ok(a.setups.SetUp(t.Context(), v.Node))
					if v = a.until(resting); v.Card != "ready" {
						t.Fatalf("cut off at command %d, it goes on to %+v", cut, v)
					}
					if keys != "" && keys != c.Keys() {
						t.Errorf("cut off at command %d, it has other keys now", cut)
					}
				}
				c.cut = 0
				a.link(v.Node)
				a.publish()
				if v = a.until(resting); v.Card != "" {
					t.Fatalf("cut off at command %d, with the map it is %+v", cut, v)
				}
				if n := len(a.space().Draft.Nodes); n != 6 || c.Allowed() != "egress,ingress,relay" {
					t.Errorf("cut off at command %d: %d nodes, allows %q", cut, n, c.Allowed())
				}
				if whole {
					if cut < 10 {
						t.Errorf("it took only %d commands", cut)
					}
					return
				}
			}
		})
	}
}

// The first map is what makes a machine listen: it is tried again until it is there.
func TestAFirstMapThatWasCutOff(t *testing.T) {
	c, a := newComputer(t)
	a.ok(a.setups.SetUp(t.Context(), a.asked("root@rented")))
	v := a.until(func(v setup.MachineView) bool { return v.Card == "ready" })
	a.out.asked = func() {
		if a.space().Machines[v.Node].HasMap == 0 {
			t.Error("it isn't kept that the map is there until the machine is reached from here")
		}
	}
	for cut := 1; ; cut++ {
		c.ran, c.cut, c.after = 0, cut, cut%2 == 0
		if cut == 1 {
			a.link(v.Node)
			a.publish()
		} else {
			a.ok(a.setups.SetUp(t.Context(), v.Node))
		}
		v = a.until(func(v setup.MachineView) bool { return v.Stage != setup.SettingUp })
		if c.ran < cut {
			break
		}
		if a.space().Machines[v.Node].HasMap > 0 && !strings.Contains(c.Changes(), "runs-map") {
			t.Fatalf("cut off at command %d, it is taken for one with a map", cut-1)
		}
		if v.Card == "" && !strings.Contains(c.Changes(), "runs-map") {
			t.Fatalf("cut off at command %d, it is said to run", cut)
		}
	}
	if v.Card != "" || !strings.Contains(c.Changes(), "runs-map") {
		t.Errorf("%+v, %s", v, c.Changes())
	}
}

func TestRepairMakesNoNewKeys(t *testing.T) {
	c, a := newComputer(t)
	a.ok(a.setups.SetUp(t.Context(), a.asked("root@rented")))
	v := a.until(func(v setup.MachineView) bool { return v.Card == "ready" })
	if err := os.Remove(c.KeyFile()); err != nil {
		t.Fatal(err)
	}
	a.ok(a.setups.SetUp(t.Context(), v.Node))
	v = a.stage(setup.Stopped)
	if i := slices.IndexFunc(v.Steps, func(s setup.StepView) bool { return s.State == setup.Bad }); i < 0 || !strings.Contains(v.Steps[i].Says, "keys are gone") {
		t.Errorf("%+v", v.Steps)
	}
	if c.Keys() != "" {
		t.Error("it has new keys")
	}
}

// A switch is on in the draft once the machine allows it, and off there at once.
func TestSwitchesOfANode(t *testing.T) {
	c, a := newComputer(t)
	id := a.connected("root@rented")
	a.pick(id, "relay")
	a.ok(a.setups.SetUp(t.Context(), id))
	id = a.until(func(v setup.MachineView) bool { return v.Card == "ready" }).Node
	a.publish()
	a.until(func(v setup.MachineView) bool { return idle(v) && v.Card == "" })
	has := func() domain.Switches { return a.space().Draft.Node(id).Switches }

	a.pick(id, "egress")
	if has().Egress {
		t.Error("a switch is on before the machine knows of it")
	}
	c.fails = &ports.ShellError{Kind: ports.NotReached, Says: "connection refused"}
	a.ok(a.setups.SetUp(t.Context(), id))
	if v := a.stage(setup.Refused); has().Egress || c.Allowed() != "relay" || v.Says != "connection refused" {
		t.Errorf("not reached, and %+v, allows %q", v, c.Allowed())
	}
	c.fails = nil
	a.ok(a.setups.SetUp(t.Context(), id))
	a.until(idle)
	if !has().Egress || c.Allowed() != "egress,relay" {
		t.Errorf("%+v, allows %q", has(), c.Allowed())
	}
	a.publish()
	a.until(idle)

	a.pick(id, "relay")
	if has().Relay || c.Allowed() != "egress,relay" {
		t.Errorf("turned off: %+v, allows %q", has(), c.Allowed())
	}
	c.fails = &ports.ShellError{Kind: ports.NotReached}
	a.publish()
	if v := a.until(func(v setup.MachineView) bool { return len(v.Allows) > 0 }); !slices.Equal(v.Allows, []domain.Switch{"relay"}) {
		t.Errorf("%+v", v)
	}
	c.fails = nil
	a.ok(a.setups.SetUp(t.Context(), id))
	a.until(func(v setup.MachineView) bool { return idle(v) && len(v.Allows) == 0 })
	if c.Allowed() != "egress" {
		t.Errorf("allows %q", c.Allowed())
	}

	a.pick(id, "relay")
	a.ok(a.setups.SetUp(t.Context(), id))
	a.until(func(v setup.MachineView) bool { return idle(v) && has().Relay })
	a.publish()
	a.until(idle)
	a.pick(id, "relay")
	a.publish()
	a.until(func(v setup.MachineView) bool { return c.Allowed() == "egress" && len(v.Allows) == 0 })
	if err := a.setups.Switch(t.Context(), id, "egress"); err == nil || reason(err) != "one has to stay on" {
		t.Errorf("the last one: %v", reason(err))
	}

	// An earlier map wants more of the machine than it allows by now.
	a.ok(a.edits.Act(t.Context(), func(s *domain.Space) error { return s.Restore(a.space().Maps[1].Version) }))
	a.publish()
	if v := a.until(func(v setup.MachineView) bool { return v.Card != "" }); v.Says != "its config.json doesn't allow relay" || !v.CanSetUp {
		t.Errorf("%+v", v)
	}
	a.ok(a.setups.SetUp(t.Context(), id))
	a.until(func(v setup.MachineView) bool { return idle(v) && v.Card == "" })
	if c.Allowed() != "egress,relay" {
		t.Errorf("allows %q", c.Allowed())
	}
}

// A machine that somebody works on lets others in and out beside its own LAN.
func TestAMembersMachineThatLetsOthersInAndOut(t *testing.T) {
	c, a := newComputer(t)
	id := a.connected("root@rented")
	a.pick(id, "lan", "ingress", "egress")
	a.ok(a.setups.Set(t.Context(), id, domain.SetSite("www.example.net")))
	a.until(canSetUp)
	a.ok(a.setups.SetUp(t.Context(), id))
	id = a.until(func(v setup.MachineView) bool { return v.Card == "ready" }).Node
	if n := a.space().Draft.Node(id); n.ClosedOff || len(n.Endpoints) != 1 || c.Allowed() != "egress,ingress" || c.Modes() != "lan" {
		t.Errorf("%+v, allows %q with %q", n, c.Allowed(), c.Modes())
	}
	a.ok(a.edits.Act(t.Context(), domain.Do(domain.SetExit(a.node("laptop"), a.node("relay")))))
	a.publish()
	a.until(func(v setup.MachineView) bool { return idle(v) && v.Card == "" })

	a.pick(id, "egress")
	a.publish()
	a.until(func(v setup.MachineView) bool { return c.Allowed() == "ingress" && len(v.Allows) == 0 })
}

// A node that is in the space already keeps what it does, whoever set it up.
func TestAServerThatIsDraggedInAgain(t *testing.T) {
	for _, published := range []bool{false, true} {
		c, a := newComputer(t)
		a.ok(a.setups.SetUp(t.Context(), a.asked("root@rented")))
		id := a.until(func(v setup.MachineView) bool { return v.Card == "ready" }).Node
		if published {
			a.link(id)
			a.publish()
			a.until(func(v setup.MachineView) bool { return idle(v) && v.Card == "" })
		}
		was := *a.space().Draft.Node(id)

		again := a.connected("root@rented")
		a.pick(again, "ingress")
		a.ok(a.setups.Set(t.Context(), again, domain.SetMachinePort("8443")))
		a.ok(a.setups.Set(t.Context(), again, domain.SetSite("www.example.org")))
		a.until(canSetUp)
		a.ok(a.setups.SetUp(t.Context(), again))
		a.until(func(v setup.MachineView) bool { return v.Node == id && idle(v) })
		if c.Allowed() != "egress,ingress,relay" {
			t.Errorf("published %v: it allows only %q now", published, c.Allowed())
		}
		if now := *a.space().Draft.Node(id); fmt.Sprintf("%+v", now) != fmt.Sprintf("%+v", was) {
			t.Errorf("published %v: it was\n%+v\nand is\n%+v", published, was, now)
		}
	}
}

// Set up at the address of another node leaves that one as it is.
func TestTheAddressOfAnotherNode(t *testing.T) {
	c, a := newComputer(t)
	id := a.connected("root@rented")
	a.pick(id, "relay")
	a.ok(a.setups.SetUp(t.Context(), id))
	id = a.until(func(v setup.MachineView) bool { return v.Card == "ready" }).Node

	other := example.MachineAt(a.dir, "other")
	a.ok(other.Set("", ""))
	trust, err := a.Trust()
	a.ok(err)
	for _, run := range []struct {
		script string
		args   []string
		input  []byte
	}{
		{"install -m 755", []string{"nothing"}, nil}, {"Storage=volatile", nil, nil}, {"node keys", []string{"bare"}, trust}, {"service install", []string{"ingress", "isolation"}, nil},
	} {
		if _, err := other.Run(run.script, run.args, run.input); err != nil {
			t.Fatal(err)
		}
	}
	before := other.Changes()
	c.Machine = other
	a.ok(a.setups.Connect(t.Context(), id, "root@other"))
	a.stage(setup.Found)
	a.ok(a.setups.SetUp(t.Context(), id))
	if v := a.stage(setup.Stopped); !slices.ContainsFunc(v.Steps, func(s setup.StepView) bool { return s.Says == "it has another node's keys" }) {
		t.Errorf("%+v", v)
	}
	if other.Changes() != before || other.Allowed() != "ingress" {
		t.Errorf("it changed %q, allows %q", strings.TrimPrefix(other.Changes(), before), other.Allowed())
	}
}

func TestWhatCantBeSetUp(t *testing.T) {
	for look, want := range map[string]string{
		"system Darwin":     "it runs Darwin, not Linux",
		"arch riscv64":      "no thinkpol for riscv64",
		"systemd no":        "it has no systemd",
		"tun no":            "it has no /dev/net/tun",
		"old yes":           "its thinkpol is too old: update it there",
		"space another-one": "it is a node of another space",
		"system \x1b[31m<b>" + strings.Repeat("x", 500): "it runs [31m<b>",
	} {
		c, a := newComputer(t)
		a.ok(c.Set("look", look))
		id := a.bare()
		a.ok(a.setups.Connect(t.Context(), id, "root@rented"))
		if v := a.stage(setup.Refused); !strings.HasPrefix(v.Says, want) || len([]rune(v.Says)) > 120 || v.CanSetUp {
			t.Errorf("%q: %+v", look, v)
		}
		if c.Changes() != "" {
			t.Errorf("%q: it changed %q", look, c.Changes())
		}
	}
	for kind, want := range map[ports.ShellErrorKind]setup.Stage{
		ports.NewHostKey: setup.NewKey, ports.ChangedHostKey: setup.Refused, ports.NoKeyThere: setup.NoKey, ports.CommandFailed: setup.Refused,
	} {
		c, a := newComputer(t)
		c.fails = &ports.ShellError{Kind: kind}
		id := a.bare()
		a.ok(a.setups.Connect(t.Context(), id, "root@rented"))
		if v := a.stage(want); v.Says != string(kind) || v.CanSetUp {
			t.Errorf("%s: %+v", kind, v)
		}
	}
}

// A machine behind a home router can do all but let others in by a port.
func TestAMachineWithoutAPublicAddress(t *testing.T) {
	for _, address := range []string{"10.0.0.7", "100.64.0.7"} {
		c, a := newComputer(t)
		a.ok(c.Set("look", "address "+address))
		id := a.connected("root@rented")
		a.pick(id, "ingress")
		if err := a.setups.SetUp(t.Context(), id); err == nil || reason(err) != "it has no public address" {
			t.Errorf("%s, ingress: %v", address, reason(err))
		}
		a.pick(id, "ingress", "lan", "egress")
		a.until(canSetUp)
		a.ok(a.setups.SetUp(t.Context(), id))
		a.until(func(v setup.MachineView) bool { return v.Card == "ready" })
	}
}

func TestWhatKeepsSetUpWaiting(t *testing.T) {
	c, a := newComputer(t)
	a.ok(c.Set("holder", "nginx"))
	id := a.connected("root@rented")
	if a.machines()[0].CanSetUp || a.setups.SetUp(t.Context(), id) == nil {
		t.Error("it can be set up with all switches off")
	}
	a.pick(id, "ingress")
	a.ok(a.setups.Set(t.Context(), id, domain.SetSite("old.example.net")))
	v := a.until(func(v setup.MachineView) bool {
		return v.PortCheck.State == setup.Bad && v.SiteCheck.State == setup.Bad
	})
	if v.PortCheck.Says != "nginx" || v.SiteCheck.Says != "no TLS 1.3" || v.CanSetUp || a.setups.SetUp(t.Context(), id) == nil {
		t.Errorf("%+v", v)
	}
	cant := map[domain.Switch]bool{}
	for _, s := range v.Switches {
		cant[s.Name] = s.Cant != ""
	}
	if want := map[domain.Switch]bool{"ingress": false, "relay": false, "egress": false, "lan": false, "tunnel": true}; fmt.Sprint(cant) != fmt.Sprint(want) {
		t.Errorf("greyed out: %v", cant)
	}
	if a.setups.Switch(t.Context(), id, "tunnel") == nil {
		t.Error("tunnel over SSH")
	}

	a.ok(c.Set("holder", ""))
	a.out.closed.Store(true)
	a.ok(a.setups.Set(t.Context(), id, domain.SetMachinePort("8443")))
	a.ok(a.setups.Set(t.Context(), id, domain.SetSite("www.example.net")))
	if v := a.until(canSetUp); v.PortCheck.State != setup.Doubtful {
		t.Errorf("%+v", v)
	}
	a.pick(id, "relay", "ingress") // without ingress nothing is asked
	if v := a.until(canSetUp); v.Asks {
		t.Errorf("%+v", v)
	}
}

// Nothing of one machine is kept for another that the admin connects to instead.
func TestAnotherMachineIsAtItsOwnAddress(t *testing.T) {
	c, a := newComputer(t)
	id := a.asked("root@rented")
	a.ok(c.Set("look", "address 198.51.100.9"))
	a.ok(a.setups.Connect(t.Context(), id, "root@another"))
	v := a.until(canSetUp)
	if v.Address != "198.51.100.9" {
		t.Errorf("%+v", v)
	}
	a.ok(a.setups.Set(t.Context(), id, domain.SetMachineAddress("198.51.100.10")))
	a.ok(a.setups.Connect(t.Context(), id, "root@another"))
	if v := a.until(canSetUp); v.Address != "198.51.100.10" {
		t.Errorf("connected again, what the admin typed is gone: %+v", v)
	}
}

func TestTheClockOfAMachine(t *testing.T) {
	for _, test := range []struct {
		off, none string
		want      setup.Stage
		set       bool
	}{
		{"-2h", "", setup.Idle, true}, {"2h", "no", setup.Stopped, false}, {"2h", "late", setup.Stopped, true}, {"2s", "no", setup.Idle, false},
	} {
		c, a := newComputer(t)
		a.ok(errors.Join(c.Set("clock", test.off), c.Set("no-ntp", test.none)))
		id := a.connected("root@rented")
		a.pick(id, "relay")
		a.ok(a.setups.SetUp(t.Context(), id))
		if a.stage(test.want); strings.Contains(c.Changes(), "ntp") != test.set {
			t.Errorf("%+v: it changed %q", test, c.Changes())
		}
	}
}
