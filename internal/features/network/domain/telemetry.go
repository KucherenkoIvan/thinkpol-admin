package domain

import (
	"cmp"
	"slices"
	"time"
)

const (
	// silentAfter is three times as long as a node that is asked again and again takes to
	// answer. What it said before that is old.
	silentAfter = 30 * time.Second
	// recordsFor is how far back the last minutes go.
	recordsFor = 15 * time.Minute
	// clockSlack is how far an answer's way may move a node's clock.
	clockSlack = 2 * time.Second
)

// Telemetry is what a node told this app of itself. Its times are by the node's clock.
type Telemetry struct {
	Heard time.Time // by this computer's clock, as Ahead is
	// Unreadable: this app has no key for the last answer, so there is no Latest.
	Unreadable bool
	// Records are from when something changed, oldest first, and Latest is how it is now.
	Records []Record
	Latest  *Record
	// Ahead is what to add to the node's times, once one was made for an answer.
	Ahead *time.Duration
}

type Record struct {
	At       time.Time
	Links    map[NodeID]LinkRecord // by the other end
	Problems []string
}

type LinkState string

const (
	LinkUp        LinkState = "up"
	LinkDown      LinkState = "down"
	LinkSuspended LinkState = "suspended" // at rest
)

type LinkRecord struct {
	State     LinkState
	Since     time.Time // zero where the node doesn't know
	Transport string
	Failure   string        // the last, a code
	Delay     time.Duration // with Bytes, 0 unless it was asked for
	Bytes     uint64        // since the transport's connection began
	Speed     float64       // Mbit/s, 0 before two records tell
}

// With takes in an answer that came now. The answer may repeat records; made is the one made
// for it, if any.
func (t Telemetry) With(records []Record, made *Record, now time.Time) Telemetry {
	t.Heard, t.Records = now, slices.Clone(t.Records)
	t.Unreadable = t.Unreadable && len(records) == 0 && made == nil
	for _, r := range records {
		if !slices.ContainsFunc(t.Records, func(o Record) bool { return o.At.Equal(r.At) }) {
			t.Records = append(t.Records, r)
		}
		if t.Latest == nil || r.At.After(t.Latest.At) {
			t.Latest = &r
		}
	}
	if made != nil {
		if ahead := now.Sub(made.At); t.Ahead == nil || (ahead-*t.Ahead).Abs() > clockSlack {
			t.Ahead = &ahead
		}
		if t.Latest != nil {
			made.speeds(*t.Latest)
		}
		t.Latest = made
	}
	if t.Latest != nil {
		for len(t.Records) > 1 && t.Latest.At.Sub(t.Records[1].At) > recordsFor { // the first is what the next is compared with
			t.Records = t.Records[1:]
		}
	}
	return t
}

// Locked is for an answer whose last record this app has no key for.
func (t Telemetry) Locked() Telemetry {
	t.Unreadable, t.Latest = true, nil
	return t
}

// speeds are from what went over the same connections since the record before.
func (r *Record) speeds(before Record) {
	took := r.At.Sub(before.At)
	if took <= 0 || took > silentAfter {
		return
	}
	for id, l := range r.Links {
		was := before.Links[id]
		if was.Bytes > 0 && l.Bytes >= was.Bytes && l.Since.Equal(was.Since) && l.Transport == was.Transport {
			l.Speed = float64(l.Bytes-was.Bytes) * 8 / 1e6 / took.Seconds()
			r.Links[id] = l
		}
	}
}

// here is a time of the node's by this computer's clock, zero while that isn't known.
func (t Telemetry) here(at time.Time) time.Time {
	if t.Ahead == nil || at.IsZero() {
		return time.Time{}
	}
	return at.Add(*t.Ahead)
}

// of is what the node says of its link now.
func (t Telemetry) of(other NodeID) (l LinkRecord, says bool) {
	if t.Latest == nil {
		return l, false
	}
	l, says = t.Latest.Links[other]
	l.Since = t.here(l.Since)
	return l, says
}

