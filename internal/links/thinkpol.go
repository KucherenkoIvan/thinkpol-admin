package links

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/KucherenkoIvan/go-kernel/grpckit"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/KucherenkoIvan/thinkpol-vpn/apisocket"
	localapiv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/localapi/v1"
)

// answerTime is how long an answer may take, a server's through the tunnel
// included.
const answerTime = 10 * time.Second

// Dial connects with the first call.
func Dial(socket string) (*grpc.ClientConn, error) {
	return grpckit.Connect("passthrough:///localhost", grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
		conn, err := apisocket.Dial(ctx, socket)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil, errors.New(notThere)
		case errors.Is(err, fs.ErrPermission):
			return nil, errors.New(notYours)
		}
		return conn, err
	}))
}

// The page shows them, and gRPC passes on only the text of an error.
const (
	notThere = "thinkpol isn't installed on this computer, or is off"
	notYours = "your user isn't in this computer's group thinkpol, or was logged in before it was"
)

// HandIn gives the installed thinkpol a map, from where it spreads by itself.
func HandIn(ctx context.Context, api localapiv1.LocalServiceClient, env []byte) (version uint64, err error) {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	resp, err := api.HandInMap(ctx, &localapiv1.HandInMapRequest{Map: env})
	return resp.GetVersion(), Explain(err)
}

// MakeKeys returns the public file of the node that the installed thinkpol is to be, while it
// is in no space.
func MakeKeys(ctx context.Context, api localapiv1.LocalServiceClient) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	resp, err := api.MakeKeys(ctx, &localapiv1.MakeKeysRequest{})
	return resp.GetNodePublic(), Explain(err)
}

// HandInFirst is HandIn for a thinkpol in no space, which joins that of the public file
// trust.
func HandInFirst(ctx context.Context, api localapiv1.LocalServiceClient, trust, env []byte) error {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	_, err := api.HandInFirstMap(ctx, &localapiv1.HandInFirstMapRequest{SpacePublic: trust, Map: env})
	var refused *grpckit.RemoteDomainError
	if errors.As(err, &refused) && refused.Code == "map_refused" {
		return errors.New("this computer's keys aren't in the map: remove it and add it again")
	}
	return Explain(err)
}

// WaitHere returns once the installed thinkpol runs the map of that version or a
// newer one: it only saves a map when it is handed in.
func WaitHere(ctx context.Context, api localapiv1.LocalServiceClient, version uint64) error {
	ctx, cancel := context.WithCancel(ctx) // ends the stream
	defer cancel()
	stream, err := api.WatchStatus(ctx, &localapiv1.WatchStatusRequest{})
	for err == nil {
		var r *localapiv1.WatchStatusResponse
		if r, err = stream.Recv(); err == nil && r.GetStatus().GetMapVersion() >= version {
			return nil
		}
	}
	if status.Code(err) == codes.DeadlineExceeded {
		return errors.New("thinkpol on this computer has the map but doesn't use it yet")
	}
	return Explain(err)
}

// Wait returns once this computer and the link's server run the change's map or a
// newer one. Before this computer does, the next change is refused.
func (s Space) Wait(ctx context.Context, c Change) error {
	if err := WaitHere(ctx, s.Thinkpol, c.Version); err != nil {
		return err
	}
	_, err := s.ask(ctx, c.serverID, func(r *localapiv1.WatchServersResponse) bool { return r.GetMapVersion() >= c.Version })
	return err
}

func (s Space) waiting(ctx context.Context, server string) ([]*localapiv1.WaitingJoinRequest, error) {
	ctx, cancel := context.WithTimeout(ctx, answerTime)
	defer cancel()
	r, err := s.ask(ctx, server, func(*localapiv1.WatchServersResponse) bool { return true })
	return r.GetWaiting(), err
}

// ask returns the server's first answer that will do.
func (s Space) ask(ctx context.Context, server string, enough func(*localapiv1.WatchServersResponse) bool) (*localapiv1.WatchServersResponse, error) {
	ctx, cancel := context.WithCancel(ctx) // ends the stream
	defer cancel()
	stream, err := s.Thinkpol.WatchServers(ctx, &localapiv1.WatchServersRequest{Servers: []string{server}})
	for err == nil {
		var r *localapiv1.WatchServersResponse
		if r, err = stream.Recv(); err == nil && enough(r) {
			return r, nil
		}
	}
	if status.Code(err) == codes.DeadlineExceeded {
		return nil, errors.New("the server doesn't answer")
	}
	return nil, Explain(err)
}

// Explain says why a call failed, as the admin reads it.
func Explain(err error) error {
	if err == nil {
		return nil
	}
	var refused *grpckit.RemoteDomainError
	if errors.As(err, &refused) {
		why := map[string]string{
			"map_refused":   "it isn't in this space, or the map is damaged",
			"map_not_newer": "it has a newer map",
			"closed_off":    "it runs closed off, and this needs a node that doesn't",
			"unknown_node":  "its map has no path to that server",

			"already_in_space": "it is in this space already",
			"space_not_active": "it runs another space now: switch it to this one",
			"files_elsewhere":  "it was started with -map or -no-config, and has its files elsewhere",
			"config_differs":   "its config.json has none of the map's transports",
		}[refused.Code]
		return fmt.Errorf("thinkpol on this computer refused: %s", cmp.Or(why, strconv.Quote(refused.Code)))
	}
	switch st := status.Convert(err); st.Code() {
	case codes.Unavailable:
		for _, why := range []string{notThere, notYours} {
			if strings.Contains(st.Message(), why) {
				return errors.New(why)
			}
		}
		return fmt.Errorf("thinkpol on this computer doesn't answer (%s)", st.Message())
	case codes.Unimplemented:
		return errors.New("thinkpol on this computer is too old for this")
	}
	return err
}
