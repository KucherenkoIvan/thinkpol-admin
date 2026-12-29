// Package links lets a machine into a space by a link (thinkpol-vpn's
// docs/design/control-plane.md "A device joins by a link"): the admin's half.
//
// Each change makes the space's next map from what the last one was built from
// (devmap.Published), so the admin's other edits wait, and hands it to the
// thinkpol installed on this computer. An approved machine is added to the spec's
// file too, or the next map built from that would take it out again.
//
//archcheck:ports-only asks the thinkpol service of this computer about joining, for the commands
package links

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/join"
	"github.com/KucherenkoIvan/thinkpol-vpn/keyfile"
	localapiv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/localapi/v1"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
)

// Space is a space's folder and the thinkpol that takes its maps.
type Space struct {
	KeysDir, Map, Spec string
	Thinkpol           localapiv1.LocalServiceClient
}

// Change is a map that was sent.
type Change struct {
	Version  uint64
	Server   string // the link's
	serverID string
}

// New returns the link's text, with an error too if only sending the map failed:
// the link works once it is sent.
func (s Space) New(ctx context.Context, now time.Time, name, server string) (string, Change, error) {
	p, err := s.open(ctx, now)
	if err != nil {
		return "", Change{}, err
	}
	defer p.Close()
	if err := s.nameFree(p, name, now, nil); err != nil {
		return "", Change{}, err
	}
	id, err := p.ServerID(server)
	if err != nil {
		return "", Change{}, err
	}
	if _, err := s.waiting(ctx, id); err != nil {
		return "", Change{}, fmt.Errorf("%s: %w", server, err)
	}
	link, err := p.AddPlace(name, server)
	if err != nil {
		return "", Change{}, err
	}
	text, err := link.Encode()
	if err != nil {
		return "", Change{}, err
	}
	env, c, err := write(p, id)
	if err != nil {
		return "", c, err
	}
	return text, c, s.send(ctx, env)
}

type State string

const (
	Open      State = "open"
	Asked     State = "asked"
	Approved  State = "approved"
	Connected State = "connected"
	Declined  State = "declined"
	Ended     State = "ended"
)

// Link is one with what is known of its machine.
type Link struct {
	Name, Server string
	// Until is the link's end; once approved, by when its machine has to come in.
	Until time.Time
	State State
	// Request and Code are set when Asked.
	Request join.Request
	Code    string
	// Problem says why the state may be out of date, or what ended the link.
	Problem string
}

// List asks the open links' servers who waits there.
func (s Space) List(ctx context.Context, now time.Time) ([]Link, error) {
	p, err := devmap.ReadPublished(s.KeysDir, now)
	if err != nil {
		return nil, err
	}
	type answer struct {
		waiting []*localapiv1.WaitingJoinRequest
		err     error
	}
	answers := map[string]answer{}
	seen := s.seen(ctx)
	var out []Link
	for _, pl := range p.Places() {
		l := Link{Name: pl.Name, Until: pl.Until, State: Open}
		var there bool
		l.Server, there = p.ServerName(pl.Server)
		switch {
		case pl.Decision == devmap.Declined:
			l.State = Declined
		case pl.Decision == devmap.Approved && seen[pl.Node]:
			l.State = Connected
		case pl.Decision == devmap.Approved:
			l.State = Approved
		case !there:
			l.State, l.Problem = Ended, "its server is gone from the space"
		case !now.Before(pl.Until):
			l.State = Ended
		default:
			a, known := answers[pl.Server]
			if !known {
				a.waiting, a.err = s.waiting(ctx, pl.Server)
				answers[pl.Server] = a
			}
			r, asked, err := requestAt(p, pl, a.waiting)
			if asked {
				l.State = Asked
			}
			if err = errors.Join(a.err, err); err != nil {
				l.Problem = err.Error()
			} else if asked {
				l.Request, l.Code = r, codeOf(p, pl, r)
			}
		}
		out = append(out, l)
	}
	return out, nil
}

// Asking is a join request with its join code.
type Asking struct {
	join.Request
	Code string
}

// Requests are those of the machines that ask to join, by their places: sealed is what
// they left at the servers.
func (s Space) Requests(sealed map[string][]byte, now time.Time) (map[string]Asking, error) {
	p, err := devmap.ReadPublished(s.KeysDir, now)
	if err != nil {
		return nil, err
	}
	asking := map[string]Asking{}
	for _, pl := range p.Places() {
		request, asks := sealed[pl.Node]
		if !asks || pl.Decision != devmap.Undecided {
			continue
		}
		if r, err := join.OpenRequest(p.AppKey(), request); err == nil {
			asking[pl.Node] = Asking{r, codeOf(p, pl, r)}
		}
	}
	return asking, nil
}

