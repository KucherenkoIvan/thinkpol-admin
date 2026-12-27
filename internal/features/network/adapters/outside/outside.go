// Package outside looks at a machine over the network, as a stranger would.
package outside

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/netip"
	"syscall"
	"time"
)

type Outside struct{}

func (Outside) Reached(ctx context.Context, at netip.AddrPort) bool {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	conn, err := new(net.Dialer).DialContext(ctx, "tcp", at.String())
	if err == nil {
		_ = conn.Close()
	}
	return err == nil || errors.Is(err, syscall.ECONNREFUSED)
}

func (Outside) AnswersAs(ctx context.Context, at netip.AddrPort, site string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	conn, err := (&tls.Dialer{Config: &tls.Config{ServerName: site, MinVersion: tls.VersionTLS13}}).DialContext(ctx, "tcp", at.String())
	if err == nil {
		_ = conn.Close()
	}
	return err
}
