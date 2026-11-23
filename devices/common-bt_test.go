package devices

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"testing"
	"time"
)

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

	_, err := btConnect(context.Background(), "not an address", time.Second, 1)

	if err == nil || !strings.Contains(err.Error(), "invalid address") {
		t.Errorf("got error %v, want one about the address", err)
	}
}

func TestBtNotifyTo(t *testing.T) {

	// log the notifications to a buffer and put the logger back afterwards
	var buf bytes.Buffer

	original := btLog
	btLog = log.New(&buf, "bt: ", 0)

	t.Cleanup(func() { btLog = original })

	t.Run("logs the size of the notification and sends a copy of its data", func(t *testing.T) {

		buf.Reset()

		values := make(chan []byte, 1)

		notify := btNotifyTo(values, make(chan struct{}))

		data := []byte{0x55, 0xaa, 0xeb, 0x90}

		notify(data)

		// The stack may reuse its buffer.
		data[0] = 0

		if got := <-values; !bytes.Equal(got, []byte{0x55, 0xaa, 0xeb, 0x90}) {
			t.Errorf("got % x, want the data as it was notified", got)
		}

		// Only the size, never the data.
		if got, want := buf.String(), "bt: Notification: 4 bytes\n"; got != want {
			t.Errorf("got %q, want %q", got, want)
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

func TestBtLog(t *testing.T) {

	var buf bytes.Buffer

	logger := log.New(&buf, btLog.Prefix(), btLog.Flags())

	logger.Print("Connecting...")

	if got := buf.String(); !strings.HasSuffix(got, " bt: Connecting...\n") {
		t.Errorf("got %q, want the message after the prefix \"bt: \"", got)
	}
}
