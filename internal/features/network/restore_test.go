package network_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/example"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/folder"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/thinkpol"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/backup"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/setup"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// backedUp is a space of a server and a laptop, and its backup.
func backedUp(t *testing.T) (b *beginner, backup []byte) {
	t.Helper()
	b = newBeginner(t)
	link := domain.Between(b.drawn(), b.node("laptop"))
	b.ok(b.edits.Act(t.Context(), domain.Do(domain.SetSuspend(link, "false"))))
	b.ok(os.WriteFile(filepath.Join(b.dir, folder.KnownHosts), []byte("rented"), 0o600))
	b.ok(b.edits.Publish(t.Context(), true))
	backup = backupOf(b, b.node("laptop")) // the machine hasn't the map yet, as in the app
	b.ok(b.setups.Published(t.Context(), b.published))
	b.healthy(inSpace)
	b.until(idle)
	return b, backup
}

func backupOf(b *beginner, computer domain.NodeID) []byte {
	b.t.Helper()
	dir := b.t.TempDir()
	for range 2 {
		if of, err := b.KeepBackup(b.t.Context(), dir, computer); err != nil || of.Unix() != int64(b.space().Last().Last) { //nolint:gosec // a time
			b.t.Fatalf("a backup of %v, %v", of, err)
		}
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		b.t.Fatalf("one map has the backups %v, %v", files, err)
	}
	backup, err := os.ReadFile(filepath.Join(dir, files[0].Name()))
	b.ok(err)
	return backup
}

// restored is the space on another computer, with the same machine to reach over SSH.
func restored(t *testing.T, from *beginner, backup []byte) *beginner {
	t.Helper()
	b := newNobody(t)
	b.there.Machine, b.there.others = from.there.Machine, from.there.others
	b.ok(b.begins.Restore(t.Context(), backup, string(from.key.Text)))
	b.healthy(func(h domain.Health) bool { return h.Joins })
	return b
}

func signingKey(b *beginner) string {
	b.t.Helper()
	key, err := b.SigningKey()
	b.ok(err)
	return key
}

func TestASpaceIsRestoredOnAnotherComputer(t *testing.T) {
	old, backup := backedUp(t)
	server, lost := old.node("rented"), old.node("laptop")
	b := restored(t, old, backup)

	was, is := old.space(), b.space()
	if signingKey(b) == signingKey(old) {
		t.Error("the signing key is the lost one")
	}
	if !is.Restored.Is() || is.Restored.Of.Unix() != int64(was.Last().Last) || is.Restored.Computer != lost { //nolint:gosec // a time
		t.Errorf("%+v, of the map %d", is.Restored, was.Last().Last)
	}
	if is.Draft.Node(lost) != nil || is.Draft.Node(server) == nil || is.Last().Network.Node(lost) == nil {
		t.Errorf("the draft has %+v", is.Draft.Nodes)
	}
	if m := b.until(idle); m.SSH != "root@rented" || m.Card != "" {
		t.Errorf("the machine at %q says %q", m.SSH, m.Card)
	}
	if hosts, err := os.ReadFile(filepath.Join(b.dir, folder.KnownHosts)); string(hosts) != "rented" {
		t.Errorf("the accepted host keys are %q, %v", hosts, err)
	}
	b.ok(b.setups.SetUp(t.Context(), server)) // repairs it, and has no map to bring yet
	if m := b.until(func(v setup.MachineView) bool { return v.Stage != setup.SettingUp }); m.Card != "" {
		t.Errorf("repaired before the first map, the machine says %q: %+v", m.Card, m)
	}
	b.ok(b.edits.Act(t.Context(), (*domain.Space).Undo))
	if b.space().Draft.Node(lost) == nil {
		t.Error("the lost computer can't be taken back")
	}
	b.ok(b.edits.Act(t.Context(), (*domain.Space).Redo))

	b.ok(b.begins.AddComputer(t.Context(), domain.Switches{Tunnel: true}))
	me := b.space().Computer
	draft := b.space().Draft
	n, link := draft.Node(me), draft.Link(domain.Between(me, server))
	if n == nil || n.ExitNode != server || link == nil || link.Suspend != "false" {
		t.Fatalf("this computer has %+v and %+v, not what the lost one had", n, link)
	}
	b.publish()
	b.healthy(inSpace)
	b.until(idle)
	trust, err := devmap.ReadTrust(filepath.Join(old.dir, "keys", devmap.TrustFile))
	b.ok(err)
	section, err := b.there.MapThere(trust) // the old trust: nothing else is on the nodes
	if err != nil || len(section.Inbound) != 1 || section.Inbound[0].Peer.String() != string(me) {
		t.Errorf("the server has %+v, %v", section.Inbound, err)
	}
	after := b.space()
	if after.Restored.Is() || after.Last().Last <= was.Last().Last || after.Last().Network.Node(lost) != nil {
		t.Errorf("after the first map: %+v, version %d", after.Restored, after.Last().Last)
	}
}

