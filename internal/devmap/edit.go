package devmap

import (
	"fmt"
	"net/netip"
	"slices"
	"strings"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/linksettings"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
	"github.com/goccy/go-yaml/ast"
)

// The edits below return s with one thing changed in its text and the rest of it
// as it was. They name nodes, which must be there.

func (s *Spec) edit(change func(t *specText)) (*Spec, error) {
	t := specText{text: s.Source}
	change(&t)
	if t.err != nil {
		return nil, fmt.Errorf("%s: %w", s.File, t.err)
	}
	out, err := ParseSpec(s.File, []byte(t.text), lookupIn(s.Vars))
	if err != nil {
		return nil, err
	}
	out.outside = s.outside
	for i, l := range out.Lists {
		if was := slices.IndexFunc(s.Lists, func(o List) bool { return o.Name == l.Name && o.File == l.File }); was >= 0 {
			out.Lists[i].Ref = s.Lists[was].Ref
		}
	}
	return out, nil
}

// DefaultChain takes what no other rule names; empty if that stays outside.
func (s *Spec) DefaultChain() string {
	if len(s.Rules) == 0 {
		return ""
	}
	return s.Rules[len(s.Rules)-1].Action.Chain
}

// ExitOf is the chain that takes a device's traffic, but for what rules name.
func (s *Spec) ExitOf(n Node) string {
	switch {
	case !n.Tunnel:
		return ""
	case n.Exit != "":
		return n.Exit
	}
	return s.DefaultChain()
}

// IsSite says that a rule sends a site, and all under it, through a chain or directly.
func IsSite(r netmap.Rule) bool {
	return r.Match.Kind == netmap.MatchDomainSuffix && r.Action.Kind != netmap.ActionBlock
}

// SiteOf is a site by its name, and what else a rule sends through a chain as the
// spec writes it, e.g. domain:example.com for that name alone. It is empty for the
// default rule, the local ranges and other rules without a chain.
func SiteOf(r netmap.Rule) string {
	switch {
	case IsSite(r):
		return r.Match.Value
	case r.Action.Kind == netmap.ActionChain && r.Match.Kind != netmap.MatchDefault && r.Match.Kind != netmap.MatchLocal:
		return r.Match.String()
	}
	return ""
}

// lines is the length of the list of paths.
func (s *Spec) lines() int {
	if len(s.Paths) == 0 {
		return 0
	}
	return s.Paths[len(s.Paths)-1].Line + 1
}

func (s *Spec) pathText(nodes []int, first ...string) string {
	for _, n := range nodes {
		first = append(first, s.Nodes[n].Name)
	}
	return "[" + strings.Join(first, ", ") + "]"
}

// chainTo is the name of the chain that ends at a server, or the one to give it.
func (s *Spec) chainTo(server string) string {
	exit, name := s.node(server), server
	for _, ch := range s.Chains {
		if ch.ExitNode == exit && ch.Name == s.DefaultChain() {
			return ch.Name
		}
	}
	for _, ch := range s.Chains {
		if ch.ExitNode == exit {
			return ch.Name
		}
		if ch.Name == name {
			name += "-exit"
		}
	}
	return name
}

func (s *Spec) addChain(t *specText, server string) {
	name := s.chainTo(server)
	if !slices.ContainsFunc(s.Chains, func(ch Chain) bool { return ch.Name == name }) {
		t.insert(len(s.Chains), []string{"name: " + name, "exit_node: " + server}, "chains")
	}
}

// Rename gives the chains that are named after a node its new name too.
func (s *Spec) Rename(was, now string) (*Spec, error) {
	node := s.node(was)
	return s.edit(func(t *specText) {
		t.set(now, "nodes", node, "name")
		t.replaceNames(was, now, "paths")
		for i := range s.Orders {
			t.replaceNames(was, now, "links", i, "between")
		}
		for i, ch := range s.Chains {
			if ch.ExitNode == node {
				t.set(now, "chains", i, "exit_node")
			}
		}
		s.renameChains(t, node, was, now)
	})
}

