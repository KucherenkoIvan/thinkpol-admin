// Package domain is a thinkpol space as its admin edits it: the Network is
// one small value, an Edit makes the next one or refuses with a reason, and a
// Space is the draft beside the published maps.
//
// The words are those of the space's spec (nodes, endpoints, rules).
package domain

import (
	"cmp"
	"encoding/json"
	"net/netip"
	"slices"
	"strings"
	"time"
)

type NodeID string

type Network struct {
	Nodes []Node
	Links []Link
	Rules []Rule
	Talks []Pair // devices that may talk to each other
	// Default is the exit node of a device that has none of its own.
	Default NodeID
	// Defaults are the space's, and of each node. The two have all options that there are,
	// or none in a network that was kept without them.
	Defaults []Default
	// Source is the spec that says all this, but for the nodes that aren't in the
	// space yet. Empty after an edit, until it is written.
	Source string
}

type Node struct {
	ID   NodeID // stays when the name changes
	Name string
	Icon string
	IPv4 netip.Addr
	// ClosedOff is as the map builder takes it from the switches: the page shows such a
	// node as a server, and any other as a device.
	ClosedOff bool

	Endpoints  []Endpoint
	Camouflage string         // the site its reality endpoints imitate
	Target     netip.AddrPort // where that site is
	Switches
	// OwnListen: where it listens is written apart from its endpoints.
	OwnListen bool

	// ExitNode is the server a device's traffic leaves from, all but what the rules
	// send elsewhere. Empty: it stays outside the space.
	ExitNode NodeID `json:"Exit"` // as it is stored
	// Invite is by what a new device joins; nil once it is in the space.
	Invite *Invite
	// Bare is a machine that has to be set up over SSH first.
	Bare bool
	// Defaults are the options that it can have, none before it is in the space.
	Defaults []Default
}

// Tells: it tells this app how it is, and other nodes come in, go on or go out by it.
func (n Node) Tells() bool { return n.Ingress || n.Relay || n.Egress }

// Serves: it is a server, which is there always. A member's machine may tell as well, and is
// off when its owner turns it off.
func (n Node) Serves() bool { return n.ClosedOff && n.Tells() }

// InSpace is not so for a node that only the canvas has yet.
func (n Node) InSpace() bool { return n.Invite == nil && !n.Bare }

// Invite is a link for one machine; empty until the device is linked to a server.
type Invite struct {
	Name    string // the device's when the link was made
	Place   NodeID // the id that the device will have
	URL     string
	Expires time.Time
	Over    bool // declined, or too late
}

type Endpoint struct {
	Transport string
	Addr      netip.Addr
	Port      uint16
}

// Pair is two nodes in no order.
type Pair struct{ A, B NodeID }

type Link struct {
	Pair
	Transports []Transport // tried in this order
	Suspend    string      // "true" or "false", or empty: as the nodes say
}

type Transport struct {
	Name string
	Off  bool // these come last
}

// Rule sends a site, and all under it, through a server for every device, or directly
// with none. What the spec sends through a server in another way is a site too, e.g.
// cidr:192.0.2.0/24: it can go, but isn't added here.
type Rule struct {
	Site   string
	Server NodeID
}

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
func (p Pair) Has(id NodeID) bool { return p.A == id || p.B == id }

func (p Pair) Other(id NodeID) NodeID {
	if p.A == id {
		return p.B
	}
	return p.A
}

// First is the transport tried first.
func (l Link) First() string {
	if len(l.Transports) == 0 {
		return ""
	}
	return l.Transports[0].Name
}

func (l Link) Equal(o Link) bool {
	return slices.Equal(l.Transports, o.Transports) && l.Suspend == o.Suspend
}

// MaySuspend is not so between two that others get through.
func (n Network) MaySuspend(p Pair) bool {
	return slices.ContainsFunc([]NodeID{p.A, p.B}, func(id NodeID) bool {
		o := n.Node(id)
		return o != nil && !o.ClosedOff && !o.Ingress && !o.Relay && !o.Egress
	})
}

// Addresses has the one used first, and those of its family beside it.
func (n Node) Addresses() []netip.Addr {
	var all []netip.Addr
	for _, e := range n.Endpoints {
		if e.Addr.Is4() == n.Endpoints[0].Addr.Is4() && !slices.Contains(all, e.Addr) {
			all = append(all, e.Addr)
		}
	}
	return all
}

func (n Node) Port() uint16 {
	if len(n.Endpoints) == 0 {
		return 0
	}
	return n.Endpoints[0].Port
}

// moveEndpoints leaves out what is there already then.
func (n *Node) moveEndpoints(move func(*Endpoint)) {
	var all []Endpoint
	for _, e := range n.Endpoints {
		if move(&e); !slices.Contains(all, e) {
			all = append(all, e)
		}
	}
	n.Endpoints = all
}

// Clone shares nothing with n.
func (n Network) Clone() (c Network) {
	body, err := json.Marshal(n)
	if err == nil {
		err = json.Unmarshal(body, &c)
	}
	if err != nil {
		panic(err) // a field that can't be saved either
	}
	return c
}

// Joined is the network without the nodes that aren't in the space yet.
func (n Network) Joined() Network {
	waiting := func(id NodeID) bool { o := n.Node(id); return o != nil && !o.InSpace() }
	c := n.Clone()
	c.Links = slices.DeleteFunc(c.Links, func(l Link) bool { return waiting(l.A) || waiting(l.B) })
	c.Nodes = slices.DeleteFunc(c.Nodes, func(o Node) bool { return !o.InSpace() })
	return c
}

