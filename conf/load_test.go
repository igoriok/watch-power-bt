package conf

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeConfig(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "config.yml")

	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestLoad(t *testing.T) {

	t.Run("reads the devices", func(t *testing.T) {

		root, err := Load(writeConfig(t, "devices:\n  inv:\n    type: inverter\n    mac: 00:11:22:33:44:55\n"))

		if err != nil {
			t.Fatal(err)
		}

		want := InverterBtConf{Mac: "00:11:22:33:44:55"}

		if got := root.Devices["inv"]; got != want {
			t.Errorf("got %+v, want %+v", got, want)
		}
	})

	t.Run("missing file", func(t *testing.T) {

		_, err := Load(filepath.Join(t.TempDir(), "missing.yml"))

		if !errors.Is(err, os.ErrNotExist) {
			t.Errorf("got error %v, want a missing file", err)
		}
	})

	t.Run("invalid device names the file", func(t *testing.T) {

		path := writeConfig(t, "devices:\n  a:\n    type: toaster\n")

		_, err := Load(path)

		if err == nil || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), `unknown type "toaster"`) {
			t.Errorf("got error %v", err)
		}
	})
}
