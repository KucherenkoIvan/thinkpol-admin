package devmap

import (
	"cmp"
	"errors"
	"maps"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"

	"github.com/KucherenkoIvan/thinkpol-vpn/linksettings"
	"github.com/KucherenkoIvan/thinkpol-vpn/netmap"
)

const dnsPort = 53

// rawDefaults has the keys that config.json has for the same options.
type rawDefaults struct {
	pos               Pos
	KillSwitch        scalar   `yaml:"kill_switch"`
	SplitTunnel       scalar   `yaml:"split_tunnel"`
	AllowLocalNetwork scalar   `yaml:"allow_local_network"`
	ConnectOnBoot     scalar   `yaml:"connect_on_boot"`
	Apps              []scalar `yaml:"apps"`
	DNS               struct {
		Upstream []scalar `yaml:"upstream"`
	} `yaml:"dns"`
	RedialInterval   scalar               `yaml:"link_redial_interval_ms"`
	SuspendIdleLinks scalar               `yaml:"suspend_idle_links"`
	Transports       map[string]rawTiming `yaml:"transports"`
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

// rawSpaceDefaults has the switches of a node that is added as well.
type rawSpaceDefaults struct {
	rawDefaults
	switches map[string]scalar
}

func (d *rawSpaceDefaults) UnmarshalYAML(node ast.Node) error {
	type Options rawDefaults // without its method; exported, or the parser can't set it
	var f struct {
		Options `yaml:",inline"`
		Ingress scalar `yaml:"ingress"`
		Relay   scalar `yaml:"relay"`
		Egress  scalar `yaml:"egress"`
		LAN     scalar `yaml:"lan"`
		Tunnel  scalar `yaml:"tunnel"`
	}
	if err := yaml.NodeToValue(node, &f, yaml.Strict()); err != nil {
		return err
	}
	d.rawDefaults = rawDefaults(f.Options)
	d.pos = posOf(node)
	d.switches = map[string]scalar{"ingress": f.Ingress, "relay": f.Relay, "egress": f.Egress, "lan": f.LAN, "tunnel": f.Tunnel}
	return nil
}

func (c *checker) spaceDefaults(s *Spec, raw rawSpaceDefaults) {
	s.Defaults, _ = c.defaults("space", raw.rawDefaults)
	s.SwitchDefaults = map[string]bool{}
	for _, name := range slices.Sorted(maps.Keys(raw.switches)) {
		if v := raw.switches[name]; v.set() {
			s.SwitchDefaults[name] = c.trueOrFalse("space", "defaults: "+name, v, false)
		}
	}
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
		SuspendIdleLinks:  onOff("suspend_idle_links", raw.SuspendIdleLinks),
	}
	d.SplitTunnel, _ = text("split_tunnel", raw.SplitTunnel)
	for _, v := range raw.DNS.Upstream {
		if s, ok := text("dns.upstream", v); ok {
			d.DNSUpstreams = append(d.DNSUpstreams, resolverAddress(s))
		}
	}
	for _, v := range raw.Apps {
		if s, ok := text("apps", v); ok {
			d.Apps = append(d.Apps, s)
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

// NodeDefaults are what the nodes get into their sections: each its own values, and the
// space's for the rest that it can use. The two ends of a link need the same timings, and a
// node has no use for those of a transport that none of its links in the map has.
func (s *Spec) NodeDefaults() []netmap.Defaults {
	return s.nodeDefaults(s.withNeededPaths().linkTransports())
}

func (s *Spec) nodeDefaults(transports [][]string) []netmap.Defaults {
	all := make([]netmap.Defaults, len(s.Nodes))
	for i, n := range s.Nodes {
		d, space := n.Defaults, s.Defaults
		if n.RunsClosedOff() {
			space, _ = space.WithoutMember()
		}
		d.KillSwitch = cmp.Or(d.KillSwitch, space.KillSwitch)
		d.AllowLocalNetwork = cmp.Or(d.AllowLocalNetwork, space.AllowLocalNetwork)
		d.ConnectOnBoot = cmp.Or(d.ConnectOnBoot, space.ConnectOnBoot)
		d.SplitTunnel = cmp.Or(d.SplitTunnel, space.SplitTunnel)
		d.RedialInterval = cmp.Or(d.RedialInterval, space.RedialInterval)
		d.SuspendIdleLinks = cmp.Or(d.SuspendIdleLinks, space.SuspendIdleLinks)
		if len(d.DNSUpstreams) == 0 {
			d.DNSUpstreams = space.DNSUpstreams
		}
		if len(d.Apps) == 0 {
			d.Apps = space.Apps
		}
		d.Links = maps.Clone(d.Links)
		for _, name := range transports[i] {
			own, spaces := d.Links[name], space.Links[name]
			timing := netmap.LinkTiming{WakeupLimit: cmp.Or(own.WakeupLimit, spaces.WakeupLimit), IdleCheck: cmp.Or(own.IdleCheck, spaces.IdleCheck)}
			if timing == (netmap.LinkTiming{}) {
				continue
			}
			if d.Links == nil {
				d.Links = map[string]netmap.LinkTiming{}
			}
			d.Links[name] = timing
		}
		all[i] = d
	}
	return all
}

// linkTransports are those that the links of each node try.
func (s *Spec) linkTransports() [][]string {
	all := make([][]string, len(s.Nodes))
	links, _ := Links(s) // Plan reports what is wrong with them
	for _, l := range links {
		for _, name := range s.TransportsOf(l) {
			for _, end := range []int{l.From, l.To} {
				if !slices.Contains(all[end], name) {
					all[end] = append(all[end], name)
				}
			}
		}
	}
	return all
}

// Option is a default by its key, in a spec and in config.json, with its value as text.
type Option struct {
	Key, Value string // the value is empty where nobody gave one
	// Own is not so for a value that a node has from the space.
	Own bool
}

// optionsOf are all that the page offers (suspend_idle_links is the spec's alone), with the timings of these transports and of those that d
// has some of. A node that runs closed off has none that is a member's to choose.
func optionsOf(d netmap.Defaults, transports []string, closedOff bool) []Option {
	onOrOff := func(on *bool) string {
		if on == nil {
			return ""
		}
		return onOff(*on)
	}
	number := func(d *time.Duration, unit time.Duration) string {
		if d == nil {
			return ""
		}
		return strconv.Itoa(int(*d / unit))
	}
	var upstreams []string
	for _, a := range d.DNSUpstreams {
		if a.Port() == dnsPort {
			upstreams = append(upstreams, a.Addr().String())
		} else {
			upstreams = append(upstreams, a.String())
		}
	}
	var all []Option
	if !closedOff {
		all = []Option{
			{Key: "kill_switch", Value: onOrOff(d.KillSwitch)},
			{Key: "split_tunnel", Value: d.SplitTunnel},
			{Key: "allow_local_network", Value: onOrOff(d.AllowLocalNetwork)},
			{Key: "connect_on_boot", Value: onOrOff(d.ConnectOnBoot)},
			{Key: "dns.upstream", Value: strings.Join(upstreams, ", ")},
			{Key: "apps", Value: strings.Join(d.Apps, ", ")},
		}
	}
	all = append(all, Option{Key: "link_redial_interval_ms", Value: number(d.RedialInterval, time.Millisecond)})
	names := slices.Concat(transports, slices.Collect(maps.Keys(d.Links)))
	slices.Sort(names)
	for _, name := range slices.Compact(names) {
		timing, idle := d.Links[name], ""
		if i := timing.IdleCheck; i != nil {
			idle = shortDuration(i.Min) + "-" + shortDuration(i.Max)
		}
		all = append(all, Option{Key: transportKey(name) + wakeupLimit, Value: number(timing.WakeupLimit, time.Second)}, Option{Key: transportKey(name) + idleCheck, Value: idle})
	}
	return all
}

const wakeupLimit, idleCheck = ".wakeup_limit_seconds", ".idle_check"

func transportKey(name string) string { return "transports." + name }

// shortDuration is 1m where Go says 1m0s.
func shortDuration(d time.Duration) string {
	text := d.String()
	if short, whole := strings.CutSuffix(text, "m0s"); whole {
		return short + "m"
	}
	return text
}

// outsideOptions are the space's servers outside of it. The value is on, or a list of one's own.
var outsideOptions = []string{"stun", "nostr"}

// SpaceOptions are the servers outside the space, and the space's defaults: the switches of a node that is added, and what the
// nodes there can have, before a link has a transport as well.
func (s *Spec) SpaceOptions() []Option {
	var all []Option
	transports := append(slices.Concat(s.linkTransports()...), linksettings.UDP, linksettings.Reality, linksettings.P2P)
	for _, o := range append(granted(netmap.Switches{}), grantedSwitch{field: "lan"}, grantedSwitch{field: "tunnel"}) {
		value := ""
		if on, set := s.SwitchDefaults[o.field]; set {
			value = onOff(on)
		}
		all = append(all, Option{Key: o.field, Value: value})
	}
	all = append(all, optionsOf(s.Defaults, transports, false)...)
	for i, servers := range [][]string{s.STUN, s.Nostr} {
		value := strings.Join(servers, ", ")
		if slices.Equal(servers, [][]string{publicSTUN, publicNostr}[i]) {
			value = "on"
		}
		all = append(all, Option{Key: outsideOptions[i], Value: value})
	}
	for i := range all {
		all[i].Own = all[i].Value != ""
	}
	return all
}

// NodeOptions are what each node can have, with the values that its section gets.
func (s *Spec) NodeOptions() [][]Option {
	all, transports := make([][]Option, len(s.Nodes)), s.withNeededPaths().linkTransports()
	for i, d := range s.nodeDefaults(transports) {
		n, names := s.Nodes[i], slices.Concat(transports[i], slices.Collect(maps.Keys(d.Links)))
		all[i] = optionsOf(d, names, n.RunsClosedOff())
		for j, own := range optionsOf(n.Defaults, names, n.RunsClosedOff()) {
			all[i][j].Own = own.Value != ""
		}
	}
	return all
}

// SetOption gives a node, or the space with an empty name, a default of its own. An empty
// value takes it away.
func (s *Spec) SetOption(node, key, value string) (*Spec, error) {
	var of []any
	if node != "" {
		of = []any{"nodes", s.node(node)}
	}
	fields := []string{"defaults", key}
	if slices.Contains(outsideOptions, key) {
		of, fields = []any{"space"}, []string{key}
	} else if name, timing := strings.CutPrefix(key, "transports."); timing {
		name, timing, _ := strings.Cut(name, ".")
		fields = []string{"defaults", "transports", name, timing}
	} else if key == "dns.upstream" {
		fields = []string{"defaults", "dns", "upstream"}
	}
	out, err := s.edit(func(t *specText) {
		switch {
		case value == "":
			for _, field := range fields {
				of = append(of, field)
			}
			t.removeOut(of...)
		case strings.HasSuffix(key, idleCheck):
			least, most, _ := strings.Cut(value, "-")
			t.putIn(append(fields, "min"), specValue(least), of...)
			t.putIn(append(fields, "max"), specValue(most), of...)
		case value == "on" && slices.Contains(outsideOptions, key):
			t.putIn(fields, value, of...)
		case key == "dns.upstream" || key == "apps" || slices.Contains(outsideOptions, key):
			var all []string
			for _, a := range strings.Split(value, ",") {
				all = append(all, specValue(a))
			}
			t.putIn(fields, "["+strings.Join(all, ", ")+"]", of...)
		case key != "split_tunnel" && (value == "on" || value == "off"):
			t.putIn(fields, strconv.FormatBool(value == "on"), of...)
		default:
			t.putIn(fields, specValue(value), of...)
		}
	})
	if wrong := (*Error)(nil); value != "" && (strings.Contains(value, "$") || errors.As(err, &wrong)) {
		return nil, Refuse("%s", takes(key))
	}
	return out, err
}

var plainValue = regexp.MustCompile(`^(\d[0-9a-z.]*|[a-z]+-[a-z]+|space|off)$`)

// specValue quotes what a spec could take for something else, like null.
func specValue(text string) string {
	if text = strings.TrimSpace(text); plainValue.MatchString(text) {
		return text
	}
	return strconv.Quote(text)
}

func takes(key string) string {
	switch {
	case strings.HasSuffix(key, idleCheck):
		return "a range like 30s-1m, from " + shortDuration(linksettings.MinIdleCheck) + " to " + shortDuration(linksettings.MaxIdleCheck)
	case strings.HasSuffix(key, wakeupLimit):
		return "seconds, 0 to " + strconv.Itoa(int(linksettings.MaxWakeupLimit/time.Second))
	case key == "link_redial_interval_ms":
		return "milliseconds, 0 to " + strconv.Itoa(int(linksettings.MaxRedialInterval/time.Millisecond))
	case key == "dns.upstream":
		return "addresses like 192.0.2.53"
	case key == "apps":
		return "names of Android apps like org.example.app"
	case key == "split_tunnel":
		return strings.Join(netmap.SplitTunnels, ", ")
	}
	return "on or off"
}
