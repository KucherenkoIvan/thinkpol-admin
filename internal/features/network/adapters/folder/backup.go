package folder

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// KnownHosts has the host keys that the admin accepted.
const KnownHosts = "known_hosts"

// remembered is what a backup has of domain.Saved.
type remembered struct {
	Positions map[domain.NodeID]domain.Position
	Machines  map[domain.NodeID]domain.Machine
	Computer  domain.NodeID
}

// iCloudDrive is what macOS calls the folder in the owner's home.
const iCloudDrive = "iCloud Drive/"

// place is where a folder is that is written as the admin knows it.
func place(folder string) (string, error) {
	for prefix, at := range map[string]string{"~/": "", iCloudDrive: "Library/Mobile Documents/com~apple~CloudDocs"} {
		if rest, ok := strings.CutPrefix(folder, prefix); ok {
			home, err := os.UserHomeDir()
			return filepath.Join(home, at, rest), err
		}
	}
	return folder, nil
}

// SuggestBackups is where the owner's other computers get them too, if it is there.
// Nothing but its being there is looked at.
func (f *Folder) SuggestBackups() string {
	if drive, err := place(iCloudDrive); err != nil || missing(drive) {
		return ""
	}
	return iCloudDrive + "thinkpol"
}

// BackupFolder makes the last part of the path if that isn't there.
func (f *Folder) BackupFolder(path string) (string, error) {
	folder, err := place(path)
	if err != nil {
		return "", f.outcome(err)
	}
	if !filepath.IsAbs(folder) {
		return "", &ports.RefusedError{Reason: "a folder is like " + map[bool]string{true: `D:\backups`, false: "/Volumes/stick/backups"}[runtime.GOOS == "windows"]}
	}
	if err := os.Mkdir(folder, 0o700); err != nil && !errors.Is(err, fs.ErrExist) {
		return "", &ports.RefusedError{Reason: "no such folder"}
	}
	if at, err := os.Stat(folder); err != nil || !at.IsDir() {
		return "", &ports.RefusedError{Reason: "this is no folder"}
	}
	return filepath.Clean(path), nil
}

func (f *Folder) KeepBackup(ctx context.Context, folder string, computer domain.NodeID) (time.Time, error) {
	folder, err := place(folder)
	if err != nil {
		return time.Time{}, f.outcome(err)
	}
	if missing(folder) {
		return time.Time{}, &ports.RefusedError{Reason: "the folder isn't there"}
	}
	b, keys, err := devmap.ReadBackup(f.links.KeysDir)
	if err != nil || b == nil {
		return time.Time{}, f.outcome(err)
	}
	all := devmap.BackupsOf(folder, keys)
	if there, err := all.Has(b.Of()); err != nil || there {
		return b.Of(), f.outcome(err)
	}
	if computer == "" { // a restore has to take it out of the space
		return time.Time{}, &ports.RefusedError{Reason: "this computer isn't connected"}
	}
	saved, err := f.saved.Get(ctx, ddd.NoTransaction)
	if err != nil {
		return time.Time{}, f.outcome(err)
	}
	if b.App, err = json.Marshal(remembered{saved.Positions, saved.Machines, computer}); err != nil {
		return time.Time{}, f.outcome(err)
	}
	files, err := b.ListFiles()
	if err != nil {
		return time.Time{}, f.outcome(err)
	}
	for _, name := range append(files, KnownHosts) {
		text, err := os.ReadFile(f.path(name))
		if err == nil {
			b.Files[name] = text
		} else if name != KnownHosts || !errors.Is(err, fs.ErrNotExist) {
			return time.Time{}, f.outcome(err)
		}
	}
	sealed, err := b.Seal(keys.RecoveryKey)
	if err == nil {
		err = all.Add(b.Of(), sealed)
	}
	return b.Of(), f.outcome(err)
}

func (f *Folder) CheckBackup(folder, recoveryKey string) (time.Time, error) {
	key, err := devmap.ParseRecoveryKey(recoveryKey)
	if err != nil {
		return time.Time{}, f.outcome(err)
	}
	keys, err := devmap.LoadKeys(f.links.KeysDir, &devmap.Spec{})
	if err != nil {
		return time.Time{}, f.outcome(err)
	}
	if folder, err = place(folder); err != nil {
		return time.Time{}, f.outcome(err)
	}
	newest, err := devmap.BackupsOf(folder, keys).Newest()
	if err != nil {
		return time.Time{}, f.outcome(err)
	}
	if newest == nil {
		return time.Time{}, &ports.RefusedError{Reason: "no backup is there yet"}
	}
	b, err := devmap.OpenBackup(newest, key)
	if err != nil {
		return time.Time{}, f.outcome(err)
	}
	return b.Of(), nil
}

// Restore makes the space in this empty folder again. The spec comes last, for a folder
// without one is no space's; what fails before that leaves the folder empty.
func (f *Folder) Restore(ctx context.Context, backup []byte, recoveryKey string) (err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if lacks, _, err := f.lacks(); err != nil {
		return f.outcome(err)
	} else if lacks != domain.ItsName {
		return &ports.RefusedError{Reason: "this folder has a space already"}
	}
	key, err := devmap.ParseRecoveryKey(recoveryKey)
	if err != nil {
		return f.outcome(err)
	}
	b, err := devmap.OpenBackup(backup, key)
	if err != nil {
		return f.outcome(err)
	}
	var app remembered
	lists, err := b.ListFiles()
	if err == nil {
		err = json.Unmarshal(b.App, &app)
	}
	if err != nil {
		return f.outcome(err)
	}
	var ours []string
	defer func() {
		if err != nil {
			for _, name := range ours {
				err = errors.Join(err, f.outcome(os.RemoveAll(f.path(name))))
			}
			err = errors.Join(err, f.outcome(f.saved.Save(ctx, ddd.NoTransaction, domain.Saved{})))
		}
	}()
	if err := os.Mkdir(f.links.KeysDir, 0o700); err != nil {
		return f.outcome(err)
	}
	ours = append(ours, filepath.Base(f.links.KeysDir))
	spec, err := b.RestoreKeys(f.links.KeysDir, key, time.Now())
	if err != nil {
		return f.outcome(err)
	}
	for _, name := range append(lists, KnownHosts) { // nothing else that somebody may have put in
		text, ok := b.Files[name]
		if !ok {
			continue
		}
		if top, _, _ := strings.Cut(filepath.ToSlash(name), "/"); !slices.Contains(ours, top) {
			if !missing(f.path(top)) {
				return &ports.RefusedError{Reason: top + " is there already"}
			}
			ours = append(ours, top)
		}
		if err := devmap.WriteNew(f.path(name), text); err != nil {
			return f.outcome(err)
		}
	}
	// the backup is from before the machines got the map that it is of
	for _, node := range b.Secrets.Published.Nodes {
		id := domain.NodeID(node.ID.String())
		if m, known := app.Machines[id]; known {
			m.HasMap = b.Secrets.Published.Version
			app.Machines[id] = m
		}
	}
	if err := f.saved.Save(ctx, ddd.NoTransaction, domain.Saved{
		Positions: app.Positions, Machines: app.Machines, Restored: domain.Restored{Of: b.Of(), Computer: app.Computer},
	}); err != nil {
		return f.outcome(err)
	}
	return f.outcome(devmap.WriteNew(f.links.Spec, []byte(spec)))
}
