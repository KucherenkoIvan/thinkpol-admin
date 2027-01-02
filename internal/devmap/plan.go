package devmap

import (
	"crypto/ecdh"
	"crypto/sha256"
	"errors"
	"fmt"
	"math"
	"net/netip"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/KucherenkoIvan/thinkpol-vpn/linksettings"
	"github.com/KucherenkoIvan/thinkpol-vpn/lists"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
	transportv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/transport/v1"
)

// secretSize is the length of the link secret Plan makes: udp's is the shared
// secret, reality's the short id (credential and verifier).
var transports = map[string]struct {
	secretSize   int
	checkDial    func(endpoint string, credential, settings []byte) error
	checkInbound func(verifier, settings []byte) error
}{
	linksettings.UDP: {linksettings.MinSecretSize, linksettings.CheckUDPDial, linksettings.CheckUDPInbound},
	linksettings.Reality: {linksettings.ShortIDSize, func(endpoint string, credential, settings []byte) error {
		_, err := linksettings.ParseRealityDial(endpoint, credential, settings)
		return err
	}, linksettings.CheckRealityInbound},
	linksettings.P2P: {linksettings.MinSecretSize, func(endpoint string, credential, settings []byte) error {
		_, err := linksettings.ParseP2PDial(endpoint, credential, settings)
		return err
	}, linksettings.CheckUDPInbound},
}

// secretSize of a transport not known here is udp's.
func secretSize(transport string) int {
	if t, ok := transports[transport]; ok {
		return t.secretSize
	}
	return linksettings.MinSecretSize
}

// Link is a pair of neighbours on paths: From dials To.
type Link struct{ From, To int }

// Links derives who dials whom from a spec's paths: the node without endpoints
// dials the one with; when both have them, the one declared first. With none, only a
// p2p link can link them: the one without ingress dials the one with it, and of two
// alike a member's node one that runs closed off, else the one declared first the other.
func Links(s *Spec) ([]Link, error) {
	var links []Link
	var errs []error
	linked := map[[2]int]bool{}
	for _, p := range s.Paths {
		for k := 1; k < len(p.Nodes); k++ {
			x, y := p.Nodes[k-1], p.Nodes[k]
			if linked[[2]int{x, y}] || linked[[2]int{y, x}] {
				continue
			}
			linked[[2]int{x, y}] = true
			xe, ye := len(s.Nodes[x].Endpoints) > 0, len(s.Nodes[y].Endpoints) > 0
			switch {
			case ye && (!xe || x < y):
				links = append(links, Link{From: x, To: y})
			case xe:
				links = append(links, Link{From: y, To: x})
			default:
				l := Link{From: min(x, y), To: max(x, y)}
				if from, to := s.Nodes[l.From], s.Nodes[l.To]; from.Ingress && !to.Ingress ||
					from.Ingress == to.Ingress && from.RunsClosedOff() && !to.RunsClosedOff() {
					l = Link{From: l.To, To: l.From}
				}
				links = append(links, l)
				if slices.Contains(s.orderOf(l).all(), linksettings.P2P) {
					continue
				}
				errs = append(errs, &Error{File: s.File, Pos: p.Hops[k], Msg: fmt.Sprintf(
					"neither %s nor %s has endpoints, so only a p2p link can link them: list it in links", s.Nodes[x].Name, s.Nodes[y].Name)})
			}
		}
	}
	return links, errors.Join(errs...)
}

// onlyP2P: a and b, two neighbours, have only a p2p link to each other.
func (s *Spec) onlyP2P(a, b int) bool {
	names := s.orderOf(Link{a, b}).all()
	return len(names) == 1 && names[0] == linksettings.P2P
}

// meet: a and b, two neighbours, find a p2p link without the space: where each is seen by
// STUN, and each other at the Nostr relays, where only one that others have to find listens.
func (s *Spec) meet(a, b int) bool {
	return len(s.STUN) > 0 && len(s.Nostr) > 0 && s.pathTo(a, b) && (!s.Nodes[a].sleeps() || !s.Nodes[b].sleeps())
}

func (s *Spec) needsP2P(p Path) bool {
	for k := 1; k < len(p.Nodes); k++ {
		if s.onlyP2P(p.Nodes[k-1], p.Nodes[k]) {
			return true
		}
	}
	return false
}

// opens: no link of p waits for another path to open.
func (s *Spec) opens(p Path) bool {
	for k := 1; k < len(p.Nodes); k++ {
		if a, b := p.Nodes[k-1], p.Nodes[k]; s.onlyP2P(a, b) && !s.meet(a, b) {
			return false
		}
	}
	return true
}

