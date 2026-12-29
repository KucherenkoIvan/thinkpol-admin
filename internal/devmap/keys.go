package devmap

import (
	"bytes"
	"cmp"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

// The files of a key directory.
const (
	SpaceKeyFile    = "space.key"    // private, stays with the map builder
	RecoveryKeyFile = "recovery.key" // private, kept offline
	TrustFile       = "space.pub"    // every node gets it
)

type SpaceKeys struct {
	ID netmap.SpaceID
	// IPv6Network is the space's random ULA /48 (RFC 4193), used unless a
	// spec fixes one.
	IPv6Network netip.Prefix
	Signing     ed25519.PrivateKey
	Recovery    ed25519.PrivateKey
}

func (k SpaceKeys) Trust() netmap.Trust {
	return netmap.Trust{
		SpaceID:     k.ID,
		SigningKey:  k.Signing.Public().(ed25519.PublicKey),
		RecoveryKey: k.Recovery.Public().(ed25519.PublicKey),
	}
}

func (k SpaceKeys) String() string   { return "SpaceKeys(" + k.ID.String() + ", redacted)" }
func (k SpaceKeys) GoString() string { return k.String() }

type NodePublic struct {
	ID        netmap.NodeID
	Map       netmap.NodePublicKey
	WireGuard netmap.WireGuardKey
}

// NewSpaceKeys reads crypto/rand when random is nil.
func NewSpaceKeys(random io.Reader) (SpaceKeys, error) {
	random = orCryptoRand(random)
	var k SpaceKeys
	var ula [16]byte
	var signing, recovery [ed25519.SeedSize]byte
	ula[0] = 0xfd
	for _, b := range [][]byte{k.ID[:], ula[1:6], signing[:], recovery[:]} {
		if _, err := io.ReadFull(random, b); err != nil {
			return SpaceKeys{}, err
		}
	}
	k.IPv6Network = netip.PrefixFrom(netip.AddrFrom16(ula), 48)
	k.Signing = ed25519.NewKeyFromSeed(signing[:])
	k.Recovery = ed25519.NewKeyFromSeed(recovery[:])
	return k, nil
}

// IPv4Network is the space's own /24, used unless a spec names a network. It
// follows from the id, which is random. Never 100.100.100.0/24: another VPN has its
// DNS server there.
func IPv4Network(id netmap.SpaceID) netip.Prefix {
	a := [4]byte{100, 64 | id[0]&63, id[1], 0}
	if a == [4]byte{100, 100, 100, 0} {
		a[2]++
	}
	return netip.PrefixFrom(netip.AddrFrom4(a), 24)
}

func orCryptoRand(r io.Reader) io.Reader {
	if r == nil {
		return rand.Reader
	}
	return r
}

// GenerateSpace is all or nothing: no file is replaced, and nothing is left
// behind on failure.
func GenerateSpace(dir, recoveryDir string) (SpaceKeys, error) {
	k, err := NewSpaceKeys(nil)
	if err != nil {
		return SpaceKeys{}, err
	}
	if err := makePrivateDir(dir); err != nil {
		return SpaceKeys{}, err
	}
	return k, keyfile.Write(append(spaceFiles(dir, k), recoveryFile(recoveryDir, k))...)
}

// makePrivateDir changes no folder that has other things in it: they would get its rights.
func makePrivateDir(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if there, err := os.ReadDir(dir); err != nil {
		return err
	} else if len(there) > 0 {
		return checkPrivateDir(dir)
	}
	return MakePrivate(dir)
}

// WriteSpace is GenerateSpace for keys that are there already, without the recovery
// key: whoever has that keeps it elsewhere.
func WriteSpace(dir string, k SpaceKeys) error {
	if err := makePrivateDir(dir); err != nil {
		return err
	}
	return keyfile.Write(spaceFiles(dir, k)...)
}

// RecoveryText is the recovery key's file, for one that isn't written here.
func (k SpaceKeys) RecoveryText() []byte {
	f := recoveryFile("", k)
	return f.Layout.Text(f.Comment, f.Values)
}

// Key files are a few `field: "value"` lines (YAML), laid out as
// keyfile's File says. Values are written quoted, as the node's reader
// expects them; this reader takes them unquoted too.

func recoveryFile(dir string, k SpaceKeys) keyfile.Contents {
	return keyfile.Contents{
		Path: filepath.Join(dir, RecoveryKeyFile), Comment: "Space recovery key: private, keep it offline", Layout: keyfile.RecoveryKey(),
		Values: map[keyfile.Field]string{keyfile.SpaceID(): k.ID.String(), keyfile.RecoveryPrivateKey(): hex.EncodeToString(k.Recovery.Seed())},
	}
}

func spaceFiles(dir string, k SpaceKeys) []keyfile.Contents {
	t := k.Trust()
	id := k.ID.String()
	return []keyfile.Contents{
		{Path: filepath.Join(dir, SpaceKeyFile), Comment: "Space signing key: private, keep it where maps are built", Layout: keyfile.SpaceKey(),
			Values: map[keyfile.Field]string{keyfile.SpaceID(): id, keyfile.IPv6Network(): k.IPv6Network.String(), keyfile.SigningPrivateKey(): hex.EncodeToString(k.Signing.Seed())}},
		{Path: filepath.Join(dir, TrustFile), Comment: "Space public keys: every node verifies its maps with them", Layout: keyfile.SpacePublic(),
			Values: map[keyfile.Field]string{keyfile.SpaceID(): id, keyfile.SigningPublicKey(): hex.EncodeToString(t.SigningKey), keyfile.RecoveryPublicKey(): hex.EncodeToString(t.RecoveryKey)}},
	}
}

// WriteNodePublic never replaces a file.
func WriteNodePublic(dir, name string, pub NodePublic) error {
	return keyfile.Write(keyfile.Contents{
		Path: filepath.Join(dir, keyfile.NodePublicFile(name)), Comment: fmt.Sprintf("Id and public keys of node %s, for the map builder", name), Layout: keyfile.NodePublic(),
		Values: map[keyfile.Field]string{keyfile.NodeID(): pub.ID.String(), keyfile.MapPublicKey(): pub.Map.String(), keyfile.WireGuardPublicKey(): pub.WireGuard.String()},
	})
}

// ReplaceNodePublic is for a name whose file, if there is one, isn't needed any more.
func ReplaceNodePublic(dir, name string, pub NodePublic) error {
	if err := os.Remove(filepath.Join(dir, keyfile.NodePublicFile(name))); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return WriteNodePublic(dir, name, pub)
}

// staged is a file written and synced beside the one that commit replaces with
// it, so a reader never sees half of it. Only the owner can read it.
type staged struct{ tmp, path string }

func stage(path string, data []byte) (staged, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return staged{}, err
	}
	s := staged{tmp.Name(), path}
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		s.discard()
	}
	return s, err
}

