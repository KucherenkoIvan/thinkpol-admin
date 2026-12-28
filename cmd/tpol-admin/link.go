package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/KucherenkoIvan/thinkpol-vpn/apisocket"
	localapiv1 "github.com/KucherenkoIvan/thinkpol-vpn/proto/gen/thinkpol/localapi/v1"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/devmap"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/links"
)

// spreadTime is how long a command waits for a map to be in use.
const spreadTime = time.Minute

// dialSpace adds the flags every link command has, and reads the arguments.
func dialSpace(fs *flag.FlagSet, args []string, min, max int) (_ links.Space, done func(), err error) {
	var s links.Space
	fs.StringVar(&s.KeysDir, "keys", "keys", "key directory, as map build's")
	fs.StringVar(&s.Map, "out", "map.bin", "file to write the next map to, as map build's")
	socket := socketFlag(fs)
	if err := parseArgsRange(fs, args, min, max); err != nil {
		return s, nil, err
	}
	conn, err := links.Dial(*socket)
	if err != nil {
		return s, nil, err
	}
	s.Thinkpol = localapiv1.NewLocalServiceClient(conn)
	return s, func() { _ = conn.Close() }, nil
}

func socketFlag(fs *flag.FlagSet) *string {
	return fs.String("socket", apisocket.Default(), "local API socket of the thinkpol on this computer, which must be one of the space's devices")
}

// spread reports a sent map, on stderr: stdout is for what a script reads.
func spread(ctx context.Context, s links.Space, c links.Change, stderr io.Writer) {
	_, _ = fmt.Fprintf(stderr, "map version %d is sent, waiting for %s to take it\n", c.Version, c.Server)
	ctx, cancel := context.WithTimeout(ctx, spreadTime)
	defer cancel()
	if err := s.Wait(ctx, c); err != nil {
		_, _ = fmt.Fprintf(stderr, "%s hasn't confirmed it: %v; it takes the map by itself once it can\n", c.Server, err)
	}
}

func runLinkNew(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) error {
	via := fs.String("via", "", "the server the machine connects to")
	s, done, err := dialSpace(fs, args, 1, 1)
	if err != nil {
		return err
	}
	defer done()
	if *via == "" {
		return errors.New("-via is missing: name the server the machine connects to")
	}
	ctx, now := context.Background(), time.Now()
	link, c, err := s.New(ctx, now, fs.Arg(0), *via)
	if link != "" {
		_, _ = fmt.Fprintf(stderr, "for one machine, until %s:\n", devmap.Date(now.Add(devmap.LinkLife)))
		_, _ = fmt.Fprintln(stdout, link)
	}
	if err == nil {
		spread(ctx, s, c, stderr)
	}
	return err
}

func runLinkList(fs *flag.FlagSet, args []string, stdout, _ io.Writer) error {
	s, done, err := dialSpace(fs, args, 0, 0)
	if err != nil {
		return err
	}
	defer done()
	all, err := s.List(context.Background(), time.Now())
	if err != nil {
		return err
	}
	if len(all) == 0 {
		_, err = fmt.Fprintln(stdout, "no join links")
	}
	for _, l := range all {
		_, err = io.WriteString(stdout, describeLink(l, time.Now()))
	}
	return err
}

func describeLink(l links.Link, now time.Time) string {
	until := devmap.Date(l.Until)
	var b strings.Builder
	fmt.Fprintf(&b, "%s, through %s: ", l.Name, l.Server)
	switch l.State {
	case links.Open:
		fmt.Fprintf(&b, "open until %s, nobody has asked", until)
	case links.Asked:
		fmt.Fprintf(&b, "a machine asks to join, answer by %s", until)
	case links.Approved:
		b.WriteString("approved, not seen from this computer yet")
		if now.Before(l.Until) {
			fmt.Fprintf(&b, "; it can connect for the first time until %s", until)
		} else {
			b.WriteString("; if it never connected, it needs a new join link")
		}
	case links.Connected:
		b.WriteString("approved and connected")
	case links.Declined:
		b.WriteString("declined")
	case links.Ended:
		fmt.Fprintf(&b, "ended (until %s)", until)
	}
	if l.Problem != "" {
		b.WriteString("; " + l.Problem)
	}
	b.WriteString("\n")
	if l.Code != "" {
		r := l.Request
		fmt.Fprintf(&b, "  join code  %s\n  machine    %s, %s, thinkpol %s\n", l.Code, r.Host, r.System, r.Version)
		if r.Name != "" {
			fmt.Fprintf(&b, "  name       asks to be called %q\n", r.Name)
		}
		fmt.Fprintf(&b, "  asks for   lan %s, tunnel %s\n", onOff(r.LAN), onOff(r.Tunnel))
	}
	return b.String()
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func runLinkApprove(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) error {
	var a links.Answer
	fs.StringVar(&a.Name, "name", "", "what to call the machine in the space (default: the join link's name)")
	setTo := func(to **bool) func(string) error {
		return func(v string) error {
			on, err := strconv.ParseBool(v)
			*to = &on
			return err
		}
	}
	fs.Func("lan", "true or false: paths between it and every other device (default: as it asks)", setTo(&a.LAN))
	fs.Func("tunnel", "true or false: the space's rules and default exit (default: as it asks)", setTo(&a.Tunnel))
	spec := fs.String("spec", "spec.yaml", "the space's spec, which gets the machine too")
	s, done, err := dialSpace(fs, args, 2, 3) // the join code may be two words
	if err != nil {
		return err
	}
	defer done()
	s.Spec = *spec
	ctx, name := context.Background(), fs.Arg(0)
	approval, err := s.Approve(ctx, time.Now(), name, strings.Join(fs.Args()[1:], " "), a)
	if err != nil {
		return err
	}
	spread(ctx, s, approval.Change, stderr)
	d := approval.Device
	msg := fmt.Sprintf("%s is in the space and in %s: lan %s, tunnel %s\n", d.Name, *spec, onOff(d.LAN), onOff(d.Tunnel))
	if len(approval.Unreachable) > 0 {
		msg += fmt.Sprintf("no way from %s to: %s\n", d.Server, strings.Join(approval.Unreachable, ", "))
	}
	_, err = io.WriteString(stdout, msg)
	return err
}

func runLinkDecline(fs *flag.FlagSet, args []string, stdout, stderr io.Writer) error {
	s, done, err := dialSpace(fs, args, 1, 1)
	if err != nil {
		return err
	}
	defer done()
	ctx := context.Background()
	c, err := s.Decline(ctx, time.Now(), fs.Arg(0))
	if err != nil {
		return err
	}
	spread(ctx, s, c, stderr)
	_, err = fmt.Fprintf(stdout, "%s is declined\n", fs.Arg(0))
	return err
}

func runMapSend(fs *flag.FlagSet, args []string, stdout, _ io.Writer) error {
	socket := socketFlag(fs)
	out := fs.String("out", "map.bin", "the map, as map build's")
	if err := parseArgs(fs, args, 0); err != nil {
		return err
	}
	env, err := os.ReadFile(*out)
	if err != nil {
		return err
	}
	conn, err := links.Dial(*socket)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	api := localapiv1.NewLocalServiceClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), spreadTime)
	defer cancel()
	version, err := links.HandIn(ctx, api, env)
	if err != nil {
		return err
	}
	if err := links.WaitHere(ctx, api, version); err != nil {
		return err
	}
	_, err = fmt.Fprintf(stdout, "map version %d is sent; every node takes it by itself\n", version)
	return err
}
