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
