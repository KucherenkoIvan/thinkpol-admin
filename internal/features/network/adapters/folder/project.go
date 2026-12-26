package folder

import (
	"slices"
	"strings"

	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// ids are those of a spec's nodes, by name.
type ids map[string]domain.NodeID

func idsOf(s *devmap.Spec, keys map[string]devmap.NodePublic) ids {
	all, seen := ids{}, map[domain.NodeID]bool{}
	for _, n := range s.Nodes {
		id := domain.NodeID(n.Name) // until its public file is there
		if pub, ok := keys[n.Name]; ok && !seen[domain.NodeID(pub.ID.String())] {
			id = domain.NodeID(pub.ID.String())
		}
		all[n.Name], seen[id] = id, true
	}
	return all
}

// project is what the canvas shows of a spec.
func project(s *devmap.Spec, ids ids) domain.Network {
	n := domain.Network{Source: s.Source}
	id := func(node int) domain.NodeID { return ids[s.Nodes[node].Name] }
	exits := map[string]domain.NodeID{}
	for _, ch := range s.Chains {
		exits[ch.Name] = id(ch.Exit)
	}
	n.Default = exits[s.DefaultChain()]
	for i, o := range s.Nodes {
		node := domain.Node{
			ID: id(i), Name: o.Name, Kind: domain.Device, Icon: icon(o), IPv4: o.IPv4,
			Ingress: o.Ingress, Egress: o.Egress, Outside: o.TunnelOff,
		}
		// The canvas shows no endpoint without an address; SetEndpoints keeps them.
		o.Endpoints, o.Listeners = addressed(o.Endpoints), addressed(o.Listeners)
		for _, e := range o.Endpoints {
			node.Endpoints = append(node.Endpoints, domain.Endpoint{Transport: e.Transport, Addr: e.AddrPort.Addr(), Port: e.AddrPort.Port()})
		}
		if o.Kind == netmap.NodeServer {
			node.Kind = domain.Server
			node.OwnListen = slices.ContainsFunc(o.Listeners, func(a devmap.Address) bool { return !a.AddrPort.Addr().IsUnspecified() }) ||
				len(o.Listeners) > 0 && len(o.Endpoints) > 0 && o.Listeners[0].AddrPort.Port() != node.Endpoints[0].Port
		} else {
			node.Exit = exits[s.ExitOf(o)]
		}
		if o.Reality != nil && len(o.Reality.ServerNames) > 0 {
			node.Camouflage = o.Reality.ServerNames[0]
		}
		n.Nodes = append(n.Nodes, node)
	}
	links, _ := devmap.Links(s) // the look ahead tells what is wrong
	for _, l := range links {
		link := domain.Link{Pair: domain.Between(id(l.From), id(l.To))}
		order := s.TransportsOf(l)
		for _, t := range order {
			link.Transports = append(link.Transports, domain.Transport{Name: t})
		}
		for _, e := range s.Nodes[l.To].Endpoints {
			if off := (domain.Transport{Name: e.Transport, Off: true}); !slices.Contains(order, e.Transport) && !slices.Contains(link.Transports, off) {
				link.Transports = append(link.Transports, off)
			}
		}
		n.Links = append(n.Links, link)
	}
	for _, p := range s.Paths {
		a, b := p.Nodes[0], p.Nodes[len(p.Nodes)-1]
		talk := domain.Between(id(a), id(b))
		if s.Nodes[a].Kind == netmap.NodeDevice && s.Nodes[b].Kind == netmap.NodeDevice && !slices.Contains(n.Talks, talk) {
			n.Talks = append(n.Talks, talk)
		}
	}
	for _, r := range s.Rules {
		if site := devmap.SiteOf(r); site != "" {
			n.Rules = append(n.Rules, domain.Rule{Site: site, Server: exits[r.Action.Chain]})
		}
	}
	return n
}

func addressed(all []devmap.Address) []devmap.Address {
	return slices.DeleteFunc(slices.Clone(all), func(a devmap.Address) bool { return !a.AddrPort.IsValid() })
}

func icon(n devmap.Node) string {
	if n.Kind == netmap.NodeServer {
		return "server"
	}
	for _, by := range [][]string{{"phone", "phone", "pixel", "android", "tablet", "ipad"}, {"box", "nas", "box", "router"}, {"pc", "pc", "desktop"}} {
		if slices.ContainsFunc(by[1:], func(word string) bool { return strings.Contains(n.Name, word) }) {
			return by[0]
		}
	}
	return "laptop"
}
