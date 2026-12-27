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

func (q *Queries) View(ctx context.Context) (View, error) {
	space, err := q.spaces.Get(ctx, ddd.NoTransaction)
	if err != nil {
		return View{}, err
	}
	if err := FillPositions(space); err != nil {
		return View{}, err
	}
	health, err := q.machines.Health(ctx)
	if err != nil {
		return View{}, err
	}
	return NewView(space, health, time.Now()), nil
}

func (q *Queries) Pulls(ctx context.Context, layer domain.Layer, from domain.NodeID) ([]Pull, error) {
	space, err := q.spaces.Get(ctx, ddd.NoTransaction)
	if err != nil {
		return nil, err
	}
	all, err := space.Pulls(layer, from)
	pulls := []Pull{}
	for _, p := range all {
		pulls = append(pulls, Pull(p))
	}
	return pulls, err
}

func (q *Queries) Samples(ctx context.Context, link domain.Pair) (Samples, error) {
	delays, err := q.machines.Samples(ctx, link)
	return Samples{Delays: delays}, err
}
