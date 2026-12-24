// Package domain is a thinkpol network as its owner edits it: the Network is
// one small value, an Edit makes the next one or refuses with a reason, and a
// Space is the draft beside the published maps.
//
// The words are those of the space's spec (nodes, endpoints, chains, rules).
package domain

import (
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
)

type NodeID string

type Kind string

const (
	Server Kind = "server"
	Device Kind = "device"
)

type Network struct {
	Nodes  []Node
	Links  []Link
	Chains []Chain
	Rules  []Rule
	Talks  []Pair // devices that may talk to each other
}

type Node struct {
	ID   NodeID // stays when the name changes
	Name string
	Kind Kind
	Icon string
	IPv4 netip.Addr

	// A server's.
	Endpoints  []Endpoint
	Camouflage string // the site its reality endpoints imitate

	// Chain takes a device's traffic to the internet, all but what the rules
	// send elsewhere. Empty: none.
	Chain string
}

type Endpoint struct {
	Transport string
	Addr      netip.Addr // invalid until the owner writes it
	Port      uint16
}

// Pair is two nodes in no order.
type Pair struct{ A, B NodeID }

type Link struct {
	Pair
	Transports []Transport // tried in this order
}

type Transport struct {
	Name string
	Off  bool
}

// Chain is a way out: servers one after another, the last is the exit. The
// servers of one hop stand in for each other, in the order they are used.
type Chain struct {
	Name string
	Hops [][]NodeID
}

// Rule sends a site, and all under it, through a chain for every device.
type Rule struct{ Site, Chain string }

func Between(a, b NodeID) Pair {
	if b < a {
		a, b = b, a
	}
	return Pair{a, b}
}

func ParsePair(s string) Pair {
	a, b, _ := strings.Cut(s, "~")
	return Between(NodeID(a), NodeID(b))
}

func (p Pair) String() string     { return string(p.A) + "~" + string(p.B) }
func (p Pair) has(id NodeID) bool { return p.A == id || p.B == id }

func (p Pair) other(id NodeID) NodeID {
	if p.A == id {
		return p.B
	}
	return p.A
}

// inUse is the transport tried first, or "off".
func (l Link) inUse() string {
	for _, t := range l.Transports {
		if !t.Off {
			return t.Name
		}
	}
	return "off"
}

func (l Link) equal(o Link) bool { return slices.Equal(l.Transports, o.Transports) }

func (c Chain) exit() NodeID { return c.Hops[len(c.Hops)-1][0] }

func (c Chain) has(id NodeID) bool {
	return slices.ContainsFunc(c.Hops, func(hop []NodeID) bool { return slices.Contains(hop, id) })
}

// addresses has the one to use first; an older one may follow it.
func (n Node) addresses() []netip.Addr {
	var all []netip.Addr
	for _, e := range n.Endpoints {
		if !slices.Contains(all, e.Addr) {
			all = append(all, e.Addr)
		}
	}
	return all
}

func (n Node) port() uint16 {
	if len(n.Endpoints) == 0 {
		return 0
	}
	return n.Endpoints[0].Port
}

// setAddresses gives every transport each address, the first address first.
func (n *Node) setAddresses(addrs ...netip.Addr) {
	var all []Endpoint
	for _, addr := range addrs {
		for _, e := range n.Endpoints {
			e.Addr = addr
			if !slices.Contains(all, e) {
				all = append(all, e)
			}
		}
	}
	n.Endpoints = all
}

func (n Network) clone() (c Network) {
	body, err := json.Marshal(n)
	if err == nil {
		err = json.Unmarshal(body, &c)
	}
	if err != nil {
		panic(err) // a field that can't be saved either
	}
	return c
}

func find[T any](all []T, is func(T) bool) *T {
	if i := slices.IndexFunc(all, is); i >= 0 {
		return &all[i]
	}
	return nil
}

// node points into the network, as link and chain do; nil when there is none.
func (n Network) node(id NodeID) *Node {
	return find(n.Nodes, func(o Node) bool { return o.ID == id })
}

func (n Network) link(p Pair) *Link { return find(n.Links, func(l Link) bool { return l.Pair == p }) }

func (n Network) chain(name string) *Chain {
	return find(n.Chains, func(c Chain) bool { return c.Name == name })
}

