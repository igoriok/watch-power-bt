package devices

import (
	"context"
	"errors"
	"testing"
	"time"

	"watch-power-bt/metric"
)

// readerDevice is a device whose reads are the given function.
type readerDevice struct {
	read func() ([]metric.Metric, error)
}

func (r readerDevice) Read() ([]metric.Metric, error) { return r.read() }

func (r readerDevice) Stream(context.Context, func([]metric.Metric)) error { return nil }

func TestPoll(t *testing.T) {

	t.Run("reads at once and then every interval until the context is done", func(t *testing.T) {

		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()

		reads := 0

		device := readerDevice{read: func() ([]metric.Metric, error) {
			reads++
			return []metric.Metric{{Def: metric.NewCounter("reads", "Number of reads", "%d"), Value: reads}}, nil
		}}

		var emitted []interface{}

		err := Poll(ctx, device, time.Millisecond, func(metrics []metric.Metric) {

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

		device := readerDevice{read: func() ([]metric.Metric, error) { return nil, failed }}

		err := Poll(context.Background(), device, time.Millisecond, func([]metric.Metric) {
			t.Error("nothing was read, nothing must be sent")
		})

		if !errors.Is(err, failed) {
			t.Errorf("got error %v, want %v", err, failed)
		}
	})

	t.Run("a context that is done before the first read reads nothing", func(t *testing.T) {

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		device := readerDevice{read: func() ([]metric.Metric, error) {
			t.Error("the device must not be read")
			return nil, nil
		}}

		if err := Poll(ctx, device, time.Millisecond, func([]metric.Metric) {}); err != nil {
			t.Error(err)
		}
	})

	t.Run("a read that fails because the context is done is not an error", func(t *testing.T) {

		ctx, cancel := context.WithCancel(context.Background())

		device := readerDevice{read: func() ([]metric.Metric, error) {
			cancel()
			return nil, context.Canceled
		}}

		if err := Poll(ctx, device, time.Millisecond, func([]metric.Metric) {
			t.Error("nothing must be sent")
		}); err != nil {
			t.Error(err)
		}
	})
}
