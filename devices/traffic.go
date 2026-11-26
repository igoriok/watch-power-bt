package devices

import (
	"sync/atomic"

	"watch-power-bt/metric"
)

// traffic counts what a device sent to and received from the thing that it reads, for as long as the device
// lives. A connection that is closed and opened again does not start the counters over, which is what the
// counters of Prometheus need. The methods can be called on a nil traffic, which counts nothing.
type traffic struct {
	sentBytes     atomic.Uint64
	receivedBytes atomic.Uint64
	requests      atomic.Uint64
	replies       atomic.Uint64

	// replyName and replyDescription describe the replies, which are notifications for a device that sends
	// them on its own and responses for one that answers.
	replyName        string
	replyDescription string
}

// newTraffic creates the counters. The metric of the replies has the name and the description.
func newTraffic(replyName, replyDescription string) *traffic {
	return &traffic{replyName: replyName, replyDescription: replyDescription}
}

// sent counts a request that was written, with its size in bytes.
func (t *traffic) sent(bytes int) {

	if t == nil {
		return
	}

	t.sentBytes.Add(uint64(bytes))
	t.requests.Add(1)
}

// wrote counts bytes that were written but are not a request, like the answer to the data logger.
func (t *traffic) wrote(bytes int) {

	if t != nil {
		t.sentBytes.Add(uint64(bytes))
	}
}

// received counts bytes that arrived.
func (t *traffic) received(bytes int) {

	if t != nil {
		t.receivedBytes.Add(uint64(bytes))
	}
}

// reply counts a reply (a notification or a response) that arrived. Its bytes are counted by received.
func (t *traffic) reply() {

	if t != nil {
		t.replies.Add(1)
	}
}

// metrics are the counters as they are now.
func (t *traffic) metrics() []metric.Metric {

	if t == nil {
		return nil
	}

	return []metric.Metric{
		{Def: metric.NewCounter("send_bytes_total", "Bytes sent to the device", "%d B"), Value: t.sentBytes.Load()},
		{Def: metric.NewCounter("receive_bytes_total", "Bytes received from the device", "%d B"), Value: t.receivedBytes.Load()},
		{Def: metric.NewCounter("requests_total", "Requests sent to the device", "%d"), Value: t.requests.Load()},
		{Def: metric.NewCounter(t.replyName, t.replyDescription, "%d"), Value: t.replies.Load()},
	}
}
