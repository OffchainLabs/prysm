package telemetry

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/prometheus/client_golang/prometheus"
	dto "github.com/prometheus/client_model/go"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

const (
	dataEvent  = "pq.duty_scheduled"
	otherEvent = "pq.duty_completed"
	contextRec = "pq.context"
)

type reply struct {
	partial *collogpb.ExportLogsPartialSuccess
	refuse  bool
	delay   time.Duration
	// HTTP only, sent in place of the encoded response.
	rawBody     []byte
	contentType string
}

type sentRecord struct {
	event string
	seq   int64
}

type receiver struct {
	collogpb.UnimplementedLogsServiceServer
	mu       sync.Mutex
	reply    reply
	requests [][]sentRecord
	done     chan struct{}
}

func (r *receiver) set(next reply) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.reply = next
}

func (r *receiver) seen() [][]sentRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([][]sentRecord(nil), r.requests...)
}

func (r *receiver) observe(ctx context.Context, req *collogpb.ExportLogsServiceRequest) reply {
	var records []sentRecord
	for _, resource := range req.GetResourceLogs() {
		for _, scope := range resource.GetScopeLogs() {
			for _, record := range scope.GetLogRecords() {
				sent := sentRecord{event: record.GetEventName(), seq: -1}
				for _, kv := range record.GetAttributes() {
					if kv.GetKey() == "eth.telemetry.event_seq" {
						sent.seq = kv.GetValue().GetIntValue()
					}
				}
				records = append(records, sent)
			}
		}
	}
	r.mu.Lock()
	r.requests = append(r.requests, records)
	next := r.reply
	r.mu.Unlock()
	select {
	case <-time.After(next.delay):
	case <-ctx.Done():
	case <-r.done:
	}
	return next
}

func (r *receiver) Export(ctx context.Context, req *collogpb.ExportLogsServiceRequest) (*collogpb.ExportLogsServiceResponse, error) {
	next := r.observe(ctx, req)
	if next.refuse {
		return nil, status.Error(codes.InvalidArgument, "refused")
	}
	return &collogpb.ExportLogsServiceResponse{PartialSuccess: next.partial}, nil
}

func (r *receiver) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	body, err := io.ReadAll(req.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	var decoded collogpb.ExportLogsServiceRequest
	if err := proto.Unmarshal(body, &decoded); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	next := r.observe(req.Context(), &decoded)
	if next.refuse {
		http.Error(w, "refused", http.StatusBadRequest)
		return
	}
	out := next.rawBody
	if out == nil {
		if out, err = proto.Marshal(&collogpb.ExportLogsServiceResponse{PartialSuccess: next.partial}); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	contentType := next.contentType
	if contentType == "" {
		contentType = "application/x-protobuf"
	}
	w.Header().Set("Content-Type", contentType)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(out)
}

type transport struct {
	name  string
	start func(t *testing.T, r *receiver)
}

var transports = []transport{
	{name: protocolGRPC, start: func(t *testing.T, r *receiver) {
		listener, err := net.Listen("tcp", "127.0.0.1:0")
		require.NoError(t, err)
		server := grpc.NewServer()
		collogpb.RegisterLogsServiceServer(server, r)
		go func() { _ = server.Serve(listener) }()
		t.Cleanup(server.Stop)
		t.Setenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", "http://"+listener.Addr().String())
		t.Setenv("OTEL_EXPORTER_OTLP_LOGS_PROTOCOL", protocolGRPC)
	}},
	{name: protocolHTTP, start: func(t *testing.T, r *receiver) {
		server := httptest.NewServer(r)
		t.Cleanup(server.Close)
		t.Setenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", server.URL+"/v1/logs")
		t.Setenv("OTEL_EXPORTER_OTLP_LOGS_PROTOCOL", protocolHTTP)
	}},
}

// The exporter under test is the one the node builds from the environment, with nothing replaced.
func loopback(t *testing.T, tr transport, flush time.Duration) (*receiver, *Emitter) {
	r := &receiver{done: make(chan struct{})}
	t.Cleanup(func() { close(r.done) })
	tr.start(t, r)
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "eth.node.id=node-a")
	em, err := New(context.Background(), Config{Families: []string{FamilyPQ}, ServiceName: "prysm-bn", flush: flush})
	require.NoError(t, err)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = em.Shutdown(ctx)
	})
	return r, em
}

