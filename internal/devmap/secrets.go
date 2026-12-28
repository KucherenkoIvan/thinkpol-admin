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
	// appKey opens what is sealed to the admin app: join requests and the nodes' telemetry.
	// It is zero until something needs it.
	appKey netmap.NodePrivateKey
	// computer is the admin's node, zero while no map was told.
	computer netmap.NodeID
	// published is nil in a file older than links; before is what the file had.
	published, before *published
	// last is nil if the file has none; next is the map's being built.
	last, next *mapShape
}

type secret struct {
	Secret   []byte `json:"secret"`
	Previous []byte `json:"previous,omitempty"` // works until secretLife after made
}

type secretsJSON struct {
	Comment   string            `json:"comment"`
	Space     string            `json:"space-id"`
	Made      time.Time         `json:"made"`
	Secrets   map[string]secret `json:"secrets"`
	AppKey    []byte            `json:"request-key,omitempty"` // as in the files there are
	Computer  string            `json:"computer,omitempty"`
	Places    []Place           `json:"places,omitempty"`
	Published *published        `json:"published,omitempty"`
	LastMap   *mapShape         `json:"last-map,omitempty"`
}

// NewSecrets reads crypto/rand when random is nil.
func NewSecrets(space netmap.SpaceID, now time.Time, random io.Reader) *Secrets {
	return &Secrets{random: orCryptoRand(random), space: space, made: now.Truncate(time.Second), now: now, used: map[string]secret{}}
}

func (s *Secrets) String() string   { return "Secrets(" + s.space.String() + ", redacted)" }
func (s *Secrets) GoString() string { return s.String() }

func (s *Secrets) previousUntil() time.Time { return s.made.Add(secretLife) }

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
	if d.Decode(&f) != nil || f.Made.IsZero() || !f.LastMap.wellFormed() || f.AppKey != nil && len(f.AppKey) != len(netmap.NodePrivateKey{}) {
		return nil, fmt.Errorf("%s: not a file of link secrets; restore it, or remove it to give every link a new secret, which cuts off every node until it has the next map", path)
	}
	if f.Space != space.String() {
		return nil, fmt.Errorf("%s: holds the link secrets of another space, not %v", path, space)
	}
	s := NewSecrets(space, f.Made, nil)
	s.kept, s.last, s.now, s.places, s.published = f.Secrets, f.LastMap, now, f.Places, f.Published
	s.before = f.Published
	copy(s.appKey[:], f.AppKey)
	if f.Computer != "" {
		if s.computer, err = netmap.ParseNodeID(f.Computer); err != nil {
			return nil, fmt.Errorf("%s: computer: %w", path, err)
		}
	}
	return s, nil
}

func (s *Secrets) stage(path string) (staged, error) {
	f := secretsJSON{
		Comment: "thinkpol keys. Link secrets of the last map built: private, keep it where maps are built.",
		Space:   s.space.String(), Made: s.made.UTC(), Secrets: s.used, Published: s.published, LastMap: s.next,
	}
	if s.appKey != (netmap.NodePrivateKey{}) {
		f.AppKey = s.appKey[:]
	}
	if !s.computer.IsZero() {
		f.Computer = s.computer.String()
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
	if err := makePrivateDir(filepath.Dir(path)); err != nil {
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

// previousRuns is when the previous secrets end, zero if none works any more.
func (s *Secrets) previousRuns() time.Time {
	var last time.Time
	for _, v := range s.kept {
		if v.Previous != nil && s.previousUntil().After(s.now) {
			last = s.previousUntil()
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

// app is the public half of the app's key, which it makes if there is none.
func (s *Secrets) app() (netmap.NodePublicKey, error) {
	if s.appKey == (netmap.NodePrivateKey{}) {
		if _, err := io.ReadFull(s.random, s.appKey[:]); err != nil {
			return netmap.NodePublicKey{}, err
		}
	}
	return s.appKey.Public(), nil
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
	// Computer is the admin's node, which gets paths to all that report to the app; zero:
	// that of the last map.
	Computer netmap.NodeID
	// Lookup nil: the system's DNS.
	Lookup Lookup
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
	// Unresolved are STUN servers and Nostr relays the map doesn't have: they have no address.
	Unresolved []string
}

// BuildFile builds the space's next map and writes it with its secrets. The
// secrets go first: if the map isn't written after them, the next build still
// knows what the nodes have, which the other order would lose.
func BuildFile(s *Spec, k Keys, o BuildOptions) (Built, error) {
	unlock, err := LockFolder(o.KeysDir)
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
	path := filepath.Join(o.KeysDir, SecretsFile)
	secrets, b, err := nextSecrets(path, k, o, verr == nil)
	if err != nil {
		return Built{}, err
	}
	if !o.Computer.IsZero() {
		secrets.computer = o.Computer
	}
	if b.Version = o.Version; b.Version == 0 {
		b.Version = NextVersion(o.Now, deployed, k.Trust())
		if secrets.published != nil {
			b.Version = max(b.Version, secrets.published.Version+1)
		}
	}

	if b.Unresolved, err = s.resolveOutside(o.Lookup); err != nil {
		return Built{}, err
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

// nextSecrets are those for the map after the last, replaced when it is time.
func nextSecrets(path string, k Keys, o BuildOptions, hasMap bool) (secrets *Secrets, b Built, err error) {
	secrets, err = readSecrets(path, k.Space, o.Now)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		b.NothingKept = hasMap
		return NewSecrets(k.Space, o.Now, nil), b, nil
	case err != nil:
		return nil, b, err
	case o.Rotate && !o.Force && !secrets.previousRuns().IsZero():
		return nil, b, fmt.Errorf("earlier secrets still work until %s, for nodes without a newer map: rotate after that, or with -force, which cuts those nodes off; to only make the map again, use tpol-admin map build",
			Date(secrets.previousRuns()))
	case o.Rotate || !o.Now.Before(secrets.made.Add(secretLife)) && secrets.previousRuns().IsZero():
		secrets.replace(o.Now)
		b.PreviousUntil = secrets.previousUntil()
	}
	return secrets, b, nil
}

// write replaces the secrets' file and the map's, in this order (BuildFile), and
// keeps what the map was built from (History).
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
	for _, p := range []*published{s.before, s.published} {
		if err := p.keep(filepath.Dir(path)); err != nil {
			return err
		}
	}
	if err := newSecrets.commit(); err != nil {
		return err
	}
	return newMap.commit()
}

func (k Keys) order(s *Spec) []string {
	var ids []string
	for _, n := range s.Nodes {
		ids = append(ids, k.Nodes[n.Name].ID.String())
	}
	return ids
}

func (b *Built) compare(s *Spec, k Keys, last, next *mapShape, allowCutOff bool) error {
	cut := last.cutOff(next, k.order(s))
	if len(cut) > 0 && !allowCutOff {
		return cutOffError(cut)
	}
	for _, c := range cut {
		b.CutOff = append(b.CutOff, c.Name)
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
