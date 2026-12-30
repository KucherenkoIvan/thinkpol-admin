package domain

import (
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// Switches are what a node does in the space.
type Switches struct{ Ingress, Relay, Egress, LAN, Tunnel bool }

// Switch is the name of one of them.
type Switch string

// SwitchNames are in the order shown.
var SwitchNames = []Switch{"ingress", "relay", "egress", "lan", "tunnel"}

func (s *Switches) at(name Switch) *bool {
	switch name {
	case "ingress":
		return &s.Ingress
	case "relay":
		return &s.Relay
	case "egress":
		return &s.Egress
	case "lan":
		return &s.LAN
	case "tunnel":
		return &s.Tunnel
	}
	return nil
}

func (s Switches) Has(name Switch) bool {
	at := s.at(name)
	return at != nil && *at
}

// With leaves a name that is none of the five out.
func (s Switches) With(name Switch, on bool) Switches {
	if at := s.at(name); at != nil {
		*at = on
	}
	return s
}

func (s Switches) Names() []Switch {
	return slices.DeleteFunc(slices.Clone(SwitchNames), func(name Switch) bool { return !s.Has(name) })
}

func (s Switches) And(o Switches) Switches {
	for _, name := range o.Names() {
		s = s.With(name, true)
	}
	return s
}

func (s Switches) Without(o Switches) Switches {
	for _, name := range o.Names() {
		s = s.With(name, false)
	}
	return s
}

// Some refuses none.
func (s Switches) Some() error {
	if s == (Switches{}) {
		return Refuse("switch one on")
	}
	return nil
}

// CheckJoin refuses a device what it can't join at the node with: nobody without LAN has a
// path to a member's machine.
func (s Switches) CheckJoin(at Node) error {
	if err := s.Some(); err != nil {
		return err
	}
	if !s.LAN && !at.ClosedOff {
		return Refuse("switch LAN on to join at " + at.Name)
	}
	return nil
}

// ToAllow are those that the machine's own config.json has to allow.
func (s Switches) ToAllow() Switches {
	return Switches{Ingress: s.Ingress, Relay: s.Relay, Egress: s.Egress}
}

// ButTunnel leaves out the one that comes and goes with the exit node.
func (s Switches) ButTunnel() Switches { return s.With("tunnel", false) }

// Machine is one that is set up over SSH, as far as the app has to remember it.
type Machine struct {
	SSH string // the address that ssh gets
	// Picked are the switches that Set up turns on, the machine's and then the draft's.
	Picked Switches
	// Allows are those that its config.json allowed when it was last reached.
	Allows Switches
	// HasMap is the builder's version of the last map that it was given over SSH.
	HasMap uint64
	// Address, Port and Site are where devices reach it and what it looks like there.
	Address netip.Addr
	Port    uint16
	Site    string
	Target  netip.AddrPort // where the machine reaches the site
}

const (
	usualPort = 443
	bareName  = "node"
)

// forMachine leaves out tunnel, which goes with an exit node, and LAN beside a switch that a
// server has: a new machine is taken for one then.
func (s Switches) forMachine() Switches {
	if serves := s.ToAllow(); serves != (Switches{}) {
		return serves
	}
	return s.ButTunnel()
}

// AddMachine puts one on the canvas that isn't set up yet, with the switches picked that are
// on by default.
func (s *Space) AddMachine(at Position) (NodeID, error) {
	id := s.nextID()
	if err := s.put(id, at); err != nil {
		return "", err
	}
	s.state.Machines[id] = Machine{Port: usualPort, Picked: s.state.Draft.SwitchDefaults().forMachine()}
	node := Node{ID: id, Bare: true, ClosedOff: true, Icon: "server", Name: s.freeName(bareName)}
	return id, s.Edit(edit(func(n *Network) { n.Nodes = append(n.Nodes, node) }))
}

// Machine is the one that a node of the draft runs on.
func (s *Space) Machine(id NodeID) (Machine, Node, error) {
	m, known := s.state.Machines[id]
	n := s.state.Draft.Node(id)
	if !known || n == nil {
		return m, Node{}, &NotFoundError{}
	}
	return m, *n, nil
}

// SetMachine changes what is remembered of one. It is no change of the space.
func SetMachine(id NodeID, change func(*Machine) error) Action {
	return func(s *Space) error {
		m, _, err := s.Machine(id)
		if err != nil {
			return err
		}
		if err := change(&m); err != nil {
			return err
		}
		s.state.Machines[id] = m
		s.changed()
		return nil
	}
}

// Reach gives a machine its SSH address. One that has no name of its own yet takes the
// address's, if that is a name.
func Reach(id NodeID, address string) Action {
	return func(s *Space) error {
		err := SetMachine(id, func(m *Machine) error {
			if address != m.SSH { // another machine is at other addresses
				m.SSH, m.Address, m.Target = address, netip.Addr{}, netip.AddrPort{}
			}
			return nil
		})(s)
		if err != nil {
			return err
		}
		if name := hostName(address); name != "" && s.state.Draft.Node(id).unnamed() {
			return s.Edit(Rename(id, s.freeName(name)))
		}
		return nil
	}
}

func (n *Node) unnamed() bool { return n.Bare && strings.HasPrefix(n.Name, bareName) }

// hostName is empty for an IP address.
func hostName(ssh string) string {
	host := ssh[strings.LastIndexByte(ssh, '@')+1:]
	host, _, _ = strings.Cut(strings.ToLower(host), ".")
	if _, err := strconv.Atoi(host); err == nil || !nodeName.MatchString(host) {
		return ""
	}
	return host
}

func SetMachineAddress(text string) func(*Machine) error {
	return func(m *Machine) (err error) {
		m.Address, err = parseAddress(text)
		return err
	}
}

func SetMachinePort(text string) func(*Machine) error {
	return func(m *Machine) (err error) {
		m.Port, err = parsePort(text)
		return err
	}
}

// SetSite forgets where the site before was.
func SetSite(text string) func(*Machine) error {
	return func(m *Machine) error {
		text = strings.ToLower(strings.TrimSpace(text))
		if !siteName.MatchString(text) {
			return Refuse("a site is a name like www.example.com")
		}
		if text != m.Site {
			m.Site, m.Target = text, netip.AddrPort{}
		}
		return nil
	}
}

// SetUp takes over what was done on the machine: it runs as the node as, with the
// switches picked, and its config.json allows these. That node may be in the draft
// already.
func SetUp(id, as NodeID, allows Switches) Action {
	return func(s *Space) error {
		m, node, err := s.Machine(id)
		if err != nil {
			return err
		}
		if id != as {
			if s.state.Draft.Node(as) == nil {
				s.state.Positions[as] = s.state.Positions[id]
			}
			delete(s.state.Positions, id)
			delete(s.state.Machines, id)
		}
		s.state.Machines[as] = m.runs(allows)
		s.changed()
		err = s.Edit(m.becomes(node, as))
		if id != as {
			s.state.Past = nil // it has the machine as it was before
		}
		return err
	}
}

func (m Machine) runs(allows Switches) Machine {
	m.Allows, m.Picked = allows, Switches{}
	return m
}

func (m Machine) becomes(node Node, as NodeID) Edit {
	return edit(func(n *Network) {
		if node.ID != as {
			n.remove(node.ID)
		}
		if n.Node(as) == nil {
			n.Nodes = append(n.Nodes, Node{ID: as, Name: node.Name, Icon: "server"})
		}
		now := n.Node(as)
		listens := now.Ingress
		now.Switches = now.And(m.Picked)
		now.ClosedOff = !now.LAN && !now.Tunnel
		if m.Picked.Ingress && !listens {
			now.Endpoints = []Endpoint{{Transport: "reality", Addr: m.Address, Port: m.Port}}
			now.Camouflage, now.Target = m.Site, m.Target
		}
	})
}

// HereSwitches are those of a node that people sit at which its admin turns on and off.
var HereSwitches = []Switch{"lan", "ingress", "relay", "egress"}

// needs is the switch that has to be on for one of HereSwitches: without LAN no other
// member's machine has a way to it.
var needs = map[Switch]Switch{"ingress": "lan", "relay": "ingress"}

// SwitchHere turns one of HereSwitches on or off.
func SwitchHere(id NodeID, name Switch) Edit {
	return onNode(id, func(n *Network, node *Node) error {
		if node.ClosedOff || !slices.Contains(HereSwitches, name) {
			return &NotFoundError{}
		}
		if node.Has(name) {
			for _, o := range HereSwitches {
				if needs[o] == name && node.Has(o) {
					return Refuse(string(o) + " needs " + string(name))
				}
			}
			return SwitchOff(id, name)(n)
		}
		if first := needs[name]; first != "" && !node.Has(first) {
			return Refuse(string(name) + " needs " + string(first))
		}
		node.Switches = node.With(name, true)
		return nil
	})
}

// SwitchOff is for the draft alone: the machine hears of it once a map has it.
func SwitchOff(id NodeID, name Switch) Edit {
	return onNode(id, func(n *Network, node *Node) error {
		off := node.With(name, false)
		if off == node.Switches {
			return nil
		}
		if off == (Switches{}) {
			return Refuse("one has to stay on")
		}
		if node.LAN && !off.LAN && slices.ContainsFunc(n.Talks, func(p Pair) bool { return p.Has(id) }) {
			return Refuse("devices still talk to " + node.Name)
		}
		if !node.ClosedOff && !off.LAN && !off.Tunnel {
			return Refuse("only a server does the rest without LAN") // its config.json says which it is
		}
		if node.Egress && !off.Egress && (n.Default == id || len(n.SitesThrough(id)) > 0 || slices.ContainsFunc(n.Nodes, func(o Node) bool { return o.ExitNode == id })) {
			return Refuse("traffic still goes out through " + node.Name)
		}
		if node.Relay && !off.Relay && slices.ContainsFunc(n.Talks, func(p Pair) bool { return n.Link(Between(p.A, id)) != nil && n.Link(Between(p.B, id)) != nil }) {
			return Refuse("devices still talk through " + node.Name)
		}
		if node.Ingress && !off.Ingress {
			if slices.ContainsFunc(n.Links, func(l Link) bool { return l.Has(id) && !n.Node(l.Other(id)).ClosedOff }) {
				return Refuse("devices are still linked to " + node.Name)
			}
			node.Endpoints, node.Camouflage, node.Target = nil, "", netip.AddrPort{}
		}
		node.Switches = off
		return nil
	})
}

// machinesOf keeps what is remembered of the machines whose node left the space, but for
// the map: coming back, they need a first one again.
func (n Network) machinesOf(all map[NodeID]Machine) map[NodeID]Machine {
	for id, m := range all {
		if n.Node(id) == nil {
			m.HasMap = 0
		}
		all[id] = m
	}
	return all
}

// TooMuch is what its config.json allows and neither the live map nor the draft has the
// node do any more.
func (m Machine) TooMuch(id NodeID, live, draft Network) Switches {
	left := m.Allows
	for _, n := range []*Node{live.Node(id), draft.Node(id)} {
		if n != nil {
			left = left.Without(n.Switches)
		}
	}
	return left
}
