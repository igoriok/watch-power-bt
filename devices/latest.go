package devices

import (
	"context"
	"errors"
	"sync"

	"watch-power-bt/metrics"
)

// latest turns a device that pushes its metrics into one that is read: the first Read subscribes in the
// background and every Read returns the metrics that arrived last. When the subscription fails, what it sent
// is forgotten, the next Read returns the error and the Read after it subscribes again. Close ends it.
type latest struct {
	// subscribe sends the metrics to emit as they arrive, until ctx is done or it fails.
	subscribe func(ctx context.Context, emit func([]metrics.Metric)) error

	mu sync.Mutex

	// cancel stops the subscription, done is closed when it has returned. Both are nil when none is running.
	cancel context.CancelFunc
	done   chan struct{}

	// metrics are the latest ones, nil until the first arrive. err is why the subscription ended, for the next Read.
	metrics []metrics.Metric
	err     error

	// updated is closed and replaced every time metrics or err change, which wakes the Reads that wait.
	updated chan struct{}
}

// newLatest creates the reader of the subscription, which starts with the first Read.
func newLatest(subscribe func(ctx context.Context, emit func([]metrics.Metric)) error) *latest {
	return &latest{subscribe: subscribe, updated: make(chan struct{})}
}

// Read returns the latest metrics of the subscription. It subscribes when it is not subscribed and waits for
// the first metrics, until ctx is done, which leaves the subscription running.
func (l *latest) Read(ctx context.Context) ([]metrics.Metric, error) {

	l.mu.Lock()

	for {
		if l.metrics != nil {
			metrics := l.metrics
			l.mu.Unlock()

			return metrics, nil
		}

		if l.err != nil {
			err := l.err
			l.err = nil
			l.mu.Unlock()

			return nil, err
		}

		if l.cancel == nil {
			l.start()
		}

		updated := l.updated

		l.mu.Unlock()

		select {
		case <-updated:
		case <-ctx.Done():
			return nil, ctx.Err()
		}

		l.mu.Lock()
	}
}

// Close ends the subscription, waits until it has returned and forgets what it sent. Reading again subscribes again.
func (l *latest) Close() error {

	l.mu.Lock()
	cancel, done := l.cancel, l.done
	l.mu.Unlock()

	if cancel != nil {
		cancel()
		<-done
	}

	l.mu.Lock()
	defer l.mu.Unlock()

	l.metrics, l.err = nil, nil
	l.broadcast()

	return nil
}

// start runs the subscription in the background. It does not end with the context of a Read, only with
// Close or when it fails. l.mu is held.
func (l *latest) start() {

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})

	l.cancel, l.done = cancel, done

	go func() {
		defer close(done)
		defer cancel()

		err := l.subscribe(ctx, func(metrics []metrics.Metric) {

			l.mu.Lock()
			defer l.mu.Unlock()

			if ctx.Err() == nil {
				l.metrics = metrics
				l.broadcast()
			}
		})

		l.mu.Lock()
		defer l.mu.Unlock()

		l.cancel, l.done, l.metrics = nil, nil, nil

		// A subscription that Close stopped did not fail.
		if ctx.Err() == nil {

			if err == nil {
				err = errors.New("the subscription ended")
			}

			l.err = err
		}

		l.broadcast()
	}()
}

// broadcast wakes the Reads that wait. l.mu is held.
func (l *latest) broadcast() {
	close(l.updated)
	l.updated = make(chan struct{})
}
