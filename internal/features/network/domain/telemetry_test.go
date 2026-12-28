package domain_test

import (
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"

	. "github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

var noon = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)

// far is behind two servers, lone has only this computer next to it, and home is a member's
// machine that lets others in.
func telling() Network {
	server := Switches{Ingress: true, Relay: true, Egress: true}
	n := Network{Nodes: []Node{
		{ID: "one", ClosedOff: true, Switches: server}, {ID: "two", ClosedOff: true, Switches: server}, {ID: "far", ClosedOff: true, Switches: server},
		{ID: "lone", ClosedOff: true, Switches: server}, {ID: "laptop"}, {ID: "phone"}, {ID: "home", Switches: Switches{Ingress: true, LAN: true}},
	}}
	for _, p := range []Pair{Between("laptop", "one"), Between("laptop", "lone"), Between("phone", "one"), Between("home", "one"), Between("home", "two"), Between("one", "two"), Between("one", "far"), Between("two", "far")} {
		n.Links = append(n.Links, Link{Pair: p})
	}
	return n
}

// record is of links that have been so for ten minutes.
func record(at time.Time, state LinkState, others ...NodeID) Record {
	return with(Record{At: at}, state, at.Add(-10*time.Minute), others...)
}

func with(r Record, state LinkState, since time.Time, others ...NodeID) Record {
	if r.Links = maps.Clone(r.Links); r.Links == nil {
		r.Links = map[NodeID]LinkRecord{}
	}
	for _, o := range others {
		r.Links[o] = LinkRecord{State: state, Since: since}
	}
	return r
}

func told(at time.Time, r Record) Telemetry { return Telemetry{}.With(nil, &r, at) }

// well is all of it up, asked for five minutes.
func well() Health {
	return Health{Self: "laptop", Asked: noon.Add(-5 * time.Minute), Telemetry: map[NodeID]Telemetry{
		"laptop": told(noon, record(noon, LinkUp, "one", "lone")),
		"one":    told(noon, record(noon, LinkUp, "laptop", "phone", "two", "far")),
		"two":    told(noon, record(noon, LinkUp, "one", "far")),
		"far":    told(noon, record(noon, LinkUp, "one", "two")),
		"lone":   told(noon, record(noon, LinkUp, "laptop")),
	}}
}