// A thief with the old signing key may have given the machine any version.
func TestARestoredSpacesMapReplacesAnyOfTheOldKey(t *testing.T) {
	old, backup := backedUp(t)
	b := restored(t, old, backup)
	b.ok(b.begins.AddComputer(t.Context(), domain.Switches{Tunnel: true}))
	b.ok(b.there.RunsMap("99999999999"))
	b.publish()
	b.healthy(inSpace)
	b.until(idle)
	trust, err := devmap.ReadTrust(filepath.Join(old.dir, "keys", devmap.TrustFile))
	b.ok(err)
	if section, err := b.there.MapThere(trust); err != nil || section.Inbound[0].Peer.String() != string(b.space().Computer) {
		t.Errorf("the machine kept the old key's map: %v", err)
	}
}

// The computer that a restore takes out is known before thinkpol has said which it is.
func TestABackupMadeWhileThinkpolIsOff(t *testing.T) {
	old, _ := backedUp(t)
	dir := t.TempDir()
	old.ok(old.edits.Act(t.Context(), domain.KeepBackups(dir, old.BackupFolder)))
	if of, err := old.KeepBackup(t.Context(), dir, ""); err == nil {
		t.Errorf("a backup of %v that names no computer", of)
	}
	ctx, stop := context.WithCancel(t.Context())
	made := make(chan struct{}, 1)
	off := thinkpol.New(nil, old.admin, func() {}) // never asked
	backups := backup.NewCommands(old.admin, old.admin, off, func() { made <- struct{}{} })
	ended := make(chan error)
	go func() { ended <- backups.Run(ctx) }()
	<-made
	stop()
	old.ok(<-ended)
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 {
		t.Fatalf("the folder has %v, %v", files, err)
	}
	file, err := os.ReadFile(filepath.Join(dir, files[0].Name()))
	old.ok(err)
	b, lost := restored(t, old, file), old.node("laptop")
	if s := b.space(); s.Restored.Computer != lost || s.Draft.Node(lost) != nil {
		t.Errorf("%q is taken out, not %q", s.Restored.Computer, lost)
	}
}

