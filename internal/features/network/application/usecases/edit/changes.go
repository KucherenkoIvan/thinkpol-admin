package edit

import (
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// versions are a network before and after.
type versions struct {
	old, now domain.Network
	all      domain.Network // the nodes of both
}

func compare(old, now domain.Network) versions {
	v := versions{old: old, now: now}
	v.all.Nodes = slices.Concat(now.Nodes, gone(old.Nodes, now.Nodes, func(n domain.Node) domain.NodeID { return n.ID }))
	return v
}

// gone are the old ones that aren't there now.
func gone[T any, K comparable](old, now []T, key func(T) K) []T {
	return slices.DeleteFunc(slices.Clone(old), func(o T) bool {
		return slices.ContainsFunc(now, func(n T) bool { return key(n) == key(o) })
	})
}

func (v versions) name(id domain.NodeID) string { return v.all.Node(id).Name }

func (v versions) names(p domain.Pair, between string) string {
	a, b := v.all.Ends(p)
	return v.name(a) + between + v.name(b)
}

func (v versions) changes() []Change {
	changes := []Change{}
	for _, c := range domain.Changes(v.old, v.now) {
		sign, texts := v.says(c)
		changes = append(changes, change(c, sign, texts...))
	}
	return changes
}

// change takes loud and quiet words in turn.
func change(c domain.Change, sign string, texts ...string) Change {
	line := Change{ID: c.ID(), Sign: sign, On: c.On}
	for i, text := range texts {
		line.Words = append(line.Words, Word{Text: text, Quiet: i%2 == 1})
	}
	return line
}

func (v versions) says(c domain.Change) (sign string, texts []string) {
	id, pair := domain.NodeID(c.On), domain.ParsePair(c.On)
	was, now := v.old.Node(id), v.now.Node(id)
	switch c.What {
	case domain.NodeChange:
		if now == nil {
			return "−", []string{was.Name}
		}
		return "+", []string{now.Name, string(now.Kind)}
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
		return v.link(pair)
	case domain.ExitChange:
		switch {
		case v.old.ExitFor(id) == "":
			return "+", []string{now.Name, "internet through", v.name(now.Exit)}
		case now.Exit == "":
			return "−", []string{now.Name, "internet through", v.name(was.Exit)}
		}
		return "·", []string{now.Name, "internet through", v.name(now.Exit)}
	case domain.TalkChange:
		if sign = "−"; slices.Contains(v.now.Talks, pair) {
			sign = "+"
		}
		return sign, []string{v.names(pair, " ↔ ")}
	case domain.SitesChange:
		sites := "no sites"
		if all := v.now.SitesThrough(id); len(all) > 0 {
			sites = strings.Join(all, ", ")
		}
		return "·", []string{sites, "through", v.name(id)}
	}
	return "·", []string{"spec.yaml", "other settings"}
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

func (v versions) link(p domain.Pair) (sign string, texts []string) {
	name, now := v.names(p, " – "), v.now.Link(p)
	switch {
	case now == nil:
		return "−", []string{name, "link"}
	case v.old.Link(p) == nil:
		return "+", []string{name, "link"}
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
	return "·", []string{name, strings.Join(order, ", then ")}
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