func TestWhatIsWrong(t *testing.T) {
	old := noon.Add(-10 * time.Minute)
	says := func(h Health, id NodeID, state LinkState, others ...NodeID) {
		h.Telemetry[id] = told(noon, with(*h.Telemetry[id].Latest, state, old, others...))
	}
	silent := func(h Health, ids ...NodeID) {
		for _, id := range ids {
			h.Telemetry[id] = told(old, *h.Telemetry[id].Latest)
		}
	}
	farOff := func(h *Health) {
		silent(*h, "far")
		says(*h, "one", LinkDown, "far")
		says(*h, "two", LinkDown, "far")
	}
	toFar := []Pair{Between("far", "one"), Between("far", "two")}
	for name, c := range map[string]struct {
		change   func(h *Health)
		broken   []Pair
		unheard  map[NodeID]Unheard
		problems []string // of one
	}{
		"nothing": {change: func(*Health) {}},
		"a phone that is off, and a link at rest": {change: func(h *Health) {
			says(*h, "one", LinkDown, "phone")
			says(*h, "one", LinkSuspended, "two")
			one := h.Telemetry["one"]
			one.Latest.Problems = []string{"neighbor_down", "no_link_up", "starting"}
		}},
		"a member's machine that lets others in is off": {change: func(h *Health) {
			h.Telemetry["home"] = told(old, record(old, LinkUp, "one", "two"))
			says(*h, "one", LinkDown, "home")
			says(*h, "two", LinkDown, "home")
		}},
		"a problem": {change: func(h *Health) { h.Telemetry["one"].Latest.Problems = []string{"apply_failed", "neighbor_down"} }, problems: []string{"apply_failed"}},
		"a cut link, by both ends": {change: func(h *Health) {
			says(*h, "one", LinkDown, "two")
			says(*h, "two", LinkDown, "one")
		}, broken: []Pair{Between("one", "two")}},
		"the ends disagree":                      {change: func(h *Health) { says(*h, "two", LinkDown, "one") }, broken: []Pair{Between("one", "two")}},
		"the ends disagree, down is an old word": {change: func(h *Health) { says(*h, "far", LinkDown, "one"); silent(*h, "far") }, unheard: map[NodeID]Unheard{"far": Unreached}},
		"the ends disagree, up is an old word":   {change: func(h *Health) { says(*h, "one", LinkDown, "far"); silent(*h, "far") }, broken: toFar[:1], unheard: map[NodeID]Unheard{"far": Unreached}},
		"a server is off":                        {change: farOff, broken: toFar, unheard: map[NodeID]Unheard{"far": Lost}},
		"off, but this app just began to ask":    {change: func(h *Health) { farOff(h); h.Asked = noon.Add(-10 * time.Second) }, broken: toFar},
		"nobody is asked again and again":        {change: func(h *Health) { farOff(h); h.Asked = time.Time{} }},
		"far off for one, and two is there for others only": {change: func(h *Health) {
			silent(*h, "far", "two")
			says(*h, "one", LinkDown, "far")
		}, broken: toFar[:1], unheard: map[NodeID]Unheard{"two": Unreached}},
		"down was said a minute ago": {change: func(h *Health) {
			h.Telemetry["two"] = told(noon.Add(-time.Minute), with(*h.Telemetry["two"].Latest, LinkDown, old, "one"))
		}, unheard: map[NodeID]Unheard{"two": Unreached}},
		"down was said before this app asked": {change: func(h *Health) {
			h.Asked = noon.Add(-10 * time.Second)
			h.Telemetry["two"] = told(noon.Add(-20*time.Second), with(*h.Telemetry["two"].Latest, LinkDown, old, "one"))
		}},
		"one is silent, but this computer has a link with it": {change: func(h *Health) {
			silent(*h, "one", "far")
			says(*h, "two", LinkDown, "one", "far")
		}, broken: []Pair{Between("far", "two"), Between("one", "two")}},
		"two of them are off": {change: func(h *Health) {
			silent(*h, "far", "two")
			says(*h, "one", LinkDown, "far", "two")
		}, broken: []Pair{Between("far", "one"), Between("one", "two")}, unheard: map[NodeID]Unheard{"far": Lost, "two": Lost}},
		"the only one next to it is this computer":  {change: func(h *Health) { silent(*h, "lone"); says(*h, "laptop", LinkDown, "lone") }},
		"it says nothing, and the link to it is up": {change: func(h *Health) { silent(*h, "lone") }},
		"this computer has just woken": {change: func(h *Health) {
			h.Asked = noon
			silent(*h, "two", "far", "lone")
		}},
		"this computer lost its network": {change: func(h *Health) {
			silent(*h, "one", "two", "far", "lone")
			says(*h, "laptop", LinkDown, "one", "lone")
		}},
		"what a map opens anew is down": {change: func(h *Health) {
			h.Sent = noon.Add(-20 * time.Second)
			silent(*h, "far")
			for _, id := range []NodeID{"one", "two"} {
				h.Telemetry[id] = told(noon, with(*h.Telemetry[id].Latest, LinkDown, noon.Add(-15*time.Second), "far"))
			}
			h.Telemetry["two"] = told(noon, with(*h.Telemetry["two"].Latest, LinkDown, time.Time{}, "one"))
		}},
		"a link was down before the map":  {change: func(h *Health) { h.Sent = noon.Add(-20 * time.Second); says(*h, "one", LinkDown, "two") }, broken: []Pair{Between("one", "two")}},
		"a map a while ago":               {change: func(h *Health) { h.Sent = noon.Add(-2 * time.Minute); farOff(h) }, broken: toFar, unheard: map[NodeID]Unheard{"far": Lost}},
		"no key for one that others hear": {change: func(h *Health) { h.Telemetry["far"] = h.Telemetry["far"].Locked(); says(*h, "one", LinkDown, "far") }, broken: toFar[:1]},
		"no key for one of the two next to it": {change: func(h *Health) {
			farOff(h)
			h.Telemetry["two"] = h.Telemetry["two"].Locked()
		}, broken: toFar[:1]},
	} {
		t.Run(name, func(t *testing.T) {
			h := well()
			c.change(&h)
			n := NewNews(telling(), h, noon)
			broken := slices.SortedFunc(maps.Keys(n.Broken), func(a, b Pair) int { return slices.Compare([]NodeID{a.A, a.B}, []NodeID{b.A, b.B}) })
			if !slices.Equal(broken, c.broken) {
				t.Errorf("broken: %v, want %v", broken, c.broken)
			}
			if !maps.Equal(n.Unheard, c.unheard) {
				t.Errorf("unheard: %v, want %v", n.Unheard, c.unheard)
			}
			if !slices.Equal(n.Problems["one"], c.problems) || len(n.Problems) > len(c.problems) {
				t.Errorf("problems: %v, want %v", n.Problems, c.problems)
			}
		})
	}
}

