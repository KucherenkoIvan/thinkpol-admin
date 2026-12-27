package edit

import (
	"maps"
	"slices"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

const (
	columnWidth  = 352 // from a column of devices to the servers
	deviceColumn = 280 // from one column of devices to the next
	deviceRow    = 104
	serverRow    = 140
	perColumn    = 8
)

// Arrange puts devices on the left and servers beside them.
func Arrange(s *domain.Space) error {
	s.Arrange(arranged(s.Snapshot().Draft.Nodes))
	return nil
}

// Add puts a new device at a position, or without one below the others.
func Add(at *domain.Position, added *domain.NodeID) domain.Action {
	return func(s *domain.Space) (err error) {
		if at == nil {
			state := s.Snapshot()
			free := free(state.Positions, state.Draft.Nodes, domain.Device)
			at = &free
		}
		*added, err = s.Add(*at)
		return err
	}
}

// filled gives every node a position that has none yet.
func filled(positions map[domain.NodeID]domain.Position, draft, live domain.Network) map[domain.NodeID]domain.Position {
	positions = maps.Clone(positions)
	if len(positions) == 0 {
		positions = arranged(draft.Nodes)
	}
	for _, n := range slices.Concat(draft.Nodes, live.Nodes) {
		if _, ok := positions[n.ID]; !ok {
			positions[n.ID] = free(positions, draft.Nodes, n.Kind)
		}
	}
	return positions
}

func free(positions map[domain.NodeID]domain.Position, nodes []domain.Node, kind domain.Kind) domain.Position {
	free := domain.Position{}
	if kind == domain.Server {
		free.X = columnWidth
	}
	first := true
	for _, n := range nodes {
		if p, ok := positions[n.ID]; ok && n.Kind == kind {
			if first {
				free = p
			}
			free.Y, first = max(free.Y, p.Y), false
		}
	}
	if !first {
		free.Y += deviceRow
	}
	return free
}

func arranged(nodes []domain.Node) map[domain.NodeID]domain.Position {
	devices, servers := 0, 0
	for _, n := range nodes {
		if n.Kind == domain.Device {
			devices++
		} else {
			servers++
		}
	}
	columns := max(1, (devices+perColumn-1)/perColumn)
	rows := (devices + columns - 1) / columns
	device, server := 0, 0
	positions := map[domain.NodeID]domain.Position{}
	for _, n := range nodes {
		if n.Kind == domain.Device {
			column := device / rows
			// every other column is half a row lower, so that links pass between
			positions[n.ID] = domain.Position{X: float64(column * deviceColumn), Y: float64(device%rows*deviceRow + column%2*deviceRow/2)}
			device++
		} else {
			positions[n.ID] = domain.Position{
				X: float64((columns-1)*deviceColumn + columnWidth),
				Y: float64((rows-1)*deviceRow/2 - (servers-1)*serverRow/2 + server*serverRow),
			}
			server++
		}
	}
	return positions
}
