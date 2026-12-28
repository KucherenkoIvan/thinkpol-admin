// Package begin makes a space in an empty folder: its name, its keys, and this computer as
// its first node. What is done already is read from the folder each time, so the admin goes
// on where they were.
//
//archcheck:ignore command-without-aggregate until its folder has a name and keys there is no Space
package begin

import (
	"context"
	"errors"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// Editor changes the space.
type Editor interface {
	Act(ctx context.Context, act domain.Action) error
}

type Commands struct {
	space    ports.NewSpace
	spaces   ports.SpaceRepository
	files    ports.SpaceFiles
	machines ports.Machines
	editor   Editor
	tell     func() // that the view has changed
}

func NewCommands(space ports.NewSpace, spaces ports.SpaceRepository, files ports.SpaceFiles, machines ports.Machines, editor Editor, tell func()) *Commands {
	return &Commands{space: space, spaces: spaces, files: files, machines: machines, editor: editor, tell: tell}
}

func (c *Commands) Name(ctx context.Context, name string) error {
	if err := domain.CheckSpaceName(name); err != nil {
		return err
	}
	defer c.tell()
	return ports.Meant(c.space.Begin(ctx, name))
}

func (c *Commands) RecoveryKey() (ports.RecoveryKey, error) {
	key, err := c.space.RecoveryKey()
	return key, ports.Meant(err)
}

// HaveRecoveryKey is the admin's word that they keep the recovery key of that space.
func (c *Commands) HaveRecoveryKey(space string) error {
	defer c.tell()
	return ports.Meant(c.space.KeepKeys(space))
}

// Restore makes the space of a backup in the empty folder. The computer that was the
// admin's may be lost, so it is to go.
func (c *Commands) Restore(ctx context.Context, backup []byte, recoveryKey string) error {
	defer c.tell()
	if err := c.space.Restore(ctx, backup, recoveryKey); err != nil {
		return ports.Meant(err)
	}
	return c.editor.Act(ctx, domain.LoseComputer)
}

// AddComputer has thinkpol here make its keys, and puts this computer into the draft. It
// becomes a node with the first map.
func (c *Commands) AddComputer(ctx context.Context, on domain.Switches) error {
	space, err := c.spaces.Get(ctx, ddd.NoTransaction)
	if err != nil {
		return ports.Meant(err)
	}
	state := space.Snapshot()
	if err := state.CheckComputer(on); err != nil {
		return err
	}
	public, err := c.machines.MakeKeys(ctx)
	if err != nil {
		return ports.Meant(err)
	}
	id, err := c.files.NodeOf(public)
	if err != nil {
		return ports.Meant(err)
	}
	if state.Draft.Node(id) != nil {
		return c.editor.Act(ctx, domain.AddComputer(id, "", on))
	}
	var taken []string // by files of nodes that are gone, as of this computer before thinkpol was installed anew
	for {
		name := space.NameForComputer(taken...)
		err := c.files.AddPublic(name, public)
		if other := (*ports.KeyTakenError)(nil); errors.As(err, &other) {
			taken = append(taken, name)
			continue
		}
		if err != nil {
			return ports.Meant(err)
		}
		return c.editor.Act(ctx, domain.AddComputer(id, name, on))
	}
}
