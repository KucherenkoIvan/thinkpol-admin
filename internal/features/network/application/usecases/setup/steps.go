package setup

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// step is one thing to have on the machine. Done only asks; without it do changes
// nothing where all is as it should be.
type step struct {
	name string
	done func(ctx context.Context) (bool, error)
	do   func(ctx context.Context) error
}

// walk does what isn't done yet, and ends at the first step that fails.
func (c *Commands) walk(ctx context.Context, id domain.NodeID, steps []step) bool {
	views := make([]StepView, len(steps))
	for i, s := range steps {
		views[i] = StepView{Name: s.name, State: Waiting}
	}
	show := func(i int, state CheckState, says string) {
		views[i].State, views[i].Says = state, says
		now := slices.Clone(views)
		c.update(ctx, id, func(j *job) { j.steps = now })
	}
	for i, s := range steps {
		show(i, Checking, "")
		if err := s.take(ctx); err != nil {
			show(i, Bad, saysError(err))
			c.update(ctx, id, func(j *job) { j.stage = Stopped })
			return false
		}
		show(i, OK, "")
	}
	return true
}

func (s step) take(ctx context.Context) error {
	if s.done == nil {
		return s.do(ctx)
	}
	done, err := s.done(ctx)
	if done || err != nil {
		return err
	}
	if err := s.do(ctx); err != nil {
		return err
	}
	if done, err = s.done(ctx); err == nil && !done {
		err = errors.New("it didn't stay so")
	}
	return err
}

func (c *Commands) setUp(ctx context.Context, id domain.NodeID) {
	if !c.look(ctx, id) {
		return
	}
	space, m, node, err := c.machine(ctx, id)
	if err != nil {
		c.notReached(ctx, id, err)
		return
	}
	switches := node.And(m.Picked)
	allows := switches.Granted()
	if live := space.Live().Node(id); live != nil {
		allows = allows.And(live.Granted()) // until the next map
	}
	var public []byte
	if !c.walk(ctx, id, []step{
		c.binary(m), c.journal(m), c.keys(m, node, &public), c.clock(m), c.service(m, switches, allows),
	}) {
		return
	}
	as, err := c.enter(ctx, id, node, public, allows)
	if err != nil {
		c.update(ctx, id, func(j *job) { j.stage, j.says = Stopped, saysError(err) })
		return
	}
	c.cleanUp(ctx, m.SSH)
	c.bringMap(ctx, as)
}

// enter puts the machine into the draft as the node that its keys make it.
func (c *Commands) enter(ctx context.Context, id domain.NodeID, node domain.Node, public []byte, allows domain.Switches) (domain.NodeID, error) {
	as, err := c.files.NodeOf(public)
	if err != nil {
		return "", err
	}
	if !node.Bare && as != id {
		return "", domain.Refuse("it has another node's keys")
	}
	space, _, _, err := c.machine(ctx, id)
	if err != nil {
		return "", err
	}
	name := node.Name
	if there := space.Snapshot().Draft.Node(as); there != nil {
		name = there.Name
	}
	if err := c.files.AddPublic(name, public); err != nil {
		return "", err
	}
	keep := c.share(id, as)
	if err := c.editor.Act(ctx, domain.SetUp(id, as, allows)); err != nil {
		keep(id)
		return "", err
	}
	keep(as)
	return as, nil
}

// bringMap gives a node the last map if it is in it: until then nobody is its peer to
// send it one.
func (c *Commands) bringMap(ctx context.Context, id domain.NodeID) {
	for {
		space, m, _, err := c.machine(ctx, id)
		if err != nil {
			c.notReached(ctx, id, err)
			return
		}
		if live := space.Live().Node(id); live != nil {
			steps := []step{c.firstMap(m, live.ClosedOff)}
			if len(live.Endpoints) > 0 && live.Camouflage != "" {
				steps = append(steps, c.answers(*live))
			}
			if !c.walk(ctx, id, steps) {
				return
			}
			if !m.HasMap {
				err := c.editor.Act(ctx, domain.SetMachine(id, func(m *domain.Machine) error { m.HasMap = true; return nil }))
				if err != nil {
					c.notReached(ctx, id, err)
					return
				}
			}
		}
		again := false
		c.update(ctx, id, func(j *job) {
			if again, j.publish = j.publish, false; !again {
				j.stage, j.steps = Idle, nil
			}
		})
		if !again {
			return
		}
	}
}

