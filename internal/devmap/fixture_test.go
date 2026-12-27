package devmap

import (
	"context"
	"math/rand/v2"
	"net/netip"
	"os"
	"testing"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/lists"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

// fixture is a parsed spec with deterministic keys for every node.
type fixture struct {
	spec  *Spec
	space SpaceKeys
	nodes map[string]keyfile.NodeKeys
	keys  Keys
}

func newFixture(t *testing.T, file string, data []byte, vars map[string]string) fixture {
	t.Helper()
	s, err := ParseSpec(file, data, func(name string) (string, bool) { v, ok := vars[name]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	if err := ReadLists(s, testList); err != nil {
		t.Fatal(err)
	}
	if missing, err := s.resolveOutside(testLookup); missing != nil || err != nil {
		t.Fatalf("no address: %v", missing)
	}
	random := rand.NewChaCha8([32]byte{1})
	space, err := NewSpaceKeys(random)
	if err != nil {
		t.Fatal(err)
	}
	f := fixture{spec: s, space: space, nodes: map[string]keyfile.NodeKeys{}}
	f.keys = Keys{Space: space.ID, IPv6Network: space.IPv6Network, Signing: space.Signing, RecoveryKey: space.Trust().RecoveryKey, Nodes: map[string]NodePublic{}}
	for _, n := range s.Nodes {
		var k keyfile.NodeKeys // the goldens' own
		for _, b := range [][]byte{k.ID[:], k.Map[:], k.WireGuard[:]} {
			_, _ = random.Read(b)
		}
		f.nodes[n.Name] = k
		f.keys.Nodes[n.Name] = public(k)
	}
	return f
}

// testLookup knows every name.
func testLookup(_ context.Context, host string) ([]netip.Addr, error) {
	last := byte(len(host))
	return []netip.Addr{netip.AddrFrom4([4]byte{203, 0, 113, last + 100}), netip.AddrFrom4([4]byte{203, 0, 113, last})}, nil
}

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The M0 lab spec, with addresses from the documentation ranges.
var labVars = map[string]string{"SERVER_1_IPV4": "192.0.2.10", "SERVER_1_IPV6": "2001:db8::10"}

func referenceFixture(t *testing.T) fixture {
	return newFixture(t, "reference.yaml", []byte(Reference), nil)
}

func labFixture(t *testing.T) fixture {
	return newFixture(t, "m0.yaml", readFile(t, "testdata/m0.yaml"), labVars)
}

// sections builds f's map, verifies it and opens every node's section.
func (f fixture) sections(t *testing.T, version uint64) (*netmap.Map, map[string]netmap.Section, Names) {
	t.Helper()
	env, err := Build(f.spec, f.keys, version, NewSecrets(f.keys.Space, time.Now(), rand.NewChaCha8([32]byte{2})))
	if err != nil {
		t.Fatal(err)
	}
	m, err := netmap.Verify(env, f.space.Trust())
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]netmap.Section{}
	names := Names{}
	for _, n := range f.spec.Nodes {
		sec, err := m.Open(f.nodes[n.Name].Map)
		if err != nil {
			t.Fatalf("%s: %v", n.Name, err)
		}
		out[n.Name] = sec
		names[sec.Node.ID] = n.Name
	}
	return m, out, names
}

// testList reads any list file as a list of its own: a /24 of 10/8 named by
// the path's length, so each path gives other content.
func testList(path string) ([]byte, error) {
	var b lists.Builder
	if err := b.AddPrefix(netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(len(path)), 0, 0}), 24)); err != nil {
		return nil, err
	}
	set, _ := b.Build()
	return set.Blob(), nil
}

func public(k keyfile.NodeKeys) NodePublic {
	return NodePublic{ID: k.ID, Map: k.Map.Public(), WireGuard: k.WireGuard.Public()}
}