func (s staged) commit() error {
	if err := replace(s.tmp, s.path); err != nil {
		return err
	}
	return syncDir(filepath.Dir(s.path))
}

// discard does nothing after commit.
func (s staged) discard() { _ = os.Remove(s.tmp) }

// ReplaceFile keeps a symlink to the file. Only the owner can read it then.
func ReplaceFile(path string, data []byte) error {
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	s, err := stage(path, data)
	if err != nil {
		return err
	}
	defer s.discard()
	return s.commit()
}

type keyFields map[string]scalar

// readKeyFile checks fields in the file's order, so the first wrong one is
// reported.
func readKeyFile(path string, private bool, layout keyfile.File) (keyFields, error) {
	if private {
		if err := checkPrivate(path); err != nil {
			return nil, err
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return parseKeyFile(path, data, layout)
}

func parseKeyFile(path string, data []byte, layout keyfile.File) (keyFields, error) {
	var f keyFields
	if err := yaml.UnmarshalWithOptions(data, &f); err != nil {
		return nil, decodeError(path, err)
	}
	want := layout.Fields()
	at := keyPositions(data)
	for name, v := range f {
		if _, ok := at[name]; !ok {
			at[name] = v.pos
		}
	}
	names := slices.Collect(maps.Keys(f))
	slices.SortFunc(names, func(a, b string) int {
		return cmp.Or(cmp.Compare(at[a].Line, at[b].Line), cmp.Compare(at[a].Col, at[b].Col))
	})
	for _, name := range names {
		if slices.ContainsFunc(want, func(w keyfile.Field) bool { return w.Name == name }) {
			continue
		}
		return nil, &Error{File: path, Pos: at[name], Msg: fmt.Sprintf("unknown field %q", name)}
	}
	for _, w := range want {
		if !f[w.Name].set() {
			return nil, &Error{File: path, Msg: w.Name + " is missing"}
		}
	}
	return f, nil
}

// keyPositions: a field whose value is null has no position of its own (its
// scalar is never decoded), so file order comes from the keys.
func keyPositions(data []byte) map[string]Pos {
	at := map[string]Pos{}
	file, err := parser.ParseBytes(data, 0)
	if err != nil {
		return at
	}
	for _, doc := range file.Docs {
		var values []*ast.MappingValueNode
		switch body := doc.Body.(type) {
		case *ast.MappingNode:
			values = body.Values
		case *ast.MappingValueNode:
			values = []*ast.MappingValueNode{body}
		}
		for _, v := range values {
			if t := v.Key.GetToken(); t != nil {
				if _, seen := at[t.Value]; !seen {
					at[t.Value] = posOf(v.Key)
				}
			}
		}
	}
	return at
}

func parseField[T any](path string, f keyFields, field keyfile.Field, parse func(string) (T, error)) (T, error) {
	v := f[field.Name]
	s, err := field.Value(v.text)
	if err != nil {
		var zero T
		return zero, &Error{File: path, Pos: v.pos, Msg: fmt.Sprintf("%s: %v", field.Name, err)}
	}
	t, err := parse(s)
	if err != nil {
		return t, &Error{File: path, Pos: v.pos, Msg: fmt.Sprintf("%s: %s", field.Name, strings.TrimPrefix(err.Error(), "netmap: "))}
	}
	return t, nil
}

func parseSeed(s string) (ed25519.PrivateKey, error) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != ed25519.SeedSize {
		return nil, fmt.Errorf("must be %d hex bytes", ed25519.SeedSize)
	}
	return ed25519.NewKeyFromSeed(b), nil
}

func parseEd25519Public(s string) (ed25519.PublicKey, error) {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("must be %d hex bytes", ed25519.PublicKeySize)
	}
	return b, nil
}

