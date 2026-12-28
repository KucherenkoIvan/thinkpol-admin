package folder

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// A space begins in an empty folder: its spec comes first, with nothing but a name, then
// its keys. The files say how far it is.

func missing(path string) bool {
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// lacks says what a new space has to get next. A folder with a part of a space that a new
// one doesn't have yet is an error: something was lost there.
func (f *Folder) lacks() (part domain.Part, name string, err error) {
	if missing(f.links.Spec) {
		files, err := os.ReadDir(f.dir)
		for _, file := range files {
			if !strings.HasPrefix(file.Name(), ".") && !strings.HasPrefix(file.Name(), "tpol-admin.db") {
				return "", "", errors.New(f.dir + " has no spec.yaml and isn't empty: a new space needs an empty folder")
			}
		}
		return domain.ItsName, "", err
	}
	if !missing(filepath.Join(f.links.KeysDir, devmap.SpaceKeyFile)) || !missing(filepath.Join(f.links.KeysDir, devmap.TrustFile)) {
		return "", "", nil
	}
	text, err := os.ReadFile(f.links.Spec)
	if err != nil {
		return "", "", err
	}
	s, err := devmap.ParseSpec(f.links.Spec, text, os.LookupEnv)
	if err != nil {
		return "", "", err
	}
	if files, _ := os.ReadDir(f.links.KeysDir); len(s.Nodes)+len(files) > 0 || !missing(f.links.Map) {
		return "", "", errors.New(filepath.Join(f.links.KeysDir, devmap.SpaceKeyFile) + " is missing, and the space isn't new")
	}
	return domain.ItsKeys, s.SpaceName, nil
}

// liveSpec is what the last map was built from. Before the first that is a spec with nothing
// but the space's name.
func (r reading) liveSpec() source {
	if len(r.past) > 0 {
		return r.past[0]
	}
	s, err := devmap.ParseSpec(r.draft.File, []byte(devmap.NewSpecText(r.draft.SpaceName)), nil)
	if err != nil {
		panic(err) // the name is from a spec
	}
	return source{s, ids{}}
}

// Begin gives the space its name.
func (f *Folder) Begin(ctx context.Context, name string) error {
	lacks, _, err := f.lacks()
	if err != nil {
		return f.outcome(err)
	}
	if lacks != domain.ItsName {
		return &ports.RefusedError{Reason: "this folder has a space already"}
	}
	saved, err := f.saved.Get(ctx, ddd.NoTransaction)
	if err != nil {
		return f.outcome(err)
	}
	if saved.Draft.Source != "" {
		return &ports.RefusedError{Reason: "tpol-admin.db is of a space that was here before"}
	}
	return f.outcome(devmap.WriteNew(f.links.Spec, []byte(devmap.NewSpecText(name))))
}

// RecoveryKey is that of the space's new keys, which are only in memory until KeepKeys.
func (f *Folder) RecoveryKey() (ports.RecoveryKey, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	lacks, _, err := f.lacks()
	if err != nil {
		return ports.RecoveryKey{}, f.outcome(err)
	}
	if lacks != domain.ItsKeys {
		return ports.RecoveryKey{}, &ports.RefusedError{Reason: "the space has its keys"}
	}
	if f.keys == nil {
		keys, err := devmap.NewSpaceKeys(nil)
		if err != nil {
			return ports.RecoveryKey{}, f.outcome(err)
		}
		f.keys = &keys
	}
	return ports.RecoveryKey{Space: f.keys.ID.String(), File: devmap.RecoveryKeyFile, Text: f.keys.RecoveryText()}, nil
}

// KeepKeys writes the space's keys but for the recovery key, and forgets that.
func (f *Folder) KeepKeys(space string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.keys != nil && f.keys.ID.String() == space {
		err := devmap.WriteSpace(f.links.KeysDir, *f.keys)
		if err == nil {
			f.keys = nil
		}
		return f.outcome(err)
	}
	if trust, err := devmap.ReadTrust(filepath.Join(f.links.KeysDir, devmap.TrustFile)); err == nil && trust.SpaceID.String() == space {
		return nil // another tab was first
	}
	return &ports.RefusedError{Reason: "this is another recovery key by now: save it again"}
}
