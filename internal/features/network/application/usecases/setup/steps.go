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
	_, m, node, err := c.machine(ctx, id)
	if err != nil {
		c.notReached(ctx, id, err)
		return
	}
	var to target
	if !c.walk(ctx, id, []step{
		c.binary(m), c.journal(m), c.keys(id, m, node, &to), c.clock(m), c.service(m, &to),
	}) {
		return
	}
	if err := c.enter(ctx, id, to); err != nil {
		c.update(ctx, id, func(j *job) { j.stage, j.says = Stopped, saysError(err) })
		return
	}
	c.cleanUp(ctx, m.SSH)
	c.bringMap(ctx, to.as)
}

// target is the node that its keys make a machine: maybe one of the space that was set
// up by hand, and keeps what it does.
type target struct {
	as               domain.NodeID
	name             string
	public           []byte
	switches, allows domain.Switches
}

func (c *Commands) target(ctx context.Context, id domain.NodeID, public []byte) (to target, err error) {
	as, err := c.files.NodeOf(public)
	if err != nil {
		return to, err
	}
	space, m, node, err := c.machine(ctx, id)
	if err != nil {
		return to, err
	}
	if !node.Bare && as != id {
		return to, domain.Refuse("it has another node's keys")
	}
	to = target{as: as, name: node.Name, public: public, switches: node.And(m.Picked)}
	if there := space.Snapshot().Draft.Node(as); there != nil {
		to.name, to.switches = there.Name, there.And(to.switches)
	}
	to.allows = to.switches.ToAllow()
	if live := space.Live().Node(as); live != nil {
		to.allows = to.allows.And(live.ToAllow()) // until the next map
	}
	return to, nil
}

// enter puts the machine into the draft as that node.
func (c *Commands) enter(ctx context.Context, id domain.NodeID, to target) error {
	if err := c.files.AddPublic(to.name, to.public); err != nil {
		return err
	}
	keep := c.share(id, to.as)
	if err := c.editor.Act(ctx, domain.SetUp(id, to.as, to.allows)); err != nil {
		keep(id)
		return err
	}
	keep(to.as)
	return nil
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
		if live := space.Live().Node(id); live != nil && !space.Snapshot().Restored.Is() {
			steps := []step{c.firstMap(id, m, live.ClosedOff)}
			if len(live.Endpoints) > 0 && live.Camouflage != "" {
				steps = append(steps, c.answers(*live))
			}
			if !c.walk(ctx, id, steps) {
				return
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

// sendFirst is after the work on each machine, whatever came of it. This computer waits
// for all of them: once it is in the space, ssh may not reach one.
func (c *Commands) sendFirst(ctx context.Context) {
	all, _ := c.now()
	for _, j := range all {
		if j.stage == SettingUp {
			return
		}
	}
	_ = c.editor.SendFirst(ctx) // the page says that it isn't sent, and Send says why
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

func (c *Commands) keys(id domain.NodeID, m domain.Machine, node domain.Node, to *target) step {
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
		if err == nil {
			*to, err = c.target(ctx, id, []byte(out+"\n"))
		}
		return err
	}}
}

const (
	clockScript = `timedatectl show -p NTP -p CanNTP -p NTPSynchronized 2>/dev/null || true
date +Now=%s`
	// It takes a few seconds until the time is there.
	setClockScript = `timedatectl set-ntp true || exit
for _ in $(seq 10); do if [ "$(timedatectl show -p NTPSynchronized --value)" = yes ]; then break; fi; sleep 1; done`
)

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
		if err == nil && is["NTP"] != "yes" && is["NTPSynchronized"] != "yes" && is["CanNTP"] == "yes" {
			if _, err = c.run(ctx, m, quick, nil, setClockScript); err == nil {
				_, off, err = ask(ctx)
			}
		}
		if err == nil && off > mostOff {
			err = fmt.Errorf("it is %s off", off.Round(time.Second))
		}
		return err
	}}
}

// Both scripts have the switches to allow in $1, and in $2 what may be in config.json: the
// modes, or isolation for a server. thinkpol config allow prints the switches after the mode.
// What is printed is kept back to the end: the connection may be gone by then, and writing
// to it would end the script half way.
const (
	serviceDoneScript = `systemctl is-enabled -q thinkpol.service 2>/dev/null && systemctl is-active -q thinkpol.service || exit 0
is=$(/usr/local/bin/thinkpol config allow)
for mode in $2; do
	want=$mode,$1
	case $want in isolation,*) want=$1 ;; *,none) want=$mode ;; esac
	if [ "$is" = "$want" ]; then echo done; fi
done`
	serviceScript = `t=/usr/local/bin/thinkpol
allow=$1 modes=$2; shift 2
make() {
	if [ ! -e /etc/thinkpol/config.json ]; then "$t" config init "$@" || return; fi
	is=$("$t" config allow) || return
	is=${is%%,*}
	case $is in lan | tunnel) ;; *) is=isolation ;; esac
	case " $modes " in *" $is "*) ;; *) echo "its config.json has $is, not $modes: change it there"; return 1 ;; esac
	"$t" config allow "$allow" || return
	"$t" service install -user "" || return
	sleep 2
	systemctl is-active -q thinkpol.service || { echo "thinkpol doesn't stay up"; return 1; }
}
out=$(make "$@" 2>&1) || { printf '%s\n' "$out" >&2; exit 1; }`
)

