package folder

import (
	"errors"
	"maps"
	"net/netip"
	"reflect"
	"slices"

	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// source is a spec with the ids of its nodes.
type source struct {
	*devmap.Spec
	ids ids
}

func (s source) network() domain.Network { return project(s.Spec, s.ids) }

func (s source) name(id domain.NodeID) string {
	for name, of := range s.ids {
		if of == id {
			return name
		}
	}
	return ""
}

func (s *source) take(next *devmap.Spec, err error) error {
	if err == nil {
		s.Spec = next
	}
	return err
}

// ways are the ends of the paths.
func (s source) ways() []domain.Pair {
	var all []domain.Pair
	for _, p := range s.Paths {
		all = append(all, domain.Between(s.ids[s.Nodes[p.Nodes[0]].Name], s.ids[s.Nodes[p.Nodes[len(p.Nodes)-1]].Name]))
	}
	return all
}

// ends are a device and its server, or two servers.
func ends(n domain.Network, p domain.Pair) (domain.Node, domain.Node) {
	a, b := n.Node(p.A), n.Node(p.B)
	if a.ClosedOff {
		return *b, *a
	}
	return *a, *b
}

func order(n domain.Network, p domain.Pair) (names []string, linked bool) {
	l := n.Link(p)
	if l == nil {
		return nil, false
	}
	for _, t := range l.Transports {
		if !t.Off {
			names = append(names, t.Name)
		}
	}
	return names, true
}

// wanted is order in want. A new link there doesn't name the transports that the
// builder doesn't know, which the canvas doesn't show: they keep their place in is, or come last.
func wanted(is, want domain.Network, p domain.Pair) []string {
	now, _ := order(is, p)
	should, _ := order(want, p)
	var named, unnamed []string
	for _, name := range now {
		if l := want.Link(p); l != nil && slices.ContainsFunc(l.Transports, func(t domain.Transport) bool { return t.Name == name }) {
			named = append(named, name)
		} else {
			unnamed = append(unnamed, name)
		}
	}
	if slices.Equal(named, should) {
		return now
	}
	return append(should, unnamed...)
}

// rewrite changes in the spec what differs from the network wanted, and nothing
// else. Nodes that aren't in it come from the maps before.
func rewrite(s source, want domain.Network, before []source) (source, error) {
	s.ids = maps.Clone(s.ids)
	was, exits := s.ways(), s.network()
	for _, step := range []func(domain.Network, []source) error{s.setNodes, s.setLinks, s.setRoutes, s.setDefaults} {
		if err := step(want, before); err != nil {
			return s, err
		}
	}
	if err := s.setWays(want, was, exits); err != nil {
		return s, err
	}
	names := map[string]string{}
	if len(before) == 0 {
		return s, s.check(want)
	}
	for name, id := range s.ids {
		names[name] = before[0].name(id)
	}
	if err := s.take(s.KeepLinks(before[0].Spec, names)); err != nil {
		return s, err
	}
	return s, s.check(want)
}

func (s *source) setNodes(want domain.Network, before []source) error {
	for _, o := range s.network().Nodes {
		if want.Node(o.ID) == nil {
			if err := s.take(s.Remove(o.Name)); err != nil {
				return err
			}
			delete(s.ids, o.Name)
		}
	}
	if err := s.rename(want); err != nil {
		return err
	}
	for _, o := range want.Nodes {
		if s.name(o.ID) != "" {
			continue
		}
		i := slices.IndexFunc(before, func(b source) bool { return b.name(o.ID) != "" })
		if i < 0 { // a machine that was just set up
			if err := s.take(s.AddNode(o.Name, netmap.Switches(o.Switches), listening(o))); err != nil {
				return err
			}
			s.ids[o.Name] = o.ID
			continue
		}
		name, now := before[i].name(o.ID), map[string]string{}
		for name, id := range before[i].ids {
			now[name] = s.name(id)
		}
		if err := s.take(s.CopyNode(before[i].Spec, name, now)); err != nil {
			return err
		}
		s.ids[name] = o.ID
		if err := s.rename(want); err != nil {
			return err
		}
	}
	for _, o := range want.Nodes {
		now := s.network().Node(o.ID)
		if now.LAN && !o.LAN { // the spec has no path to it then
			if err := s.dropTalks(want); err != nil {
				return err
			}
		}
		if now.ButTunnel() != o.ButTunnel() {
			if err := s.take(s.SetSwitches(o.Name, netmap.Switches(o.Switches), listening(o))); err != nil {
				return err
			}
			now = s.network().Node(o.ID)
		}
		if slices.Equal(now.Endpoints, o.Endpoints) {
			continue
		}
		if err := s.take(s.SetEndpoints(o.Name, listening(o).Endpoints)); err != nil {
			return err
		}
	}
	return nil
}

func listening(o domain.Node) devmap.Listening {
	l := devmap.Listening{Target: o.Target, ServerName: o.Camouflage}
	for _, e := range o.Endpoints {
		l.Endpoints = append(l.Endpoints, devmap.Address{Transport: e.Transport, AddrPort: netip.AddrPortFrom(e.Addr, e.Port)})
	}
	return l
}

// rename gives the nodes their names; two that swap them need a third one.
func (s *source) rename(want domain.Network) error {
	for {
		from, to := "", ""
		for _, name := range slices.Sorted(maps.Keys(s.ids)) {
			o := want.Node(s.ids[name])
			if o.Name == name {
				continue
			}
			if _, taken := s.ids[o.Name]; !taken {
				from, to = name, o.Name
				break
			}
			from, to = name, "renamed-"+name
		}
		if from == "" {
			return nil
		}
		if err := s.take(s.Rename(from, to)); err != nil {
			return err
		}
		s.ids[to] = s.ids[from]
		delete(s.ids, from)
	}
}

func (s *source) setLinks(want domain.Network, _ []source) error {
	// A device gets its ways through the servers' links.
	for _, closedOff := range []bool{true, false} {
		for _, l := range want.Links {
			a, b := ends(want, l.Pair)
			if _, linked := order(s.network(), l.Pair); !linked && a.ClosedOff == closedOff {
				if err := s.take(s.Link(a.Name, b.Name)); err != nil {
					return err
				}
			}
		}
	}
	for _, l := range s.network().Links {
		if _, stays := order(want, l.Pair); !stays {
			if err := s.take(s.Unlink(s.name(l.A), s.name(l.B))); err != nil {
				return err
			}
		}
	}
	for _, l := range want.Links {
		is, linked := order(s.network(), l.Pair)
		if should := wanted(s.network(), want, l.Pair); linked && !slices.Equal(is, should) {
			a, b := ends(want, l.Pair)
			if err := s.take(s.SetTransports(a.Name, b.Name, should)); err != nil {
				return err
			}
		}
		if now := s.network().Link(l.Pair); now != nil && now.Suspend != l.Suspend {
			a, b := ends(want, l.Pair)
			if err := s.take(s.SetSuspend(a.Name, b.Name, l.Suspend)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *source) setRoutes(want domain.Network, _ []source) error {
	for _, o := range want.Nodes {
		if now := s.network().Node(o.ID); now.ExitNode != o.ExitNode {
			if err := s.take(s.SetExit(o.Name, s.name(o.ExitNode))); err != nil {
				return err
			}
		}
	}
	for _, r := range s.network().Rules {
		if !slices.ContainsFunc(want.Rules, func(o domain.Rule) bool { return o.Site == r.Site }) {
			if err := s.take(s.RemoveSite(r.Site)); err != nil {
				return err
			}
		}
	}
	for _, r := range want.Rules {
		if !slices.Contains(s.network().Rules, r) {
			if err := s.take(s.SetSite(r.Site, s.name(r.Server))); err != nil {
				return err
			}
		}
	}
	return s.dropTalks(want)
}

func (s *source) dropTalks(want domain.Network) error {
	for _, p := range s.network().Talks {
		if !slices.Contains(want.Talks, p) {
			if err := s.take(s.SetTalk(s.name(p.A), s.name(p.B), false)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *source) setDefaults(want domain.Network, _ []source) error {
	set := func(node string, is, want []domain.Default) error {
		for _, c := range domain.ChangedDefaults(is, want) {
			if err := s.take(s.SetOption(node, c.Key, c.Now)); err != nil {
				return err
			}
		}
		return nil
	}
	is := s.network()
	if err := set("", is.Defaults, want.Defaults); err != nil {
		return err
	}
	for _, o := range want.Nodes {
		if err := set(o.Name, is.Node(o.ID).Defaults, o.Defaults); err != nil {
			return err
		}
	}
	return nil
}

// setWays makes those for the devices that talk, and gives back the others that
// went with a link and are still wanted. One that was there may have no other
// way, and an exit that a device fell back to may have none yet.
func (s *source) setWays(want domain.Network, was []domain.Pair, before domain.Network) error {
	for _, p := range want.Talks {
		if !slices.Contains(s.network().Talks, p) {
			if err := s.take(s.SetTalk(s.name(p.A), s.name(p.B), true)); err != nil && !slices.Contains(was, p) {
				return err
			}
		}
	}
	is := s.network()
	for _, d := range is.Nodes {
		if !d.Tunnel {
			continue
		}
		alone := !slices.ContainsFunc(was, func(p domain.Pair) bool { return p.A == d.ID || p.B == d.ID })
		old := before.Node(d.ID)
		for _, server := range is.Nodes {
			goes := d.ExitNode == server.ID ||
				slices.ContainsFunc(is.Rules, func(r domain.Rule) bool { return r.Server == server.ID })
			if goes && (alone || old == nil || d.ExitNode != old.ExitNode || slices.Contains(was, domain.Between(d.ID, server.ID))) {
				_ = s.take(s.ReachExit(d.Name, server.Name))
			}
		}
	}
	return nil
}

// check compares what the spec says now with what was wanted. Two devices that no
// server connects any more don't talk.
func (s *source) check(want domain.Network) error {
	is := s.network()
	for _, n := range []*domain.Network{&is, &want} {
		n.Nodes = slices.Clone(n.Nodes)
		for i := range n.Nodes {
			o := &n.Nodes[i]
			*o = domain.Node{ID: o.ID, Name: o.Name, ClosedOff: o.ClosedOff, Switches: o.ButTunnel(), Endpoints: o.Endpoints, ExitNode: o.ExitNode}
		}
	}
	otherLink := func(l domain.Link) bool {
		a, _ := order(is, l.Pair)
		_, linked := order(want, l.Pair)
		return !linked || !slices.Equal(a, wanted(is, want, l.Pair))
	}
	if !sameSet(is.Nodes, want.Nodes) || !sameSet(is.Rules, want.Rules) || len(is.Links) != len(want.Links) ||
		slices.ContainsFunc(is.Links, otherLink) ||
		slices.ContainsFunc(is.Talks, func(p domain.Pair) bool { return !slices.Contains(want.Talks, p) }) {
		return errors.New("change it in spec.yaml")
	}
	return nil
}

func sameSet[T any](a, b []T) bool {
	return len(a) == len(b) && !slices.ContainsFunc(a, func(x T) bool {
		return !slices.ContainsFunc(b, func(y T) bool { return reflect.DeepEqual(x, y) })
	})
}
