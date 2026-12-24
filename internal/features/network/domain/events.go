package domain

import "github.com/KucherenkoIvan/go-kernel/ddd"

const MachineMovedEventName = "MachineMovedEvent"

type MachineMovedData struct {
	ID MachineID
}

type MachineMovedEvent = ddd.Event[MachineMovedData]

func NewMachineMovedEvent(data MachineMovedData) MachineMovedEvent {
	return ddd.NewEvent(MachineMovedEventName, data)
}
