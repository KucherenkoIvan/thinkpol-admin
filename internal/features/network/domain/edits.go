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
	next := n.clone()
	next.Source = ""
	if err := edit(&next); err != nil {
		return n, err
	}
	if err := next.checkNames(); err != nil {
		return n, err
	}
	return next, nil
}

// checkNames refuses two machines of one name: devices find each other by it.
func (n Network) checkNames() error {
	seen := map[string]bool{}
	for _, o := range n.Nodes {
		if seen[o.Name] {
			return refuse("there would be two machines named " + o.Name)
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
		node := n.node(id)
		if node == nil {
			return &NotFoundError{}
		}
		return edit(n, node)
	}
}

// onServer is for one that has an address.
func onServer(id NodeID, edit func(n *Network, server *Node) error) Edit {
	return onNode(id, func(n *Network, node *Node) error {
		if node.Kind != Server || len(node.Endpoints) == 0 {
			return refuse("only a server has this")
		}
		return edit(n, node)
	})
}

func onLink(p Pair, edit func(n *Network, link *Link) error) Edit {
	return func(n *Network) error {
		link := n.link(p)
		if link == nil {
			return &NotFoundError{}
		}
		return edit(n, link)
	}
}

func Rename(id NodeID, name string) Edit {
	return onNode(id, func(_ *Network, node *Node) error {
		if !nodeName.MatchString(name) {
			return refuse("a name is lowercase letters, digits and dashes")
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

// SetAddress leaves an older address beside it alone.
func SetAddress(id NodeID, text string) Edit {
	return onServer(id, func(_ *Network, server *Node) error {
		addr, err := netip.ParseAddr(text)
		if err != nil || addr.Zone() != "" || addr.Is4In6() || addr.IsUnspecified() {
			return refuse("an address is an IP address")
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
		if all := server.addresses(); len(all) > 1 {
			server.Endpoints = slices.DeleteFunc(server.Endpoints, func(e Endpoint) bool { return e.Addr == all[1] })
		}
		return nil
	})
}

func SetPort(id NodeID, text string) Edit {
	return onServer(id, func(_ *Network, server *Node) error {
		port, err := strconv.ParseUint(text, 10, 16)
		if err != nil || port == 0 {
			return refuse("a port is 1 to 65535")
		}
		if server.OwnListen && uint16(port) != server.port() {
			return refuse("its listen is set in the spec")
		}
		was := server.port()
		server.moveEndpoints(func(e *Endpoint) {
			if e.Port == was {
				e.Port = uint16(port)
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
			return refuse("one has to stay on")
		}
		return nil
	})
}

func (n Network) letsOut(server NodeID) error {
	switch s := n.node(server); {
	case s == nil || s.Kind != Server:
		return &NotFoundError{}
	case !s.Egress:
		return refuse(s.Name + " lets no traffic out")
	}
	return nil
}

// SetExit sends the device's traffic out through a server, or with an empty
// one past the space.
func SetExit(device, server NodeID) Edit {
	return onNode(device, func(n *Network, d *Node) error {
		if d.Kind != Device {
			return refuse("only a device's traffic goes out")
		}
		if server != "" {
			if err := n.letsOut(server); err != nil {
				return err
			}
		}
		d.Exit = server
		return nil
	})
}

func SwitchTalk(p Pair) Edit {
	return func(n *Network) error {
		a, b := n.node(p.A), n.node(p.B)
		if a == nil || b == nil {
			return &NotFoundError{}
		}
		if p.A == p.B || a.Kind != Device || b.Kind != Device {
			return refuse("only two devices talk")
		}
		if a.Invite != nil || b.Invite != nil {
			return refuse("it hasn't joined")
		}
		if i := slices.Index(n.Talks, p); i >= 0 {
			n.Talks = slices.Delete(n.Talks, i, i+1)
		} else {
			n.Talks = append(n.Talks, p)
		}
		return nil
	}
}

func AddSite(server NodeID, site string) Edit {
	return onServer(server, func(n *Network, _ *Node) error {
		site = strings.ToLower(strings.TrimSpace(site))
		if !siteName.MatchString(site) {
			return refuse("a site is a name like example.com")
		}
		if r := find(n.Rules, func(r Rule) bool { return r.Site == site }); r != nil {
			return refuse("it already goes through " + n.node(r.Server).Name)
		}
		n.Rules = append(n.Rules, Rule{site, server})
		return n.letsOut(server)
	})
}

func RemoveSite(server NodeID, site string) Edit {
	return onNode(server, func(n *Network, _ *Node) error {
		n.Rules = slices.DeleteFunc(n.Rules, func(r Rule) bool { return r.Site == site })
		return nil
	})
}