func emit(em *Emitter, event string, n int) {
	for range n {
		em.Emit(event, time.Now(), "ctx-1", "")
	}
}

func value(t *testing.T, c prometheus.Counter) float64 {
	var m dto.Metric
	require.NoError(t, c.Write(&m))
	return m.GetCounter().GetValue()
}

type health struct {
	generated, acknowledged, rejected, failed, queueFull, shutdown float64
	failedCalls                                                    float64
}

func healthOf(t *testing.T, event string) health {
	return health{
		generated:    value(t, eventsGenerated.WithLabelValues(event)),
		acknowledged: value(t, eventsExported.WithLabelValues(event)),
		rejected:     value(t, eventsDropped.WithLabelValues(event, dropExportRejected)),
		failed:       value(t, eventsDropped.WithLabelValues(event, dropExportFailed)),
		queueFull:    value(t, eventsDropped.WithLabelValues(event, dropQueueFull)),
		shutdown:     value(t, eventsDropped.WithLabelValues(event, dropShutdown)),
		failedCalls:  value(t, exportErrors),
	}
}

func (h health) since(before health) health {
	return health{
		generated:    h.generated - before.generated,
		acknowledged: h.acknowledged - before.acknowledged,
		rejected:     h.rejected - before.rejected,
		failed:       h.failed - before.failed,
		queueFull:    h.queueFull - before.queueFull,
		shutdown:     h.shutdown - before.shutdown,
		failedCalls:  h.failedCalls - before.failedCalls,
	}
}

func TestAcknowledgementAccounting(t *testing.T) {
	cases := []struct {
		name     string
		reply    reply
		httpOnly bool
		want     health
	}{
		{name: "partial success unset", want: health{generated: 10, acknowledged: 10}},
		{name: "partial success at its default", reply: reply{partial: &collogpb.ExportLogsPartialSuccess{}}, want: health{generated: 10, acknowledged: 10}},
		{name: "warning without a rejection", reply: reply{partial: &collogpb.ExportLogsPartialSuccess{ErrorMessage: "slow down"}}, want: health{generated: 10, acknowledged: 10}},
		{name: "one of ten rejected", reply: reply{partial: &collogpb.ExportLogsPartialSuccess{RejectedLogRecords: 1, ErrorMessage: "bad record"}}, want: health{generated: 10, acknowledged: 9, rejected: 1}},
		{name: "one of ten rejected without a message", reply: reply{partial: &collogpb.ExportLogsPartialSuccess{RejectedLogRecords: 1}}, want: health{generated: 10, acknowledged: 9, rejected: 1}},
		{name: "all rejected", reply: reply{partial: &collogpb.ExportLogsPartialSuccess{RejectedLogRecords: 10}}, want: health{generated: 10, rejected: 10}},
		{name: "negative count", reply: reply{partial: &collogpb.ExportLogsPartialSuccess{RejectedLogRecords: -1}}, want: health{generated: 10, failed: 10, failedCalls: 1}},
		{name: "count above the request", reply: reply{partial: &collogpb.ExportLogsPartialSuccess{RejectedLogRecords: 11}}, want: health{generated: 10, failed: 10, failedCalls: 1}},
		{name: "request refused", reply: reply{refuse: true}, want: health{generated: 10, failed: 10, failedCalls: 1}},
		{name: "undecodable body", httpOnly: true, reply: reply{rawBody: []byte{0xff, 0xff, 0xff}}, want: health{generated: 10, failed: 10, failedCalls: 1}},
		{name: "body of another type", httpOnly: true, reply: reply{rawBody: []byte("ok"), contentType: "text/plain"}, want: health{generated: 10, failed: 10, failedCalls: 1}},
		{name: "content type with a parameter", httpOnly: true, reply: reply{rawBody: []byte{0x0a, 0x02, 0x08, 0x01}, contentType: "application/x-protobuf; charset=utf-8"}, want: health{generated: 10, acknowledged: 9, rejected: 1}},
	}
	for _, tr := range transports {
		for _, tc := range cases {
			if tc.httpOnly && tr.name != protocolHTTP {
				continue
			}
			t.Run(tr.name+"/"+tc.name, func(t *testing.T) {
				r, em := loopback(t, tr, time.Hour)
				r.set(tc.reply)
				before, unknown := healthOf(t, dataEvent), healthOf(t, unknownEvent)
				emit(em, dataEvent, 10)
				err := em.Flush(context.Background())
				require.Equal(t, tc.want.failedCalls > 0, err != nil)
				require.Equal(t, tc.want, healthOf(t, dataEvent).since(before))
				require.Equal(t, health{failedCalls: tc.want.failedCalls}, healthOf(t, unknownEvent).since(unknown))
				// One request with every record, and no second one from a flush that has nothing left to send.
				require.NoError(t, em.Flush(context.Background()))
				requests := r.seen()
				require.Equal(t, 1, len(requests))
				require.Equal(t, 10, len(requests[0]))
			})
		}
	}
}

