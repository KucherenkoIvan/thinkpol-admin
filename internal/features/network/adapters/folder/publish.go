package folder

import (
	"context"
	"errors"
	"time"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/links"
)

const takeTime = 10 * time.Second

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
	via, err := r.published(server.ID)
	if err != nil {
		return nil, err
	}
	if r.broken != "" { // the link couldn't be saved
		return nil, domain.Refuse(r.broken)
	}
	f.taken(ctx, r)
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

// published is a server's name, the same in the last map and in the spec: a
// machine that joins goes into both.
func (r reading) published(server domain.NodeID) (string, error) {
	name := r.draft.name(server)
	if r.past[0].name(server) != name {
		return "", domain.Refuse("publish " + name + " first")
	}
	return name, nil
}

// taken waits for this machine to run the last map, which it looks for every few
// seconds. The next is refused before, with the reason if it never does.
func (f *Folder) taken(ctx context.Context, r reading) {
	ctx, cancel := context.WithTimeout(ctx, takeTime)
	defer cancel()
	_ = links.WaitHere(ctx, f.links.Thinkpol, r.live.Version)
}

// Approve lets the machine that shows the code in, as the device is drawn.
func (f *Folder) Approve(ctx context.Context, device, server domain.Node, code string) error {
	r, err := f.read()
	if err != nil {
		return err
	}
	if _, err := r.published(server.ID); err != nil {
		return err
	}
	a := links.Answer{Name: device.Name}
	if device.Exit != "" {
		if a.Exit, err = r.published(device.Exit); err != nil {
			return err
		}
		on := true
		a.Tunnel = &on
	}
	f.taken(ctx, r)
	approval, err := f.links.Approve(ctx, time.Now(), device.Invite.Name, code, a)
	if approval.Version != 0 { // the map is there, it only wasn't sent
		return f.unsent(err)
	}
	return f.refusal(err)
}

func (f *Folder) Decline(ctx context.Context, invite domain.Invite) error {
	r, err := f.read()
	if err != nil {
		return err
	}
	f.taken(ctx, r)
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
func (f *Folder) Codes(sealed map[string][]byte) (map[string]string, error) {
	return f.links.Codes(sealed, time.Now())
}