func parseULA(s string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(s)
	if err != nil || !netmap.IsOverlayIPv6(p) {
		return netip.Prefix{}, errors.New("must be a ULA /48") // s may be a key pasted into the wrong line
	}
	return p, nil
}

// ReadSpaceKeys leaves out the recovery key, which building maps doesn't need.
func ReadSpaceKeys(path string) (SpaceKeys, error) {
	f, err := readKeyFile(path, true, keyfile.SpaceKey())
	if err != nil {
		return SpaceKeys{}, err
	}
	var k SpaceKeys
	if k.ID, err = parseField(path, f, keyfile.SpaceID(), netmap.ParseSpaceID); err != nil {
		return SpaceKeys{}, err
	}
	if k.IPv6Network, err = parseField(path, f, keyfile.IPv6Network(), parseULA); err != nil {
		return SpaceKeys{}, err
	}
	if k.Signing, err = parseField(path, f, keyfile.SigningPrivateKey(), parseSeed); err != nil {
		return SpaceKeys{}, err
	}
	return k, nil
}

type RecoveryKeys struct {
	ID       netmap.SpaceID
	Recovery ed25519.PrivateKey
}

func (k RecoveryKeys) String() string   { return "RecoveryKeys(" + k.ID.String() + ", redacted)" }
func (k RecoveryKeys) GoString() string { return k.String() }

func ReadRecoveryKey(path string) (RecoveryKeys, error) {
	f, err := readKeyFile(path, true, keyfile.RecoveryKey())
	if err != nil {
		return RecoveryKeys{}, err
	}
	var k RecoveryKeys
	if k.ID, err = parseField(path, f, keyfile.SpaceID(), netmap.ParseSpaceID); err != nil {
		return RecoveryKeys{}, err
	}
	if k.Recovery, err = parseField(path, f, keyfile.RecoveryPrivateKey(), parseSeed); err != nil {
		return RecoveryKeys{}, err
	}
	return k, nil
}

func ReadTrust(path string) (netmap.Trust, error) {
	f, err := readKeyFile(path, false, keyfile.SpacePublic())
	if err != nil {
		return netmap.Trust{}, err
	}
	var t netmap.Trust
	if t.SpaceID, err = parseField(path, f, keyfile.SpaceID(), netmap.ParseSpaceID); err != nil {
		return netmap.Trust{}, err
	}
	if t.SigningKey, err = parseField(path, f, keyfile.SigningPublicKey(), parseEd25519Public); err != nil {
		return netmap.Trust{}, err
	}
	if t.RecoveryKey, err = parseField(path, f, keyfile.RecoveryPublicKey(), parseEd25519Public); err != nil {
		return netmap.Trust{}, err
	}
	return t, nil
}

func ReadNodeKey(path string) (keyfile.NodeKeys, error) {
	f, err := readKeyFile(path, true, keyfile.NodeKey())
	if err != nil {
		return keyfile.NodeKeys{}, err
	}
	var k keyfile.NodeKeys
	if k.ID, err = parseNodeID(path, f); err != nil {
		return keyfile.NodeKeys{}, err
	}
	if k.Map, err = parseField(path, f, keyfile.MapPrivateKey(), netmap.ParseNodePrivateKey); err != nil {
		return keyfile.NodeKeys{}, err
	}
	if k.WireGuard, err = parseField(path, f, keyfile.WireGuardPrivateKey(), netmap.ParseWireGuardPrivateKey); err != nil {
		return keyfile.NodeKeys{}, err
	}
	return k, nil
}

