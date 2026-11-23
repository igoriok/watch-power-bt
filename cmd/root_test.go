package cmd

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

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

func TestDefaultConfigPaths(t *testing.T) {

	paths := defaultConfigPaths()

	if paths[0] != "watch-power.yml" {
		t.Errorf("got %q first, want watch-power.yml in the current directory", paths[0])
	}

	if len(paths) != 2 || filepath.Base(paths[1]) != "watch-power.yml" || filepath.Base(filepath.Dir(paths[1])) != ".config" {
		t.Errorf("got %q, want ~/.config/watch-power.yml second", paths)
	}
}