// problems leaves out what the links say already, a phone's that is off among them, and
// what passes by itself.
func (r Record) problems() []string {
	return slices.DeleteFunc(slices.Clone(r.Problems), func(code string) bool {
		return code == "neighbor_down" || code == "no_link_up" || code == "starting"
	})
}

// standing leaves out a restart, which is over and said for as long as the server runs.
func standing(problems []string) []string {
	return slices.DeleteFunc(slices.Clone(problems), func(code string) bool { return code == "worker_restarted" })
}

// Suspicious: some node's last word is of something wrong at one of the servers, which holds
// only while it is said again.
func (h Health) Suspicious(servers []NodeID) bool {
	for id, t := range h.Telemetry {
		if t.Latest == nil {
			continue
		}
		if slices.Contains(servers, id) && len(standing(t.Latest.problems())) > 0 ||
			slices.ContainsFunc(servers, func(id NodeID) bool { return t.Latest.Links[id].State == LinkDown }) {
			return true
		}
	}
	return false
}

// News is what the nodes tell of the live network, by those that this app hears now.
type News struct {
	net   Network
	self  NodeID
	sent  time.Time // the last map, while it may still open links anew
	fresh map[NodeID]Telemetry
	// Broken are links between servers that an end calls down.
	Broken map[Pair]LinkRecord
	// Unheard are servers that others tell of and this app doesn't hear.
	Unheard  map[NodeID]Unheard
	Problems map[NodeID][]string // codes
}

type Unheard string

const (
	Lost      Unheard = "lost"      // nobody hears from it
	Unreached Unheard = "unreached" // others do
)

// NewNews decides what is wrong. It claims nothing by a word from before the nodes were
// asked again and again, nor by one that is old.
func NewNews(net Network, h Health, now time.Time) News {
	n := News{net: net, self: h.Self, fresh: map[NodeID]Telemetry{}, Broken: map[Pair]LinkRecord{}, Unheard: map[NodeID]Unheard{}, Problems: map[NodeID][]string{}}
	if h.Asked.IsZero() {
		return n
	}
	if now.Sub(h.Sent) < SpreadTime {
		n.sent = h.Sent
	}
	for _, o := range net.Nodes {
		t, known := h.Telemetry[o.ID]
		if !known || t.Heard.Before(h.Asked) || now.Sub(t.Heard) > silentAfter {
			continue
		}
		n.fresh[o.ID] = t
		if o.Tells() && t.Latest != nil && len(t.Latest.problems()) > 0 {
			n.Problems[o.ID] = t.Latest.problems()
		}
	}
	for _, l := range net.Links {
		for _, told := range n.Told(l.Pair) {
			if n.serves(l.A) && n.serves(l.B) && n.down(told.LinkRecord) {
				n.Broken[l.Pair] = told.LinkRecord
				break
			}
		}
	}
	if now.Sub(h.Asked) <= silentAfter {
		return n
	}
	for _, o := range net.Nodes {
		if _, heard := n.fresh[o.ID]; heard || !o.Serves() || n.mine(o.ID).there() {
			continue
		}
		switch down, there := n.toldOf(o.ID); {
		case there:
			n.Unheard[o.ID] = Unreached
		case down && !n.mayBeHeard(o.ID):
			n.Unheard[o.ID] = Lost
		}
	}
	return n
}

func (n News) tells(id NodeID) bool  { return n.net.Node(id).Tells() }
func (n News) serves(id NodeID) bool { return n.net.Node(id).Serves() }

func (l LinkRecord) there() bool { return l.State == LinkUp || l.State == LinkSuspended }

// down is not so for a link that the last map may have opened anew.
func (n News) down(l LinkRecord) bool {
	return l.State == LinkDown && (n.sent.IsZero() || !l.Since.IsZero() && l.Since.Before(n.sent))
}

// mine is what this computer says of its link with a node.
func (n News) mine(id NodeID) LinkRecord {
	l, _ := n.fresh[n.self].of(id)
	return l
}

// Ails is the problem that makes a server wrong, a code, or empty.
func (n News) Ails(id NodeID) string {
	if all := standing(n.Problems[id]); len(all) > 0 && n.serves(id) {
		return all[0]
	}
	return ""
}

