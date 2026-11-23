package output

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"watch-power-bt/metric"
)

type rawOutput struct {
	writer io.Writer
}

// NewRawOutput writes every metric as a "name: value" line, sorted by name. The value is written
// with the format of the metric.
func NewRawOutput(writer io.Writer) Output {
	return &rawOutput{
		writer: writer,
	}
}

func (raw *rawOutput) Write(metrics []metric.Metric) error {

	sorted := slices.Clone(metrics)

	slices.SortStableFunc(sorted, func(a, b metric.Metric) int {
		return strings.Compare(a.Name, b.Name)
	})

	for _, m := range sorted {

		_, err := fmt.Fprintf(raw.writer, "%s: %s\n", m.Name, m)

		if err != nil {
			return err
		}
	}

	return nil
}