func TestARestoreThatFailsLeavesTheFolderEmpty(t *testing.T) {
	old, backup := backedUp(t)
	b := newNobody(t)
	other := newBeginner(t)
	left := func() (names []string) {
		files, err := os.ReadDir(b.dir)
		b.ok(err)
		for _, f := range files {
			if !strings.HasPrefix(f.Name(), "tpol-admin.db") && !strings.HasPrefix(f.Name(), ".") {
				names = append(names, f.Name())
			}
		}
		return names
	}
	for _, c := range []struct {
		name      string
		backup    []byte
		key, want string
	}{
		{"another file", []byte("thinkpol"), string(old.key.Text), "no backup"},
		{"another key", backup, string(other.key.Text), "doesn't open"},
		{"no key", backup, "correct horse", "64 digits"},
		{"half a backup", backup[:len(backup)/2], string(old.key.Text), "doesn't open"},
		{"a changed backup", append(bytes.Clone(backup[:len(backup)-1]), backup[len(backup)-1]^1), string(old.key.Text), "doesn't open"},
	} {
		if err := b.begins.Restore(t.Context(), c.backup, c.key); err == nil || !strings.Contains(reason(err), c.want) {
			t.Errorf("%s: %v", c.name, reason(err))
		}
		if files := left(); len(files) > 0 {
			t.Errorf("%s left %v", c.name, files)
		}
	}

	// one that names a file of the folder that is there
	key, err := devmap.ParseRecoveryKey(string(old.key.Text))
	b.ok(err)
	made, err := devmap.OpenBackup(backup, key)
	b.ok(err)
	made.Secrets.Published.Spec += "\nlists: [{name: x, file: tpol-admin.db}]\n"
	made.Secrets.Published.Lists = make([]netmap.BlobRef, 1)
	made.Files["tpol-admin.db"] = []byte("theirs")
	sealed, err := made.Seal(key.Public().(ed25519.PublicKey))
	b.ok(err)
	if err := b.begins.Restore(t.Context(), sealed, string(old.key.Text)); err == nil || !strings.Contains(reason(err), "is there already") {
		t.Errorf("restored over the database: %v", reason(err))
	}
	if _, err := os.Stat(filepath.Join(b.dir, "tpol-admin.db")); err != nil || len(left()) > 0 {
		t.Errorf("there is %v, %v", left(), err)
	}
	b.ok(b.begins.Restore(t.Context(), backup, string(old.key.Text)))
	if err := b.begins.Restore(t.Context(), backup, string(old.key.Text)); err == nil || !strings.Contains(reason(err), "a space already") {
		t.Errorf("restored twice: %v", reason(err))
	}
}

// The machine that this computer is linked to is enough: the others hear of the map.
func TestARestoredSpaceWithAMachineThatIsOff(t *testing.T) {
	old := newBeginner(t)
	server := old.drawn()
	old.there.others = map[string]example.Machine{"root@other": example.MachineAt(t.TempDir(), "other")}
	old.ok(old.there.others["root@other"].Set("", ""))
	old.ok(old.setups.SetUp(t.Context(), old.asked("root@other")))
	all := func(is func(setup.MachineView) bool) func(setup.MachineView) bool {
		return func(setup.MachineView) bool {
			return !slices.ContainsFunc(old.machines(), func(v setup.MachineView) bool { return !is(v) })
		}
	}
	old.until(all(func(v setup.MachineView) bool { return v.Card == "ready" }))
	old.ok(old.edits.Pull(t.Context(), domain.Physical, server, old.node("other")))
	old.publish()
	old.healthy(inSpace)
	old.until(all(idle))
	b := restored(t, old, backupOf(old, old.node("laptop")))
	b.there.off = "root@other"
	b.ok(b.begins.AddComputer(t.Context(), domain.Switches{Tunnel: true}))
	b.publish()
	b.healthy(inSpace)
}

// Nobody brings the others the new map: they join again.
func TestARestoredSpaceWithoutAServer(t *testing.T) {
	old := newBeginner(t)
	old.here.Allow(false)
	old.twoHomes()
	b := restored(t, old, backupOf(old, old.node("laptop")))
	b.ok(b.begins.AddComputer(t.Context(), domain.Switches{LAN: true}))
	if err := b.edits.Publish(t.Context(), true); reason(err) != "remove laptop-2: it has to join again" {
		t.Fatalf("%q", reason(err))
	}
	b.ok(b.edits.Act(t.Context(), domain.Do(domain.Remove(b.node("laptop-2")))))
	b.ok(b.edits.Publish(t.Context(), true))
	b.healthy(inSpace)
}
