package pqtel

import (
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/monitoring/telemetry"
	otellog "go.opentelemetry.io/otel/log"
)

const (
	trafficBucket     = 100 * time.Millisecond
	trafficWindow     = time.Second
	trafficBuckets    = 10
	trafficTopicLimit = 8
	// Completed windows kept per topic while the exporter loop is behind.
	trafficBacklog = 30
)

type trafficCount struct {
	bytes  uint64
	copies uint64
}

type trafficSlice struct {
	index int64
	rx    [trafficBuckets]trafficCount
	tx    [trafficBuckets]trafficCount
}

type topicTraffic struct {
	observedFrom time.Duration
	current      trafficSlice
	completed    []trafficSlice
}

// Windows start at the process origin and advance by exactly one monotonic second, the wall time of a boundary is mapped from that one anchor.
type traffic struct {
	r      *recorder
	mu     sync.Mutex
	topics map[string]*topicTraffic
	// Completed windows of topics that were left before the next flush.
	orphans []closedWindow
	quit    chan struct{}
	done    chan struct{}
}

// Topics are joined before the recorder starts, so they are remembered outside of it. The lock also orders a join or a leave against the start of the recorder.
var joinedTopics = struct {
	sync.Mutex
	set map[string]bool
}{set: make(map[string]bool)}

func TrafficJoin(topic string) {
	joinedTopics.Lock()
	defer joinedTopics.Unlock()
	if len(joinedTopics.set) < trafficTopicLimit {
		joinedTopics.set[topic] = true
	}
	if r := active.Load(); r != nil {
		r.traffic.join(topic)
	}
}

func TrafficLeave(topic string) {
	joinedTopics.Lock()
	defer joinedTopics.Unlock()
	delete(joinedTopics.set, topic)
	if r := active.Load(); r != nil {
		r.traffic.leave(topic)
	}
}

// TrafficJoined says whether the node is subscribed to the aggregate topic, which is when its validator runs on every message.
func TrafficJoined(topic string) bool {
	joinedTopics.Lock()
	defer joinedTopics.Unlock()
	return joinedTopics.set[topic]
}

func TrafficRX(topic string, payload int) {
	if r := active.Load(); r != nil {
		r.traffic.observe(topic, true, payload)
	}
}

func TrafficTX(topic string, payload int) {
	if r := active.Load(); r != nil {
		r.traffic.observe(topic, false, payload)
	}
}

// The caller holds joinedTopics and stores the recorder before releasing it.
func newTraffic(r *recorder) *traffic {
	t := &traffic{r: r, topics: make(map[string]*topicTraffic), quit: make(chan struct{}), done: make(chan struct{})}
	for topic := range joinedTopics.set {
		t.join(topic)
	}
	return t
}

func (t *traffic) join(topic string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	offset := time.Since(t.r.em.Origin())
	if _, ok := t.topics[topic]; ok || len(t.topics) >= trafficTopicLimit {
		return
	}
	t.topics[topic] = &topicTraffic{observedFrom: offset, current: trafficSlice{index: int64(offset / trafficWindow)}}
}

// The windows a left topic has completed are still emitted, its unfinished one stays unknown.
func (t *traffic) leave(topic string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	tt, ok := t.topics[topic]
	if !ok {
		return
	}
	tt.advance(time.Since(t.r.em.Origin()))
	t.orphans = append(t.orphans, tt.closed(topic)...)
	delete(t.topics, topic)
}

// The time is read under the lock, so no callback is stamped behind a window that another one already closed.
func (t *traffic) observe(topic string, rx bool, payload int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.record(topic, rx, payload, time.Since(t.r.em.Origin()))
}

func (t *traffic) record(topic string, rx bool, payload int, offset time.Duration) {
	tt, ok := t.topics[topic]
	if !ok {
		return
	}
	tt.advance(offset)
	slice := &tt.current
	if index := int64(offset / trafficWindow); index < slice.index {
		// An observation behind the current window belongs to a completed one, if it is gone the copy is lost.
		slice = nil
		for i := range tt.completed {
			if tt.completed[i].index == index {
				slice = &tt.completed[i]
			}
		}
		if slice == nil {
			telemetry.CountEvictions(telemetry.FamilyPQ, "traffic", 1)
			return
		}
	}
	bucket := (offset % trafficWindow) / trafficBucket
	c := &slice.tx[bucket]
	if rx {
		c = &slice.rx[bucket]
	}
	c.bytes += uint64(payload) // #nosec G115 -- a payload length is not negative
	c.copies++
}

