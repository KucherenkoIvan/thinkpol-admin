// Package setup makes a node of a machine that the admin reaches over SSH, and
// repairs it later. What was done is read from the machine each time: here is only
// what is being done now.
package setup

import (
	"context"
	"slices"
	"sync"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// Editor changes the space.
type Editor interface {
	Act(ctx context.Context, act domain.Action) error
	// SendFirst gives this computer the first map, if that is due.
	SendFirst(ctx context.Context) error
}

type Commands struct {
	spaces  ports.SpaceRepository
	editor  Editor
	shell   ports.Shell
	files   ports.SpaceFiles
	builds  ports.Builds
	outside ports.Outside
	tell    func() // that the view has changed

	running context.Context //nolint:containedctx // of the work that outlives the request for it
	stop    context.CancelFunc
	all     sync.WaitGroup
	jobs
}

func NewCommands(spaces ports.SpaceRepository, editor Editor, shell ports.Shell, files ports.SpaceFiles, builds ports.Builds, outside ports.Outside, tell func()) *Commands {
	running, stop := context.WithCancel(context.Background())
	return &Commands{
		spaces: spaces, editor: editor, shell: shell, files: files, builds: builds, outside: outside, tell: tell,
		running: running, stop: stop, jobs: jobs{of: map[domain.NodeID]*job{}},
	}
}

// Run ends the work with ctx. What was cut off goes on from there another time.
func (c *Commands) Run(ctx context.Context) error {
	<-ctx.Done()
	c.mu.Lock()
	c.stop()
	c.mu.Unlock()
	c.all.Wait()
	return nil
}

// Stage is how far a machine is.
type Stage string

const (
	Idle       Stage = ""
	Connecting Stage = "connecting"
	NewKey     Stage = "new-key"
	NoKey      Stage = "no-key"
	Refused    Stage = "refused"
	Found      Stage = "found"
	SettingUp  Stage = "setting-up"
	Stopped    Stage = "stopped"
)

// job is what is being done with one machine, and what came of it.
type job struct {
	stage Stage
	says  string
	found found
	// port and site are checked while ingress is picked.
	port, site CheckView
	steps      []StepView

	cancel  context.CancelFunc
	done    chan struct{} // closed with the work
	publish bool          // a map went out meanwhile
}

type jobs struct {
	mu   sync.Mutex
	of   map[domain.NodeID]*job
	turn int // another after each change
}

// job is made for a machine that has none yet. mu is locked.
func (all *jobs) job(id domain.NodeID) *job {
	all.turn++
	if all.of[id] == nil {
		all.of[id] = &job{}
	}
	return all.of[id]
}

// now is a copy.
func (all *jobs) now() (of map[domain.NodeID]job, turn int) {
	all.mu.Lock()
	defer all.mu.Unlock()
	of = map[domain.NodeID]job{}
	for id, j := range all.of {
		of[id] = *j
	}
	return of, all.turn
}

// share gives the node as the job of id as well, while one becomes the other. Then
// keep says which of them has it.
func (all *jobs) share(id, as domain.NodeID) (keep func(domain.NodeID)) {
	all.mu.Lock()
	defer all.mu.Unlock()
	before, j := all.of[as], all.job(id)
	all.of[as] = j
	return func(kept domain.NodeID) {
		all.mu.Lock()
		defer all.mu.Unlock()
		all.turn++
		if id == as {
			return
		}
		if kept == as {
			delete(all.of, id)
		} else if delete(all.of, as); before != nil {
			all.of[as] = before
		}
	}
}

// start does work instead of what is being done with the machine.
func (c *Commands) start(id domain.NodeID, stage Stage, work func(ctx context.Context)) {
	c.mu.Lock()
	defer c.tell()
	defer c.mu.Unlock()
	if c.running.Err() != nil {
		return
	}
	j := c.job(id)
	before := j.done
	if before != nil {
		j.cancel()
	}
	ctx, cancel := context.WithCancel(c.running)
	done := make(chan struct{})
	j.cancel, j.done, j.stage, j.says = cancel, done, stage, ""
	c.all.Go(func() {
		defer close(done)
		defer cancel()
		if before != nil {
			<-before
		}
		if ctx.Err() == nil {
			work(ctx)
		}
	})
}

// update is nothing once other work has taken over.
func (c *Commands) update(ctx context.Context, id domain.NodeID, change func(*job)) {
	c.mu.Lock()
	if ctx.Err() == nil {
		change(c.job(id))
	}
	c.mu.Unlock()
	c.tell()
}

func (c *Commands) stage(id domain.NodeID) Stage {
	of, _ := c.now()
	return of[id].stage
}

func (c *Commands) machine(ctx context.Context, id domain.NodeID) (*domain.Space, domain.Machine, domain.Node, error) {
	space, err := c.spaces.Get(ctx, ddd.NoTransaction)
	if err != nil {
		return nil, domain.Machine{}, domain.Node{}, ports.Meant(err)
	}
	m, node, err := space.Machine(id)
	return space, m, node, err
}

// set is refused while the machine is made as it was asked for before.
func (c *Commands) set(ctx context.Context, id domain.NodeID, change domain.Action) error {
	if c.stage(id) == SettingUp {
		return domain.Refuse("it is being set up")
	}
	return c.editor.Act(ctx, change)
}

func (c *Commands) setMachine(ctx context.Context, id domain.NodeID, change func(*domain.Machine) error) error {
	return c.set(ctx, id, domain.SetMachine(id, change))
}

// Connect looks at the machine at an SSH address, and changes nothing there.
func (c *Commands) Connect(ctx context.Context, id domain.NodeID, address string) error {
	if address == "" {
		return domain.Refuse("an address is like root@192.0.2.1")
	}
	if err := c.set(ctx, id, domain.Reach(id, address)); err != nil {
		return err
	}
	c.connect(id)
	return nil
}

func (c *Commands) connect(id domain.NodeID) {
	c.start(id, Connecting, func(ctx context.Context) {
		if c.look(ctx, id) {
			c.update(ctx, id, func(j *job) { j.stage = Found })
			c.check(ctx, id)
		}
	})
}

// Accept is the admin's word that a machine has this key.
func (c *Commands) Accept(ctx context.Context, id domain.NodeID, fingerprint string) error {
	_, m, _, err := c.machine(ctx, id)
	if err != nil {
		return err
	}
	if err := c.shell.Accept(ctx, m.SSH, fingerprint); err != nil {
		return domain.Refuse(saysError(err))
	}
	c.connect(id)
	return nil
}

// Switch turns one off in the draft at once. One to turn on is picked, for Set up.
func (c *Commands) Switch(ctx context.Context, id domain.NodeID, name domain.Switch) error {
	_, m, node, err := c.machine(ctx, id)
	if err != nil {
		return err
	}
	if node.Has(name) {
		return c.set(ctx, id, domain.Do(domain.SwitchOff(id, name)))
	}
	picked := m.Picked.With(name, !m.Picked.Has(name))
	if err := canRun(c.files, node.And(picked)); err != nil && picked.Has(name) {
		return err
	}
	if err := c.setMachine(ctx, id, func(m *domain.Machine) error { m.Picked = picked; return nil }); err != nil {
		return err
	}
	c.checkAnew(id)
	return nil
}

// CanRun refuses switches that a machine reached over SSH can't have together.
func (c *Commands) CanRun(switches domain.Switches) error { return canRun(c.files, switches) }

func canRun(files ports.SpaceFiles, switches domain.Switches) error {
	if switches.Tunnel {
		// Its answers to the admin's ssh would go through the space too.
		return domain.Refuse("ssh would lose the machine")
	}
	return ports.Meant(files.CanRun(switches))
}

// Set gives the machine an address, a port or a site.
func (c *Commands) Set(ctx context.Context, id domain.NodeID, change func(*domain.Machine) error) error {
	if err := c.setMachine(ctx, id, change); err != nil {
		return err
	}
	c.checkAnew(id)
	return nil
}

func (c *Commands) checkAnew(id domain.NodeID) {
	stage := c.stage(id)
	c.start(id, stage, func(ctx context.Context) { c.check(ctx, id) })
}

// SetUp makes the machine what was picked, from wherever it is.
func (c *Commands) SetUp(ctx context.Context, id domain.NodeID) error {
	_, m, node, err := c.machine(ctx, id)
	if err != nil {
		return err
	}
	wanted := node.And(m.Picked)
	switch {
	case c.stage(id) == SettingUp:
		return nil
	case m.SSH == "":
		return domain.Refuse("it has no address")
	case wanted == domain.Switches{}:
		return domain.Refuse("switch one on")
	case m.Picked.Ingress && !m.Address.IsValid():
		return domain.Refuse("it has no public address")
	case m.Picked.Ingress && !m.Target.IsValid():
		return domain.Refuse("the site isn't checked")
	}
	if err := canRun(c.files, wanted); err != nil {
		return err
	}
	c.start(id, SettingUp, func(ctx context.Context) { c.setUp(ctx, id) })
	return nil
}

// Forget leaves a machine that the admin takes off the canvas.
func (c *Commands) Forget(ctx context.Context, id domain.NodeID) {
	_, m, node, err := c.machine(ctx, id)
	if err != nil {
		return
	}
	if node.Bare && m.SSH != "" {
		c.start(id, Idle, func(ctx context.Context) { c.cleanUp(ctx, m.SSH) })
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if j := c.of[id]; j != nil && j.done != nil {
		j.cancel()
	}
}

// Published brings the machines what a new map asks for, where nothing else does: the
// first map of a node, each one until this computer is a node, and a config.json that allows
// no more than it has to.
func (c *Commands) Published(ctx context.Context, event ddd.DomainEvent) error {
	published, _ := event.(domain.MapPublishedEvent)
	space, err := c.spaces.Get(ctx, ddd.NoTransaction)
	if err != nil {
		return ports.Meant(err)
	}
	state := space.Snapshot()
	var toBring []domain.NodeID
	if published.Data.First {
		toBring = state.Last().ToBring(state.Machines)
	}
	for id, m := range state.Machines {
		live := space.Live().Node(id)
		much := m.TooMuch(id, space.Live(), state.Draft)
		has := m.HasMap > 0 && !slices.Contains(toBring, id)
		if live == nil || has && much == (domain.Switches{}) {
			continue
		}
		c.mu.Lock()
		busy := c.job(id).stage == SettingUp
		c.job(id).publish = busy
		c.mu.Unlock()
		switch {
		case busy: // it looks for this at its end
		case has:
			c.narrow(id, m.SSH, m.Allows.Without(much))
		default:
			c.start(id, SettingUp, func(ctx context.Context) { c.bringMap(ctx, id) })
		}
	}
	return nil
}
