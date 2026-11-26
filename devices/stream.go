package devices

import (
	"context"
	"time"

	"watch-power-bt/metrics"
)

// Poll streams a device that cannot push its metrics: it calls read at once and then every interval
// and sends what it returned to emit. It returns nil when ctx is done and the error of a read that failed.
func Poll(ctx context.Context, read func() ([]metrics.Metric, error), interval time.Duration, emit func([]metrics.Metric)) error {

	timer := time.NewTimer(0)
	defer timer.Stop()

	for {
		select {
		case <-ctx.Done():
			return nil
		case <-timer.C:
		}

		// select picks at random when both are ready, a context that is done must not cause another read.
		if ctx.Err() != nil {
			return nil
		}

		metrics, err := read()

		// The read may have ended because of the context, which is not a failure.
		if ctx.Err() != nil {
			return nil
		}

		if err != nil {
			return err
		}

		emit(metrics)

		timer.Reset(interval)
	}
}