// A callback advances the window too, so a late timer cannot put a copy in the wrong bucket.
func (tt *topicTraffic) advance(offset time.Duration) {
	index := int64(offset / trafficWindow)
	for tt.current.index < index {
		if len(tt.completed) < trafficBacklog {
			tt.completed = append(tt.completed, tt.current)
		} else {
			telemetry.CountEvictions(telemetry.FamilyPQ, "traffic", 1)
		}
		next := tt.current.index + 1
		// Windows beyond the backlog stay unknown and are counted as lost, catching up on them is not worth the work.
		if skipped := index - next; skipped > trafficBacklog {
			telemetry.CountEvictions(telemetry.FamilyPQ, "traffic", int(skipped))
			next = index
		}
		tt.current = trafficSlice{index: next}
	}
}

func (tt *topicTraffic) closed(topic string) []closedWindow {
	out := make([]closedWindow, 0, len(tt.completed))
	for _, s := range tt.completed {
		out = append(out, closedWindow{topic: topic, observedFrom: tt.observedFrom, slice: s})
	}
	tt.completed = tt.completed[:0]
	return out
}

func (t *traffic) run() {
	defer close(t.done)
	for {
		// Wake shortly after each boundary, the window is assigned by the monotonic offset and not by the wake time.
		elapsed := time.Since(t.r.em.Origin())
		wait := trafficWindow - elapsed%trafficWindow + trafficBucket/2
		select {
		case <-time.After(wait):
			t.flush()
		case <-t.quit:
			t.flush()
			return
		}
	}
}

// Returns once the completed windows are handed to the emitter, so a shutdown can drain them.
func (t *traffic) stop() {
	close(t.quit)
	<-t.done
}

type closedWindow struct {
	topic        string
	observedFrom time.Duration
	slice        trafficSlice
}

func (t *traffic) flush() {
	t.mu.Lock()
	closed := t.collect(time.Since(t.r.em.Origin()))
	t.mu.Unlock()
	for _, w := range closed {
		t.emit(w)
	}
}

func (t *traffic) collect(offset time.Duration) []closedWindow {
	closed := t.orphans
	t.orphans = nil
	for topic, tt := range t.topics {
		tt.advance(offset)
		closed = append(closed, tt.closed(topic)...)
	}
	return closed
}

func trafficValue(c trafficCount) otellog.Value {
	return otellog.MapValue(count("payload_bytes", c.bytes), count("message_copies", c.copies))
}

func (t *traffic) emit(w closedWindow) {
	r := t.r
	start := time.Duration(w.slice.index) * trafficWindow
	buckets := make([]otellog.Value, 0, trafficBuckets)
	for i := range trafficBuckets {
		rx, tx := trafficValue(w.slice.rx[i]), trafficValue(w.slice.tx[i])
		// A bucket that began before the observation did is not a measured zero.
		if start+time.Duration(i)*trafficBucket < w.observedFrom {
			rx, tx = missing("not_observed"), missing("not_observed")
		}
		buckets = append(buckets, otellog.MapValue(otellog.KeyValue{Key: "rx", Value: rx}, otellog.KeyValue{Key: "tx", Value: tx}))
	}
	origin := r.em.Origin()
	r.emit("pq.aggregate_traffic", origin.Add(start+trafficWindow), "",
		otellog.String("pq.topic", w.topic),
		r.point("pq.window_start", origin.Add(start)),
		otellog.String("pq.bucket_ns", "100000000"),
		otellog.Map("pq.rx_scope",
			otellog.String("code_location", "beacon-chain/p2p gossipTracer.RecvRPC, every publish entry of an incoming gossipsub RPC before deduplication and validation"),
			otellog.String("payload_encoding", "compressed"),
			otellog.String("copy_basis", "all_received_copies"),
		),
		otellog.Map("pq.tx_scope",
			otellog.String("code_location", "beacon-chain/p2p gossipTracer.SendRPC, every publish entry of an RPC accepted by the outbound queue of a peer"),
			otellog.String("payload_encoding", "compressed"),
			otellog.String("copy_basis", "per_recipient"),
		),
		otellog.Slice("pq.buckets", buckets...),
	)
}
