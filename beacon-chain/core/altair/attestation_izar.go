package altair

import (
	"slices"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

// Spec: PARTICIPATION_FLAG_WEIGHTS and PARTICIPATION_FLAG_WEIGHTS_IZAR
func ParticipationFlagWeights(stateVersion int) (source, target, head uint64) {
	cfg := params.BeaconConfig()
	if stateVersion >= version.Izar {
		return cfg.TimelySourceWeightIzar, cfg.TimelyTargetWeight, cfg.TimelyHeadWeightIzar
	}
	return cfg.TimelySourceWeight, cfg.TimelyTargetWeight, cfg.TimelyHeadWeight
}

// Spec: get_attester_base_reward
func attesterBaseReward(set *ethpb.AttestingSet, index primitives.ValidatorIndex, baseReward uint64) uint64 {
	if set == nil {
		return baseReward
	}
	if _, ok := slices.BinarySearch(set.Orbit, index); !ok {
		return baseReward
	}
	return baseReward * set.OrbitCandidateCount / uint64(len(set.Orbit))
}