func parseNodeID(path string, f keyFields) (netmap.NodeID, error) {
	id, err := parseField(path, f, keyfile.NodeID(), netmap.ParseNodeID)
	if err == nil && id.IsZero() {
		err = &Error{File: path, Pos: f[keyfile.NodeID().Name].pos, Msg: "node-id is zero"}
	}
	return id, err
}

func ReadNodePublic(path string) (NodePublic, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return NodePublic{}, err
	}
	return ParseNodePublic(path, data)
}

// ParseNodePublic takes a public file's text; path is for its errors.
func ParseNodePublic(path string, data []byte) (NodePublic, error) {
	f, err := parseKeyFile(path, data, keyfile.NodePublic())
	if err != nil {
		return NodePublic{}, err
	}
	var p NodePublic
	if p.ID, err = parseNodeID(path, f); err != nil {
		return NodePublic{}, err
	}
	if p.Map, err = parseField(path, f, keyfile.MapPublicKey(), netmap.ParseNodePublicKey); err != nil {
		return NodePublic{}, err
	}
	if p.WireGuard, err = parseField(path, f, keyfile.WireGuardPublicKey(), netmap.ParseWireGuardKey); err != nil {
		return NodePublic{}, err
	}
	return p, nil
}

// Keys are what Plan needs besides the spec, Nodes by name.
type Keys struct {
	Space       netmap.SpaceID
	IPv6Network netip.Prefix
	Signing     ed25519.PrivateKey
	RecoveryKey ed25519.PublicKey
	// Recovery is the RecoveryRecordFile, nil in a space that was never restored.
	Recovery []byte
	Nodes    map[string]NodePublic
}

func (k Keys) Trust() netmap.Trust {
	return netmap.Trust{SpaceID: k.Space, SigningKey: k.Signing.Public().(ed25519.PublicKey), RecoveryKey: k.RecoveryKey}
}

// nameOf is empty for a node that isn't there.
func (k Keys) nameOf(id netmap.NodeID) string {
	for name, pub := range k.Nodes {
		if pub.ID == id {
			return name
		}
	}
	return ""
}

func (k Keys) String() string   { return "Keys(" + k.Space.String() + ", redacted)" }
func (k Keys) GoString() string { return k.String() }

func LoadKeys(dir string, s *Spec) (Keys, error) {
	sk, err := ReadSpaceKeys(filepath.Join(dir, SpaceKeyFile))
	if err != nil {
		return Keys{}, err
	}
	trust, err := ReadTrust(filepath.Join(dir, TrustFile))
	if err != nil {
		return Keys{}, err
	}
	if trust.SpaceID != sk.ID || !bytes.Equal(trust.SigningKey, sk.Signing.Public().(ed25519.PublicKey)) {
		return Keys{}, fmt.Errorf("%s and %s are not of the same space", filepath.Join(dir, SpaceKeyFile), filepath.Join(dir, TrustFile))
	}
	k := Keys{Space: sk.ID, IPv6Network: sk.IPv6Network, Signing: sk.Signing, RecoveryKey: trust.RecoveryKey, Nodes: map[string]NodePublic{}}
	if k.Recovery, err = loadRecovery(dir); err != nil {
		return Keys{}, err
	}
	var errs []error
	for _, n := range s.Nodes {
		path := filepath.Join(dir, keyfile.NodePublicFile(n.Name))
		pub, err := ReadNodePublic(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			errs = append(errs, &Error{File: s.File, Pos: n.Pos, Msg: fmt.Sprintf("%s: no keys in %s (make them on that machine with `thinkpol keygen %s` and copy %s here)", n.Name, path, n.Name, keyfile.NodePublicFile(n.Name)), Err: err})
		case err != nil:
			errs = append(errs, &Error{File: s.File, Pos: n.Pos, Msg: fmt.Sprintf("%s: %v", n.Name, err), Err: err})
		default:
			k.Nodes[n.Name] = pub
		}
	}
	return k, errors.Join(errs...)
}

type Names map[netmap.NodeID]string

// ReadNames skips files that aren't node public files.
func ReadNames(dir string) (Names, error) {
	paths, err := filepath.Glob(filepath.Join(dir, "*.pub"))
	if err != nil {
		return nil, err
	}
	names := Names{}
	for _, p := range paths {
		name := strings.TrimSuffix(filepath.Base(p), ".pub")
		if keyfile.CheckName(name) != nil {
			continue
		}
		if pub, err := ReadNodePublic(p); err == nil {
			names[pub.ID] = name
		}
	}
	return names, nil
}

func (n Names) Of(id netmap.NodeID) string {
	if name, ok := n[id]; ok {
		return id.String() + " (" + name + ")"
	}
	return id.String()
}
