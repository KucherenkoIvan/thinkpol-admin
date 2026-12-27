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

// Unsent says that the last map was built and this machine doesn't have it.
func (m Map) Unsent(h Health, now time.Time) bool {
	build, known := h.Builds[h.Self]
	return known && build < m.Last && !m.OnItsWay(h, now)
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

func (s *Space) Unsent(h Health, now time.Time) bool { return s.state.Maps[0].Unsent(h, now) }

// CheckPublish refuses a map that the admin wouldn't want. Anyway is their answer
// to who would be cut off.
func (s *Space) CheckPublish(h Health, now time.Time, anyway bool) error {
	switch {
	case h.Problem != "":
		return Refuse(h.Problem)
	case h.Self == "":
		return Refuse("this machine isn't connected")
	case s.state.Maps[0].OnItsWay(h, now):
		return Refuse("a map is on its way")
	case s.Unsent(h, now):
		return nil
	case s.state.Broken != "":
		return Refuse(s.state.Broken)
	case s.state.Ahead.Problem != "":
		return Refuse(s.state.Ahead.Problem)
	case len(s.changes()) == 0:
		return Refuse("nothing to publish")
	case s.state.Draft.Node(h.Self) == nil:
		return Refuse("this machine would leave the space")
	}
	var names []string
	for _, c := range s.state.Ahead.CutOff {
		if c.ID == h.Self {
			return Refuse("this machine would be cut off")
		}
		names = append(names, s.state.Draft.Node(c.ID).Name)
	}
	if len(names) > 0 && !anyway {
		return Refuse("it would cut off " + strings.Join(names, ", "))
	}
	return nil
}

// Published forgets the drafts before.
func (s *Space) Published() error {
	s.state.Past, s.state.Future = nil, nil
	s.state.Machines = s.Live().machinesOf(s.state.Machines)
	s.changed()
	s.PushEvent(NewMapPublishedEvent())
	return nil
}
