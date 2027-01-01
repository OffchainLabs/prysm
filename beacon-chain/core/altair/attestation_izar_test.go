package altair

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestParticipationFlagWeights(t *testing.T) {
	source, target, head := ParticipationFlagWeights(version.Heze)
	require.Equal(t, uint64(14), source)
	require.Equal(t, uint64(26), target)
	require.Equal(t, uint64(14), head)

	source, target, head = ParticipationFlagWeights(version.Izar)
	require.Equal(t, uint64(15), source)
	require.Equal(t, uint64(26), target)
	require.Equal(t, uint64(15), head)
}

func TestAttesterBaseReward(t *testing.T) {
	set := &ethpb.AttestingSet{
		Core:                []primitives.ValidatorIndex{1, 2, 3},
		Orbit:               []primitives.ValidatorIndex{5, 9},
		OrbitCandidateCount: 7,
	}
	require.Equal(t, uint64(1000), attesterBaseReward(nil, 5, 1000))
	require.Equal(t, uint64(1000), attesterBaseReward(set, 2, 1000))
	require.Equal(t, uint64(1000), attesterBaseReward(set, 6, 1000))
	require.Equal(t, uint64(3500), attesterBaseReward(set, 5, 1000))
	require.Equal(t, uint64(3500), attesterBaseReward(set, 9, 1000))
}
