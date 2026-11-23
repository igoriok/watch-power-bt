package devices

import (
	"context"

	"github.com/snowirbis/solarman"

	"watch-power-bt/metric"
)

type solarmanInput struct {
	addr   string
	sn     uint32
	client *solarman.InverterLogger
}

func NewSolarman(addr string, sn uint32) Device {
	return &solarmanInput{
		addr:   addr,
		sn:     sn,
		client: solarman.Init(addr, sn, 5),
	}
}

func (s *solarmanInput) Read() ([]metric.Metric, error) {
	return nil, nil
}

func (s *solarmanInput) Stream(ctx context.Context, emit func([]metric.Metric)) error {
	return Poll(ctx, s, invertorBtDefaultInterval, emit)
}
