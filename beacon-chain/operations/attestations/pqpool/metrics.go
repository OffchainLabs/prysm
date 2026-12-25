package pqpool

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var packDuration = promauto.NewHistogram(prometheus.HistogramOpts{
	Name:    "pq_attestation_pack_duration_seconds",
	Help:    "Time block production spent packing attestations and their signatures.",
	Buckets: []float64{0.001, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 0.75, 1, 1.5, 2, 3},
})
