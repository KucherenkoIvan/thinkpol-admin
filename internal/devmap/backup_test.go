package devmap

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

func files(t *testing.T, dir string) (names []string) {
	t.Helper()
	all, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range all {
		names = append(names, f.Name())
	}
	return names
}

func TestTheLastTenBackupsStayBesideWhatIsNotOurs(t *testing.T) {
	dir := t.TempDir()
	key := func(b byte) Keys { return Keys{Signing: ed25519.NewKeyFromSeed(bytes.Repeat([]byte{b}, 32))} }
	ours, others := BackupsOf(dir, key(1)), BackupsOf(dir, key(2))
	first := time.Unix(1_800_000_000, 0)
	theirs := filepath.Base(others.path(first))
	left := []string{"notes.txt", backupPrefix + "old" + ours.suffix, strings.TrimSuffix(filepath.Base(ours.path(first)), ".backup") + " (copy).backup"}
	for _, name := range left {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("theirs"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if newest, err := ours.Newest(); newest != nil || err != nil {
		t.Errorf("before the first the newest is %q, %v", newest, err)
	}
	for i := range 13 {
		if err := others.Add(first, []byte("of another app")); err != nil {
			t.Fatal(err)
		}
		if err := ours.Add(first.Add(time.Duration(i)*time.Hour), []byte{byte(i)}); err != nil {
			t.Fatal(err)
		}
	}
	want := append(slices.Clone(left), theirs)
	for i := 3; i < 13; i++ {
		want = append(want, filepath.Base(ours.path(first.Add(time.Duration(i)*time.Hour))))
	}
	slices.Sort(want)
	if got := files(t, dir); !slices.Equal(got, want) {
		t.Errorf("the folder has\n%q, not\n%q", got, want)
	}
	if newest, err := ours.Newest(); err != nil || !bytes.Equal(newest, []byte{12}) {
		t.Errorf("the newest is %v, %v", newest, err)
	}
}

func TestABackupThatWasCutOff(t *testing.T) {
	dir := t.TempDir()
	b, at := BackupsOf(dir, Keys{Signing: ed25519.NewKeyFromSeed(make([]byte, 32))}), time.Unix(1_800_000_000, 0)
	if err := os.WriteFile(filepath.Join(dir, "."+filepath.Base(b.path(at))+".123"), []byte("ha"), 0o600); err != nil {
		t.Fatal(err)
	}
	if newest, err := b.Newest(); newest != nil || err != nil {
		t.Errorf("a half one is the newest: %q, %v", newest, err)
	}
	if there, err := b.Has(at); there || err != nil {
		t.Errorf("a half one is enough: %v, %v", there, err)
	}
}

func TestAFolderForBackupsThatIsGone(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "drive")
	b := BackupsOf(dir, Keys{Signing: ed25519.NewKeyFromSeed(make([]byte, 32))})
	if err := b.Add(time.Unix(1_800_000_000, 0), []byte("whole")); err == nil {
		t.Error("the backup is somewhere")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("a folder was made in its place")
	}
	if _, err := b.Has(time.Unix(0, 0)); err == nil {
		t.Error("nothing is wrong with it")
	}
}

func TestTheRecoveryKeyAsItIsTyped(t *testing.T) {
	k, err := NewSpaceKeys(nil)
	if err != nil {
		t.Fatal(err)
	}
	digits := hex.EncodeToString(k.Recovery.Seed())
	for name, text := range map[string]string{
		"its file": string(k.RecoveryText()), "digits": digits, "off paper": " " + strings.ToUpper(digits[:32]) + "\n" + digits[32:] + "\n",
	} {
		if got, err := ParseRecoveryKey(text); err != nil || !got.Equal(k.Recovery) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, text := range []string{"", digits[1:], digits + "0", strings.Repeat("g", 64), digits + digits} {
		if _, err := ParseRecoveryKey(text); err == nil {
			t.Errorf("%d characters are a key", len(text))
		}
	}
}

// A restore of a restored space, from an older backup than the first one's: each is newer
// than all before for the nodes.
func TestTheEpochOfARestoreGoesOn(t *testing.T) {
	b := newBuilder(t)
	now := time.Now().Truncate(time.Second)
	keys := b.opts.KeysDir
	if err := WriteSpace(keys, b.f.space); err != nil {
		t.Fatal(err)
	}
	first := b.build(now)
	recovery := b.f.space.Recovery
	backup, k, err := ReadBackup(keys)
	if err != nil {
		t.Fatal(err)
	}
	if k.Recovery != nil || !backup.Of().Equal(now) {
		t.Fatalf("before any restore it is of %v, with the record %x", backup.Of(), k.Recovery)
	}
	var was uint64
	for _, clock := range []time.Time{now.Add(time.Hour), now.Add(2 * time.Hour)} {
		sealed, err := backup.Seal(recovery.Public().(ed25519.PublicKey))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(sealed, []byte("link-secrets")) {
			t.Error("the backup is readable")
		}
		opened, err := OpenBackup(sealed, recovery)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		if _, err := opened.RestoreKeys(dir, recovery, clock); err != nil {
			t.Fatal(err)
		}
		if backup, k, err = ReadBackup(dir); err != nil {
			t.Fatal(err)
		}
		r, err := netmap.OpenRecovery(k.Recovery, k.RecoveryKey)
		if err != nil || r.KeyEpoch <= was || !r.SigningKey.Equal(k.Trust().SigningKey) || r.SigningKey.Equal(b.f.keys.Trust().SigningKey) {
			t.Fatalf("epoch %d after %d, %v", r.KeyEpoch, was, err)
		}
		was = r.KeyEpoch
	}

	late := t.TempDir()
	if _, err := backup.RestoreKeys(late, recovery, now.Add(-time.Hour)); err == nil || len(files(t, late)) > 0 {
		t.Errorf("by a clock that is behind the backup it left %q, %v", files(t, late), err)
	}

	// whoever has the lost computer has the links' secrets too
	b.opts.KeysDir = t.TempDir()
	at := now.Add(3 * time.Hour)
	if _, err := backup.RestoreKeys(b.opts.KeysDir, recovery, at); err != nil {
		t.Fatal(err)
	}
	if b.f.keys, err = LoadKeys(b.opts.KeysDir, b.f.spec); err != nil {
		t.Fatal(err)
	}
	replaced(t, first, b.build(at), at.Add(30*day))
}
