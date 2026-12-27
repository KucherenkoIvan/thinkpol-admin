// Package ports defines the feature's infrastructure contracts. Adapters
// implement them; feature.go binds them.
package ports

import (
	"context"
	"net/netip"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type SpaceRepository interface {
	SpaceReader
	Save(ctx context.Context, tx ddd.Transaction, space *domain.Space) error
}

type SpaceReader interface {
	Get(ctx context.Context, tx ddd.Transaction) (*domain.Space, error)
}

// Builder makes maps of the space, of the one that was read only. A device that
// joins has a map made for it alone. The servers are named as in the last map.
type Builder interface {
	Build(ctx context.Context, space *domain.Space, anyway bool) error
	// Invite may return an invite with an error: then only its map wasn't sent.
	Invite(ctx context.Context, device, server string) (*domain.Invite, error)
	// Approve lets the machine that shows the code in, as the device is drawn. Exit is
	// empty for a device that has none.
	Approve(ctx context.Context, device domain.Node, exit, code string) error
	Decline(ctx context.Context, invite string) error
}

// Machines say how the live network is doing, and take its last map.
type Machines interface {
	Health(ctx context.Context) (domain.Health, error)
	// Samples are the last hour's delays in milliseconds, the newest last, 0 where
	// nothing came through.
	Samples(ctx context.Context, link domain.Pair) ([]float64, error)
	Send(ctx context.Context) error
	// Sent is for a map that the Builder sent.
	Sent()
}

// Live is the last map as the machines know it.
type Live struct {
	Space   string
	Version uint64
	Nodes   map[netip.Addr]domain.NodeID // by their overlay addresses
	Servers []domain.NodeID
}

type LiveMap interface {
	Live() Live
	MapFile() string
	// Codes are those of the machines that ask to join, by the places they ask for:
	// sealed is what they left at the servers.
	Codes(sealed map[string][]byte) (map[string]string, error)
}

type EventProducer interface {
	Publish(ctx context.Context, tx ddd.Transaction, events ...ddd.DomainEvent) error
}