func TestRejectionAcrossEventsHasNoEvent(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			r, em := loopback(t, tr, time.Hour)
			r.set(reply{partial: &collogpb.ExportLogsPartialSuccess{RejectedLogRecords: 3}})
			first, second, unknown := healthOf(t, dataEvent), healthOf(t, otherEvent), healthOf(t, unknownEvent)
			emit(em, dataEvent, 5)
			emit(em, otherEvent, 5)
			require.NoError(t, em.Flush(context.Background()))
			require.Equal(t, health{generated: 5}, healthOf(t, dataEvent).since(first))
			require.Equal(t, health{generated: 5}, healthOf(t, otherEvent).since(second))
			require.Equal(t, health{acknowledged: 7, rejected: 3}, healthOf(t, unknownEvent).since(unknown))
			require.Equal(t, 1, len(r.seen()))
		})
	}
}

func TestRejectedContextIsNotSentAgain(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			r, em := loopback(t, tr, 20*time.Millisecond)
			r.set(reply{partial: &collogpb.ExportLogsPartialSuccess{RejectedLogRecords: 1}})
			before := healthOf(t, contextRec)
			emit(em, contextRec, 1)
			require.NoError(t, em.Flush(context.Background()))
			// Many flush intervals pass with nothing queued, a retained context would go out again in each.
			time.Sleep(300 * time.Millisecond)
			require.Equal(t, 1, len(r.seen()))
			r.set(reply{})
			emit(em, dataEvent, 1)
			require.NoError(t, em.Flush(context.Background()))
			requests := r.seen()
			require.Equal(t, 2, len(requests))
			require.DeepEqual(t, []sentRecord{{event: dataEvent, seq: 1}}, requests[1])
			require.Equal(t, health{generated: 1, rejected: 1}, healthOf(t, contextRec).since(before))
		})
	}
}