func TestAPhoneThatIsOff(t *testing.T) {
	at := func(minutes time.Duration) time.Time { return noon.Add(-minutes * time.Minute) }
	for name, c := range map[string]struct {
		one, two LinkRecord
		silent   bool
		since    time.Time
		off      bool
	}{
		"off":                        {one: LinkRecord{State: LinkDown, Since: at(9)}, two: LinkRecord{State: LinkDown, Since: at(5)}, since: at(5), off: true},
		"it never came":              {one: LinkRecord{State: LinkDown}, two: LinkRecord{State: LinkDown}, off: true},
		"there by one of them":       {one: LinkRecord{State: LinkDown, Since: at(9)}, two: LinkRecord{State: LinkUp, Since: at(8)}},
		"at rest":                    {one: LinkRecord{State: LinkDown, Since: at(9)}, two: LinkRecord{State: LinkSuspended, Since: at(8)}},
		"only this computer lost it": {one: LinkRecord{State: LinkDown, Since: at(9)}, two: LinkRecord{State: LinkDown, Since: at(9)}, silent: true},
	} {
		t.Run(name, func(t *testing.T) {
			net, h := telling(), well()
			net.Links = append(net.Links, Link{Pair: Between("phone", "two")}, Link{Pair: Between("laptop", "phone")})
			h.Telemetry["laptop"] = told(noon, with(*h.Telemetry["laptop"].Latest, LinkDown, at(1), "phone"))
			for id, l := range map[NodeID]LinkRecord{"one": c.one, "two": c.two} {
				h.Telemetry[id].Latest.Links["phone"], h.Telemetry[id].Latest.Links["home"] = l, l
				if c.silent {
					h.Telemetry[id] = told(at(3), *h.Telemetry[id].Latest)
				}
			}
			n := NewNews(net, h, noon)
			for _, id := range []NodeID{"phone", "home"} {
				if since, off := n.Off(id); off != c.off || !since.Equal(c.since) {
					t.Errorf("%s: off %v since %v, want %v since %v", id, off, since, c.off, c.since)
				}
			}
			h.Telemetry["laptop"] = told(noon, record(noon, LinkUp, "phone"))
			if _, off := NewNews(net, h, noon).Off("phone"); off {
				t.Error("off, and this computer has a link with it")
			}
			h.Telemetry["home"] = told(noon, record(noon, LinkUp, "one", "two"))
			for _, id := range []NodeID{"home", "one"} { // it is heard, and a server
				if _, off := NewNews(net, h, noon).Off(id); off {
					t.Errorf("%s is off", id)
				}
			}
		})
	}
}

func TestAClockThatIsAnHourOff(t *testing.T) {
	theirs := noon.Add(time.Hour)
	was := record(theirs.Add(-3*time.Minute), LinkUp, "two", "phone")
	then := with(Record{At: theirs.Add(-2 * time.Minute), Links: was.Links, Problems: []string{"retrying"}}, LinkDown, theirs.Add(-150*time.Second), "two", "phone")
	now := with(Record{At: theirs, Links: then.Links}, LinkDown, theirs.Add(-150*time.Second), "two")
	h := well()
	h.Telemetry["one"] = Telemetry{}.With([]Record{was, then}, &now, noon)
	n := NewNews(telling(), h, noon)
	if since := n.Broken[Between("one", "two")].Since; !since.Equal(noon.Add(-150 * time.Second)) {
		t.Errorf("down since %v", since)
	}
	want := []Happening{
		{At: noon.Add(-2 * time.Minute), Code: "retrying"},
		{At: noon.Add(-150 * time.Second), Link: "phone", State: LinkDown},
		{At: noon.Add(-150 * time.Second), Link: "two", State: LinkDown},
	}
	if got := n.Happenings("one"); !reflect.DeepEqual(got, want) {
		t.Errorf("happened: %+v", got)
	}
	want = []Happening{{At: noon.Add(-150 * time.Second), Link: "one", State: LinkDown}}
	if got := n.Happenings("phone"); !reflect.DeepEqual(got, want) { // by the server's word
		t.Errorf("the phone's: %+v", got)
	}
	h.Telemetry["one"] = Telemetry{Heard: noon}.With([]Record{was, then}, nil, noon) // nothing tells its clock yet
	if n := NewNews(telling(), h, noon); !n.Broken[Between("one", "two")].Since.IsZero() || len(n.Happenings("one")) > 0 {
		t.Errorf("times by an unknown clock: %+v, %+v", n.Broken, n.Happenings("one"))
	}
}

