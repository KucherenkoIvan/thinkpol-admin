package domain

import "github.com/KucherenkoIvan/go-kernel/ddd"

const SpaceChangedEventName = "SpaceChangedEvent"

type SpaceChangedEvent = ddd.Event[struct{}]

func NewSpaceChangedEvent() SpaceChangedEvent {
	return ddd.NewEvent(SpaceChangedEventName, struct{}{})
}
