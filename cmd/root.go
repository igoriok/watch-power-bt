package cmd

import (
	"cmp"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"watch-power-bt/conf"

	"github.com/spf13/cobra"
)

var (
	configPath string
	logLevel   string

	// logger is the logger that the commands pass to what they create. It is set by setupLogging before a
	// command runs.
	logger = slog.Default()

	rootCmd = &cobra.Command{
		Use:               "watch-power-bt",
		Short:             "Read power devices over Bluetooth",
		PersistentPreRunE: setupLogging,
	}
)

// configFileName is the name of the configuration file that is looked for when -c is not given.
const configFileName = "watch-power.yml"

// defaultLogLevel is the log level when neither --log-level nor the configuration say one.
const defaultLogLevel = "info"

func init() {
	rootCmd.PersistentFlags().StringVarP(&configPath, "config", "c", "",
		fmt.Sprintf("Path of the YAML configuration file (default: ./%s, then ~/.config/%s)", configFileName, configFileName))
	rootCmd.PersistentFlags().StringVar(&logLevel, "log-level", "",
		fmt.Sprintf("Log level: debug, info, warn or error. Debug also logs what the devices are doing (default: log.level of the configuration, then %s)", defaultLogLevel))
}

func Execute() error {
	return rootCmd.Execute()
}

// setupLogging makes the logger that writes to stderr, with the level of --log-level, or info when it is not given.
// The log level of the configuration is used by loadConfig, once it has read the file.
func setupLogging(_ *cobra.Command, _ []string) error {
	return useLogLevel(cmp.Or(logLevel, defaultLogLevel))
}

// useLogLevel makes the logger that writes to stderr with the level, which the commands pass to what they create.
// It is also the default of slog, for the error that main logs when a command fails.
func useLogLevel(level string) error {

	created, err := newLogger(level, os.Stderr)

	if err != nil {
		return err
	}

	logger = created

	slog.SetDefault(created)

	return nil
}

// newLogger creates the text logger that writes the messages of the level and above to w.
func newLogger(level string, w io.Writer) (*slog.Logger, error) {

	var parsed slog.Level

	if err := parsed.UnmarshalText([]byte(level)); err != nil {
		return nil, fmt.Errorf("invalid log level %q, use debug, info, warn or error", level)
	}

	return slog.New(slog.NewTextHandler(w, &slog.HandlerOptions{Level: parsed})), nil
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

	root, err := conf.Load(path)

	if err != nil {
		return conf.RootConf{}, err
	}

	// --log-level wins over the configuration, it is empty when it was not given.
	if logLevel == "" && root.Log.Level != "" {

		if err := useLogLevel(root.Log.Level); err != nil {
			return conf.RootConf{}, fmt.Errorf("log.level in %s: %w", path, err)
		}
	}

	return root, nil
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
