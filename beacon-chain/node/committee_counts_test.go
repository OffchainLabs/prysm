package node

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestValidateGenesisCommitteeCounts(t *testing.T) {
	// Minimal preset: 8 slots per epoch, 4 validators per committee. 32 validators per committee per slot.
	const activeValidators = 64

	tests := []struct {
		name    string
		counts  []uint64
		wantErr string
	}{
		{
			name: "empty",
		},
		{
			name:   "within the bound",
			counts: []uint64{2, 1},
		},
		{
			name:    "above the bound",
			counts:  []uint64{4, 2, 1},
			wantErr: "X_COMMITTEE_COUNTS[0] is 4: it must be at most 2 with 64 active validators at genesis",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params.SetupTestConfigCleanup(t)
			cfg := params.MinimalSpecConfig().Copy()
			cfg.XMaxCommitteeCountPerSlot = 16
			cfg.XCommitteeCounts = tt.counts
			params.OverrideBeaconConfig(cfg)

			genesisState, _ := util.DeterministicGenesisState(t, activeValidators)

			err := validateGenesisCommitteeCounts(t.Context(), genesisState)
			if tt.wantErr != "" {
				require.ErrorContains(t, tt.wantErr, err)
				return
			}

			require.NoError(t, err)
		})
	}
}
