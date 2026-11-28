package cmd

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
	"watch-power-bt/conf"
	"watch-power-bt/devices"
	"watch-power-bt/metrics"
	"watch-power-bt/output"

	"github.com/spf13/cobra"
)

var (
	promListen     string
	promStaleAfter time.Duration

	promCmd = &cobra.Command{
		Use:   "prom",
		Short: "Serve the devices of the configuration to Prometheus",
		Long: `Serve the values of every device of the configuration file (-c) on /metrics.
The devices stream their values in the background and a scrape returns the latest ones at once.
The name of every metric starts with the type of its device, like jk_bms_bt_battery_voltage, and the
label "device" is the name of the device. <type>_up is 1 while the device sends values and 0 when it
has not sent any for --stale-after.`,
		Args: cobra.NoArgs,
		RunE: runProm,
	}
)

func init() {
	promCmd.Flags().StringVar(&promListen, "listen", ":9100", "Address to serve the metrics on")
	promCmd.Flags().DurationVar(&promStaleAfter, "stale-after", time.Minute, "Report a device as not up when it sent no values for this long")

	rootCmd.AddCommand(promCmd)
}

// namedDevice is a device of the configuration with its name and its type, like "jk-bms-bt".
type namedDevice struct {
	name   string
	kind   string
	device devices.Device
}

func runProm(cmd *cobra.Command, args []string) error {

	root, err := loadConfig()

	if err != nil {
		return err
	}

	devs, err := newPromDevices(root.Devices, logger)

	if err != nil {
		return err
	}

	if promStaleAfter <= 0 {
		return fmt.Errorf("--stale-after must be positive, got %v", promStaleAfter)
	}

	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Every device streams into the collector, the scrapes only read what it has.
	values := metrics.NewCollector(logger)

	var streams sync.WaitGroup

	for _, d := range devs {

		streams.Add(1)

		go func() {
			defer streams.Done()
			values.Run(ctx, d.name, func(ctx context.Context, emit func([]metrics.Metric)) error {
				return devices.Stream(ctx, d.device, emit)
			})
		}()
	}

	server := &http.Server{
		Addr:              promListen,
		Handler:           promHandler(devs, values, promStaleAfter),
		ReadHeaderTimeout: 10 * time.Second,
	}

	served := make(chan error, 1)

	go func() {
		served <- server.ListenAndServe()
	}()

	logger.Info("Serving the metrics","devices", len(devs), "address", promListen)

	var result error

	select {

	case result = <-served:

	case <-ctx.Done():

		shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()

		result = server.Shutdown(shutdown)
	}

	// The streams stop with the context, which disconnects the devices.
	stop()

	stopped := make(chan struct{})

	go func() {
		streams.Wait()
		close(stopped)
	}()

	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		logger.Warn("The streams did not stop in time")
	}

	return result
}

// newPromDevices creates the devices of the configuration, sorted by name. Every device logs to logger with its
// name as the attribute device.
func newPromDevices(configured conf.DevicesConf, logger *slog.Logger) ([]namedDevice, error) {

	if len(configured) == 0 {
		return nil, fmt.Errorf("the configuration has no devices")
	}

	devs := make([]namedDevice, 0, len(configured))

	for _, name := range deviceNames(configured) {

		device, err := devices.New(configured[name], logger.With("device", name))

		if err != nil {
			return nil, fmt.Errorf("device %q: %w", name, err)
		}

		devs = append(devs, namedDevice{name: name, kind: configured[name].DeviceType(), device: device})
	}

	return devs, nil
}

// promHandler serves the latest metrics of the devices on /metrics, with the device type as the prefix of
// the metrics and the device name as the label "device". It does not wait for a device. A device that
// sent nothing yet, or nothing for staleAfter, is reported as not up and does not affect the others.
func promHandler(devs []namedDevice, values *metrics.Collector, staleAfter time.Duration) http.Handler {

	mux := http.NewServeMux()

	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {

		var body bytes.Buffer

		out := output.NewPrometheusOutput(&body)

		now := time.Now()

		for _, d := range devs {

			metrics, ok := values.Get(d.name, now, staleAfter)

			if !ok {
				out.AddDown(d.kind, d.name)
				continue
			}

			out.Add(d.kind, d.name, metrics)
		}

		if err := out.Flush(); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")

		_, _ = w.Write(body.Bytes())
	})

	return mux
}
