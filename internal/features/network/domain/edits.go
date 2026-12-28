package domain

import (
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Edit changes a network or refuses. It gets a copy of its own.
type Edit func(*Network) error

func (n Network) with(edit Edit) (Network, error) {
	next := n.Clone()
	next.Source = ""
	if err := edit(&next); err != nil {
		return n, err
	}
	if err := next.checkNames(); err != nil {
		return n, err
	}
	return next, nil
}

// checkNames refuses two nodes of one name: devices find each other by it.
func (n Network) checkNames() error {
	seen := map[string]bool{}
	for _, o := range n.Nodes {
		if seen[o.Name] {
			return Refuse("there would be two nodes named " + o.Name)
		}
		seen[o.Name] = true
	}
	return nil
}

var (
	label    = `[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?`
	nodeName = regexp.MustCompile(`^` + label + `$`)
	siteName = regexp.MustCompile(`^(` + label + `\.)+` + label + `$`)
)

func onNode(id NodeID, edit func(n *Network, node *Node) error) Edit {
	return func(n *Network) error {
		node := n.Node(id)
		if node == nil {
			return &NotFoundError{}
		}
		return edit(n, node)
	}
}

// onServer is for one that has an address.
func onServer(id NodeID, edit func(n *Network, server *Node) error) Edit {
	return onNode(id, func(n *Network, node *Node) error {
		if len(node.Endpoints) == 0 {
			return Refuse("only a server has this")
		}
		return edit(n, node)
	})
}

func onLink(p Pair, edit func(n *Network, link *Link) error) Edit {
	return func(n *Network) error {
		link := n.Link(p)
		if link == nil {
			return &NotFoundError{}
		}
		return edit(n, link)
	}
}

func Rename(id NodeID, name string) Edit {
	return onNode(id, func(_ *Network, node *Node) error {
		if !nodeName.MatchString(name) {
			return Refuse("a name is lowercase letters, digits and dashes")
		}
		node.Name = name
		return nil
	})
}

func Remove(id NodeID) Edit {
	return onNode(id, func(n *Network, _ *Node) error {
		n.remove(id)
		return nil
	})
}

func parseAddress(text string) (netip.Addr, error) {
	addr, err := netip.ParseAddr(strings.TrimSpace(text))
	if err != nil || addr.Zone() != "" || addr.Is4In6() || addr.IsUnspecified() {
		return netip.Addr{}, Refuse("an address is an IP address")
	}
	return addr, nil
}

func parsePort(text string) (uint16, error) {
	port, err := strconv.ParseUint(strings.TrimSpace(text), 10, 16)
	if err != nil || port == 0 {
		return 0, Refuse("a port is 1 to 65535")
	}
	return uint16(port), nil
}

// SetAddress leaves an older address beside it alone.
func SetAddress(id NodeID, text string) Edit {
	return onServer(id, func(_ *Network, server *Node) error {
		addr, err := parseAddress(text)
		if err != nil {
			return err
		}
		was := server.Endpoints[0].Addr
		server.moveEndpoints(func(e *Endpoint) {
			if e.Addr == was {
				e.Addr = addr
			}
		})
		return nil
	})
}

func DropOldAddress(id NodeID) Edit {
	return onServer(id, func(_ *Network, server *Node) error {
		if all := server.Addresses(); len(all) > 1 {
			server.Endpoints = slices.DeleteFunc(server.Endpoints, func(e Endpoint) bool { return e.Addr == all[1] })
		}
		return nil
	})
}

func SetPort(id NodeID, text string) Edit {
	return onServer(id, func(_ *Network, server *Node) error {
		port, err := parsePort(text)
		if err != nil {
			return err
		}
		if server.OwnListen && port != server.Port() {
			return Refuse("its listen is set in the spec")
		}
		was := server.Port()
		server.moveEndpoints(func(e *Endpoint) {
			if e.Port == was {
				e.Port = port
			}
		})
		return nil
	})
}

func Unlink(p Pair) Edit {
	return onLink(p, func(n *Network, _ *Link) error {
		n.Links = slices.DeleteFunc(n.Links, func(l Link) bool { return l.Pair == p })
		return nil
	})
}

// RaiseTransport makes it tried one place earlier.
func RaiseTransport(p Pair, name string) Edit {
	return onLink(p, func(_ *Network, link *Link) error {
		i := slices.IndexFunc(link.Transports, func(t Transport) bool { return t.Name == name })
		if i < 1 || link.Transports[i].Off {
			return &NotFoundError{}
		}
		link.Transports[i-1], link.Transports[i] = link.Transports[i], link.Transports[i-1]
		return nil
	})
}

func SwitchTransport(p Pair, name string) Edit {
	return onLink(p, func(_ *Network, link *Link) error {
		t := find(link.Transports, func(t Transport) bool { return t.Name == name })
		if t == nil {
			return &NotFoundError{}
		}
		t.Off = !t.Off
		slices.SortStableFunc(link.Transports, func(a, b Transport) int {
			switch {
			case a.Off == b.Off:
				return 0
			case b.Off:
				return -1
			}
			return 1
		})
		if link.Transports[0].Off {
			return Refuse("one has to stay on")
		}
		return nil
	})
}

func SetSuspend(p Pair, to string) Edit {
	return onLink(p, func(n *Network, link *Link) error {
		if !slices.Contains([]string{"", "true", "false"}, to) {
			return &NotFoundError{}
		}
		if to == "true" && !n.MaySuspend(p) {
			return Refuse("others get through both")
		}
		link.Suspend = to
		return nil
	})
}

func (n Network) letsOut(server NodeID) error {
	switch s := n.Node(server); {
	case server == "": // directly
	case s == nil:
		return &NotFoundError{}
	case !s.Egress:
		return Refuse(s.Name + " lets no traffic out")
	}
	return nil
}

// SetExit sends the device's traffic out through a server, or with an empty
// one past the space.
func SetExit(device, server NodeID) Edit {
	return onNode(device, func(n *Network, d *Node) error {
		if d.ClosedOff {
			return Refuse("only a device's traffic goes out")
		}
		if server == device {
			return Refuse("its own traffic goes out there anyway")
		}
		if err := n.letsOut(server); err != nil {
			return err
		}
		if s, p := n.Node(server), Between(device, server); s != nil && !s.ClosedOff && !slices.Contains(n.Talks, p) {
			n.talk(p) // a way to a member's machine is one to all of it
		}
		d.ExitNode = server
		return nil
	})
}

func SwitchTalk(p Pair) Edit {
	return func(n *Network) error {
		a, b := n.Node(p.A), n.Node(p.B)
		if a == nil || b == nil {
			return &NotFoundError{}
		}
		if p.A == p.B || a.ClosedOff || b.ClosedOff {
			return Refuse("only two devices talk")
		}
		if a.Invite != nil || b.Invite != nil {
			return Refuse("it hasn't joined")
		}
		if i := slices.Index(n.Talks, p); i >= 0 {
			for _, d := range []*Node{a, b} {
				if d.ExitNode == p.Other(d.ID) {
					return Refuse(d.Name + "'s traffic goes out through " + n.Node(d.ExitNode).Name)
				}
			}
			n.Talks = slices.Delete(n.Talks, i, i+1)
		} else {
			n.talk(p)
		}
		return nil
	}
}

// talk turns on what both need for it.
func (n *Network) talk(p Pair) {
	n.Talks = append(n.Talks, p)
	n.Node(p.A).LAN, n.Node(p.B).LAN = true, true
}

// AddSite sends a site through a server, or with an empty one directly.
func AddSite(server NodeID, site string) Edit {
	return func(n *Network) error {
		site = strings.ToLower(strings.TrimSpace(site))
		if !siteName.MatchString(site) {
			return Refuse("a site is a name like example.com")
		}
		if s := n.Node(server); s != nil && s.Egress && !s.ClosedOff {
			return Refuse("a site goes through a server: not every device talks to " + s.Name)
		}
		if r := n.rule(site); r != nil && r.Server != "" && server != "" {
			return Refuse("it already goes through " + n.Node(r.Server).Name)
		}
		n.setRule(Rule{site, server})
		return n.letsOut(server)
	}
}

func RemoveSite(site string) Edit {
	return edit(func(n *Network) { n.removeRule(site) })
}
