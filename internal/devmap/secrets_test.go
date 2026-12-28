package devmap

import (
	"bytes"
	"crypto/ecdh"
	"maps"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/KucherenkoIvan/thinkpol-vpn/join"
	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/linksettings"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
	transportv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/transport/v1"
)

const pairSpec = `nodes:
  - name: s
    lan: false
    tunnel: false
    endpoints: [udp://192.0.2.1:4500, reality://192.0.2.1:443]
    reality: {target: 192.0.2.80:443, server_names: [www.example.net]}
    ingress: true
  - {name: a}
  - {name: b}
paths:
  - [a, s]
  - [b, s]
`

var day0 = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

const day = 24 * time.Hour

// builder builds one space's maps, from specs that may differ, into one
// directory.
type builder struct {
	t    *testing.T
	f    fixture
	opts BuildOptions
}

func newBuilder(t *testing.T) *builder {
	dir := t.TempDir()
	return &builder{t: t, f: newFixture(t, "spec.yaml", []byte(pairSpec), nil), opts: BuildOptions{KeysDir: dir, Out: filepath.Join(dir, "map.bin")}}
}

func (b *builder) spec(text string) {
	b.t.Helper()
	s, err := ParseSpec("spec.yaml", []byte(text), nil)
	if err != nil {
		b.t.Fatal(err)
	}
	b.f.spec = s
	for _, n := range s.Nodes {
		if _, ok := b.f.keys.Nodes[n.Name]; !ok {
			b.reissue(n.Name)
		}
	}
}

func (b *builder) reissue(name string) {
	k := keyfile.NewNodeKeys()
	b.f.nodes[name], b.f.keys.Nodes[name] = k, public(k)
}

func buildFile(t *testing.T, f fixture, o BuildOptions) Built {
	t.Helper()
	built, err := BuildFile(f.spec, f.keys, o)
	if err != nil {
		t.Fatal(err)
	}
	return built
}

func (b *builder) at(now time.Time, rotate, force bool) (Built, error) {
	o := b.opts
	o.Now, o.Rotate, o.Force = now, rotate, force
	return BuildFile(b.f.spec, b.f.keys, o)
}

// linkKeys is what one end of a link has of it on one transport.
type linkKeys struct {
	secret, listener         string // listener is the reality listener's public key
	previous, previousListen string
	until                    time.Time
}

// build makes the map and returns each device's end of its links by "device
// transport", having checked that the server's end agrees.
func (b *builder) build(now time.Time) map[string]linkKeys {
	b.t.Helper()
	if _, err := b.at(now, false, false); err != nil {
		b.t.Fatal(err)
	}
	return b.links()
}

func (b *builder) links() map[string]linkKeys {
	t := b.t
	t.Helper()
	data, err := os.ReadFile(b.opts.Out)
	if err != nil {
		t.Fatal(err)
	}
	m, err := netmap.Verify(data, b.f.space.Trust())
	if err != nil {
		t.Fatal(err)
	}
	open := func(name string) netmap.Section {
		sec, err := m.Open(b.f.nodes[name].Map)
		if err != nil {
			t.Fatal(err)
		}
		return sec
	}
	server := open("s")
	var listen transportv1.RealityListenSettings
	for _, l := range server.Node.Listeners {
		if l.Transport == linksettings.Reality {
			if err := proto.Unmarshal(l.Settings, &listen); err != nil {
				t.Fatal(err)
			}
		}
	}
	pub := func(private []byte) string {
		if len(private) == 0 {
			return ""
		}
		k, err := ecdh.X25519().NewPrivateKey(private)
		if err != nil {
			t.Fatal(err)
		}
		return string(k.PublicKey().Bytes())
	}
	dialed := func(settings []byte) string {
		var d transportv1.RealityDialSettings
		if err := proto.Unmarshal(settings, &d); err != nil {
			t.Fatal(err)
		}
		if name := d.GetServerName(); name != "" && !slices.Contains(listen.GetServerNames(), name) {
			t.Fatalf("a device asks for %q, the listener takes %q", name, listen.GetServerNames())
		}
		return string(d.GetPublicKey())
	}
	out := map[string]linkKeys{}
	for _, n := range b.f.spec.Nodes {
		if !n.LANOrTunnel() {
			continue
		}
		sec := open(n.Name)
		for _, e := range sec.Links[0].Endpoints {
			k := linkKeys{secret: string(e.Credential), listener: dialed(e.Settings)}
			i := slices.IndexFunc(server.Inbound, func(in netmap.InboundLink) bool {
				return in.Peer == sec.Node.ID && in.Transport == e.Transport
			})
			if i < 0 {
				t.Fatalf("the server has no %s link of %s", e.Transport, n.Name)
			}
			in := server.Inbound[i]
			if !bytes.Equal(in.Credential, e.Credential) || (in.Previous == nil) != (e.Previous == nil) {
				t.Fatalf("the ends of %s's %s link differ", n.Name, e.Transport)
			}
			if p := e.Previous; p != nil {
				k.previous, k.previousListen, k.until = string(p.Credential), dialed(p.Settings), p.Until.UTC()
				if !bytes.Equal(in.Previous.Credential, p.Credential) || !in.Previous.Until.Equal(p.Until) {
					t.Fatalf("the ends of %s's previous %s link differ", n.Name, e.Transport)
				}
			}
			if e.Transport == linksettings.Reality && (k.listener != pub(listen.GetPrivateKey()) || k.previous != "" && k.previousListen != pub(listen.GetPreviousPrivateKey())) {
				t.Fatalf("%s dials another reality key than the listener's", n.Name)
			}
			out[n.Name+" "+e.Transport] = k
		}
	}
	return out
}

