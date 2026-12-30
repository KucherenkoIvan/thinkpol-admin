package domain

import (
	"slices"
	"strings"
	"time"
)

// SpreadTime is how long a map is shown as on its way, at most.
const SpreadTime = time.Minute

// KeepOldAddresses adds the live address to every server that moved, when that
// cuts somebody off.
func (s *Space) KeepOldAddresses() error {
	return s.Edit(edit(func(n *Network) {
		if len(s.state.Ahead.CutOff) == 0 {
			return
		}
		for _, id := range s.state.Draft.MovedFrom(s.Live()) {
			server, was := n.Node(id), s.Live().Node(id)
			for _, e := range was.Endpoints {
				if e.Addr == was.Addresses()[0] && !slices.Contains(server.Endpoints, e) {
					server.Endpoints = append(server.Endpoints, e)
				}
			}
		}
	}))
}

// MovedFrom has the servers whose live address isn't one of theirs any more.
func (n Network) MovedFrom(live Network) []NodeID {
	var moved []NodeID
	for _, now := range n.Nodes {
		was := live.Node(now.ID)
		if was != nil && len(now.Addresses()) > 0 && len(was.Addresses()) > 0 &&
			!slices.Contains(now.Addresses(), was.Addresses()[0]) && now.Port() == was.Port() {
			moved = append(moved, now.ID)
		}
	}
	return moved
}

// Unsent says that the last map was built and this computer doesn't have it.
func (m Map) Unsent(h Health, now time.Time) bool {
	build, known := h.Builds[h.Self]
	return known && build < m.Last && m.Network.Node(h.Self) != nil && !m.OnItsWay(h, now)
}

// ToBring are the machines that need it over SSH: before this computer is in the space
// nobody else brings it to them.
func (m Map) ToBring(machines map[NodeID]Machine) []NodeID {
	var all []NodeID
	for _, n := range m.Network.Nodes {
		if there, known := machines[n.ID]; known && there.HasMap < m.Last {
			all = append(all, n.ID)
		}
	}
	return all
}

// OnItsWay lasts until every machine that is known has the last map, a minute at
// most.
func (m Map) OnItsWay(h Health, now time.Time) bool {
	if now.Sub(h.Sent) > SpreadTime {
		return false
	}
	for id, build := range h.Builds {
		if m.Network.Node(id) != nil && build < m.Last {
			return true
		}
	}
	return false
}

// Unsent is not so for a first map that is out of date, nor for one that the old signing
// key signed: the next one takes its place.
func (s *Space) Unsent(h Health, now time.Time) bool {
	return s.state.Last().Unsent(h, now) && !s.state.Restored.Is() && (!h.Joins || len(s.changes()) == 0)
}

// CanSendFirst says that this computer may have its first map: every machine that never
// had one has it, for ssh may not reach them after that, and a server that this computer
// is linked to. The others hear of it from there as well.
func (s *Space) CanSendFirst(h Health, now time.Time) bool {
	return h.Joins && s.Unsent(h, now) && s.state.broughtTo(h.Self, s.state.Last().ToBring(s.state.Machines))
}

func (s Saved) broughtTo(computer NodeID, left []NodeID) bool {
	return !slices.ContainsFunc(left, func(id NodeID) bool { return s.Machines[id].HasMap == 0 }) &&
		(len(left) == 0 || s.reaches(computer, left))
}

// reaches says that the computer is linked to a machine that isn't one of those left.
func (s Saved) reaches(computer NodeID, left []NodeID) bool {
	return slices.ContainsFunc(s.Draft.Links, func(l Link) bool {
		other := l.Other(computer)
		_, known := s.Machines[other]
		return l.Has(computer) && known && !slices.Contains(left, other)
	})
}

// CheckPublish refuses a map that the admin wouldn't want. Anyway is their answer
// to who would be cut off.
func (s *Space) CheckPublish(h Health, now time.Time, anyway bool) error {
	if err := h.Check(); err != nil {
		return err
	}
	switch {
	case h.Joins && s.state.Draft.Node(h.Self) == nil:
		return Refuse("add this computer first")
	case h.Self == "":
		return Refuse("this computer isn't connected")
	case s.state.Last().OnItsWay(h, now):
		return Refuse("a map is on its way")
	case s.Unsent(h, now):
		return nil
	case s.state.Broken != "":
		return Refuse(s.state.Broken)
	case s.state.Ahead.Problem != "":
		return Refuse(s.state.Ahead.Problem)
	case len(s.changes()) == 0 && !s.state.Restored.Is():
		return Refuse("nothing to publish")
	}
	if err := h.CheckStays(s.state.Draft, s.state.Ahead); err != nil {
		return err
	}
	if err := s.state.checkDraft(h); err != nil {
		return err
	}
	var names []string
	for _, c := range s.state.Ahead.CutOff {
		names = append(names, s.state.Draft.Node(c.ID).Name)
	}
	if len(names) > 0 && !anyway {
		return Refuse("it would cut off " + strings.Join(names, ", "))
	}
	return nil
}

// CheckStays refuses a map that this computer wouldn't be reached with, which is no question
// of who else is cut off: the next one goes out from here.
func (h Health) CheckStays(draft Network, ahead Ahead) error {
	switch {
	case draft.Node(h.Self) == nil:
		return Refuse("this computer would leave the space")
	case slices.ContainsFunc(ahead.CutOff, func(c CutOff) bool { return c.ID == h.Self }):
		return Refuse("this computer would be cut off")
	}
	return nil
}

// checkDraft refuses a map that ends an open join link silently, and one that checkFirst does.
func (s Saved) checkDraft(h Health) error {
	for _, l := range s.Draft.Links {
		first, second := s.Draft.Ends(l.Pair)
		device, server := s.Draft.Node(first), s.Draft.Node(second)
		if device.Invite != nil && !device.Invite.Over && s.Draft.LetsIn(server) != nil {
			return Refuse(device.Name + " is still to join at " + server.Name)
		}
	}
	if h.Joins {
		return s.checkFirst(h.Self)
	}
	return nil
}

// checkFirst refuses a first map that would leave this computer alone beside others: a server
// needs it first, and gets it only from here. In a restored space one is enough, that this computer
// is linked to: the others have a map, and hear of the next.
func (s Saved) checkFirst(computer NodeID) error {
	other := find(s.Draft.Nodes, func(n Node) bool { return n.ID != computer && n.InSpace() })
	if server := find(s.Draft.Nodes, func(n Node) bool { return n.ClosedOff && n.InSpace() }); other != nil && server == nil {
		return Refuse("remove " + other.Name + ": it has to join again")
	}
	if other != nil && !s.Draft.Linked(computer) {
		return Refuse("link this computer to a node first")
	}
	if s.Restored.Is() && s.reaches(computer, nil) {
		return nil
	}
	for _, n := range s.Draft.Nodes {
		if _, known := s.Machines[n.ID]; n.ClosedOff && n.InSpace() && !known {
			return Refuse("set up " + n.Name + " here first")
		}
	}
	return nil
}

// Published forgets the drafts before.
func Published(p MapPublished) Action {
	return func(s *Space) error {
		s.state.Past, s.state.Future, s.state.Restored = nil, nil, Restored{}
		s.state.Machines = s.Live().machinesOf(s.state.Machines)
		s.changed()
		s.PushEvent(NewMapPublishedEvent(p))
		return nil
	}
}

// KeepBackups in the folder that find has for the path, from now on.
func KeepBackups(path string, find func(path string) (string, error)) Action {
	return func(s *Space) (err error) {
		if s.state.Backups, err = find(path); err != nil {
			return err
		}
		s.changed()
		return nil
	}
}
