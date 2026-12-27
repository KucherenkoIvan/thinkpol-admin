package devmap

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

const askOutside = `space:
  stun: [stun.example.net:3478, 198.51.100.9:3479, gone.example.net:3478]
  nostr: ["wss://relay.example.net", "wss://gone.example.net/x", "wss://example.net:444/nostr"]
`

func TestOnlyNodesWithAP2PLinkLearnWhoHelpsFromOutside(t *testing.T) {
	f := newFixture(t, "spec.yaml", []byte(homeSpec), nil)
	s, err := ParseSpec("spec.yaml", []byte(askOutside+homeSpec), nil)
	if err != nil {
		t.Fatal(err)
	}
	lookup := func(ctx context.Context, host string) ([]netip.Addr, error) {
		if host == "gone.example.net" {
			return nil, errors.New("no such host")
		}
		return testLookup(ctx, host)
	}
	if got, err := s.resolveOutside(lookup); err != nil || !slices.Equal(got, []string{"gone.example.net:3478", "wss://gone.example.net/x"}) {
		t.Errorf("unresolved: %v, %v", got, err)
	}
	f.spec = s
	_, secs, _ := f.sections(t, 1)
	want := netmap.Outside{
		STUN:        []netip.AddrPort{netip.MustParseAddrPort("203.0.113.16:3478"), netip.MustParseAddrPort("198.51.100.9:3479")},
		NostrRelays: []netmap.NostrRelay{{URL: "wss://relay.example.net", Address: netip.MustParseAddrPort("203.0.113.17:443")}, {URL: "wss://example.net:444/nostr", Address: netip.MustParseAddrPort("203.0.113.11:444")}},
	}
	for name, sec := range secs {
		if name == "relay" {
			want := netmap.Outside{}
			if !reflect.DeepEqual(sec.Outside, want) {
				t.Errorf("relay has no p2p link, but %+v", sec.Outside)
			}
		} else if !reflect.DeepEqual(sec.Outside, want) {
			t.Errorf("%s has %+v", name, sec.Outside)
		}
	}
}

func TestHelpFromOutsideIsOffUnlessAskedFor(t *testing.T) {
	for text, on := range map[string]bool{"": false, "space:\n  stun: off\n  nostr: off\n": false, "space:\n  stun: []\n  nostr: []\n": false, "space:\n  stun: on\n  nostr: on\n": true} {
		s, err := ParseSpec("spec.yaml", []byte(text+homeSpec), nil)
		if err != nil {
			t.Fatal(err)
		}
		if (len(s.STUN) > 0) != on || (len(s.Nostr) > 0) != on {
			t.Errorf("%q gives %v, %v", text, s.STUN, s.Nostr)
		}
		looked := false
		dir := t.TempDir()
		f := newFixture(t, "spec.yaml", []byte(homeSpec), nil)
		b, err := BuildFile(s, f.keys, BuildOptions{KeysDir: dir, Out: filepath.Join(dir, "map.bin"), Now: time.Now(), Lookup: func(context.Context, string) ([]netip.Addr, error) {
			looked = true
			return []netip.Addr{netip.MustParseAddr("203.0.113.1")}, nil
		}})
		if err != nil || len(b.Unresolved) > 0 || looked != on {
			t.Errorf("%q: looked up: %v; %v, %v", text, looked, b.Unresolved, err)
		}
		env, err := os.ReadFile(filepath.Join(dir, "map.bin"))
		if err != nil {
			t.Fatal(err)
		}
		m, err := netmap.Verify(env, f.space.Trust())
		if err != nil {
			t.Fatal(err)
		}
		if sec, err := m.Open(f.nodes["a"].Map); err != nil || (len(sec.Outside.NostrRelays) == len(publicNostr)) != on {
			t.Errorf("%q: %+v, %v", text, sec.Outside, err)
		}
	}
}

func TestAMapThatWouldLoseAllHelpersIsNotBuilt(t *testing.T) {
	for only, text := range map[string]string{"stun.example.net": "nostr", "relay.example.net": "stun"} {
		s, err := ParseSpec("spec.yaml", []byte("space:\n  stun: [stun.example.net:3478]\n  nostr: [\"wss://relay.example.net\"]\n"+homeSpec), nil)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		f := newFixture(t, "spec.yaml", []byte(homeSpec), nil)
		_, err = BuildFile(s, f.keys, BuildOptions{KeysDir: dir, Out: filepath.Join(dir, "map.bin"), Now: time.Now(), Lookup: func(ctx context.Context, host string) ([]netip.Addr, error) {
			if host != only {
				return nil, errors.New("no DNS")
			}
			return testLookup(ctx, host)
		}})
		if err == nil || !strings.Contains(err.Error(), "space "+text) {
			t.Errorf("without %s: %v", text, err)
		}
		for _, name := range []string{"map.bin", SecretsFile} {
			if _, err := os.Stat(filepath.Join(dir, name)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("%s written: %v", name, err)
			}
		}
	}
}
