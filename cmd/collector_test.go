package cmd

import (
	"context"
	"errors"
	"testing"
	"time"

	"watch-power-bt/metric"
)

func testMetrics(value float32) []metric.Metric {
	return []metric.Metric{{Def: metric.NewGauge("battery_voltage", "Battery voltage", "%.1f V"), Value: value}}
}

func TestCollectorGet(t *testing.T) {

	c := newCollector()
	now := time.Now()

	t.Run("nothing yet", func(t *testing.T) {

		if _, ok := c.get("bms", now, time.Minute); ok {
			t.Error("got metrics of a device that sent none")
		}
	})

	t.Run("fresh metrics", func(t *testing.T) {

		c.set("bms", testMetrics(53.5), now)

		metrics, ok := c.get("bms", now.Add(10*time.Second), time.Minute)

		if !ok || len(metrics) != 1 || metrics[0].Value != float32(53.5) {
			t.Errorf("got %v, %v", metrics, ok)
		}
	})

	t.Run("the latest metrics replace the earlier ones", func(t *testing.T) {

		c.set("bms", testMetrics(54), now.Add(time.Second))

		metrics, _ := c.get("bms", now.Add(2*time.Second), time.Minute)

		if len(metrics) != 1 || metrics[0].Value != float32(54) {
			t.Errorf("got %v", metrics)
		}
	})

	t.Run("stale metrics", func(t *testing.T) {

		if _, ok := c.get("bms", now.Add(time.Hour), time.Minute); ok {
			t.Error("got metrics that are older than the stale time")
		}
	})

	t.Run("cleared", func(t *testing.T) {

		c.clear("bms")

		if _, ok := c.get("bms", now, time.Minute); ok {
			t.Error("got metrics of a device that was cleared")
		}
	})
}

func TestCollectorRun(t *testing.T) {

	t.Run("keeps what the stream sends and stops with the context", func(t *testing.T) {

		c := newCollector()

		sent := make(chan struct{})

		device := fakeDevice{stream: func(ctx context.Context, emit func([]metric.Metric)) error {

			emit(testMetrics(53.5))

			close(sent)

			<-ctx.Done()

			return nil
		}}

		ctx, cancel := context.WithCancel(context.Background())

		stopped := make(chan struct{})

		go func() {
			c.run(ctx, namedDevice{name: "bms", device: device})
			close(stopped)
		}()

		<-sent

		if _, ok := c.get("bms", time.Now(), time.Minute); !ok {
			t.Error("the metrics that the stream sent are missing")
		}

		cancel()

		<-stopped
	})

	t.Run("starts a stream that failed again and forgets what it sent", func(t *testing.T) {

		c := newCollector()
		c.minBackoff = time.Millisecond
		c.maxBackoff = 2 * time.Millisecond

		starts := make(chan int, 10)

		var count int

		device := fakeDevice{stream: func(ctx context.Context, emit func([]metric.Metric)) error {

			count++
			starts <- count

			if count == 1 {
				emit(testMetrics(53.5))
				return errors.New("connection lost")
			}

			<-ctx.Done()

			return nil
		}}

		ctx, cancel := context.WithCancel(context.Background())

		stopped := make(chan struct{})

		go func() {
			c.run(ctx, namedDevice{name: "bms", device: device})
			close(stopped)
		}()

		if first, second := <-starts, <-starts; first != 1 || second != 2 {
			t.Errorf("got the starts %d and %d", first, second)
		}

		// The second stream sent nothing, the metrics of the first one are gone.
		if _, ok := c.get("bms", time.Now(), time.Minute); ok {
			t.Error("the metrics of the stream that failed are still there")
		}

		cancel()

		<-stopped
	})

	t.Run("a cancelled context is not followed by another start", func(t *testing.T) {

		c := newCollector()
		c.minBackoff = time.Millisecond

		var count int

		device := fakeDevice{stream: func(ctx context.Context, emit func([]metric.Metric)) error {
			count++
			return errors.New("stopped")
		}}

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		c.run(ctx, namedDevice{name: "bms", device: device})

		if count != 1 {
			t.Errorf("the stream was started %d times", count)
		}
	})

	t.Run("the wait doubles up to the maximum", func(t *testing.T) {

		c := newCollector()
		c.minBackoff = 2 * time.Millisecond
		c.maxBackoff = 8 * time.Millisecond

		var times []time.Time

		done := make(chan struct{})

		device := fakeDevice{stream: func(ctx context.Context, emit func([]metric.Metric)) error {

			times = append(times, time.Now())

			if len(times) == 5 {
				close(done)
				<-ctx.Done()
				return nil
			}

			return errors.New("failed")
		}}

		ctx, cancel := context.WithCancel(context.Background())

		stopped := make(chan struct{})

		go func() {
			c.run(ctx, namedDevice{name: "bms", device: device})
			close(stopped)
		}()

		<-done

		cancel()

		<-stopped

		// The waits are 2, 4, 8 and 8 ms at least, a timer never fires early.
		for i, minimum := range []time.Duration{2, 4, 8, 8} {

			if gap := times[i+1].Sub(times[i]); gap < minimum*time.Millisecond {
				t.Errorf("the wait before start %d was %v, want at least %v", i+2, gap, minimum*time.Millisecond)
			}
		}
	})
}
