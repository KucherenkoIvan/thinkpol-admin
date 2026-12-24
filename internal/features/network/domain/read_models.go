package domain

// Drawing is what the canvas shows.
type Drawing struct {
	Machines []DrawnMachine `json:"machines"`
	Links    []DrawnLink    `json:"links"`
}

type DrawnMachine struct {
	ID   MachineID   `json:"id"`
	Name string      `json:"name"`
	Kind MachineKind `json:"kind"`
	X    float64     `json:"x"`
	Y    float64     `json:"y"`
}

type DrawnLink struct {
	From MachineID `json:"from"`
	To   MachineID `json:"to"`
}