// toldOf is the word of the others that tell on a node: down by one, there by one.
func (n News) toldOf(id NodeID) (down, there bool) {
	for by, t := range n.fresh {
		if l, says := t.of(id); says && by != n.self && n.tells(by) && n.net.Link(Between(by, id)) != nil {
			down, there = down || n.down(l), there || l.there()
		}
	}
	return down, there
}

// Off: the others say that a member's machine has no link, since when the last one ended.
func (n News) Off(id NodeID) (since time.Time, off bool) {
	_, heard := n.fresh[id]
	if down, there := n.toldOf(id); heard || there || !down || n.serves(id) || n.mine(id).there() {
		return since, false
	}
	for by, t := range n.fresh {
		if l, _ := t.of(id); n.tells(by) && l.State == LinkDown && l.Since.After(since) {
			since = l.Since
		}
	}
	return since, true
}

// mayBeHeard: a node next to it has a link with somebody, and this app doesn't have that
// one's word on it, as where only this computer has lost the way to both.
func (n News) mayBeHeard(id NodeID) bool {
	return slices.ContainsFunc(n.net.Links, func(l Link) bool {
		next := l.Other(id)
		if !l.Has(id) || !n.tells(next) {
			return false
		}
		_, says := n.fresh[next].of(id)
		_, there := n.toldOf(next)
		return !says && (there || n.mine(next).there())
	})
}

// Unreadable: it answers, and this app has no key for what it says.
func (n News) Unreadable(id NodeID) bool { return n.fresh[id].Unreadable }

// Told is one end's word on a link.
type Told struct {
	By NodeID
	LinkRecord
}

// Told has the word of each end that is heard.
func (n News) Told(p Pair) []Told {
	var all []Told
	for _, by := range []NodeID{p.A, p.B} {
		if l, says := n.fresh[by].of(p.Other(by)); says {
			all = append(all, Told{By: by, LinkRecord: l})
		}
	}
	return all
}

// Happening is what a node's record says that its record before didn't.
type Happening struct {
	At time.Time
	// Link is the other end of the one that State and Code, why it failed, are of. Empty: Code
	// is a problem of the node's own.
	Link  NodeID
	State LinkState
	Code  string
	Over  bool // the problem
}

// Happenings are a node's last minutes, the newest first: by its own word, and on a link
// that it says nothing of by the other end's.
func (n News) Happenings(id NodeID) []Happening {
	var all []Happening
	for by, t := range n.fresh {
		if t.Ahead == nil || by != id && (len(n.fresh[id].Records) > 0 || n.net.Link(Between(by, id)) == nil) {
			continue
		}
		for i, now := range t.Records {
			var before Record // the server forgets it, but a link that is down says since when
			if i > 0 {
				before = t.Records[i-1]
			}
			for other, l := range now.Links {
				was := before.Links[other]
				if by != id && other != id || n.net.Node(other) == nil || (was.State == LinkDown) == (l.State == LinkDown) {
					continue
				}
				h := Happening{At: t.here(l.Since), Link: other, State: l.State}
				if h.At.IsZero() {
					h.At = t.here(now.At)
				}
				if i == 0 && t.Heard.Sub(h.At) > recordsFor {
					continue
				}
				if by != id {
					h.Link = by
				}
				if l.State == LinkDown {
					h.Code = l.Failure
				}
				all = append(all, h)
			}
			if by != id || i == 0 {
				continue
			}
			for _, code := range now.problems() {
				if !slices.Contains(before.Problems, code) {
					all = append(all, Happening{At: t.here(now.At), Code: code})
				}
			}
			for _, code := range before.problems() {
				if !slices.Contains(now.Problems, code) {
					all = append(all, Happening{At: t.here(now.At), Code: code, Over: true})
				}
			}
		}
	}
	slices.SortFunc(all, func(a, b Happening) int {
		return cmp.Or(b.At.Compare(a.At), cmp.Compare(a.Link, b.Link), cmp.Compare(a.Code, b.Code))
	})
	return all
}
