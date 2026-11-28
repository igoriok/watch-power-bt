package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"watch-power-bt/conf"
	"watch-power-bt/devices"
	"watch-power-bt/metrics"
	"watch-power-bt/output"

	"github.com/spf13/cobra"
)

var printCmd = &cobra.Command{
	Use:   "print [device]",
	Short: "Print the values of the devices of the configuration",
	Long: `Read the device with the given name from the configuration file (-c) once, or every device
if no name is given, and print its values as "key: value" lines. The key of every value starts with
the name of its device, like "bms_battery_voltage".`,
	Args: cobra.MaximumNArgs(1),
	RunE: runPrint,
}

func init() {
	rootCmd.AddCommand(printCmd)
}

// findDevice creates the configured device with the given name. It logs to logger with the name as the attribute
// device.
func findDevice(configured conf.DevicesConf, name string, logger *slog.Logger) (devices.Device, error) {

	cfg, ok := configured[name]

	if !ok {
		return nil, fmt.Errorf("unknown device %q, the configuration has: %s", name, strings.Join(deviceNames(configured), ", "))
	}

	device, err := devices.New(cfg, logger.With("device", name))

	if err != nil {
		return nil, fmt.Errorf("device %q: %w", name, err)
	}

	return device, nil
}

func runPrint(cmd *cobra.Command, args []string) error {

	root, err := loadConfig()

	if err != nil {
		return err
	}

	names := deviceNames(root.Devices)

	if len(args) == 1 {
		names = args
	}

	// Create all the devices first, so that a mistake in the configuration is found before anything is read.
	devs := make([]namedDevice, 0, len(names))

	for _, name := range names {

		device, err := findDevice(root.Devices, name, logger)

		if err != nil {
			return err
		}

		devs = append(devs, namedDevice{name: name, device: device})
	}

	// Ctrl-C stops the read that is going on, like a discovery that does not find the device.
	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return printDevices(ctx, os.Stdout, devs)
}

// printDevices reads the devices one after another and prints their values. A device that cannot be
// read does not stop the others, its error is returned at the end. When ctx is done, it stops.
func printDevices(ctx context.Context, writer io.Writer, devs []namedDevice) error {

	var errs []error

	for _, d := range devs {

		if ctx.Err() != nil {
			errs = append(errs, ctx.Err())
			break
		}

		data, err := readOnce(ctx, d.device)

		if err != nil {
			errs = append(errs, fmt.Errorf("read %q: %w", d.name, err))
			continue
		}

		err = output.NewRawOutput(writer).Write(prefixNames(d.name, data))

		if err != nil {
			return err
		}
	}

	return errors.Join(errs...)
}

// readOnce reads the device and releases what it keeps open between reads, like the connection of a
// Solarman data logger with keep_open.
func readOnce(ctx context.Context, device devices.Device) ([]metrics.Metric, error) {

	if c, ok := device.(interface{ Close() error }); ok {
		defer c.Close()
	}

	return device.Read(ctx)
}

// prefixNames returns the metrics with the name of the device in front of every name.
func prefixNames(device string, list []metrics.Metric) []metrics.Metric {

	prefixed := make([]metrics.Metric, len(list))

	for i, m := range list {
		m.Name = device + "_" + m.Name
		prefixed[i] = m
	}

	return prefixed
}