// checkP2P: a p2p link may never open, so there must be a path without one between
// the ends of each path that needs it, and between its own, which find it by asking each
// other through the space. Where they meet outside it, how sure a link is is the admin's
// to judge: a space may have no server.
func (s *Spec) checkP2P(links []Link) error {
	var errs []error
	without := func(a, b int) bool {
		return slices.ContainsFunc(s.Paths, func(p Path) bool { return p.otherEnd(a) == b && s.opens(p) })
	}
	for _, p := range s.Paths {
		a, b := p.Nodes[0], p.Nodes[len(p.Nodes)-1]
		if len(p.Nodes) > 2 && !s.opens(p) && !without(a, b) {
			errs = append(errs, &Error{File: s.File, Pos: p.Pos, Msg: fmt.Sprintf(
				"paths: %s and %s need another path to each other: this one has a link whose only transport is p2p, which may never open (or stun and nostr on, and ingress at one end of that link)",
				s.Nodes[a].Name, s.Nodes[b].Name)})
		}
	}
	for _, l := range links {
		a, b, o := l.From, l.To, s.orderOf(l)
		if slices.Contains(o.all(), linksettings.P2P) && !without(a, b) {
			errs = append(errs, &Error{File: s.File, Pos: o.Pos, Msg: fmt.Sprintf(
				"links: %s and %s find a p2p link by asking each other: they need a path to each other that works without it, through another transport here or through other nodes, or any path, with stun and nostr on in the space and ingress at one of them",
				s.Nodes[a].Name, s.Nodes[b].Name)})
		}
	}
	return errors.Join(errs...)
}

func (s *Spec) checkSuspended() error {
	var errs []error
	for _, o := range s.Orders {
		if a, b := s.Nodes[o.Between[0]], s.Nodes[o.Between[1]]; o.Suspend != nil && *o.Suspend && a.letsThrough() && b.letsThrough() {
			errs = append(errs, &Error{File: s.File, Pos: o.Pos, Msg: fmt.Sprintf(
				"links: %s and %s can't suspend their link: others get through both", a.Name, b.Name)})
		}
	}
	return errors.Join(errs...)
}

// Plan returns recipients in the spec's node order (see the package doc for the
// rules). Nil secrets are fresh on every call.
func Plan(s *Spec, k Keys, version uint64, secrets *Secrets) (netmap.Contents, Names, error) {
	if secrets == nil {
		secrets = NewSecrets(k.Space, time.Time{}, nil)
	}
	if version == 0 || version > netmap.MaxVersion {
		return netmap.Contents{}, nil, fmt.Errorf("map version %d: must be from 1 to %d", version, uint64(netmap.MaxVersion))
	}
	if len(s.Nodes) == 0 {
		return netmap.Contents{}, nil, &Error{File: s.File, Msg: "no nodes"}
	}
	s = s.of(k.nameOf(secrets.computer)).withNeededPaths()
	p := &planner{s: s, k: k, secrets: secrets}
	// Each phase needs what the one before it built.
	if err := p.resolveNodes(); err != nil {
		return netmap.Contents{}, nil, err
	}
	links, err := Links(s)
	if err != nil {
		return netmap.Contents{}, nil, err
	}
	p.links = links
	if err := errors.Join(s.checkP2P(links), s.checkSuspended()); err != nil {
		return netmap.Contents{}, nil, err
	}
	if err := p.assignAddresses(); err != nil {
		return netmap.Contents{}, nil, err
	}
	if err := p.makeRealityKeys(); err != nil {
		return netmap.Contents{}, nil, err
	}
	if err := p.writeSections(); err != nil {
		return netmap.Contents{}, nil, err
	}
	if err := p.addPeersAndRoutes(); err != nil {
		return netmap.Contents{}, nil, err
	}
	if err := p.addLinkSecrets(); err != nil {
		return netmap.Contents{}, nil, err
	}
	if err := p.addPlaces(); err != nil {
		return netmap.Contents{}, nil, err
	}
	p.addOutside()
	p.limitOverlayMTUs()
	secrets.next = p.shape()
	if err := p.addNamesAndRules(); err != nil {
		return netmap.Contents{}, nil, err
	}

	c := netmap.Contents{SpaceID: k.Space, Version: version, RecoveryKey: k.RecoveryKey, Recovery: k.Recovery, Blobs: p.header}
	for i, n := range s.Nodes {
		if n.tells() {
			var err error
			if p.sections[i].TelemetryKey, err = secrets.app(); err != nil {
				return netmap.Contents{}, nil, err
			}
		}
		if err := checkWithTransports(p.sections[i]); err != nil {
			return netmap.Contents{}, nil, p.fail(n, "%v", err)
		}
		c.Recipients = append(c.Recipients, netmap.Recipient{Key: k.Nodes[n.Name].Map, Section: p.sections[i]})
	}
	return c, p.names, nil
}

type planner struct {
	s       *Spec
	k       Keys
	secrets *Secrets

	ids      []netmap.NodeID
	names    Names
	keys     map[netmap.NodePublicKey]string // the nodes' names, by map key
	links    []Link
	v4, v6   netip.Prefix
	ipv4     []netip.Addr
	ipv6     []netip.Addr
	sections []netmap.Section
	header   []netmap.BlobRef
	// budgets are the overlay MTUs the links leave, by both ends in both orders.
	budgets map[[2]int]int
	// By node index.
	realityKeys map[int]realityKeys
}

// realityKeys are a listener's; previous is nil until the first is replaced.
type realityKeys struct{ current, previous *ecdh.PrivateKey }

func (p *planner) fail(n Node, format string, args ...any) error {
	return &Error{File: p.s.File, Pos: n.Pos, Msg: n.Name + ": " + fmt.Sprintf(format, args...)}
}

