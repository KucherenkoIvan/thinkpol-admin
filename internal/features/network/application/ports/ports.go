// Package ports defines the feature's infrastructure contracts. Adapters
// implement them; feature.go binds them.
package ports

import (
	"context"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// NetworkSource knows which machines and links exist.
type NetworkSource interface {
	Network(ctx context.Context) (domain.Network, error)
}

type PlaceRepository interface {
	Save(ctx context.Context, tx ddd.Transaction, id domain.MachineID, place domain.Place) error
}

type PlaceReader interface {
	All(ctx context.Context, tx ddd.Transaction) (map[domain.MachineID]domain.Place, error)
}

type EventProducer interface {
	Publish(ctx context.Context, tx ddd.Transaction, events ...ddd.DomainEvent) error
}
