package telemetry

import (
	"strings"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	eventsGenerated = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "telemetry_events_generated_total",
		Help: "Measurement events generated, by event family. Export retries are not counted.",
	}, []string{"family"})
	eventsDropped = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "telemetry_events_dropped_total",
		Help: "Measurement events dropped before export, by event family and reason.",
	}, []string{"family", "reason"})
	eventsExported = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "telemetry_events_exported_total",
		Help: "Measurement events the exporter accepted, by event family.",
	}, []string{"family"})
	eventsExportFailed = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "telemetry_events_export_failed_total",
		Help: "Measurement events in a batch the exporter returned an error for, by event family. Delivery of these is unconfirmed.",
	}, []string{"family"})
	summaryEvictions = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "telemetry_summary_evictions_total",
		Help: "Retained measurement state evicted before its event was emitted, by event family and kind of state.",
	}, []string{"family", "kind"})
)

func family(event string) string {
	name, _, _ := strings.Cut(event, ".")
	return name
}

func CountEvictions(family, kind string, n int) {
	summaryEvictions.WithLabelValues(family, kind).Add(float64(n))
}