// rulesOf are the space's, with a node's own exit in them. What would leave from the node
// itself goes direct.
func (s *Spec) rulesOf(n Node) ([]netmap.Rule, netmap.RulePresets) {
	rules, presets := slices.Clone(s.Rules), s.Presets
	if n.Exit != "" {
		if len(rules) == 0 {
			rules = []netmap.Rule{{Match: netmap.Match{Kind: netmap.MatchDefault}}}
		}
		rules[len(rules)-1].Action = netmap.ToChain(n.Exit)
		presets.Chain = n.Exit
	}
	for i, r := range rules {
		if s.endsAt(r.Action.Chain, n) {
			rules[i].Action = netmap.Action{Kind: netmap.ActionDirect}
		}
	}
	if s.endsAt(presets.Chain, n) {
		presets = netmap.RulePresets{}
	}
	return rules, presets
}

func (s *Spec) endsAt(chain string, n Node) bool {
	return slices.ContainsFunc(s.Chains, func(ch Chain) bool { return ch.Name == chain && s.Nodes[ch.ExitNode].Name == n.Name })
}

// exitsOf are the chains that a node's member may pick from, the usual one first.
func (s *Spec) exitsOf(n Node) []string {
	rules, presets := s.rulesOf(n)
	usual := presets.Chain
	if usual == "" && len(rules) > 0 {
		usual = rules[len(rules)-1].Action.Chain
	}
	if usual == "" {
		return nil
	}
	exits := []string{usual}
	for _, i := range n.Exits {
		if name := s.Chains[i].Name; name != usual {
			exits = append(exits, name)
		}
	}
	return exits
}

// chainsOf are the chains a node with tunnel on gets: those the space's rules and presets use,
// and those the spec allows it.
func (s *Spec) chainsOf(n Node) []Chain {
	var out []Chain
	if !n.Tunnel {
		return nil
	}
	rules, _ := s.rulesOf(n)
	exits := s.exitsOf(n)
	for i, ch := range s.Chains {
		if slices.Contains(exits, ch.Name) || slices.Contains(n.Chains, i) ||
			slices.ContainsFunc(rules, func(r netmap.Rule) bool { return r.Action == netmap.ToChain(ch.Name) }) {
			out = append(out, ch)
		}
	}
	return out
}

// withNeededPaths leaves out paths to the exit nodes of chains that their other end
// doesn't get, so a seized machine gives away no exit node it had no use for. A member's
// machine that is one may be there to talk to.
func (s *Spec) withNeededPaths() *Spec {
	hidden := func(node, peer int) bool {
		return node != s.node(s.computer) && s.Nodes[node].Tunnel && s.Nodes[peer].RunsClosedOff() &&
			slices.ContainsFunc(s.Chains, func(ch Chain) bool { return ch.ExitNode == peer }) && !s.goesOutBy(node, peer)
	}
	out := *s.withPathsToExits()
	out.Paths = slices.DeleteFunc(slices.Clone(out.Paths), func(p Path) bool {
		a, b := p.Nodes[0], p.Nodes[len(p.Nodes)-1]
		return hidden(a, b) || hidden(b, a)
	})
	return out.withPathsToTelemetry()
}

// withPathsToExits adds the ways of each node to the members' machines it goes out through.
// A path that the spec has to one of those says that the two talk.
func (s *Spec) withPathsToExits() *Spec {
	out := s
	for from, n := range s.Nodes {
		for _, ch := range s.chainsOf(n) {
			to := ch.ExitNode
			if to == from || s.Nodes[to].RunsClosedOff() || out.pathTo(from, to) {
				continue
			}
			for _, nodes := range s.pathsTo(from, to) {
				next := *out
				next.Paths = append(slices.Clone(out.Paths), Path{Nodes: nodes, ExitOnly: true})
				if _, err := next.routes(); err == nil {
					out = &next
				}
			}
		}
	}
	return out
}

// goesOutBy: a chain of the node ends at exit.
func (s *Spec) goesOutBy(node, exit int) bool {
	return slices.ContainsFunc(s.chainsOf(s.Nodes[node]), func(ch Chain) bool { return ch.ExitNode == exit })
}

// of has the admin's computer in it.
func (s *Spec) of(computer string) *Spec {
	out := *s
	out.computer = computer
	return &out
}

// tells: it tells the admin app how it is.
func (n Node) tells() bool { return n.Ingress || n.Relay || n.Egress }

// withPathsToTelemetry adds the paths over which the admin's computer hears from the nodes
// that run closed off: thinkpol asks only a peer. They go over links that are there, and
// only as far as no relay sends anything another way for them; a node without such a path
// stays out of reach.
func (s *Spec) withPathsToTelemetry() *Spec {
	computer := s.node(s.computer)
	if computer < 0 {
		return s
	}
	before, err := s.routes()
	if err != nil {
		return s
	}
	out := s
	add := func(nodes ...int) {
		p := Path{Nodes: nodes}
		next := *out
		next.Paths = append(slices.Clone(out.Paths), p)
		if routes, err := next.routes(); err == nil && s.opens(p) && before.stayIn(routes) {
			out = &next
		}
	}
	for to, n := range s.Nodes {
		if to == computer || !n.RunsClosedOff() || !n.tells() || s.pathTo(computer, to) {
			continue
		}
		if s.linked(computer, to) {
			add(computer, to)
		}
		if out.pathTo(computer, to) {
			continue
		}
		for via := range s.Nodes {
			if via == to || !s.linked(computer, via) {
				continue
			}
			for _, way := range s.ways(via, to) {
				if !slices.Contains(way, computer) {
					add(append([]int{computer, via}, way...)...)
				}
			}
		}
	}
	return out
}

