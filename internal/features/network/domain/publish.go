package domain

import (
	"cmp"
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
		for _, id := range s.MovedAway() {
			server, was := n.Node(id), s.Live().Node(id)
			for _, e := range was.Endpoints {
				if e.Addr == was.Addresses()[0] && !slices.Contains(server.Endpoints, e) {
					server.Endpoints = append(server.Endpoints, e)
				}
			}
		}
	}))
}

func (s *Space) MovedAway() []NodeID {
	var moved []NodeID
	for _, now := range s.state.Draft.Nodes {
		was := s.Live().Node(now.ID)
		if len(s.state.Ahead.CutOff) > 0 && was != nil && len(now.Addresses()) > 0 && len(was.Addresses()) > 0 &&
			!slices.Contains(now.Addresses(), was.Addresses()[0]) && now.Port() == was.Port() {
			moved = append(moved, now.ID)
		}
	}
	return moved
}

func (s *Space) CantBuild() string { return cmp.Or(s.state.Broken, s.state.Ahead.Problem) }

// Unsent says that the last map was built and this machine doesn't have it.
func (s *Space) Unsent(h Health, now time.Time) bool {
	build, known := h.Builds[h.Self]
	return known && build < s.state.Maps[0].Last && !s.OnItsWay(h, now)
}

// OnItsWay lasts until every machine that is known has the last map, a minute at
// most.
func (s *Space) OnItsWay(h Health, now time.Time) bool {
	if now.Sub(h.Sent) > SpreadTime {
		return false
	}
	for id, build := range h.Builds {
		if s.Live().Node(id) != nil && build < s.state.Maps[0].Last {
			return true
		}
	}
	return false
}

// CheckPublish refuses a map that the owner wouldn't want. Anyway is their answer
// to who would be cut off.
func (s *Space) CheckPublish(h Health, now time.Time, anyway bool) error {
	switch {
	case h.Problem != "":
		return Refuse(h.Problem)
	case h.Self == "":
		return Refuse("this machine isn't connected")
	case s.OnItsWay(h, now):
		return Refuse("a map is on its way")
	case s.Unsent(h, now):
		return nil
	case s.CantBuild() != "":
		return Refuse(s.CantBuild())
	case len(s.Changes()) == 0:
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
	s.changed()
	return nil
}

// Number is the map that a machine with a builder's version runs, 0 for one the
// app doesn't have.
func (s *Space) Number(build uint64) int {
	for _, m := range s.state.Maps {
		if m.First <= build && build <= m.Last {
			return m.Version
		}
	}
	return 0
}
