// Package backup keeps the space's backups in the folder that the admin picked.
package backup

import (
	"context"
	"sync"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
)

// lookEvery is how soon a drive that is back gets the backup it missed.
const lookEvery = time.Minute

type Commands struct {
	spaces   ports.SpaceRepository
	files    ports.Backups
	machines ports.Machines
	tell     func() // that the view has changed
	now      chan struct{}

	mu   sync.Mutex
	last outcome
}

// outcome is of the last look at the folder.
type outcome struct {
	of      time.Time // when the last map was made, which the folder has
	problem string
}

func NewCommands(spaces ports.SpaceRepository, files ports.Backups, machines ports.Machines, tell func()) *Commands {
	return &Commands{spaces: spaces, files: files, machines: machines, tell: tell, now: make(chan struct{}, 1)}
}

// Run makes the backup that is missing until ctx ends. Nothing else waits for the folder:
// its drive may not answer.
func (c *Commands) Run(ctx context.Context) error {
	tick := time.NewTicker(lookEvery)
	defer tick.Stop()
	for {
		var now outcome
		var err error
		if now.of, err = c.keep(ctx); err != nil {
			now = outcome{problem: err.Error()}
		}
		c.mu.Lock()
		changed := c.last != now
		c.last = now
		c.mu.Unlock()
		if changed {
			c.tell()
		}
		select {
		case <-c.now:
		case <-tick.C:
		case <-ctx.Done():
			return nil
		}
	}
}

// Changed is an event's: the change may be a new map.
func (c *Commands) Changed(context.Context, ddd.DomainEvent) error {
	select {
	case c.now <- struct{}{}:
	default: // Run hasn't come to the one before
	}
	return nil
}

func (c *Commands) keep(ctx context.Context) (of time.Time, err error) {
	space, err := c.spaces.Get(ctx, ddd.NoTransaction)
	if err != nil {
		return of, err
	}
	state := space.Snapshot()
	if state.Backups == "" || state.Lacks != "" {
		return of, nil
	}
	health, err := c.machines.Health(ctx)
	if err != nil {
		return of, err
	}
	computer := health.Self
	if computer == "" { // thinkpol is off or hasn't answered yet
		computer = state.Computer
	}
	return c.files.KeepBackup(ctx, state.Backups, computer)
}

type Queries struct {
	canvas   ports.CanvasReader
	files    ports.Backups
	commands *Commands
}

func NewQueries(canvas ports.CanvasReader, files ports.Backups, commands *Commands) *Queries {
	return &Queries{canvas, files, commands}
}

// Folder is the one that the admin means by a path.
func (q *Queries) Folder(path string) (string, error) {
	folder, err := q.files.BackupFolder(path)
	return folder, ports.Meant(err)
}

// Check tries a recovery key on the newest backup, and says when its map was made.
func (q *Queries) Check(ctx context.Context, recoveryKey string) (time.Time, error) {
	canvas, err := q.canvas.Canvas(ctx, ddd.NoTransaction)
	if err != nil {
		return time.Time{}, ports.Meant(err)
	}
	of, err := q.files.CheckBackup(canvas.Backups, recoveryKey)
	return of, ports.Meant(err)
}

type BackupView struct {
	Folder    string `json:"folder"`
	Suggested string `json:"suggested"` // a folder, where none is picked
	Problem   string `json:"problem"`   // why the folder has no backup of the last map
	Of        int64  `json:"of"`        // when that map was made, if it has one
}

func (q *Queries) View(ctx context.Context) (BackupView, error) {
	canvas, err := q.canvas.Canvas(ctx, ddd.NoTransaction)
	if err != nil {
		return BackupView{}, ports.Meant(err)
	}
	v := BackupView{Folder: canvas.Backups}
	if v.Folder == "" {
		v.Suggested = q.files.SuggestBackups()
	}
	q.commands.mu.Lock()
	defer q.commands.mu.Unlock()
	v.Problem = q.commands.last.problem
	if !q.commands.last.of.IsZero() {
		v.Of = q.commands.last.of.UnixMilli()
	}
	return v, nil
}
