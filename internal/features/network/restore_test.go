package network_test

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/example"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/setup"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// backedUp is a space of a server and a laptop, and its backup.
func backedUp(t *testing.T) (b *beginner, backup []byte) {
	t.Helper()
	b = newBeginner(t)
	b.drawn()
	b.publish()
	b.healthy(inSpace)
	b.until(idle)
	return b, backupOf(b, b.node("laptop"))
}

func backupOf(b *beginner, computer domain.NodeID) []byte {
	b.t.Helper()
	folder := b.t.TempDir()
	for range 2 {
		if of, err := b.KeepBackup(b.t.Context(), folder, computer); err != nil || of.Unix() != int64(b.space().Last().Last) { //nolint:gosec // a time
			b.t.Fatalf("a backup of %v, %v", of, err)
		}
	}
	files, err := os.ReadDir(folder)
	if err != nil || len(files) != 1 {
		b.t.Fatalf("one map has the backups %v, %v", files, err)
	}
	backup, err := os.ReadFile(filepath.Join(folder, files[0].Name()))
	b.ok(err)
	return backup
}

// restored is the space on another computer, with the same machine to reach over SSH.
func restored(t *testing.T, from *beginner, backup []byte) *beginner {
	t.Helper()
	b := newNobody(t)
	b.there.Machine, b.there.others = from.there.Machine, from.there.others
	b.ok(b.begins.Restore(t.Context(), backup, string(from.key.Text)))
	b.healthy(func(h domain.Health) bool { return h.NoSpace })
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
	b.ok(b.edits.Act(t.Context(), (*domain.Space).Undo))
	if b.space().Draft.Node(lost) == nil {
		t.Error("the lost computer can't be taken back")
	}
	b.ok(b.edits.Act(t.Context(), (*domain.Space).Redo))

	b.ok(b.begins.AddComputer(t.Context(), domain.Switches{Tunnel: true}))
	me := b.space().Computer
	if n := b.space().Draft.Node(me); n == nil || n.ExitNode != server || !b.space().Draft.Linked(me) {
		t.Fatalf("this computer has %+v, not what the lost one had", n)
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

func TestARestoreThatFailsLeavesTheFolderEmpty(t *testing.T) {
	old, backup := backedUp(t)
	b := newNobody(t)
	other := newBeginner(t)
	theirs := filepath.Join(b.dir, "known_hosts")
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

	b.ok(os.Mkdir(theirs, 0o700))
	if err := b.begins.Restore(t.Context(), backup, string(old.key.Text)); err == nil {
		t.Error("restored into a folder with something in it")
	}
	if files := left(); !slices.Equal(files, []string{"known_hosts"}) {
		t.Errorf("there is %v", files)
	}
	b.ok(os.Remove(theirs))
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