// renameChains leaves alone a chain with a name of its own: chainTo calls one as its exit
// node, with -exit behind where that is taken. One that would get too long for a chain
// keeps the old name.
func (s *Spec) renameChains(t *specText, node int, was, now string) {
	taken := map[string]bool{}
	for _, ch := range s.Chains {
		taken[ch.Name] = true
	}
	for i, ch := range s.Chains {
		rest, after := strings.CutPrefix(ch.Name, was)
		if ch.ExitNode != node || !after || strings.ReplaceAll(rest, "-exit", "") != "" {
			continue
		}
		name := now + rest
		for taken[name] {
			name += "-exit"
		}
		if netmap.CheckChainName(name) != nil {
			continue
		}
		taken[name] = true
		t.set(name, "chains", i, "name")
		for j, r := range s.Rules {
			if r.Action.Chain != ch.Name {
				continue
			}
			r.Action.Chain = name
			text := r.String()
			_, n, _ := t.find("rules", j)
			if s, ok := n.(*ast.StringNode); ok && strings.HasSuffix(s.Value, ch.Name) { // it keeps its ${NAME}s
				text = strings.TrimSuffix(s.Value, ch.Name) + name
			}
			t.set(text, "rules", j)
		}
		if s.Presets.Chain == ch.Name {
			t.set(name, "presets", "chain")
		}
		for j := range s.Nodes {
			t.replaceChain(ch.Name, name, j)
		}
	}
}

func (t *specText) replaceChain(was, now string, node int) {
	for _, field := range []string{"exit", "chains", "exits"} {
		t.replaceNames(was, now, "nodes", node, field)
	}
}

// Remove takes out what needs the node too: its paths, and the sites that go
// through it. What else went through it goes as if it named no chain.
func (s *Spec) Remove(name string) (*Spec, error) {
	node := s.node(name)
	goes := func(chain string) bool {
		return slices.ContainsFunc(s.Chains, func(ch Chain) bool { return ch.Name == chain && ch.ExitNode == node })
	}
	for _, r := range s.Rules {
		if goes(r.Action.Chain) && SiteOf(r) == "" && r.Match.Kind != netmap.MatchDefault {
			return nil, fmt.Errorf("%s: the rule %s goes through %s", s.File, r, name)
		}
	}
	return s.edit(func(t *specText) {
		s.removePaths(t, func(p Path) bool { return slices.Contains(p.Nodes, node) })
		for i, o := range slices.Backward(s.Orders) {
			if slices.Contains(o.Between[:], node) {
				t.remove("links", i)
			}
		}
		for i, r := range slices.Backward(s.Rules) {
			if goes(r.Action.Chain) && SiteOf(r) != "" {
				t.remove("rules", i)
			} else if goes(r.Action.Chain) {
				t.set("default -> direct", "rules", i)
			}
		}
		if goes(s.Presets.Chain) && s.Presets.Domestic == "" {
			t.remove("presets")
		} else if goes(s.Presets.Chain) {
			t.remove("presets", "chain")
		}
		for i, n := range s.Nodes {
			if goes(n.Exit) {
				t.remove("nodes", i, "exit")
			}
			for field, chains := range map[string][]int{"chains": n.Chains, "exits": n.Exits} {
				for j, ch := range slices.Backward(chains) {
					if goes(s.Chains[ch].Name) {
						t.remove("nodes", i, field, j)
					}
				}
			}
		}
		for i, ch := range slices.Backward(s.Chains) {
			if ch.ExitNode == node {
				t.remove("chains", i)
			}
		}
		t.remove("nodes", node)
	})
}

// removePaths leaves the rest of a line that stands for several paths.
func (s *Spec) removePaths(t *specText, gone func(Path) bool) {
	for line := s.lines() - 1; line >= 0; line-- {
		paths := slices.DeleteFunc(slices.Clone(s.Paths), func(p Path) bool { return p.Line != line })
		left := slices.DeleteFunc(slices.Clone(paths), gone)
		if len(left) == len(paths) {
			continue
		}
		if len(left) == 0 {
			t.remove("paths", line)
			continue
		}
		if place := oneMember(paths, gone); place != nil {
			t.remove(append([]any{"paths", line}, place...)...)
		} else if t.err == nil {
			t.err = fmt.Errorf("the path on line %d stands for several, take the one out there", paths[0].Pos.Line)
		}
	}
}

