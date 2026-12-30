// Package edit holds the use-cases of the canvas: seeing the space, acting on
// it, and what goes out from it to the nodes.
package edit

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type Commands struct {
	txManager ddd.TxManager
	spaces    ports.SpaceRepository
	builder   ports.Builder
	machines  ports.Machines
	events    ports.EventProducer
	mu        sync.Mutex // one after the other: a map is made of what was read
}

func NewCommands(txManager ddd.TxManager, spaces ports.SpaceRepository, builder ports.Builder, machines ports.Machines, events ports.EventProducer) *Commands {
	return &Commands{txManager: txManager, spaces: spaces, builder: builder, machines: machines, events: events}
}

func (c *Commands) Act(ctx context.Context, act domain.Action) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.act(ctx, act)
}

// Refresh takes in what somebody else wrote.
func (c *Commands) Refresh(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.refresh(ctx)
}

func (c *Commands) refresh(ctx context.Context) error {
	return c.change(ctx, (*domain.Space).TakeIn)
}

func (c *Commands) act(ctx context.Context, act domain.Action) error {
	if _, err := c.read(ctx); err != nil {
		return err
	}
	return c.change(ctx, act)
}

// read is before anything that was asked for what the admin saw.
func (c *Commands) read(ctx context.Context) (*domain.Space, error) {
	space, err := c.spaces.Get(ctx, ddd.NoTransaction)
	if err != nil {
		return nil, ports.Meant(err)
	}
	if changed := space.CheckSeen(); changed != nil {
		if err := c.refresh(ctx); err != nil {
			return nil, err
		}
		return nil, changed
	}
	return space, nil
}

func (c *Commands) change(ctx context.Context, act domain.Action) error {
	return c.txManager.WithinTx(ctx, func(tx ddd.Transaction) error {
		space, err := c.spaces.Get(ctx, tx)
		if err != nil {
			return ports.Meant(err)
		}
		state := space.Snapshot()
		if all := filled(state.Positions, state.Draft, space.Live()); len(all) > len(state.Positions) {
			space.Arrange(all)
		}
		if err := act(space); err != nil {
			return err
		}
		if err := c.spaces.Save(ctx, tx, space); err != nil {
			return ports.Meant(err)
		}
		return c.events.Publish(ctx, tx, space.PopEvents()...)
	})
}

// Publish makes a map of the draft and sends it, or sends the last one if that
// is still to be done. Anyway is the admin's word on who is cut off.
func (c *Commands) Publish(ctx context.Context, anyway bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	space, err := c.read(ctx)
	if err != nil {
		return err
	}
	health, err := c.health(ctx, space)
	if err != nil {
		return err
	}
	if err := space.CheckPublish(health, time.Now(), anyway); err != nil {
		return err
	}
	// Cut off, a build may have left its map only in the history.
	_, built, _ := c.builder.LastMap()
	if !space.Unsent(health, time.Now()) || built < space.Snapshot().Last().Last {
		if err := c.builder.Build(ctx, space, health.Self, anyway); err != nil {
			return ports.Meant(err)
		}
	}
	if health.Joins {
		return errors.Join(c.change(ctx, domain.Published(domain.MapPublished{First: true})), c.sendFirst(ctx))
	}
	return errors.Join(ports.Meant(c.machines.Send(ctx)), c.change(ctx, domain.Published(domain.MapPublished{})))
}

func (c *Commands) health(ctx context.Context, space *domain.Space) (domain.Health, error) {
	h, err := c.machines.Health(ctx)
	state := space.Snapshot()
	return h.WithComputer(state.Computer, state.Last(), state.Restored), err
}

// connected is the health, or why no map can go out from here.
func (c *Commands) connected(ctx context.Context, space *domain.Space) (domain.Health, error) {
	h, err := c.health(ctx, space)
	return h, errors.Join(err, h.CheckNext(space.Snapshot().Last(), time.Now()))
}

// SendFirst gives this computer its first map once every machine set up over SSH has it.
func (c *Commands) SendFirst(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sendFirst(ctx)
}

