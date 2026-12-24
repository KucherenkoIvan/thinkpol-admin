package devmap

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

// SecretsFile is in the key directory: private, stays with the map builder.
const SecretsFile = "link-secrets.json"

// secretLife is how old secrets get before the next map replaces them, and how
// long the replaced ones still work: so there are never more than two of a link.
const secretLife = 30 * 24 * time.Hour

const realityListenerKey = "reality listener key"

// Secrets are what the maps of one space share: a secret per link and transport,
// and a key per reality listener. All are replaced together, so that a dialer's
// previous secret always goes with its server's previous key.
type Secrets struct {
	random io.Reader
	space  netmap.SpaceID
	made   time.Time
	kept   map[string]secret
	// used are those of the map being built, all the next file holds.
	used map[string]secret
	// now is when the map is built.
	now    time.Time
	places []Place
	// requestKey opens what machines with a link ask; zero before the first link.
	requestKey netmap.NodePrivateKey
	// published is nil in a file older than links.
	published *published
	// last is nil if the file has none; next is the map's being built.
	last, next *mapShape
}

type secret struct {
	Secret   []byte `json:"secret"`
	Previous []byte `json:"previous,omitempty"` // works until secretLife after made
	// PreviousUntil is for a previous secret that was a link's (Place).
	PreviousUntil time.Time `json:"previous-until,omitzero"`
}

type secretsJSON struct {
	Comment    string            `json:"comment"`
	Space      string            `json:"space-id"`
	Made       time.Time         `json:"made"`
	Secrets    map[string]secret `json:"secrets"`
	RequestKey []byte            `json:"request-key,omitempty"`
	Places     []Place           `json:"places,omitempty"`
	Published  *published        `json:"published,omitempty"`
	LastMap    *mapShape         `json:"last-map,omitempty"`
}

// NewSecrets reads crypto/rand when random is nil.
func NewSecrets(space netmap.SpaceID, now time.Time, random io.Reader) *Secrets {
	return &Secrets{random: orCryptoRand(random), space: space, made: now.Truncate(time.Second), now: now, used: map[string]secret{}}
}

func (s *Secrets) String() string   { return "Secrets(" + s.space.String() + ", redacted)" }
func (s *Secrets) GoString() string { return s.String() }

// previousUntil is when v's previous secret ends.
func (s *Secrets) previousUntil(v secret) time.Time {
	if !v.PreviousUntil.IsZero() {
		return v.PreviousUntil
	}
	return s.made.Add(secretLife)
}

// readSecrets' errors never quote the file.
func readSecrets(path string, space netmap.SpaceID, now time.Time) (*Secrets, error) {
	if err := checkPrivate(path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f secretsJSON
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || f.Made.IsZero() || !f.LastMap.wellFormed() || f.RequestKey != nil && len(f.RequestKey) != len(netmap.NodePrivateKey{}) {
		return nil, fmt.Errorf("%s: not a file of link secrets; restore it, or remove it to give every link a new secret, which cuts off every node until it has the next map", path)
	}
	if f.Space != space.String() {
		return nil, fmt.Errorf("%s: holds the link secrets of another space, not %v", path, space)
	}
	s := NewSecrets(space, f.Made, nil)
	s.kept, s.last, s.now, s.places, s.published = f.Secrets, f.LastMap, now, f.Places, f.Published
	copy(s.requestKey[:], f.RequestKey)
	return s, nil
}

func (s *Secrets) stage(path string) (staged, error) {
	f := secretsJSON{
		Comment: "thinkpol development keys. Link secrets of the last map built: private, keep it where maps are built.",
		Space:   s.space.String(), Made: s.made.UTC(), Secrets: s.used, Published: s.published, LastMap: s.next,
	}
	if s.requestKey != (netmap.NodePrivateKey{}) {
		f.RequestKey = s.requestKey[:]
	}
	for _, p := range s.places {
		if s.now.Before(p.Until.Add(LinkLife)) { // shown as ended until then
			f.Places = append(f.Places, p)
		}
	}
	data, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return staged{}, err
	}
	return stage(path, append(data, '\n'))
}

func (s *Secrets) replace(now time.Time) {
	for name, v := range s.kept {
		s.kept[name] = secret{Previous: v.Secret}
	}
	s.made = now.Truncate(time.Second)
}

// previousRuns is when the last of the previous secrets ends, zero if none works
// any more.
func (s *Secrets) previousRuns() time.Time {
	var last time.Time
	for _, v := range s.kept {
		if end := s.previousUntil(v); v.Previous != nil && end.After(s.now) && end.After(last) {
			last = end
		}
	}
	return last
}

