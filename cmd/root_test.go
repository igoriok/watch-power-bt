package cmd

import (
	"bytes"
	"context"
	"fmt"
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

func TestLoadConfigLogLevel(t *testing.T) {

	// load writes the configuration and loads it with the value of --log-level, starting from a logger of level
	// info. loadConfig changes the logger of the commands and the default of slog, which are put back at the end.
	load := func(t *testing.T, flag, content string) error {
		t.Helper()

		oldPath, oldLevel, oldLogger, oldDefault := configPath, logLevel, logger, slog.Default()

		t.Cleanup(func() {
			configPath, logLevel, logger = oldPath, oldLevel, oldLogger
			slog.SetDefault(oldDefault)
		})

		path := filepath.Join(t.TempDir(), "config.yml")

		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		start, err := newLogger("info", io.Discard)

		if err != nil {
			t.Fatal(err)
		}

		configPath, logLevel, logger = path, flag, start

		_, err = loadConfig()

		return err
	}

	debugEnabled := func() bool {
		return logger.Enabled(context.Background(), slog.LevelDebug)
	}

	t.Run("the level of the configuration is used", func(t *testing.T) {

		if err := load(t, "", "log:\n  level: debug\ndevices: {}\n"); err != nil {
			t.Fatal(err)
		}

		if !debugEnabled() {
			t.Error("the debug level of the configuration was not used")
		}
	})

	t.Run("--log-level wins over the configuration", func(t *testing.T) {

		if err := load(t, "warn", "log:\n  level: debug\ndevices: {}\n"); err != nil {
			t.Fatal(err)
		}

		if debugEnabled() {
			t.Error("the configuration changed the level that --log-level set")
		}
	})

	t.Run("a configuration without a level keeps the logger", func(t *testing.T) {

		if err := load(t, "", "devices: {}\n"); err != nil {
			t.Fatal(err)
		}

		if debugEnabled() {
			t.Error("the level changed")
		}
	})

	t.Run("an unknown level in the configuration is refused", func(t *testing.T) {

		err := load(t, "", "log:\n  level: loud\ndevices: {}\n")

		if err == nil || !strings.Contains(err.Error(), "loud") || !strings.Contains(err.Error(), "log.level") {
			t.Errorf("got error %v, want one that names log.level and the level", err)
		}
	})
}

func TestLoadConfigLogFile(t *testing.T) {

	// load loads a configuration with log.file and restores the logger and the default of slog at the end. The log
	// file is closed before the directory that holds it is removed, which Windows needs.
	load := func(t *testing.T, dir, file, extra string) error {
		t.Helper()

		oldPath, oldLevel, oldLogger, oldDefault := configPath, logLevel, logger, slog.Default()

		t.Cleanup(func() {
			closeLogFile()
			configPath, logLevel, logger = oldPath, oldLevel, oldLogger
			slog.SetDefault(oldDefault)
		})

		path := filepath.Join(dir, "config.yml")

		content := fmt.Sprintf("log:\n  file: '%s'\n%sdevices: {}\n", file, extra)

		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}

		configPath, logLevel = path, ""

		_, err := loadConfig()

		return err
	}

	t.Run("the log is also written to the file, and appended", func(t *testing.T) {

		dir := t.TempDir()
		file := filepath.Join(dir, "watch.log")

		if err := os.WriteFile(file, []byte("older line\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		if err := load(t, dir, file, "  level: warn\n"); err != nil {
			t.Fatal(err)
		}

		logger.Info("below the level")
		logger.Warn("something happened", "device", "bms")

		data, err := os.ReadFile(file)

		if err != nil {
			t.Fatal(err)
		}

		got := string(data)

		if !strings.HasPrefix(got, "older line\n") || !strings.Contains(got, "level=WARN msg=\"something happened\" device=bms") {
			t.Errorf("got %q, want the old line followed by the warning", got)
		}

		if strings.Contains(got, "below the level") {
			t.Errorf("got %q, the level was not used", got)
		}
	})

	t.Run("the file is created", func(t *testing.T) {

		dir := t.TempDir()
		file := filepath.Join(dir, "new.log")

		if err := load(t, dir, file, ""); err != nil {
			t.Fatal(err)
		}

		logger.Info("hello")

		data, err := os.ReadFile(file)

		if err != nil || !strings.Contains(string(data), "msg=hello") {
			t.Errorf("got %q and error %v, want the message", data, err)
		}
	})

	t.Run("a file that cannot be opened is refused", func(t *testing.T) {

		dir := t.TempDir()

		// A directory cannot be opened for writing.
		err := load(t, dir, dir, "")

		if err == nil || !strings.Contains(err.Error(), "log.file") {
			t.Errorf("got error %v, want one that names log.file", err)
		}
	})

	t.Run("--log-file wins over the configuration", func(t *testing.T) {

		dir := t.TempDir()
		configured := filepath.Join(dir, "configured.log")
		flagged := filepath.Join(dir, "flagged.log")

		t.Cleanup(func() { logFilePath = "" })

		logFilePath = flagged

		// The level of the configuration replaces the logger, the file of the flag must stay.
		if err := load(t, dir, configured, "  level: info\n"); err != nil {
			t.Fatal(err)
		}

		logger.Info("hello")

		if data, err := os.ReadFile(flagged); err != nil || !strings.Contains(string(data), "msg=hello") {
			t.Errorf("got %q and error %v, want the message in the file of --log-file", data, err)
		}

		if _, err := os.Stat(configured); err == nil {
			t.Error("the file of the configuration was used")
		}
	})

	t.Run("--log-file that cannot be opened is refused", func(t *testing.T) {

		dir := t.TempDir()

		t.Cleanup(func() { logFilePath = "" })

		logFilePath = dir

		err := load(t, dir, filepath.Join(dir, "unused.log"), "")

		if err == nil || !strings.Contains(err.Error(), "--log-file") {
			t.Errorf("got error %v, want one that names --log-file", err)
		}
	})

	t.Run("setupLogging writes to the file of --log-file", func(t *testing.T) {

		dir := t.TempDir()
		file := filepath.Join(dir, "setup.log")

		oldLevel, oldLogger, oldDefault := logLevel, logger, slog.Default()

		t.Cleanup(func() {
			closeLogFile()
			logFilePath, logLevel, logger = "", oldLevel, oldLogger
			slog.SetDefault(oldDefault)
		})

		logFilePath, logLevel = file, ""

		if err := setupLogging(nil, nil); err != nil {
			t.Fatal(err)
		}

		logger.Warn("early")

		if data, err := os.ReadFile(file); err != nil || !strings.Contains(string(data), "msg=early") {
			t.Errorf("got %q and error %v, want the message", data, err)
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
