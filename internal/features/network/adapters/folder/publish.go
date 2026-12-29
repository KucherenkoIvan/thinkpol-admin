package folder

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
	"github.com/KucherenkoIvan/thinkpol-vpn/telemetry"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/links"
)

const takeTime = 10 * time.Second

// Build makes the next map of the space as it was read.
func (f *Folder) Build(_ context.Context, space *domain.Space, computer domain.NodeID, anyway bool) error {
	r, err := f.readFor(space)
	if err != nil {
		return err
	}
	id, err := netmap.ParseNodeID(string(computer))
	if err != nil {
		return f.outcome(err)
	}
	keys, err := devmap.LoadKeys(f.links.KeysDir, r.draft.Spec)
	if err == nil {
		_, err = devmap.BuildFile(r.draft.Spec, keys, devmap.BuildOptions{
			KeysDir: f.links.KeysDir, Out: f.links.Map, Now: time.Now(), AllowCutOff: anyway, Computer: id,
		})
	}
	return f.outcome(err)
}

// Invite makes a link to the server. With an error too it only wasn't sent.
func (f *Folder) Invite(ctx context.Context, device, server string) (*domain.Invite, error) {
	f.taken(ctx)
	url, _, err := f.links.New(ctx, time.Now(), device, server)
	if url == "" {
		return nil, f.outcome(err)
	}
	published, rerr := devmap.ReadPublished(f.links.KeysDir, time.Now())
	if rerr != nil {
		return nil, f.outcome(rerr)
	}
	place, rerr := published.Place(device)
	if rerr != nil {
		return nil, f.outcome(rerr)
	}
	return &domain.Invite{Name: device, Place: domain.NodeID(place.Node), URL: url, Expires: place.Until}, f.unsent(err)
}

// taken waits for this computer to run the last map, which it looks for every few
// seconds. The next is refused before, with the reason if it never does.
func (f *Folder) taken(ctx context.Context) {
	r, _ := f.read() // what it said last, if it fails
	ctx, cancel := context.WithTimeout(ctx, takeTime)
	defer cancel()
	_ = links.WaitHere(ctx, f.links.Thinkpol, r.live.Version)
}

func (f *Folder) Approve(ctx context.Context, device domain.Node, exit, code string) error {
	f.taken(ctx)
	a := links.Answer{Name: device.Name, LAN: &device.LAN, Tunnel: &device.Tunnel, Exit: exit}
	approval, err := f.links.Approve(ctx, time.Now(), device.Invite.Name, code, a)
	if approval.Version != 0 { // the map is there, it only wasn't sent
		return f.unsent(err)
	}
	return f.outcome(err)
}

func (f *Folder) Decline(ctx context.Context, invite string) error {
	f.taken(ctx)
	c, err := f.links.Decline(ctx, time.Now(), invite)
	if c.Version != 0 {
		return f.unsent(err)
	}
	return f.outcome(err)
}

// unsent leaves out what to do about it by hand: Publish does it here.
func (f *Folder) unsent(err error) error {
	if why := errors.Unwrap(err); why != nil {
		err = why
	}
	return f.outcome(err)
}

func (f *Folder) Requests(sealed map[string][]byte) (map[string]domain.JoinRequest, error) {
	asking, err := f.links.Requests(sealed, time.Now())
	requests := map[string]domain.JoinRequest{}
	for place, r := range asking {
		requests[place] = domain.JoinRequest{Code: r.Code, LAN: r.LAN, Tunnel: r.Tunnel}
	}
	return requests, err
}

func (f *Folder) Records(node domain.NodeID, sealed [][]byte) (records []domain.Record, unreadable bool, err error) {
	sealed = slices.DeleteFunc(slices.Clone(sealed), func(b []byte) bool { return len(b) == 0 })
	if len(sealed) == 0 {
		return nil, false, nil
	}
	id, err := netmap.ParseNodeID(string(node))
	if err != nil {
		return nil, false, err
	}
	published, err := devmap.ReadPublished(f.links.KeysDir, time.Now())
	if err != nil {
		return nil, false, err
	}
	for _, b := range sealed {
		r, err := telemetry.Open(published.AppKey(), id, b)
		if unreadable = err != nil; !unreadable {
			records = append(records, recordOf(r))
		}
	}
	return records, unreadable, nil
}

func recordOf(r telemetry.Record) domain.Record {
	states := map[telemetry.State]domain.LinkState{telemetry.Up: domain.LinkUp, telemetry.Down: domain.LinkDown, telemetry.Suspended: domain.LinkSuspended}
	of := domain.Record{At: r.At, Links: map[domain.NodeID]domain.LinkRecord{}, Problems: r.Problems}
	for _, l := range r.Links {
		to := domain.LinkRecord{State: states[l.State], Since: l.Since, Transport: l.Transport, Failure: l.LastFailure}
		if l.Figures != nil {
			to.Delay, to.Bytes = l.Figures.RoundTrip, l.Figures.BytesIn+l.Figures.BytesOut
		}
		of.Links[domain.NodeID(l.Neighbor.String())] = to
	}
	return of
}