// stayIn: now has each route as it was.
func (f forwarding) stayIn(now forwarding) bool {
	return !slices.ContainsFunc(f, func(r route) bool {
		return !slices.Equal(r.next, now[now.find(r.at, r.dest)].next)
	})
}

func (p *planner) resolveNodes() error {
	s := p.s
	p.ids = make([]netmap.NodeID, len(s.Nodes))
	p.names = Names{}
	p.keys = map[netmap.NodePublicKey]string{}
	for i, n := range s.Nodes {
		pub, ok := p.k.Nodes[n.Name]
		if !ok {
			return p.fail(n, "no public keys")
		}
		if other, taken := p.keys[pub.Map]; taken {
			return p.fail(n, "has the same keys as %s", other)
		}
		if other, taken := p.names[pub.ID]; taken {
			return p.fail(n, "has the same node id as %s", other)
		}
		p.ids[i] = pub.ID
		p.names[pub.ID], p.keys[pub.Map] = n.Name, n.Name
	}
	return nil
}

func (p *planner) assignAddresses() error {
	s := p.s
	p.v4, p.v6 = s.IPv4Network, s.IPv6Network
	if !p.v4.IsValid() {
		p.v4 = IPv4Network(p.k.Space)
	}
	if !p.v6.IsValid() {
		p.v6 = p.k.IPv6Network
	}
	last := make([]nodeShape, len(s.Nodes))
	if p.secrets.last != nil {
		for i, id := range p.ids {
			last[i] = p.secrets.last.Nodes[id.String()]
		}
	}
	var err error
	if p.ipv4, err = assign(s, p.v4, func(n Node) netip.Addr { return n.IPv4 }, func(i int) netip.Addr { return last[i].IPv4 }); err != nil {
		return err
	}
	if p.ipv6, err = assign(s, p.v6, func(n Node) netip.Addr { return n.IPv6 }, func(i int) netip.Addr { return last[i].IPv6 }); err != nil {
		return err
	}
	return nil
}

func (p *planner) writeSections() error {
	s := p.s
	p.sections = make([]netmap.Section, len(s.Nodes))
	defaults := s.NodeDefaults()
	for i, n := range s.Nodes {
		node := netmap.NodeSettings{
			ID: p.ids[i], Switches: n.Switches, IPv4: p.ipv4[i], IPv6: p.ipv6[i], IPv4Network: p.v4, IPv6Network: p.v6,
			Defaults: defaults[i],
		}
		for _, l := range n.Listeners {
			nl := netmap.Listener{Transport: l.Transport, Address: l.AddrPort, Settings: []byte(l.Settings)}
			if l.Transport == linksettings.Reality {
				keys := p.realityKeys[i]
				pb := &transportv1.RealityListenSettings{
					PrivateKey: keys.current.Bytes(), Target: n.Reality.Target.String(), ServerNames: n.Reality.ServerNames,
				}
				if keys.previous != nil {
					pb.PreviousPrivateKey = keys.previous.Bytes()
				}
				var err error
				if nl.Settings, err = proto.Marshal(pb); err != nil {
					return err
				}
			}
			node.Listeners = append(node.Listeners, nl)
		}
		p.sections[i].Node = node
		for _, l := range n.Lists {
			p.sections[i].Blobs = append(p.sections[i].Blobs, s.Lists[l].Ref)
		}
	}
	if len(s.Lists) > 0 && !slices.ContainsFunc(s.Nodes, Node.RunsClosedOff) {
		return &Error{File: s.File, Pos: s.Lists[0].Pos, Msg: "lists: only a node that runs closed off, so with LAN and tunnel off, hands them on, and the space has none"}
	}
	var total uint64
	for _, l := range s.Lists {
		if l.Ref.Size == 0 {
			return &Error{File: s.File, Pos: l.Pos, Msg: "list " + l.Name + ": not read (ReadLists)"}
		}
		if total += l.Ref.Size; total > netmap.ServerMaxHeldSize {
			return &Error{File: s.File, Pos: l.Pos, Msg: fmt.Sprintf("list %s: the lists together pass %d bytes, what a node that runs closed off holds", l.Name, netmap.ServerMaxHeldSize)}
		}
		ref := l.Ref
		ref.Name = "" // the header lists blobs unnamed
		p.header = append(p.header, ref)
	}
	return nil
}

