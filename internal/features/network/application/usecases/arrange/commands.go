// Package arrange holds the use-cases of the canvas: seeing the network and
// putting its machines in place.
package arrange

import (
	"context"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type MoveMachineCommand struct {
	txManager ddd.TxManager
	source    ports.NetworkSource
	places    ports.PlaceRepository
	events    ports.EventProducer
}

func NewMoveMachineCommand(txManager ddd.TxManager, source ports.NetworkSource, places ports.PlaceRepository, events ports.EventProducer) *MoveMachineCommand {
	return &MoveMachineCommand{txManager: txManager, source: source, places: places, events: events}
}

func (c *MoveMachineCommand) Execute(ctx context.Context, id domain.MachineID, to domain.Place) error {
	if err := to.Check(); err != nil {
		return err
	}
	network, err := c.source.Network(ctx)
	if err != nil {
		return err
	}
	if !network.Has(id) {
		return &domain.MachineNotFoundError{}
	}
	return c.txManager.WithinTx(ctx, func(tx ddd.Transaction) error {
		if err := c.places.Save(ctx, tx, id, to); err != nil {
			return err
		}
		return c.events.Publish(ctx, tx, domain.NewMachineMovedEvent())
	})
}