func TestTheFirstThingAfterAQuietTime(t *testing.T) {
	cut := noon.Add(-2 * time.Minute)
	quiet := record(noon.Add(-2*time.Hour), LinkUp, "two", "far")
	first := with(quiet, LinkDown, cut, "two")
	first.At, first.Problems = cut, []string{"apply_failed"}
	now := with(first, LinkDown, cut, "two")
	now.At = noon
	link := Happening{At: cut, Link: "two", State: LinkDown}
	for name, c := range map[string]struct {
		records []Record
		want    []Happening
	}{
		"the app was open":                 {records: []Record{quiet, first}, want: []Happening{{At: cut, Code: "apply_failed"}, link}},
		"the server forgot the one before": {records: []Record{first}, want: []Happening{link}},
		"it is long since":                 {records: []Record{with(quiet, LinkDown, noon.Add(-3*time.Hour), "two")}},
	} {
		t.Run(name, func(t *testing.T) {
			h := well()
			h.Telemetry["one"] = Telemetry{}.With(c.records, &now, noon)
			if got := NewNews(telling(), h, noon).Happenings("one"); !reflect.DeepEqual(got, c.want) {
				t.Errorf("%+v, want %+v", got, c.want)
			}
		})
	}
}

func TestWhatHasTheServersAskedAgainAndAgain(t *testing.T) {
	servers := []NodeID{"one", "two", "far", "lone"}
	for name, c := range map[string]struct {
		change func(h Health)
		want   bool
	}{
		"nothing":                     {change: func(Health) {}},
		"a server's problem":          {change: func(h Health) { h.Telemetry["one"].Latest.Problems = []string{"worker_restarted", "apply_failed"} }, want: true},
		"a restart that is over":      {change: func(h Health) { h.Telemetry["one"].Latest.Problems = []string{"worker_restarted"} }},
		"this computer's own problem": {change: func(h Health) { h.Telemetry["laptop"].Latest.Problems = []string{"default_not_usable"} }},
		"a phone that is off":         {change: func(h Health) { h.Telemetry["one"].Latest.Links["phone"] = LinkRecord{State: LinkDown} }},
		"a cut link":                  {change: func(h Health) { h.Telemetry["one"].Latest.Links["two"] = LinkRecord{State: LinkDown} }, want: true},
	} {
		t.Run(name, func(t *testing.T) {
			h := well()
			c.change(h)
			if got := h.Suspicious(servers); got != c.want {
				t.Errorf("%v", got)
			}
		})
	}
}

func TestAnswersAddUp(t *testing.T) {
	at := func(s int) time.Time { return noon.Add(time.Duration(s) * time.Second) }
	carries := func(r Record, bytes uint64) *Record {
		l := r.Links["two"]
		l.Bytes = bytes
		r.Links["two"] = l
		return &r
	}
	up := func(s int, bytes uint64) *Record {
		return carries(with(Record{At: at(s)}, LinkUp, noon.Add(-time.Hour), "two"), bytes)
	}
	speed := func(a Telemetry) float64 { return a.Latest.Links["two"].Speed }
	first, second := *up(-900, 0), *up(-60, 0)
	a := Telemetry{}.With([]Record{first, second}, up(0, 1_000_000), at(0))
	if len(a.Records) != 2 || speed(a) != 0 {
		t.Fatalf("%+v", a)
	}
	a = a.With([]Record{first, second}, up(10, 11_000_000), at(10)) // asked anew
	if len(a.Records) != 2 || speed(a) != 8 {
		t.Errorf("%d records, %v Mbit/s", len(a.Records), speed(a))
	}
	locked := a.With(nil, nil, at(20)).Locked()
	if !locked.Unreadable || locked.Latest != nil || len(locked.Records) != 2 {
		t.Errorf("no key: %+v", locked)
	}
	if again := locked.With(nil, nil, at(25)); !again.Unreadable {
		t.Error("an answer without a record made it readable")
	}
	if a = locked.With(nil, up(30, 12_000_000), at(30)); a.Unreadable || len(a.Records) != 2 || speed(a) != 0 {
		t.Errorf("a key again: %+v", a)
	}
	if a = a.With(nil, up(40, 5), at(40)); speed(a) != 0 {
		t.Errorf("another connection: %v Mbit/s", speed(a))
	}
	later := *up(50, 9_000_000)
	later = with(later, LinkUp, at(45), "two")
	if a = a.With(nil, carries(later, 9_000_000), at(50)); speed(a) != 0 {
		t.Errorf("a link that came up again: %v Mbit/s", speed(a))
	}
	if a = a.With([]Record{*up(20, 0)}, nil, at(51)); !a.Latest.At.Equal(at(50)) {
		t.Error("an older record is how it is now")
	}
}
