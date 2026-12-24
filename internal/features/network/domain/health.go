package domain

import "time"

// Health is what the thinkpol on this machine knows of the live network; of the
// rest nothing is known.
type Health struct {
	// Problem is why nothing is known at all.
	Problem string
	// Self is this machine: new maps go out from it. Empty while that is unknown.
	Self NodeID
	// Builds are of the maps that this machine and the servers it asks run.
	Builds map[NodeID]uint64
	Links  map[Pair]LinkHealth // this machine's
	// Codes are those of the machines that ask to join, by their invites' places:
	// both screens show the same.
	Codes map[NodeID]string
	// Sent is when the last map was handed in by the app.
	Sent time.Time
}

type LinkHealth struct {
	Up        bool
	Since     time.Time // of Up
	Transport string    // in use
	Traffic   float64   // Mbit/s
}

// Samples are the last hour of one link, the newest last.
type Samples struct {
	// Delays are in milliseconds, 0 where nothing came through.
	Delays []float64 `json:"delays"`
}
