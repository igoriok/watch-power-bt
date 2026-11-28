package metrics

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"
)

// StreamFunc sends the metrics that a source produces to emit, until ctx is done or it fails. It is what
// the Stream method of a device is.
type StreamFunc func(ctx context.Context, emit func([]Metric)) error

// Collector keeps the latest metrics of every source, by name. The streams of the sources update them in the
// background, so that asking for them does not wait for a source.
type Collector struct {
	mu    sync.RWMutex
	state map[string]snapshot

	logger *slog.Logger

	// minBackoff is the wait before a stream that failed is started again, it doubles with every failure
	// until it is maxBackoff and starts over after a stream that sent metrics.
	minBackoff, maxBackoff time.Duration
}

// snapshot is the latest metrics of a source and when they arrived.
type snapshot struct {
	metrics []Metric
	updated time.Time
}

// NewCollector creates a collector that starts a stream again after a second at first and a minute at most. It
// logs the streams that failed to logger.
func NewCollector(logger *slog.Logger) *Collector {
	return &Collector{
		state:      map[string]snapshot{},
		logger:     logger,
		minBackoff: time.Second,
		maxBackoff: time.Minute,
	}
}

// Set keeps the metrics as the latest ones of the source.
func (c *Collector) Set(name string, metrics []Metric, now time.Time) {

	c.mu.Lock()
	defer c.mu.Unlock()

	c.state[name] = snapshot{metrics: metrics, updated: now}
}

// Clear forgets the metrics of the source, which is what a source that is not streaming anymore needs.
func (c *Collector) Clear(name string) {

	c.mu.Lock()
	defer c.mu.Unlock()

	delete(c.state, name)
}

// Get returns the latest metrics of the source. ok is false when there are none yet or when they are
// older than staleAfter.
func (c *Collector) Get(name string, now time.Time, staleAfter time.Duration) (metrics []Metric, ok bool) {

	c.mu.RLock()
	defer c.mu.RUnlock()

	s, ok := c.state[name]

	if !ok || now.Sub(s.updated) > staleAfter {
		return nil, false
	}

	return s.metrics, true
}

// Run streams the source into the collector until ctx is done. A stream that fails is started again after
// a wait that grows with every failure, and what the source sent before is forgotten meanwhile.
func (c *Collector) Run(ctx context.Context, name string, stream StreamFunc) {

	backoff := c.minBackoff

	for {

		sent := false

		err := stream(ctx, func(metrics []Metric) {
			sent = true
			c.Set(name, metrics, time.Now())
		})

		if ctx.Err() != nil {
			return
		}

		c.Clear(name)

		if sent {
			backoff = c.minBackoff
		}

		if err == nil {
			err = errors.New("the stream ended")
		}

		c.logger.Warn("Streaming failed, trying again", "device", name, "retry_in", backoff, "error", err)

		wait := time.NewTimer(backoff)

		select {
		case <-ctx.Done():
			wait.Stop()
			return
		case <-wait.C:
		}

		backoff = min(backoff*2, c.maxBackoff)
	}
}