func (c *Commands) sendFirst(ctx context.Context) error {
	space, err := c.spaces.Get(ctx, ddd.NoTransaction)
	if err != nil {
		return ports.Meant(err)
	}
	health, err := c.health(ctx, space)
	if err != nil || !space.CanSendFirst(health, time.Now()) {
		return err
	}
	return ports.Meant(c.machines.Send(ctx))
}

// Pull draws a line, and makes an invite where one links a device that waits.
func (c *Commands) Pull(ctx context.Context, layer domain.Layer, from, to domain.NodeID) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	space, err := c.read(ctx)
	if err != nil {
		return err
	}
	if device, server, yes := space.Invites(layer, from, to); yes {
		return c.invite(ctx, space, device, server)
	}
	return c.act(ctx, func(s *domain.Space) error { return s.Pull(layer, from, to) })
}

// NewInvite is for a device whose link is over.
func (c *Commands) NewInvite(ctx context.Context, id domain.NodeID) error {
	return c.onWaiting(ctx, id, func(space *domain.Space, device, server domain.Node) error {
		return c.invite(ctx, space, device, server)
	})
}

func (c *Commands) invite(ctx context.Context, space *domain.Space, device, server domain.Node) error {
	health, err := c.connected(ctx, space)
	if err != nil {
		return err
	}
	via, err := space.NameInMap(server.ID)
	if err != nil {
		return err
	}
	if err := space.Snapshot().Last().CheckInvite(server.ID, health); err != nil {
		return err
	}
	invite, err := c.builder.Invite(ctx, device.Name, via)
	if invite == nil {
		return ports.Meant(err)
	}
	return errors.Join(c.sent(err), c.change(ctx, func(s *domain.Space) error { return s.Invited(device.ID, server.ID, *invite) }))
}

// Approve lets the machine in that shows the join code, with LAN and Tunnel as the admin has them.
func (c *Commands) Approve(ctx context.Context, id domain.NodeID, code string, on domain.Switches) error {
	return c.onWaiting(ctx, id, func(space *domain.Space, device, server domain.Node) error {
		if err := on.Some(); err != nil {
			return err
		}
		if !on.LAN && !server.ClosedOff { // which nobody without LAN has a path to
			return domain.Refuse("switch LAN on to join at " + server.Name)
		}
		if _, err := space.NameInMap(server.ID); err != nil {
			return err
		}
		exit := ""
		if on.Tunnel {
			way, err := space.Snapshot().Draft.TunnelExit(id)
			if err == nil && way != "" {
				exit, err = space.NameInMap(way)
			}
			if err != nil {
				return err
			}
		}
		device.Switches = on
		return errors.Join(c.sent(c.builder.Approve(ctx, device, exit, code)), c.refresh(ctx))
	})
}

func (c *Commands) Decline(ctx context.Context, id domain.NodeID) error {
	return c.onWaiting(ctx, id, func(_ *domain.Space, device, _ domain.Node) error {
		return errors.Join(c.sent(c.builder.Decline(ctx, device.Invite.Name)), c.refresh(ctx))
	})
}

func (c *Commands) sent(err error) error {
	if err == nil {
		c.machines.Sent()
	}
	return ports.Meant(err)
}

func (c *Commands) onWaiting(ctx context.Context, id domain.NodeID, do func(space *domain.Space, device, server domain.Node) error) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	space, err := c.read(ctx)
	if err != nil {
		return err
	}
	device, server, err := space.Waiting(id)
	if err != nil {
		return err
	}
	if _, err := c.connected(ctx, space); err != nil {
		return err
	}
	return do(space, device, server)
}

// Cut is an edit that may take a link away: the invite that was for it ends first.
func (c *Commands) Cut(ctx context.Context, edit domain.Edit) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	space, err := c.read(ctx)
	if err != nil {
		return err
	}
	invites, err := space.InvitesEndedBy(edit)
	if err != nil {
		return err
	}
	if len(invites) > 0 {
		if _, err := c.connected(ctx, space); err != nil {
			return err
		}
	}
	for _, invite := range invites {
		if err := c.sent(c.builder.Decline(ctx, invite.Name)); err != nil {
			return err
		}
	}
	return c.act(ctx, domain.Do(edit))
}
