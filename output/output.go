package output

import "watch-power-bt/metric"

type Output interface {
	Write(metrics []metric.Metric) error
}
