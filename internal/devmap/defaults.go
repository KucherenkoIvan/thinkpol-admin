package devmap

import (
	"maps"
	"net/netip"
	"slices"
	"strconv"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"

	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

const dnsPort = 53

// rawDefaults has the keys that config.json has for the same options.
type rawDefaults struct {
	pos               Pos
	KillSwitch        scalar `yaml:"kill_switch"`
	SplitTunnel       scalar `yaml:"split_tunnel"`
	AllowLocalNetwork scalar `yaml:"allow_local_network"`
	ConnectOnBoot     scalar `yaml:"connect_on_boot"`
	DNS               struct {
		Upstream []scalar `yaml:"upstream"`
	} `yaml:"dns"`
	RedialInterval scalar               `yaml:"link_redial_interval_ms"`
	Transports     map[string]rawTiming `yaml:"transports"`
}

type rawTiming struct {
	WakeupLimit scalar `yaml:"wakeup_limit_seconds"`
	IdleCheck   struct {
		Min scalar `yaml:"min"`
		Max scalar `yaml:"max"`
	} `yaml:"idle_check"`
}

func (d *rawDefaults) UnmarshalYAML(node ast.Node) error {
	type fields rawDefaults // without this method
	var f fields
	if err := yaml.NodeToValue(node, &f, yaml.Strict()); err != nil {
		return err
	}
	*d = rawDefaults(f)
	d.pos = posOf(node)
	return nil
}

func (c *checker) nodeDefaults(n Node, label string, raw rawDefaults) netmap.Defaults {
	d, at := c.defaults(label, raw)
	if !n.RunsClosedOff() {
		return d
	}
	d, members := d.WithoutMember()
	for _, key := range members {
		c.errorf(at[key], "%s: defaults: %s is a member's to choose, and a node that runs closed off has none", label, key)
	}
	return d
}

// defaults also returns where each option is written.
func (c *checker) defaults(label string, raw rawDefaults) (netmap.Defaults, map[string]Pos) {
	at, before := map[string]Pos{}, len(c.errs)
	// text is of an option that is written and whose ${NAME}s are set.
	text := func(key string, v scalar) (string, bool) {
		if !v.set() {
			return "", false
		}
		at[key] = v.pos
		return c.value(v)
	}
	onOff := func(key string, v scalar) *bool {
		if _, ok := text(key, v); !ok {
			return nil
		}
		return new(c.trueOrFalse(label, "defaults: "+key, v, false))
	}
	number := func(key string, v scalar, unit time.Duration) *time.Duration {
		s, ok := text(key, v)
		if !ok {
			return nil
		}
		n, err := strconv.ParseUint(s, 10, 32) // so it can't overflow in any unit
		if err != nil {
			c.errorf(v.pos, "%s: defaults: %s %q is not a whole number, 0 or more", label, key, s)
			return nil
		}
		return new(time.Duration(n) * unit) //nolint:gosec // 32 bits
	}
	duration := func(key string, v scalar) time.Duration {
		s, ok := text(key, v)
		if !ok {
			return 0
		}
		d, err := time.ParseDuration(s)
		if err != nil {
			c.errorf(v.pos, "%s: defaults: %s %q is not a duration like 30s", label, key, s)
		}
		return d
	}

	d := netmap.Defaults{
		KillSwitch:        onOff("kill_switch", raw.KillSwitch),
		AllowLocalNetwork: onOff("allow_local_network", raw.AllowLocalNetwork),
		ConnectOnBoot:     onOff("connect_on_boot", raw.ConnectOnBoot),
		RedialInterval:    number("link_redial_interval_ms", raw.RedialInterval, time.Millisecond),
	}
	d.SplitTunnel, _ = text("split_tunnel", raw.SplitTunnel)
	for _, v := range raw.DNS.Upstream {
		if s, ok := text("dns.upstream", v); ok {
			d.DNSUpstreams = append(d.DNSUpstreams, resolverAddress(s))
		}
	}
	for _, name := range slices.Sorted(maps.Keys(raw.Transports)) {
		t, key := raw.Transports[name], "transports."+name
		l := netmap.LinkTiming{WakeupLimit: number(key+".wakeup_limit_seconds", t.WakeupLimit, time.Second)}
		at[key] = raw.pos
		if i := t.IdleCheck; i.Min.set() || i.Max.set() {
			// One end without the other is a zero, which Usable refuses.
			l.IdleCheck = &netmap.IdleCheck{Min: duration(key+".idle_check", i.Min), Max: duration(key+".idle_check", i.Max)}
		}
		if d.Links == nil {
			d.Links = map[string]netmap.LinkTiming{}
		}
		d.Links[name] = l
	}
	if len(c.errs) > before {
		return d, at
	}
	d, bad := d.Usable()
	for _, key := range bad {
		c.errorf(at[key], "%s: defaults: no node can use this %s (`tpol-admin map spec` has the bounds)", label, key)
	}
	return d, at
}

// resolverAddress is invalid for what is none.
func resolverAddress(s string) netip.AddrPort {
	if a, err := netip.ParseAddr(s); err == nil {
		return netip.AddrPortFrom(a, dnsPort)
	}
	a, _ := netip.ParseAddrPort(s)
	return a
}
