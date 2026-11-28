package cmd

import (
	"bytes"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// discardLog is the logger of the tests that do not look at the log.
var discardLog = slog.New(slog.DiscardHandler)

func TestFindConfig(t *testing.T) {

	dir := t.TempDir()

	first := filepath.Join(dir, "first.yml")
	second := filepath.Join(dir, "second.yml")

	create := func(path string) {
		t.Helper()

		if err := os.WriteFile(path, []byte("devices: {}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("the first one that exists", func(t *testing.T) {

		create(second)

		got, err := findConfig([]string{first, second})

		if err != nil || got != second {
			t.Errorf("got %q, %v, want %q", got, err, second)
		}

		create(first)

		got, err = findConfig([]string{first, second})

		if err != nil || got != first {
			t.Errorf("got %q, %v, want %q", got, err, first)
		}
	})

	t.Run("a directory is not a configuration", func(t *testing.T) {

		_, err := findConfig([]string{dir})

		if err == nil {
			t.Error("expected an error")
		}
	})

	t.Run("none exists", func(t *testing.T) {

		missing := filepath.Join(dir, "missing.yml")

		_, err := findConfig([]string{missing})

		if err == nil || !strings.Contains(err.Error(), missing) {
			t.Errorf("got error %v, want one that lists the paths", err)
		}
	})
}

func TestNewLogger(t *testing.T) {

	t.Run("the level hides what is below it", func(t *testing.T) {

		var buf bytes.Buffer

		logger, err := newLogger("info", &buf)

		if err != nil {
			t.Fatal(err)
		}

		logger.Debug("hidden")
		logger.Info("shown")
		logger.Warn("also shown")

		got := buf.String()

		if strings.Contains(got, "hidden") || !strings.Contains(got, "msg=shown") || !strings.Contains(got, "msg=\"also shown\"") {
			t.Errorf("got %q", got)
		}
	})

	t.Run("debug shows everything, in any case", func(t *testing.T) {

		var buf bytes.Buffer

		logger, err := newLogger("DEBUG", &buf)

		if err != nil {
			t.Fatal(err)
		}

		logger.Debug("detail", "address", "AA:BB")

		if got := buf.String(); !strings.Contains(got, "level=DEBUG msg=detail address=AA:BB") {
			t.Errorf("got %q", got)
		}
	})

	t.Run("an unknown level is refused", func(t *testing.T) {

		_, err := newLogger("loud", io.Discard)

		if err == nil || !strings.Contains(err.Error(), "loud") {
			t.Errorf("got error %v, want one that names the level", err)
		}
	})
}

func TestDefaultConfigPaths(t *testing.T) {

	paths := defaultConfigPaths()

	if paths[0] != "watch-power.yml" {
		t.Errorf("got %q first, want watch-power.yml in the current directory", paths[0])
	}

	if len(paths) != 2 || filepath.Base(paths[1]) != "watch-power.yml" || filepath.Base(filepath.Dir(paths[1])) != ".config" {
		t.Errorf("got %q, want ~/.config/watch-power.yml second", paths)
	}
}