// oneMember is where the one node is written that all paths to go have, and no
// other.
func oneMember(paths []Path, gone func(Path) bool) []any {
	for hop := range paths[0].Nodes {
		var members []int
		for _, p := range paths {
			if !slices.Contains(members, p.Nodes[hop]) {
				members = append(members, p.Nodes[hop])
			}
		}
		for i, m := range members {
			if slices.ContainsFunc(paths, func(p Path) bool { return gone(p) != (p.Nodes[hop] == m) }) {
				continue
			}
			if paths[0].Fastest && hop == 1 {
				return []any{hop, "fastest", i}
			}
			return []any{hop, i}
		}
	}
	return nil
}

// CopyNode brings a node over from another spec, without its paths. now has the names here
// of the nodes there: a chain that goes by another name here is found by its exit node.
func (s *Spec) CopyNode(from *Spec, name string, now map[string]string) (*Spec, error) {
	old := specText{text: from.Source}
	for _, ch := range from.Chains {
		exit := now[from.Nodes[ch.ExitNode].Name]
		if exit != "" && !slices.ContainsFunc(s.Chains, func(o Chain) bool { return o.Name == ch.Name }) {
			old.replaceChain(ch.Name, s.chainTo(exit), from.node(name))
		}
	}
	lines := old.item("nodes", from.node(name))
	if old.err != nil {
		return nil, fmt.Errorf("%s: %w", from.File, old.err)
	}
	with := *s
	with.Vars = map[string]string{}
	for _, vars := range []map[string]string{from.Vars, s.Vars} {
		for k, v := range vars {
			with.Vars[k] = v
		}
	}
	return with.edit(func(t *specText) { t.insert(len(s.Nodes), lines, "nodes") })
}

// Listening is where a node with ingress is reached, and the site that its reality
// endpoints look like.
type Listening struct {
	Endpoints  []Address
	Target     netip.AddrPort
	ServerName string
}

// fields are as the spec has them; quoted, since an IPv6 address has brackets.
func (l Listening) fields() (names, values []string) {
	var endpoints []string
	reality := false
	for _, a := range l.Endpoints {
		endpoints = append(endpoints, `"`+a.String()+`"`)
		reality = reality || a.Transport == linksettings.Reality
	}
	if endpoints != nil {
		names, values = []string{"endpoints"}, []string{"[" + strings.Join(endpoints, ", ") + "]"}
	}
	if reality {
		names = append(names, "reality")
		values = append(values, fmt.Sprintf(`{target: "%s", server_names: [%s]}`, l.Target, l.ServerName))
	}
	return names, values
}

// AddNode adds one that isn't linked to anything yet.
func (s *Spec) AddNode(name string, on netmap.Switches, l Listening) (*Spec, error) {
	if err := keyfile.CheckName(name); err != nil {
		return nil, err
	}
	item := []string{"name: " + name}
	if !on.LAN {
		item = append(item, "lan: false")
	}
	if !on.Tunnel {
		item = append(item, "tunnel: false")
	}
	fields, values := l.fields()
	for i, field := range fields {
		item = append(item, field+": "+values[i])
	}
	for _, o := range granted(on) {
		if o.on {
			item = append(item, o.field+": true")
		}
	}
	return s.edit(func(t *specText) { t.insert(len(s.Nodes), item, "nodes") })
}

type grantedSwitch struct {
	field string
	on    bool
}

func granted(s netmap.Switches) []grantedSwitch {
	return []grantedSwitch{{"ingress", s.Ingress}, {"relay", s.Relay}, {"egress", s.Egress}}
}

