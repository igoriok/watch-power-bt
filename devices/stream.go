package devices

import (
	"context"
	"time"

	"watch-power-bt/metrics"
)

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