func (c *Commands) service(m domain.Machine, to *target) step {
	args := func() []string {
		switch allows := allowed(to.allows); {
		case to.switches.Tunnel: // set up by hand
			return []string{allows, "lan tunnel", "-mode", "lan"}
		case to.switches.LAN:
			return []string{allows, "lan", "-mode", "lan"}
		default:
			return []string{allows, "isolation", "-isolation", "supervisor", "-transports", "reality,udp,p2p"}
		}
	}
	return step{
		name: "Starts with the system",
		done: func(ctx context.Context) (bool, error) { return c.isDone(ctx, m, serviceDoneScript, args()[:2]...) },
		do: func(ctx context.Context) error {
			_, err := c.run(ctx, m, slow, nil, serviceScript, args()...)
			return err
		},
	}
}

// allowed is as thinkpol config allow takes it.
func allowed(s domain.Switches) string {
	var names []string
	for _, name := range s.ToAllow().Names() {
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
	// $1 is the oldest version that will do, $3 the key that has to have signed the file. A
	// version is a time, so one far ahead is of a map that a stolen key signed. The worker of a closed-off node has to be
	// ready too. A member is connected once it connects on boot by its own choice, not by
	// the space's: that is turned on last. An older thinkpol doesn't say whose word it is.
	runsMapScript = `od -An -v -tx1 ` + mapFile + ` 2>/dev/null | tr -d ' \n' | grep -q "$3" || exit 0
status=$(/usr/local/bin/thinkpol status 2>/dev/null)
case $2 in
closed-off) printf '%s\n' "$status" | grep -q '^worker: *ready' || exit 0 ;;
member) case $(/usr/local/bin/thinkpol connect-on-boot 2>/dev/null) in "connect-on-boot: on" | "connect-on-boot: on; chosen here") ;; *) exit 0 ;; esac ;;
esac
v=$(printf '%s\n' "$status" | sed -n 's/^space:.*map version \([0-9]*\)$/\1/p')
if [ "${v:-0}" -ge "$1" ] && [ "$v" -lt $(($1 + 3600)) ]; then echo done; fi`
	readMapScript = `systemctl reload-or-restart thinkpol.service
runs() { ` + runsMapScript + `; }
wait=${2#member}
for _ in $(seq 60); do if [ "$(runs "$1" "$wait" "$3")" = done ]; then break; fi; sleep 1; done
if [ "$(runs "$1" "$wait" "$3")" != done ]; then
	/usr/local/bin/thinkpol status 2>&1 | sed -n 's/^worker: */its worker is /p; s/^thinkpol status: //p' >&2; exit 1
fi
if [ "$2" = member ]; then
	out=$({ /usr/local/bin/thinkpol connect && /usr/local/bin/thinkpol connect-on-boot on; } 2>&1) || { printf '%s\n' "$out" >&2; exit 1; }
fi`
)

func (c *Commands) firstMap(id domain.NodeID, m domain.Machine, closedOff bool) step {
	number := func(v uint64) string { return strconv.FormatUint(v, 10) }
	is := "member"
	if closedOff {
		is = "closed-off"
	}
	var has uint64
	given := step{
		done: func(ctx context.Context) (bool, error) {
			_, v, err := c.files.LastMap()
			if err != nil {
				return false, err
			}
			has = v
			key, err := c.files.SigningKey()
			if err != nil {
				return false, err
			}
			return c.isDone(ctx, m, runsMapScript, number(v), is, key)
		},
		do: func(ctx context.Context) error {
			sealed, v, err := c.files.LastMap()
			if err != nil {
				return err
			}
			key, err := c.files.SigningKey()
			if err != nil {
				return err
			}
			if err := c.put(ctx, m, mapFile, "600", sealed); err != nil {
				return err
			}
			_, err = c.run(ctx, m, slow, nil, readMapScript, number(v), is, key)
			return err
		},
	}
	return step{name: "Its map", do: func(ctx context.Context) error {
		if err := given.take(ctx); err != nil || m.HasMap >= has {
			return err
		}
		return c.editor.Act(ctx, domain.SetMachine(id, func(m *domain.Machine) error { m.HasMap = has; return nil }))
	}}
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