// SetSwitches changes all but tunnel, which goes with the exit; a node listens where it has
// ingress.
func (s *Spec) SetSwitches(name string, now netmap.Switches, l Listening) (*Spec, error) {
	node := s.node(name)
	n := s.Nodes[node]
	return s.edit(func(t *specText) {
		for i, was := range granted(n.Switches) {
			if o := granted(now)[i]; o.on && !was.on {
				t.put(o.field, "true", "nodes", node)
			} else if was.on && !o.on {
				t.remove("nodes", node, o.field)
			}
		}
		if now.LAN && !n.LAN {
			t.drop("lan", "nodes", node)
		} else if n.LAN && !now.LAN {
			t.put("lan", "false", "nodes", node)
		}
		if n.Ingress && !now.Ingress {
			for _, field := range []string{"endpoints", "reality", "listen"} {
				t.drop(field, "nodes", node)
			}
		} else if now.Ingress && !n.Ingress && len(n.Endpoints) == 0 {
			fields, values := l.fields()
			for i, field := range fields {
				t.put(field, values[i], "nodes", node)
			}
		}
	})
}

// SetEndpoints sets those of the transports known here; the others stay where they are.
func (s *Spec) SetEndpoints(server string, now []Address) (*Spec, error) {
	node := s.node(server)
	was := s.Nodes[node].Endpoints
	for i, a := range was {
		if !a.Known() {
			now = slices.Insert(slices.Clone(now), min(i, len(now)), a)
		}
	}
	return s.edit(func(t *specText) {
		if len(was) == len(now) {
			for i := range was {
				if was[i] != now[i] {
					t.set(now[i].String(), "nodes", node, "endpoints", i)
				}
			}
			return
		}
		for i, a := range slices.Backward(was) {
			if !slices.Contains(now, a) {
				t.remove("nodes", node, "endpoints", i)
			}
		}
		for i, a := range now {
			if !slices.Contains(was, a) {
				t.insert(i, []string{a.String()}, "nodes", node, "endpoints")
			}
		}
	})
}

// Link connects a node to a server, and gives a device a way through it to
// everything it has a way to.
func (s *Spec) Link(node, server string) (*Spec, error) {
	a, b := s.node(node), s.node(server)
	out, err := s.addPath([]int{a, b})
	if err != nil || s.Nodes[a].RunsClosedOff() {
		return out, err
	}
	var peers []int
	for _, p := range s.Paths {
		if peer := p.otherEnd(a); peer >= 0 && peer != b && !slices.Contains(peers, peer) {
			peers = append(peers, peer)
		}
	}
	for _, peer := range peers {
		for _, way := range s.ways(b, peer) {
			next, err := out.addPath(append([]int{a, b}, way...))
			if err != nil {
				continue // one that goes past this device
			}
			if _, err := next.routes(); err == nil {
				out = next
			}
		}
	}
	return out, nil
}

func (s *Spec) addPath(nodes []int) (*Spec, error) {
	return s.edit(func(t *specText) { t.insert(s.lines(), []string{s.pathText(nodes)}, "paths") })
}

// otherEnd is -1 if node isn't an end.
func (p Path) otherEnd(node int) int {
	switch first, last := p.Nodes[0], p.Nodes[len(p.Nodes)-1]; node {
	case first:
		return last
	case last:
		return first
	}
	return -1
}

// pathTo says that a path ends at both.
func (s *Spec) pathTo(node, other int) bool {
	return slices.ContainsFunc(s.Paths, func(p Path) bool { return p.otherEnd(node) == other })
}

func (s *Spec) Unlink(node, other string) (*Spec, error) {
	a, b := s.node(node), s.node(other)
	return s.edit(func(t *specText) {
		for i, o := range slices.Backward(s.Orders) {
			if o.Between == [2]int{a, b} || o.Between == [2]int{b, a} {
				t.remove("links", i)
			}
		}
		s.removePaths(t, func(p Path) bool {
			i, j := slices.Index(p.Nodes, a), slices.Index(p.Nodes, b)
			return i >= 0 && j >= 0 && (i-j == 1 || j-i == 1)
		})
	})
}