func (p *planner) makeRealityKeys() error {
	p.realityKeys = map[int]realityKeys{}
	for i, n := range p.s.Nodes {
		if n.Reality == nil {
			continue
		}
		b, err := p.secrets.get(p.ids[i], p.ids[i], realityListenerKey, linksettings.KeySize)
		if err != nil {
			return err
		}
		var keys realityKeys
		if keys.current, err = ecdh.X25519().NewPrivateKey(b.Secret); err != nil {
			return p.fail(n, "reality key: %v", err)
		}
		if b.Previous != nil {
			if keys.previous, err = ecdh.X25519().NewPrivateKey(b.Previous); err != nil {
				return p.fail(n, "previous reality key: %v", err)
			}
		}
		p.realityKeys[i] = keys
	}
	return nil
}

func (p *planner) endpointSettings(to int, e Address, key *ecdh.PrivateKey) ([]byte, error) {
	switch e.Transport {
	case linksettings.P2P:
		return linksettings.P2PSettings(p.ipv4[to]), nil
	case linksettings.Reality:
	default:
		return []byte(e.Settings), nil
	}
	if key == nil { // only in a file changed by hand
		return nil, p.fail(p.s.Nodes[to], "%s holds no previous reality key for it, but previous secrets of its links", SecretsFile)
	}
	return realityDial(p.s.Nodes[to].Reality, key)
}

func realityDial(r *Reality, key *ecdh.PrivateKey) ([]byte, error) {
	return proto.Marshal(&transportv1.RealityDialSettings{
		ServerName:  r.ServerNames[0],
		PublicKey:   key.PublicKey().Bytes(),
		Fingerprint: linksettings.FingerprintChrome,
	})
}

// hearEachOther: of two that talk, each hears the other's broadcasts. A phone's links would
// never rest.
func (s *Spec) hearEachOther(a, b int) bool {
	return s.Broadcasts && !slices.ContainsFunc([]Node{s.Nodes[a], s.Nodes[b]}, func(n Node) bool { return !n.LAN || n.IsPhone() })
}

func (p *planner) addPeersAndRoutes() error {
	s := p.s
	// A path's ends are peers, each with its neighbour on the path as a first
	// hop; every node in between routes to both ends through its neighbours.
	addPeer := func(at, peer, firstHop int, fastest, follow, exitOnly bool) {
		sec := &p.sections[at]
		j := slices.IndexFunc(sec.Peers, func(pp netmap.Peer) bool { return pp.ID == p.ids[peer] })
		if j < 0 {
			sec.Peers = append(sec.Peers, netmap.Peer{
				ID:           p.ids[peer],
				WireGuardKey: p.k.Nodes[s.Nodes[peer].Name].WireGuard,
				Addresses:    []netip.Addr{p.ipv4[peer], p.ipv6[peer]},
				Sleeps:       s.Nodes[peer].sleeps(),
				ExitOnly:     exitOnly && s.goesOutBy(peer, at),
				Hears:        !exitOnly && s.hearEachOther(at, peer),
			})
			j = len(sec.Peers) - 1
		}
		if hop := (netmap.Path{FirstHop: p.ids[firstHop]}); !slices.Contains(sec.Peers[j].Paths, hop) {
			sec.Peers[j].Paths = append(sec.Peers[j].Paths, hop)
		}
		sec.Peers[j].Fastest = sec.Peers[j].Fastest || fastest
		sec.Peers[j].Follow = sec.Peers[j].Follow || follow
	}
	for _, path := range s.Paths {
		a, b := path.Nodes[0], path.Nodes[len(path.Nodes)-1]
		addPeer(a, b, path.Nodes[1], path.Fastest, false, path.ExitOnly)
		addPeer(b, a, path.Nodes[len(path.Nodes)-2], false, path.Fastest, path.ExitOnly)
	}
	routes, err := s.routes()
	if err != nil {
		return err
	}
	for _, r := range routes {
		route := netmap.Route{Destination: p.ids[r.dest], Follow: r.follow}
		for _, h := range r.next {
			route.NextHops = append(route.NextHops, p.ids[h])
		}
		p.sections[r.at].Routes = append(p.sections[r.at].Routes, route)
	}
	return nil
}

// linkMTU is the smaller link_mtu of the two ends that set one, 0 if neither
// does.
func linkMTU(a, b Node) uint32 {
	m := max(a.LinkMTU, b.LinkMTU)
	if a.LinkMTU > 0 && b.LinkMTU > 0 {
		m = min(a.LinkMTU, b.LinkMTU)
	}
	return uint32(m) //nolint:gosec // 0, or linksettings.MinLinkMTU to 65535 (checker.linkMTU)
}

