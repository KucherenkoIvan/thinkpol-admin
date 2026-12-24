package domain

import "slices"

type Layer string

const (
	Physical Layer = "network" // the real connections
	Overlay  Layer = "overlay" // where traffic goes
)

// Pull is what a line pulled to a node would do.
type Pull struct {
	To   NodeID `json:"to"`
	Says string `json:"says"`
	Can  bool   `json:"can"`
}

// Pulls answers for every node the line may end at.
func (s Space) Pulls(layer Layer, from NodeID) ([]Pull, error) {
	if s.Draft.node(from) == nil {
		return nil, &NotFoundError{}
	}
	pulls := []Pull{}
	for _, n := range s.Draft.Nodes {
		if n.ID != from {
			says, edit := s.pull(layer, from, n.ID)
			pulls = append(pulls, Pull{To: n.ID, Says: says, Can: edit != nil})
		}
	}
	return pulls, nil
}

func (s *Space) Pull(layer Layer, from, to NodeID) error {
	if from == to || !s.Draft.both(Between(from, to)) {
		return &NotFoundError{}
	}
	says, edit := s.pull(layer, from, to)
	if edit == nil {
		return refuse(says)
	}
	if err := s.Edit(edit); err != nil {
		return err
	}
	if device, _ := s.Draft.ends(Between(from, to)); layer == Physical && s.waiting(device) {
		s.invite(device)
	}
	return nil
}

// invite has a link made, and a new one when the device got one more server.
func (s *Space) invite(device NodeID) {
	if state := s.Invites[device].State; state != "" && state != InviteReady {
		return
	}
	if s.Invites == nil {
		s.Invites = map[NodeID]Invite{}
	}
	s.Invites[device] = Invite{State: InviteMaking}
}

// pull has no edit when the line can't be.
func (s Space) pull(layer Layer, from, to NodeID) (says string, _ Edit) {
	n, pair := s.Draft, Between(from, to)
	first, second := n.ends(pair)
	a, b := n.node(first), n.node(second)
	switch {
	case layer == Physical && b.Kind == Device:
		return "only to a server", nil
	case layer == Physical && n.link(pair) != nil:
		return "already linked", nil
	case layer == Physical:
		link := Link{Pair: pair, Transports: []Transport{{Name: "reality"}, {Name: "udp"}}}
		if was := s.live().link(pair); was != nil {
			link = *was
		}
		return "link " + n.node(from).Name + " – " + n.node(to).Name, edit(func(n *Network) { n.Links = append(n.Links, link) })
	case a.Kind == Server:
		return "chains: later", nil
	case b.Kind == Server && n.exitFor(first) == second:
		return "already goes there", nil
	case b.Kind == Server:
		return a.Name + ": internet through " + b.Name, SetExit(first, second)
	case slices.Contains(n.Talks, pair):
		return "already talk", nil
	default:
		return n.node(from).Name + " ↔ " + n.node(to).Name, SwitchTalk(pair)
	}
}
