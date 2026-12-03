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

func TestValidateCommitteeCountsAtGenesis(t *testing.T) {
	// Mainnet preset: 32 slots per epoch, 128 validators per committee. 4,096 validators per committee per slot.
	tests := []struct {
		name             string
		maxCount         uint64
		counts           []uint64
		activeValidators uint64
		wantErr          string
	}{
		{
			name:             "empty",
			maxCount:         16,
			activeValidators: 0,
		},
		{
			name:             "65,536 validators",
			maxCount:         16,
			counts:           []uint64{16, 8, 4, 2, 1},
			activeValidators: 65_536,
		},
		{
			name:             "8,192 validators",
			maxCount:         16,
			counts:           []uint64{2, 1},
			activeValidators: 8_192,
		},
		{
			name:             "12,288 validators",
			maxCount:         16,
			counts:           []uint64{2, 1},
			activeValidators: 12_288,
		},
		{
			name:             "too few validators for one committee per slot",
			maxCount:         16,
			counts:           []uint64{1},
			activeValidators: 100,
		},
		{
			name:             "above the validator bound",
			maxCount:         16,
			counts:           []uint64{2, 4, 1},
			activeValidators: 12_288,
			wantErr:          "X_COMMITTEE_COUNTS[1] is 4: it must be at most 3 with 12288 active validators at genesis",
		},
		{
			name:             "above X_MAX_COMMITTEE_COUNT_PER_SLOT",
			maxCount:         4,
			counts:           []uint64{8},
			activeValidators: 65_536,
			wantErr:          "X_COMMITTEE_COUNTS[0] is 8: it must be at most 4 with 65536 active validators at genesis",
		},
		{
			name:             "fewer validators than slots",
			maxCount:         16,
			counts:           []uint64{1},
			activeValidators: 16,
			wantErr:          "X_COMMITTEE_COUNTS[0] is 1: 16 active validators at genesis cannot fill 32 committees per epoch",
		},
		{
			name:             "committees of 2,048 validators",
			maxCount:         16,
			counts:           []uint64{16, 1},
			activeValidators: 65_536,
		},
		{
			name:             "committees above MAX_VALIDATORS_PER_COMMITTEE",
			maxCount:         16,
			counts:           []uint64{16, 1},
			activeValidators: 65_537,
			wantErr:          "X_COMMITTEE_COUNTS[1] is 1: committees of 2049 validators exceed MAX_VALIDATORS_PER_COMMITTEE (2048)",
		},
		{
			name:             "2 with too few validators",
			maxCount:         16,
			counts:           []uint64{2},
			activeValidators: 100,
			wantErr:          "X_COMMITTEE_COUNTS[0] is 2: it must be at most 1 with 100 active validators at genesis",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := params.MainnetConfig().Copy()
			cfg.XMaxCommitteeCountPerSlot = tt.maxCount
			cfg.XCommitteeCounts = tt.counts

			err := cfg.ValidateCommitteeCountsAtGenesis(tt.activeValidators)
			if tt.wantErr != "" {
				require.ErrorContains(t, tt.wantErr, err)
				return
			}

			require.NoError(t, err)
		})
	}
}
