package output

import "watch-power-bt/metrics"

type Output interface {
	Write(metrics []metrics.Metric) error
}
