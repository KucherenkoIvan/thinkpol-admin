package folder

import (
	"errors"
	"fmt"
	"maps"
	"net/netip"
	"reflect"
	"slices"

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

func node(n domain.Network, id domain.NodeID) (domain.Node, bool) {
	i := slices.IndexFunc(n.Nodes, func(o domain.Node) bool { return o.ID == id })
	if i < 0 {
		return domain.Node{}, false
	}
	return n.Nodes[i], true
}

func order(n domain.Network, p domain.Pair) (names []string, linked bool) {
	for _, l := range n.Links {
		if l.Pair == p {
			for _, t := range l.Transports {
				if !t.Off {
					names = append(names, t.Name)
				}
			}
			return names, true
		}
	}
	return nil, false
}

// rewrite changes in the spec what differs from the network wanted, and nothing
// else. Nodes that aren't in it come from the maps before.
func rewrite(s source, want domain.Network, before []source) (source, error) {
	s.ids = maps.Clone(s.ids)
	was := s.ways()
	for _, step := range []func(domain.Network, []source) error{s.setNodes, s.setLinks, s.setRoutes} {
		if err := step(want, before); err != nil {
			return s, err
		}
	}
	if err := s.keepWays(want, was); err != nil {
		return s, err
	}
	return s, s.check(want)
}

func (s *source) setNodes(want domain.Network, before []source) error {
	for _, o := range s.network().Nodes {
		if _, stays := node(want, o.ID); !stays {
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
		if i < 0 {
			return fmt.Errorf("%s is in no map", o.Name)
		}
		name := before[i].name(o.ID)
		if err := s.take(s.CopyNode(before[i].Spec, name)); err != nil {
			return err
		}
		s.ids[name] = o.ID
		if err := s.rename(want); err != nil {
			return err
		}
	}
	for _, o := range want.Nodes {
		now, _ := node(s.network(), o.ID)
		if slices.Equal(now.Endpoints, o.Endpoints) {
			continue
		}
		var endpoints []devmap.Address
		for _, e := range o.Endpoints {
			endpoints = append(endpoints, devmap.Address{Transport: e.Transport, AddrPort: netip.AddrPortFrom(e.Addr, e.Port)})
		}
		if err := s.take(s.SetEndpoints(o.Name, endpoints)); err != nil {
			return err
		}
	}
	return nil
}

// rename gives the nodes their names; two that swap them need a third one.
func (s *source) rename(want domain.Network) error {
	for {
		from, to := "", ""
		for _, name := range slices.Sorted(maps.Keys(s.ids)) {
			o, _ := node(want, s.ids[name])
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
	for _, kind := range []domain.Kind{domain.Server, domain.Device} {
		for _, l := range want.Links {
			a, _ := node(want, l.A)
			b, _ := node(want, l.B)
			if a.Kind == domain.Server {
				a, b = b, a
			}
			if _, linked := order(s.network(), l.Pair); !linked && a.Kind == kind {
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
		if should, _ := order(want, l.Pair); linked && !slices.Equal(is, should) {
			if err := s.take(s.SetTransports(s.name(l.A), s.name(l.B), should)); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *source) setRoutes(want domain.Network, _ []source) error {
	for _, o := range want.Nodes {
		if now, _ := node(s.network(), o.ID); now.Exit != o.Exit {
			if err := s.take(s.SetExit(o.Name, s.name(o.Exit))); err != nil {
				return err
			}
		}
	}
	for _, r := range s.network().Rules {
		if !slices.ContainsFunc(want.Rules, func(o domain.Rule) bool { return o.Site == r.Site }) {
			if err := s.take(s.SetSite(r.Site, "")); err != nil {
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
	for _, p := range s.network().Talks {
		if !slices.Contains(want.Talks, p) {
			if err := s.take(s.SetTalk(s.name(p.A), s.name(p.B), false)); err != nil {
				return err
			}
		}
	}
	return nil
}

// keepWays makes those for the devices that talk, and gives back the others that
// are still wanted and went with a link. One that was there may have no other way.
func (s *source) keepWays(want domain.Network, was []domain.Pair) error {
	for _, p := range want.Talks {
		if !slices.Contains(s.network().Talks, p) {
			if err := s.take(s.SetTalk(s.name(p.A), s.name(p.B), true)); err != nil && !slices.Contains(was, p) {
				return err
			}
		}
	}
	for _, p := range was {
		for _, ends := range [][2]domain.NodeID{{p.A, p.B}, {p.B, p.A}} {
			device, there := node(want, ends[0])
			goes := device.Exit == ends[1] ||
				!device.Outside && slices.ContainsFunc(want.Rules, func(r domain.Rule) bool { return r.Server == ends[1] })
			if there && device.Kind == domain.Device && goes {
				_ = s.take(s.Reach(device.Name, s.name(ends[1])))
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
		for i := range n.Nodes {
			o := &n.Nodes[i]
			*o = domain.Node{ID: o.ID, Name: o.Name, Kind: o.Kind, Endpoints: o.Endpoints, Exit: o.Exit}
		}
	}
	otherLink := func(l domain.Link) bool {
		a, _ := order(is, l.Pair)
		b, linked := order(want, l.Pair)
		return !linked || !slices.Equal(a, b)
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