// uploaded is thinkpol before it is installed.
const uploaded = "/var/lib/thinkpol-setup/thinkpol"

// putScript writes $1 whole or not at all, with the mode $2 and the SHA-256 $3.
const putScript = `set -e
umask 077
mkdir -p "$(dirname "$1")"
cat >"$1.new"
if [ "$(sha256sum <"$1.new")" != "$3  -" ]; then rm -f "$1.new"; echo "it didn't arrive whole" >&2; exit 1; fi
chmod "$2" "$1.new"
mv -f "$1.new" "$1"`

func sum(data []byte) string {
	s := sha256.Sum256(data)
	return hex.EncodeToString(s[:])
}

func (c *Commands) put(ctx context.Context, m domain.Machine, path, mode string, data []byte) error {
	_, err := c.run(ctx, m, upload, data, putScript, path, mode, sum(data))
	return err
}

func (c *Commands) isDone(ctx context.Context, m domain.Machine, script string, args ...string) (bool, error) {
	out, err := c.run(ctx, m, quick, nil, script, args...)
	return out == "done", err
}

const (
	installedScript = `t=/usr/local/bin/thinkpol
if [ -f "$t" ] && [ ! -L "$t" ] && [ "$(stat -c '%u %a' "$t")" = "0 755" ] && "$t" version >/dev/null 2>&1; then echo done; fi`
	installScript = `set -e
t=/usr/local/bin/thinkpol
install -m 755 -o 0 -g 0 "$1" "$t.new"
mv -f "$t.new" "$t"`
)

func (c *Commands) binary(m domain.Machine) step {
	return step{
		name: "thinkpol",
		done: func(ctx context.Context) (bool, error) { return c.isDone(ctx, m, installedScript) },
		do: func(ctx context.Context) error {
			if err := c.upload(ctx, m); err != nil {
				return err
			}
			_, err := c.run(ctx, m, quick, nil, installScript, uploaded)
			return err
		},
	}
}

// upload does nothing on a machine that has a thinkpol.
func (c *Commands) upload(ctx context.Context, m domain.Machine) error {
	if done, err := c.isDone(ctx, m, installedScript); done || err != nil {
		return err
	}
	arch, err := c.run(ctx, m, quick, nil, `uname -m`)
	if err != nil {
		return err
	}
	binary, err := c.builds.Thinkpol(archs[arch])
	if err != nil {
		return err
	}
	if done, err := c.isDone(ctx, m, `if [ "$(sha256sum <"$1")" = "$2  -" ]; then echo done; fi 2>/dev/null`, uploaded, sum(binary)); done || err != nil {
		return err
	}
	return c.put(ctx, m, uploaded, "700", binary)
}

func (c *Commands) cleanUp(ctx context.Context, address string) {
	_, _ = c.run(ctx, domain.Machine{SSH: address}, quick, nil, `rm -rf /var/lib/thinkpol-setup`)
}

const (
	// The journal lies in /run only while it is kept in memory. Without the second
	// setting a syslog program would write it to disk all the same.
	journalScript = `config() { systemd-analyze cat-config systemd/journald.conf 2>/dev/null | sed -n "s/^[[:space:]]*$1=//p" | tail -n 1; }
if systemctl is-active -q rsyslog.service && grep -rqs '^[^#]*imjournal' /etc/rsyslog.conf /etc/rsyslog.d; then
	echo "rsyslog writes the journal to disk" >&2; exit 1
fi
if [ "$(config Storage)" = volatile ] && [ "$(config ForwardToSyslog)" = no ] && ls /run/log/journal/*/system.journal >/dev/null 2>&1; then echo done; fi`
	keepJournalScript = `set -e
f=/etc/systemd/journald.conf.d/zz-thinkpol.conf
umask 022
mkdir -p "$(dirname "$f")"
printf '[Journal]\nStorage=volatile\nForwardToSyslog=no\n' >"$f.new"
mv -f "$f.new" "$f"
systemctl restart systemd-journald.service`
)

