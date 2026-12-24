// Package network is the owner's network on the canvas: the draft, the
// published maps, and what a change would do.
package network

import (
	"context"
	"time"

	"github.com/KucherenkoIvan/go-kernel/events"
	kernelsqlite "github.com/KucherenkoIvan/go-kernel/sqlite"
	"github.com/gin-gonic/gin"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/example"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/rest"
	sqliteadapter "github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/sqlite"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/edit"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type Feature struct {
	handlers *rest.Handlers
	changes  *rest.Changes
	machines *example.Machines
}

// New wires port → adapter, then use-cases, then transport.
func New(db *kernelsqlite.Client, pub *events.ChannelPublisher) *Feature {
	spaces := sqliteadapter.NewSpaceRepository(db, func() domain.Space { return example.Small(time.Now()) })
	act := edit.NewActCommand(db, spaces, pub)
	machines := example.NewMachines(spaces, act.Execute)
	changes := rest.NewChanges()
	for name, handle := range map[string]events.Handler{"changes": {Handle: changes.Handle}, "machines": {Handle: machines.Handle}} {
		handle.Name, handle.Events = name, []string{domain.SpaceChangedEventName}
		pub.Subscribe(handle)
	}
	return &Feature{
		handlers: rest.NewHandlers(act, edit.NewQueries(spaces, machines), changes),
		changes:  changes,
		machines: machines,
	}
}

func (f *Feature) RegisterRoutes(r gin.IRouter) {
	f.handlers.RegisterRoutes(r)
	f.machines.RegisterRoutes(r)
}

// RunChanges ends the open streams with ctx; RunMachines plays the example.
func (f *Feature) RunChanges(ctx context.Context) error  { return f.changes.Run(ctx) }
func (f *Feature) RunMachines(ctx context.Context) error { return f.machines.Run(ctx) }