func (b *builder) file() []byte {
	b.t.Helper()
	data, err := os.ReadFile(filepath.Join(b.opts.KeysDir, SecretsFile))
	if err != nil {
		b.t.Fatal(err)
	}
	return data
}

// replaced checks that now has was's secrets as its previous ones, until until.
func replaced(t *testing.T, was, now map[string]linkKeys, until time.Time) {
	t.Helper()
	if len(now) == 0 {
		t.Fatal("no links")
	}
	for name, k := range now {
		old := was[name]
		if k.secret == old.secret || k.listener != "" && k.listener == old.listener {
			t.Errorf("%s kept its secret", name)
		}
		if k.previous != old.secret || k.previousListen != old.listener || !k.until.Equal(until) {
			t.Errorf("%s: its previous secret isn't the one before, or ends %v, want %v", name, k.until, until)
		}
	}
}

// A new map has the secrets of the one before for every link that is still
// there, whatever else changed.
func TestANewMapKeepsTheLinksItDoesntChange(t *testing.T) {
	b := newBuilder(t)
	first := b.build(day0)
	if again := b.build(day0.Add(day)); !maps.Equal(first, again) {
		t.Error("building the same spec again changed a link")
	}

	b.spec(strings.Replace(pairSpec, "paths:", "  - {name: c}\npaths:\n  - [c, s]", 1))
	more := b.build(day0.Add(2 * day))
	if len(more) != len(first)+2 {
		t.Fatalf("%d links with one more device, had %d", len(more), len(first))
	}
	for name, k := range first {
		if more[name] != k {
			t.Errorf("a new device changed %s", name)
		}
	}
}

// Nothing of a node that left, or got new keys, is in the next map or the file,
// so nothing of it comes back either.
func TestARemovedOrReissuedNodeGetsNewSecrets(t *testing.T) {
	removed := strings.NewReplacer("  - {name: b}\n", "", "  - [b, s]\n", "").Replace(pairSpec)
	for name, change := range map[string]func(b *builder){
		"removed":  func(b *builder) { b.spec(removed); b.build(day0.Add(2 * day)); b.spec(pairSpec) },
		"reissued": func(b *builder) { b.reissue("b") },
	} {
		t.Run(name, func(t *testing.T) {
			b := newBuilder(t)
			b.build(day0)
			if _, err := b.at(day0.Add(day), true, false); err != nil {
				t.Fatal(err)
			}
			was := b.links() // each with a previous one
			id := b.f.keys.Nodes["b"].ID.String()
			change(b)
			now := b.build(day0.Add(3 * day))
			for _, tr := range []string{" udp", " reality"} {
				if now["a"+tr] != was["a"+tr] {
					t.Errorf("a's%s link changed", tr)
				}
				if k := now["b"+tr]; k.secret == was["b"+tr].secret || k.previous != "" {
					t.Errorf("b's%s link has an old secret", tr)
				}
			}
			if name == "reissued" && bytes.Contains(b.file(), []byte(id)) {
				t.Error("the file still has the old node")
			}
		})
	}
}

