package domain

import "time"

// Health is what is known about the live network right now.
type Health struct {
	// Silent nodes don't answer, since then; Down links carry nothing though
	// both ends answer.
	Silent map[NodeID]time.Time
	Down   map[Pair]time.Time
	// Traffic is in Mbit/s.
	Traffic map[Pair]float64
}

// Samples are the last hour of one link, the newest last.
type Samples struct {
	Loss float64 `json:"loss"` // percent, now
	// Delays are in milliseconds, 0 where nothing came through.
	Delays []float64 `json:"delays"`
}
