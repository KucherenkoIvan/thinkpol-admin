package devmap

import (
	_ "embed"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"

	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	"github.com/KucherenkoIvan/thinkpol-vpn/linksettings"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

// Reference is the spec format, annotated: a spec using every field.
//
//go:embed reference.yaml
var Reference string

// Spec is a validated spec (see the package doc for the format).
type Spec struct {
	File string
	// Source is the text, Vars the ${NAME}s it was read with.
	Source string
	Vars   map[string]string
	// Both are invalid when the spec leaves them to the space's own.
	IPv4Network netip.Prefix
	IPv6Network netip.Prefix
	// SpaceName makes the zones of the overlay names nodes resolve
	// (netmap.Zones); empty: no names in the map.
	SpaceName string
	// STUN (host:port) and Nostr (wss://…) are servers outside the space that help its
	// nodes find each other; empty: nobody hears of them.
	STUN, Nostr []string
	outside     netmap.Outside // their addresses, once looked up
	computer    string         // the admin's node, once Plan knows it; empty for none
	// Defaults are the space's, for a node without a value of its own (NodeDefaults).
	Defaults netmap.Defaults
	// SwitchDefaults are for a node that is added, by the switches' names in a node. No
	// node that is there changes with them.
	SwitchDefaults map[string]bool
	Nodes          []Node
	Paths          []Path
	// Rules and Presets go into the section of every node with tunnel on, each with the chains
	// it needs (chainsOf).
	Rules   []netmap.Rule
	Chains  []Chain
	Presets netmap.RulePresets
	Orders  []Order
	// Lists all go into the map's header, and into the sections of the nodes
	// that name them.
	Lists []List
}

// NewSpecText is the spec of a space that has a name at most.
func NewSpecText(name string) string {
	if name == "" {
		return "space: {}\n"
	}
	return fmt.Sprintf("space:\n  name: %q\n", name) // or a name like null is none
}

// WriteNew makes the directory too, and replaces no file.
func WriteNew(path string, data []byte) error {
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%s exists", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	s, err := stage(path, data)
	if err != nil {
		return err
	}
	defer s.discard()
	return s.commit()
}

// Order is of the transports that the link between two nodes tries; it leaves
// out those that are off.
type Order struct {
	Between    [2]int
	Transports []string
	// Fallback come after Transports; a member can't put them first.
	Fallback []string
	Pos      Pos
	// ByEgressInterface are those that the dialing node sends out by its
	// egress.interface; one that is off keeps its place here.
	ByEgressInterface []string
	Suspend           *bool // nil: as the nodes say
}

type Chain struct {
	Name string
	// ExitNode is an index into Spec.Nodes: one with egress on.
	ExitNode int
	Pos      Pos
}

type List struct {
	Name string
	// File is relative to the spec's directory unless absolute.
	File string
	Pos  Pos
	// Ref is set by ReadLists.
	Ref netmap.BlobRef
}

type Node struct {
	Name string
	netmap.Switches
	// IPv4 and IPv6 are invalid when Plan assigns them.
	IPv4, IPv6 netip.Addr
	Endpoints  []Address
	// Listeners are as written, or derived from Endpoints.
	Listeners []Address
	// Reality is set exactly when the node has reality endpoints.
	Reality *Reality
	// Lists are indexes into Spec.Lists.
	Lists []int
	// Chains are indexes into Spec.Chains: those the node gets besides the
	// ones the space's rules and presets use, while its tunnel is on.
	Chains []int
	// Exits are indexes into Spec.Chains: those that the member may pick
	// besides the usual exit.
	Exits []int
	// Exit is the chain that stands in for the default rule's and the presets';
	// empty: theirs.
	Exit string
	// LinkMTU is the MTU of the network under the node's links in IPv6
	// terms (the largest IPv6 packet it carries: an IPv4 path MTU plus
	// 20); 0 when not written. Only datagram transports (udp) budget on it.
	LinkMTU int
	// Defaults are the node's own, and only what it can use if it runs closed off.
	Defaults netmap.Defaults
	Pos      Pos
}

// RunsClosedOff goes by what the space has the node do: whether it really runs closed
// off, only its config.json says. A node with every switch off may be either, and is
// taken for a member's machine whose member turned LAN and tunnel off.
func (n Node) RunsClosedOff() bool {
	return !n.LANOrTunnel() && (n.Ingress || n.Relay || n.Egress || len(n.Listeners) > 0)
}

// sleeps: it may, as a phone does, so nobody looks for it or asks it for a map.
func (n Node) sleeps() bool { return !n.RunsClosedOff() && !n.Ingress }

// letsThrough: others get through it, so its links to its like stay open.
func (n Node) letsThrough() bool { return n.RunsClosedOff() || n.Ingress || n.Relay || n.Egress }

// Reality is what a node's reality listeners imitate. Target is the
// camouflage site; dialers ask for the first server name.
type Reality struct {
	Target      netip.AddrPort
	ServerNames []string
	Pos         Pos
}

// Address is written transport://ip:port, or {transport: name, address: ip:port,
// settings: text} for a transport this package doesn't know, which may have no
// address.
type Address struct {
	Transport string
	AddrPort  netip.AddrPort
	// Settings go into the map unread.
	Settings string
}

// String leaves the settings out: they may hold a secret.
func (a Address) String() string { return a.Transport + "://" + netmap.AddrPortString(a.AddrPort) }

// Known reports whether this package knows the transport.
func (a Address) Known() bool { return linksettings.NeedsAddress(a.Transport) }

// Path's ends are WireGuard peers of each other; the nodes in between relay.
type Path struct {
	// Line is its index in the spec's list: one with lists of nodes makes several.
	Line int
	// Nodes are indexes into Spec.Nodes; Hops are where each was written.
	Nodes []int
	Hops  []Pos
	Pos   Pos
	// Fastest: the first node picks the fastest second one.
	Fastest bool
}

// Pos is 1-based; zero when unknown.
type Pos struct{ Line, Col int }

type Error struct {
	File string
	Pos  Pos
	Msg  string
	// Err may be nil.
	Err error
}

func (e *Error) Unwrap() error { return e.Err }

// Refusal is about what was asked for, as an Error is about the spec. Any other
// error is about doing it: a disk, a file's rights, a program that doesn't answer.
type Refusal struct{ Err error }

func Refuse(format string, args ...any) error { return &Refusal{fmt.Errorf(format, args...)} }

func (r *Refusal) Error() string { return r.Err.Error() }
func (r *Refusal) Unwrap() error { return r.Err }

func (e *Error) Error() string {
	if e.Pos.Line == 0 {
		return e.File + ": " + e.Msg
	}
	return fmt.Sprintf("%s:%d:%d: %s", e.File, e.Pos.Line, e.Pos.Col, e.Msg)
}

var (
	varRefRE  = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)\}`)
	maxErrors = 20
)

// ParseSpec replaces ${NAME} in a value by lookup(NAME), so a spec can take
// addresses known only at run time. The error lists every problem found.
func ParseSpec(file string, data []byte, lookup func(string) (string, bool)) (*Spec, error) {
	var raw rawSpec
	if err := yaml.UnmarshalWithOptions(data, &raw, yaml.Strict()); err != nil {
		return nil, decodeError(file, err)
	}
	c := checker{file: file, lookup: lookup, vars: map[string]string{}}
	s := c.spec(&raw)
	if len(c.errs) > 0 {
		return nil, errors.Join(c.errs...)
	}
	s.Source, s.Vars = string(data), c.vars
	return s, nil
}

func decodeError(file string, err error) error {
	var located *Error
	if errors.As(err, &located) {
		e := *located
		e.File = file
		return &e
	}
	var ye yaml.Error
	if errors.As(err, &ye) {
		e := &Error{File: file, Msg: ye.GetMessage()}
		if t := ye.GetToken(); t != nil && t.Position != nil {
			e.Pos = Pos{t.Position.Line, t.Position.Column}
		}
		return e
	}
	return &Error{File: file, Msg: err.Error()}
}

type rawSpec struct {
	Space struct {
		Name scalar `yaml:"name"`
		IPv4 scalar `yaml:"ipv4"`
		IPv6 scalar `yaml:"ipv6"`

		STUN  rawServers `yaml:"stun"`
		Nostr rawServers `yaml:"nostr"`
	} `yaml:"space"`
	Defaults rawSpaceDefaults `yaml:"defaults"`
	Lists    []rawList        `yaml:"lists"`
	Nodes    []rawNode        `yaml:"nodes"`
	Paths    []rawPath        `yaml:"paths"`
	Rules    []scalar         `yaml:"rules"`
	Chains   []rawChain       `yaml:"chains"`
	Presets  rawPresets       `yaml:"presets"`
	Links    []rawOrder       `yaml:"links"`
}

type rawOrder struct {
	pos        Pos
	Between    []scalar `yaml:"between"`
	Transports []scalar `yaml:"transports"`
	Fallback   []scalar `yaml:"fallback"`

	ByEgressInterface []scalar `yaml:"by_egress_interface"`
	Suspend           scalar   `yaml:"suspend"`
}

func (o *rawOrder) UnmarshalYAML(node ast.Node) error {
	type fields rawOrder // without this method
	var f fields
	if err := yaml.NodeToValue(node, &f, yaml.Strict()); err != nil {
		return err
	}
	*o = rawOrder(f)
	o.pos = posOf(node)
	return nil
}

type rawChain struct {
	pos      Pos
	Name     scalar `yaml:"name"`
	ExitNode scalar `yaml:"exit_node"`
}

func (c *rawChain) UnmarshalYAML(node ast.Node) error {
	type fields rawChain // without this method
	var f fields
	if err := yaml.NodeToValue(node, &f, yaml.Strict()); err != nil {
		return err
	}
	*c = rawChain(f)
	c.pos = posOf(node)
	return nil
}

type rawList struct {
	pos  Pos
	Name scalar `yaml:"name"`
	File scalar `yaml:"file"`
}

func (l *rawList) UnmarshalYAML(node ast.Node) error {
	type fields rawList // without this method
	var f fields
	if err := yaml.NodeToValue(node, &f, yaml.Strict()); err != nil {
		return err
	}
	*l = rawList(f)
	l.pos = posOf(node)
	return nil
}

type rawNode struct {
	pos       Pos
	Name      scalar       `yaml:"name"`
	IPv4      scalar       `yaml:"ipv4"`
	IPv6      scalar       `yaml:"ipv6"`
	Endpoints []rawAddress `yaml:"endpoints"`
	Listen    []rawAddress `yaml:"listen"`
	Reality   *rawReality  `yaml:"reality"`
	Ingress   scalar       `yaml:"ingress"`
	Relay     scalar       `yaml:"relay"`
	Egress    scalar       `yaml:"egress"`
	Lists     []scalar     `yaml:"lists"`
	Chains    []scalar     `yaml:"chains"`
	LAN       scalar       `yaml:"lan"`
	Tunnel    scalar       `yaml:"tunnel"`
	Exit      scalar       `yaml:"exit"`
	Exits     []scalar     `yaml:"exits"`
	LinkMTU   scalar       `yaml:"link_mtu"`
	Defaults  rawDefaults  `yaml:"defaults"`
}

// rawAddress is a scalar, or a mapping with a transport.
type rawAddress struct {
	scalar
	Transport, Address, Settings scalar
}

func (a *rawAddress) UnmarshalYAML(node ast.Node) error {
	if _, ok := node.(ast.MapNode); !ok {
		return a.scalar.UnmarshalYAML(node)
	}
	var f struct {
		Transport scalar `yaml:"transport"`
		Address   scalar `yaml:"address"`
		Settings  scalar `yaml:"settings"`
	}
	err := yaml.NodeToValue(node, &f, yaml.Strict())
	a.pos, a.Transport, a.Address, a.Settings = posOf(node), f.Transport, f.Address, f.Settings
	if err == nil && !f.Transport.set() {
		err = &Error{Pos: a.pos, Msg: "transport is missing: write transport://ip:port, or {transport: name, address: ip:port, settings: text} for one that tpol-admin doesn't know"}
	}
	return err
}

type rawReality struct {
	pos         Pos
	Target      scalar   `yaml:"target"`
	ServerNames []scalar `yaml:"server_names"`
}

func (r *rawReality) UnmarshalYAML(node ast.Node) error {
	type fields rawReality // without this method
	var f fields
	if err := yaml.NodeToValue(node, &f, yaml.Strict()); err != nil {
		return err
	}
	*r = rawReality(f)
	r.pos = posOf(node)
	return nil
}

func (n *rawNode) UnmarshalYAML(node ast.Node) error {
	type fields rawNode // without this method
	var f fields
	if err := yaml.NodeToValue(node, &f, yaml.Strict()); err != nil {
		return err
	}
	*n = rawNode(f)
	n.pos = posOf(node)
	return nil
}

type rawPath struct {
	pos  Pos
	hops []rawHop
}

// rawHop is one node, or a list of them: in the order to use, or in a mapping
// under fastest.
type rawHop struct {
	pos           Pos
	list, fastest bool
	nodes         []scalar
}

func (h *rawHop) UnmarshalYAML(node ast.Node) error {
	h.pos = posOf(node)
	if _, h.fastest = node.(ast.MapNode); h.fastest {
		var f struct {
			Fastest []scalar `yaml:"fastest"`
		}
		err := yaml.NodeToValue(node, &f, yaml.Strict())
		h.list, h.nodes = true, f.Fastest
		return err
	}
	if _, h.list = node.(*ast.SequenceNode); h.list {
		return yaml.NodeToValue(node, &h.nodes, yaml.Strict())
	}
	h.nodes = make([]scalar, 1)
	return h.nodes[0].UnmarshalYAML(node)
}

func (p *rawPath) UnmarshalYAML(node ast.Node) error {
	p.pos = posOf(node)
	if _, ok := node.(*ast.SequenceNode); !ok {
		return &Error{Pos: p.pos, Msg: "a path is a list of node names, e.g. [device-a, server-1, device-b] or [device-a, [server-1, server-2], server-3], or with {fastest: [server-1, server-2]} in the middle"}
	}
	return yaml.NodeToValue(node, &p.hops, yaml.Strict())
}

type scalar struct {
	text string
	pos  Pos
}

func (s *scalar) UnmarshalYAML(node ast.Node) error {
	s.pos = posOf(node)
	switch n := node.(type) {
	case *ast.NullNode:
		s.pos = Pos{} // as if absent
	case *ast.StringNode:
		s.text = n.Value
	case ast.ScalarNode:
		s.text = n.GetToken().Value
	default:
		return &Error{Pos: s.pos, Msg: fmt.Sprintf("expected a single value, found a %s", node.Type())}
	}
	return nil
}

func (s scalar) set() bool { return s.pos.Line != 0 }

func posOf(n ast.Node) Pos {
	// A mapping's own token is its first ':'; point at its first key instead.
	if m, ok := n.(*ast.MappingNode); ok && len(m.Values) > 0 {
		n = m.Values[0].Key
	}
	if t := n.GetToken(); t != nil && t.Position != nil {
		return Pos{t.Position.Line, t.Position.Column}
	}
	return Pos{}
}

type checker struct {
	file   string
	lookup func(string) (string, bool)
	vars   map[string]string
	errs   []error
}

func (c *checker) errorf(pos Pos, format string, args ...any) {
	if len(c.errs) == maxErrors {
		c.errs = append(c.errs, &Error{File: c.file, Msg: "too many errors"})
	}
	if len(c.errs) > maxErrors {
		return
	}
	c.errs = append(c.errs, &Error{File: c.file, Pos: pos, Msg: fmt.Sprintf(format, args...)})
}

// value replaces ${NAME} references, and records an error when it can't.
func (c *checker) value(s scalar) (string, bool) {
	ok := true
	text := varRefRE.ReplaceAllStringFunc(s.text, func(ref string) string {
		name := ref[2 : len(ref)-1]
		v, found := "", false
		if c.lookup != nil {
			v, found = c.lookup(name)
		}
		if !found || v == "" {
			c.errorf(s.pos, "%s is not set", ref)
			ok = false
		}
		c.vars[name] = v
		return v
	})
	if ok && strings.Contains(text, "${") {
		c.errorf(s.pos, "malformed variable in %q: write ${NAME} with letters, digits and underscores", s.text)
		ok = false
	}
	return text, ok
}

func (c *checker) spec(raw *rawSpec) *Spec {
	s := &Spec{File: c.file}
	if v := raw.Space.IPv4; v.set() {
		if text, ok := c.value(v); ok {
			p, err := netip.ParsePrefix(text)
			switch {
			case err != nil || !p.Addr().Is4():
				c.errorf(v.pos, "space ipv4 %q is not an IPv4 network like 100.64.0.0/24", text)
			case p != p.Masked():
				c.errorf(v.pos, "space ipv4 %v is not a network address (%v is)", p, p.Masked())
			case !netmap.IsOverlayIPv4(p):
				c.errorf(v.pos, "space ipv4 %v is not inside %v", p, netmap.CGNAT)
			default:
				s.IPv4Network = p
			}
		}
	}
	if v := raw.Space.IPv6; v.set() {
		if text, ok := c.value(v); ok {
			p, err := netip.ParsePrefix(text)
			switch {
			case err != nil || !p.Addr().Is6() || p.Addr().Is4In6() || p.Addr().Zone() != "":
				c.errorf(v.pos, "space ipv6 %q is not an IPv6 network like fd12:3456:789a::/48", text)
			case p != p.Masked():
				c.errorf(v.pos, "space ipv6 %v is not a network address (%v is)", p, p.Masked())
			case !netmap.IsOverlayIPv6(p):
				c.errorf(v.pos, "space ipv6 %v is not a /48 inside %v", p, netmap.ULA)
			default:
				s.IPv6Network = p
			}
		}
	}

	s.STUN = c.servers("stun", raw.Space.STUN, publicSTUN, checkSTUN)
	s.Nostr = c.servers("nostr", raw.Space.Nostr, publicNostr, checkNostr)
	c.spaceDefaults(s, raw.Defaults)
	listByName := c.lists(s, raw.Lists)
	byName := map[string]int{}
	ipv4s, ipv6s := map[netip.Addr]string{}, map[netip.Addr]string{}
	for _, rn := range raw.Nodes {
		n := c.node(s, rn, ipv4s, ipv6s)
		n.Lists = c.nodeRefs(n.Name, "list", rn.Lists, listByName)
		if n.Name != "" {
			if _, dup := byName[n.Name]; dup {
				c.errorf(rn.Name.pos, "node %q is declared twice", n.Name)
			} else {
				byName[n.Name] = len(s.Nodes)
			}
		}
		s.Nodes = append(s.Nodes, n)
	}
	c.paths(s, raw.Paths, byName)
	c.orders(s, raw.Links, byName)
	c.spaceName(s, raw)
	c.rules(s, raw, byName, listByName)
	c.presets(s, raw, listByName)
	return s
}

func (c *checker) spaceName(s *Spec, raw *rawSpec) {
	v := raw.Space.Name
	if !v.set() {
		return
	}
	text, ok := c.value(v)
	if !ok {
		return
	}
	if err := netmap.CheckLabel(text); err != nil {
		c.errorf(v.pos, "space %v", err)
		return
	}
	s.SpaceName = text
}

func (c *checker) rules(s *Spec, raw *rawSpec, byName, listByName map[string]int) {
	chains := c.chains(s, raw.Chains, byName)
	for i, rn := range raw.Nodes {
		n := &s.Nodes[i]
		n.Exits = c.nodeRefs(n.Name, "chain", rn.Exits, chains)
		n.Chains = c.nodeRefs(n.Name, "chain", rn.Chains, chains)
		if v := rn.Exit; v.set() {
			switch name, ok := c.value(v); {
			case !ok:
			case !n.Tunnel:
				c.errorf(v.pos, "%s: an exit with tunnel: false", n.Name)
			case !hasKey(chains, name):
				c.errorf(v.pos, "%s: unknown chain %q (declare it under chains)", n.Name, name)
			default:
				n.Exit = name
			}
		}
	}
	for _, v := range raw.Rules {
		text, ok := c.value(v)
		if !ok {
			continue
		}
		r, err := netmap.ParseRule(text)
		switch {
		case err != nil:
			c.errorf(v.pos, "rule: %v", err)
		case r.Match.Kind == netmap.MatchGeoSite:
			c.errorf(v.pos, "rule %s: geosite lists aren't in specs yet", r)
		case r.Match.NamesAList() && !hasKey(listByName, r.Match.Value):
			c.errorf(v.pos, "rule %s: no list %s (declare it under lists)", r, r.Match.Value)
		case r.Action.Kind == netmap.ActionChain && !hasKey(chains, r.Action.Chain):
			c.errorf(v.pos, "rule %s: no chain %s (declare it under chains)", r, r.Action.Chain)
		default:
			s.Rules = append(s.Rules, r)
		}
	}
	if n := len(raw.Rules); n > 0 && len(s.Rules) == n && !netmap.EndsWithDefault(s.Rules) {
		c.errorf(raw.Rules[n-1].pos, "the last rule must match default, so every destination has an action")
	}
}

// chains returns the indexes of the names declared. A chain whose exit node is wrong
// still counts, so what names it isn't reported too.
func (c *checker) chains(s *Spec, raw []rawChain, byName map[string]int) map[string]int {
	chains := map[string]int{}
	for _, rc := range raw {
		ch := Chain{Pos: rc.pos}
		name, nameOK := c.value(rc.Name)
		switch {
		case !rc.Name.set():
			c.errorf(rc.pos, "chain without a name")
			nameOK = false
		case !nameOK:
		case netmap.CheckChainName(name) != nil:
			c.errorf(rc.Name.pos, "%v", netmap.CheckChainName(name))
			nameOK = false
		case hasKey(chains, name):
			c.errorf(rc.Name.pos, "chain %q is declared twice", name)
			nameOK = false
		}
		exit, exitOK := c.value(rc.ExitNode)
		i, known := byName[exit]
		switch {
		case !rc.ExitNode.set():
			c.errorf(rc.pos, "chain %s: exit_node is missing (a node with egress: true)", name)
			exitOK = false
		case !exitOK:
		case !known:
			c.errorf(rc.ExitNode.pos, "chain %s: unknown node %q", name, exit)
			exitOK = false
		case !s.Nodes[i].Egress:
			c.errorf(rc.ExitNode.pos, "chain %s: %s has egress off", name, exit)
			exitOK = false
		}
		if nameOK {
			chains[name] = len(chains)
		}
		if nameOK && exitOK {
			ch.Name, ch.ExitNode = name, i
			s.Chains = append(s.Chains, ch)
		}
	}
	return chains
}

func (c *checker) lists(s *Spec, raw []rawList) map[string]int {
	byName := map[string]int{}
	for _, rl := range raw {
		l := List{Pos: rl.pos}
		name, nameOK := c.value(rl.Name)
		switch {
		case !rl.Name.set():
			c.errorf(rl.pos, "list without a name")
			nameOK = false
		case !nameOK:
		case netmap.CheckListName(name) != nil:
			c.errorf(rl.Name.pos, "%v", netmap.CheckListName(name))
			nameOK = false
		}
		file, fileOK := c.value(rl.File)
		if !rl.File.set() || fileOK && file == "" {
			c.errorf(rl.pos, "list %s: file is missing (a blob `tpol-admin lists build` wrote)", name)
			fileOK = false
		}
		if !nameOK || !fileOK {
			continue
		}
		if _, dup := byName[name]; dup {
			c.errorf(rl.Name.pos, "list %q is declared twice", name)
			continue
		}
		l.Name, l.File = name, file
		byName[name] = len(s.Lists)
		s.Lists = append(s.Lists, l)
	}
	return byName
}

// nodeRefs are a node's lists or chains (what), as indexes.
func (c *checker) nodeRefs(label, what string, raw []scalar, byName map[string]int) []int {
	var out []int
	for _, v := range raw {
		name, ok := c.value(v)
		if !ok {
			continue
		}
		i, known := byName[name]
		switch {
		case !known:
			c.errorf(v.pos, "%s: unknown %s %q (declare it under %ss)", label, what, name, what)
		case slices.Contains(out, i):
			c.errorf(v.pos, "%s: %s %q is named twice", label, what, name)
		default:
			out = append(out, i)
		}
	}
	return out
}

func (c *checker) node(s *Spec, rn rawNode, ipv4s, ipv6s map[netip.Addr]string) Node {
	n := Node{Pos: rn.pos}
	var label string
	n.Name, label = c.nodeName(rn)
	n.Switches = c.switches(label, rn)
	n.IPv4 = c.nodeIPv4(s, label, rn.IPv4, ipv4s)
	n.IPv6 = c.nodeIPv6(s, label, rn.IPv6, ipv6s)
	n.LinkMTU = c.linkMTU(label, rn.LinkMTU)
	c.nodeAddresses(&n, label, rn)
	n.Reality = c.nodeReality(n, label, rn)
	n.Defaults = c.nodeDefaults(n, label, rn.Defaults)
	return n
}

func (c *checker) nodeReality(n Node, label string, rn rawNode) *Reality {
	hasEndpoints := slices.ContainsFunc(n.Endpoints, func(e Address) bool { return e.Transport == linksettings.Reality })
	raw := rn.Reality
	switch {
	case raw == nil && hasEndpoints:
		c.errorf(rn.pos, "%s: reality endpoints need reality: {target: ip:port, server_names: [...]}", label)
		return nil
	case raw == nil:
		return nil
	case !hasEndpoints:
		c.errorf(raw.pos, "%s: reality settings without reality endpoints", label)
		return nil
	}
	r := &Reality{Pos: raw.pos}
	ok := true
	if !raw.Target.set() {
		c.errorf(raw.pos, "%s: reality: target is missing (the camouflage site, ip:port)", label)
		ok = false
	} else if text, vok := c.value(raw.Target); !vok {
		ok = false
	} else if ap, err := linksettings.ParseEndpoint(text); err != nil {
		c.errorf(raw.Target.pos, "%s: reality target: %v (an IP literal and port: nodes never resolve names)", label, err)
		ok = false
	} else {
		r.Target = ap
	}
	if len(raw.ServerNames) == 0 {
		c.errorf(raw.pos, "%s: reality: server_names is missing (the names the target serves)", label)
		ok = false
	}
	for _, v := range raw.ServerNames {
		text, vok := c.value(v)
		switch {
		case !vok:
			ok = false
		case text == "":
			c.errorf(v.pos, "%s: reality: an empty server name", label)
			ok = false
		case slices.Contains(r.ServerNames, text):
			c.errorf(v.pos, "%s: reality: server name %q is listed twice", label, text)
			ok = false
		default:
			r.ServerNames = append(r.ServerNames, text)
		}
	}
	if !ok {
		return nil
	}
	return r
}

// nodeName also returns the label the node's errors are reported under.
func (c *checker) nodeName(rn rawNode) (name, label string) {
	if !rn.Name.set() {
		c.errorf(rn.pos, "node without a name")
	} else if text, ok := c.value(rn.Name); ok {
		if err := keyfile.CheckName(text); err != nil {
			c.errorf(rn.Name.pos, "%v", err)
		} else {
			name = text
		}
	}
	label = name
	if label == "" {
		label = "node"
		if rn.Name.text != "" {
			label = rn.Name.text
		}
	}
	return name, label
}

// switches refuses what no node can run yet. Unwritten, LAN and tunnel are on and the
// others off, as on a member's machine.
func (c *checker) switches(label string, rn rawNode) netmap.Switches {
	n := netmap.Switches{
		Ingress: c.trueOrFalse(label, "ingress", rn.Ingress, false),
		Relay:   c.trueOrFalse(label, "relay", rn.Relay, false),
		Egress:  c.trueOrFalse(label, "egress", rn.Egress, false),
		LAN:     c.trueOrFalse(label, "lan", rn.LAN, true),
		Tunnel:  c.trueOrFalse(label, "tunnel", rn.Tunnel, true),
	}
	if n.Egress && n.LANOrTunnel() {
		c.errorf(rn.Egress.pos, "%s: egress needs a node that runs closed off, so with lan: false and tunnel: false", label)
	}
	return n
}

func (c *checker) nodeIPv4(s *Spec, label string, v scalar, ipv4s map[netip.Addr]string) netip.Addr {
	if !v.set() {
		return netip.Addr{}
	}
	text, ok := c.value(v)
	if !ok {
		return netip.Addr{}
	}
	a, err := netip.ParseAddr(text)
	switch {
	case err != nil || !a.Is4():
		c.errorf(v.pos, "%s: ipv4 %q is not an IPv4 address", label, text)
	case !s.IPv4Network.IsValid():
		c.errorf(v.pos, "%s: a fixed ipv4 needs the space's ipv4 network in the spec", label)
	case !s.IPv4Network.Contains(a) || a == s.IPv4Network.Addr():
		c.errorf(v.pos, "%s: ipv4 %v is not a host address in %v", label, a, s.IPv4Network)
	case ipv4s[a] != "":
		c.errorf(v.pos, "%s: ipv4 %v is taken by %s", label, a, ipv4s[a])
	default:
		ipv4s[a] = label
		return a
	}
	return netip.Addr{}
}

func (c *checker) nodeIPv6(s *Spec, label string, v scalar, ipv6s map[netip.Addr]string) netip.Addr {
	if !v.set() {
		return netip.Addr{}
	}
	text, ok := c.value(v)
	if !ok {
		return netip.Addr{}
	}
	a, err := netip.ParseAddr(text)
	switch {
	case err != nil || !a.Is6() || a.Is4In6() || a.Zone() != "":
		c.errorf(v.pos, "%s: ipv6 %q is not an IPv6 address", label, text)
	case !s.IPv6Network.IsValid():
		c.errorf(v.pos, "%s: a fixed ipv6 needs the space's ipv6 network in the spec", label)
	case !s.IPv6Network.Contains(a) || a == s.IPv6Network.Addr():
		c.errorf(v.pos, "%s: ipv6 %v is not a host address in %v", label, a, s.IPv6Network)
	case ipv6s[a] != "":
		c.errorf(v.pos, "%s: ipv6 %v is taken by %s", label, a, ipv6s[a])
	default:
		ipv6s[a] = label
		return a
	}
	return netip.Addr{}
}

// nodeAddresses derives listeners not given from the endpoints; given ones must
// cover every endpoint's transport and address family.
func (c *checker) nodeAddresses(n *Node, label string, rn rawNode) {
	if n.LANOrTunnel() && (rn.Endpoints != nil || rn.Listen != nil) {
		at := rn.pos
		if len(rn.Endpoints) > 0 {
			at = rn.Endpoints[0].pos
		} else if len(rn.Listen) > 0 {
			at = rn.Listen[0].pos
		}
		c.errorf(at, "%s: ingress by udp, reality or a plugin needs a node that runs closed off, so without endpoints and listen, or with lan: false and tunnel: false (p2p in links works beside those)", label)
		return
	}
	n.Endpoints = c.addresses(label, "endpoint", rn.Endpoints, true)
	if rn.Listen == nil {
		n.Listeners = listenersFor(n.Endpoints)
		return
	}
	n.Listeners = c.addresses(label, "listener", rn.Listen, false)
	at := rn.pos
	if len(rn.Listen) > 0 {
		at = rn.Listen[0].pos
	}
	for _, e := range n.Endpoints {
		if !slices.ContainsFunc(n.Listeners, func(l Address) bool { return l.Transport == e.Transport && is6(l) == is6(e) }) {
			c.errorf(at, "%s: endpoint %v has no %s listener of its address family", label, e, e.Transport)
		}
	}
}

// linkMTU: below linksettings.MinLinkMTU an unshaped udp link leaves the overlay
// less than its minimum.
func (c *checker) linkMTU(label string, v scalar) int {
	if !v.set() {
		return 0
	}
	text, ok := c.value(v)
	if !ok {
		return 0
	}
	mtu, err := strconv.Atoi(text)
	if err != nil || mtu < linksettings.MinLinkMTU || mtu > 65535 {
		c.errorf(v.pos, "%s: link_mtu %q: want %d to 65535", label, text, linksettings.MinLinkMTU)
		return 0
	}
	return mtu
}

func (c *checker) trueOrFalse(label, what string, v scalar, unwritten bool) bool {
	if !v.set() {
		return unwritten
	}
	text, ok := c.value(v)
	if ok && text != "true" && text != "false" {
		c.errorf(v.pos, "%s: %s %q is neither true nor false", label, what, text)
	}
	return text == "true"
}

func is6(a Address) bool { return a.AddrPort.Addr().Is6() }

func listenersFor(endpoints []Address) []Address {
	var ls []Address
	for _, e := range endpoints {
		every := netip.IPv4Unspecified()
		if is6(e) {
			every = netip.IPv6Unspecified()
		}
		l := e
		if e.AddrPort.IsValid() {
			l.AddrPort = netip.AddrPortFrom(every, e.AddrPort.Port())
		}
		if !slices.Contains(ls, l) {
			ls = append(ls, l)
		}
	}
	return ls
}

func (c *checker) addresses(label, what string, raw []rawAddress, dial bool) []Address {
	var out []Address
	for _, v := range raw {
		text, ok := c.value(v.scalar)
		if !ok {
			continue
		}
		a, err := Address{}, error(nil)
		if v.Transport.set() {
			if a, err, ok = c.unknownTransport(v); !ok {
				continue
			}
		} else {
			a, err = parseAddress(text)
		}
		same := func(o Address) bool { return o.Transport == a.Transport && o.AddrPort == a.AddrPort }
		switch {
		case err != nil:
			c.errorf(v.pos, "%s: %s %v", label, what, err)
		case a.Transport == linksettings.P2P:
			c.errorf(v.pos, "%s: p2p has no %s: it is one of the transports in links", label, what)
		case dial && a.AddrPort.Addr().IsUnspecified():
			c.errorf(v.pos, "%s: endpoint %v has no address to dial (listen: binds every address)", label, a)
		case slices.ContainsFunc(out, same):
			c.errorf(v.pos, "%s: %s %v is listed twice", label, what, a)
		default:
			out = append(out, a)
		}
	}
	return out
}

func (c *checker) unknownTransport(v rawAddress) (a Address, err error, ok bool) {
	var oks [3]bool
	var address string
	a.Transport, oks[0] = c.value(v.Transport)
	address, oks[1] = c.value(v.Address)
	a.Settings, oks[2] = c.value(v.Settings)
	switch {
	case a.Known():
		err = fmt.Errorf("of %s: write %s://ip:port", a.Transport, a.Transport)
	case v.Address.set():
		a.AddrPort, err = parseAddrPort(address, address)
	}
	return a, err, !slices.Contains(oks[:], false)
}

func parseAddress(text string) (Address, error) {
	name, rest, ok := strings.Cut(text, "://")
	if !ok {
		return Address{}, fmt.Errorf("%q: write transport://ip:port, e.g. udp://192.0.2.1:4500 or udp://[2001:db8::1]:4500", text)
	}
	if _, ok := transports[name]; !ok {
		return Address{}, fmt.Errorf("%q: unknown transport %q (known: reality, udp; another is written {transport: name, address: ip:port, settings: text})", text, name)
	}
	ap, err := parseAddrPort(text, rest)
	return Address{Transport: name, AddrPort: ap}, err
}

// parseAddrPort's text is what the spec has, for the error.
func parseAddrPort(text, rest string) (netip.AddrPort, error) {
	ap, err := netip.ParseAddrPort(rest)
	switch {
	case err != nil:
		return ap, fmt.Errorf("%q: %q is not an IP literal with a port (no host names: nodes never resolve names)", text, rest)
	case ap.Addr().Zone() != "":
		return ap, fmt.Errorf("%q: no zones in map addresses", text)
	case ap.Addr().Is4In6():
		return ap, fmt.Errorf("%q: write an IPv4 address as IPv4, not IPv4-mapped IPv6", text)
	case ap.Port() == 0:
		return ap, fmt.Errorf("%q: port 0", text)
	}
	return ap, nil
}

// paths writes out a path with lists as one path per combination, the first
// members first: the order each hop's members are used in.
func (c *checker) paths(s *Spec, raw []rawPath, byName map[string]int) {
	seen := map[string]Pos{}
	for line, rp := range raw {
		if len(rp.hops) < 2 {
			c.errorf(rp.pos, "a path needs at least two nodes, its two ends")
			continue
		}
		hops, ok := c.pathHops(s, rp, byName)
		if !ok {
			continue
		}
		var paths []Path
		for _, p := range combinations(hops) {
			p.Pos, p.Fastest, p.Line = rp.pos, rp.hops[1].fastest, line
			reversed := slices.Clone(p.Nodes)
			slices.Reverse(reversed)
			key, reverse := fmt.Sprint(p.Nodes), fmt.Sprint(reversed)
			if at, dup := seen[key]; dup {
				c.errorf(rp.pos, "same path as line %d", at.Line)
				ok = false
				break
			} else if at, dup := seen[reverse]; dup {
				c.errorf(rp.pos, "same path as line %d, reversed", at.Line)
				ok = false
				break
			}
			seen[key] = rp.pos
			paths = append(paths, p)
		}
		if ok {
			s.Paths = append(s.Paths, paths...)
		}
	}
}

func (c *checker) orders(s *Spec, raw []rawOrder, byName map[string]int) {
	links, _ := Links(s) // Plan reports what is wrong with them
	seen := map[Link]bool{}
	for _, ro := range raw {
		nodes := c.nodeRefs("links", "node", ro.Between, byName)
		if len(nodes) != 2 {
			c.errorf(ro.pos, "links: between is two nodes, e.g. [device-a, server-1]")
			continue
		}
		i := slices.IndexFunc(links, func(l Link) bool { return l == Link{nodes[0], nodes[1]} || l == Link{nodes[1], nodes[0]} })
		if i < 0 {
			c.errorf(ro.pos, "links: %s and %s aren't neighbours on a path", s.Nodes[nodes[0]].Name, s.Nodes[nodes[1]].Name)
			continue
		}
		if seen[links[i]] {
			c.errorf(ro.pos, "links: %s and %s are there twice", s.Nodes[nodes[0]].Name, s.Nodes[nodes[1]].Name)
		}
		seen[links[i]] = true
		dialed, o := s.Nodes[links[i].To], Order{Between: [2]int(nodes), Pos: ro.pos}
		for _, list := range []struct {
			raw []scalar
			to  *[]string
		}{{ro.Transports, &o.Transports}, {ro.Fallback, &o.Fallback}} {
			for _, v := range list.raw {
				switch name, ok := c.value(v); {
				case !ok:
				case name == linksettings.P2P && s.Nodes[links[i].From].RunsClosedOff():
					c.errorf(v.pos, "links: %s dials, and one that runs closed off doesn't by p2p", s.Nodes[links[i].From].Name)
				case name != linksettings.P2P && !slices.Contains(dialed.transports(), name):
					c.errorf(v.pos, "links: %s has no %s endpoint", dialed.Name, name)
				case slices.Contains(o.all(), name):
					c.errorf(v.pos, "links: %s is there twice", name)
				default:
					*list.to = append(*list.to, name)
				}
			}
		}
		if ro.Suspend.set() {
			o.Suspend = new(c.trueOrFalse("links", "suspend", ro.Suspend, false))
		}
		if len(ro.Transports) == 0 && (o.Suspend == nil || len(ro.Fallback)+len(ro.ByEgressInterface) > 0) {
			c.errorf(ro.pos, "links: transports is missing: the ones to use, in this order")
		}
		c.byEgressInterface(s, links[i], &o, ro.ByEgressInterface)
		s.Orders = append(s.Orders, o)
	}
}

func (c *checker) byEgressInterface(s *Spec, l Link, o *Order, raw []scalar) {
	from, dialed := s.Nodes[l.From], s.Nodes[l.To]
	for _, v := range raw {
		name, ok := c.value(v)
		if !ok {
			continue
		}
		at := slices.IndexFunc(dialed.Endpoints, func(a Address) bool { return a.Transport == name })
		switch {
		case !from.RunsClosedOff():
			c.errorf(v.pos, "links: %s dials, and only a node that runs closed off has an egress interface", from.Name)
		case at < 0:
			c.errorf(v.pos, "links: %s has no %s endpoint", dialed.Name, name)
		case name != linksettings.UDP && name != linksettings.Reality:
			c.errorf(v.pos, "links: %s can't leave by the egress interface: only udp and reality can", name)
		case slices.Contains(o.ByEgressInterface, name):
			c.errorf(v.pos, "links: %s is there twice", name)
		case name == linksettings.UDP && from.LinkMTU == 0:
			c.errorf(v.pos, "links: udp by the egress interface needs link_mtu on %s: the interface's MTU, plus 20 if %s's address is IPv4", from.Name, dialed.Name)
		default:
			o.ByEgressInterface = append(o.ByEgressInterface, name)
		}
	}
	// The node tells its packets by address, protocol and port alone, and which
	// protocol another transport takes isn't known here.
	for _, a := range dialed.Endpoints {
		if !slices.Contains(o.ByEgressInterface, a.Transport) {
			continue
		}
		for _, b := range dialed.Endpoints {
			if b.Transport != a.Transport && b.AddrPort == a.AddrPort && b.Transport != linksettings.UDP && b.Transport != linksettings.Reality {
				c.errorf(raw[0].pos, "links: %s leaves by the egress interface and %s doesn't, both to %s", a.Transport, b.Transport, a.AddrPort)
			}
		}
	}
}

// transports are those of the endpoints, in their order.
func (n Node) transports() []string {
	var all []string
	for _, e := range n.Endpoints {
		if !slices.Contains(all, e.Transport) {
			all = append(all, e.Transport)
		}
	}
	return all
}

func (o Order) all() []string { return slices.Concat(o.Transports, o.Fallback) }

// orderOf is empty for a link that tries all of the endpoints' transports.
func (s *Spec) orderOf(l Link) Order {
	for _, o := range s.Orders {
		if o.Between == [2]int{l.From, l.To} || o.Between == [2]int{l.To, l.From} {
			return o
		}
	}
	return Order{}
}

// TransportsOf are those a link tries, in this order.
func (s *Spec) TransportsOf(l Link) []string {
	if o := s.orderOf(l); len(o.Transports) > 0 {
		return o.all()
	}
	return s.Nodes[l.To].transports()
}

func (s *Spec) SuspendOf(l Link) *bool { return s.orderOf(l).Suspend }

// endpointsOf are what a link's dialer tries, in this order.
func (s *Spec) endpointsOf(l Link) []Address {
	order, out := s.TransportsOf(l), slices.Clone(s.Nodes[l.To].Endpoints)
	if slices.Equal(order, s.Nodes[l.To].transports()) {
		return out
	}
	if slices.Contains(order, linksettings.P2P) {
		out = append(out, Address{Transport: linksettings.P2P})
	}
	out = slices.DeleteFunc(out, func(a Address) bool { return !slices.Contains(order, a.Transport) })
	slices.SortStableFunc(out, func(a, b Address) int { return slices.Index(order, a.Transport) - slices.Index(order, b.Transport) })
	return out
}

// member is a node of a hop, by its index in Spec.Nodes.
type member struct {
	node int
	pos  Pos
}

// pathHops checks every member of every hop.
func (c *checker) pathHops(s *Spec, rp rawPath, byName map[string]int) ([][]member, bool) {
	ok := true
	fail := func(pos Pos, format string, args ...any) {
		c.errorf(pos, format, args...)
		ok = false
	}
	hops := make([][]member, len(rp.hops))
	taken := map[int]bool{}
	for k, h := range rp.hops {
		switch end := k == 0 || k == len(rp.hops)-1; {
		case h.list && end:
			fail(h.pos, "a path's end is one node: only the hops in between can be lists")
			continue
		case len(h.nodes) == 0:
			fail(h.pos, "an empty list of nodes")
		}
		for _, v := range h.nodes {
			name, valid := c.value(v)
			i, known := byName[name]
			switch {
			case !valid:
				ok = false
			case !known:
				fail(v.pos, "unknown node %q", name)
			case taken[i]:
				fail(v.pos, "%s appears twice in one path", name)
			default:
				taken[i] = true
				hops[k] = append(hops[k], member{i, v.pos})
			}
		}
	}
	if !ok {
		return nil, false
	}
	first, last := s.Nodes[hops[0][0].node], s.Nodes[hops[len(hops)-1][0].node]
	picks := !first.RunsClosedOff() && last.RunsClosedOff()
	for k, h := range rp.hops {
		if h.fastest && (k != 1 || !picks) {
			fail(h.pos, "fastest is for the hop right after a member's node, on a path from it to one that runs closed off")
		}
	}
	for _, h := range hops[1 : len(hops)-1] {
		for _, m := range h {
			if n := s.Nodes[m.node]; !n.Relay {
				fail(m.pos, "%s has relay off, so no path goes through it (relay: true lets it forward)", n.Name)
			}
		}
	}
	if !first.RunsClosedOff() && !last.RunsClosedOff() {
		for _, n := range []Node{first, last} {
			if !n.LAN {
				fail(rp.pos, "%s has lan off, so no other member's node has a path to it", n.Name)
			}
		}
	}
	// An end of a path learns its neighbours' addresses.
	for _, end := range [][2]int{{0, 1}, {len(hops) - 1, len(hops) - 2}} {
		dialer := s.Nodes[hops[end[0]][0].node]
		for _, m := range hops[end[1]] {
			if next := s.Nodes[m.node]; !dialer.RunsClosedOff() && next.RunsClosedOff() && !next.Ingress ||
				next.Hidden() && !netmap.MayLink(dialer.Switches, next.Switches) {
				fail(m.pos, "%s has ingress off, so %s can't connect to it (ingress: true lets other nodes in)", next.Name, dialer.Name)
			}
		}
	}
	return hops, ok
}

func combinations(hops [][]member) []Path {
	paths := []Path{{}}
	for _, h := range hops {
		var longer []Path
		for _, p := range paths {
			for _, m := range h {
				longer = append(longer, Path{Nodes: append(slices.Clone(p.Nodes), m.node), Hops: append(slices.Clone(p.Hops), m.pos)})
			}
		}
		paths = longer
	}
	return paths
}

func hasKey[V any](m map[string]V, k string) bool {
	_, ok := m[k]
	return ok
}
