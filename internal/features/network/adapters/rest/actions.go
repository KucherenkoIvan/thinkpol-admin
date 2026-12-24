package rest

import (
	"context"
	"strconv"

	"github.com/KucherenkoIvan/go-kernel/httpapi"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// ActionRequest is one thing the owner did. Do says which; the others are its
// arguments, and what On is (a node, a pair, a change) depends on it, as To does.
type ActionRequest struct {
	Do    string        `json:"do" binding:"required"`
	On    string        `json:"on"`
	To    string        `json:"to"`
	Layer string        `json:"layer"`
	Place *PlaceRequest `json:"place"`
}

type PlaceRequest struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// ActionResponse has the id of a node that was added.
type ActionResponse struct {
	Added string `json:"added"`
}

func (h *Handlers) do(ctx context.Context, r ActionRequest) (added domain.NodeID, err error) {
	node := domain.NodeID(r.On)
	switch r.Do {
	case "pull":
		return "", h.act.Pull(ctx, domain.Layer(r.Layer), node, domain.NodeID(r.To))
	case "remove":
		return "", h.act.Cut(ctx, domain.Remove(node))
	case "unlink":
		return "", h.act.Cut(ctx, domain.Unlink(domain.ParsePair(r.On)))
	case "publish":
		return "", h.act.Publish(ctx, r.To == "anyway")
	case "new-invite":
		return "", h.act.NewInvite(ctx, node)
	case "approve":
		return "", h.act.Approve(ctx, node, r.To)
	case "decline":
		return "", h.act.Decline(ctx, node)
	}
	action, known := r.action(&added)
	if !known {
		return "", httpapi.BadRequest("unknown_action", nil)
	}
	return added, h.act.Act(ctx, action)
}

func (r ActionRequest) action(added *domain.NodeID) (domain.Action, bool) {
	node, pair := domain.NodeID(r.On), domain.ParsePair(r.On)
	var place *domain.Place
	if r.Place != nil {
		place = &domain.Place{X: r.Place.X, Y: r.Place.Y}
	}
	edits := map[string]domain.Edit{
		"rename":           domain.Rename(node, r.To),
		"address":          domain.SetAddress(node, r.To),
		"port":             domain.SetPort(node, r.To),
		"drop-old-address": domain.DropOldAddress(node),
		"raise-transport":  domain.RaiseTransport(pair, r.To),
		"switch-transport": domain.SwitchTransport(pair, r.To),
		"exit":             domain.SetExit(node, domain.NodeID(r.To)),
		"switch-talk":      domain.SwitchTalk(pair),
		"add-site":         domain.AddSite(node, r.To),
		"remove-site":      domain.RemoveSite(node, r.To),
	}
	if edit, ok := edits[r.Do]; ok {
		return domain.Do(edit), true
	}
	actions := map[string]domain.Action{
		"arrange":            (*domain.Space).Arrange,
		"undo":               (*domain.Space).Undo,
		"redo":               (*domain.Space).Redo,
		"take-back":          func(s *domain.Space) error { return s.TakeBack(r.On) },
		"take-all-back":      (*domain.Space).TakeAllBack,
		"keep-old-addresses": (*domain.Space).KeepOldAddresses,
		"restore": func(s *domain.Space) error {
			version, _ := strconv.Atoi(r.On)
			return s.Restore(version)
		},
		"add": func(s *domain.Space) (err error) {
			*added, err = s.Add(place)
			return err
		},
		"move": func(s *domain.Space) error {
			if place == nil {
				return &domain.NotFoundError{}
			}
			return s.Move(node, *place)
		},
	}
	action, ok := actions[r.Do]
	return action, ok
}
