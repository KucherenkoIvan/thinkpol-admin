// Package network is the admin's space on the canvas: the draft, the
// published maps, and what a change would do.
package network

import (
	"context"
	"path/filepath"

	"github.com/KucherenkoIvan/go-kernel/events"
	kernelsqlite "github.com/KucherenkoIvan/go-kernel/sqlite"
	"github.com/gin-gonic/gin"
	"golang.org/x/sync/errgroup"

	localapiv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/localapi/v1"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/builds"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/folder"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/outside"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/rest"
	sqliteadapter "github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/sqlite"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/ssh"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/thinkpol"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/backup"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/begin"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/edit"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/setup"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type Feature struct {
	handlers *rest.Handlers
	changes  *rest.Changes
	folder   *folder.Folder
	machines *thinkpol.Machines
	commands *edit.Commands
	setups   *setup.Commands
	backups  *backup.Commands
	shell    *ssh.Shell
}

// Check says what is wrong with a folder before anything is written there: it is no space's
// and no space can begin in it.
func Check(dir string) error { return folder.Check(dir) }

// New wires port → adapter, then use-cases, then transport. It fails as Check does.
// sshConfig is a file for ssh to use instead of the admin's own settings, or empty.
func New(dir, sshConfig string, db *kernelsqlite.Client, pub *events.ChannelPublisher, api localapiv1.LocalServiceClient) (*Feature, error) {
	spaces, err := folder.New(dir, sqliteadapter.New(db), api)
	if err != nil {
		return nil, err
	}
	changes := rest.NewChanges()
	pub.Subscribe(events.Handler{Name: "changes", Events: []string{domain.SpaceChangedEventName}, Handle: changes.Handle})
	machines := thinkpol.New(api, spaces, changes.Tell)
	commands := edit.NewCommands(db, spaces, spaces, machines, pub)
	shell := ssh.New(sshConfig, filepath.Join(dir, folder.KnownHosts))
	setups := setup.NewCommands(spaces, commands, shell, spaces, builds.Builds{}, outside.Outside{}, changes.Tell)
	pub.Subscribe(events.Handler{Name: "setup", Events: []string{domain.MapPublishedEventName}, Handle: setups.Published})
	backups := backup.NewCommands(spaces, spaces, machines, changes.Tell)
	pub.Subscribe(events.Handler{Name: "backup", Events: []string{domain.BackupOutdatedEventName}, Handle: backups.Outdated})
	return &Feature{
		handlers: rest.NewHandlers(begin.NewCommands(spaces, spaces, spaces, machines, commands, changes.Tell), commands, edit.NewQueries(spaces, machines), setups, setup.NewQueries(spaces, setups), backup.NewQueries(spaces, spaces, backups), changes),
		changes:  changes, folder: spaces, machines: machines, commands: commands, setups: setups, backups: backups, shell: shell,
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
	all.Go(func() error { return f.backups.Run(ctx) })
	all.Go(func() error {
		defer f.shell.Close()
		return f.setups.Run(ctx)
	})
	return all.Wait()
}
