package devices

import (
	"context"
	"errors"
	"testing"
	"time"

	"watch-power-bt/metrics"
)

func TestPoll(t *testing.T) {

	t.Run("reads at once and then every interval until the context is done", func(t *testing.T) {

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		reads := 0

		read := func() ([]metrics.Metric, error) {
			reads++
			return []metrics.Metric{{Def: metrics.NewCounter("reads", "Number of reads", "%d"), Value: reads}}, nil
		}

		var emitted []interface{}

		err := Poll(ctx, read, time.Millisecond, func(metrics []metrics.Metric) {

			emitted = append(emitted, metrics[0].Value)

			if len(emitted) == 3 {
				cancel()
			}
		})

		if err != nil {
			t.Fatal(err)
		}

		if len(emitted) != 3 || emitted[0] != 1 || emitted[1] != 2 || emitted[2] != 3 {
			t.Errorf("got %v", emitted)
		}
	})

	t.Run("a read that fails ends the stream with its error", func(t *testing.T) {

		failed := errors.New("not found")

		read := func() ([]metrics.Metric, error) { return nil, failed }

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

		read := func() ([]metrics.Metric, error) {
			t.Error("the device must not be read")
			return nil, nil
		}

		if err := Poll(ctx, read, time.Millisecond, func([]metrics.Metric) {}); err != nil {
			t.Error(err)
		}
	})

	t.Run("a read that fails because the context is done is not an error", func(t *testing.T) {

		ctx, cancel := context.WithCancel(context.Background())

		read := func() ([]metrics.Metric, error) {
			cancel()
			return nil, context.Canceled
		}

		if err := Poll(ctx, read, time.Millisecond, func([]metrics.Metric) {
			t.Error("nothing must be sent")
		}); err != nil {
			t.Error(err)
		}
	})
}
