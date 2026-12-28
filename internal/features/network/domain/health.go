package domain

import "time"

// Health is what the thinkpol on this computer knows of the live network; of the
// rest nothing is known.
type Health struct {
	// Problem is why nothing is known at all.
	Problem string
	// NoSpace: the thinkpol here is in none, so it takes a first map.
	NoSpace bool
	// Self is this computer: new maps go out from it. Empty while that is unknown.
	Self NodeID
	// Builds are of the maps that this computer and the servers it asks run.
	Builds map[NodeID]uint64
	Links  map[Pair]LinkHealth // this computer's
	// Codes are the join codes of the machines that ask to join, by their invites' places:
	// both screens show the same.
	Codes map[string]string
	// Sent is when the last map was handed in by the app.
	Sent time.Time
}

// WithComputer is the health of a space that this computer is to join with its first map:
// it is that node already, and has no map.
func (h Health) WithComputer(id NodeID, last Map) Health {
	switch {
	case !h.NoSpace:
	case id != "":
		h.Self, h.Builds = id, map[NodeID]uint64{id: 0}
	case last.Version > 0:
		h.Problem = "this computer is in no space"
	}
	return h
}

type LinkHealth struct {
	Up        bool
	Since     time.Time // of Up
	Transport string    // in use
	Traffic   float64   // Mbit/s
}
