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
	configPath  string
	logLevel    string
	logFilePath string

	// logger is the logger that the commands pass to what they create. It is set by setupLogging before a
	// command runs.
	logger = slog.Default()

	// logFile is the file that the log is also written to, when the configuration has log.file.
	logFile *os.File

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
	rootCmd.PersistentFlags().StringVar(&logFilePath, "log-file", "",
		"File that the log is also written to, besides stderr. It is appended to and never rotated (default: log.file of the configuration)")
}

func Execute() error {
	return rootCmd.Execute()
}

// setupLogging makes the logger that writes to stderr, with the level of --log-level, or info when it is not given.
// It also writes to the file of --log-file, when that is given, so that the errors of reading the configuration are
// logged to it too. The log level and the log file of the configuration are used by loadConfig, once it has read
// the file.
func setupLogging(_ *cobra.Command, _ []string) error {

	level := cmp.Or(logLevel, defaultLogLevel)

	if logFilePath == "" {
		return useLogLevel(level)
	}

	if err := useLogFile(level, logFilePath); err != nil {
		return fmt.Errorf("--log-file: %w", err)
	}

	return nil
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

	// --log-file wins over the configuration, it is empty when it was not given. The logger is made again even when
	// it has the file already, because the level of the configuration may have replaced it.
	file := cmp.Or(logFilePath, root.Log.File)

	if file != "" {

		if err := useLogFile(cmp.Or(logLevel, root.Log.Level, defaultLogLevel), file); err != nil {

			if logFilePath != "" {
				return conf.RootConf{}, fmt.Errorf("--log-file: %w", err)
			}

			return conf.RootConf{}, fmt.Errorf("log.file in %s: %w", path, err)
		}
	}

	return root, nil
}

// useLogFile makes the logger that writes the messages of the level and above to stderr and also appends them to
// the file, which is created when it does not exist. The file stays open until the process ends, so that the error
// that main logs when a command fails is written to it too.
func useLogFile(level, path string) error {

	file, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)

	if err != nil {
		return err
	}

	created, err := newLogger(level, io.MultiWriter(os.Stderr, file))

	if err != nil {
		_ = file.Close()
		return err
	}

	closeLogFile()

	logFile = file
	logger = created

	slog.SetDefault(created)

	return nil
}

// closeLogFile closes the log file, if there is one, before another is opened and at the end of a test. The logger
// that wrote to it must not be used afterwards.
func closeLogFile() {

	if logFile != nil {
		_ = logFile.Close()
		logFile = nil
	}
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