// Reach adds the ways from a device to a node, through each one the device is
// linked to, if it has none.
func (s *Spec) Reach(device, node string) (*Spec, error) {
	from, to := s.node(device), s.node(node)
	if s.pathTo(from, to) {
		return s, nil
	}
	out, found := s, false
	for _, nodes := range s.pathsTo(from, to) {
		next, err := out.addPath(nodes)
		if err != nil {
			return nil, err
		}
		if _, err := next.routes(); err == nil {
			out, found = next, true
		}
	}
	if !found {
		return nil, noWay(device, node)
	}
	return out, nil
}

func noWay(device, node string) error { return fmt.Errorf("no way from %s to %s", device, node) }

// pathsTo are those from a node to another: their link, and through each node it is linked to
// that relays.
func (s *Spec) pathsTo(from, to int) (paths [][]int) {
	for i := range s.Nodes {
		if !s.linked(from, i) {
			continue
		}
		ways := s.ways(i, to)
		if i == to {
			ways = [][]int{nil}
		}
		for _, way := range ways {
			if !slices.Contains(way, from) {
				paths = append(paths, append([]int{from, i}, way...))
			}
		}
	}
	return paths
}

// ReachExit is Reach for a device that goes out through exit. To a member's machine the map
// has a way of its own, and a path in the spec would say that the two talk.
func (s *Spec) ReachExit(device, exit string) (*Spec, error) {
	from, to := s.node(device), s.node(exit)
	if s.Nodes[to].RunsClosedOff() {
		return s.Reach(device, exit)
	}
	if from != to && !s.withPathsToExits().pathTo(from, to) {
		return nil, noWay(device, exit)
	}
	return s, nil
}

// SetExit sends a device's traffic out through a server, or with an empty one
// past the space.
func (s *Spec) SetExit(device, server string) (*Spec, error) {
	node := s.node(device)
	n := s.Nodes[node]
	out, err := s.edit(func(t *specText) {
		if n.Exit != "" {
			t.remove("nodes", node, "exit")
		}
		if server == "" {
			if s.DefaultChain() != "" {
				t.put("tunnel", "false", "nodes", node)
			}
			return
		}
		if !n.Tunnel {
			t.remove("nodes", node, "tunnel")
		}
		s.addChain(t, server)
		if chain := s.chainTo(server); chain != s.DefaultChain() {
			t.put("exit", chain, "nodes", node)
		}
		s.giveLists(t, node)
	})
	if err != nil || server == "" || s.alone(node) {
		return out, err
	}
	return out.ReachExit(device, server)
}

// alone says that no path has the node: nothing goes anywhere from it.
func (s *Spec) alone(node int) bool {
	return !slices.ContainsFunc(s.Paths, func(p Path) bool { return slices.Contains(p.Nodes, node) })
}

