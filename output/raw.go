package output

import (
	"fmt"
	"io"
	"slices"
	"strings"

	"watch-power-bt/metrics"
)

type rawOutput struct {
	writer io.Writer
}

// NewRawOutput writes every metric as a "name: value" line, sorted by name. A metric with labels has them
// after the name, like cell_voltage{cell="01"}. The value is written with the format of the metric.
func NewRawOutput(writer io.Writer) Output {
	return &rawOutput{
		writer: writer,
	}
}

func (raw *rawOutput) Write(list []metrics.Metric) error {

	sorted := slices.Clone(list)

	slices.SortStableFunc(sorted, func(a, b metrics.Metric) int {
		return strings.Compare(a.Key(), b.Key())
	})

	for _, m := range sorted {

		_, err := fmt.Fprintf(raw.writer, "%s: %s\n", m.Key(), m)

		if err != nil {
			return err
		}
	}

	return nil
}
