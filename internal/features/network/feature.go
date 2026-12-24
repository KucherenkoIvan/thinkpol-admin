// Package network is the owner's network on the canvas: the draft, the
// published maps, and what a change would do.
package network

import (
	"context"

	"github.com/KucherenkoIvan/go-kernel/events"
	kernelsqlite "github.com/KucherenkoIvan/go-kernel/sqlite"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"

	localapiv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/localapi/v1"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/folder"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/rest"
	sqliteadapter "github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/sqlite"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/thinkpol"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/edit"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type Feature struct {
	handlers *rest.Handlers
	changes  *rest.Changes
	folder   *folder.Folder
	machines *thinkpol.Machines
	commands *edit.Commands
}

// New wires port → adapter, then use-cases, then transport. It fails when dir is
// no space's folder.
func New(dir string, db *kernelsqlite.Client, pub *events.ChannelPublisher, api localapiv1.LocalServiceClient) (*Feature, error) {
	spaces, err := folder.New(dir, sqliteadapter.NewSpaceRepository(db), api)
	if err != nil {
		return nil, err
	}
	changes := rest.NewChanges()
	pub.Subscribe(events.Handler{Name: "changes", Events: []string{domain.SpaceChangedEventName}, Handle: changes.Handle})
	machines := thinkpol.New(api, spaces, changes.Tell)
	commands := edit.NewCommands(db, spaces, spaces, machines, pub)
	return &Feature{
		handlers: rest.NewHandlers(commands, edit.NewQueries(spaces, machines), changes),
		changes:  changes, folder: spaces, machines: machines, commands: commands,
	}, nil
}

func (f *Feature) RegisterRoutes(r gin.IRouter) { f.handlers.RegisterRoutes(r) }

// Run ends the open streams with ctx, and until then follows the folder and
// thinkpol.
func (f *Feature) Run(ctx context.Context) error {
	var all errgroup.Group
	all.Go(func() error { return f.changes.Run(ctx) })
	all.Go(func() error { return f.folder.Watch(ctx, f.commands.Refresh) })
	all.Go(func() error { return f.machines.Run(ctx) })
	return all.Wait()
}
