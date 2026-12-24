// Package ports defines the feature's infrastructure contracts. Adapters
// implement them; feature.go binds them.
package ports

import (
	"context"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type SpaceRepository interface {
	// Get is the saved space, or the one to begin with.
	Get(ctx context.Context, tx ddd.Transaction) (domain.Space, error)
	Save(ctx context.Context, tx ddd.Transaction, space domain.Space) error
}

// SpaceReader is Get for queries.
type SpaceReader interface {
	Get(ctx context.Context, tx ddd.Transaction) (domain.Space, error)
}

// Machines say how the live network is doing.
type Machines interface {
	Health(ctx context.Context) (domain.Health, error)
	Samples(ctx context.Context, link domain.Pair) (domain.Samples, error)
}

type EventProducer interface {
	Publish(ctx context.Context, tx ddd.Transaction, events ...ddd.DomainEvent) error
}
