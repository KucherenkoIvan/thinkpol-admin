package domain

import (
	"slices"
	"strconv"
	"strings"
)

// Change is one line of what differs between the published map and the draft.
type Change struct {
	ID    string
	Sign  string // + - or · for something set to another value
	Words []Word
	// On is the node or the pair to show it on.
	On string

	takeBack Edit
}

// Word is quiet when it only joins the others.
type Word struct {
	Text  string
	Quiet bool
}

func (c Change) text() string {
	words := make([]string, len(c.Words))
	for i, w := range c.Words {
		words[i] = w.Text
	}
	return strings.Join(words, " ")
}

// words takes loud and quiet ones in turn.
func words(texts ...string) []Word {
	var all []Word
	for i, text := range texts {
		all = append(all, Word{Text: text, Quiet: i%2 == 1})
	}
	return all
}

func edit(change func(n *Network)) Edit {
	return func(n *Network) error {
		change(n)
		return nil
	}
}

// changes leaves out the devices that wait to join.
func changes(old, now Network) []Change {
	var all []Change
	skip := func(id NodeID) bool { o := now.Node(id); return o != nil && o.Invite != nil }
	name := func(id NodeID) string {
		if o := now.Node(id); o != nil {
			return o.Name
		}
		return old.Node(id).Name
	}
	add := func(what, sign, on string, takeBack Edit, texts ...string) {
		all = append(all, Change{ID: what + ":" + on, Sign: sign, On: on, Words: words(texts...), takeBack: takeBack})
	}
	pairName := func(p Pair, between string) string {
		first, second := now.Ends(p)
		return name(first) + between + name(second)
	}

	for _, o := range now.Nodes {
		if skip(o.ID) {
			continue
		}
		on, was := string(o.ID), old.Node(o.ID)
		if was == nil {
			add("node", "+", on, Remove(o.ID), o.Name, string(o.Kind))
			continue
		}
		restore := func(set func(node *Node)) Edit {
			return onNode(o.ID, func(_ *Network, node *Node) error { set(node); return nil })
		}
		if o.Name != was.Name {
			add("name", "·", on, Rename(o.ID, was.Name), was.Name, "name", o.Name)
		}
		endpoints := restore(func(node *Node) { node.Endpoints = was.Endpoints })
		before := len(all)
		addressChange(o, *was, func(sign string, texts ...string) {
			add("address", sign, on, endpoints, append([]string{was.Name, "address"}, texts...)...)
		})
		if o.Port() != was.Port() {
			add("port", "·", on, restore(func(node *Node) {
				now := node.Port()
				node.moveEndpoints(func(e *Endpoint) {
					if e.Port == now {
						e.Port = was.Port()
					}
				})
			}), was.Name, "port", strconv.Itoa(int(o.Port())))
		}
		if len(all) == before && !slices.Equal(o.Endpoints, was.Endpoints) {
			add("endpoints", "·", on, endpoints, was.Name, "endpoints")
		}
	}
	for _, was := range old.Nodes {
		if now.Node(was.ID) == nil {
			add("node", "−", string(was.ID), edit(func(n *Network) { n.copyNode(old, was.ID) }), was.Name)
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
			add("link", "+", l.String(), Unlink(l.Pair), pairName(l.Pair, " – "), "link")
		case !l.Equal(*was):
			var order []string
			for _, t := range l.Transports {
				if !t.Off {
					order = append(order, t.Name)
				}
			}
			if order == nil {
				order = []string{"off"}
			}
			add("link", "·", l.String(), setLink(*was), pairName(l.Pair, " – "), strings.Join(order, ", then "))
		}
	}
	for _, was := range old.Links {
		if now.Link(was.Pair) == nil && now.both(was.Pair) {
			add("link", "−", was.String(), setLink(was), pairName(was.Pair, " – "), "link")
		}
	}

	for _, o := range now.Nodes {
		exit, was := now.ExitFor(o.ID), old.ExitFor(o.ID)
		if exit == was || skip(o.ID) {
			continue
		}
		sign, shown := "·", exit
		if was == "" {
			sign = "+"
		} else if exit == "" {
			sign, shown = "−", was
		}
		takeBack := func(n *Network) error {
			if was != "" && n.Node(was) == nil {
				return refuse(name(was) + " is removed")
			}
			n.Node(o.ID).Exit = was
			return nil
		}
		add("exit", sign, string(o.ID), takeBack, o.Name, "internet through", name(shown))
	}

	for _, p := range now.Talks {
		if !slices.Contains(old.Talks, p) && !skip(p.A) && !skip(p.B) {
			add("talk", "+", p.String(), SwitchTalk(p), pairName(p, " ↔ "))
		}
	}
	for _, p := range old.Talks {
		if !slices.Contains(now.Talks, p) && now.both(p) {
			add("talk", "−", p.String(), SwitchTalk(p), pairName(p, " ↔ "))
		}
	}

	for _, s := range slices.Concat(now.Nodes, old.Nodes) {
		sites, was := now.SitesThrough(s.ID), old.SitesThrough(s.ID)
		seen := slices.ContainsFunc(all, func(c Change) bool { return c.ID == "sites:"+string(s.ID) })
		if seen || SameSites(sites, was) {
			continue
		}
		shown := "no sites"
		if len(sites) > 0 {
			shown = strings.Join(sites, ", ")
		}
		takeBack := func(n *Network) error {
			if n.Node(s.ID) == nil {
				return refuse(s.Name + " is removed")
			}
			n.setSites(s.ID, was)
			return nil
		}
		add("sites", "·", string(s.ID), takeBack, shown, "through", name(s.ID))
	}
	return all
}

func SameSites(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// addressChange tells a new address from an old one kept beside it.
func addressChange(now, was Node, add func(sign string, texts ...string)) {
	a, b := now.Addresses(), was.Addresses()
	switch {
	case slices.Equal(a, b) || len(a) == 0 || len(b) == 0:
	case len(a) > 1 && a[0] != b[0]:
		add("·", a[0].String(), "and", a[1].String())
	case a[0] != b[0]:
		add("·", a[0].String())
	case len(a) > 1:
		add("+", a[1].String())
	default:
		add("−", b[1].String())
	}
}