func TestSecretsAreReplacedAfter30Days(t *testing.T) {
	b := newBuilder(t)
	first := b.build(day0)
	if k := b.build(day0.Add(30*day - time.Second)); !maps.Equal(first, k) {
		t.Fatal("replaced before 30 days")
	}
	second := b.build(day0.Add(30 * day))
	replaced(t, first, second, day0.Add(60*day))
	if k := b.build(day0.Add(60*day - time.Second)); !maps.Equal(second, k) {
		t.Fatal("changed again before 30 days")
	}
	third := b.build(day0.Add(100 * day)) // no map was built for long
	replaced(t, second, third, day0.Add(130*day))
}

func TestRotate(t *testing.T) {
	b := newBuilder(t)
	if _, err := b.at(day0, true, false); err == nil {
		t.Fatal("rotated without a deployed map")
	}
	first := b.build(day0)
	built, err := b.at(day0.Add(day), true, false)
	if err != nil {
		t.Fatal(err)
	}
	second := b.links()
	replaced(t, first, second, day0.Add(31*day))
	if !built.PreviousUntil.Equal(day0.Add(31 * day)) {
		t.Errorf("reported until %v", built.PreviousUntil)
	}

	// The first secrets still work: another rotation would end them.
	before, file := readFile(t, b.opts.Out), b.file()
	if _, err := b.at(day0.Add(31*day-time.Second), true, false); err == nil || !strings.Contains(err.Error(), Date(day0.Add(31*day))) {
		t.Fatalf("rotated over secrets that still work, or didn't say until when: %v", err)
	}
	if !bytes.Equal(before, readFile(t, b.opts.Out)) || !bytes.Equal(file, b.file()) {
		t.Error("the refused rotation changed a file")
	}
	if _, err := b.at(day0.Add(2*day), true, true); err != nil {
		t.Fatal(err)
	}
	third := b.links()
	replaced(t, second, third, day0.Add(32*day))
	if _, err := b.at(day0.Add(32*day), true, false); err != nil {
		t.Errorf("refused after the old secrets' time: %v", err)
	}
}

