package example_test

import (
	"context"
	"testing"
	"testing/synctest"
	"time"

	"github.com/KucherenkoIvan/go-kernel/ddd"

	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/adapters/example"
	"github.com/KucherenkoIvan/thinkpol-admin/internal/features/network/domain"
)

// memory is where the space is kept.
type memory struct{ domain.Space }

func (m *memory) Get(context.Context, ddd.Transaction) (domain.Space, error) { return m.Space, nil }

// play runs the example's machines on a fake clock.
func play(t *testing.T, test func(m *example.Machines, act func(domain.Action), space *memory)) {
	synctest.Test(t, func(t *testing.T) {
		space := &memory{example.Small(time.Now())}
		var machines *example.Machines
		do := func(ctx context.Context, action domain.Action) error {
			if err := action(&space.Space); err != nil {
				return err
			}
			return machines.Handle(ctx, nil)
		}
		machines = example.NewMachines(space, do)
		ctx, cancel := context.WithCancel(t.Context())
		stopped := make(chan error)
		go func() { stopped <- machines.Run(ctx) }()
		test(machines, func(action domain.Action) {
			t.Helper()
			synctest.Wait()
			if err := do(ctx, action); err != nil {
				t.Fatal(err)
			}
			synctest.Wait()
		}, space)
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
}

func after(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func scene(t *testing.T, m *example.Machines, name string) {
	t.Helper()
	synctest.Wait()
	if err := m.Play(t.Context(), name); err != nil {
		t.Fatal(name, err)
	}
	synctest.Wait()
}

func TestMachinesTakeAMapOneAfterAnother(t *testing.T) {
	play(t, func(m *example.Machines, act func(domain.Action), space *memory) {
		scene(t, m, "device") // the nas is off
		act(domain.Do(domain.Rename("nas", "attic")))
		act(func(s *domain.Space) error { return s.Publish(time.Now()) })
		after(time.Second / 2)
		if has := space.Has; has["laptop"] != 13 || has["relay"] != 12 {
			t.Errorf("after half a second: %v", has)
		}
		after(1300 * time.Millisecond)
		if has := space.Has; has["relay"] != 13 || has["desktop"] != 12 || !space.Publishing {
			t.Errorf("the devices are still to come: %v", has)
		}
		after(5 * time.Second)
		if v := space.View(domain.Health{}); v.Publishing || v.UpToDate != 4 {
			t.Errorf("after five more: %+v", space.Has)
		}
		scene(t, m, "well")
		after(5 * time.Second)
		if space.Has["nas"] != 13 {
			t.Errorf("the nas is back: %v", space.Has)
		}
	})
}

func TestSomebodyJoins(t *testing.T) {
	play(t, func(m *example.Machines, act func(domain.Action), space *memory) {
		var id domain.NodeID
		act(func(s *domain.Space) (err error) { id, err = s.Add(domain.Device, nil); return err })
		if err := m.Play(t.Context(), "open"); err == nil {
			t.Error("nobody has a link yet")
		}
		act(func(s *domain.Space) error { return s.Pull(domain.Physical, id, "relay") })
		after(2 * time.Second)
		scene(t, m, "expire")
		act(func(s *domain.Space) error { return s.NewInvite(id) })
		after(2 * time.Second)
		scene(t, m, "open")
		act(func(s *domain.Space) error { return s.Approve(id, time.Now()) })
		after(6 * time.Second)
		if v := space.View(domain.Health{}); v.UpToDate != 6 || v.Publishing {
			t.Errorf("%+v", space.Has)
		}
		scene(t, m, "large")
		if len(space.Draft.Nodes) != 28 {
			t.Error("not 28 machines")
		}
	})
}

func TestALinkThatIsDownHasNoDelays(t *testing.T) {
	play(t, func(m *example.Machines, _ func(domain.Action), _ *memory) {
		link := domain.Between("nas", "relay-home")
		newest := func() float64 {
			s, err := m.Samples(t.Context(), link)
			if err != nil || s.Delays[0] == 0 {
				t.Fatal(s, err)
			}
			return s.Delays[len(s.Delays)-1]
		}
		if newest() == 0 {
			t.Error("nothing is wrong yet")
		}
		scene(t, m, "link")
		if newest() != 0 {
			t.Error("it is down")
		}
	})
}
