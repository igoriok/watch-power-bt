package devices

import (
	"context"
	"time"

	"watch-power-bt/metrics"
)

// closer is a device that holds on to something between its reads, like an open connection,
// which is released when its stream ends.
type closer interface {
	Close() error
}

// Stream reads the device every its interval and sends the metrics to emit, until ctx is done or a read
// fails. What the device keeps open between the reads is closed at the end. It returns nil when ctx is
// done, which is how a stream is stopped, and the error when the stream fails, in which case the caller
// starts it again.
func Stream(ctx context.Context, d Device, emit func([]metrics.Metric)) error {

	if c, ok := d.(closer); ok {
		defer c.Close()
	}

	err := Poll(ctx, d.Read, d.Interval(), emit)

	// A stream that ended because of the context is not a failure.
	if ctx.Err() != nil {
		return nil
	}

	return err
}

// Poll calls read at once and then every interval, counted from the start of the previous read, and sends
// what it returned to emit. A read that takes longer than the interval is followed by the next one at once.
// It returns when ctx is done or with the error of a read that failed.
func Poll(ctx context.Context, read func(context.Context) ([]metrics.Metric, error), interval time.Duration, emit func([]metrics.Metric)) error {

	timer := time.NewTimer(0)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}

		// select picks at random when both are ready, a context that is done must not cause another read.
		if err := ctx.Err(); err != nil {
			return err
		}

		started := time.Now()

		metrics, err := read(ctx)

		if err != nil {
			return err
		}

		emit(metrics)

		timer.Reset(max(0, interval-time.Since(started)))
	}
}
