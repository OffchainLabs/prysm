package telemetry

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

const (
	dropQueueFull      = "queue_full"
	dropShutdown       = "shutdown"
	dropExportRejected = "export_rejected"
	dropExportFailed   = "export_failed"
	// A collector reports how many records it rejected and not which, so a batch of several events has no event to name.
	unknownEvent = "unknown"
)

var dropReasons = []string{dropQueueFull, dropShutdown, dropExportRejected, dropExportFailed}

const (
	LossCapacity = "capacity"
	LossShutdown = "shutdown"
)

var (
	eventsGenerated = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "telemetry_events_generated_total",
		Help: "Measurement events generated, by event name. Counted before the export queue, a record that is sent again is not counted again.",
	}, []string{"event"})
	eventsDropped = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "telemetry_events_dropped_total",
		Help: "Generated measurement events this node gave up on, each counted once, by event name and reason.",
	}, []string{"event", "reason"})
	eventsExported = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "telemetry_events_exported_total",
		Help: "Measurement events the collector acknowledged, by event name. Storage behind the collector is not confirmed.",
	}, []string{"event"})
	eventsExportFailed = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "telemetry_events_export_failed_total",
		Help: "Measurement events in a failed export call, by event name. The same records are in the dropped counter with reason export_failed.",
	}, []string{"event"})
	exportErrors = promauto.NewCounter(prometheus.CounterOpts{
		Name: "telemetry_export_errors_total",
		Help: "Failed export calls. One call of the exporter is one batch, whatever its size and whatever the exporter retried inside it.",
	})
	summaryEvictions = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "telemetry_summary_evictions_total",
		Help: "Retained measurement state evicted before its event was emitted, by event family and kind of state.",
	}, []string{"family", "kind"})
	observationLosses = promauto.NewCounterVec(prometheus.CounterOpts{
		Name: "telemetry_observation_losses_total",
		Help: "Observations given up before their record was built, by event name and reason. They are in neither the generated nor the dropped counter.",
	}, []string{"event", "reason"})
)

// A series that exists at zero tells no loss apart from a metric that is missing.
func registerEvents(families []string) {
	for _, family := range families {
		for _, event := range familyEvents[family] {
			eventsGenerated.WithLabelValues(event)
			eventsExported.WithLabelValues(event)
			eventsExportFailed.WithLabelValues(event)
			for _, reason := range dropReasons {
				eventsDropped.WithLabelValues(event, reason)
			}
			observationLosses.WithLabelValues(event, LossCapacity)
			observationLosses.WithLabelValues(event, LossShutdown)
		}
	}
	eventsExported.WithLabelValues(unknownEvent)
	eventsDropped.WithLabelValues(unknownEvent, dropExportRejected)
}

// No record exists yet, so the loss takes no sequence number and is kept out of the record counters.
func CountObservationLoss(event, reason string) {
	observationLosses.WithLabelValues(event, reason).Inc()
}

func CountEvictions(family, kind string, n int) {
	summaryEvictions.WithLabelValues(family, kind).Add(float64(n))
}
