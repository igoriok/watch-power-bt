package devices

import (
	"context"
	"errors"
	"testing"
	"time"

	"watch-power-bt/metrics"
)

// counted is a metric with the value n.
func counted(n int) []metrics.Metric {
	return []metrics.Metric{{Def: metrics.NewCounter("n", "A number", "%d"), Value: n}}
}

func TestPoll(t *testing.T) {

	t.Run("reads at once and then every interval until the context is done", func(t *testing.T) {

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		reads := 0

		read := func(context.Context) ([]metrics.Metric, error) {
			reads++
			return counted(reads), nil
		}

		var emitted []interface{}

		err := Poll(ctx, read, time.Millisecond, func(metrics []metrics.Metric) {

			emitted = append(emitted, metrics[0].Value)

			if len(emitted) == 3 {
				cancel()
			}
		})

		if !errors.Is(err, context.Canceled) {
			t.Fatalf("got error %v, want %v", err, context.Canceled)
		}

		if len(emitted) != 3 || emitted[0] != 1 || emitted[1] != 2 || emitted[2] != 3 {
			t.Errorf("got %v", emitted)
		}
	})

	t.Run("the interval counts from the start of the read", func(t *testing.T) {

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		var starts []time.Time

		read := func(context.Context) ([]metrics.Metric, error) {
			starts = append(starts, time.Now())
			time.Sleep(30 * time.Millisecond)
			return nil, nil
		}

		_ = Poll(ctx, read, 50*time.Millisecond, func([]metrics.Metric) {
			if len(starts) == 3 {
				cancel()
			}
		})

		// A read of 30 ms and an interval of 50 ms start the reads 50 ms apart, not 80 ms.
		for i := 1; i < len(starts); i++ {
			if gap := starts[i].Sub(starts[i-1]); gap > 75*time.Millisecond {
				t.Errorf("read %d started %v after the one before", i, gap)
			}
		}
	})

	t.Run("a read that fails ends the stream with its error", func(t *testing.T) {

		failed := errors.New("not found")

		read := func(context.Context) ([]metrics.Metric, error) { return nil, failed }

		err := Poll(context.Background(), read, time.Millisecond, func([]metrics.Metric) {
			t.Error("nothing was read, nothing must be sent")
		})

		if !errors.Is(err, failed) {
			t.Errorf("got error %v, want %v", err, failed)
		}
	})

	t.Run("a context that is done before the first read reads nothing", func(t *testing.T) {

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		read := func(context.Context) ([]metrics.Metric, error) {
			t.Error("the device must not be read")
			return nil, nil
		}

		_ = Poll(ctx, read, time.Millisecond, func([]metrics.Metric) {})
	})
}

// polledDevice is a device that is polled, it counts its reads.
type polledDevice struct {
	reads  int
	err    error
	closed bool
}

func (p *polledDevice) Read(context.Context) ([]metrics.Metric, error) {
	p.reads++
	return counted(p.reads), p.err
}

func (p *polledDevice) Interval() time.Duration { return time.Millisecond }

func (p *polledDevice) Close() error {
	p.closed = true
	return nil
}

func TestStream(t *testing.T) {

	t.Run("polls a device that does not push and closes it at the end", func(t *testing.T) {

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		device := &polledDevice{}

		n := 0

		err := Stream(ctx, device, func([]metrics.Metric) {
			if n++; n == 3 {
				cancel()
			}
		})

		if err != nil {
			t.Errorf("got error %v, a stopped stream has none", err)
		}

		if device.reads != 3 {
			t.Errorf("got %d reads", device.reads)
		}

		if !device.closed {
			t.Error("the device was not closed")
		}
	})

	t.Run("a read that fails ends the stream with its error and closes the device", func(t *testing.T) {

		failed := errors.New("connection lost")

		device := &polledDevice{err: failed}

		if err := Stream(context.Background(), device, func([]metrics.Metric) {}); !errors.Is(err, failed) {
			t.Errorf("got error %v, want %v", err, failed)
		}

		if !device.closed {
			t.Error("the device was not closed")
		}
	})

	t.Run("a stream that fails because the context is done has no error", func(t *testing.T) {

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if err := Stream(ctx, &polledDevice{err: context.Canceled}, func([]metrics.Metric) {}); err != nil {
			t.Errorf("got error %v", err)
		}
	})
}