// addLinkSecrets gives both ends the same bytes: udp's shared secret and
// reality's short id are both credential and verifier.
func (p *planner) addLinkSecrets() error {
	s := p.s
	p.budgets = map[[2]int]int{}
	for _, l := range p.links {
		from, to := s.Nodes[l.From], s.Nodes[l.To]
		mtu := linkMTU(from, to)
		budget := math.MaxInt
		made := map[string]secret{}
		order := s.orderOf(l)
		link := netmap.Link{Peer: p.ids[l.To], Suspend: order.Suspend}
		for _, e := range s.endpointsOf(l) {
			budget = min(budget, linksettings.OverlayMTU(e.Transport, int(mtu)))
			sec, ok := made[e.Transport]
			if !ok {
				var err error
				if sec, err = p.secrets.get(p.ids[l.From], p.ids[l.To], e.Transport, secretSize(e.Transport)); err != nil {
					return err
				}
				made[e.Transport] = sec
				in := netmap.InboundLink{Peer: p.ids[l.From], WithoutIngress: netmap.WithoutIngress(from.Switches, to.Switches, e.Transport), Transport: e.Transport, Credential: sec.Secret, LinkMTU: mtu}
				if sec.Previous != nil {
					in.Previous = &netmap.PreviousCredential{Credential: sec.Previous, Until: p.secrets.previousUntil()}
				}
				p.sections[l.To].Inbound = append(p.sections[l.To].Inbound, in)
			}
			keys := p.realityKeys[l.To]
			settings, err := p.endpointSettings(l.To, e, keys.current)
			if err != nil {
				return err
			}
			ep := netmap.Endpoint{Transport: e.Transport, Address: e.AddrPort, Credential: sec.Secret, Settings: settings, LinkMTU: mtu, FallbackOnly: slices.Contains(order.Fallback, e.Transport), ByEgressInterface: slices.Contains(order.ByEgressInterface, e.Transport)}
			if sec.Previous != nil {
				if settings, err = p.endpointSettings(l.To, e, keys.previous); err != nil {
					return err
				}
				ep.Previous = &netmap.PreviousCredential{Credential: sec.Previous, Settings: settings, Until: p.secrets.previousUntil()}
			}
			link.Endpoints = append(link.Endpoints, ep)
		}
		p.sections[l.From].Links = append(p.sections[l.From].Links, link)
		p.budgets[[2]int{l.From, l.To}], p.budgets[[2]int{l.To, l.From}] = budget, budget
	}
	return nil
}

// limitOverlayMTUs gives both ends of a path what the links between relays, or to a node
// that runs closed off, carry beyond their own: a relay drops what is too long for its
// next link without a word back. The link of a member's node at the other end is left
// out: TCP fits both ends' own MTUs.
func (p *planner) limitOverlayMTUs() {
	for _, path := range p.s.Paths {
		back := slices.Clone(path.Nodes)
		slices.Reverse(back)
		for _, hops := range [][]int{path.Nodes, back} {
			node := &p.sections[hops[0]].Node
			for h := 1; h < len(hops)-1; h++ {
				if h+1 == len(hops)-1 && !p.s.Nodes[hops[h+1]].RunsClosedOff() {
					continue
				}
				budget := uint32(p.budgets[[2]int{hops[h], hops[h+1]}]) //nolint:gosec // a link's MTU, checked above linksettings.MinLinkMTU
				if node.MaxOverlayMTU == 0 || budget < node.MaxOverlayMTU {
					node.MaxOverlayMTU = budget
				}
			}
		}
	}
}

// addNamesAndRules gives names to the nodes with LAN or tunnel on, and rules, chains
// and presets to those with tunnel on.
func (p *planner) addNamesAndRules() error {
	s := p.s
	for i, n := range s.Nodes {
		sec := &p.sections[i]
		if s.SpaceName != "" && n.LANOrTunnel() {
			sec.SpaceName, sec.Node.Name = s.SpaceName, n.Name
			for j := range sec.Peers {
				sec.Peers[j].Name = p.names[sec.Peers[j].ID]
			}
		}
		if !n.Tunnel {
			continue
		}
		for _, r := range s.Rules {
			if r.Match.NamesAList() && !slices.ContainsFunc(n.Lists, func(l int) bool { return s.Lists[l].Name == r.Match.Value }) {
				return p.fail(n, "rule %s needs the list: add it to the node's lists", r)
			}
		}
		if l := presetsNeed(s, n); l != "" {
			return p.fail(n, "the presets' domestic list %s: add it to the node's lists", l)
		}
		sec.Rules, sec.Presets = s.rulesOf(n)
		if s.alone(i) { // what goes through the space stays inside
			sec.Presets = netmap.RulePresets{}
			for j, r := range sec.Rules {
				if r.Action.Kind == netmap.ActionChain {
					sec.Rules[j].Action = netmap.Action{Kind: netmap.ActionBlock}
				}
			}
			continue
		}
		sec.Presets.Exits = s.exitsOf(n)
		for _, ch := range s.chainsOf(n) {
			if !slices.ContainsFunc(sec.Peers, func(pp netmap.Peer) bool { return pp.ID == p.ids[ch.ExitNode] }) {
				return p.fail(n, "no path to %s, the exit node of chain %s", s.Nodes[ch.ExitNode].Name, ch.Name)
			}
			sec.Chains = append(sec.Chains, netmap.Chain{Name: ch.Name, ExitNode: p.ids[ch.ExitNode]})
		}
	}
	return nil
}

// forwarding is the relays' routes in order of first use: at node at, to dest,
// through next (in priority order); from is the path that introduced each hop.
type forwarding []route

type route struct {
	at, dest int
	next     []int
	follow   bool // netmap.Route.Follow
	from     []Path
}

