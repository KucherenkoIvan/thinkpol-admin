package domain

// CanvasReadModel is what the canvas is drawn from: what was saved, beside what the
// folder says now.
type CanvasReadModel struct {
	Folder
	Draft            Network
	CanUndo, CanRedo bool // from that draft
	Positions        map[NodeID]Position
	Machines         map[NodeID]Machine
	Computer         NodeID
	Restored         Restored
	Backups          string
}
