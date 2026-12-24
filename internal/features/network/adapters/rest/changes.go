package rest

import (
	"context"
	"sync"

	"github.com/KucherenkoIvan/go-kernel/ddd"
)

// Changes tells every open stream that the view is no longer what it sent
// last. It carries no data: a stream reads the view anew, so a slow one
// skips steps and still ends at the latest.
type Changes struct {
	mu      sync.Mutex
	streams map[chan struct{}]bool
	done    chan struct{}
}

func NewChanges() *Changes {
	return &Changes{streams: map[chan struct{}]bool{}, done: make(chan struct{})}
}

// Run ends the open streams when the service stops; the HTTP server would
// otherwise wait for them.
func (c *Changes) Run(ctx context.Context) error {
	<-ctx.Done()
	close(c.done)
	return nil
}

func (c *Changes) Handle(context.Context, ddd.DomainEvent) error {
	c.Tell()
	return nil
}

func (c *Changes) Tell() {
	c.mu.Lock()
	defer c.mu.Unlock()
	for stream := range c.streams {
		select {
		case stream <- struct{}{}:
		default: // already told, hasn't read the view yet
		}
	}
}

func (c *Changes) subscribe() (changed <-chan struct{}, unsubscribe func()) {
	stream := make(chan struct{}, 1)
	c.mu.Lock()
	defer c.mu.Unlock()
	c.streams[stream] = true
	return stream, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		delete(c.streams, stream)
	}
}