// get goes by the nodes' ids: a reissued node has a new one, so nothing of the
// old one is accepted.
func (s *Secrets) get(from, to netmap.NodeID, what string, size int) (secret, error) {
	name := from.String() + " " + to.String() + " " + what
	v := s.kept[name]
	if v.Secret == nil {
		v.Secret = make([]byte, size)
		if _, err := io.ReadFull(s.random, v.Secret); err != nil {
			return secret{}, err
		}
	}
	if len(v.Secret) != size || v.Previous != nil && len(v.Previous) != size {
		return secret{}, fmt.Errorf("%s: a secret of %s has the wrong length", SecretsFile, name)
	}
	s.used[name] = v
	return v, nil
}

type BuildOptions struct {
	KeysDir string
	Out     string
	Version uint64 // 0 is past the map in Out
	Now     time.Time
	// Rotate replaces every secret whatever its age. Out must hold a map.
	Rotate bool
	// Force rotates even while secrets from an earlier change still work, and
	// so cuts off the nodes that have only those.
	Force bool
	// AllowCutOff builds a map that cuts nodes off from the network.
	AllowCutOff bool
}

type Built struct {
	Version uint64
	Size    int
	// PreviousUntil is set if this map replaced the secrets: the ones before
	// work until then.
	PreviousUntil time.Time
	// NothingKept: Out held a map, but no secrets of it were kept, so nodes
	// that have it can't connect to nodes that have the new one.
	NothingKept bool
	// Removed are the last map's nodes that aren't in the spec any more, CutOff
	// those that need this map by hand (AllowCutOff).
	Removed, CutOff []string
}

// BuildFile builds the space's next map and writes it with its secrets. The
// secrets go first: if the map isn't written after them, the next build still
// knows what the nodes have, which the other order would lose.
func BuildFile(s *Spec, k Keys, o BuildOptions) (Built, error) {
	unlock, err := lockFolder(o.KeysDir)
	if err != nil {
		return Built{}, err
	}
	defer unlock()
	deployed, err := os.ReadFile(o.Out)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return Built{}, err
	}
	_, verr := netmap.Verify(deployed, k.Trust())
	if o.Rotate {
		if err != nil {
			return Built{}, fmt.Errorf("%s: %w; a rotation replaces a deployed map, the first build is tpol-admin map build", o.Out, err)
		}
		if verr != nil {
			return Built{}, fmt.Errorf("%s is not a valid map of space %v: %w", o.Out, k.Space, verr)
		}
	}
	var b Built
	path := filepath.Join(o.KeysDir, SecretsFile)
	secrets, err := readSecrets(path, k.Space, o.Now)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		secrets = NewSecrets(k.Space, o.Now, nil)
		b.NothingKept = verr == nil
	case err != nil:
		return Built{}, err
	case o.Rotate && !o.Force && !secrets.previousRuns().IsZero():
		return Built{}, fmt.Errorf("earlier secrets still work until %s, for nodes without a newer map: rotate after that, or with -force, which cuts those nodes off; to only make the map again, use tpol-admin map build",
			Date(secrets.previousRuns()))
	// An approved machine that hasn't connected yet has only its link's secret.
	case o.Rotate || !o.Now.Before(secrets.made.Add(secretLife)) && secrets.previousRuns().IsZero():
		secrets.replace(o.Now)
		b.PreviousUntil = secrets.made.Add(secretLife)
	}
	if b.Version = o.Version; b.Version == 0 {
		b.Version = NextVersion(o.Now, deployed, k.Trust())
		if secrets.published != nil {
			b.Version = max(b.Version, secrets.published.Version+1)
		}
	}

	env, err := Build(s, k, b.Version, secrets)
	if err != nil {
		return Built{}, err
	}
	b.Size = len(env)
	if secrets.last != nil {
		if err := b.compare(s, k, secrets.last, secrets.next, o.AllowCutOff); err != nil {
			return Built{}, err
		}
	}
	secrets.published = newPublished(s, k, b.Version)
	return b, secrets.write(path, o.Out, env)
}

// write replaces the secrets' file and the map's, in this order (BuildFile).
func (s *Secrets) write(path, out string, env []byte) error {
	newSecrets, err := s.stage(path)
	if err != nil {
		return err
	}
	defer newSecrets.discard()
	newMap, err := stage(out, env)
	if err != nil {
		return err
	}
	defer newMap.discard()
	if err := newSecrets.commit(); err != nil {
		return err
	}
	return newMap.commit()
}

func (b *Built) compare(s *Spec, k Keys, last, next *mapShape, allowCutOff bool) error {
	var order []string
	for _, n := range s.Nodes {
		order = append(order, k.Nodes[n.Name].ID.String())
	}
	cut := last.cutOff(next, order)
	if len(cut) > 0 && !allowCutOff {
		return cutOffError(cut)
	}
	for _, c := range cut {
		b.CutOff = append(b.CutOff, c.name)
	}
	for id, n := range last.Nodes {
		if _, ok := next.Nodes[id]; !ok && !next.hasName(n.Name) {
			b.Removed = append(b.Removed, n.Name)
		}
	}
	slices.Sort(b.Removed)
	return nil
}

// Date is how the builder shows when secrets end.
func Date(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }
