package thinkpol

import (
	"context"
	"io"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/durationpb"

	localapiv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/localapi/v1"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// installed is a thinkpol on laptop, next to relay, and what it is asked.
type installed struct {
	localapiv1.LocalServiceClient
	ports.LiveMap
	mu     sync.Mutex
	asleep time.Duration // before the next status
	open   []*localapiv1.WatchServersRequest
	says   string // relay, of its link with far
}

func (i *installed) Live() ports.Live {
	return ports.Live{Space: "home", Version: 7, Nodes: map[netip.Addr]domain.NodeID{netip.MustParseAddr("192.0.2.1"): "laptop"}, Telling: []domain.NodeID{"relay", "far"}, Servers: []domain.NodeID{"relay", "far"}}
}

func (*installed) Requests(map[string][]byte) (map[string]domain.JoinRequest, error) { return nil, nil }

func (*installed) Records(_ domain.NodeID, sealed [][]byte) (all []domain.Record, locked bool, err error) {
	for _, b := range sealed {
		if locked = string(b) == "locked"; len(b) > 0 && !locked {
			all = append(all, domain.Record{At: time.Now(), Links: map[domain.NodeID]domain.LinkRecord{"far": {State: domain.LinkState(b)}}})
		}
	}
	return all, locked, nil
}

func (*installed) Diagnose(context.Context, *localapiv1.DiagnoseRequest, ...grpc.CallOption) (*localapiv1.DiagnoseResponse, error) {
	return &localapiv1.DiagnoseResponse{Diagnostics: &localapiv1.Diagnostics{Tun: &localapiv1.DiagInterface{Addresses: []string{"192.0.2.1/24"}}}}, nil
}

type stream[T any] struct {
	grpc.ClientStream
	next func() (*T, error)
}

func (s stream[T]) Recv() (*T, error) { return s.next() }

func (i *installed) WatchStatus(ctx context.Context, req *localapiv1.WatchStatusRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[localapiv1.WatchStatusResponse], error) {
	return stream[localapiv1.WatchStatusResponse]{next: func() (*localapiv1.WatchStatusResponse, error) {
		i.mu.Lock()
		wait := req.GetInterval().AsDuration() + i.asleep
		i.asleep = 0
		i.mu.Unlock()
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return &localapiv1.WatchStatusResponse{Status: &localapiv1.Status{SpaceId: "home", MapVersion: 7, DataPlane: &localapiv1.DataPlane{
			Interface: "tun0", Peers: []*localapiv1.Peer{{NodeId: "relay"}}, Neighbors: []*localapiv1.Neighbor{{NodeId: "relay", State: localapiv1.NeighborState_NEIGHBOR_STATE_UP, Rtt: durationpb.New(time.Millisecond)}},
		}}}, nil
	}}, nil
}

func (i *installed) WatchServers(ctx context.Context, req *localapiv1.WatchServersRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[localapiv1.WatchServersResponse], error) {
	i.mu.Lock()
	defer i.mu.Unlock()
	i.open = append(i.open, req)
	context.AfterFunc(ctx, func() {
		i.mu.Lock()
		defer i.mu.Unlock()
		i.open = slices.DeleteFunc(i.open, func(o *localapiv1.WatchServersRequest) bool { return o == req })
	})
	wait := time.Duration(0)
	return stream[localapiv1.WatchServersResponse]{next: func() (*localapiv1.WatchServersResponse, error) {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		i.mu.Lock()
		defer i.mu.Unlock()
		r := &localapiv1.WatchServersResponse{Server: "relay", MapVersion: 7}
		if wait = 10 * time.Second; req.GetNow() {
			r.Now = []byte(i.says)
		} else {
			r.Records = [][]byte{[]byte(i.says)}
		}
		return r, nil
	}}, nil
}

func TestTheNodesAreAskedForAPageOnly(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		here := &installed{says: "up"}
		m := New(here, here, func() {})
		ctx, stop := context.WithCancel(t.Context())
		ended := make(chan error, 1)
		go func() { ended <- m.Run(ctx) }()
		// after is what is asked once some time has gone by.
		after := func(d time.Duration) (asked, now bool, h domain.Health) {
			t.Helper()
			<-time.After(d)
			synctest.Wait()
			h, _ = m.Health(ctx)
			here.mu.Lock()
			defer here.mu.Unlock()
			if len(here.open) > 1 {
				t.Fatalf("%d questions at a time", len(here.open))
			}
			return len(here.open) == 1, len(here.open) == 1 && here.open[0].GetNow(), h
		}
		set := func(says string, asleep time.Duration) {
			here.mu.Lock()
			defer here.mu.Unlock()
			here.says, here.asleep = says, asleep
		}
		const soon = 5 * time.Second
		if asked, _, _ := after(time.Minute); asked {
			t.Error("asked without a page")
		}
		closePage := m.Watch(false)
		if asked, now, h := after(soon); !asked || now || !h.Asked.IsZero() {
			t.Errorf("a page: asked %v, again and again %v", asked, now)
		}
		look := m.Watch(true)
		_, now, h := after(soon)
		if since := time.Since(h.Asked); !now || since > soon || h.Telemetry["relay"].Latest == nil || h.Telemetry["laptop"].Latest.Links["relay"].Delay == 0 {
			t.Errorf("at a Health tab: again and again %v for %v, %+v", now, since, h.Telemetry)
		}
		look()
		if asked, now, _ := after(soon); !asked || now {
			t.Errorf("the tab is closed: asked %v, again and again %v", asked, now)
		}
		set("down", 0)
		_, now, h = after(time.Minute)
		if !now || time.Since(h.Asked) < 30*time.Second {
			t.Errorf("a link is down: again and again %v since %v", now, h.Asked)
		}
		since := h.Asked
		closePage()
		<-time.After(statusEvery - time.Millisecond) // the page comes back to look at another tab
		closePage = m.Watch(false)
		if _, now, h = after(soon); !now || !h.Asked.Equal(since) {
			t.Errorf("the page came back: again and again %v since %v, not %v", now, h.Asked, since)
		}
		set("down", time.Hour)
		if _, _, h = after(time.Hour + soon); time.Since(h.Asked) > 2*soon {
			t.Errorf("after a sleep the nodes count as asked for %v", time.Since(h.Asked))
		}
		set("locked", 0)
		if _, _, h = after(12 * time.Second); !h.Telemetry["relay"].Unreadable {
			t.Errorf("no key: %+v", h.Telemetry["relay"])
		}
		closePage()
		if asked, _, _ := after(soon); asked {
			t.Error("asked after the page was closed")
		}
		stop()
		<-ended
	})
}

