package devmap

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

// historyDir is in the key directory: its files hold the specs' variables.
const historyDir = "maps"

// NeverBuilt says that no map was made here yet. The first may have been cut off when only
// this package had begun to keep it.
func NeverBuilt(keysDir, out string) bool {
	for _, path := range []string{filepath.Join(keysDir, SecretsFile), out} {
		if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
			return false
		}
	}
	files, err := os.ReadDir(filepath.Join(keysDir, historyDir))
	return len(files) <= 1 && (err == nil || errors.Is(err, fs.ErrNotExist))
}

func (p *published) keep(keysDir string) error {
	if p == nil {
		return nil
	}
	dir := filepath.Join(keysDir, historyDir)
	path := filepath.Join(dir, strconv.FormatUint(p.Version, 10)+".json")
	if _, err := os.Lstat(path); err == nil {
		return nil
	}
	data, err := json.MarshalIndent(p, "", "  ")
	if err == nil {
		err = os.MkdirAll(dir, 0o700)
	}
	if err != nil {
		return err
	}
	file, err := stage(path, append(data, '\n'))
	if err != nil {
		return err
	}
	defer file.discard()
	return file.commit()
}

// PastMap is what a map was built from.
type PastMap struct {
	Version uint64
	Spec    *Spec
	Nodes   map[string]NodePublic
}

// History is every map built in the folder since it is kept, the oldest first,
// with last as the last of them.
func (last *Published) History(keysDir string) ([]PastMap, error) {
	files, err := os.ReadDir(filepath.Join(keysDir, historyDir))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	var all []PastMap
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(keysDir, historyDir, f.Name()))
		if err != nil {
			return nil, err
		}
		var p published
		// A later one than the last was never finished; one that can't be read
		// any more is of an older format.
		if json.Unmarshal(data, &p) != nil || p.Version >= last.Version() {
			continue
		}
		if spec, err := p.spec(); err == nil {
			all = append(all, PastMap{p.Version, spec, p.Nodes})
		}
	}
	slices.SortFunc(all, func(a, b PastMap) int { return int(a.Version) - int(b.Version) }) //nolint:gosec // Unix times
	return append(all, PastMap{last.Version(), last.Spec, last.keys.Nodes}), nil
}

// Left says that a machine with these keys was in the space, and isn't in the last map. Its
// public file may go then: the earlier maps have the keys.
func Left(history []PastMap, pub NodePublic) bool {
	has := func(m PastMap) bool {
		return slices.Contains(slices.Collect(maps.Values(m.Nodes)), pub)
	}
	return slices.ContainsFunc(history, has) && !has(history[len(history)-1])
}

// Preview is what a map built from a spec now would do.
type Preview struct {
	CutOff []CutNode
	// Reconnect are the links that both maps have and that don't stay up.
	Reconnect [][2]netmap.NodeID
	IPv4      map[netmap.NodeID]netip.Addr
}

// LookAhead builds nothing.
func LookAhead(s *Spec, k Keys, keysDir string, now time.Time) (Preview, error) {
	path := filepath.Join(keysDir, SecretsFile)
	secrets, _, err := nextSecrets(path, k, BuildOptions{Now: now}, false)
	if err != nil {
		return Preview{}, err
	}
	next, _, err := Plan(s, k, 1, secrets)
	if err != nil {
		return Preview{}, err
	}
	p := Preview{IPv4: map[netmap.NodeID]netip.Addr{}}
	for _, r := range next.Recipients {
		p.IPv4[r.Section.Node.ID] = r.Section.Node.IPv4
	}
	if secrets.last == nil || secrets.published == nil {
		return p, nil
	}
	p.CutOff = secrets.last.cutOff(secrets.next, k.order(s))
	was, err := secrets.published.spec()
	if err != nil {
		return Preview{}, err
	}
	k.Nodes = secrets.published.Nodes
	if secrets, err = readSecrets(path, k.Space, now); err != nil {
		return Preview{}, err
	}
	last, _, err := Plan(was, k, 1, secrets)
	if err != nil {
		return Preview{}, err
	}
	before := map[[2]netmap.NodeID]netmap.Link{}
	for _, r := range last.Recipients {
		for _, l := range r.Section.Links {
			before[[2]netmap.NodeID{r.Section.Node.ID, l.Peer}] = l
		}
	}
	for _, r := range next.Recipients {
		for _, l := range r.Section.Links {
			ends := [2]netmap.NodeID{r.Section.Node.ID, l.Peer}
			// what thinkpol compares to keep a connection (path.Node.Update)
			if old, both := before[ends]; both && !reflect.DeepEqual(old.Endpoints, l.Endpoints) {
				p.Reconnect = append(p.Reconnect, ends)
			}
		}
	}
	return p, nil
}