// routes refuses paths that can't work side by side.
func (s *Spec) routes() (forwarding, error) {
	routes := forwarding{}
	for _, path := range s.Paths {
		a, b := path.Nodes[0], path.Nodes[len(path.Nodes)-1]
		for h := 1; h < len(path.Nodes)-1; h++ {
			routes.add(path.Nodes[h], b, path.Nodes[h+1], path, false)
			routes.add(path.Nodes[h], a, path.Nodes[h-1], path, path.Fastest && h == 2) // its next hop is an entry node
		}
	}
	if err := routes.checkLoops(s); err != nil {
		return nil, err
	}
	return routes, routes.checkSources(s)
}

func (f forwarding) find(at, dest int) int {
	return slices.IndexFunc(f, func(r route) bool { return r.at == at && r.dest == dest })
}

func (f *forwarding) add(at, dest, next int, from Path, follow bool) {
	j := f.find(at, dest)
	if j < 0 {
		*f = append(*f, route{at: at, dest: dest})
		j = len(*f) - 1
	}
	r := &(*f)[j]
	r.follow = r.follow || follow
	if !slices.Contains(r.next, next) {
		r.next = append(r.next, next)
		r.from = append(r.from, from)
	}
}

// checkLoops: with failover a relay may use any of its next hops, so the
// next-hop graph toward each destination must have no cycle. Two paths that
// cross the same relays in opposite directions make one.
func (f forwarding) checkLoops(s *Spec) error {
	type edge struct{ at, dest int }
	hops := map[edge]int{}
	for i, r := range f {
		hops[edge{r.at, r.dest}] = i
	}
	var errs []error
	for _, dest := range uniqueDests(f) {
		state := map[int]int{} // 0 unvisited, 1 on the stack, 2 done
		var stack []int
		var visit func(at int) []int
		visit = func(at int) []int {
			state[at] = 1
			stack = append(stack, at)
			r := f[hops[edge{at, dest}]]
			for _, n := range r.next {
				if n == dest {
					continue
				}
				switch state[n] {
				case 1:
					return append(slices.Clone(stack[slices.Index(stack, n):]), n)
				case 0:
					if cycle := visit(n); cycle != nil {
						return cycle
					}
				}
			}
			stack = stack[:len(stack)-1]
			state[at] = 2
			return nil
		}
		for _, r := range f {
			if r.dest != dest || state[r.at] != 0 {
				continue
			}
			stack = stack[:0]
			cycle := visit(r.at)
			if cycle == nil {
				continue
			}
			var names, lines []string
			last := Pos{}
			for i, at := range cycle {
				names = append(names, s.Nodes[at].Name)
				if i == len(cycle)-1 {
					break
				}
				hop := f[hops[edge{at, dest}]]
				p := hop.from[slices.Index(hop.next, cycle[i+1])].Pos
				if line := strconv.Itoa(p.Line); !slices.Contains(lines, line) {
					lines = append(lines, line)
				}
				if p.Line > last.Line {
					last = p
				}
			}
			errs = append(errs, &Error{File: s.File, Pos: last, Msg: fmt.Sprintf(
				"the paths on lines %s make a forwarding loop toward %s: %s",
				strings.Join(lines, " and "), s.Nodes[dest].Name, strings.Join(names, " → "))})
			break
		}
	}
	return errors.Join(errs...)
}

// checkSources: a relay drops a relayed packet whose source it doesn't know
// (path.Node's forward), so every relay that a path's packets can reach,
// through any next hops, must have a route to the end they come from. A link to
// it isn't enough: the relay knows of one only once it has connected.
func (f forwarding) checkSources(s *Spec) error {
	for _, path := range s.Paths {
		back := slices.Clone(path.Nodes)
		slices.Reverse(back)
		for _, nodes := range [][]int{path.Nodes, back} {
			src, dest := nodes[0], nodes[len(nodes)-1]
			reached := slices.Clone(nodes[1 : len(nodes)-1])
			for i := 0; i < len(reached); i++ {
				r := f[f.find(reached[i], dest)]
				for k, next := range r.next {
					// The first relay never sends a packet back to its source.
					if next == dest || i == 0 && next == src || slices.Contains(reached, next) {
						continue
					}
					if f.find(next, src) < 0 {
						return cutOff(s, path, r.from[k], r.at, next, src, dest)
					}
					reached = append(reached, next)
				}
			}
		}
	}
	return nil
}

func cutOff(s *Spec, a, b Path, at, next, src, dest int) error {
	if a.Pos.Line > b.Pos.Line {
		a, b = b, a
	}
	names := func(nodes ...int) string {
		var out []string
		for _, n := range nodes {
			out = append(out, s.Nodes[n].Name)
		}
		return strings.Join(out, " → ")
	}
	return &Error{File: s.File, Pos: b.Pos, Msg: fmt.Sprintf(
		"the paths on lines %d and %d can't work side by side (%s; %s): %s sends everything for %s to one next node at a time, and %s drops what comes from %s; give both paths the same list of nodes between the node they share and %[6]s",
		a.Pos.Line, b.Pos.Line, names(a.Nodes...), names(b.Nodes...), names(at), names(dest), names(next), names(src))}
}

