package devmap

import (
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/KucherenkoIvan/thinkpol-vpn/linksettings"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

// mapShape is what the builder keeps of a map to compare the next one with.
// Nodes go by id.
type mapShape struct {
	Nodes map[string]nodeShape `json:"nodes"`
	Dials []string             `json:"dials"` // "<dialer> <dialed>"
	// Tried are the endpoints of those that don't use all that the dialed has.
	Tried map[string][]string `json:"tried,omitempty"`
	// Paths are those a map can travel over: between a node that asks for it and one
	// that runs closed off, which answers.
	Paths [][]string `json:"paths"`
	// Meet are the p2p links that open without the space, over which a map travels to
	// a device that has no path: "<device> <dialed>". Nostr are the relays they meet at.
	Meet  []string `json:"meet,omitempty"`
	Nostr []string `json:"nostr,omitempty"`
}

type nodeShape struct {
	Name string `json:"name"`
	// Answers: the node runs closed off, so others ask it for the map. One at home that
	// they ask too is linked by p2p alone, which doesn't count here.
	Answers     bool       `json:"server"`
	IPv4        netip.Addr `json:"ipv4"`
	IPv6        netip.Addr `json:"ipv6"`
	Endpoints   []string   `json:"endpoints,omitempty"`
	ServerNames []string   `json:"server-names,omitempty"`
}

func (p *planner) shape() *mapShape {
	m := &mapShape{Nodes: map[string]nodeShape{}, Nostr: p.s.Nostr}
	for i, n := range p.s.Nodes {
		ns := nodeShape{Name: n.Name, Answers: n.RunsClosedOff(), IPv4: p.ipv4[i], IPv6: p.ipv6[i]}
		ns.Endpoints = addressTexts(n.Endpoints)
		if n.Reality != nil {
			ns.ServerNames = n.Reality.ServerNames
		}
		m.Nodes[p.ids[i].String()] = ns
	}
	for _, l := range p.links {
		dial := p.ids[l.From].String() + " " + p.ids[l.To].String()
		m.Dials = append(m.Dials, dial)
		if p.s.Nodes[l.From].sleeps() && slices.Contains(p.s.TransportsOf(l), linksettings.P2P) && p.s.meet(l.From, l.To) {
			m.Meet = append(m.Meet, dial)
		}
		// P2P links don't always open.
		tried := slices.DeleteFunc(p.s.endpointsOf(l), func(a Address) bool { return a.Transport == linksettings.P2P })
		if len(tried) < len(p.s.Nodes[l.To].Endpoints) {
			if m.Tried == nil {
				m.Tried = map[string][]string{}
			}
			m.Tried[dial] = addressTexts(tried)
		}
	}
	for _, path := range p.s.Paths {
		if p.s.needsP2P(path) {
			continue
		}
		var ids []string
		for _, n := range path.Nodes {
			ids = append(ids, p.ids[n].String())
		}
		if m.Nodes[ids[0]].Answers != m.Nodes[ids[len(ids)-1]].Answers {
			m.Paths = append(m.Paths, ids)
		}
	}
	return m
}

func addressTexts(all []Address) []string {
	var out []string
	for _, a := range all {
		text := a.String()
		if !a.Known() { // its settings may say where it is
			text += withSettings + fingerprint([]byte(a.Settings))
		}
		out = append(out, text)
	}
	return out
}

const withSettings = " settings "

func known(endpoint string) bool { return !strings.Contains(endpoint, withSettings) }

// stay are the endpoints of was that now has too. Not every node may have a
// transport that this package doesn't know: it doesn't stand in for others.
func stay(was, now []string) []string {
	same := slices.DeleteFunc(slices.Clone(was), func(e string) bool { return !slices.Contains(now, e) })
	if slices.ContainsFunc(was, known) && !slices.ContainsFunc(same, known) {
		return nil
	}
	return same
}

// tried are the endpoints that from dials to at.
func (m *mapShape) tried(from, to string) []string {
	if some, ok := m.Tried[from+" "+to]; ok {
		return some
	}
	return m.Nodes[to].Endpoints
}

func (m *mapShape) wellFormed() bool {
	return m == nil || !slices.ContainsFunc(m.Paths, func(p []string) bool { return len(p) < 2 })
}

func (m *mapShape) hasPath(path []string) bool {
	back := slices.Clone(path)
	slices.Reverse(back)
	return slices.ContainsFunc(m.Paths, func(p []string) bool { return slices.Equal(p, path) || slices.Equal(p, back) })
}

func (m *mapShape) hasName(name string) bool {
	for _, n := range m.Nodes {
		if n.Name == name {
			return true
		}
	}
	return false
}

// change is why a path doesn't work between nodes on two maps in a row.
type change struct{ what, instead string }

// breaks returns nil if a map can travel over m's path whichever of the two maps
// each of its nodes has.
func (m *mapShape) breaks(next *mapShape, path []string) *change {
	for _, id := range path {
		if _, ok := next.Nodes[id]; ok {
			continue
		}
		name := m.Nodes[id].Name
		if next.hasName(name) {
			return &change{name + " gets new keys", "keep its keys, or bring this map by hand"}
		}
		return &change{name + " leaves the spec", "keep it in this map beside what replaces it, remove it in the next map"}
	}
	// Nodes ask each other for maps at their IPv4 addresses in the space.
	for _, id := range []string{path[0], path[len(path)-1]} {
		if was := m.Nodes[id]; was.IPv4 != next.Nodes[id].IPv4 {
			return &change{was.Name + "'s address in the space changes", fmt.Sprintf("keep ipv4: %v for it: the space's ipv4 network has to contain that, as %v does", was.IPv4, netmap.CGNAT)}
		}
	}
	for i := 1; i < len(path); i++ {
		from, to := path[i-1], path[i]
		if !slices.Contains(m.Dials, from+" "+to) {
			from, to = to, from
		}
		was, now := m.Nodes[to], next.Nodes[to]
		if slices.Contains(next.Dials, to+" "+from) {
			return &change{fmt.Sprintf("%s dials %s now, not the other way round", was.Name, m.Nodes[from].Name),
				fmt.Sprintf("keep %s before %s in the spec", m.Nodes[from].Name, was.Name)}
		}
		same := stay(m.tried(from, to), next.tried(from, to))
		if len(same) == 0 && len(stay(was.Endpoints, now.Endpoints)) > 0 {
			return &change{fmt.Sprintf("no transport between %s and %s stays on", m.Nodes[from].Name, was.Name),
				"keep one that works now on, switch it off in the next map"}
		}
		if len(same) == 0 && !slices.ContainsFunc(m.tried(from, to), known) {
			return &change{was.Name + "'s only transport gets another address or other settings", "add an endpoint of another transport, change this one in the next map"}
		}
		if len(same) == 0 {
			return &change{was.Name + "'s address changes", "keep the old address too, remove it in the next map"}
		}
		namesFit := knowsAsked(was, now) && knowsAsked(now, was)
		works := func(e string) bool { return namesFit || !strings.HasPrefix(e, linksettings.Reality+"://") }
		if !slices.ContainsFunc(same, works) {
			return &change{was.Name + "'s reality server name changes",
				"add the new name after the old one, put it first in the next map, remove the old one in the map after"}
		}
	}
	if !next.hasPath(path) {
		return &change{fmt.Sprintf("%s and %s have no path to each other any more", m.Nodes[path[0]].Name, m.Nodes[path[len(path)-1]].Name),
			"keep the path, and a chain that uses it if it leads to an exit node, beside what replaces it, remove it in the next map"}
	}
	return nil
}

// knowsAsked: a dialer asks for the first name of its map, a listener takes any
// of its own.
func knowsAsked(dialer, listener nodeShape) bool {
	return len(dialer.ServerNames) > 0 && slices.Contains(listener.ServerNames, dialer.ServerNames[0])
}

// groups labels the nodes: those that a map can reach from each other over the
// paths have one label.
func (m *mapShape) groups(works func(path []string) bool) map[string]string {
	group := map[string]string{}
	for id := range m.Nodes {
		group[id] = id
	}
	for _, path := range m.Paths {
		a, b := group[path[0]], group[path[len(path)-1]]
		if a == b || !works(path) {
			continue
		}
		for id, g := range group {
			if g == b {
				group[id] = a
			}
		}
	}
	return group
}

// cutOff is for the map that was planned last.
func (s *Secrets) cutOff(order []string) []CutNode {
	computer := ""
	if !s.computer.IsZero() {
		computer = s.computer.String()
	}
	return s.last.cutOff(s.next, order, computer)
}

// CutNode is one that a map cuts off, why, and what to do instead.
type CutNode struct{ Name, Reason, instead string }

// cutOff returns the nodes, of those in both maps, that next would separate from
// the others: neither next nor the map after it could reach them through the
// network. Those that nothing reached before either aren't among them, nor is one that
// stays alone in the space: there is nobody to be cut off from. The maps go out from the
// computer, the admin's, which is empty where that is unknown.
func (m *mapShape) cutOff(next *mapShape, order []string, computer string) []CutNode {
	if _, stays := next.Nodes[computer]; len(next.Nodes) == 1 && (stays || computer == "") {
		return nil
	}
	was := m.groups(func([]string) bool { return true })
	now := m.groups(func(path []string) bool { return m.breaks(next, path) == nil })
	order = slices.DeleteFunc(slices.Clone(order), func(id string) bool { return now[id] == "" })

	size, hasServer := map[string]int{}, map[string]bool{}
	for _, id := range order {
		size[now[id]]++
		hasServer[now[id]] = hasServer[now[id]] || m.Nodes[id].Answers
	}
	// Of the groups that one falls into, the largest with a server is the
	// network; the rest are cut off from it.
	network := map[string]string{}
	for _, id := range order {
		if g := now[id]; hasServer[g] && size[g] > size[network[was[id]]] {
			network[was[id]] = g
		}
	}
	if network[was[computer]] == "" { // no server stays with it
		network[was[computer]] = now[computer]
	}
	alone := func(id string) bool {
		return !slices.ContainsFunc(m.Paths, func(p []string) bool { return otherEnd(p, id) != "" })
	}
	goes := func(id string) bool { return now[id] != "" && !alone(id) && now[id] != network[was[id]] }
	var cut []CutNode
	for _, id := range order {
		if goes(id) {
			cut = append(cut, m.explain(next, now, id))
		} else if alone(id) {
			cut = append(cut, m.unmet(next, id, func(to string) bool { return goes(to) && (id != computer || hasServer[network[was[to]]]) })...)
		}
	}
	return cut
}

const withOthers, keepOthers = "it is connected only through others that this map cuts off", "do what is said for those, and it stays connected too"

// unmet is a node that has only links of Meet, once next leaves it none that opens
// whichever of the two maps its ends have, or only those to nodes that go themselves.
func (m *mapShape) unmet(next *mapShape, id string, goes func(string) bool) (cut []CutNode) {
	meets := slices.ContainsFunc(m.Nostr, func(relay string) bool { return slices.Contains(next.Nostr, relay) })
	for _, dial := range m.Meet {
		to, its := strings.CutPrefix(dial, id+" ")
		switch {
		case !its:
		case !slices.Contains(next.Meet, dial):
			cut = []CutNode{{Name: m.Nodes[id].Name, Reason: "its link to " + m.Nodes[to].Name + " goes", instead: "keep the link in this map, remove it in the next map"}}
		case !meets:
			cut = []CutNode{{Name: m.Nodes[id].Name, Reason: "it looks for " + m.Nodes[to].Name + " at Nostr relays that the space has no more", instead: "keep one of them, remove it in the next map"}}
		case goes(to):
			cut = []CutNode{{Name: m.Nodes[id].Name, Reason: withOthers, instead: keepOthers}}
		default:
			return nil
		}
	}
	return cut
}

func (m *mapShape) explain(next *mapShape, now map[string]string, id string) CutNode {
	c := CutNode{Name: m.Nodes[id].Name, Reason: withOthers, instead: keepOthers}
	var servers []string
	var why *change
	for _, path := range m.Paths {
		peer := otherEnd(path, id)
		if peer == "" {
			continue
		}
		if m.Nodes[peer].Answers && !slices.Contains(servers, m.Nodes[peer].Name) {
			servers = append(servers, m.Nodes[peer].Name)
		}
		if why == nil && now[peer] != now[id] {
			why = m.breaks(next, path)
		}
	}
	if why == nil {
		return c
	}
	c.Reason, c.instead = why.what, why.instead
	if !m.Nodes[id].Answers && len(servers) == 1 {
		c.Reason = servers[0] + " is its only server, and " + c.Reason
	}
	return c
}

// otherEnd is empty if id isn't an end of path.
func otherEnd(path []string, id string) string {
	switch id {
	case path[0]:
		return path[len(path)-1]
	case path[len(path)-1]:
		return path[0]
	}
	return ""
}

func cutOffError(cut []CutNode) error {
	width := 0
	for _, c := range cut {
		width = max(width, len(c.Name))
	}
	var b strings.Builder
	b.WriteString("this map would cut off:\n")
	for _, c := range cut {
		fmt.Fprintf(&b, "  %-*s   %s\n", width, c.Name, c.Reason)
		fmt.Fprintf(&b, "  %-*s   %s\n", width, "", c.instead)
	}
	b.WriteString("no map was written; tpol-admin map build -force writes it, and they need it by hand then")
	return &Refusal{Err: errors.New(b.String())}
}
