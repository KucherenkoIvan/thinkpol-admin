package domain

import "time"

// Health is what the thinkpol on this computer knows of the live network; of the
// rest nothing is known.
type Health struct {
	// Problem is why nothing is known at all.
	Problem string
	// Joins: the thinkpol here isn't in this space, whatever other it runs, so it takes a
	// first map.
	Joins bool
	// Newer: this computer runs a map that isn't of this folder.
	Newer bool
	// LetsOut: this computer can be an exit node, which a member's machine is on Linux alone.
	LetsOut bool
	// Self is this computer: new maps go out from it. Empty while that is unknown.
	Self NodeID
	// Builds are of the maps that this computer and the servers it asks run.
	Builds map[NodeID]uint64
	Links  map[Pair]LinkHealth // this computer's
	// Telemetry is by who told it, this computer among them.
	Telemetry map[NodeID]Telemetry
	// Asked is since when the nodes are asked again and again: silence says something then.
	// Zero while they only tell what changes.
	Asked time.Time
	// Requests are by the places of their invites.
	Requests map[string]JoinRequest
	// Refuses are the switches that the map has on for this computer and its config.json
	// doesn't allow, and Allow is what the admin runs here so that it does.
	Refuses Switches
	Allow   string
	// Sent is when the last map was handed in by the app.
	Sent time.Time
}

// Check refuses what goes out from here while nothing is known.
func (h Health) Check() error {
	if h.Problem != "" {
		return Refuse(h.Problem)
	}
	return nil
}

// CheckNext is Check for a map after the first, which only a node of the space can send.
func (h Health) CheckNext(last Map, now time.Time) error {
	switch {
	case !h.Joins || last.Version == 0:
		return h.Check()
	case last.OnItsWay(h, now):
		return Refuse("a map is on its way")
	}
	return Refuse("this computer isn't in this space")
}

// Online: this computer has a link to the node, maybe at rest, or knows its map and of no link that is down.
func (h Health) Online(id NodeID) bool {
	if mine, _ := h.Telemetry[h.Self].of(id); mine.there() {
		return true
	}
	_, known := h.Builds[id]
	l, linked := h.Links[Between(h.Self, id)]
	return known && (!linked || l.Up)
}

// WithComputer is the health of a space that this computer is to join with its first map:
// it is that node already, and has no map. The folder of a restored space is behind the
// nodes, which is no problem: its next map is newer than theirs.
func (h Health) WithComputer(id NodeID, last Map, restored Restored) Health {
	switch {
	case h.Newer && !restored.Is():
		h.Problem = "there is a newer map than this folder's"
	case !h.Joins:
	case id != "":
		h.Self, h.Builds = id, map[NodeID]uint64{id: 0}
	case last.Version > 0 && !restored.Is():
		h.Problem = "this computer isn't in this space"
	}
	return h
}

type LinkHealth struct {
	Up        bool
	Since     time.Time // of Up
	Transport string    // in use
	Traffic   float64   // Mbit/s
}
