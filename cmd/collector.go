package cmd

import (
	"context"
	"errors"
	"log"
	"sync"
	"time"

	"watch-power-bt/metric"
)

// collector keeps the latest metrics of every device. The streams of the devices update them in the
// background, so that asking for them does not wait for a device.
type collector struct {
	mu    sync.RWMutex
	state map[string]snapshot

	// minBackoff is the wait before a stream that failed is started again, it doubles with every failure
	// until it is maxBackoff and starts over after a stream that sent metrics.
	minBackoff, maxBackoff time.Duration
}

// snapshot is the latest metrics of a device and when they arrived.
type snapshot struct {
	metrics []metric.Metric
	updated time.Time
}

func newCollector() *collector {
	return &collector{
		state:      map[string]snapshot{},
		minBackoff: time.Second,
		maxBackoff: time.Minute,
	}
}

// set keeps the metrics as the latest ones of the device.
func (c *collector) set(name string, metrics []metric.Metric, now time.Time) {

	c.mu.Lock()
	defer c.mu.Unlock()

	c.state[name] = snapshot{metrics: metrics, updated: now}
}

// clear forgets the metrics of the device, which is what a device that is not streaming anymore needs.
func (c *collector) clear(name string) {

	c.mu.Lock()
	defer c.mu.Unlock()

	delete(c.state, name)
}

// get returns the latest metrics of the device. ok is false when there are none yet or when they are
// older than staleAfter.
func (c *collector) get(name string, now time.Time, staleAfter time.Duration) (metrics []metric.Metric, ok bool) {

	c.mu.RLock()
	defer c.mu.RUnlock()

	s, ok := c.state[name]

	if !ok || now.Sub(s.updated) > staleAfter {
		return nil, false
	}

	return s.metrics, true
}

// run streams the device into the collector until ctx is done. A stream that fails is started again after
// a wait that grows with every failure, and what the device sent before is forgotten meanwhile.
func (c *collector) run(ctx context.Context, d namedDevice) {

	backoff := c.minBackoff

	for {

		sent := false

		err := d.device.Stream(ctx, func(metrics []metric.Metric) {
			sent = true
			c.set(d.name, metrics, time.Now())
		})

		if ctx.Err() != nil {
			return
		}

		c.clear(d.name)

		if sent {
			backoff = c.minBackoff
		}

		if err == nil {
			err = errors.New("the stream ended")
		}

		log.Printf("Streaming %s failed, trying again in %v: %v", d.name, backoff, err)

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
