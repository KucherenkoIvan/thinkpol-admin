package folder

import (
	"slices"
	"strconv"
	"strings"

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
		exits[ch.Name] = id(ch.ExitNode)
	}
	n.Default = exits[s.DefaultChain()]
	for i, o := range s.Nodes {
		node := domain.Node{
			ID: id(i), Name: o.Name, ClosedOff: o.RunsClosedOff(), Icon: icon(o), IPv4: o.IPv4,
			Switches: domain.Switches(o.Switches),
		}
		// The canvas shows only transports the builder knows; SetEndpoints keeps the others.
		o.Endpoints, o.Listeners = known(o.Endpoints), known(o.Listeners)
		for _, e := range o.Endpoints {
			node.Endpoints = append(node.Endpoints, domain.Endpoint{Transport: e.Transport, Addr: e.AddrPort.Addr(), Port: e.AddrPort.Port()})
		}
		node.OwnListen = slices.ContainsFunc(o.Listeners, func(a devmap.Address) bool { return !a.AddrPort.Addr().IsUnspecified() }) ||
			len(o.Listeners) > 0 && len(o.Endpoints) > 0 && o.Listeners[0].AddrPort.Port() != node.Endpoints[0].Port
		if exit := exits[s.ExitOf(o)]; !node.ClosedOff && exit != node.ID {
			node.ExitNode = exit
		}
		if o.Reality != nil && len(o.Reality.ServerNames) > 0 {
			node.Camouflage, node.Target = o.Reality.ServerNames[0], o.Reality.Target
		}
		n.Nodes = append(n.Nodes, node)
	}
	n.Defaults = defaults(s.SpaceOptions())
	for i, options := range s.NodeOptions() {
		n.Nodes[i].Defaults = defaults(options)
	}
	links, _ := devmap.Links(s) // the look ahead tells what is wrong
	for _, l := range links {
		link := domain.Link{Pair: domain.Between(id(l.From), id(l.To))}
		if suspend := s.SuspendOf(l); suspend != nil {
			link.Suspend = strconv.FormatBool(*suspend)
		}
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
		if !s.Nodes[a].RunsClosedOff() && !s.Nodes[b].RunsClosedOff() && !slices.Contains(n.Talks, talk) {
			n.Talks = append(n.Talks, talk)
		}
	}
	for _, r := range s.Rules {
		// of two rules for a site the first wins
		if site := devmap.SiteOf(r); site != "" && !slices.ContainsFunc(n.Rules, func(o domain.Rule) bool { return o.Site == site }) {
			n.Rules = append(n.Rules, domain.Rule{Site: site, Server: exits[r.Action.Chain]})
		}
	}
	return n
}

func defaults(options []devmap.Option) []domain.Default {
	all := make([]domain.Default, len(options))
	for i, o := range options {
		all[i] = domain.Default(o)
	}
	return all
}

func known(all []devmap.Address) []devmap.Address {
	return slices.DeleteFunc(slices.Clone(all), func(a devmap.Address) bool { return !a.Known() })
}

func icon(n devmap.Node) string {
	if n.RunsClosedOff() {
		return "server"
	}
	for _, by := range [][]string{{"phone", "phone", "pixel", "android", "tablet", "ipad"}, {"box", "nas", "box", "router"}, {"pc", "pc", "desktop"}} {
		if slices.ContainsFunc(by[1:], func(word string) bool { return strings.Contains(n.Name, word) }) {
			return by[0]
		}
	}
	return "laptop"
}