// A build that fails leaves the secrets as they were, and so does one whose map
// has nowhere to go.
func TestAFailedBuildKeepsTheSecretsFile(t *testing.T) {
	b := newBuilder(t)
	b.build(day0)
	file := b.file()
	good := b.opts
	for name, fail := range map[string]func(){
		"spec":     func() { delete(b.f.keys.Nodes, "b") },
		"no dir":   func() { b.opts.Out = filepath.Join(b.opts.KeysDir, "absent", "map.bin") },
		"is a dir": func() { b.opts.Out = b.opts.KeysDir },
	} {
		key := b.f.keys.Nodes["b"]
		fail()
		if _, err := b.at(day0.Add(40*day), false, false); err == nil {
			t.Errorf("%s: the build didn't fail", name)
		}
		if !bytes.Equal(file, b.file()) {
			t.Errorf("%s: the failed build changed the secrets", name)
		}
		b.opts, b.f.keys.Nodes["b"] = good, key
	}
	if left, _ := filepath.Glob(filepath.Join(good.KeysDir, ".*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

// A crash after the secrets are written and before the map is: the next build's
// map links nodes that still have the one before.
func TestACrashBeforeTheMapIsWrittenStrandsNobody(t *testing.T) {
	b := newBuilder(t)
	deployed := b.build(day0)
	old := readFile(t, b.opts.Out)
	if _, err := b.at(day0.Add(day), true, false); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b.opts.Out, old, 0o600); err != nil {
		t.Fatal(err)
	}
	replaced(t, deployed, b.build(day0.Add(day)), day0.Add(31*day))
}

func TestTheSecretsFileIsReadLikeAPrivateKey(t *testing.T) {
	b := newBuilder(t)
	b.build(day0)
	path := filepath.Join(b.opts.KeysDir, SecretsFile)
	good := b.file()
	other := NewSecrets(spaceID(t), day0, nil)
	st, err := other.stage(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.commit(); err != nil {
		t.Fatal(err)
	}
	foreign := b.file()
	for name, data := range map[string][]byte{
		"another space's": foreign,
		"truncated":       good[:len(good)/2],
		"empty":           {},
		"unknown field":   bytes.Replace(good, []byte(`"made"`), []byte(`"mode"`), 1),
	} {
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := b.at(day0.Add(day), false, false); err == nil {
			t.Errorf("%s: read", name)
		}
	}
	if err := os.WriteFile(path, good, 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(path, 0o640); err != nil {
			t.Fatal(err)
		}
		if _, err := b.at(day0.Add(day), false, false); err == nil || !strings.Contains(err.Error(), "chmod 600") {
			t.Errorf("a file others can read: %v", err)
		}
		if err := os.Chmod(path, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if built, err := b.at(day0.Add(day), false, false); err != nil || built.NothingKept {
		t.Errorf("the good file: %+v, %v", built, err)
	}
	// Without the file there is a map whose secrets are unknown.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if built, err := b.at(day0.Add(day), false, false); err != nil || !built.NothingKept {
		t.Errorf("no file, but a map: %+v, %v", built, err)
	}
}

func spaceID(t *testing.T) netmap.SpaceID {
	t.Helper()
	k, err := NewSpaceKeys(nil)
	if err != nil {
		t.Fatal(err)
	}
	return k.ID
}

// withPlace builds day0's map, then opens it with a link for c.
func (b *builder) withPlace(now time.Time) (*Published, *Place) {
	t := b.t
	t.Helper()
	if _, err := b.at(day0, false, false); err != nil {
		t.Fatal(err)
	}
	if err := WriteSpace(b.opts.KeysDir, b.f.space); err != nil {
		t.Fatal(err)
	}
	p, err := OpenPublished(b.opts.KeysDir, b.opts.Out, now)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	if _, err := p.AddPlace("c", "s"); err != nil {
		t.Fatal(err)
	}
	pl, err := p.Place("c")
	if err != nil {
		t.Fatal(err)
	}
	return p, pl
}

func (b *builder) server() netmap.Section {
	b.t.Helper()
	m, err := netmap.Verify(readFile(b.t, b.opts.Out), b.f.space.Trust())
	if err != nil {
		b.t.Fatal(err)
	}
	sec, err := m.Open(b.f.nodes["s"].Map)
	if err != nil {
		b.t.Fatal(err)
	}
	return sec
}

// A map from before spaces had a /24 of their own: its spec names no network, its
// nodes have addresses outside the /24. A link must not give them others.
func TestALinkNeverMovesTheNodes(t *testing.T) {
	b := newBuilder(t)
	b.spec("space: {ipv4: 100.64.0.0/10}\n" + pairSpec)
	p, _ := b.withPlace(day0.Add(day))
	p.Spec.IPv4Network = netip.Prefix{}
	was := b.file()
	if _, _, err := p.Write(); err == nil || !strings.Contains(err.Error(), "100.64.0.0/10") {
		t.Errorf("written: %v", err)
	}
	if string(b.file()) != string(was) {
		t.Error("the secrets changed")
	}
	p.Spec.IPv4Network = netmap.CGNAT
	if _, _, err := p.Write(); err != nil {
		t.Error(err)
	}
}

// approve lets a new machine in at the place, and leaves the map to the builder.
func (b *builder) approve(p *Published, pl *Place, server string) keyfile.NodeKeys {
	t := b.t
	t.Helper()
	k := keyfile.NewNodeKeys()
	pub, _, err := p.Approve(pl, Device{Name: "c", Server: server, LAN: true}, k.WireGuard.Public(), k.Map.Public())
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := p.Write(); err != nil {
		t.Fatal(err)
	}
	p.Close()
	k.ID = pub.ID
	b.f.spec, b.f.keys.Nodes["c"], b.f.nodes["c"] = p.Spec, pub, k
	return k
}

// A machine that hasn't come in yet has only its link to hear that it is approved, and
// its own secret from there, whatever that is by then.
func TestAnApprovedMachinesPlaceStays(t *testing.T) {
	b, now := newBuilder(t), day0.Add(29*day)
	p, pl := b.withPlace(now)
	link := string(pl.Credential)
	k := b.approve(p, pl, "s")

	stays := func(want bool) {
		t.Helper()
		places := b.server().Places
		if len(places) == 1 != want || want && (places[0].Node != k.ID || string(places[0].Credential) != link || !places[0].Until.Equal(now.Add(LinkLife))) {
			t.Errorf("places %+v, want c's: %t", places, want)
		}
	}
	stays(true)
	if _, err := b.at(now.Add(6*day), true, false); err != nil {
		t.Fatal(err)
	}
	stays(true)
	with := b.f.spec
	for _, without := range []func() (*Spec, error){
		func() (*Spec, error) { return with.Remove("c") },
		func() (*Spec, error) { return with.Unlink("c", "s") },
	} {
		var err error
		if b.f.spec, err = without(); err != nil {
			t.Fatal(err)
		}
		if _, err := b.at(now.Add(6*day), false, true); err != nil {
			t.Fatal(err)
		}
		stays(false) // or the link would open a place for anybody again
	}
	b.f.spec = with
	if _, err := b.at(now.Add(8*day), false, false); err != nil {
		t.Fatal(err)
	}
	stays(false)
}

// Two home computers and no server.
const homesSpec = `space: {name: home, stun: ["192.0.2.7:3478", "192.0.2.8:3478", "192.0.2.9:3478", "192.0.2.10:3478"], nostr: ["wss://192.0.2.17"]}
nodes:
  - {name: s, tunnel: false, ingress: true}
  - {name: a, tunnel: false}
paths:
  - [a, s]
links:
  - {between: [a, s], transports: [p2p]}
`

func TestALinkToAHomeComputer(t *testing.T) {
	b := newBuilder(t)
	b.spec(homesSpec)
	p, pl := b.withPlace(day0)
	home := b.server()
	link, err := p.AddPlace("another", "s")
	if err != nil {
		t.Fatal(err)
	}
	text, err := link.Encode()
	if err != nil {
		t.Fatal(err)
	}
	if link, err = join.ParseLink(text); err != nil {
		t.Fatal(err)
	}
	ask, err := linksettings.ParseP2PDial("", link.Server.Credential, link.Server.Settings)
	if err != nil || ask != home.Node.IPv4 || link.ServerKey != b.f.keys.Nodes["s"].WireGuard {
		t.Errorf("the link leads to %v with key %v: %v", ask, link.ServerKey, err)
	}
	if o := link.Outside; len(o.STUN) != 3 || len(o.NostrRelays) != 1 || o.NostrRelays[0].URL != "wss://192.0.2.17" {
		t.Errorf("they find each other by %+v", o)
	}

	k := b.approve(p, pl, "s")
	was := home.Outside
	home = b.server()
	if len(home.Places) != 2 || home.Places[1].Transport != "p2p" || string(home.Places[1].Credential) != string(link.Server.Credential) {
		t.Errorf("places %+v", home.Places)
	}
	if !reflect.DeepEqual(home.Outside, was) || len(was.STUN) != 4 {
		t.Errorf("the link's map changes the STUN servers and Nostr relays from %+v to %+v", was, home.Outside)
	}
	m, err := netmap.Verify(readFile(t, b.opts.Out), b.f.space.Trust())
	if err != nil {
		t.Fatal(err)
	}
	own, err := m.Open(k.Map)
	if err != nil {
		t.Fatal(err)
	}
	if len(own.Links) != 1 || len(own.Links[0].Endpoints) != 1 || own.Links[0].Endpoints[0].Transport != "p2p" ||
		!slices.ContainsFunc(home.Inbound, func(in netmap.InboundLink) bool {
			return in.Peer == k.ID && string(in.Credential) == string(own.Links[0].Endpoints[0].Credential)
		}) {
		t.Errorf("c's links %+v", own.Links)
	}
}

// The only node with a place to ask at is one that both ends can find.
func TestALinkSaysWhatTheSpaceLacks(t *testing.T) {
	for off, want := range map[string]string{`, nostr: ["wss://192.0.2.17"]`: "needs nostr", `stun: ["192.0.2.7:3478", "192.0.2.8:3478", "192.0.2.9:3478", "192.0.2.10:3478"], `: "needs stun"} {
		s := parseDeviceSpec(t, strings.Replace(homesSpec, off, "", 1))
		p := Published{Spec: s}
		if _, err := p.ServerID("s"); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %s", err, want)
		}
		if _, err := p.ServerID("a"); err == nil || !strings.Contains(err.Error(), "can't connect") {
			t.Errorf("a computer without ingress: %v", err)
		}
	}
}

// A place stays in the maps built from the spec until its end.
func TestPlacesInTheNextMaps(t *testing.T) {
	b := newBuilder(t)
	p, _ := b.withPlace(day0)
	if _, _, err := p.Write(); err != nil {
		t.Fatal(err)
	}
	p.Close()
	for after, want := range map[time.Duration]int{day: 1, LinkLife: 0} {
		if _, err := b.at(day0.Add(after), false, false); err != nil {
			t.Fatal(err)
		}
		if n := len(b.server().Places); n != want {
			t.Errorf("%d places in the map %v later", n, after)
		}
	}
}
