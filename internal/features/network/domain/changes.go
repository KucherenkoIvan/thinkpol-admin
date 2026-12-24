package domain

import (
	"slices"
	"strconv"
	"strings"
)

// Change is one line of what differs between the published map and the draft.
type Change struct {
	ID    string `json:"id"`
	Sign  string `json:"sign"` // + - or · for something set to another value
	Words []Word `json:"words"`
	// On is the node or the pair to show it on.
	On string `json:"on"`

	takeBack Edit
}

// Word is quiet when it only joins the others.
type Word struct {
	Text  string `json:"text"`
	Quiet bool   `json:"quiet"`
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
	skip := func(id NodeID) bool { o := now.node(id); return o != nil && o.Invite != nil }
	name := func(id NodeID) string {
		if o := now.node(id); o != nil {
			return o.Name
		}
		return old.node(id).Name
	}
	add := func(what, sign, on string, takeBack Edit, texts ...string) {
		all = append(all, Change{ID: what + ":" + on, Sign: sign, On: on, Words: words(texts...), takeBack: takeBack})
	}
	pairName := func(p Pair, between string) string {
		first, second := now.ends(p)
		return name(first) + between + name(second)
	}

	for _, o := range now.Nodes {
		if skip(o.ID) {
			continue
		}
		on, was := string(o.ID), old.node(o.ID)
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
		if o.port() != was.port() {
			add("port", "·", on, restore(func(node *Node) {
				now := node.port()
				node.moveEndpoints(func(e *Endpoint) {
					if e.Port == now {
						e.Port = was.port()
					}
				})
			}), was.Name, "port", strconv.Itoa(int(o.port())))
		}
		if len(all) == before && !slices.Equal(o.Endpoints, was.Endpoints) {
			add("endpoints", "·", on, endpoints, was.Name, "endpoints")
		}
	}
	for _, was := range old.Nodes {
		if now.node(was.ID) == nil {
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
		switch was := old.link(l.Pair); {
		case was == nil:
			add("link", "+", l.String(), Unlink(l.Pair), pairName(l.Pair, " – "), "link")
		case !l.equal(*was):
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
		if now.link(was.Pair) == nil && now.both(was.Pair) {
			add("link", "−", was.String(), setLink(was), pairName(was.Pair, " – "), "link")
		}
	}

	for _, o := range now.Nodes {
		exit, was := now.exitFor(o.ID), old.exitFor(o.ID)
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
			if was != "" && n.node(was) == nil {
				return refuse(name(was) + " is removed")
			}
			n.node(o.ID).Exit = was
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
		sites, was := now.sitesThrough(s.ID), old.sitesThrough(s.ID)
		seen := slices.ContainsFunc(all, func(c Change) bool { return c.ID == "sites:"+string(s.ID) })
		if seen || sameSites(sites, was) {
			continue
		}
		shown := "no sites"
		if len(sites) > 0 {
			shown = strings.Join(sites, ", ")
		}
		takeBack := func(n *Network) error {
			if n.node(s.ID) == nil {
				return refuse(s.Name + " is removed")
			}
			n.setSites(s.ID, was)
			return nil
		}
		add("sites", "·", string(s.ID), takeBack, shown, "through", name(s.ID))
	}
	return all
}

func sameSites(a, b []string) bool {
	return slices.Equal(slices.Sorted(slices.Values(a)), slices.Sorted(slices.Values(b)))
}

// addressChange tells a new address from an old one kept beside it.
func addressChange(now, was Node, add func(sign string, texts ...string)) {
	a, b := now.addresses(), was.addresses()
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
