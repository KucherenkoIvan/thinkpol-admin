package edit

import (
	"context"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type Queries struct {
	spaces   ports.SpaceReader
	machines ports.Machines
}

func NewQueries(spaces ports.SpaceReader, machines ports.Machines) *Queries {
	return &Queries{spaces: spaces, machines: machines}
}

func (q *Queries) View(ctx context.Context) (domain.View, error) {
	space, err := q.spaces.Get(ctx, ddd.NoTransaction)
	if err != nil {
		return domain.View{}, err
	}
	health, err := q.machines.Health(ctx)
	if err != nil {
		return domain.View{}, err
	}
	return space.View(health, time.Now()), nil
}

func (q *Queries) Pulls(ctx context.Context, layer domain.Layer, from domain.NodeID) ([]domain.Pull, error) {
	space, err := q.spaces.Get(ctx, ddd.NoTransaction)
	if err != nil {
		return nil, err
	}
	return space.Pulls(layer, from)
}

func (q *Queries) Samples(ctx context.Context, link domain.Pair) (domain.Samples, error) {
	return q.machines.Samples(ctx, link)
}
