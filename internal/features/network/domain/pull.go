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
	return s.Edit(edit)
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
	case layer == Physical && a.Invite != nil && n.linked(first):
		return "one link until it joins", nil
	case layer == Physical && a.Kind == Device && !b.Ingress:
		return b.Name + " lets no devices in", nil
	case layer == Physical:
		link := n.newLink(pair)
		if was := s.live().link(pair); was != nil {
			link = *was
		}
		return "link " + n.node(from).Name + " – " + n.node(to).Name, edit(func(n *Network) { n.Links = append(n.Links, link) })
	case a.Kind == Server:
		return "chains: later", nil
	case b.Kind == Server && n.exitFor(first) == second:
		return "already goes there", nil
	case b.Kind == Server && !b.Egress:
		return b.Name + " lets no traffic out", nil
	case b.Kind == Server:
		return a.Name + ": internet through " + b.Name, SetExit(first, second)
	case a.Invite != nil || b.Invite != nil:
		return "it hasn't joined", nil
	case slices.Contains(n.Talks, pair):
		return "already talk", nil
	default:
		return n.node(from).Name + " ↔ " + n.node(to).Name, SwitchTalk(pair)
	}
}

// newLink tries what the server dialed has, in its order.
func (n Network) newLink(p Pair) Link {
	link := Link{Pair: p}
	for _, o := range n.Nodes {
		if !p.has(o.ID) || len(o.Endpoints) == 0 {
			continue
		}
		link.Transports = nil // of two servers the first dials the second
		for _, e := range o.Endpoints {
			if t := (Transport{Name: e.Transport}); !slices.Contains(link.Transports, t) {
				link.Transports = append(link.Transports, t)
			}
		}
	}
	return link
}