// seen are the nodes this one is connected to. One whose lan is off is
// never among them.
func (s Space) seen(ctx context.Context) map[string]bool {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	resp, err := s.Thinkpol.GetStatus(ctx, &localapiv1.GetStatusRequest{})
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	for _, peer := range resp.GetStatus().GetDataPlane().GetPeers() {
		seen[peer.GetNodeId()] = peer.GetLastHandshake() != nil
	}
	return seen
}

func requestAt(p *devmap.Published, pl devmap.Place, waiting []*localapiv1.WaitingJoinRequest) (r join.Request, asked bool, err error) {
	for _, w := range waiting {
		if w.GetPlace() == pl.Node {
			r, err = join.OpenRequest(p.AppKey(), w.GetSealed())
			return r, true, err
		}
	}
	return r, false, nil
}

func codeOf(p *devmap.Published, pl devmap.Place, r join.Request) string {
	return join.Code(p.Space(), pl.Credential, r.WireGuardKey, r.MapKey)
}

// Answer is what the admin decides on a join request; what is unset stays as asked,
// and the name as in the link.
type Answer struct {
	Name        string
	LAN, Tunnel *bool
	// Exit is the server its traffic leaves from; empty: the space's.
	Exit string
}

type Approval struct {
	Change
	Device devmap.Device
	// Unreachable devices have no path to the new one, though both have lan on.
	Unreachable []string
}

// Approve takes the join code its machine shows, and refuses another machine. An error
// with an Approval is as New's.
func (s Space) Approve(ctx context.Context, now time.Time, name, code string, a Answer) (Approval, error) {
	p, err := s.open(ctx, now)
	if err != nil {
		return Approval{}, err
	}
	defer p.Close()
	pl, server, err := undecided(p, name, now)
	if err != nil {
		return Approval{}, err
	}
	waiting, err := s.waiting(ctx, pl.Server)
	if err != nil {
		return Approval{}, fmt.Errorf("%s: %w", server, err)
	}
	r, asked, err := requestAt(p, *pl, waiting)
	switch {
	case !asked:
		return Approval{}, devmap.Refuse("no machine has used %s's join link yet", name)
	case err != nil:
		return Approval{}, devmap.Refuse("the join request can't be read (%w): decline it", err)
	case strings.Join(strings.Fields(code), "") != strings.ReplaceAll(codeOf(p, *pl, r), " ", ""):
		return Approval{}, devmap.Refuse("the machine that used %s's join link shows another join code than %s: if that is what you were told, somebody else used the join link, so decline it", name, code)
	}
	d := devmap.Device{Name: name, Server: server, LAN: r.LAN, Tunnel: r.Tunnel, Exit: a.Exit}
	if a.Name != "" {
		d.Name = a.Name
	}
	if a.LAN != nil {
		d.LAN = *a.LAN
	}
	if a.Tunnel != nil {
		d.Tunnel = *a.Tunnel
	}
	if !d.LAN && !d.Tunnel {
		return Approval{}, devmap.Refuse("neither lan nor tunnel is on, so there is nothing to connect to: turn one on, or decline")
	}
	if err := s.nameFree(p, d.Name, now, pl); err != nil {
		return Approval{}, err
	}

	old, err := os.ReadFile(s.Spec)
	if err != nil {
		return Approval{}, fmt.Errorf("the machine has to go into the spec too: %w", err)
	}
	draft, err := devmap.ParseSpec(s.Spec, old, func(name string) (string, bool) {
		if v, ok := p.Spec.Vars[name]; ok {
			return v, true
		}
		return os.LookupEnv(name)
	})
	if err != nil {
		return Approval{}, err
	}
	if draft, _, err = draft.AddDevice(d); err != nil {
		return Approval{}, &devmap.Refusal{Err: err}
	}
	pub, unreachable, err := p.Approve(pl, d, r.WireGuardKey, r.MapKey)
	if err != nil {
		return Approval{}, err
	}
	if err := devmap.ReplaceNodePublic(s.KeysDir, d.Name, pub); err != nil {
		return Approval{}, err
	}
	if err = devmap.ReplaceFile(s.Spec, []byte(draft.Source)); err == nil {
		env, c, werr := write(p, pl.Server)
		if werr == nil {
			return Approval{c, d, unreachable}, s.send(ctx, env)
		}
		err = errors.Join(werr, devmap.ReplaceFile(s.Spec, old))
	}
	return Approval{}, errors.Join(err, os.Remove(filepath.Join(s.KeysDir, keyfile.NodePublicFile(d.Name))))
}

