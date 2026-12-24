package domain

import "slices"

// waiting is a device of the draft that hasn't joined.
func (s Space) waiting(id NodeID) (*Node, error) {
	if n := s.Draft.node(id); n != nil && n.Invite != nil {
		return n, nil
	}
	return nil, &NotFoundError{}
}

// Invites says which waiting device a line would give an invite, through which
// server.
func (s Space) Invites(layer Layer, from, to NodeID) (device, server Node, yes bool) {
	first, second := s.Draft.ends(Between(from, to))
	d, err := s.waiting(first)
	if err != nil || layer != Physical || s.Draft.node(second) == nil {
		return device, server, false
	}
	_, edit := s.pull(layer, from, to)
	return *d, *s.Draft.node(second), edit != nil
}

// Waiting is a device that hasn't joined and the server it is linked to.
func (s Space) Waiting(id NodeID) (device, server Node, err error) {
	d, err := s.waiting(id)
	if err != nil {
		return device, server, err
	}
	for _, l := range s.Draft.Links {
		if l.has(id) {
			return *d, *s.Draft.node(l.other(id)), nil
		}
	}
	return *d, server, refuse("no link to a server")
}

// Ends are the open invites whose device an edit takes away or leaves without its
// link: nobody would see them any more.
func (s Space) Ends(edit Edit) ([]Invite, error) {
	if s.Broken != "" {
		return nil, refuse(s.Broken)
	}
	next, err := s.Draft.with(edit)
	if err != nil {
		return nil, err
	}
	var ends []Invite
	for _, n := range s.Draft.Nodes {
		if n.Invite != nil && n.Invite.URL != "" && !n.Invite.Over && s.Draft.linked(n.ID) && !next.linked(n.ID) {
			ends = append(ends, *n.Invite)
		}
	}
	return ends, nil
}

// Invited links a waiting device to a server by a new invite. A map went out for
// it, so there is no way back to the drafts before.
func (s *Space) Invited(device, server NodeID, invite Invite) error {
	err := s.Edit(onNode(device, func(n *Network, d *Node) error {
		if n.node(server) == nil {
			return &NotFoundError{}
		}
		d.Invite = &invite
		n.Links = slices.DeleteFunc(n.Links, func(l Link) bool { return l.has(device) })
		n.Links = append(n.Links, n.newLink(Between(device, server)))
		return nil
	}))
	if err != nil {
		return err
	}
	return s.Published()
}

// Joined ends the waiting: the device is in the folder now, under another id. The
// drafts before don't have it.
func (s *Space) Joined(device, now NodeID) {
	s.Places[now] = s.Places[device]
	delete(s.Places, device)
	s.Draft.remove(device)
	_ = s.Published()
}