// KeepLinks has the devices keep their paths to linked exit nodes they have
// no use for, which the map leaves out otherwise (withNeededPaths): in it an exit
// can be changed without cutting the device off, and thinkpol answers only about
// servers that this machine has a path to. A path that the live map leaves out
// already stays so. names are the live spec's for the nodes here. A chain that a
// device has no path to the exit node of any more goes, also from those its member may
// pick: no map could be built.
func (s *Spec) KeepLinks(live *Spec, names map[string]string) (*Spec, error) {
	bare := *s
	bare.Nodes = slices.Clone(s.Nodes)
	for i := range bare.Nodes {
		bare.Nodes[i].Chains = nil
	}
	liveMapped, withExits := live.withNeededPaths(), s.withPathsToExits()
	out := s
	for i, n := range s.Nodes {
		if n.RunsClosedOff() {
			continue
		}
		was := live.node(names[n.Name])
		var keep, now, seen []string
		for c, ch := range s.Chains {
			exit := s.Nodes[ch.ExitNode].Name
			has := slices.Contains(n.Chains, c)
			if has {
				now = append(now, ch.Name)
			}
			used := !n.Tunnel || slices.ContainsFunc(bare.chainsOf(bare.Nodes[i]), func(o Chain) bool { return o.ExitNode == ch.ExitNode })
			dropped := !used && s.Nodes[ch.ExitNode].RunsClosedOff() && !slices.Contains(seen, exit) && s.linked(i, ch.ExitNode)
			if there := live.node(names[exit]); dropped && was >= 0 && there >= 0 {
				dropped = !live.pathTo(was, there) || liveMapped.pathTo(was, there)
			}
			seen = append(seen, exit)
			if withExits.pathTo(i, ch.ExitNode) && (has || dropped) {
				keep = append(keep, ch.Name)
			}
		}
		var err error
		for j, c := range slices.Backward(n.Exits) {
			if !n.Tunnel || withExits.pathTo(i, s.Chains[c].ExitNode) {
				continue
			}
			if out, err = out.edit(func(t *specText) { t.remove("nodes", i, "exits", j) }); err != nil {
				return nil, err
			}
		}
		if slices.Equal(keep, now) {
			continue
		}
		if out, err = out.edit(func(t *specText) {
			if now != nil {
				t.remove("nodes", i, "chains")
			}
		}); err != nil {
			return nil, err
		}
		if out, err = out.edit(func(t *specText) {
			if keep != nil {
				t.put("chains", "["+strings.Join(keep, ", ")+"]", "nodes", i)
			}
		}); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// giveLists adds the lists that a device's rules need.
func (s *Spec) giveLists(t *specText, node int) {
	var missing []string
	has := s.Nodes[node].Lists
	for _, l := range s.neededLists() {
		if !slices.ContainsFunc(has, func(i int) bool { return s.Lists[i].Name == l }) {
			missing = append(missing, l)
		}
	}
	if len(missing) > 0 && len(has) == 0 {
		t.put("lists", "["+strings.Join(missing, ", ")+"]", "nodes", node)
		return
	}
	for i, l := range missing {
		t.insert(len(has)+i, []string{l}, "nodes", node, "lists")
	}
}

// meets says whether a connection to the site may match the rule, and whether only
// one to a name under it does.
func meets(r netmap.Rule, site string) (covers, under bool) {
	switch r.Match.Kind {
	case netmap.MatchCIDR, netmap.MatchGeoIP:
		return true, false
	case netmap.MatchDomain:
		return r.Match.Value == site, strings.HasSuffix(r.Match.Value, "."+site)
	case netmap.MatchDomainSuffix:
		return strings.HasSuffix("."+site, "."+r.Match.Value), strings.HasSuffix(r.Match.Value, "."+site)
	}
	return false, false
}

// Before are the rules in front of the i-th, a site's, that have a say in it.
func (s *Spec) Before(i int) (rules []string) {
	for _, r := range s.Rules[:i] {
		if covers, under := meets(r, s.Rules[i].Match.Value); covers || under {
			rules = append(rules, r.String())
		}
	}
	return rules
}

// SetSite sends a site through a server for every device whose tunnel is on, or
// with an empty one directly. The site is one of SiteOf. The first rule that matches
// wins: it goes in front of those that cover it, and behind those for a name under it. It
// is refused if that is behind a rule for the site's name alone.
func (s *Spec) SetSite(site, server string) (*Spec, error) {
	at, to, covered, hidden, named, late := -1, 0, false, false, false, false
	for i, r := range s.Rules {
		if SiteOf(r) == site {
			if at = i; !covered || !IsSite(r) {
				to = i
			}
			break
		}
		covers, under := meets(r, site)
		if !hidden && (under || IsSite(r) && !covers && !covered) {
			to, covered, late = i+1, false, named
		}
		covered = covered || covers
		hidden = hidden || covers && r.Match.Kind == netmap.MatchDomainSuffix
		named = named || covers && r.Match.Kind == netmap.MatchDomain
	}
	match := "domain-suffix:" + site
	if at >= 0 {
		match = s.Rules[at].Match.String()
	}
	if late || at < 0 && strings.Contains(site, ":") {
		return nil, fmt.Errorf("add %s in %s: its place among the rules counts", site, s.File)
	}
	out, err := s.edit(func(t *specText) {
		rule := match + " -> direct"
		if server != "" {
			s.addChain(t, server)
			rule = match + " -> chain:" + s.chainTo(server)
		}
		if at == to {
			t.set(rule, "rules", at)
			return
		}
		if at >= 0 {
			rule += t.behind("rules", at)
			t.remove("rules", at)
		}
		if len(s.Rules) == 0 {
			t.insert(0, []string{"default -> direct"}, "rules")
		}
		t.insert(to, []string{rule}, "rules")
	})
	for i, n := range s.Nodes {
		if err == nil && server != "" && n.Tunnel && !s.alone(i) {
			out, err = out.ReachExit(n.Name, server)
		}
	}
	return out, err
}

// RemoveSite leaves it to the other rules.
func (s *Spec) RemoveSite(site string) (*Spec, error) {
	return s.edit(func(t *specText) {
		for i, r := range slices.Backward(s.Rules) {
			if SiteOf(r) == site {
				t.remove("rules", i)
			}
		}
	})
}

func (s *Spec) SetTalk(device, other string, on bool) (*Spec, error) {
	a, b := s.node(device), s.node(other)
	if !on {
		return s.edit(func(t *specText) { s.removePaths(t, func(p Path) bool { return p.otherEnd(a) == b }) })
	}
	out, err := s.edit(func(t *specText) {
		for _, i := range []int{a, b} {
			if !s.Nodes[i].LAN {
				t.remove("nodes", i, "lan")
			}
		}
	})
	if err != nil {
		return nil, err
	}
	return out.Reach(device, other)
}

// orderAt has -1 for a link that has none.
func (s *Spec) orderAt(node, other string) (between []int, at int) {
	between = []int{s.node(node), s.node(other)}
	return between, slices.IndexFunc(s.Orders, func(o Order) bool {
		return slices.Contains(o.Between[:], between[0]) && slices.Contains(o.Between[:], between[1])
	})
}

// SetSuspend takes "true", "false", or nothing for as the nodes say.
func (s *Spec) SetSuspend(node, other, suspend string) (*Spec, error) {
	between, at := s.orderAt(node, other)
	return s.edit(func(t *specText) {
		switch {
		case at < 0 && suspend != "":
			t.insert(len(s.Orders), []string{"between: " + s.pathText(between), "suspend: " + suspend}, "links")
		case at < 0:
		case suspend != "":
			t.put("suspend", suspend, "links", at)
		case len(s.Orders[at].Transports) == 0:
			t.remove("links", at)
		default:
			t.drop("suspend", "links", at)
		}
	})
}

// SetTransports takes those that a link tries, in this order. A fallback stays one
// unless it now comes before one that isn't, and what is new behind it becomes one.
func (s *Spec) SetTransports(node, other string, order []string) (*Spec, error) {
	between, at := s.orderAt(node, other)
	links, err := Links(s)
	if err != nil {
		return nil, err
	}
	link := links[slices.IndexFunc(links, func(l Link) bool { return slices.Contains(between, l.From) && slices.Contains(between, l.To) })]
	was, regular := s.orderOf(link), 0
	for i, name := range order {
		if slices.Contains(was.Transports, name) {
			regular = i + 1
		}
	}
	for regular < len(order) && (regular == 0 || !slices.Contains(was.Fallback, order[regular])) {
		regular++
	}
	list := func(names []string) string { return "[" + strings.Join(names, ", ") + "]" }
	return s.edit(func(t *specText) {
		switch usual := regular == len(order) && len(was.ByEgressInterface) == 0 && slices.Equal(order, s.Nodes[link.To].transports()); {
		case usual && was.Suspend != nil:
			t.drop("transports", "links", at)
			t.drop("fallback", "links", at)
		case usual && at >= 0:
			t.remove("links", at)
		case usual:
		case at >= 0:
			t.put("transports", list(order[:regular]), "links", at)
			if regular < len(order) {
				t.set(list(order[regular:]), "links", at, "fallback")
			} else if len(was.Fallback) > 0 {
				t.remove("links", at, "fallback")
			}
		default:
			t.insert(len(s.Orders), []string{"between: " + s.pathText(between), "transports: " + list(order)}, "links")
		}
	})
}
