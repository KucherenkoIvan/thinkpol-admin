package edit

import (
	"cmp"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// comparison is of a network before and after.
type comparison struct {
	old, now domain.Network
	all      domain.Network // the nodes of both
}

func compare(old, now domain.Network) comparison {
	c := comparison{old: old, now: now}
	c.all.Nodes = slices.Concat(now.Nodes, gone(old.Nodes, now.Nodes, func(n domain.Node) domain.NodeID { return n.ID }))
	return c
}

// gone are the old ones that aren't there now.
func gone[T any, K comparable](old, now []T, key func(T) K) []T {
	return slices.DeleteFunc(slices.Clone(old), func(o T) bool {
		return slices.ContainsFunc(now, func(n T) bool { return key(n) == key(o) })
	})
}

func (c comparison) name(id domain.NodeID) string { return c.all.Node(id).Name }

func (c comparison) names(p domain.Pair, between string) string {
	a, b := c.all.Ends(p)
	return c.name(a) + between + c.name(b)
}

func (c comparison) changes() []Change {
	changes := []Change{}
	for _, change := range domain.Changes(c.old, c.now) {
		changes = append(changes, c.line(change))
	}
	return changes
}

// line has loud and quiet words in turn.
func (c comparison) line(change domain.Change) Change {
	sign, texts := c.words(change)
	line := Change{ID: change.ID(), Sign: sign, On: change.On}
	for i, text := range texts {
		line.Words = append(line.Words, Word{Text: text, Quiet: i%2 == 1})
	}
	return line
}

func (c comparison) words(change domain.Change) (sign string, texts []string) {
	id, pair := domain.NodeID(change.On), domain.ParsePair(change.On)
	was, now := c.old.Node(id), c.now.Node(id)
	switch change.What {
	case domain.NodeChange:
		if now == nil {
			return "−", []string{was.Name}
		}
		if now.ClosedOff {
			return "+", []string{now.Name, "server"}
		}
		return "+", []string{now.Name, "device"}
	case domain.NameChange:
		return "·", []string{was.Name, "name", now.Name}
	case domain.AddressChange:
		sign, texts = address(now.Addresses(), was.Addresses())
		return sign, append([]string{was.Name, "address"}, texts...)
	case domain.PortChange:
		return "·", []string{was.Name, "port", strconv.Itoa(int(now.Port()))}
	case domain.EndpointsChange:
		return "·", []string{was.Name, "endpoints"}
	case domain.LinkChange:
		return c.link(pair)
	case domain.ExitChange:
		switch {
		case c.old.ExitNodeFor(id) == "":
			return "+", []string{now.Name, "internet through", c.name(now.ExitNode)}
		case now.ExitNode == "":
			return "−", []string{now.Name, "internet through", c.name(was.ExitNode)}
		}
		return "·", []string{now.Name, "internet through", c.name(now.ExitNode)}
	case domain.TalkChange:
		if sign = "−"; slices.Contains(c.now.Talks, pair) {
			sign = "+"
		}
		return sign, []string{c.names(pair, " ↔ ")}
	case domain.SwitchesChange:
		on, off := now.ButTunnel(), was.ButTunnel()
		for _, name := range on.Names() {
			on, off = on.With(name, !off.Has(name)), off.With(name, false)
		}
		if sign = "+"; on == (domain.Switches{}) {
			sign, on = "−", off
		} else if off != (domain.Switches{}) {
			sign, on = "·", now.ButTunnel()
		}
		return sign, []string{now.Name, names(on)}
	case domain.SitesChange:
		sites := "no sites"
		if all := c.now.SitesThrough(id); len(all) > 0 {
			sites = strings.Join(all, ", ")
		}
		if id == "" {
			return "·", []string{sites, "direct"}
		}
		return "·", []string{sites, "through", c.name(id)}
	case domain.DefaultChange:
		return c.option(id, change.Default)
	}
	return "·", []string{"spec.yaml", "other settings"}
}

// optionName makes a key what the page calls the option.
var optionName = strings.NewReplacer("dns.upstream", "DNS", "allow_", "", "link_redial_interval_ms", "redial, ms",
	"transports.", "", ".wakeup_limit_seconds", " wake-up, s", "_", " ", ".", " ")

// option names the nodes that a default of the space reaches, by what the draft has.
func (c comparison) option(id domain.NodeID, d domain.ChangedDefault) (sign string, texts []string) {
	switch {
	case d.Was == "":
		sign = "+"
	case d.Now == "":
		sign = "−"
	default:
		sign = "·"
	}
	name := optionName.Replace(d.Key)
	value := cmp.Or(d.Now, d.Was)
	if id != "" {
		return sign, []string{c.name(id), name, value}
	}
	if outside := map[string]string{"stun": "STUN servers", "nostr": "Nostr relays"}[d.Key]; outside != "" {
		return sign, []string{outside, map[bool]string{true: "public", false: value}[value == "on"]}
	}
	reaches := "no node"
	if slices.Contains(domain.SwitchNames, domain.Switch(d.Key)) {
		reaches = "new nodes"
	} else if all := c.now.Followers(d.Key); len(all) > 0 {
		names := make([]string, len(all))
		for i, id := range all {
			names[i] = c.name(id)
		}
		reaches = strings.Join(names, ", ")
	}
	return sign, []string{name + " " + value, "for", reaches}
}

func names(switches domain.Switches) string {
	var words []string
	for _, name := range switches.Names() {
		words = append(words, string(name))
	}
	return strings.Join(words, ", ")
}

// address tells a new address from an old one kept beside it.
func address(now, was []netip.Addr) (sign string, texts []string) {
	switch {
	case len(now) > 1 && now[0] != was[0]:
		return "·", []string{now[0].String(), "and", now[1].String()}
	case now[0] != was[0]:
		return "·", []string{now[0].String()}
	case len(now) > 1:
		return "+", []string{now[1].String()}
	}
	return "−", []string{was[1].String()}
}

func (c comparison) link(p domain.Pair) (sign string, texts []string) {
	name, now := c.names(p, " – "), c.now.Link(p)
	switch {
	case now == nil:
		return "−", []string{name, "link"}
	case c.old.Link(p) == nil:
		return "+", []string{name, "link"}
	}
	was := c.old.Link(p)
	suspends := map[string]string{"": "suspends as the nodes say", "true": "suspends when idle", "false": "stays open"}[now.Suspend]
	if slices.Equal(now.Transports, was.Transports) {
		return "·", []string{name, suspends}
	}
	var order []string
	for _, t := range now.Transports {
		if !t.Off {
			order = append(order, t.Name)
		}
	}
	if order == nil {
		order = []string{"off"}
	}
	if now.Suspend == was.Suspend {
		return "·", []string{name, strings.Join(order, ", then ")}
	}
	return "·", []string{name, strings.Join(order, ", then ") + ", " + suspends}
}

// title says what a map changed.
func title(was, now domain.Network) string {
	changes := compare(was, now).changes()
	if len(changes) == 0 {
		return "other settings"
	}
	var words []string
	if changes[0].Sign == "−" {
		words = append(words, "−")
	}
	for _, w := range changes[0].Words {
		words = append(words, w.Text)
	}
	if len(changes) > 1 {
		words = append(words, fmt.Sprintf("and %d more", len(changes)-1))
	}
	return strings.Join(words, " ")
}
