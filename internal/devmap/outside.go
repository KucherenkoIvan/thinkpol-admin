package devmap

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"

	"github.com/KucherenkoIvan/thinkpol-vpn/linksettings"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

// What `on` stands for: servers of different owners. The Nostr relays pass a note of an
// unknown sender on to who listens for it.
var (
	publicSTUN  = []string{"stun.cloudflare.com:3478", "stun.nextcloud.com:3478", "stun.sipgate.net:3478"}
	publicNostr = []string{
		"wss://nos.lol", "wss://relay.primal.net", "wss://relay.snort.social", "wss://relay.nostr.net", "wss://offchain.pub",
		"wss://nostr.mom", "wss://nostr.bitcoiner.social", "wss://nostr.data.haus", "wss://nostr.rtvslawenia.com",
	}
)

// Lookup returns a name's IPv4 addresses.
type Lookup func(ctx context.Context, host string) ([]netip.Addr, error)

const lookupFor = 5 * time.Second

func lookupDNS(ctx context.Context, host string) ([]netip.Addr, error) {
	return net.DefaultResolver.LookupNetIP(ctx, "ip4", host)
}

// resolveOutside looks the space's STUN servers and Nostr relays up, for the sections. It
// returns those left out because they have no address; where that is all of one kind, the
// nodes would lose what the spec turns on, so it is an error.
func (s *Spec) resolveOutside(lookup Lookup) (unresolved []string, err error) {
	if lookup == nil {
		lookup = lookupDNS
	}
	ctx, cancel := context.WithTimeout(context.Background(), lookupFor)
	defer cancel()
	s.outside = netmap.Outside{}
	servers := slices.Concat(s.STUN, s.Nostr)
	found := make([]chan netip.AddrPort, len(servers))
	for i, name := range servers {
		found[i] = make(chan netip.AddrPort, 1)
		go func() { found[i] <- addressOf(ctx, name, lookup) }()
	}
	for i, name := range servers {
		at := <-found[i]
		switch {
		case !at.IsValid():
			unresolved = append(unresolved, name)
		case i >= len(s.STUN):
			s.outside.NostrRelays = append(s.outside.NostrRelays, netmap.NostrRelay{URL: name, Address: at})
		case !slices.Contains(s.outside.STUN, at):
			s.outside.STUN = append(s.outside.STUN, at)
		}
	}
	const none = "no address found for any server of space %s: look at this machine's DNS, or set it to off"
	if len(s.STUN) > 0 && len(s.outside.STUN) == 0 {
		return unresolved, fmt.Errorf(none, "stun")
	}
	if len(s.Nostr) > 0 && len(s.outside.NostrRelays) == 0 {
		return unresolved, fmt.Errorf(none, "nostr")
	}
	return unresolved, nil
}

func addressOf(ctx context.Context, name string, lookup Lookup) netip.AddrPort {
	host, port, err := hostPort(name)
	if err != nil {
		return netip.AddrPort{}
	}
	addrs := []netip.Addr{}
	if a, err := netip.ParseAddr(host); err == nil {
		addrs = append(addrs, a)
	} else if addrs, err = lookup(ctx, host); err != nil || len(addrs) == 0 {
		return netip.AddrPort{}
	}
	// The same one in every map, as long as the name has it.
	return netip.AddrPortFrom(slices.MinFunc(addrs, netip.Addr.Compare).Unmap(), port)
}

// hostPort is of a Nostr relay's address, or a STUN server's as written.
func hostPort(name string) (host string, port uint16, err error) {
	ports := "443"
	if strings.Contains(name, "://") {
		u, err := url.Parse(name)
		if err != nil {
			return "", 0, err
		}
		if host = u.Hostname(); u.Port() != "" {
			ports = u.Port()
		}
	} else if host, ports, err = net.SplitHostPort(name); err != nil {
		return "", 0, err
	}
	n, err := net.LookupPort("udp", ports)
	if a, aerr := netip.ParseAddr(host); err == nil && (host == "" || n == 0 || aerr == nil && !a.Is4()) {
		err = fmt.Errorf("%q has no host and port, or an IPv6 address", name)
	}
	return host, uint16(n), err //nolint:gosec // a port
}

// rawServers is on, off, or a list.
type rawServers struct {
	scalar
	list []scalar
}

func (r *rawServers) UnmarshalYAML(node ast.Node) error {
	if _, ok := node.(*ast.SequenceNode); ok {
		r.pos = posOf(node)
		return yaml.NodeToValue(node, &r.list, yaml.Strict())
	}
	return r.scalar.UnmarshalYAML(node)
}

func (c *checker) servers(key string, raw rawServers, public []string, check func(string) error) (names []string) {
	if !raw.set() {
		return nil
	}
	if raw.list == nil {
		switch text, ok := c.value(raw.scalar); {
		case !ok, text == "off", text == "false":
		case text == "on", text == "true":
			return public
		default:
			c.errorf(raw.pos, "space %s is %q: on, off, or a list of your own servers", key, text)
		}
		return nil
	}
	for _, v := range raw.list {
		text, ok := c.value(v)
		if !ok {
			continue
		}
		if err := check(text); err != nil {
			c.errorf(v.pos, "space %s: %v", key, err)
		} else if slices.Contains(names, text) {
			c.errorf(v.pos, "space %s: %s is listed twice", key, text)
		} else {
			names = append(names, text)
		}
	}
	return names
}

func checkSTUN(name string) error {
	if _, _, err := hostPort(name); err != nil || strings.Contains(name, "://") {
		return fmt.Errorf("%q is not a STUN server's address, like stun.example.net:3478", name)
	}
	return nil
}

func checkNostr(name string) error {
	if err := netmap.CheckNostrURL(name); err != nil {
		return err
	}
	_, _, err := hostPort(name)
	return err
}

// addOutside is for the nodes that may have to find each other: those with a p2p
// link or place.
func (p *planner) addOutside() {
	p2p := func(transport string) bool { return transport == linksettings.P2P }
	for i := range p.sections {
		sec := &p.sections[i]
		if slices.ContainsFunc(sec.Inbound, func(in netmap.InboundLink) bool { return p2p(in.Transport) }) ||
			slices.ContainsFunc(sec.Places, func(pl netmap.Place) bool { return p2p(pl.Transport) }) ||
			slices.ContainsFunc(sec.Links, func(l netmap.Link) bool {
				return slices.ContainsFunc(l.Endpoints, func(e netmap.Endpoint) bool { return p2p(e.Transport) })
			}) {
			sec.Outside = p.s.outside
		}
	}
}
