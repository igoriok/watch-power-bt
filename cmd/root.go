package cmd

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"watch-power-bt/conf"

	"github.com/spf13/cobra"
)

var (
	configPath string

	rootCmd = &cobra.Command{
		Use:   "watch-power-bt",
		Short: "Read power devices over Bluetooth",
	}
)

// configFileName is the name of the configuration file that is looked for when -c is not given.
const configFileName = "watch-power.yml"

func init() {
	rootCmd.PersistentFlags().StringVarP(&configPath, "config", "c", "",
		fmt.Sprintf("Path of the YAML configuration file (default: ./%s, then ~/.config/%s)", configFileName, configFileName))
}

func Execute() error {
	return rootCmd.Execute()
}

// loadConfig reads the configuration file given with -c. Without it, it reads the first file that exists
// of watch-power.yml in the current directory and ~/.config/watch-power.yml.
func loadConfig() (conf.RootConf, error) {

	path := configPath

	if path == "" {

		var err error

		path, err = findConfig(defaultConfigPaths())

		if err != nil {
			return conf.RootConf{}, err
		}
	}

	return conf.Load(path)
}

// defaultConfigPaths returns where the configuration file is looked for, in order.
func defaultConfigPaths() []string {

	paths := []string{configFileName}

	home, err := os.UserHomeDir()

	if err == nil {
		paths = append(paths, filepath.Join(home, ".config", configFileName))
	}

	return paths
}

// findConfig returns the first of the paths that is a file.
func findConfig(paths []string) (string, error) {

	for _, path := range paths {

		info, err := os.Stat(path)

		if err == nil && !info.IsDir() {
			return path, nil
		}
	}

	return "", fmt.Errorf("no configuration file found, use -c or create one of: %s", strings.Join(paths, ", "))
}

// deviceNames returns the names of the configured devices, sorted.
func deviceNames(configured conf.DevicesConf) []string {

	names := make([]string, 0, len(configured))

	for name := range configured {
		names = append(names, name)
	}

	sort.Strings(names)

	return names
}