func TestContextIsSentAgainAfterFailedCall(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			r, em := loopback(t, tr, time.Hour)
			r.set(reply{refuse: true})
			context0, data := healthOf(t, contextRec), healthOf(t, dataEvent)
			emit(em, contextRec, 1)
			emit(em, dataEvent, 10)
			require.NotNil(t, em.Flush(context.Background()))
			require.Equal(t, health{generated: 1, failedCalls: 1}, healthOf(t, contextRec).since(context0))
			require.Equal(t, health{generated: 10, failed: 10, failedCalls: 1}, healthOf(t, dataEvent).since(data))
			r.set(reply{})
			emit(em, dataEvent, 1)
			require.NoError(t, em.Flush(context.Background()))
			requests := r.seen()
			require.Equal(t, 2, len(requests))
			require.Equal(t, 11, len(requests[0]))
			require.DeepEqual(t, []sentRecord{{event: contextRec, seq: 0}, {event: dataEvent, seq: 11}}, requests[1])
			require.Equal(t, health{generated: 1, acknowledged: 1, failedCalls: 1}, healthOf(t, contextRec).since(context0))
			require.Equal(t, health{generated: 11, acknowledged: 1, failed: 10, failedCalls: 1}, healthOf(t, dataEvent).since(data))
		})
	}
}

func TestUnsentContextIsDroppedOnceAtShutdown(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			r, em := loopback(t, tr, time.Hour)
			r.set(reply{refuse: true})
			before := healthOf(t, contextRec)
			emit(em, contextRec, 1)
			require.NotNil(t, em.Flush(context.Background()))
			require.Equal(t, health{generated: 1, failedCalls: 1}, healthOf(t, contextRec).since(before))
			require.NoError(t, em.Shutdown(context.Background()))
			require.Equal(t, health{generated: 1, failed: 1, failedCalls: 2}, healthOf(t, contextRec).since(before))
			require.Equal(t, 2, len(r.seen()))
		})
	}
}

func TestTimedOutBatchIsAbandoned(t *testing.T) {
	for _, tr := range transports {
		t.Run(tr.name, func(t *testing.T) {
			t.Setenv("OTEL_EXPORTER_OTLP_LOGS_TIMEOUT", "200")
			r, em := loopback(t, tr, time.Hour)
			r.set(reply{delay: time.Minute})
			before := healthOf(t, dataEvent)
			emit(em, dataEvent, 10)
			// The HTTP exporter waits to try again inside its call, the shutdown deadline is what ends that.
			ctx, cancel := context.WithTimeout(context.Background(), 1500*time.Millisecond)
			defer cancel()
			_ = em.Shutdown(ctx)
			require.Equal(t, health{generated: 10, failed: 10, failedCalls: 1}, healthOf(t, dataEvent).since(before))
			require.Equal(t, 10, len(r.seen()[0]))
		})
	}
}

func TestPartialResponseIsNotRetried(t *testing.T) {
	if testing.Short() {
		t.Skip("waits past the first retry interval of the exporters")
	}
	var receivers []*receiver
	before := healthOf(t, dataEvent)
	for _, tr := range transports {
		r, em := loopback(t, tr, 0)
		r.set(reply{partial: &collogpb.ExportLogsPartialSuccess{RejectedLogRecords: 1, ErrorMessage: "bad record"}})
		emit(em, dataEvent, 10)
		require.NoError(t, em.Flush(context.Background()))
		receivers = append(receivers, r)
	}
	// The exporters wait up to 7.5 seconds before the first retry of a request they do retry.
	time.Sleep(8 * time.Second)
	for _, r := range receivers {
		requests := r.seen()
		require.Equal(t, 1, len(requests))
		require.Equal(t, 10, len(requests[0]))
	}
	require.Equal(t, health{generated: 20, acknowledged: 18, rejected: 2}, healthOf(t, dataEvent).since(before))
}

func TestHealthSeriesStartAtZero(t *testing.T) {
	_, _ = loopback(t, transports[0], time.Hour)
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	series := make(map[string]int)
	for _, family := range families {
		series[family.GetName()] = len(family.GetMetric())
	}
	events := len(familyEvents[FamilyPQ])
	require.Equal(t, true, series["telemetry_events_generated_total"] >= events)
	require.Equal(t, true, series["telemetry_events_dropped_total"] >= events*len(dropReasons)+1)
	require.Equal(t, true, series["telemetry_events_exported_total"] >= events+1)
	require.Equal(t, 1, series["telemetry_export_errors_total"])
}
