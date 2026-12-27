package edit

import (
	"errors"
	"time"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// Pull is what a line pulled to a node would do.
type Pull struct {
	To   domain.NodeID `json:"to"`
	Says string        `json:"says"`
	Can  bool          `json:"can"`
}

// NewPulls answers for every node that the line may end at.
func NewPulls(m domain.CanvasReadModel, layer domain.Layer, from domain.NodeID, now time.Time) ([]Pull, error) {
	draft := current(m, now).Draft
	start := draft.Node(from)
	if start == nil {
		return nil, &domain.NotFoundError{}
	}
	pulls := []Pull{}
	for _, n := range draft.Nodes {
		if n.ID == from {
			continue
		}
		_, err := domain.Pull(draft, m.Maps[0].Network, layer, from, n.ID)
		pull := Pull{To: n.ID, Can: err == nil}
		var refused *domain.Refusal
		switch {
		case errors.As(err, &refused):
			pull.Says = refused.Reason
		case layer == domain.Physical:
			pull.Says = "link " + start.Name + " – " + n.Name
		case start.Kind == n.Kind:
			pull.Says = start.Name + " ↔ " + n.Name
		case n.Kind == domain.Server:
			pull.Says = start.Name + ": internet through " + n.Name
		default:
			pull.Says = n.Name + ": internet through " + start.Name
		}
		pulls = append(pulls, pull)
	}
	return pulls, nil
}
