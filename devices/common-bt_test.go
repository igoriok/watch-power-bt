package devices

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"
)

// discardLog is the logger of the tests that do not look at the log.
var discardLog = slog.New(slog.DiscardHandler)

// newTestLog creates a logger that writes the messages of every level to the buffer that it returns, without the
// time.
func newTestLog() (*slog.Logger, *bytes.Buffer) {

	var buf bytes.Buffer

	logger := slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{
		Level: slog.LevelDebug,
		ReplaceAttr: func(_ []string, a slog.Attr) slog.Attr {

			if a.Key == slog.TimeKey {
				return slog.Attr{}
			}

			return a
		},
	}))

	return logger, &buf
}

func TestLockSetup(t *testing.T) {

	unlock, err := lockSetup(context.Background())

	if err != nil {
		t.Fatal(err)
	}

	t.Run("a second setup waits and stops with its context", func(t *testing.T) {

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if _, err := lockSetup(ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("got error %v, want %v", err, context.Canceled)
		}
	})

	t.Run("it can be locked again after the unlock", func(t *testing.T) {

		unlock()

		unlock, err := lockSetup(context.Background())

		if err != nil {
			t.Fatal(err)
		}

		unlock()
	})
}

func TestBtSleep(t *testing.T) {

	t.Run("waits", func(t *testing.T) {
		if err := btSleep(context.Background(), time.Millisecond); err != nil {
			t.Error(err)
		}
	})

	t.Run("stops when the context is done", func(t *testing.T) {

		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		if err := btSleep(ctx, time.Hour); !errors.Is(err, context.Canceled) {
			t.Errorf("got error %v, want %v", err, context.Canceled)
		}
	})
}

// An address that is not one is refused before the Bluetooth stack is used, so this needs no adapter.
func TestBtConnectInvalidAddress(t *testing.T) {

	_, err := newBtClient(discardLog).connect(context.Background(), "not an address", time.Second, 1)

	if err == nil || !strings.Contains(err.Error(), "invalid address") {
		t.Errorf("got error %v, want one about the address", err)
	}
}

func TestBtNotifyTo(t *testing.T) {

	t.Run("sends a copy of the data", func(t *testing.T) {

		values := make(chan []byte, 1)

		notify := btNotifyTo(values, make(chan struct{}))

		data := []byte{0x55, 0xaa, 0xeb, 0x90}

		notify(data)

		// The stack may reuse its buffer.
		data[0] = 0

		if got := <-values; !bytes.Equal(got, []byte{0x55, 0xaa, 0xeb, 0x90}) {
			t.Errorf("got % x, want the data as it was notified", got)
		}
	})

	t.Run("stops waiting for room when done is closed", func(t *testing.T) {

		values := make(chan []byte) // nobody reads it
		done := make(chan struct{})

		close(done)

		returned := make(chan struct{})

		go func() {
			btNotifyTo(values, done)([]byte{1})
			close(returned)
		}()

		select {
		case <-returned:
		case <-time.After(5 * time.Second):
			t.Fatal("the notification callback is still waiting")
		}
	})
}
