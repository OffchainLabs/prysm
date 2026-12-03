package params_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestRotatedCommitteeCount(t *testing.T) {
	tests := []struct {
		name   string
		counts []uint64
		epoch  primitives.Epoch
		want   uint64
		wantOK bool
	}{
		{
			name:  "disabled",
			epoch: 5,
		},
		{
			name:   "first stage, first epoch",
			counts: []uint64{16, 8, 4, 2, 1},
			epoch:  0,
			want:   16,
			wantOK: true,
		},
		{
			name:   "first stage, last epoch",
			counts: []uint64{16, 8, 4, 2, 1},
			epoch:  7,
			want:   16,
			wantOK: true,
		},
		{
			name:   "second stage, first epoch",
			counts: []uint64{16, 8, 4, 2, 1},
			epoch:  8,
			want:   8,
			wantOK: true,
		},
		{
			name:   "last stage, last epoch",
			counts: []uint64{16, 8, 4, 2, 1},
			epoch:  39,
			want:   1,
			wantOK: true,
		},
		{
			name:   "wrap to the first stage",
			counts: []uint64{16, 8, 4, 2, 1},
			epoch:  40,
			want:   16,
			wantOK: true,
		},
		{
			name:   "one entry",
			counts: []uint64{2},
			epoch:  1_000,
			want:   2,
			wantOK: true,
		},
		{
			name:   "largest epoch",
			counts: []uint64{16, 8, 4, 2, 1},
			epoch:  primitives.Epoch(^uint64(0)),
			want:   8, // (2^64 - 1) / 8 = 2^61 - 1, and 2^61 - 1 = 1 (mod 5).
			wantOK: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := params.MainnetConfig().Copy()
			cfg.XCommitteeCounts = tt.counts

			got, ok := cfg.RotatedCommitteeCount(tt.epoch)
			require.Equal(t, tt.wantOK, ok)
			require.Equal(t, tt.want, got)
		})
	}
}
