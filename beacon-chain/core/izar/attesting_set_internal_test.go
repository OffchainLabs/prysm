package izar

import (
	"slices"
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestTopCandidates_MatchesFullRanking(t *testing.T) {
	seed := [32]byte{1, 2, 3}
	candidates := make([]candidate, 200)
	for i := range candidates {
		candidates[i] = candidate{index: primitives.ValidatorIndex(i), balance: uint64(32 + 32*(i%5))}
	}
	ranked := slices.Clone(candidates)
	rankCandidates(seed, ranked)

	for _, size := range []uint64{0, 1, 39, 40, 41, 120, 200, 300} {
		got := topCandidates(seed, slices.Clone(candidates), size)
		require.DeepEqual(t, ranked[:min(size, uint64(len(ranked)))], got)
	}
}

func TestRankCandidates_OrdersByBalanceThenTiebreak(t *testing.T) {
	candidates := []candidate{{index: 0, balance: 32}, {index: 1, balance: 64}, {index: 2, balance: 32}, {index: 3, balance: 64}}
	rankCandidates([32]byte{7}, candidates)

	require.Equal(t, uint64(64), candidates[0].balance)
	require.Equal(t, uint64(64), candidates[1].balance)
	require.Equal(t, true, candidates[0].tiebreak < candidates[1].tiebreak)
	require.Equal(t, true, candidates[2].tiebreak < candidates[3].tiebreak)
}
