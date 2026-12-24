// Package network is the network on the canvas: its machines and links, and
// where each machine was put.
package network

import (
	"github.com/KucherenkoIvan/go-kernel/events"
	kernelsqlite "github.com/KucherenkoIvan/go-kernel/sqlite"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/demo"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/rest"
	sqliteadapter "github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/sqlite"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/arrange"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type Feature struct {
	Handlers *rest.Handlers
	Changes  *rest.Changes // its Run is an app.Adapter
}

// New wires port → adapter, then use-cases, then transport.
func New(db *kernelsqlite.Client, pub *events.ChannelPublisher) *Feature {
	source := demo.Source{}
	changes := rest.NewChanges()
	pub.Subscribe(events.Handler{Name: "changes", Events: []string{domain.MachineMovedEventName}, Handle: changes.Handle})

	return &Feature{
		Handlers: rest.NewHandlers(
			arrange.NewMoveMachineCommand(db, source, sqliteadapter.NewPlaceRepository(db), pub),
			arrange.NewDrawingQuery(source, sqliteadapter.NewPlaceReader(db)),
			changes,
		),
		Changes: changes,
	}
}