// Decline ends a link, used or not.
func (s Space) Decline(ctx context.Context, now time.Time, name string) (Change, error) {
	p, err := s.open(ctx, now)
	if err != nil {
		return Change{}, err
	}
	defer p.Close()
	pl, _, err := undecided(p, name, now)
	if err != nil {
		return Change{}, err
	}
	pl.Decision = devmap.Declined
	env, c, err := write(p, pl.Server)
	if err != nil {
		return c, err
	}
	return c, s.send(ctx, env)
}

func undecided(p *devmap.Published, name string, now time.Time) (*devmap.Place, string, error) {
	pl, err := p.Place(name)
	if err != nil {
		return nil, "", err
	}
	server, there := p.ServerName(pl.Server)
	switch {
	case pl.Decision != devmap.Undecided:
		return nil, "", devmap.Refuse("%s is %s already", name, pl.Decision)
	case !now.Before(pl.Until):
		return nil, "", devmap.Refuse("%s's join link ended on %s: make a new one", name, devmap.Date(pl.Until))
	case !there:
		return nil, "", devmap.Refuse("the server of %s's join link is gone from the space: make a new one through another server", name)
	}
	return pl, server, nil
}

// nameFree doesn't count own, the link of the machine to be named.
func (s Space) nameFree(p *devmap.Published, name string, now time.Time, own *devmap.Place) error {
	if err := keyfile.CheckName(name); err != nil {
		return &devmap.Refusal{Err: err}
	}
	for _, n := range p.Spec.Nodes {
		if n.Name == name {
			return devmap.Refuse("the space has a node %s already", name)
		}
	}
	if pl, err := p.Place(name); err == nil && pl != own && pl.Decision == devmap.Undecided && now.Before(pl.Until) {
		return devmap.Refuse("%s has an open join link already: decline it first", name)
	}
	file := filepath.Join(s.KeysDir, keyfile.NodePublicFile(name))
	if _, err := os.Lstat(file); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	maps, err := p.History(s.KeysDir)
	if err != nil {
		return err
	}
	if pub, err := devmap.ReadNodePublic(file); err != nil || !devmap.Left(maps, pub) {
		return devmap.Refuse("%s is there, of a machine that was never in the space: delete it if that machine is gone, or take another name", file)
	}
	return nil
}

// open refuses a folder whose last map isn't the one this computer has: the next
// map would undo a change made elsewhere, or carry one that wasn't sent.
func (s Space) open(ctx context.Context, now time.Time) (*devmap.Published, error) {
	p, err := devmap.OpenPublished(s.KeysDir, s.Map, now)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	resp, err := s.Thinkpol.GetStatus(ctx, &localapiv1.GetStatusRequest{})
	st := resp.GetStatus()
	switch {
	case err != nil:
		err = Explain(err)
	case st.GetSpaceId() != p.Space().String():
		err = devmap.Refuse("thinkpol on this computer runs another space than this folder's, %s", cmp.Or(p.Spec.SpaceName, p.Space().String()))
	case st.GetMapVersion() > p.Version():
		err = devmap.Refuse("the space has a newer map, version %d, than the last one built in this folder, %d: change the space where that one was built", st.GetMapVersion(), p.Version())
	case st.GetMapVersion() < p.Version():
		err = devmap.Refuse("the last map built in this folder, version %d, wasn't sent, this computer has %d: send it first with tpol-admin map send", p.Version(), st.GetMapVersion())
	}
	if err != nil {
		p.Close()
		return nil, err
	}
	return p, nil
}

func write(p *devmap.Published, serverID string) ([]byte, Change, error) {
	version, env, err := p.Write()
	c := Change{Version: version, serverID: serverID}
	c.Server, _ = p.ServerName(serverID)
	return env, c, err
}

func (s Space) send(ctx context.Context, env []byte) error {
	if _, err := HandIn(ctx, s.Thinkpol, env); err != nil {
		return fmt.Errorf("the change is in the new map, but it wasn't sent: %w; send it with tpol-admin map send", err)
	}
	return nil
}
