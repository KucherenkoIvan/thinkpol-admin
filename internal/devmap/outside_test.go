package devmap

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

const askOutside = `space:
  stun: [stun.example.net:3478, 198.51.100.9:3479, gone.example.net:3478]
  nostr: ["wss://relay.example.net", "wss://gone.example.net/x", "wss://example.net:444/nostr"]
`

func TestOnlyNodesWithADirectLinkLearnWhoHelpsFromOutside(t *testing.T) {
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
	if got := s.resolveOutside(lookup); !slices.Equal(got, []string{"gone.example.net:3478", "wss://gone.example.net/x"}) {
		t.Errorf("unresolved: %v", got)
	}
	f.spec = s
	_, secs, _ := f.sections(t, 1)
	want := netmap.Outside{
		STUN:   []netip.AddrPort{netip.MustParseAddrPort("203.0.113.16:3478"), netip.MustParseAddrPort("198.51.100.9:3479")},
		Relays: []netmap.NostrRelay{{URL: "wss://relay.example.net", Address: netip.MustParseAddrPort("203.0.113.17:443")}, {URL: "wss://example.net:444/nostr", Address: netip.MustParseAddrPort("203.0.113.11:444")}},
	}
	for name, sec := range secs {
		if name == "relay" {
			want := netmap.Outside{}
			if !reflect.DeepEqual(sec.Outside, want) {
				t.Errorf("relay has no direct link, but %+v", sec.Outside)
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
		if sec, err := m.Open(f.nodes["a"].Map); err != nil || (len(sec.Outside.Relays) == len(publicNostr)) != on {
			t.Errorf("%q: %+v, %v", text, sec.Outside, err)
		}
	}
}
