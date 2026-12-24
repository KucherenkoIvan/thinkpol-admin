package arrange

import (
	"context"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type DrawingQuery struct {
	source ports.NetworkSource
	places ports.PlaceReader
}

func NewDrawingQuery(source ports.NetworkSource, places ports.PlaceReader) *DrawingQuery {
	return &DrawingQuery{source: source, places: places}
}

func (q *DrawingQuery) Execute(ctx context.Context) (domain.Drawing, error) {
	network, err := q.source.Network(ctx)
	if err != nil {
		return domain.Drawing{}, err
	}
	places, err := q.places.All(ctx, ddd.NoTransaction)
	if err != nil {
		return domain.Drawing{}, err
	}
	return network.Drawing(places), nil
}