func (c *Commands) journal(m domain.Machine) step {
	return step{
		name: "No logs on disk",
		done: func(ctx context.Context) (bool, error) { return c.isDone(ctx, m, journalScript) },
		do: func(ctx context.Context) error {
			_, err := c.run(ctx, m, quick, nil, keepJournalScript)
			return err
		},
	}
}

// keysScript makes no new keys for a machine that is a node already: it would be
// another one with them.
const keysScript = `if [ "$1" = node ] && [ ! -s /var/lib/thinkpol/space/node.key ]; then
	echo "its keys are gone: remove it and set it up anew" >&2; exit 1
fi
exec /usr/local/bin/thinkpol node keys`

func (c *Commands) keys(m domain.Machine, node domain.Node, public *[]byte) step {
	is := "node"
	if node.Bare {
		is = "bare"
	}
	return step{name: "Its keys", do: func(ctx context.Context) error {
		trust, err := c.files.Trust()
		if err != nil {
			return err
		}
		out, err := c.run(ctx, m, quick, trust, keysScript, is)
		*public = []byte(out + "\n")
		return err
	}}
}

const clockScript = `timedatectl show -p NTP -p CanNTP -p NTPSynchronized 2>/dev/null || true
date +Now=%s`

const mostOff = time.Minute

func (c *Commands) clock(m domain.Machine) step {
	ask := func(ctx context.Context) (is map[string]string, off time.Duration, err error) {
		lines, err := c.ask(ctx, m, clockScript)
		is = map[string]string{}
		for _, l := range lines {
			key, value, _ := strings.Cut(l, "=")
			is[key] = value
		}
		now, _ := strconv.ParseInt(is["Now"], 10, 64)
		return is, time.Since(time.Unix(now, 0)).Abs(), err
	}
	return step{name: "Clock", do: func(ctx context.Context) error {
		is, off, err := ask(ctx)
		kept := func() bool { return is["NTP"] == "yes" || is["NTPSynchronized"] == "yes" }
		if err == nil && !kept() && is["CanNTP"] == "yes" {
			if _, err = c.run(ctx, m, quick, nil, `timedatectl set-ntp true`); err == nil {
				is, off, err = ask(ctx)
			}
		}
		if err == nil && !kept() && off > mostOff { // a container has its host's, and starts none
			err = fmt.Errorf("it is %s off, and nothing there sets it", off.Round(time.Second))
		}
		return err
	}}
}

// Both scripts have the switches that config.json allows in $1. What is printed is kept
// back to the end: the connection may be gone by then, and writing to it would end the
// script half way.
const (
	serviceDoneScript = `systemctl is-enabled -q thinkpol.service 2>/dev/null && systemctl is-active -q thinkpol.service || exit 0
if [ "$(/usr/local/bin/thinkpol config allow)" = "$1" ]; then echo done; fi`
	serviceScript = `t=/usr/local/bin/thinkpol
allow=$1; shift
make() {
	if [ ! -e /etc/thinkpol/config.json ]; then "$t" config init "$@" || return; fi
	if [ "$allow" != none ]; then "$t" config allow "$allow" || return; fi
	"$t" service install -user "" || return
	sleep 2
	systemctl is-active -q thinkpol.service || { echo "thinkpol doesn't stay up"; return 1; }
}
out=$(make "$@" 2>&1) || { printf '%s\n' "$out" >&2; exit 1; }`
)

func (c *Commands) service(m domain.Machine, switches, allows domain.Switches) step {
	args := []string{allowed(allows)}
	switch {
	case switches.Tunnel:
		args = append(args, "-mode", "tunnel")
	case switches.LAN:
		args = append(args, "-mode", "lan")
	default:
		args = append(args, "-isolation", "supervisor", "-allow", args[0], "-transports", "reality,udp,p2p")
	}
	return step{
		name: "Starts with the system",
		done: func(ctx context.Context) (bool, error) { return c.isDone(ctx, m, serviceDoneScript, args[0]) },
		do: func(ctx context.Context) error {
			_, err := c.run(ctx, m, slow, nil, serviceScript, args...)
			return err
		},
	}
}

