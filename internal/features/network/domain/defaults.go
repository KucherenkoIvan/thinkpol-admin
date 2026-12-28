package domain

import (
	"slices"
	"strings"
)

// Default is what a node does where neither its member nor its config.json says. The
// space's hold for every node without its own.
type Default struct {
	Key, Value string // the value is empty where nobody gave one
	// Own is not so for a value that a node has from the space.
	Own bool
}

// own is empty for one that is from the space, or from nobody.
func own(all []Default, key string) string {
	if d := find(all, func(d Default) bool { return d.Key == key }); d != nil && d.Own {
		return d.Value
	}
	return ""
}

// defaultsOf a node, or of the space for no id.
func (n *Network) defaultsOf(id NodeID) *[]Default {
	if id == "" {
		return &n.Defaults
	}
	if node := n.Node(id); node != nil {
		return &node.Defaults
	}
	return nil
}

// SetDefault gives a node, or the space for no id, a value of its own. An empty one takes
// it away. The values that nodes have from the space are as before until the draft is written.
func SetDefault(id NodeID, key, value string) Edit {
	return func(n *Network) error {
		all := n.defaultsOf(id)
		if all == nil || !slices.ContainsFunc(*all, func(d Default) bool { return d.Key == key }) {
			return &NotFoundError{}
		}
		if value == "" && (key == "stun" || key == "nostr") {
			for _, o := range n.Nodes {
				if o.Invite != nil && slices.ContainsFunc(n.Links, func(l Link) bool { return l.Has(o.ID) && len(n.Node(l.Other(o.ID)).Endpoints) == 0 }) {
					return Refuse(o.Name + " is still to join by it")
				}
			}
		}
		putDefault(all, key, strings.TrimSpace(value))
		return nil
	}
}

func putDefault(all *[]Default, key, value string) {
	if value == own(*all, key) {
		return
	}
	next := Default{Key: key, Value: value, Own: value != ""}
	if d := find(*all, func(d Default) bool { return d.Key == key }); d != nil {
		*d = next
	} else {
		*all = append(*all, next)
	}
}

// ChangedDefault is of a value that a node, or the space, has of its own.
type ChangedDefault struct{ Key, Was, Now string }

func ChangedDefaults(was, now []Default) []ChangedDefault {
	var all []ChangedDefault
	for _, d := range slices.Concat(now, was) {
		c := ChangedDefault{d.Key, own(was, d.Key), own(now, d.Key)}
		if c.Was != c.Now && !slices.Contains(all, c) {
			all = append(all, c)
		}
	}
	return all
}

// Followers are the nodes that get a default from the space. A node can have a timing's
// field that the space's doesn't reach: none of its links has that transport.
func (n Network) Followers(key string) []NodeID {
	var all []NodeID
	for _, o := range n.Nodes {
		if d := find(o.Defaults, func(d Default) bool { return d.Key == key }); d != nil && !d.Own && d.Value == own(n.Defaults, key) {
			all = append(all, o.ID)
		}
	}
	return all
}

// SwitchDefaults are those that are on for a machine that is added.
func (n Network) SwitchDefaults() (on Switches) {
	for _, name := range SwitchNames {
		on = on.With(name, own(n.Defaults, string(name)) == "on")
	}
	return on
}

// Needs says that both ends of the link need the same value of an option.
func (l Link) Needs(key string) bool {
	timing, of := strings.CutPrefix(key, "transports.")
	return key == "link_redial_interval_ms" ||
		of && slices.ContainsFunc(l.Transports, func(t Transport) bool { return !t.Off && strings.HasPrefix(timing, t.Name+".") })
}