func uniqueDests(f forwarding) []int {
	var dests []int
	for _, r := range f {
		if !slices.Contains(dests, r.dest) {
			dests = append(dests, r.dest)
		}
	}
	return dests
}

// assign gives a node the address the spec fixes, else the one it had in the last
// map, else the lowest free one.
func assign(s *Spec, network netip.Prefix, fixed func(Node) netip.Addr, last func(i int) netip.Addr) ([]netip.Addr, error) {
	taken := map[netip.Addr]bool{network.Addr(): true}
	for _, n := range s.Nodes {
		if a := fixed(n); a.IsValid() {
			taken[a] = true
		}
	}
	out := make([]netip.Addr, len(s.Nodes))
	for i, n := range s.Nodes {
		if out[i] = fixed(n); out[i].IsValid() {
			continue
		}
		if a := last(i); network.Contains(a) && !taken[a] {
			out[i], taken[a] = a, true
		}
	}
	next := network.Addr()
	for i, n := range s.Nodes {
		if out[i].IsValid() {
			continue
		}
		for taken[next] {
			next = next.Next()
		}
		if !network.Contains(next.Next()) { // the last one is IPv4's broadcast address
			return nil, &Error{File: s.File, Pos: n.Pos, Msg: fmt.Sprintf("%s: no address left in %v: name a bigger network that contains it as the space's ipv4, such as %v", n.Name, network, netmap.CGNAT)}
		}
		out[i] = next
		taken[next] = true
	}
	return out, nil
}

// checkWithTransports checks what Plan made the way a node's engine will, but for
// transports not known here.
func checkWithTransports(sec netmap.Section) error {
	for _, l := range sec.Links {
		for _, e := range l.Endpoints {
			t, ok := transports[e.Transport]
			if !ok {
				continue
			}
			check := t.checkDial
			if err := check(netmap.AddrPortString(e.Address), e.Credential, e.Settings); err != nil {
				return err
			}
			if p := e.Previous; p != nil {
				if err := check(netmap.AddrPortString(e.Address), p.Credential, p.Settings); err != nil {
					return err
				}
			}
		}
	}
	for _, in := range sec.Inbound {
		if t, ok := transports[in.Transport]; ok {
			if err := t.checkInbound(in.Credential, in.Settings); err != nil {
				return err
			}
		}
	}
	for _, pl := range sec.Places {
		if err := transports[pl.Transport].checkInbound(pl.Credential, pl.Settings); err != nil {
			return err
		}
	}
	return nil
}

// NextVersion is the current Unix time, or one past previous if that is as high,
// so nodes always take the new map. Another space's previous doesn't count.
func NextVersion(now time.Time, previous []byte, trust netmap.Trust) uint64 {
	v := uint64(max(now.Unix(), 1))
	if m, err := netmap.Verify(previous, trust); err == nil && m.Header().Version >= v {
		v = m.Header().Version + 1
	}
	return v
}

func Build(s *Spec, k Keys, version uint64, secrets *Secrets) ([]byte, error) {
	c, _, err := Plan(s, k, version, secrets)
	if err != nil {
		return nil, err
	}
	env, err := netmap.Build(k.Signing, c)
	if errors.Is(err, netmap.ErrInvalidContents) {
		// Plan checks what a spec can get wrong; this is the builder's
		// policy catching something it missed.
		return nil, fmt.Errorf("%s: %w (recipients are the nodes in spec order)", s.File, err)
	}
	return env, err
}

// ReadLists reads the spec's list files and sets their references.
func ReadLists(s *Spec, read func(path string) ([]byte, error)) error {
	var errs []error
	fail := func(l List, format string, args ...any) {
		errs = append(errs, &Error{File: s.File, Pos: l.Pos, Msg: "list " + l.Name + ": " + fmt.Sprintf(format, args...)})
	}
	bySum := map[[32]byte]string{}
	var total int
	for i, l := range s.Lists {
		path := l.File
		if !filepath.IsAbs(path) {
			path = filepath.Join(filepath.Dir(s.File), path)
		}
		data, err := read(path)
		if err != nil {
			fail(l, "%v", err)
			continue
		}
		if len(data) > netmap.MaxBlobSize {
			fail(l, "%s is %d bytes, more than a node holds (%d)", path, len(data), netmap.MaxBlobSize)
			continue
		}
		// The header lists every list, and nodes that run closed off hold all of them.
		if total += len(data); total > netmap.ServerMaxHeldSize {
			fail(l, "the lists together pass %d bytes, what a node that runs closed off holds", netmap.ServerMaxHeldSize)
			continue
		}
		if _, err := lists.Decode(data); err != nil {
			fail(l, "%s is not a GeoIP list blob (`tpol-admin lists build` writes them): %v", path, err)
			continue
		}
		ref := netmap.BlobRef{Kind: netmap.BlobGeoIP, SHA256: sha256.Sum256(data), Size: uint64(len(data)), Name: l.Name}
		if other, dup := bySum[ref.SHA256]; dup {
			fail(l, "same content as list %s", other)
			continue
		}
		bySum[ref.SHA256] = l.Name
		s.Lists[i].Ref = ref
	}
	return errors.Join(errs...)
}
