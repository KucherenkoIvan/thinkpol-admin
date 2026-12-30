package devmap

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/linksettings"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

// Device is a member's machine to add to a spec, connected to one server.
type Device struct {
	Name, Server string
	// LAN: a path to every other node whose lan is on, through the
	// server, and through a second one if the device isn't connected to the first.
	// Tunnel: the space's rules, with paths to the exit nodes they use.
	LAN, Tunnel bool
	// Exit is the server its traffic leaves from; empty: the space's.
	Exit string
}

func (s *Spec) node(name string) int {
	return slices.IndexFunc(s.Nodes, func(n Node) bool { return n.Name == name })
}

// AddDevice returns s with d added to its text, and nothing else changed. It
// also returns the devices d has no way to.
func (s *Spec) AddDevice(d Device) (_ *Spec, unreachable []string, err error) {
	server := s.node(d.Server)
	switch {
	case s.node(d.Name) >= 0:
		return nil, nil, fmt.Errorf("%s: has a node %s already", s.File, d.Name)
	case server < 0:
		return nil, nil, fmt.Errorf("%s: has no server %s", s.File, d.Server)
	case keyfile.CheckName(d.Name) != nil:
		return nil, nil, keyfile.CheckName(d.Name)
	}
	node := []string{"name: " + d.Name}
	p2p := len(s.Nodes[server].Endpoints) == 0
	if p2p && s.SwitchDefaults["ingress"] {
		node = append(node, "ingress: false") // so that it dials
	}
	var paths []string
	addPaths := func(to int) bool {
		ways := s.ways(server, to)
		for _, way := range ways {
			paths = append(paths, s.pathText(append([]int{server}, way...), d.Name))
		}
		return len(ways) > 0
	}
	paths = append(paths, s.pathText([]int{server}, d.Name))
	if !d.LAN {
		node = append(node, "lan: false")
	}
	if !d.Tunnel {
		node = append(node, "tunnel: false")
	} else {
		settings, exits, err := s.tunnelNeeds(server, d.Exit)
		if err != nil {
			return nil, nil, err
		}
		node = append(node, settings...)
		if exit := s.unreached(server, exits); exit != "" {
			return nil, nil, fmt.Errorf("%s: no way from %s to the exit node %s", s.File, d.Server, exit)
		}
		for _, exit := range exits {
			if s.Nodes[exit].RunsClosedOff() { // to a member's machine the map has the way (withPathsToExits)
				addPaths(exit)
			}
		}
	}
	for i, n := range s.Nodes {
		if d.LAN && n.LAN && i != server && !addPaths(i) {
			unreachable = append(unreachable, n.Name)
		}
	}
	out, err := s.edit(func(t *specText) {
		if d.Tunnel && d.Exit != "" {
			s.addChain(t, d.Exit)
		}
		t.insert(len(s.Nodes), node, "nodes")
		for i, path := range paths {
			t.insert(s.lines()+i, []string{path}, "paths")
		}
		if p2p {
			t.insert(len(s.Orders), []string{"between: [" + d.Name + ", " + d.Server + "]", "transports: [" + linksettings.P2P + "]"}, "links")
		}
	})
	if err != nil {
		return nil, nil, fmt.Errorf("with %s added: %w", d.Name, err)
	}
	return out, unreachable, nil
}

// NoWayOut is an exit node that the tunnel of a device at a server needs, with this exit
// for its own, and that it can't have from there. Empty: AddDevice finds them all.
func (s *Spec) NoWayOut(server, exit string) string {
	at := s.node(server)
	if !s.Nodes[s.node(exit)].Egress {
		return exit
	}
	_, exits, _ := s.tunnelNeeds(at, exit) // only without an exit is there an error
	return s.unreached(at, exits)
}

func (s *Spec) unreached(server int, exits []int) string {
	for _, exit := range exits {
		if len(s.ways(server, exit)) == 0 {
			return s.Nodes[exit].Name
		}
	}
	return ""
}

