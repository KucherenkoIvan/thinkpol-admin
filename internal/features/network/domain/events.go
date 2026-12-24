package domain

import "github.com/KucherenkoIvan/go-kernel/ddd"

const MachineMovedEventName = "MachineMovedEvent"

type MachineMovedEvent = ddd.Event[struct{}]

func NewMachineMovedEvent() MachineMovedEvent {
	return ddd.NewEvent(MachineMovedEventName, struct{}{})
}
