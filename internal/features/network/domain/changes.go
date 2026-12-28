package domain

import "slices"

// Change is one thing that differs between the published map and the draft.
type Change struct {
	What What
	On   string // a node or a pair
	// Default has which option of the node, or of the space, for a DefaultChange.
	Default ChangedDefault

	takeBack Edit
}

type What string

const (
	NodeChange      What = "node" // it is new, or gone
	NameChange      What = "name"
	AddressChange   What = "address"
	PortChange      What = "port"
	EndpointsChange What = "endpoints" // in another way than the two before
	LinkChange      What = "link"
	ExitChange      What = "exit"
	TalkChange      What = "talk"
	SitesChange     What = "sites"
	SwitchesChange  What = "switches"
	DefaultChange   What = "default"
	SpecChange      What = "spec" // in what the canvas doesn't show
)

func (c Change) ID() string {
	id := string(c.What) + ":" + c.On
	if c.Default.Key != "" {
		id += ":" + c.Default.Key
	}
	return id
}

func edit(change func(n *Network)) Edit {
	return func(n *Network) error {
		change(n)
		return nil
	}
}

// Changes leaves out the nodes that aren't in the space yet.
func Changes(old, now Network) []Change {
	var all []Change
	skip := func(id NodeID) bool { o := now.Node(id); return o != nil && !o.InSpace() }
	name := func(id NodeID) string {
		if o := now.Node(id); o != nil {
			return o.Name
		}
		return old.Node(id).Name
	}
	add := func(what What, on string, takeBack Edit) {
		all = append(all, Change{What: what, On: on, takeBack: takeBack})
	}

	options := func(id NodeID, was, now []Default) {
		for _, c := range ChangedDefaults(was, now) {
			all = append(all, Change{What: DefaultChange, On: string(id), Default: c, takeBack: func(n *Network) error {
				if of := n.defaultsOf(id); of != nil {
					putDefault(of, c.Key, c.Was)
				}
				return nil
			}})
		}
	}
	if len(old.Nodes) > 0 { // the first map has the space's anyway
		options("", old.Defaults, now.Defaults)
	}

	for _, o := range now.Nodes {
		if skip(o.ID) {
			continue
		}
		on, was := string(o.ID), old.Node(o.ID)
		if was == nil {
			add(NodeChange, on, Remove(o.ID))
			continue
		}
		restore := func(set func(node *Node)) Edit {
			return onNode(o.ID, func(_ *Network, node *Node) error { set(node); return nil })
		}
		if o.Name != was.Name {
			add(NameChange, on, Rename(o.ID, was.Name))
		}
		options(o.ID, was.Defaults, o.Defaults)
		endpoints := restore(func(node *Node) { node.Endpoints = was.Endpoints })
		before := len(all)
		if o.ButTunnel() != was.ButTunnel() {
			add(SwitchesChange, on, restore(func(node *Node) {
				node.Switches, node.ClosedOff = was.Switches, was.ClosedOff
				if o.Ingress != was.Ingress {
					node.Endpoints, node.Camouflage, node.Target = was.Endpoints, was.Camouflage, was.Target
				}
			}))
			if o.Ingress != was.Ingress {
				continue // its endpoints came or went with it
			}
		}
		if a, b := o.Addresses(), was.Addresses(); len(a) > 0 && len(b) > 0 && !slices.Equal(a, b) {
			add(AddressChange, on, endpoints)
		}
		if o.Port() != was.Port() {
			add(PortChange, on, restore(func(node *Node) {
				now := node.Port()
				node.moveEndpoints(func(e *Endpoint) {
					if e.Port == now {
						e.Port = was.Port()
					}
				})
			}))
		}
		if len(all) == before && !slices.Equal(o.Endpoints, was.Endpoints) {
			add(EndpointsChange, on, endpoints)
		}
	}
	for _, was := range old.Nodes {
		if now.Node(was.ID) == nil {
			add(NodeChange, string(was.ID), edit(func(n *Network) { n.copyNode(old, was.ID) }))
		}
	}

	setLink := func(l Link) Edit {
		return edit(func(n *Network) {
			n.Links = slices.DeleteFunc(n.Links, func(o Link) bool { return o.Pair == l.Pair })
			n.Links = append(n.Links, l)
		})
	}
	for _, l := range now.Links {
		if skip(l.A) || skip(l.B) {
			continue
		}
		switch was := old.Link(l.Pair); {
		case was == nil:
			add(LinkChange, l.String(), Unlink(l.Pair))
		case !l.Equal(*was):
			add(LinkChange, l.String(), setLink(*was))
		}
	}
	for _, was := range old.Links {
		if now.Link(was.Pair) == nil && now.both(was.Pair) {
			add(LinkChange, was.String(), setLink(was))
		}
	}

	for _, o := range now.Nodes {
		exit, was := now.ExitNodeFor(o.ID), old.ExitNodeFor(o.ID)
		if exit == was || skip(o.ID) {
			continue
		}
		takeBack := func(n *Network) error {
			if was != "" && n.Node(was) == nil {
				return Refuse(name(was) + " is removed")
			}
			n.Node(o.ID).ExitNode = was
			return nil
		}
		add(ExitChange, string(o.ID), takeBack)
	}

	for _, p := range now.Talks {
		if !slices.Contains(old.Talks, p) && !skip(p.A) && !skip(p.B) {
			add(TalkChange, p.String(), SwitchTalk(p))
		}
	}
	for _, p := range old.Talks {
		if !slices.Contains(now.Talks, p) && now.both(p) {
			add(TalkChange, p.String(), SwitchTalk(p))
		}
	}

	// A site that goes another way now is a change of that way, and not of the one before.
	sites := map[NodeID][]string{}
	for _, r := range slices.Concat(now.Rules, old.Rules) {
		is, was := now.rule(r.Site), old.rule(r.Site)
		if is == nil {
			is = was
		} else if was != nil && *is == *was {
			continue
		}
		if !slices.Contains(sites[is.Server], r.Site) {
			sites[is.Server] = append(sites[is.Server], r.Site)
		}
	}
	for _, s := range slices.Concat(now.Nodes, old.Nodes, []Node{{}}) { // the last are the direct ones
		changed := sites[s.ID]
		if delete(sites, s.ID); len(changed) == 0 {
			continue
		}
		add(SitesChange, string(s.ID), func(n *Network) error {
			for _, site := range changed {
				was := old.rule(site)
				if was == nil {
					n.removeRule(site)
					continue
				}
				if was.Server != "" && n.Node(was.Server) == nil {
					return Refuse(name(was.Server) + " is removed")
				}
				n.setRule(*was)
			}
			return nil
		})
	}
	return all
}

func SameSites(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}
