package devmap

import (
	"crypto/ecdh"
	"crypto/rand"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"path/filepath"
	"slices"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/join"
	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/linksettings"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

// LinkLife is how long a link works, and how long an approved machine has to come in.
const LinkLife = 7 * 24 * time.Hour

// LockFolder fails at once if another process, or another call, has the lock.
func LockFolder(keysDir string) (unlock func(), err error) {
	held, err := lock(keysDir)
	if errors.Is(err, errLocked) {
		return nil, fmt.Errorf("another tpol-admin is working in %s right now", keysDir)
	}
	if err != nil {
		return nil, err
	}
	return func() { _ = held.Close() }, nil
}

var errLocked = errors.New("locked")

// published is what the last map was built from, whatever has happened to the
// spec, the lists and the keys' files since.
type published struct {
	Version uint64                `json:"version"`
	Spec    string                `json:"spec"`
	Vars    map[string]string     `json:"vars,omitempty"`
	Lists   []netmap.BlobRef      `json:"lists,omitempty"` // in the spec's order
	Nodes   map[string]NodePublic `json:"nodes"`
}

func newPublished(s *Spec, k Keys, version uint64) *published {
	p := &published{Version: version, Spec: s.Source, Vars: s.Vars, Nodes: map[string]NodePublic{}}
	for _, l := range s.Lists {
		p.Lists = append(p.Lists, l.Ref)
	}
	for _, n := range s.Nodes {
		p.Nodes[n.Name] = k.Nodes[n.Name]
	}
	return p
}

func (p *published) spec() (*Spec, error) {
	s, err := ParseSpec("the last map's spec", []byte(p.Spec), lookupIn(p.Vars))
	if err != nil {
		return nil, err
	}
	if len(s.Lists) != len(p.Lists) {
		return nil, fmt.Errorf("%s: holds another number of lists than its spec", SecretsFile)
	}
	for i, ref := range p.Lists {
		s.Lists[i].Ref = ref
	}
	return s, nil
}

type Decision string

const (
	Undecided Decision = ""
	Approved  Decision = "approved"
	Declined  Decision = "declined"
)

// Place is what a link reserves: a machine's place on one server.
type Place struct {
	// Name is the admin's for the machine, the one in the spec once approved.
	Name string `json:"name"`
	// Node is the id the machine will have, Server that of the link's server.
	Node       string `json:"node"`
	Server     string `json:"server"`
	Transport  string `json:"transport"`
	Credential []byte `json:"credential"`
	// Until is the link's end; once approved, by when its machine has to come in.
	Until    time.Time `json:"until"`
	Decision Decision  `json:"decision,omitempty"`
}

func (p Place) String() string   { return "Place(" + p.Name + ", redacted)" }
func (p Place) GoString() string { return p.String() }

// Published is a space as its last map has it, to make the next one with only
// one thing changed. Unpublished edits of the spec stay out.
type Published struct {
	Spec      *Spec
	keys      Keys
	secrets   *Secrets
	path, out string
	// Close lets others change the space (OpenPublished).
	Close func()
}

// OpenPublished keeps everyone else from changing the space until Close.
func OpenPublished(keysDir, out string, now time.Time) (*Published, error) {
	unlock, err := LockFolder(keysDir)
	if err != nil {
		return nil, err
	}
	p, err := ReadPublished(keysDir, now)
	if err != nil {
		unlock()
		return nil, err
	}
	if _, err = p.Spec.resolveOutside(nil); err != nil {
		unlock()
		return nil, err
	}
	p.out, p.Close = out, unlock
	return p, nil
}

// ReadPublished is for looking only.
func ReadPublished(keysDir string, now time.Time) (*Published, error) {
	p := &Published{path: filepath.Join(keysDir, SecretsFile)}
	var err error
	if p.keys, err = LoadKeys(keysDir, &Spec{}); err != nil {
		return nil, err
	}
	p.secrets, err = readSecrets(p.path, p.keys.Space, now)
	if errors.Is(err, fs.ErrNotExist) || err == nil && p.secrets.published == nil {
		return nil, fmt.Errorf("%s doesn't say what the space's last map was built from: build one with tpol-admin map build and send it with tpol-admin map send", p.path)
	}
	if err != nil {
		return nil, err
	}
	if p.Spec, err = p.secrets.published.spec(); err != nil {
		return nil, fmt.Errorf("%s: %w: build a map from the space's file with tpol-admin map build and send it with tpol-admin map send", p.path, err)
	}
	p.keys.Nodes = p.secrets.published.Nodes
	return p, nil
}

func (p *Published) Version() uint64                   { return p.secrets.published.Version }
func (p *Published) Space() netmap.SpaceID             { return p.keys.Space }
func (p *Published) RequestKey() netmap.NodePrivateKey { return p.secrets.requestKey }

// Places are the links' that haven't been over for long, the oldest first.
func (p *Published) Places() []Place { return slices.Clone(p.secrets.places) }

// Addresses are the last map's, two for each node, by their ids.
func (p *Published) Addresses() map[string][2]netip.Addr {
	all := map[string][2]netip.Addr{}
	if p.secrets.last != nil {
		for id, n := range p.secrets.last.Nodes {
			all[id] = [2]netip.Addr{n.IPv4, n.IPv6}
		}
	}
	return all
}

// Place is the newest of that name.
func (p *Published) Place(name string) (*Place, error) {
	for i := range slices.Backward(p.secrets.places) {
		if p.secrets.places[i].Name == name {
			return &p.secrets.places[i], nil
		}
	}
	return nil, Refuse("no join link was made for %s", name)
}

// ServerName is false for a server that is gone from the space.
func (p *Published) ServerName(id string) (string, bool) {
	for _, n := range p.Spec.Nodes {
		if p.keys.Nodes[n.Name].ID.String() == id {
			return n.Name, true
		}
	}
	return "", false
}

func (p *Published) ServerID(name string) (string, error) {
	i := p.Spec.node(name)
	if i < 0 {
		return "", Refuse("the space's last map has no server %s", name)
	}
	switch n := p.Spec.Nodes[i]; {
	case !n.Ingress || len(n.Endpoints) > 0 && !slices.ContainsFunc(n.Endpoints, Address.Known):
		return "", Refuse("a new machine can't connect to %s: a link needs a server with ingress: true and reality or udp endpoints", name)
	case len(n.Endpoints) == 0 && len(p.Spec.STUN) == 0:
		return "", Refuse("a link to %s needs stun", name)
	case len(n.Endpoints) == 0 && len(p.Spec.Nostr) == 0:
		return "", Refuse("a link to %s needs nostr", name)
	}
	return p.keys.Nodes[name].ID.String(), nil
}

// AddPlace reserves a place in the next map and returns the link to it.
func (p *Published) AddPlace(name, server string) (join.Link, error) {
	id, err := p.ServerID(server)
	if err != nil {
		return join.Link{}, err
	}
	n := p.Spec.Nodes[p.Spec.node(server)]
	link := join.Link{Space: p.keys.Space, SigningKey: p.keys.Trust().SigningKey, Until: p.secrets.now.Add(LinkLife).Truncate(time.Second)}
	// The disguised transport, if the server has it.
	at := slices.IndexFunc(n.Endpoints, func(a Address) bool { return a.Transport == linksettings.Reality })
	if at < 0 {
		at = slices.IndexFunc(n.Endpoints, Address.Known)
	}
	e := netmap.Endpoint{Transport: linksettings.P2P}
	if at >= 0 {
		e.Transport, e.Address = n.Endpoints[at].Transport, n.Endpoints[at].AddrPort
	}
	e.Credential = make([]byte, transports[e.Transport].secretSize)
	_, _ = rand.Read(e.Credential)
	switch e.Transport {
	case linksettings.P2P:
		key := netmap.GenerateWireGuardKey()
		e.Credential, e.Settings = key[:], linksettings.P2PSettings(p.Addresses()[id][0])
		link.ServerKey, link.Outside = p.keys.Nodes[server].WireGuard, p.Spec.outside
		// As many as a link that people send each other has room for.
		link.Outside.STUN = link.Outside.STUN[:min(len(link.Outside.STUN), 3)]
		link.Outside.NostrRelays = link.Outside.NostrRelays[:min(len(link.Outside.NostrRelays), 5)]
	case linksettings.Reality:
		serverID := p.keys.Nodes[server].ID
		listener, err := p.secrets.get(serverID, serverID, realityListenerKey, linksettings.KeySize)
		if err != nil {
			return join.Link{}, err
		}
		key, err := ecdh.X25519().NewPrivateKey(listener.Secret)
		if err != nil {
			return join.Link{}, err
		}
		if e.Settings, err = realityDial(n.Reality, key); err != nil {
			return join.Link{}, err
		}
	}
	fresh := keyfile.NewNodeKeys()
	if p.secrets.requestKey == (netmap.NodePrivateKey{}) {
		p.secrets.requestKey = fresh.Map
	}
	p.secrets.places = append(p.secrets.places, Place{
		Name: name, Node: fresh.ID.String(), Server: id, Transport: e.Transport, Credential: e.Credential, Until: link.Until,
	})
	link.Server, link.Admin = e, p.secrets.requestKey.Public()
	return link, nil
}

// Approve has the machine in the next map as a node, beside its place.
// It returns AddDevice's unreachable nodes.
func (p *Published) Approve(pl *Place, d Device, wireGuard netmap.WireGuardKey, mapKey netmap.NodePublicKey) (NodePublic, []string, error) {
	pub := NodePublic{Map: mapKey, WireGuard: wireGuard}
	var err error
	if pub.ID, err = netmap.ParseNodeID(pl.Node); err != nil {
		return pub, nil, err
	}
	spec, unreachable, err := p.Spec.AddDevice(d)
	if err != nil {
		return pub, nil, &Refusal{Err: err}
	}
	p.Spec, p.keys.Nodes[d.Name] = spec, pub
	pl.Name, pl.Decision, pl.Until = d.Name, Approved, p.secrets.now.Add(LinkLife).Truncate(time.Second)
	return pub, unreachable, nil
}

// Write builds and writes the next map (BuildFile), unless that would cut nodes
// off. It replaces no secrets.
func (p *Published) Write() (version uint64, env []byte, err error) {
	version = max(uint64(max(p.secrets.now.Unix(), 1)), p.Version()+1)
	if env, err = Build(p.Spec, p.keys, version, p.secrets); err != nil {
		return 0, nil, err
	}
	if p.secrets.last != nil {
		if cut := p.secrets.last.cutOff(p.secrets.next, p.keys.order(p.Spec)); len(cut) > 0 {
			return 0, nil, cutOffError(cut)
		}
	}
	p.secrets.published = newPublished(p.Spec, p.keys, version)
	return version, env, p.secrets.write(p.path, p.out, env)
}

func (p *planner) addPlaces() error {
	for _, pl := range p.secrets.places {
		i := slices.IndexFunc(p.ids, func(id netmap.NodeID) bool { return id.String() == pl.Server })
		// A server that left the spec, or lets no node in any more, ends its links.
		if !pl.Until.After(p.secrets.now) || i < 0 || !p.s.Nodes[i].Ingress {
			continue
		}
		// So does an approved machine that connects elsewhere now, or is gone: to the
		// server its place would be one that nobody has asked at.
		if pl.Decision == Approved && !slices.ContainsFunc(p.sections[i].Inbound, func(in netmap.InboundLink) bool {
			return in.Peer.String() == pl.Node && in.Transport == pl.Transport
		}) {
			continue
		}
		node, err := netmap.ParseNodeID(pl.Node)
		if err != nil {
			return err
		}
		p.sections[i].Places = append(p.sections[i].Places, netmap.Place{
			Node: node, Transport: pl.Transport, Credential: pl.Credential, Until: pl.Until, Declined: pl.Decision == Declined,
		})
	}
	return nil
}
