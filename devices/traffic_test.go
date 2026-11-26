package devices

import (
	"context"
	"testing"
	"time"

	"watch-power-bt/conf"
	"watch-power-bt/metric"
	"watch-power-bt/proto"
)

func TestTraffic(t *testing.T) {

	t.Run("counts what was sent and received", func(t *testing.T) {

		counters := newTraffic("notifications_total", "Notifications")

		counters.sent(20)
		counters.sent(20)
		counters.wrote(10)
		counters.received(7)
		counters.received(5)
		counters.reply()

		metrics := counters.metrics()
		values := metric.Values(metrics)

		want := map[string]uint64{
			"send_bytes_total":    50,
			"receive_bytes_total": 12,
			"requests_total":      2,
			"notifications_total": 1,
		}

		if len(metrics) != len(want) {
			t.Errorf("got %d metrics, want %d", len(metrics), len(want))
		}

		for name, expected := range want {
			if got := values[name]; got != expected {
				t.Errorf("%s: got %v (%T), want %d", name, got, got, expected)
			}
		}

		for _, m := range metrics {
			if m.Type != metric.Counter || m.Description == "" || m.Format == "" {
				t.Errorf("the metric %+v is not a described counter", m.Def)
			}
		}
	})

	t.Run("counts nothing without counters", func(t *testing.T) {

		var counters *traffic

		counters.sent(1)
		counters.wrote(1)
		counters.received(1)
		counters.reply()

		if got := counters.metrics(); got != nil {
			t.Errorf("got %v, want no metrics", got)
		}
	})
}

func TestJkBmsBtConnTraffic(t *testing.T) {

	t.Run("the notifications are counted when they are handled and when they are discarded", func(t *testing.T) {

		record := jkBmsBtInfoRecord()

		counters := newTraffic("notifications_total", "Notifications")

		conn := &jkBmsBtConn{
			handler: proto.NewJkBmsBtBinaryHandler(nil),
			values:  make(chan []byte, 2),
			traffic: counters,
		}

		conn.handle(record[:20])

		conn.values <- record[20:]
		conn.discardPending()

		values := metric.Values(counters.metrics())

		if got := values["notifications_total"]; got != uint64(2) {
			t.Errorf("notifications_total: got %v", got)
		}

		if got := values["receive_bytes_total"]; got != uint64(len(record)) {
			t.Errorf("receive_bytes_total: got %v, want %d", got, len(record))
		}
	})

	t.Run("the counters are sent with every record of a stream", func(t *testing.T) {

		layout, err := proto.JkBmsBtLayoutFor(proto.JkBmsBtProtoJK02_24S)

		if err != nil {
			t.Fatal(err)
		}

		counters := newTraffic("notifications_total", "Notifications")

		first := jkBmsBtCellRecord(1)

		conn := &jkBmsBtConn{
			conf:    conf.JkBmsBtConf{CellDataTimeout: 20 * time.Millisecond},
			handler: proto.NewJkBmsBtBinaryHandler(layout),
			values:  make(chan []byte, 2),
			traffic: counters,
		}

		conn.values <- first
		conn.values <- jkBmsBtCellRecord(2)

		var sent []interface{}

		_ = conn.streamCellData(context.Background(), nil, func(metrics []metric.Metric) {
			sent = append(sent, metric.Values(metrics)["notifications_total"])
		})

		// The counters are read when the record is sent, so they grow from one record to the next.
		if len(sent) != 2 || sent[0] != uint64(1) || sent[1] != uint64(2) {
			t.Errorf("got the counters %v, want 1 and 2", sent)
		}
	})
}
