package devmap

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

func build(b *builder, now time.Time) {
	b.t.Helper()
	if _, err := b.at(now, false, false); err != nil {
		b.t.Fatal(err)
	}
}

func TestWhichLinksReconnect(t *testing.T) {
	const addresses = `["udp://192.0.2.1:4500"]`
	for name, tt := range map[string]struct {
		was, now string
		after    time.Duration
		want     int
	}{
		"nothing changes":             {"", "", day, 0},
		"a server gets an address":    {addresses, `["udp://192.0.2.1:4500", "udp://192.0.2.9:4500"]`, day, 2},
		"a device leaves":             {"  - [b, s1]\n", "", day, 0},
		"every secret is replaced":    {"", "", 31 * day, 5},
		"a link stays open":           {"  - [a, s1, exit]\n", "  - [a, s1, exit]\nlinks:\n  - {between: [a, s1], suspend: false}\n", day, 0},
		"a device gets another chain": {"  - {name: a}\n", "  - {name: a, tunnel: false}\n", day, 0},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBuilder(t)
			b.spec(cutSpec)
			build(b, day0)
			b.spec(strings.Replace(cutSpec, tt.was, tt.now, 1))
			file := b.file()
			ahead, err := LookAhead(b.f.spec, b.f.keys, b.opts.KeysDir, day0.Add(tt.after))
			if err != nil || len(ahead.Reconnect) != tt.want {
				t.Errorf("%d reconnect, want %d; %v", len(ahead.Reconnect), tt.want, err)
			}
			if ahead.IPv4[b.f.keys.Nodes["s1"].ID].String() != "100.106.230.1" {
				t.Errorf("%v", ahead.IPv4)
			}
			if string(b.file()) != string(file) {
				t.Error("looking changed the secrets")
			}
		})
	}
}

// The way on from a spec that this version doesn't read: the next build doesn't read it.
func TestAPublishedSpecThatIsNotReadTellsHowToGoOn(t *testing.T) {
	b := newBuilder(t)
	dir := b.opts.KeysDir
	if err := WriteSpace(dir, b.f.space); err != nil {
		t.Fatal(err)
	}
	build(b, day0)
	path := filepath.Join(dir, SecretsFile)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(string(data), "nodes:", "gone: 1\\nnodes:", 1)
	if old == string(data) {
		t.Fatal("the secrets file has no spec")
	}
	if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadPublished(dir, day0); err == nil || !strings.Contains(err.Error(), "tpol-admin map build") {
		t.Errorf("%v, want how to go on", err)
	}
	build(b, day0.Add(day))
	if _, err := ReadPublished(dir, day0.Add(day)); err != nil {
		t.Error(err)
	}
}

func TestEveryMapIsKept(t *testing.T) {
	b := newBuilder(t)
	dir := b.opts.KeysDir
	if err := WriteSpace(dir, b.f.space); err != nil {
		t.Fatal(err)
	}
	versions := func(want ...time.Time) []PastMap {
		t.Helper()
		last, err := ReadPublished(dir, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		all, err := last.History(dir)
		var got []uint64
		for _, m := range all {
			got = append(got, m.Version)
		}
		var unix []uint64
		for _, at := range want {
			unix = append(unix, uint64(at.Unix()))
		}
		if err != nil || !slices.Equal(got, unix) {
			t.Fatalf("%v, want %v; %v", got, unix, err)
		}
		return all
	}
	build(b, day0)
	// A folder whose last map was built before they were kept.
	if err := os.RemoveAll(filepath.Join(dir, historyDir)); err != nil {
		t.Fatal(err)
	}
	versions(day0)
	b.spec(cutSpec)
	b.opts.AllowCutOff = true
	build(b, day0.Add(day))
	all := versions(day0, day0.Add(day))
	if all[0].Spec.Source != pairSpec || all[1].Spec.Source != cutSpec || all[0].Nodes["s"] != b.f.keys.Nodes["s"] {
		t.Errorf("%+v", all)
	}
	info, err := os.Stat(filepath.Join(dir, historyDir, "1772366400.json"))
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", info, err)
	}
	// One whose map was never finished.
	unfinished := &published{Version: uint64(day0.Add(9 * day).Unix()), Spec: pairSpec}
	if err := unfinished.keep(dir); err != nil {
		t.Fatal(err)
	}
	versions(day0, day0.Add(day))
}
