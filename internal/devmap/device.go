package devmap

import (
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

// Device is a machine to add to a spec, connected to one server.
type Device struct {
	Name, Server string
	// Overlay: a path to every other device whose overlay is on, through the
	// server, and through a second one if the device isn't connected to the first.
	// Tunnel: the space's rules, with paths to the exits they use.
	Overlay, Tunnel bool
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
	node := []string{"name: " + d.Name, "kind: device"}
	paths := [][]string{{"[" + d.Name + ", " + d.Server + "]"}}
	addPaths := func(to int) bool {
		ways := s.ways(server, to)
		for _, way := range ways {
			hops := []string{d.Name, d.Server}
			for _, n := range way {
				hops = append(hops, s.Nodes[n].Name)
			}
			paths = append(paths, []string{"[" + strings.Join(hops, ", ") + "]"})
		}
		return len(ways) > 0
	}
	if !d.Overlay {
		node = append(node, "overlay: false")
	}
	if !d.Tunnel {
		node = append(node, "tunnel: false")
	} else {
		settings, exits, err := s.tunnelNeeds(server)
		if err != nil {
			return nil, nil, err
		}
		node = append(node, settings...)
		for _, exit := range exits {
			if !addPaths(exit) {
				return nil, nil, fmt.Errorf("%s: no way from %s to the exit %s", s.File, d.Server, s.Nodes[exit].Name)
			}
		}
	}
	for i, n := range s.Nodes {
		if d.Overlay && n.Kind == netmap.NodeDevice && !n.OverlayOff && !addPaths(i) {
			unreachable = append(unreachable, n.Name)
		}
	}
	text, err := insertItems(s.Source, "nodes", [][]string{node})
	if err == nil {
		text, err = insertItems(text, "paths", paths)
	}
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", s.File, err)
	}
	out, err := ParseSpec(s.File, []byte(text), lookupIn(s.Vars))
	if err != nil {
		return nil, nil, fmt.Errorf("with %s added: %w", d.Name, err)
	}
	for i := range out.Lists {
		out.Lists[i].Ref = s.Lists[i].Ref
	}
	return out, unreachable, nil
}

// tunnelNeeds are the settings and the exits, the server left out, that the
// space's rules ask of a device connected to server.
func (s *Spec) tunnelNeeds(server int) (settings []string, exits []int, err error) {
	toExit := func(r netmap.Rule) bool {
		return r.Match.Kind == netmap.MatchDefault && r.Action.Kind == netmap.ActionChain
	}
	if s.Presets.Chain == "" && !slices.ContainsFunc(s.Rules, toExit) {
		return nil, nil, fmt.Errorf("%s: the space has no default exit (a rule default -> chain:<name>), so the tunnel leads nowhere", s.File)
	}
	lists := map[string]bool{}
	if s.Presets.Domestic != "" {
		lists[s.Presets.Domestic] = true
	}
	for _, r := range s.Rules {
		if r.Match.NamesAList() {
			lists[r.Match.Value] = true
		}
	}
	if len(lists) > 0 {
		settings = append(settings, "lists: ["+strings.Join(slices.Sorted(maps.Keys(lists)), ", ")+"]")
	}
	serverIsExit := false
	for _, ch := range s.chainsOf(Node{Kind: netmap.NodeDevice}) {
		serverIsExit = serverIsExit || ch.Exit == server
		if ch.Exit != server && !slices.Contains(exits, ch.Exit) {
			exits = append(exits, ch.Exit)
		}
	}
	// A device's paths to an exit it gets no chain of are left out of the map,
	// and it needs its server's for the map itself.
	if i := slices.IndexFunc(s.Chains, func(ch Chain) bool { return ch.Exit == server }); i >= 0 && !serverIsExit {
		settings = append(settings, "chains: ["+s.Chains[i].Name+"]")
	}
	return settings, exits, nil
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

// insertItems adds items, each given by its lines, to the end of the list under
// a top-level key, and leaves every other line as it is.
func insertItems(text, key string, items [][]string) (string, error) {
	file, err := parser.ParseBytes([]byte(text), 0)
	if err != nil {
		return "", err
	}
	var values []*ast.MappingValueNode
	switch body := file.Docs[0].Body.(type) {
	case *ast.MappingNode:
		values = body.Values
	case *ast.MappingValueNode:
		values = []*ast.MappingValueNode{body}
	}
	at := slices.IndexFunc(values, func(v *ast.MappingValueNode) bool { return v.Key.GetToken().Value == key })
	if at < 0 {
		return "", fmt.Errorf("no %s", key)
	}
	list, ok := values[at].Value.(*ast.SequenceNode)
	if !ok || list.IsFlowStyle {
		return "", fmt.Errorf("%s has to be a list with one item a line, each after a dash, to add to it", key)
	}
	lines := strings.Split(strings.TrimRight(text, "\r\n"), "\n")
	end := len(lines)
	if at+1 < len(values) {
		end = values[at+1].Key.GetToken().Position.Line - 1
	}
	// What is right above the next key belongs to it.
	for end > 0 && (strings.TrimSpace(lines[end-1]) == "" || strings.HasPrefix(lines[end-1], "#")) {
		end--
	}
	indent := strings.Repeat(" ", list.Start.Position.Column-1)
	var added []string
	for _, item := range items {
		for i, line := range item {
			lead := "  "
			if i == 0 {
				lead = "- "
			}
			added = append(added, indent+lead+line)
		}
	}
	return strings.Join(slices.Insert(lines, end, added...), "\n") + "\n", nil
}
