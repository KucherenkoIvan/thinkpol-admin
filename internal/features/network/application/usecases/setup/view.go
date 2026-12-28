package setup

import (
	"context"
	"maps"
	"slices"
	"strconv"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// MachineView is one that is reached over SSH, beside its node on the canvas.
type MachineView struct {
	Node  domain.NodeID `json:"node"`
	SSH   string        `json:"ssh"`
	Stage Stage         `json:"stage"`
	Says  string        `json:"says"` // why it doesn't go on, or a new key's fingerprint
	// Card is what the node says on the canvas; empty: what every node does.
	Card     string       `json:"card"`
	System   string       `json:"system"`
	Drops    bool         `json:"drops"` // its firewall may stop relay and egress
	Bare     bool         `json:"bare"`
	Switches []SwitchView `json:"switches"`
	// Asks is for an address, a port and a site.
	Asks      bool       `json:"asks"`
	Address   string     `json:"address"`
	Port      string     `json:"port"`
	Site      string     `json:"site"`
	PortCheck CheckView  `json:"portCheck"`
	SiteCheck CheckView  `json:"siteCheck"`
	Steps     []StepView `json:"steps"`
	CanSetUp  bool       `json:"canSetUp"`
	// Allows are the switches turned off that its config.json allows until it is reached.
	Allows []domain.Switch `json:"allows"`
}

type SwitchView struct {
	Name domain.Switch `json:"name"`
	On   bool          `json:"on"`
	Cant string        `json:"cant"` // why it can't be turned on beside the others
}

// CheckState is of something given, and of a step.
type CheckState string

const (
	Waiting  CheckState = ""
	Checking CheckState = "checking"
	OK       CheckState = "ok"
	Doubtful CheckState = "doubtful"
	Bad      CheckState = "bad"
)

type CheckView struct {
	State CheckState `json:"state"`
	Says  string     `json:"says"`
}

type StepView struct {
	Name  string     `json:"name"`
	State CheckState `json:"state"`
	Says  string     `json:"says"`
}

type Queries struct {
	canvas ports.CanvasReader
	shell  ports.Shell
	files  ports.SpaceFiles
	jobs   *jobs
}

func NewQueries(canvas ports.CanvasReader, commands *Commands) *Queries {
	return &Queries{canvas: canvas, shell: commands.shell, files: commands.files, jobs: &commands.jobs}
}

// Addresses are those to offer for a new machine.
func (q *Queries) Addresses() []string { return q.shell.Addresses() }

// CanRun refuses switches that a machine reached over SSH can't have together.
func (q *Queries) CanRun(switches domain.Switches) error { return canRun(q.files, switches) }

func (q *Queries) Machines(ctx context.Context) ([]MachineView, error) {
	for {
		jobs, turn := q.jobs.now()
		canvas, err := q.canvas.Canvas(ctx, ddd.NoTransaction)
		if err != nil {
			return nil, ports.Meant(err)
		}
		if _, now := q.jobs.now(); now == turn { // or the two may be of different times
			return q.views(canvas, jobs), nil
		}
	}
}

func (q *Queries) views(canvas domain.CanvasReadModel, jobs map[domain.NodeID]job) []MachineView {
	views := []MachineView{}
	for _, id := range slices.Sorted(maps.Keys(canvas.Machines)) {
		if node := canvas.Draft.Node(id); node != nil {
			views = append(views, q.view(canvas, canvas.Machines[id], *node, jobs[id]))
		}
	}
	return views
}

func (q *Queries) view(canvas domain.CanvasReadModel, m domain.Machine, node domain.Node, j job) MachineView {
	live := canvas.Last().Network
	v := MachineView{
		Node: node.ID, SSH: m.SSH, Stage: j.stage, Says: j.says, System: j.found.system, Bare: node.Bare, Switches: []SwitchView{},
		Asks: m.Picked.Ingress, Port: strconv.Itoa(int(m.Port)), Site: m.Site, PortCheck: j.port, SiteCheck: j.site,
		Steps: append([]StepView{}, j.steps...), Allows: append([]domain.Switch{}, m.TooMuch(node.ID, live, canvas.Draft).Names()...),
	}
	if m.Address.IsValid() {
		v.Address = m.Address.String()
	}
	on := node.And(m.Picked)
	v.Drops = j.found.drops && (on.Relay || on.Egress)
	for _, name := range domain.SwitchNames {
		s := SwitchView{Name: name, On: on.Has(name)}
		if !s.On {
			if err := canRun(q.files, on.With(name, true)); err != nil {
				s.Cant = saysError(err)
			}
		}
		v.Switches = append(v.Switches, s)
	}
	if there := live.Node(node.ID); v.Stage == Idle && !node.Bare && there != nil {
		if lacks := there.ToAllow().Without(m.Allows).Names(); m.HasMap == 0 {
			v.Stage, v.Says = Stopped, "it has no map yet"
		} else if len(lacks) > 0 {
			v.Stage, v.Says = Stopped, "its config.json doesn't allow "+string(lacks[0])
		}
	}
	ready := j.port.State == OK || j.port.State == Doubtful
	v.CanSetUp = v.Stage != SettingUp && v.Stage != Connecting && (!node.Bare || v.Stage == Found || v.Stage == Stopped) &&
		on != domain.Switches{} && (!m.Picked.Ingress || m.Target.IsValid() && ready && j.site.State == OK)
	v.Card = card(v, live.Node(node.ID) != nil)
	return v
}

func card(v MachineView, live bool) string {
	switch {
	case v.Stage == Connecting:
		return "connecting"
	case v.Stage == NewKey:
		return "a new key"
	case v.Stage == NoKey:
		return "no key there"
	case v.Stage == Refused:
		return "not reached"
	case v.Stage == SettingUp:
		return "setting up"
	case v.Stage == Stopped:
		return "cut off half way"
	case v.Bare:
		return "not set up"
	case !live:
		return "ready"
	}
	return ""
}
