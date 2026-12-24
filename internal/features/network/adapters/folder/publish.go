package folder

import (
	"context"
	"errors"
	"time"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/links"
)

// Build makes the next map of the space as it was read.
func (f *Folder) Build(_ context.Context, s domain.Space, anyway bool) error {
	r, err := f.read()
	if err != nil {
		return err
	}
	if r.text != s.Read || r.broken != "" {
		return domain.Refuse("spec.yaml was changed meanwhile")
	}
	keys, err := devmap.LoadKeys(f.links.KeysDir, r.draft.Spec)
	if err == nil {
		_, err = devmap.BuildFile(r.draft.Spec, keys, devmap.BuildOptions{
			KeysDir: f.links.KeysDir, Out: f.links.Map, Now: time.Now(), AllowCutOff: anyway,
		})
	}
	return f.refusal(err)
}

// Invite makes a link to the server. With an error too it only wasn't sent.
func (f *Folder) Invite(ctx context.Context, device, server domain.Node) (*domain.Invite, error) {
	r, err := f.read()
	if err != nil {
		return nil, err
	}
	via := r.past[0].name(server.ID)
	if via == "" {
		return nil, domain.Refuse("publish " + server.Name + " first")
	}
	url, _, err := f.links.New(ctx, time.Now(), device.Name, via)
	if url == "" {
		return nil, f.refusal(err)
	}
	published, rerr := devmap.ReadPublished(f.links.KeysDir, time.Now())
	if rerr != nil {
		return nil, rerr
	}
	place, rerr := published.Place(device.Name)
	if rerr != nil {
		return nil, rerr
	}
	return &domain.Invite{Name: device.Name, Place: domain.NodeID(place.Node), URL: url, Expires: place.Until}, f.unsent(err)
}

// Approve lets the machine that shows the code in, as the device is drawn.
func (f *Folder) Approve(ctx context.Context, device domain.Node, code string) error {
	r, err := f.read()
	if err != nil {
		return err
	}
	a := links.Answer{Name: device.Name}
	if device.Exit != "" {
		if a.Exit = r.past[0].name(device.Exit); a.Exit == "" {
			return domain.Refuse("publish its exit first")
		}
		on := true
		a.Tunnel = &on
	}
	approval, err := f.links.Approve(ctx, time.Now(), device.Invite.Name, code, a)
	if approval.Version != 0 { // the map is there, it only wasn't sent
		return f.unsent(err)
	}
	return f.refusal(err)
}

func (f *Folder) Decline(ctx context.Context, invite domain.Invite) error {
	c, err := f.links.Decline(ctx, time.Now(), invite.Name)
	if c.Version != 0 {
		return f.unsent(err)
	}
	return f.refusal(err)
}

func (f *Folder) unsent(err error) error {
	if why := errors.Unwrap(err); why != nil {
		err = why
	}
	return f.refusal(err)
}

// Codes are those of the machines that ask to join.
func (f *Folder) Codes(ctx context.Context) (map[domain.NodeID]string, error) {
	all, err := f.links.List(ctx, time.Now())
	codes := map[domain.NodeID]string{}
	for _, l := range all {
		if l.Code != "" {
			codes[domain.NodeID(l.Node)] = l.Code
		}
	}
	return codes, err
}
