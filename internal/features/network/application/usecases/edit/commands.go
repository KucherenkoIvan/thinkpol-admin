// Package edit holds the use-cases of the canvas: seeing the space and acting
// on it.
package edit

import (
	"context"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type ActCommand struct {
	txManager ddd.TxManager
	spaces    ports.SpaceRepository
	events    ports.EventProducer
}

func NewActCommand(txManager ddd.TxManager, spaces ports.SpaceRepository, events ports.EventProducer) *ActCommand {
	return &ActCommand{txManager: txManager, spaces: spaces, events: events}
}

func (c *ActCommand) Execute(ctx context.Context, act domain.Action) error {
	return c.txManager.WithinTx(ctx, func(tx ddd.Transaction) error {
		space, err := c.spaces.Get(ctx, tx)
		if err != nil {
			return err
		}
		if err := act(&space); err != nil {
			return err
		}
		if err := c.spaces.Save(ctx, tx, space); err != nil {
			return err
		}
		return c.events.Publish(ctx, tx, domain.NewSpaceChangedEvent())
	})
}
