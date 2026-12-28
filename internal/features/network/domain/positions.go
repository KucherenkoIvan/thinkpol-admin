package domain

import (
	"fmt"
	"maps"
	"math"
	"slices"
)

// Position is where a node is on the canvas.
type Position struct{ X, Y float64 }

const maxDistance = 1_000_000 // from the canvas's origin along each axis

func (s *Space) Move(id NodeID, to Position) error {
	if s.state.Draft.Node(id) == nil && s.Live().Node(id) == nil {
		return &NotFoundError{}
	}
	return s.put(id, to)
}

func (s *Space) put(id NodeID, to Position) error {
	if math.Abs(to.X) > maxDistance || math.Abs(to.Y) > maxDistance {
		return Refuse("too far")
	}
	s.Arrange(map[NodeID]Position{id: to})
	return nil
}

// Arrange leaves the nodes alone that have no new position. It refuses none: a node
// that the spec brings has to go somewhere.
func (s *Space) Arrange(positions map[NodeID]Position) {
	maps.Copy(s.state.Positions, positions)
	s.changed()
}

// Add puts a new device on the canvas. It isn't in the space until it joins.
func (s *Space) Add(at Position) (NodeID, error) {
	id := s.nextID()
	if err := s.put(id, at); err != nil {
		return "", err
	}
	node := Node{ID: id, Switches: s.state.Draft.SwitchDefaults(Switches{Tunnel: true}), Icon: "laptop", Name: s.freeName("laptop"), Invite: &Invite{}}
	return id, s.Edit(edit(func(n *Network) { n.Nodes = append(n.Nodes, node) }))
}

// nextID is a node's until it is in the space.
func (s *Space) nextID() NodeID {
	s.state.Added++
	return NodeID(fmt.Sprintf("n%d", s.state.Added))
}

func (s *Space) freeName(base string, except ...string) string {
	for i, name := 2, base; ; i++ {
		taken := func(n Node) bool { return n.Name == name }
		if !slices.Contains(except, name) && find(s.state.Draft.Nodes, taken) == nil && find(s.Live().Nodes, taken) == nil {
			return name
		}
		name = fmt.Sprintf("%s-%d", base, i)
	}
}
