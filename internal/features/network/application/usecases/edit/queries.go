package edit

import (
	"context"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type Queries struct {
	canvas   ports.CanvasReader
	machines ports.Machines
}

func NewQueries(canvas ports.CanvasReader, machines ports.Machines) *Queries {
	return &Queries{canvas: canvas, machines: machines}
}

func (q *Queries) View(ctx context.Context) (View, error) {
	canvas, err := q.canvas.Canvas(ctx, ddd.NoTransaction)
	if err != nil {
		return View{}, ports.Meant(err)
	}
	health, err := q.machines.Health(ctx)
	if err != nil {
		return View{}, err
	}
	return NewView(canvas, health, time.Now()), nil
}

// Watch is for as long as a page shows the view, closely while its admin looks at how
// something is.
func (q *Queries) Watch(closely bool) (stop func()) { return q.machines.Watch(closely) }

func (q *Queries) Pulls(ctx context.Context, layer domain.Layer, from domain.NodeID) ([]Pull, error) {
	canvas, err := q.canvas.Canvas(ctx, ddd.NoTransaction)
	if err != nil {
		return nil, ports.Meant(err)
	}
	return NewPulls(canvas, layer, from, time.Now())
}

func (q *Queries) Samples(ctx context.Context, link domain.Pair) (Samples, error) {
	delays, err := q.machines.Samples(ctx, link)
	return Samples{Delays: delays}, err
}
