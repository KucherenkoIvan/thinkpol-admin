package domain

import "slices"

type Layer string

const (
	Physical Layer = "network" // the real connections
	Overlay  Layer = "overlay" // where traffic goes
)

func (s *Space) Pull(layer Layer, from, to NodeID) error {
	if from == to || !s.state.Draft.both(Between(from, to)) {
		return &NotFoundError{}
	}
	edit, err := Pull(s.state.Draft, s.Live(), layer, from, to)
	if err != nil {
		return err
	}
	return s.Edit(edit)
}

// Pull is what a line pulled from one node of the draft to another would do, or why
// it can't be. A link that the live map has comes back as it is there.
func Pull(n, live Network, layer Layer, from, to NodeID) (Edit, error) {
	pair := Between(from, to)
	first, second := n.Ends(pair)
	a, b := n.Node(first), n.Node(second)
	switch {
	case a.Bare, b.Bare:
		return nil, Refuse("set it up first")
	case layer == Physical && !b.ClosedOff && a.Invite == nil:
		return nil, Refuse("only to a server")
	case layer == Physical && n.Link(pair) != nil:
		return nil, Refuse("already linked")
	case layer == Physical && a.Invite != nil && n.Linked(first):
		return nil, Refuse("one link until it joins")
	case layer == Physical && !a.ClosedOff && n.LetsIn(b) != nil:
		return nil, n.LetsIn(b)
	case layer == Physical:
		link := n.newLink(pair)
		if was := live.Link(pair); was != nil {
			link = *was
		}
		return edit(func(n *Network) { n.Links = append(n.Links, link) }), nil
	case a.ClosedOff:
		return nil, Refuse("chains: later")
	case b.ClosedOff && n.ExitNodeFor(first) == second:
		return nil, Refuse("already goes there")
	case b.ClosedOff:
		return SetExit(first, second), n.letsOut(second)
	case a.Invite != nil || b.Invite != nil:
		return nil, Refuse("it hasn't joined")
	case slices.Contains(n.Talks, pair):
		return nil, Refuse("already talk")
	}
	return SwitchTalk(pair), nil
}

// LetsIn is why no device can be linked to a node.
func (n Network) LetsIn(to *Node) error {
	outside := func(key string) bool { return own(n.Defaults, key) != "" }
	switch {
	case !to.Ingress, !to.ClosedOff && !to.LAN:
		return Refuse(to.Name + " lets no devices in")
	case len(to.Endpoints) == 0 && (!outside("stun") || !outside("nostr")): // it has no address
		return Refuse("devices find " + to.Name + " by public STUN servers and Nostr relays: turn both on")
	}
	return nil
}

// CheckInvite refuses a link that no machine could join by while m is the last map. Whether a
// home computer allows its ingress is known once it runs that.
func (m Map) CheckInvite(server NodeID, h Health) error {
	live := m.Network.Node(server)
	if m.Network.LetsIn(live) != nil {
		return publishFirst(live.Name)
	}
	if build, known := h.Builds[server]; !live.ClosedOff && !known {
		return Refuse(live.Name + " isn't connected")
	} else if !live.ClosedOff && build < m.Last {
		return Refuse("a map is on its way")
	}
	if server == h.Self && h.Refuses.Ingress {
		return Refuse("thinkpol on this computer doesn't allow ingress yet")
	}
	return nil
}

// newLink tries what the server dialed has, in its order. A home computer has no
// address to dial.
func (n Network) newLink(p Pair) Link {
	link := Link{Pair: p}
	for _, o := range n.Nodes {
		if !p.Has(o.ID) || len(o.Endpoints) == 0 {
			continue
		}
		link.Transports = nil // of two servers the first dials the second
		for _, e := range o.Endpoints {
			if t := (Transport{Name: e.Transport}); !slices.Contains(link.Transports, t) {
				link.Transports = append(link.Transports, t)
			}
		}
	}
	if link.Transports == nil {
		link.Transports = []Transport{{Name: "p2p"}}
	}
	return link
}
