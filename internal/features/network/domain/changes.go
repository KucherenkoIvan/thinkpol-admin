package domain

import (
	"net/netip"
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

// changes leaves out the nodes for which skip says so.
func changes(old, now Network, skip func(NodeID) bool) []Change {
	var all []Change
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
		addressChange(o, *was, func(sign string, texts ...string) {
			add("address", sign, on, restore(func(node *Node) { node.setAddresses(was.addresses()...) }),
				append([]string{was.Name, "address"}, texts...)...)
		})
		if o.port() != was.port() {
			add("port", "·", on, SetPort(o.ID, strconv.Itoa(int(was.port()))), was.Name, "port", strconv.Itoa(int(o.port())))
		}
		if o.Camouflage != was.Camouflage {
			add("camouflage", "·", on, restore(func(node *Node) { node.Camouflage = was.Camouflage }), was.Name, "camouflage", o.Camouflage)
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
			n.setExit(o.ID, was)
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
		if seen || slices.Equal(sites, was) {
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

// addressChange tells a new address from an old one kept beside it.
func addressChange(now, was Node, add func(sign string, texts ...string)) {
	a, b := now.addresses(), was.addresses()
	switch {
	case slices.Equal(a, b):
	case len(a) > 1 && a[0] != b[0]:
		add("·", showAddr(a[0]), "and", showAddr(a[1]))
	case a[0] != b[0]:
		add("·", showAddr(a[0]))
	case len(a) > 1:
		add("+", showAddr(a[1]))
	default:
		add("−", showAddr(b[1]))
	}
}

func showAddr(a netip.Addr) string {
	if !a.IsValid() {
		return ""
	}
	return a.String()
}

// kept says that the link works on while its ends go from one map to the other:
// nothing about it changed, and each server still answers where it did.
func kept(old, now Network, p Pair) bool {
	a, b := old.link(p), now.link(p)
	if a == nil || b == nil || !a.equal(*b) {
		return false
	}
	for _, id := range []NodeID{p.A, p.B} {
		was, is := old.node(id), now.node(id)
		if is.Kind == Server && !slices.ContainsFunc(is.Endpoints, func(e Endpoint) bool { return slices.Contains(was.Endpoints, e) }) {
			return false
		}
	}
	return true
}

// reconnecting are the links both maps have but that don't work on.
func reconnecting(old, now Network) []Pair {
	var all []Pair
	for _, l := range now.Links {
		if old.link(l.Pair) != nil && !kept(old, now, l.Pair) {
			all = append(all, l.Pair)
		}
	}
	return all
}

// cutOff are the nodes of both maps that can't get the new one: it goes out
// from self, over the links that work on.
func cutOff(old, now Network, self NodeID) []NodeID {
	reached := []NodeID{self}
	for i := 0; i < len(reached); i++ {
		for _, l := range now.Links {
			if l.has(reached[i]) && !slices.Contains(reached, l.other(reached[i])) && l.works() && kept(old, now, l.Pair) {
				reached = append(reached, l.other(reached[i]))
			}
		}
	}
	var cut []NodeID
	for _, o := range now.Nodes {
		if old.node(o.ID) != nil && !slices.Contains(reached, o.ID) {
			cut = append(cut, o.ID)
		}
	}
	return cut
}