func TestOnlyALinkThatIsDownIsWrong(t *testing.T) {
	const relay = domain.NodeID("relay")
	for state, want := range map[localapiv1.NeighborState]struct {
		up   bool
		told domain.LinkState // empty: nothing
	}{
		localapiv1.NeighborState_NEIGHBOR_STATE_UP:         {true, domain.LinkUp},
		localapiv1.NeighborState_NEIGHBOR_STATE_SUSPENDED:  {true, domain.LinkSuspended},
		localapiv1.NeighborState_NEIGHBOR_STATE_NEVER_USED: {true, ""},
		localapiv1.NeighborState_NEIGHBOR_STATE_CONNECTING: {true, ""},
		localapiv1.NeighborState_NEIGHBOR_STATE_DOWN:       {false, domain.LinkDown},
	} {
		m := New(nil, nil, func() {})
		m.self = "laptop"
		m.status = &localapiv1.Status{DataPlane: &localapiv1.DataPlane{Neighbors: []*localapiv1.Neighbor{{NodeId: string(relay), State: state}}}}
		links := map[domain.Pair]domain.LinkHealth{}
		m.links(links)
		if up := links[domain.Between(m.self, relay)].Up; up != want.up {
			t.Errorf("%v: well %v, want %v", state, up, want.up)
		}
		if told := m.own(domain.Telemetry{}, links).Latest.Links[relay].State; told != want.told {
			t.Errorf("%v: told as %q, want %q", state, told, want.told)
		}
	}
}

// changing is a thinkpol that takes a first map, and is away while it goes over to its space.
type changing struct {
	installed
	file  string
	space string
	away  bool
	takes func() error
}

func (c *changing) MapFile() string        { return c.file }
func (c *changing) Trust() ([]byte, error) { return nil, nil }

func (c *changing) set(space string, away bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.space, c.away = space, away
}

func (c *changing) WatchStatus(ctx context.Context, req *localapiv1.WatchStatusRequest, _ ...grpc.CallOption) (grpc.ServerStreamingClient[localapiv1.WatchStatusResponse], error) {
	wait := time.Duration(0)
	return stream[localapiv1.WatchStatusResponse]{next: func() (*localapiv1.WatchStatusResponse, error) {
		select {
		case <-time.After(wait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		wait = req.GetInterval().AsDuration()
		c.mu.Lock()
		defer c.mu.Unlock()
		if c.away {
			return nil, io.EOF
		}
		return &localapiv1.WatchStatusResponse{Status: &localapiv1.Status{SpaceId: c.space, MapVersion: 7, DataPlane: &localapiv1.DataPlane{Interface: "tun0"}}}, nil
	}}, nil
}

func (c *changing) HandInFirstMap(context.Context, *localapiv1.HandInFirstMapRequest, ...grpc.CallOption) (*localapiv1.HandInFirstMapResponse, error) {
	c.set("", true)
	<-time.After(3 * time.Second)
	return &localapiv1.HandInFirstMapResponse{}, c.takes()
}

func TestThinkpolIsAwayWhileItChangesToTheSpace(t *testing.T) {
	file := filepath.Join(t.TempDir(), "map.bin")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for name, test := range map[string]struct {
		back   bool
		refuse error
	}{"it comes back": {back: true}, "it stays away": {}, "it fails": {refuse: io.ErrUnexpectedEOF}} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				here := &changing{file: file}
				here.takes = func() error {
					if test.back {
						here.set("home", false)
					}
					return test.refuse
				}
				m := New(here, here, func() {})
				ctx, stop := context.WithCancel(t.Context())
				ended, sent := make(chan error, 1), make(chan error, 1)
				go func() { ended <- m.Run(ctx) }()
				after := func(d time.Duration) domain.Health {
					<-time.After(d)
					synctest.Wait()
					h, _ := m.Health(ctx)
					return h
				}
				if h := after(time.Second); !h.Joins {
					t.Fatalf("%+v", h)
				}
				go func() { sent <- m.Send(ctx) }()
				for range 2 {
					if h := after(1400 * time.Millisecond); h.Problem != "" || h.Sent.IsZero() {
						t.Errorf("while it changes: %+v", h)
					}
				}
				h := after(5 * time.Second)
				if err := <-sent; (err != nil) != (test.refuse != nil) || h.Sent.IsZero() != (err != nil) {
					t.Errorf("sent at %v: %v", h.Sent, err)
				}
				if in := !h.Joins && h.Self == "laptop"; in != test.back || (h.Problem != "") != (test.refuse != nil) {
					t.Errorf("afterwards: %+v", h)
				}
				if h = after(domain.SpreadTime); (h.Problem == "") != test.back {
					t.Errorf("a minute later: %+v", h)
				}
				stop()
				<-ended
			})
		})
	}
}
