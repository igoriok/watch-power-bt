package devices

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"watch-power-bt/metrics"
)

// fakeSubscription sends the records that are pushed and ends with the error that is sent to fail.
type fakeSubscription struct {
	records chan []metrics.Metric
	emitted chan struct{}
	fail    chan error

	// calls is how many times it subscribed, stopped how many times it ended because its context was done.
	calls   atomic.Int32
	stopped atomic.Int32
}

func newFakeSubscription() *fakeSubscription {
	return &fakeSubscription{
		records: make(chan []metrics.Metric),
		emitted: make(chan struct{}),
		fail:    make(chan error),
	}
}

func (f *fakeSubscription) subscribe(ctx context.Context, emit func([]metrics.Metric)) error {

	f.calls.Add(1)

	for {
		select {
		case m := <-f.records:
			emit(m)
			f.emitted <- struct{}{}
		case err := <-f.fail:
			return err
		case <-ctx.Done():
			f.stopped.Add(1)
			return ctx.Err()
		}
	}
}

// push sends the record and waits until it has been passed on.
func (f *fakeSubscription) push(m []metrics.Metric) {
	f.records <- m
	<-f.emitted
}

// readValue reads and returns the value of the record.
func readValue(t *testing.T, l *latest) interface{} {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	m, err := l.Read(ctx)

	if err != nil {
		t.Fatal(err)
	}

	return m[0].Value
}

// readUntilError reads until the subscription that was told to fail has, and returns its error.
func readUntilError(t *testing.T, l *latest) error {
	t.Helper()

	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {

		if _, err := l.Read(context.Background()); err != nil {
			return err
		}
	}

	t.Fatal("the read did not fail")

	return nil
}

func TestLatest(t *testing.T) {

	t.Run("the first read waits for the first record, the reads after it get the newest at once", func(t *testing.T) {

		f := newFakeSubscription()
		l := newLatest(f.subscribe)
		defer l.Close()

		go f.push(counted(1))

		if got := readValue(t, l); got != 1 {
			t.Errorf("got %v, want 1", got)
		}

		f.push(counted(2))

		for range 3 {
			if got := readValue(t, l); got != 2 {
				t.Errorf("got %v, want 2", got)
			}
		}

		if got := f.calls.Load(); got != 1 {
			t.Errorf("subscribed %d times, want once", got)
		}
	})

	t.Run("a read that gives up waiting leaves the subscription running", func(t *testing.T) {

		f := newFakeSubscription()
		l := newLatest(f.subscribe)
		defer l.Close()

		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()

		if _, err := l.Read(ctx); !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("got error %v, want %v", err, context.DeadlineExceeded)
		}

		go f.push(counted(1))

		if got := readValue(t, l); got != 1 {
			t.Errorf("got %v, want 1", got)
		}

		if got, stopped := f.calls.Load(), f.stopped.Load(); got != 1 || stopped != 0 {
			t.Errorf("subscribed %d times and stopped %d times, want one subscription that runs", got, stopped)
		}
	})

	t.Run("a failure is returned once and the next read subscribes again", func(t *testing.T) {

		f := newFakeSubscription()
		l := newLatest(f.subscribe)
		defer l.Close()

		go f.push(counted(1))

		readValue(t, l)

		failed := errors.New("connection lost")

		f.fail <- failed

		if err := readUntilError(t, l); !errors.Is(err, failed) {
			t.Errorf("got error %v, want %v", err, failed)
		}

		// What the failed subscription sent is not returned again.
		go f.push(counted(2))

		if got := readValue(t, l); got != 2 {
			t.Errorf("got %v, want 2", got)
		}

		if got := f.calls.Load(); got != 2 {
			t.Errorf("subscribed %d times, want twice", got)
		}
	})

	t.Run("a subscription that ends without an error is a failure", func(t *testing.T) {

		f := newFakeSubscription()
		l := newLatest(f.subscribe)
		defer l.Close()

		go f.push(counted(1))

		readValue(t, l)

		f.fail <- nil

		if err := readUntilError(t, l); !strings.Contains(err.Error(), "ended") {
			t.Errorf("got error %v", err)
		}
	})

	t.Run("close stops the subscription and a read after it subscribes again", func(t *testing.T) {

		f := newFakeSubscription()
		l := newLatest(f.subscribe)

		go f.push(counted(1))

		readValue(t, l)

		if err := l.Close(); err != nil {
			t.Fatal(err)
		}

		if got := f.stopped.Load(); got != 1 {
			t.Errorf("the subscription stopped %d times, want once when it is closed", got)
		}

		go f.push(counted(2))

		if got := readValue(t, l); got != 2 {
			t.Errorf("got %v, want 2 and not what was sent before the close", got)
		}

		if got := f.calls.Load(); got != 2 {
			t.Errorf("subscribed %d times, want twice", got)
		}

		_ = l.Close()
	})

	t.Run("close without a subscription does nothing", func(t *testing.T) {

		f := newFakeSubscription()

		if err := newLatest(f.subscribe).Close(); err != nil || f.calls.Load() != 0 {
			t.Errorf("got %v after %d subscriptions", err, f.calls.Load())
		}
	})
}