// tunnelNeeds are the settings and the exit nodes, the server left out, that the
// space's rules ask of a device connected to server, with an exit of its own or
// none.
func (s *Spec) tunnelNeeds(server int, exit string) (settings []string, exits []int, err error) {
	dev, chains := Node{Switches: netmap.Switches{Tunnel: true}}, s
	if exit != "" {
		dev.Exit = s.chainTo(exit)
		if with := *s; !slices.ContainsFunc(s.Chains, func(ch Chain) bool { return ch.Name == dev.Exit }) {
			with.Chains = append(slices.Clone(s.Chains), Chain{Name: dev.Exit, ExitNode: s.node(exit)})
			chains = &with
		}
		if dev.Exit == s.DefaultChain() {
			dev.Exit = ""
		} else {
			settings = append(settings, "exit: "+dev.Exit)
		}
	}
	if s.Presets.Chain == "" && s.DefaultChain() == "" && dev.Exit == "" {
		return nil, nil, fmt.Errorf("%s: the space has no default exit (a rule default -> chain:<name>), so the tunnel leads nowhere", s.File)
	}
	if lists := s.neededLists(); len(lists) > 0 {
		settings = append(settings, "lists: ["+strings.Join(lists, ", ")+"]")
	}
	serverIsExit := false
	for _, ch := range chains.chainsOf(dev) {
		serverIsExit = serverIsExit || ch.ExitNode == server
		if ch.ExitNode != server && !slices.Contains(exits, ch.ExitNode) {
			exits = append(exits, ch.ExitNode)
		}
	}
	// A device's paths to an exit node it gets no chain of are left out of the map,
	// and it needs its server's for the map itself.
	if i := slices.IndexFunc(s.Chains, func(ch Chain) bool { return ch.ExitNode == server }); i >= 0 && !serverIsExit {
		settings = append(settings, "chains: ["+s.Chains[i].Name+"]")
	}
	return settings, exits, nil
}

// neededLists are those that the rules and presets name.
func (s *Spec) neededLists() []string {
	lists := map[string]bool{}
	if s.Presets.Domestic != "" {
		lists[s.Presets.Domestic] = true
	}
	for _, r := range s.Rules {
		if r.Match.NamesAList() {
			lists[r.Match.Value] = true
		}
	}
	return slices.Sorted(maps.Keys(lists))
}

// ways are the hops from a server to a node, itself last. Where the server sends
// packets for the node already, all of those ways: it drops them on any other.
func (s *Spec) ways(from, to int) [][]int {
	if ways := s.directWays(from, to); len(ways) > 0 || !s.Nodes[from].Relay {
		return ways
	}
	var shortest [][]int
	for i := range s.Nodes {
		if i == to || !s.linked(from, i) {
			continue
		}
		var ways [][]int
		for _, way := range s.directWays(i, to) {
			if !slices.Contains(way, from) {
				ways = append(ways, append([]int{i}, way...))
			}
		}
		if len(ways) > 0 && (shortest == nil || len(ways[0]) < len(shortest[0])) {
			shortest = ways
		}
	}
	return shortest
}

func (s *Spec) directWays(from, to int) [][]int {
	if !s.Nodes[from].Relay {
		return nil
	}
	var ways [][]int
	for _, p := range s.Paths {
		back := slices.Clone(p.Nodes)
		slices.Reverse(back)
		for _, nodes := range [][]int{p.Nodes, back} {
			i := slices.Index(nodes, from)
			if i < 1 || nodes[len(nodes)-1] != to {
				continue
			}
			way := nodes[i+1:]
			if !slices.ContainsFunc(ways, func(w []int) bool { return slices.Equal(w, way) }) {
				ways = append(ways, way)
			}
		}
	}
	if len(ways) == 0 && s.linked(from, to) {
		ways = [][]int{{to}}
	}
	return ways
}

func (s *Spec) linked(a, b int) bool {
	return slices.ContainsFunc(s.Paths, func(p Path) bool {
		i, j := slices.Index(p.Nodes, a), slices.Index(p.Nodes, b)
		return i >= 0 && j >= 0 && (i-j == 1 || j-i == 1)
	})
}

func lookupIn(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) { v, ok := vars[name]; return v, ok }
}
