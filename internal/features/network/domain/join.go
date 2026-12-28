package domain

import (
	"slices"
	"time"
)

// Place is the seat that an invite keeps in the map.
type Place struct {
	Node               NodeID // the id that the device will have
	Approved, Declined bool
	Until              time.Time
}

// waiting is a device of the draft that hasn't joined.
func (s *Space) waiting(id NodeID) (*Node, error) {
	if n := s.state.Draft.Node(id); n != nil && n.Invite != nil {
		return n, nil
	}
	return nil, &NotFoundError{}
}

// Invites says which waiting device a line would give an invite, through which
// server.
func (s *Space) Invites(layer Layer, from, to NodeID) (device, server Node, yes bool) {
	first, second := s.state.Draft.Ends(Between(from, to))
	d, err := s.waiting(first)
	if err != nil || layer != Physical || s.state.Draft.Node(second) == nil {
		return device, server, false
	}
	_, err = Pull(s.state.Draft, s.Live(), layer, from, to)
	return *d, *s.state.Draft.Node(second), err == nil
}

// Waiting is a device that hasn't joined and the server it is linked to.
func (s *Space) Waiting(id NodeID) (device, server Node, err error) {
	d, err := s.waiting(id)
	if err != nil {
		return device, server, err
	}
	for _, l := range s.state.Draft.Links {
		if l.Has(id) {
			return *d, *s.state.Draft.Node(l.Other(id)), nil
		}
	}
	return *d, server, Refuse("no link to a server")
}

// InvitesEndedBy has the open invites whose device an edit takes away or leaves without its
// link: nobody would see them any more.
func (s *Space) InvitesEndedBy(edit Edit) ([]Invite, error) {
	if s.state.Broken != "" {
		return nil, Refuse(s.state.Broken)
	}
	next, err := s.state.Draft.with(edit)
	if err != nil {
		return nil, err
	}
	var ends []Invite
	for _, n := range s.state.Draft.Nodes {
		if n.Invite != nil && n.Invite.URL != "" && !n.Invite.Over && s.state.Draft.Linked(n.ID) && !next.Linked(n.ID) {
			ends = append(ends, *n.Invite)
		}
	}
	return ends, nil
}

// Invited links a waiting device to a server by a new invite. A map went out for
// it, so there is no way back to the drafts before.
func (s *Space) Invited(device, server NodeID, invite Invite) error {
	err := s.Edit(onNode(device, func(n *Network, d *Node) error {
		if n.Node(server) == nil {
			return &NotFoundError{}
		}
		d.Invite = &invite
		n.Links = slices.DeleteFunc(n.Links, func(l Link) bool { return l.Has(device) })
		n.Links = append(n.Links, n.newLink(Between(device, server)))
		return nil
	}))
	if err != nil {
		return err
	}
	return Published(MapPublished{})(s)
}

// CheckInvite refuses a link that no machine could join by.
func (s *Space) CheckInvite(server NodeID, h Health) error {
	if live := s.Live().Node(server); live != nil && s.Live().LetsIn(live) != nil {
		return publishFirst(live.Name)
	}
	if server == h.Self && h.Refuses.Ingress {
		return Refuse("thinkpol on this computer doesn't allow ingress yet")
	}
	return nil
}

// NameInMap is a server's name in the last map. A device that joins goes into the
// map and into the spec, so both have to call its servers the same.
func (s *Space) NameInMap(server NodeID) (string, error) {
	if s.state.Broken != "" {
		return "", Refuse(s.state.Broken)
	}
	now, live := s.state.Draft.Node(server), s.Live().Node(server)
	if now == nil {
		return "", &NotFoundError{}
	}
	if live == nil || live.Name != now.Name {
		return "", publishFirst(now.Name)
	}
	return live.Name, nil
}

// WithWaiting is a copy with the nodes of a draft that aren't in the space yet.
func (n Network) WithWaiting(draft Network) Network {
	n = n.Clone()
	for _, o := range draft.Nodes {
		if !o.InSpace() && n.Node(o.ID) == nil {
			n.copyNode(draft, o.ID)
		}
	}
	return n
}

// Settle looks at what became of the invites, here or by the link commands. A device
// that joined is in the folder now, under the id of its place: it stops waiting, and
// leaves its position to that one.
func (n *Network) Settle(places []Place, positions map[NodeID]Position, now time.Time) (joined bool) {
	for _, o := range slices.Clone(n.Nodes) {
		if o.Invite == nil || o.Invite.URL == "" {
			continue
		}
		place := find(places, func(p Place) bool { return p.Node == o.Invite.Place })
		if place != nil && place.Approved {
			positions[place.Node] = positions[o.ID]
			delete(positions, o.ID)
			n.remove(o.ID)
			joined = true
			continue
		}
		o.Invite.Over = place == nil || place.Declined || !now.Before(place.Until)
	}
	return joined
}
