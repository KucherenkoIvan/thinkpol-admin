package example

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/application/ports"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// Machines play the machines of the example, and whoever opens the link of a
// new one.
type Machines struct {
	spaces ports.SpaceReader
	act    func(context.Context, domain.Action) error
	wake   chan struct{}

	mu    sync.Mutex
	scene string
	since time.Time
}

func NewMachines(spaces ports.SpaceReader, act func(context.Context, domain.Action) error) *Machines {
	return &Machines{spaces: spaces, act: act, wake: make(chan struct{}, 1), scene: "well"}
}

// Handle has Run look at the space again.
func (m *Machines) Handle(context.Context, ddd.DomainEvent) error {
	select {
	case m.wake <- struct{}{}:
	default: // it is about to look
	}
	return nil
}

type step struct {
	after time.Duration
	do    domain.Action
}

// Run does what the space waits for, each step a while after it was first
// needed. A step that is no longer needed is forgotten.
func (m *Machines) Run(ctx context.Context) error {
	due := map[string]time.Time{}
	for {
		space, err := m.spaces.Get(ctx, ddd.NoTransaction)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		steps := m.steps(space)
		for name := range due {
			if _, needed := steps[name]; !needed {
				delete(due, name)
			}
		}
		next := time.Hour
		for name, step := range steps {
			if _, known := due[name]; !known {
				due[name] = time.Now().Add(step.after)
			}
			left := time.Until(due[name])
			if left <= 0 {
				delete(due, name)
				if err := m.act(ctx, step.do); err != nil && !ddd.IsDomainError(err) && ctx.Err() == nil {
					slog.Warn("the example's machines", "error", err)
				}
				continue // its own change wakes the loop
			}
			next = min(next, left)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-m.wake:
		case <-time.After(next):
		}
	}
}

func (m *Machines) steps(space domain.Space) map[string]step {
	steps := map[string]step{}
	health, _ := m.Health(context.Background())
	for id, invite := range space.Invites {
		if invite.State == domain.InviteMaking {
			steps["invite "+string(id)] = step{1800 * time.Millisecond, func(s *domain.Space) error {
				return s.InviteMade(id, "thinkpol://join/example-"+string(id), time.Now().Add(7*24*time.Hour))
			}}
		}
	}
	version := space.Maps[0].Version
	coming := false
	for _, id := range space.Behind() {
		if _, silent := health.Silent[id]; silent {
			continue
		}
		coming = true
		after := 900*time.Millisecond + rand.N(500*time.Millisecond)
		switch {
		case id == space.Self:
			after = 300 * time.Millisecond
		case space.IsDevice(id): // at its next check
			after = 1900*time.Millisecond + rand.N(2200*time.Millisecond)
		}
		steps[fmt.Sprintf("map %d %s", version, id)] = step{after, func(s *domain.Space) error { return s.Took(id, version) }}
	}
	if space.Publishing && !coming {
		steps[fmt.Sprintf("done %d", version)] = step{900 * time.Millisecond, (*domain.Space).FinishPublishing}
	}
	return steps
}

func (m *Machines) Health(context.Context) (domain.Health, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	health := domain.Health{Traffic: map[domain.Pair]float64{
		domain.Between("laptop", "relay-home"):  14,
		domain.Between("desktop", "relay-home"): 2.4,
		domain.Between("nas", "relay-home"):     0.7,
		domain.Between("phone-3", "relay-2"):    5,
	}}
	switch m.scene {
	case "link":
		health.Down = map[domain.Pair]time.Time{domain.Between("nas", "relay-home"): m.since}
	case "server":
		health.Silent = map[domain.NodeID]time.Time{"relay": m.since}
	case "device":
		health.Silent = map[domain.NodeID]time.Time{"nas": m.since}
	}
	return health, nil
}

const samples = 40 // in an hour

func (m *Machines) Samples(ctx context.Context, link domain.Pair) (domain.Samples, error) {
	health, _ := m.Health(ctx)
	base := 42.0 // ms
	if domain.Between(link.A, "relay-home") == link || domain.Between(link.B, "relay-home") == link {
		base = 1.4
	}
	silent := 0 // of the newest samples
	for _, since := range []time.Time{health.Down[link], health.Silent[link.A], health.Silent[link.B]} {
		if !since.IsZero() {
			silent = max(silent, min(samples, 1+int(time.Since(since)/(time.Hour/samples))))
		}
	}
	all := domain.Samples{Delays: make([]float64, samples)}
	for i := range samples - silent {
		// a wave that moves on by one sample a second
		t := float64(time.Now().Unix() + int64(i))
		all.Delays[i] = base * (1.09 + 0.05*math.Sin(t*1.7+base) + 0.04*math.Sin(t*0.61+float64(len(link.String()))))
	}
	return all, nil
}

// Scene is something that can happen in the example.
type Scene struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	On    bool   `json:"on"`
	// Ready is whether it can happen now.
	Ready bool `json:"ready"`
}

func (m *Machines) Scenes(ctx context.Context) ([]Scene, error) {
	space, err := m.spaces.Get(ctx, ddd.NoTransaction)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	_, invited := invited(space)
	scenes := []Scene{
		{ID: "well", Label: "all well"}, {ID: "link", Label: "a link down"}, {ID: "server", Label: "a server down"},
		{ID: "device", Label: "nas offline"}, {ID: "open", Label: "someone opens the link"},
		{ID: "expire", Label: "the link expires"}, {ID: "small", Label: "start over"}, {ID: "large", Label: "28 machines"},
	}
	for i := range scenes {
		s := &scenes[i]
		s.On = s.ID == m.scene
		s.Ready = invited || (s.ID != "open" && s.ID != "expire")
	}
	return scenes, nil
}

func invited(space domain.Space) (domain.NodeID, bool) {
	for _, n := range space.Draft.Nodes {
		if space.Invites[n.ID].State == domain.InviteReady {
			return n.ID, true
		}
	}
	return "", false
}

// Play makes a scene happen.
func (m *Machines) Play(ctx context.Context, scene string) error {
	act := func(*domain.Space) error { return nil }
	switch scene {
	case "open", "expire":
		act = func(s *domain.Space) error {
			id, _ := invited(*s)
			if scene == "open" {
				return s.InviteWasOpened(id, "417 702")
			}
			return s.InviteHasExpired(id)
		}
	case "small", "large":
		first := map[string]func(time.Time) domain.Space{"small": Small, "large": Large}[scene]
		act = func(s *domain.Space) error {
			*s = first(time.Now())
			return nil
		}
		m.set("well")
	case "well", "link", "server", "device":
		m.set(scene)
	default:
		return &domain.NotFoundError{}
	}
	return m.act(ctx, act)
}

func (m *Machines) set(scene string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.scene, m.since = scene, time.Now().Add(-4*time.Minute)
}