func (n Network) both(p Pair) bool { return n.node(p.A) != nil && n.node(p.B) != nil }

func (n Network) linked(id NodeID) bool {
	return slices.ContainsFunc(n.Links, func(l Link) bool { return l.has(id) })
}

// exitOf is the server a chain leaves from, empty for no chain.
func (n Network) exitOf(chain string) NodeID {
	if c := n.chain(chain); c != nil {
		return c.exit()
	}
	return ""
}

func (n Network) exitFor(device NodeID) NodeID {
	if d := n.node(device); d != nil {
		return n.exitOf(d.Chain)
	}
	return ""
}

// chainTo is the chain that is only this server, made when it is missing.
func (n *Network) chainTo(server NodeID) string {
	for _, c := range n.Chains {
		if len(c.Hops) == 1 && c.exit() == server {
			return c.Name
		}
	}
	n.Chains = append(n.Chains, Chain{Name: string(server), Hops: [][]NodeID{{server}}})
	return string(server)
}

func (n Network) sitesThrough(server NodeID) []string {
	var sites []string
	for _, r := range n.Rules {
		if n.exitOf(r.Chain) == server {
			sites = append(sites, r.Site)
		}
	}
	return sites
}

func (n *Network) setSites(server NodeID, sites []string) {
	n.Rules = slices.DeleteFunc(n.Rules, func(r Rule) bool {
		return n.exitOf(r.Chain) == server || slices.Contains(sites, r.Site)
	})
	for _, site := range sites {
		n.Rules = append(n.Rules, Rule{Site: site, Chain: n.chainTo(server)})
	}
}

func (n *Network) setExit(device, server NodeID) {
	n.node(device).Chain = ""
	if server != "" {
		n.node(device).Chain = n.chainTo(server)
	}
}

// dropUnusedChains keeps two networks that do the same equal.
func (n *Network) dropUnusedChains() {
	n.Chains = slices.DeleteFunc(n.Chains, func(c Chain) bool {
		return !slices.ContainsFunc(n.Nodes, func(o Node) bool { return o.Chain == c.Name }) &&
			!slices.ContainsFunc(n.Rules, func(r Rule) bool { return r.Chain == c.Name })
	})
}

// remove takes the node out with everything that needs it.
func (n *Network) remove(id NodeID) {
	n.Nodes = slices.DeleteFunc(n.Nodes, func(o Node) bool { return o.ID == id })
	n.Links = slices.DeleteFunc(n.Links, func(l Link) bool { return l.has(id) })
	n.Talks = slices.DeleteFunc(n.Talks, func(p Pair) bool { return p.has(id) })
	n.Chains = slices.DeleteFunc(n.Chains, func(c Chain) bool { return c.has(id) })
	n.Rules = slices.DeleteFunc(n.Rules, func(r Rule) bool { return n.chain(r.Chain) == nil })
	for i, o := range n.Nodes {
		if n.chain(o.Chain) == nil {
			n.Nodes[i].Chain = ""
		}
	}
}

// copyNode brings a node over from another network with what it had there, as
// far as the other ends are here.
func (n *Network) copyNode(from Network, id NodeID) {
	from = from.clone()
	node := *from.node(id)
	node.Chain = ""
	n.Nodes = append(n.Nodes, node)
	for _, l := range from.Links {
		if l.has(id) && n.both(l.Pair) && n.link(l.Pair) == nil {
			n.Links = append(n.Links, l)
		}
	}
	for _, p := range from.Talks {
		if p.has(id) && n.both(p) && !slices.Contains(n.Talks, p) {
			n.Talks = append(n.Talks, p)
		}
	}
	for _, o := range from.Nodes {
		exit := from.exitOf(o.Chain)
		if (o.ID == id || exit == id) && exit != "" && n.node(exit) != nil && n.node(o.ID) != nil && n.exitFor(o.ID) == "" {
			n.setExit(o.ID, exit)
		}
	}
	if sites := from.sitesThrough(id); len(sites) > 0 {
		n.setSites(id, sites)
	}
}

// ends are in the order shown: a device before its server.
func (n Network) ends(p Pair) (first, second NodeID) {
	a, b := n.node(p.A), n.node(p.B)
	if a != nil && b != nil && a.Kind > b.Kind {
		return p.B, p.A
	}
	return p.A, p.B
}
