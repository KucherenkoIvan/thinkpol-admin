package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/lists"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
)

func runCLI(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code = run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func nodeKeys(t *testing.T, dir string, names ...string) {
	t.Helper()
	if _, err := keyfile.GenerateNodes(dir, names); err != nil {
		t.Fatal(err)
	}
}

func mustRunCLI(t *testing.T, args ...string) string {
	t.Helper()
	code, stdout, stderr := runCLI(t, args...)
	if code != 0 {
		t.Fatalf("tpol-admin %s: exit %d\n%s", strings.Join(args, " "), code, stderr)
	}
	return stdout
}

// The lab's way to make its M0 map: keys, the committed spec with the
// servers' addresses from the environment, build, inspect on every node.
func TestMapLabWorkflow(t *testing.T) {
	dir := t.TempDir()
	keys, mapFile := filepath.Join(dir, "keys"), filepath.Join(dir, "map.bin")
	t.Setenv("SERVER_1_IPV4", "192.0.2.10")
	t.Setenv("SERVER_1_IPV6", "2001:db8::10")

	space := mustRunCLI(t, "space", "keygen", "-out", keys)
	nodeKeys(t, keys, "server-1", "device-a", "device-b")
	out := mustRunCLI(t, "map", "build", "-keys", keys, "-out", mapFile, "-version", "5", "../../internal/devmap/testdata/m0.yaml")
	if !strings.Contains(out, "map version 5") || !strings.Contains(out, "3 nodes") {
		t.Fatalf("build said %q", out)
	}

	header := mustRunCLI(t, "map", "inspect", "-keys", keys, mapFile)
	if !strings.HasPrefix(header, "valid map") || !strings.Contains(header, "version: 5\n") || !strings.Contains(header, "sections: 8\n") || strings.Contains(header, "node:") {
		t.Fatalf("header:\n%s", header)
	}
	for node, want := range map[string][]string{
		"server-1": {"node: ", " (server-1)\ningress: on, relay: on, egress: off, lan: off, tunnel: off\nmin reader: 1\n", "listeners:\n  - udp://0.0.0.0:4500\n  - udp://[::]:4500\n", "links: none", " (device-a)\n", " (device-b)\n", "routes:\n"},
		"device-a": {" (device-a)\ningress: off, relay: off, egress: off, lan: on, tunnel: on\n", "udp://192.0.2.10:4500, credential 32 bytes", "udp://[2001:db8::10]:4500", "inbound: none", "routes: none", "(device-b)"},
		"device-b": {" (device-b)\ningress: off, relay: off, egress: off, lan: on, tunnel: on\n", "udp://192.0.2.10:4500", "inbound: none", "routes: none", "(device-a)"},
	} {
		out := mustRunCLI(t, "map", "inspect", "-keys", keys, "-node-key", filepath.Join(keys, node+".key"), mapFile)
		section := out[strings.Index(out, "\nsection for "):]
		if m := regexp.MustCompile(`(?m)^ipv4: \S+ in (\S+)$`).FindStringSubmatch(section); m == nil || !strings.Contains(space, "IPv4 "+m[1]+",") {
			t.Errorf("%s's IPv4 network %q isn't the one of %q", node, m, space)
		}
		for _, w := range want {
			if !strings.Contains(section, w) {
				t.Errorf("%s's section lacks %q:\n%s", node, w, section)
			}
		}
	}

	// A node key the map has no section for.
	other := filepath.Join(dir, "other")
	nodeKeys(t, other, "stranger")
	if code, _, stderr := runCLI(t, "map", "inspect", "-keys", keys, "-node-key", filepath.Join(other, "stranger.key"), mapFile); code != 1 || !strings.Contains(stderr, "no section for this node key") {
		t.Errorf("stranger's key: exit %d, %s", code, stderr)
	}
	// The map checked against another space's keys.
	mustRunCLI(t, "space", "keygen", "-out", other)
	if code, _, stderr := runCLI(t, "map", "inspect", "-keys", other, mapFile); code != 1 || !strings.Contains(stderr, "is not a valid map") {
		t.Errorf("other space: exit %d, %s", code, stderr)
	}
}

func TestMapRotate(t *testing.T) {
	dir := t.TempDir()
	keys, mapFile := filepath.Join(dir, "keys"), filepath.Join(dir, "map.bin")
	t.Setenv("SERVER_1_IPV4", "192.0.2.10")
	t.Setenv("SERVER_1_IPV6", "2001:db8::10")
	mustRunCLI(t, "space", "keygen", "-out", keys)
	nodeKeys(t, keys, "server-1", "device-a", "device-b")
	// The deployed map is ahead of the clock (a version from the future),
	// so the rotation must take one past it, not the current Unix time.
	const deployed = 4_000_000_000
	mustRunCLI(t, "map", "build", "-keys", keys, "-out", mapFile, "-version", "4000000000", "../../internal/devmap/testdata/m0.yaml")
	first := readTestFile(t, mapFile)

	// A rotation replaces a deployed map: with none there, it says so
	// instead of building.
	absent := filepath.Join(dir, "absent.bin")
	if code, _, stderr := runCLI(t, "map", "rotate", "-keys", keys, "-out", absent, "../../internal/devmap/testdata/m0.yaml"); code != 1 || !strings.Contains(stderr, "the first build is tpol-admin map build") || !strings.Contains(stderr, absent) {
		t.Fatalf("no map to rotate: exit %d, %s", code, stderr)
	}
	if _, err := os.Stat(absent); !os.IsNotExist(err) {
		t.Error("the failed rotation wrote a map")
	}

	// The map at -out must be of the space whose keys rotate it.
	other := filepath.Join(dir, "other")
	mustRunCLI(t, "space", "keygen", "-out", other)
	nodeKeys(t, other, "server-1", "device-a", "device-b")
	otherMap := filepath.Join(dir, "other.bin")
	mustRunCLI(t, "map", "build", "-keys", other, "-out", otherMap, "../../internal/devmap/testdata/m0.yaml")
	if code, _, stderr := runCLI(t, "map", "rotate", "-keys", keys, "-out", otherMap, "../../internal/devmap/testdata/m0.yaml"); code != 1 || !strings.Contains(stderr, "is not a valid map of space") {
		t.Fatalf("another space's map: exit %d, %s", code, stderr)
	}

	out := mustRunCLI(t, "map", "rotate", "-keys", keys, "-out", mapFile, "../../internal/devmap/testdata/m0.yaml")
	if !strings.Contains(out, "rotate: copy "+mapFile) || !strings.Contains(out, "server-1, device-a, device-b") || !strings.Contains(out, "map poll or on SIGHUP") {
		t.Fatalf("rotate said %q", out)
	}

	rotated := readTestFile(t, mapFile)
	a, err := netmap.Verify(first, devmapTrust(t, keys))
	if err != nil {
		t.Fatal(err)
	}
	b, err := netmap.Verify(rotated, devmapTrust(t, keys))
	if err != nil {
		t.Fatal(err)
	}
	if a.Header().Version != deployed || b.Header().Version != deployed+1 {
		t.Fatalf("rotated version %d to %d, want %d to %d", a.Header().Version, b.Header().Version, uint64(deployed), uint64(deployed+1))
	}

	// A deployed map behind the clock rotates to the current Unix time.
	behind := filepath.Join(dir, "behind.bin")
	mustRunCLI(t, "map", "build", "-keys", keys, "-out", behind, "-version", "5", "../../internal/devmap/testdata/m0.yaml")
	start := time.Now().Unix()
	if code, _, stderr := runCLI(t, "map", "rotate", "-keys", keys, "-out", behind, "../../internal/devmap/testdata/m0.yaml"); code != 1 || !strings.Contains(stderr, "-force") {
		t.Fatalf("a rotation while the secrets before the last still work: exit %d, %s", code, stderr)
	}
	mustRunCLI(t, "map", "rotate", "-force", "-keys", keys, "-out", behind, "../../internal/devmap/testdata/m0.yaml")
	m, err := netmap.Verify(readTestFile(t, behind), devmapTrust(t, keys))
	if err != nil {
		t.Fatal(err)
	}
	if v := m.Header().Version; v < uint64(start) || v > uint64(time.Now().Unix()) {
		t.Fatalf("a map at version 5 rotated to %d, want the current Unix time (from %d)", v, start)
	}
	link := func(m *netmap.Map) []byte {
		t.Helper()
		k, err := devmap.ReadNodeKey(filepath.Join(keys, "device-a.key"))
		if err != nil {
			t.Fatal(err)
		}
		sec, err := m.Open(k.Map)
		if err != nil {
			t.Fatal(err)
		}
		if len(sec.Links) != 1 || len(sec.Links[0].Endpoints) == 0 {
			t.Fatalf("device-a's section: %+v", sec)
		}
		return sec.Links[0].Endpoints[0].Credential
	}
	if slices.Equal(link(a), link(b)) {
		t.Error("the rotation left device-a's link credential")
	}
	// The nodes' keys still open their sections, under the same names.
	if section := mustRunCLI(t, "map", "inspect", "-keys", keys, "-node-key", filepath.Join(keys, "device-a.key"), mapFile); !strings.Contains(section, "(device-a)") {
		t.Fatalf("device-a's section after the rotation:\n%s", section)
	}
}

func TestMapInspectRejectsTamperedMaps(t *testing.T) {
	dir := t.TempDir()
	keys, mapFile := filepath.Join(dir, "keys"), filepath.Join(dir, "map.bin")
	spec := filepath.Join(dir, "spec.yaml")
	if err := os.WriteFile(spec, []byte("nodes:\n  - name: s\n    lan: false\n    tunnel: false\n    endpoints: [udp://192.0.2.1:4500]\n    ingress: true\n  - {name: d}\npaths:\n  - [d, s]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRunCLI(t, "space", "keygen", "-out", keys)
	nodeKeys(t, keys, "s", "d")
	mustRunCLI(t, "map", "build", "-keys", keys, "-out", mapFile, spec)
	original, err := os.ReadFile(mapFile)
	if err != nil {
		t.Fatal(err)
	}
	mustRunCLI(t, "map", "inspect", "-keys", keys, mapFile)

	// A byte in the header, one in a sealed section, one in the signature,
	// and a truncated map.
	for name, tamper := range map[string]func([]byte) []byte{
		"header":    func(b []byte) []byte { b[20] ^= 1; return b },
		"section":   func(b []byte) []byte { b[len(b)/2] ^= 0x80; return b },
		"signature": func(b []byte) []byte { b[len(b)-1] ^= 1; return b },
		"truncated": func(b []byte) []byte { return b[:len(b)-1] },
	} {
		tampered := filepath.Join(dir, name+".bin")
		if err := os.WriteFile(tampered, tamper(append([]byte(nil), original...)), 0o644); err != nil {
			t.Fatal(err)
		}
		code, stdout, stderr := runCLI(t, "map", "inspect", "-keys", keys, "-node-key", filepath.Join(keys, "d.key"), tampered)
		if code != 1 || !strings.Contains(stderr, "is not a valid map") || stdout != "" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", name, code, stdout, stderr)
		}
	}
}

func TestMapBuildNamesSpecLocations(t *testing.T) {
	dir := t.TempDir()
	spec := filepath.Join(dir, "spec.yaml")
	if err := os.WriteFile(spec, []byte("nodes:\n  - name: s\n    lan: false\n    tunnel: false\n    endpoints: [udp://relay.example.com:4500]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runCLI(t, "map", "build", "-keys", dir, spec)
	if code != 1 || !strings.Contains(stderr, spec+":5:17: s: endpoint") || !strings.Contains(stderr, "not an IP literal") {
		t.Fatalf("exit %d, %s", code, stderr)
	}
}

func TestKeygenNeverReplacesKeys(t *testing.T) {
	keys := filepath.Join(t.TempDir(), "keys")
	mustRunCLI(t, "space", "keygen", "-out", keys)
	if code, _, stderr := runCLI(t, "space", "keygen", "-out", keys); code != 1 || !strings.Contains(stderr, "never replaced") {
		t.Errorf("space again: exit %d, %s", code, stderr)
	}
}

func TestMapSpecPrintsTheFormat(t *testing.T) {
	if out := mustRunCLI(t, "map", "spec"); out != devmap.Reference {
		t.Fatal("map spec doesn't print the reference spec")
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{{}, {"map"}, {"map", "nope"}, {"map", "build"}, {"map", "spec", "extra"}, {"space", "keygen", "-nope"}} {
		if code, stdout, stderr := runCLI(t, args...); code != 2 || stdout != "" || !strings.Contains(stderr, "usage: tpol-admin ") {
			t.Errorf("%v: exit %d, stdout %q, stderr %q", args, code, stdout, stderr)
		}
	}
	if code, stdout, _ := runCLI(t, "help"); code != 0 || !strings.Contains(stdout, "  map build ") {
		t.Errorf("help: exit %d, %q", code, stdout)
	}
	if code, _, stderr := runCLI(t, "map", "build", "-h"); code != 0 || !strings.Contains(stderr, "-version") {
		t.Errorf("map build -h: exit %d, %q", code, stderr)
	}
}

// No command prints a private key or a link secret, whatever it does,
// errors included.
func TestCommandsNeverPrintSecrets(t *testing.T) {
	dir := t.TempDir()
	keys, offline, mapFile := filepath.Join(dir, "keys"), filepath.Join(dir, "offline"), filepath.Join(dir, "map.bin")
	t.Setenv("SERVER_1_IPV4", "192.0.2.10")
	t.Setenv("SERVER_1_IPV6", "2001:db8::10")
	var outputs []string
	runAll := func(args ...string) {
		_, stdout, stderr := runCLI(t, args...)
		outputs = append(outputs, stdout, stderr)
	}
	nodes := []string{"server-1", "device-a", "device-b"}
	runAll("space", "keygen", "-out", keys, "-recovery-out", offline)
	nodeKeys(t, keys, nodes...)
	runAll("space", "keygen", "-out", keys) // refused: exists
	runAll("map", "build", "-keys", keys, "-out", mapFile, "../../internal/devmap/testdata/m0.yaml")
	runAll("map", "build", "-keys", keys, "-out", mapFile, "-version", "99999999999999999", "../../internal/devmap/testdata/m0.yaml")
	runAll("map", "rotate", "-keys", keys, "-out", mapFile, "../../internal/devmap/testdata/m0.yaml")
	runAll("map", "rotate", "-keys", keys, "-out", mapFile, "../../internal/devmap/testdata/m0.yaml") // refused: too early
	runAll("map", "inspect", "-keys", keys, mapFile)
	// A damaged secrets file is named, not quoted.
	secretsFile := filepath.Join(keys, devmap.SecretsFile)
	damaged := bytes.Replace(readTestFile(t, secretsFile), []byte("{"), []byte("["), 1)
	if err := os.WriteFile(secretsFile, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	runAll("map", "build", "-keys", keys, "-out", mapFile, "../../internal/devmap/testdata/m0.yaml")
	for _, n := range nodes {
		runAll("map", "inspect", "-keys", keys, "-node-key", filepath.Join(keys, n+".key"), mapFile)
	}
	runAll("map", "inspect", "-keys", keys, "-node-key", filepath.Join(keys, "server-1.pub"), mapFile) // a public file as a key
	runAll("map", "spec")

	space, err := devmap.ReadSpaceKeys(filepath.Join(keys, devmap.SpaceKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	rec, err := os.ReadFile(filepath.Join(offline, devmap.RecoveryKeyFile))
	if err != nil {
		t.Fatal(err)
	}
	recoverySeed := strings.Trim(strings.TrimSpace(string(rec[strings.LastIndex(string(rec), ":")+1:])), `"`)
	secrets := map[string][]byte{"signing key": space.Signing.Seed()}
	if secrets["recovery key"], err = hex.DecodeString(recoverySeed); err != nil {
		t.Fatal(err)
	}
	m, err := netmap.Verify(readTestFile(t, mapFile), devmapTrust(t, keys))
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range nodes {
		k, err := devmap.ReadNodeKey(filepath.Join(keys, n+".key"))
		if err != nil {
			t.Fatal(err)
		}
		secrets[n+" map key"], secrets[n+" WireGuard key"] = k.Map[:], k.WireGuard[:]
		sec, err := m.Open(k.Map)
		if err != nil {
			t.Fatal(err)
		}
		for _, in := range sec.Inbound {
			secrets[n+" link secret from "+in.Peer.String()] = in.Credential
			secrets[n+" previous link secret from "+in.Peer.String()] = in.Previous.Credential
		}
	}
	all := strings.ToLower(strings.Join(outputs, "\n"))
	for what, b := range secrets {
		h := hex.EncodeToString(b)
		if strings.Contains(all, h[:16]) || strings.Contains(all, base64.StdEncoding.EncodeToString(b)[:16]) {
			t.Errorf("an output shows the %s", what)
		}
	}
}

func readTestFile(t *testing.T, path string) []byte {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func devmapTrust(t *testing.T, keys string) netmap.Trust {
	t.Helper()
	trust, err := devmap.ReadTrust(filepath.Join(keys, devmap.TrustFile))
	if err != nil {
		t.Fatal(err)
	}
	return trust
}

func TestMapBuildVersions(t *testing.T) {
	dir := t.TempDir()
	keys, mapFile := filepath.Join(dir, "keys"), filepath.Join(dir, "map.bin")
	t.Setenv("SERVER_1_IPV4", "192.0.2.10")
	t.Setenv("SERVER_1_IPV6", "2001:db8::10")
	mustRunCLI(t, "space", "keygen", "-out", keys)
	nodeKeys(t, keys, "server-1", "device-a", "device-b")
	if code, _, stderr := runCLI(t, "map", "build", "-keys", keys, "-out", mapFile, "-version", "9007199254740993", "../../internal/devmap/testdata/m0.yaml"); code != 1 || !strings.Contains(stderr, "map version 9007199254740993: must be from 1 to 9007199254740992") {
		t.Fatalf("too high a version: exit %d, %s", code, stderr)
	}
	// A map from the future (another clock, a hand-set version) is followed
	// by one past it, so nodes take the rebuild.
	mustRunCLI(t, "map", "build", "-keys", keys, "-out", mapFile, "-version", "9000000000000", "../../internal/devmap/testdata/m0.yaml")
	if out := mustRunCLI(t, "map", "build", "-keys", keys, "-out", mapFile, "../../internal/devmap/testdata/m0.yaml"); !strings.Contains(out, "map version 9000000000001 ") {
		t.Fatalf("rebuild: %s", out)
	}
}

const dbipFixture = "192.0.2.0,192.0.2.255,DM\n" +
	"198.51.100.0,198.51.100.255,AG\n" +
	"203.0.113.0,203.0.113.255,DM\n" +
	"::,1fff:ffff:ffff:ffff:ffff:ffff:ffff:ffff,ZZ\n" +
	"2001:db8::,2001:db8:ffff:ffff:ffff:ffff:ffff:ffff,DM\n"

func TestListsBuild(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "dbip-country-lite.csv")
	if err := os.WriteFile(src, []byte(dbipFixture), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")

	var first []byte
	for range 2 {
		code, stdout, stderr := runCLI(t, "lists", "build", "-only", "DM", "-out", out, src)
		if code != 0 {
			t.Fatalf("exit %d, stderr %q", code, stderr)
		}
		blob, err := os.ReadFile(filepath.Join(out, "dm.geoip"))
		if err != nil {
			t.Fatal(err)
		}
		set, err := lists.Decode(blob)
		if err != nil || len(set.Prefixes()) != 3 {
			t.Fatalf("blob: %v %v", set.Prefixes(), err)
		}
		// name, sha256, bytes, then entries in and prefixes out per family:
		// two DM ranges for IPv4, one for IPv6.
		row := fmt.Sprintf("dm %x %d 2 2 1 1", sha256.Sum256(blob), len(blob))
		lines := strings.Split(strings.TrimSpace(stdout), "\n")
		if len(lines) != 4 || strings.Join(strings.Fields(lines[1]), " ") != row ||
			lines[2] != "" || !strings.HasPrefix(lines[3], "IP Geolocation by DB-IP (CC BY 4.0)") {
			t.Fatalf("stdout %q, want a row %q and the attribution", stdout, row)
		}
		if stderr != "" {
			t.Fatalf("stderr %q", stderr)
		}
		if first != nil && string(first) != string(blob) {
			t.Fatal("second build differs")
		}
		first = blob
	}
	if _, err := os.Stat(filepath.Join(out, "ag.geoip")); !os.IsNotExist(err) {
		t.Fatalf("ag.geoip written without being asked for: %v", err)
	}

	code, _, stderr := runCLI(t, "lists", "build", "-out", out, src)
	if code != 0 || !strings.Contains(stderr, "warning: zz: left out 1 IPv6 entries overlapping the IPv4-mapped range") {
		t.Fatalf("all lists: exit %d, stderr %q", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(out, "ag.geoip")); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		args []string
		code int
	}{
		{[]string{"-only", "be", "-out", out, src}, 1},
		{[]string{"-out", out, filepath.Join(dir, "missing.csv")}, 1},
		{[]string{"-out", out, filepath.Join(dir, "source.mmdb")}, 1},
		{[]string{"-format", "v2fly", "-out", out, src}, 1},
	} {
		if code, _, stderr := runCLI(t, append([]string{"lists", "build"}, c.args...)...); code != c.code {
			t.Errorf("%v: exit %d, want %d, stderr %q", c.args, code, c.code, stderr)
		}
	}
	if code, _, _ := runCLI(t, "lists", "build"); code != 2 {
		t.Errorf("no source: exit %d", code)
	}
}

// A list built by `lists build` goes into a hand-made map: the header
// lists it, the section of the node that uses it names it.
func TestMapBuildTakesLists(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "dbip-country-lite.csv")
	if err := os.WriteFile(src, []byte(dbipFixture), 0o644); err != nil {
		t.Fatal(err)
	}
	mustRunCLI(t, "lists", "build", "-only", "dm", "-out", filepath.Join(dir, "lists"), src)
	blob, err := os.ReadFile(filepath.Join(dir, "lists", "dm.geoip"))
	if err != nil {
		t.Fatal(err)
	}
	spec := filepath.Join(dir, "spec.yaml")
	if err := os.WriteFile(spec, []byte(`lists:
  - {name: dm, file: lists/dm.geoip}
nodes:
  - {name: s, lan: false, tunnel: false, ingress: true, endpoints: ["udp://192.0.2.1:4500"]}
  - {name: d, lists: [dm]}
paths:
  - [d, s]
`), 0o644); err != nil {
		t.Fatal(err)
	}
	keys, mapFile := filepath.Join(dir, "keys"), filepath.Join(dir, "map.bin")
	mustRunCLI(t, "space", "keygen", "-out", keys)
	nodeKeys(t, keys, "s", "d")
	mustRunCLI(t, "map", "build", "-keys", keys, "-out", mapFile, spec)
	sum := fmt.Sprintf("sha256 %x, %d bytes", sha256.Sum256(blob), len(blob))
	if out := mustRunCLI(t, "map", "inspect", "-keys", keys, mapFile); !strings.Contains(out, "blobs:\n  - geoip: "+sum) {
		t.Errorf("header:\n%s", out)
	}
	if out := mustRunCLI(t, "map", "inspect", "-keys", keys, "-node-key", filepath.Join(keys, "d.key"), mapFile); !strings.Contains(out, "  - geoip dm: "+sum) {
		t.Errorf("d's section:\n%s", out)
	}

	if err := os.WriteFile(filepath.Join(dir, "lists", "dm.geoip"), []byte("junk"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := runCLI(t, "map", "build", "-keys", keys, "-out", mapFile, spec); code != 1 ||
		!strings.Contains(stderr, "spec.yaml:2:6: list dm: ") || !strings.Contains(stderr, "is not a GeoIP list blob") {
		t.Errorf("a junk list: exit %d, stderr %q", code, stderr)
	}
}
