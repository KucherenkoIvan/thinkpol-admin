package rest

import (
	"context"
	"strconv"

	"github.com/KucherenkoIvan/go-kernel/httpapi"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/usecases/edit"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// ActionRequest is one thing the admin did. Do says which; the others are its
// arguments, and what On is (a node, a pair, a change) depends on it, as To does.
type ActionRequest struct {
	Do    string        `json:"do" binding:"required"`
	On    string        `json:"on"`
	To    string        `json:"to"`
	Layer string        `json:"layer"`
	Place *PlaceRequest `json:"place"`
	// LAN and Tunnel are what this computer, or a device that is approved, is to do.
	LAN    bool `json:"lan"`
	Tunnel bool `json:"tunnel"`
	// Option is the key of a default. On is a node, or empty for the space.
	Option string `json:"option"`
	// Backup is a file, and RecoveryKey is to open one: it is kept nowhere.
	Backup      []byte `json:"backup"`
	RecoveryKey string `json:"recoveryKey"`
}

type PlaceRequest struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

// RecoveryKeyResponse goes to the page and nowhere else.
type RecoveryKeyResponse struct {
	Space string `json:"space"`
	File  string `json:"file"`
	Text  string `json:"text"`
}

// ActionResponse has the id of a node that was added, or when the map in the backup was
// made that the key opened.
type ActionResponse struct {
	Added string `json:"added"`
	Of    int64  `json:"of"`
}

func (h *Handlers) do(ctx context.Context, r ActionRequest) (added domain.NodeID, err error) {
	node := domain.NodeID(r.On)
	switch r.Do {
	case "name-space":
		return "", h.begin.Name(ctx, r.To)
	case "have-recovery-key":
		return "", h.begin.HaveRecoveryKey(r.On)
	case "restore-space":
		return "", h.begin.Restore(ctx, r.Backup, r.RecoveryKey)
	case "add-computer":
		return "", h.begin.AddComputer(ctx, domain.Switches{LAN: r.LAN, Tunnel: r.Tunnel})
	case "pull":
		return "", h.act.Pull(ctx, domain.Layer(r.Layer), node, domain.NodeID(r.To))
	case "connect":
		return "", h.setups.Connect(ctx, node, r.To)
	case "accept-key":
		return "", h.setups.Accept(ctx, node, r.To)
	case "switch":
		return "", h.setups.Switch(ctx, node, domain.Switch(r.To))
	case "machine-address":
		return "", h.setups.Set(ctx, node, domain.SetMachineAddress(r.To))
	case "machine-port":
		return "", h.setups.Set(ctx, node, domain.SetMachinePort(r.To))
	case "machine-site":
		return "", h.setups.Set(ctx, node, domain.SetSite(r.To))
	case "set-up":
		return "", h.setups.SetUp(ctx, node)
	case "remove":
		h.setups.Forget(ctx, node)
		return "", h.act.Cut(ctx, domain.Remove(node))
	case "unlink":
		return "", h.act.Cut(ctx, domain.Unlink(domain.ParsePair(r.On)))
	case "publish":
		return "", h.act.Publish(ctx, r.To == "anyway")
	case "new-invite":
		return "", h.act.NewInvite(ctx, node)
	case "approve":
		return "", h.act.Approve(ctx, node, r.To, domain.Switches{LAN: r.LAN, Tunnel: r.Tunnel})
	case "decline":
		return "", h.act.Decline(ctx, node)
	}
	action, known := r.action(&added, h.backups.Folder)
	if !known {
		return "", httpapi.BadRequest("unknown_action", nil)
	}
	return added, h.act.Act(ctx, action)
}

func (r ActionRequest) action(added *domain.NodeID, folder func(string) (string, error)) (domain.Action, bool) {
	node, pair := domain.NodeID(r.On), domain.ParsePair(r.On)
	var at *domain.Position
	if r.Place != nil {
		at = &domain.Position{X: r.Place.X, Y: r.Place.Y}
	}
	edits := map[string]domain.Edit{
		"rename":           domain.Rename(node, r.To),
		"address":          domain.SetAddress(node, r.To),
		"port":             domain.SetPort(node, r.To),
		"drop-old-address": domain.DropOldAddress(node),
		"raise-transport":  domain.RaiseTransport(pair, r.To),
		"switch-transport": domain.SwitchTransport(pair, r.To),
		"suspend":          domain.SetSuspend(pair, r.To),
		"exit":             domain.SetExit(node, domain.NodeID(r.To)),
		"switch-talk":      domain.SwitchTalk(pair),
		"add-site":         domain.AddSite(node, r.To),
		"remove-site":      domain.RemoveSite(r.To),
		"switch-here":      domain.SwitchHere(node, domain.Switch(r.To)),
		"default":          domain.SetDefault(node, r.Option, r.To),
	}
	if e, ok := edits[r.Do]; ok {
		return domain.Do(e), true
	}
	actions := map[string]domain.Action{
		"arrange":            edit.Arrange,
		"undo":               (*domain.Space).Undo,
		"redo":               (*domain.Space).Redo,
		"take-back":          func(s *domain.Space) error { return s.TakeBack(r.On) },
		"take-all-back":      (*domain.Space).TakeAllBack,
		"keep-old-addresses": (*domain.Space).KeepOldAddresses,
		"restore": func(s *domain.Space) error {
			version, _ := strconv.Atoi(r.On)
			return s.Restore(version)
		},
		"add":          edit.Add(at, added),
		"keep-backups": domain.KeepBackups(r.To, folder),
		"add-machine":  edit.AddMachine(at, added),
	}
	if at != nil {
		actions["move"] = func(s *domain.Space) error { return s.Move(node, *at) }
	}
	action, ok := actions[r.Do]
	return action, ok
}