// allowed is as thinkpol config allow takes and prints it.
func allowed(s domain.Switches) string {
	var names []string
	for _, name := range s.Granted().Names() {
		names = append(names, string(name))
	}
	if names == nil {
		return "none"
	}
	slices.Sort(names)
	return strings.Join(names, ",")
}

// narrowScript is the end of what a map no longer asks for.
const narrowScript = `t=/usr/local/bin/thinkpol
out=$("$t" config allow "$1" 2>&1 && systemctl restart thinkpol.service 2>&1) || { printf '%s\n' "$out" >&2; exit 1; }`

// narrow is tried again after the next map, and by Set up.
func (c *Commands) narrow(id domain.NodeID, address string, allows domain.Switches) {
	c.start(id, Idle, func(ctx context.Context) {
		if _, err := c.run(ctx, domain.Machine{SSH: address}, quick, nil, narrowScript, allowed(allows)); err == nil {
			_ = c.editor.Act(ctx, domain.SetMachine(id, func(m *domain.Machine) error { m.Allows = allows; return nil }))
		}
	})
}

const (
	mapFile = "/var/lib/thinkpol/space/map.bin"
	// $1 is the oldest version that will do. A member is connected once it connects on
	// boot, too: that is turned on last.
	runsMapScript = `if [ "$2" = member ] && [ "$(/usr/local/bin/thinkpol connect-on-boot 2>/dev/null)" != "connect-on-boot: on" ]; then exit; fi
v=$(/usr/local/bin/thinkpol status 2>/dev/null | sed -n 's/^space:.*map version \([0-9]*\)$/\1/p')
if [ "${v:-0}" -ge "$1" ]; then echo done; fi`
	readMapScript = `systemctl reload-or-restart thinkpol.service
runs() { ` + runsMapScript + `; }
for _ in $(seq 60); do if [ "$(runs "$1")" = done ]; then break; fi; sleep 1; done
if [ "$2" = member ]; then
	out=$({ /usr/local/bin/thinkpol connect && /usr/local/bin/thinkpol connect-on-boot on; } 2>&1) || { printf '%s\n' "$out" >&2; exit 1; }
fi`
)

func (c *Commands) firstMap(m domain.Machine, closedOff bool) step {
	version := func() ([]byte, string, error) {
		sealed, version, err := c.files.LastMap()
		return sealed, strconv.FormatUint(version, 10), err
	}
	is := "member"
	if closedOff {
		is = "closed-off"
	}
	return step{
		name: "Its map",
		done: func(ctx context.Context) (bool, error) {
			_, v, err := version()
			if err != nil {
				return false, err
			}
			return c.isDone(ctx, m, runsMapScript, v, is)
		},
		do: func(ctx context.Context) error {
			sealed, v, err := version()
			if err != nil {
				return err
			}
			if err := c.put(ctx, m, mapFile, "600", sealed); err != nil {
				return err
			}
			_, err = c.run(ctx, m, slow, nil, readMapScript, v, is)
			return err
		},
	}
}

const answerTime = 20 * time.Second

func (c *Commands) answers(node domain.Node) step {
	at := netip.AddrPortFrom(node.Endpoints[0].Addr, node.Endpoints[0].Port)
	return step{name: "Answers as " + node.Camouflage, do: func(ctx context.Context) error {
		until, cancel := context.WithTimeout(ctx, answerTime)
		defer cancel()
		again := time.NewTicker(time.Second)
		defer again.Stop()
		for {
			err := c.outside.AnswersAs(until, at, node.Camouflage)
			if err == nil {
				return nil
			}
			select {
			case <-again.C:
				continue
			case <-until.Done():
			}
			if !c.outside.Reached(ctx, at) {
				return &ports.ShellError{Kind: ports.CommandFailed, Says: "port " + strconv.Itoa(int(at.Port())) + " isn't reached"}
			}
			return err
		}
	}}
}