func find[T any](all []T, is func(T) bool) *T {
	if i := slices.IndexFunc(all, is); i >= 0 {
		return &all[i]
	}
	return nil
}

// Node points into the network, as Link does; nil when there is none.
func (n Network) Node(id NodeID) *Node {
	return find(n.Nodes, func(o Node) bool { return o.ID == id })
}

func (n Network) Link(p Pair) *Link { return find(n.Links, func(l Link) bool { return l.Pair == p }) }

func (n Network) both(p Pair) bool { return n.Node(p.A) != nil && n.Node(p.B) != nil }

func (n Network) Linked(id NodeID) bool {
	return slices.ContainsFunc(n.Links, func(l Link) bool { return l.Has(id) })
}

func (n Network) ExitNodeFor(device NodeID) NodeID {
	if d := n.Node(device); d != nil {
		return d.ExitNode
	}
	return ""
}

// WaysOut are the nodes that the tunnel of a device that joins may lead to: its own exit
// node, or the default one, or any.
func (n Network) WaysOut(device NodeID) []NodeID {
	if exit := cmp.Or(n.ExitNodeFor(device), n.Default); exit != "" {
		return []NodeID{exit}
	}
	var all []NodeID
	for _, o := range n.Nodes {
		if o.Egress {
			all = append(all, o.ID)
		}
	}
	return all
}

// TunnelExit is the one of them it leads to, none in a space without any.
func (n Network) TunnelExit(device NodeID) (NodeID, error) {
	switch ways := n.WaysOut(device); len(ways) {
	case 0:
		return "", nil
	case 1:
		return ways[0], nil
	}
	return "", Refuse("set its Internet through first")
}

// SitesThrough no server are the direct ones.
func (n Network) SitesThrough(server NodeID) []string {
	var sites []string
	for _, r := range n.Rules {
		if r.Server == server {
			sites = append(sites, r.Site)
		}
	}
	return sites
}

func (n Network) rule(site string) *Rule {
	return find(n.Rules, func(r Rule) bool { return r.Site == site })
}

// setRule takes the site from where it went before.
func (n *Network) setRule(r Rule) {
	if there := n.rule(r.Site); there != nil {
		*there = r
	} else {
		n.Rules = append(n.Rules, r)
	}
}

func (n *Network) removeRule(site string) {
	n.Rules = slices.DeleteFunc(n.Rules, func(r Rule) bool { return r.Site == site })
}

// remove takes the node out with everything that needs it.
func (n *Network) remove(id NodeID) {
	n.Nodes = slices.DeleteFunc(n.Nodes, func(o Node) bool { return o.ID == id })
	n.Links = slices.DeleteFunc(n.Links, func(l Link) bool { return l.Has(id) })
	n.Talks = slices.DeleteFunc(n.Talks, func(p Pair) bool { return p.Has(id) })
	n.Rules = slices.DeleteFunc(n.Rules, func(r Rule) bool { return r.Server == id })
	if n.Default == id {
		n.Default = ""
	}
	for i, o := range n.Nodes {
		if o.ExitNode == id {
			n.Nodes[i].ExitNode = n.Default
		}
	}
}

// giveTies gives a node the links and the talks that another has in another network, as
// far as the other ends are here.
func (n *Network) giveTies(from Network, was, to NodeID) {
	for _, l := range from.Links {
		if p := Between(to, l.Other(was)); l.Has(was) && n.both(p) && n.Link(p) == nil {
			l.Pair, l.Transports = p, slices.Clone(l.Transports)
			n.Links = append(n.Links, l)
		}
	}
	for _, talk := range from.Talks {
		if p := Between(to, talk.Other(was)); talk.Has(was) && n.both(p) && !slices.Contains(n.Talks, p) {
			n.talk(p)
		}
	}
}

// throughServers leaves out the links between devices, and the talks over them: only a server
// has a restored space's map from this computer.
func (n Network) throughServers() Network {
	n = n.Clone()
	n.Talks = slices.DeleteFunc(n.Talks, func(p Pair) bool { return n.Link(p) != nil })
	n.Links = slices.DeleteFunc(n.Links, func(l Link) bool { return !n.Node(l.A).ClosedOff && !n.Node(l.B).ClosedOff })
	return n
}

// copyNode brings a node over from another network with what it had there, as
// far as the other ends are here.
func (n *Network) copyNode(from Network, id NodeID) {
	from = from.Clone()
	node := *from.Node(id)
	node.ExitNode = ""
	n.Nodes = append(n.Nodes, node)
	n.giveTies(from, id, id)
	for _, o := range from.Nodes {
		// what remove gave the others instead is taken back
		if now := n.ExitNodeFor(o.ID); (o.ID == id || o.ExitNode == id) && n.Node(o.ExitNode) != nil && n.Node(o.ID) != nil && (now == "" || now == n.Default) {
			n.Node(o.ID).ExitNode = o.ExitNode
		}
	}
	if from.Default == id {
		n.Default = id
	}
	for _, site := range from.SitesThrough(id) {
		if n.rule(site) == nil { // or it was given another way meanwhile
			n.setRule(Rule{site, id})
		}
	}
}

// Ends are in the order shown: a device before its server, and one that waits first.
func (n Network) Ends(p Pair) (first, second NodeID) {
	a, b := n.Node(p.A), n.Node(p.B)
	if a != nil && b != nil && (a.ClosedOff && !b.ClosedOff || a.Invite == nil && b.Invite != nil) {
		return p.B, p.A
	}
	return p.A, p.B
}
