package confirmation

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestIsFullValidatorSetCovered(t *testing.T) {
	spe := primitives.Slot(params.BeaconConfig().SlotsPerEpoch)

	// Full epoch covered: slot 0 to slot 31 (32 slots = 1 epoch)
	require.Equal(t, true, IsFullValidatorSetCovered(0, spe-1))

	// Full epoch covered: slot 5 to slot 36 (covers all of epoch 1: slots 32-36+)
	// Actually need slots 5..36 to cover a full epoch. Epoch 0 is 0-31, epoch 1 is 32-63.
	// Slots 5..36 covers epoch 0 slots 5-31 (27 slots) + epoch 1 slots 32-36 (5 slots).
	// start_full_epoch = epoch_at(5 + 31) = epoch_at(36) = 1
	// end_full_epoch = epoch_at(37) = 1
	// 1 < 1 = false. Not covered.
	require.Equal(t, false, IsFullValidatorSetCovered(5, 36))

	// Slots 5..63 covers full epoch 1 (32-63)
	// start_full_epoch = epoch_at(5 + 31) = epoch_at(36) = 1
	// end_full_epoch = epoch_at(64) = 2
	// 1 < 2 = true
	require.Equal(t, true, IsFullValidatorSetCovered(5, spe*2-1))

	// Single slot: never covers
	require.Equal(t, false, IsFullValidatorSetCovered(0, 0))

	// Almost full epoch: 31 slots
	require.Equal(t, false, IsFullValidatorSetCovered(0, spe-2))
}

func TestComputeAdversarialWeight(t *testing.T) {
	spe := primitives.Slot(params.BeaconConfig().SlotsPerEpoch)
	totalBalance := uint64(320_000)

	// Full epoch, no equivocations: max_adversarial = total * 25 / 100 = 80000
	result := ComputeAdversarialWeight(perSlotWeigher(totalBalance), 0, 0, spe-1)
	require.Equal(t, uint64(80000), result)

	// With equivocation: subtract equivocation score
	result = ComputeAdversarialWeight(perSlotWeigher(totalBalance), 10000, 0, spe-1)
	require.Equal(t, uint64(70000), result)

	// Equivocation exceeds adversarial: returns 0
	result = ComputeAdversarialWeight(perSlotWeigher(totalBalance), 100000, 0, spe-1)
	require.Equal(t, uint64(0), result)

	// start > end: max_weight = 0, so adversarial = 0
	result = ComputeAdversarialWeight(perSlotWeigher(totalBalance), 0, 5, 3)
	require.Equal(t, uint64(0), result)
}

func TestComputeProposerScore(t *testing.T) {
	spe := uint64(params.BeaconConfig().SlotsPerEpoch)
	boost := params.BeaconConfig().ProposerScoreBoost
	totalBalance := uint64(320_000)

	// committee_weight = 320000 / 32 = 10000
	// proposer_score = 10000 * 40 / 100 = 4000
	expected := (totalBalance / spe) * boost / 100
	require.Equal(t, expected, ComputeProposerScore(totalBalance))

	// Zero balance
	require.Equal(t, uint64(0), ComputeProposerScore(0))
}
