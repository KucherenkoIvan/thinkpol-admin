// Package domain describes a network as it is drawn: machines, the links
// between them, and each machine's place on the canvas.
package domain

import "math"

type MachineID string

type MachineKind string

const (
	Server MachineKind = "server"
	Device MachineKind = "device"
)

type Machine struct {
	ID   MachineID
	Name string
	Kind MachineKind
}

type Link struct {
	From, To MachineID
}

type Network struct {
	Machines []Machine
	Links    []Link
}

func (n Network) Has(id MachineID) bool {
	for _, m := range n.Machines {
		if m.ID == id {
			return true
		}
	}
	return false
}

type Place struct {
	X, Y float64
}

// maxDistance from the canvas's origin along each axis.
const maxDistance = 1_000_000

func (p Place) Check() error {
	if math.Abs(p.X) > maxDistance || math.Abs(p.Y) > maxDistance {
		return &PlaceTooFarError{}
	}
	return nil
}

// Drawing puts every machine at its stored place; one nobody has moved yet
// goes in a row, servers above devices.
func (n Network) Drawing(places map[MachineID]Place) Drawing {
	d := Drawing{Machines: []DrawnMachine{}, Links: []DrawnLink{}}
	inRow := map[MachineKind]float64{}
	for _, m := range n.Machines {
		place, moved := places[m.ID]
		if !moved {
			place.X = inRow[m.Kind] * 200
			if m.Kind != Server {
				place.Y = 200
			}
		}
		inRow[m.Kind]++
		d.Machines = append(d.Machines, DrawnMachine{ID: m.ID, Name: m.Name, Kind: m.Kind, X: place.X, Y: place.Y})
	}
	for _, l := range n.Links {
		d.Links = append(d.Links, DrawnLink(l))
	}
	return d
}
