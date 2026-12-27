package setup

import (
	"context"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// quick is for a command that only asks, slow for one that waits for something there, and
// upload for one that gets thinkpol.
const (
	quick  = 30 * time.Second
	slow   = 3 * time.Minute
	upload = 15 * time.Minute
)

func (c *Commands) run(ctx context.Context, m domain.Machine, limit time.Duration, input []byte, script string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, err := c.shell.Run(ctx, m.SSH, ports.Command{Script: script, Args: args, Input: input})
	return strings.TrimSpace(out), err
}

// found is what a machine is, by its own words.
type found struct {
	system    string
	addresses []netip.Addr
	// drops: its firewall lets nothing through that isn't to it or from it.
	drops bool
}

// lookScript changes nothing.
const lookScript = `say() { printf '%s %s\n' "$1" "$2"; }
say system "$(uname -s)"
say arch "$(uname -m)"
say name "$(sed -n 's/^NAME=//p; s/^VERSION_ID=//p' /etc/os-release 2>/dev/null | tr -d '"' | tr '\n' ' ')"
if [ -d /run/systemd/system ]; then say systemd yes; fi
if [ -c /dev/net/tun ]; then say tun yes; fi
ip -o addr show scope global 2>/dev/null | while read -r _ _ _ address _; do say address "${address%/*}"; done
if command -v nft >/dev/null; then
	nft list ruleset 2>/dev/null | awk '/^table/ {t = $3} /hook forward/ && /policy drop/ && t !~ /^thinkpol/ {print "drops yes"; exit}'
else
	iptables -S FORWARD 2>/dev/null | sed -n 's/^-P FORWARD DROP$/drops yes/p'
fi
t=/usr/local/bin/thinkpol
if [ -e "$t" ] && ! "$t" help 2>/dev/null | grep -q 'config allow'; then say old yes; fi
say space "$(sed -n 's/^space-id: *"\(.*\)"/\1/p' /var/lib/thinkpol/space/space.pub 2>/dev/null)"`

var archs = map[string]string{"x86_64": "amd64", "aarch64": "arm64"}

// look says whether the machine can be set up, and what it is.
func (c *Commands) look(ctx context.Context, id domain.NodeID) bool {
	_, m, _, err := c.machine(ctx, id)
	var says []string
	if err == nil {
		says, err = c.ask(ctx, m, lookScript)
	}
	if err != nil {
		c.notReached(ctx, id, err)
		return false
	}
	is, f := map[string]string{}, found{}
	for _, l := range says {
		key, value, _ := strings.Cut(l, " ")
		if at, err := netip.ParseAddr(value); key == "address" && err == nil {
			f.addresses = append(f.addresses, at)
		} else {
			is[key] = line(value)
		}
	}
	f.addresses = slices.DeleteFunc(f.addresses, func(a netip.Addr) bool { return !public(a) })
	slices.SortStableFunc(f.addresses, func(a, b netip.Addr) int { return a.BitLen() - b.BitLen() })
	f.system, f.drops = line(strings.ReplaceAll(is["name"], " GNU/Linux", "")+" "+strings.ReplaceAll(is["arch"], "_", "-")), is["drops"] == "yes"
	refused := ""
	switch trust, err := c.files.Trust(); {
	case err != nil:
		refused = saysError(err)
	case is["system"] != "Linux":
		refused = "it runs " + is["system"] + ", not Linux"
	case archs[is["arch"]] == "":
		refused = "no thinkpol for " + is["arch"]
	case is["systemd"] != "yes":
		refused = "it has no systemd"
	case is["tun"] != "yes":
		refused = "it has no /dev/net/tun"
	case is["space"] != "" && !strings.Contains(string(trust), `"`+is["space"]+`"`):
		refused = "it is a node of another space"
	case is["old"] == "yes":
		refused = "its thinkpol is too old: update it there"
	case len(f.addresses) == 0:
		refused = "it has no public address"
	}
	c.update(ctx, id, func(j *job) {
		if j.found = f; refused != "" {
			j.stage, j.says = Refused, refused
		}
	})
	if refused == "" && !m.Address.IsValid() {
		err := c.editor.Act(ctx, domain.SetMachine(id, func(m *domain.Machine) error { m.Address = f.addresses[0]; return nil }))
		if err != nil {
			c.notReached(ctx, id, err)
			return false
		}
	}
	return refused == ""
}

func (c *Commands) ask(ctx context.Context, m domain.Machine, script string, args ...string) ([]string, error) {
	out, err := c.run(ctx, m, quick, nil, script, args...)
	return strings.Split(out, "\n"), err
}

var shared = netip.MustParsePrefix("100.64.0.0/10") // a provider's own, behind its NAT

func public(a netip.Addr) bool { return a.IsGlobalUnicast() && !a.IsPrivate() && !shared.Contains(a) }

func (c *Commands) notReached(ctx context.Context, id domain.NodeID, err error) {
	stage := Refused
	for kind, is := range map[ports.ShellErrorKind]Stage{ports.NewHostKey: NewKey, ports.NoKeyThere: NoKey} {
		if isShell(err, kind) {
			stage = is
		}
	}
	c.update(ctx, id, func(j *job) { j.stage, j.says = stage, saysError(err) })
}

// portScript prints the program that listens at a TCP port.
const portScript = `ss -Hltnp "sport = :$1" | sed 's/.*users:(("\([^"]*\)".*/\1/' | head -n 1`

// siteScript has the thinkpol there judge the site as the node would.
const siteScript = `t=/usr/local/bin/thinkpol
if [ ! -x "$t" ]; then t=` + uploaded + `; fi
exec "$t" camouflage check "$1"`

// check looks whether what was given for ingress would do.
func (c *Commands) check(ctx context.Context, id domain.NodeID) {
	_, m, _, err := c.machine(ctx, id)
	if err != nil || !m.Picked.Ingress {
		return
	}
	c.update(ctx, id, func(j *job) {
		j.port, j.site = CheckView{State: Checking}, CheckView{}
		if m.Site != "" {
			j.site.State = Checking
		}
	})
	port := c.checkPort(ctx, m)
	c.update(ctx, id, func(j *job) { j.port = port })
	if m.Site == "" {
		return
	}
	site := CheckView{State: Bad}
	target, away, err := c.checkSite(ctx, m)
	if err == nil {
		err = c.editor.Act(ctx, domain.SetMachine(id, func(now *domain.Machine) error {
			if now.Site == m.Site {
				now.Target = target
			}
			return nil
		}))
	}
	if site.Says = "TLS 1.3 · " + away.String() + " away"; err != nil {
		site.Says = saysError(err)
	} else {
		site.State = OK
	}
	c.update(ctx, id, func(j *job) { j.site = site })
}

func (c *Commands) checkPort(ctx context.Context, m domain.Machine) CheckView {
	port := strconv.Itoa(int(m.Port))
	holder, err := c.run(ctx, m, quick, nil, portScript, port)
	switch {
	case err != nil:
		return CheckView{State: Bad, Says: saysError(err)}
	case holder != "" && holder != "thinkpol":
		return CheckView{State: Bad, Says: line(holder)}
	case !m.Address.IsValid() || c.outside.Reached(ctx, netip.AddrPortFrom(m.Address, m.Port)):
		return CheckView{State: OK}
	}
	return CheckView{State: Doubtful, Says: "not reached from here"}
}

func (c *Commands) checkSite(ctx context.Context, m domain.Machine) (target netip.AddrPort, away time.Duration, err error) {
	if err := c.upload(ctx, m); err != nil {
		return target, 0, err
	}
	out, err := c.run(ctx, m, slow, nil, siteScript, m.Site)
	if err != nil {
		return target, 0, err
	}
	at, far, _ := strings.Cut(out, " ")
	if target, err = netip.ParseAddrPort(at); err == nil {
		away, err = time.ParseDuration(far)
	}
	return target, away, err
}
