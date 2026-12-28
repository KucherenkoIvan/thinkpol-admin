package edit

import (
	"cmp"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// told is what a machine's Health tab has beside its links.
func (d drawing) told(id domain.NodeID) NodeHealth {
	h := NodeHealth{Problems: []string{}, Happened: []Happened{}, Says: words(string(d.news.Unheard[id]))}
	if d.news.Unreadable(id) {
		h.Says = words("unreadable")
	}
	if since, off := d.news.Off(id); off {
		h.Says, h.Since = "off", millis(since)
	}
	for _, code := range d.news.Problems[id] {
		h.Problems = append(h.Problems, words(code))
	}
	for _, o := range d.news.Happenings(id) {
		v := Happened{At: millis(o.At), Says: words(o.Code), Wrong: !o.Over}
		if o.Link != "" {
			v.Link, v.Wrong = d.name(o.Link), o.State == domain.LinkDown && d.old.Node(id).Serves() && d.old.Node(o.Link).Serves()
			if v.Says = string(o.State); o.Code != "" {
				v.Says += " · " + words(o.Code)
			}
		} else if o.Over {
			v.Says += " · over"
		}
		h.Happened = append(h.Happened, v)
	}
	return h
}

// words are for a code of thinkpol's. One that this app doesn't know is shown as it is.
func words(code string) string {
	return cmp.Or(map[string]string{
		"lost":       "nobody hears it",
		"unreached":  "this app can't reach it",
		"unreadable": "another version or key",

		"no_answer":   "no answer",
		"given_up":    "given up",
		"unreachable": "can't be dialed",

		"apply_failed":           "map not applied",
		"default_not_usable":     "default not usable",
		"egress_interface_down":  "egress interface down",
		"entries_skipped":        "part of the map unusable",
		"isolation_mismatch":     "wrong isolation",
		"links_refused":          "refuses links",
		"removed_from_space":     "removed from the space",
		"switch_not_allowed":     "switch not allowed",
		"transport_not_allowed":  "transport not allowed",
		"transport_plugin_down":  "transport plugin down",
		"worker_down":            "worker down",
		"worker_restarted":       "worker restarted",
		"rule_chain_unavailable": "exit of a rule unavailable",
	}[code], code)
}
