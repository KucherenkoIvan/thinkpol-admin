// Package ports defines the feature's infrastructure contracts. Adapters
// implement them; feature.go binds them.
package ports

import (
	"cmp"
	"context"
	"net/netip"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

type SpaceRepository interface {
	Get(ctx context.Context, tx ddd.Transaction) (*domain.Space, error)
	Save(ctx context.Context, tx ddd.Transaction, space *domain.Space) error
}

// NewSpace is a folder in which a space begins.
type NewSpace interface {
	// Begin gives the space its name.
	Begin(ctx context.Context, name string) error
	// RecoveryKey is of keys that are kept nowhere yet: another one after the app was closed.
	RecoveryKey() (RecoveryKey, error)
	// KeepKeys keeps the other keys, once the admin has the recovery key of that space. It
	// isn't here any more then.
	KeepKeys(space string) error
	// Restore makes the space of a backup there, with a signing key of its own. The recovery
	// key is kept nowhere.
	Restore(ctx context.Context, backup []byte, recoveryKey string) error
}

// Backups are files that only the space's recovery key opens.
type Backups interface {
	// SuggestBackups is a folder that may do, or empty.
	SuggestBackups() string
	// BackupFolder is the folder that the admin means, there and whole.
	BackupFolder(path string) (string, error)
	// KeepBackup sees that the folder has a backup of the last map, and says when that was
	// made, if there is one. The computer is the admin's node, empty while that is unknown.
	KeepBackup(ctx context.Context, folder string, computer domain.NodeID) (time.Time, error)
	// CheckBackup opens the newest, and says when its map was made.
	CheckBackup(folder, recoveryKey string) (time.Time, error)
}

// RecoveryKey is the file for the admin to keep away from this computer.
type RecoveryKey struct {
	Space, File string
	Text        []byte
}

func (k RecoveryKey) String() string   { return "RecoveryKey(" + k.Space + ", redacted)" }
func (k RecoveryKey) GoString() string { return k.String() }

type CanvasReader interface {
	Canvas(ctx context.Context, tx ddd.Transaction) (domain.CanvasReadModel, error)
}

// RefusedError is what the space's folder or its builder has against what was asked.
type RefusedError struct{ Reason string }

func (e *RefusedError) Error() string { return e.Reason }

// KeyTakenError is about a file that a node needs, with another machine's key in it.
type KeyTakenError struct{ File string }

func (e *KeyTakenError) Error() string { return e.File + " has another key" }

// FailedError is what went wrong while doing it: a disk, the database, thinkpol.
type FailedError struct{ Reason string }

func (e *FailedError) Error() string { return e.Reason }

// Builder makes maps of the space, of the one that was read only. A device that
// joins has a map made for it alone. The servers are named as in the last map.
type Builder interface {
	// Build gives the computer, the admin's node, a way to ask every server how it is.
	Build(ctx context.Context, space *domain.Space, computer domain.NodeID, anyway bool) error
	// LastMap is as it was sent to the nodes.
	LastMap() (sealed []byte, version uint64, err error)
	// Invite may return an invite with an error: then only its map wasn't sent.
	Invite(ctx context.Context, device, server string) (*domain.Invite, error)
	// Approve lets the machine that shows the join code in, as the device is drawn. Exit is
	// empty for a device that has none.
	Approve(ctx context.Context, device domain.Node, exit, code string) error
	Decline(ctx context.Context, invite string) error
}

// Machines say how the live network is doing, and take its last map.
type Machines interface {
	Health(ctx context.Context) (domain.Health, error)
	// Watch has every node asked how it is while a page is open, until stop. Closely: the
	// admin looks at one, so they say it again and again, with figures.
	Watch(closely bool) (stop func())
	// Samples are the last hour's delays in milliseconds, the newest last, 0 where
	// nothing came through.
	Samples(ctx context.Context, link domain.Pair) ([]float64, error)
	// Send gives this computer the last map. In no space yet, it becomes a node with it.
	Send(ctx context.Context) error
	// MakeKeys returns the public file of the node that this computer is to be. Asked again
	// it is the same one.
	MakeKeys(ctx context.Context) ([]byte, error)
	// Sent is for a map that the Builder sent.
	Sent()
}

// Live is the last map as the nodes know it.
type Live struct {
	Space   string
	Name    string // the space's
	Version uint64
	Nodes   map[netip.Addr]domain.NodeID // by their overlay addresses
	Telling []domain.NodeID              // how they are
	Servers []domain.NodeID
}

type LiveMap interface {
	Live() Live
	MapFile() string
	// Trust is the space's public file.
	Trust() ([]byte, error)
	// Codes are the join codes of the machines that ask to join, by the places they ask for:
	// sealed is what they left at the servers.
	Codes(sealed map[string][]byte) (map[string]string, error)
	// Records opens what a node said of itself, and leaves out what this app has no key for.
	// Unreadable: the last one is such.
	Records(node domain.NodeID, sealed [][]byte) (records []domain.Record, unreadable bool, err error)
}

// SpaceFiles are what a machine that is set up needs of the space. Nothing in them is secret.
type SpaceFiles interface {
	// Trust is the space's public file.
	Trust() ([]byte, error)
	// LastMap is as it was sent to the nodes.
	LastMap() (sealed []byte, version uint64, err error)
	// SigningKey is the public half in hex, as a map of the space has it.
	SigningKey() (string, error)
	// NodeOf is the id in a node's public file.
	NodeOf(public []byte) (domain.NodeID, error)
	// AddPublic keeps the public file of a node under its name.
	AddPublic(name string, public []byte) error
	// CanRun is an error where thinkpol doesn't run these switches together.
	CanRun(switches domain.Switches) error
}

// Shell runs commands on other machines, as the admin's own ssh does.
type Shell interface {
	// Addresses are those that the admin's computer has a name for.
	Addresses() []string
	// Run returns what the command printed. It fails with a ShellError.
	Run(ctx context.Context, address string, command Command) (string, error)
	// Accept takes in the key of a machine that wasn't known, if it is still that one.
	Accept(ctx context.Context, address, fingerprint string) error
}

type Command struct {
	Script string   // for sh, never put together from anything
	Args   []string // $1 and on in it
	Input  []byte
}

// ShellError is why a command didn't end well.
type ShellError struct {
	Kind ShellErrorKind
	// Says is one line: a new key's fingerprint, or what ssh or the command said.
	Says string
}

func (e *ShellError) Error() string { return cmp.Or(e.Says, string(e.Kind)) }

type ShellErrorKind string

const (
	NewHostKey     ShellErrorKind = "it isn't known yet"
	ChangedHostKey ShellErrorKind = "its host key has changed"
	NoKeyThere     ShellErrorKind = "it doesn't know your ssh key"
	NotReached     ShellErrorKind = "not reached"
	CommandFailed  ShellErrorKind = "the command failed"
)

// Builds are the thinkpol binaries for other machines.
type Builds interface {
	Thinkpol(arch string) ([]byte, error)
}

// Outside is what this computer sees of a machine, as any other would.
type Outside interface {
	// Reached says whether anything answers at a port, a refusal too.
	Reached(ctx context.Context, at netip.AddrPort) bool
	// AnswersAs fails unless a visitor would take it for the site.
	AnswersAs(ctx context.Context, at netip.AddrPort, site string) error
}

type EventProducer interface {
	Publish(ctx context.Context, tx ddd.Transaction, events ...ddd.DomainEvent) error
}
