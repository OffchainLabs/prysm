package pq

import (
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

var (
	attestationVerifyDuration = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "pq_block_attestation_verify_duration_seconds",
		Help:    "Time to verify every attestation signature of one block.",
		Buckets: []float64{0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 0.75, 1, 1.5, 2, 3, 4, 6, 8, 12},
	})
	blockAttestationSignatures = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "pq_block_attestation_signatures",
		Help:    "Attestation signatures carried by one block.",
		Buckets: []float64{1, 32, 64, 128, 192, 256, 320, 384, 512, 640, 768, 1024},
	})
	blockSize = promauto.NewHistogram(prometheus.HistogramOpts{
		Name:    "pq_block_size_bytes",
		Help:    "SSZ size of one signed block.",
		Buckets: []float64{1 << 14, 1 << 16, 1 << 18, 1 << 19, 3 << 18, 1 << 20, 3 << 19, 1 << 21, 5 << 19, 3 << 20, 1 << 22},
	})
)

func ObserveBlockSize(bytes int) {
	blockSize.Observe(float64(bytes))
}
