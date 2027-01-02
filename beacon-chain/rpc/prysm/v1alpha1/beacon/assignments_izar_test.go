package beacon

import (
	"testing"
	"time"

	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	mockstategen "github.com/OffchainLabs/prysm/v7/beacon-chain/state/stategen/mock"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestServer_ListAssignments_IzarOutsideTheAttestingSet(t *testing.T) {
	helpers.ClearCache()
	cfg := params.BeaconConfig()
	epoch := primitives.Epoch(2)
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(128, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = cfg.SlotsPerEpoch.Mul(uint64(epoch))
		s.AttestingSets[epoch] = &ethpb.AttestingSet{Epoch: epoch, Core: []primitives.ValidatorIndex{3, 40, 90}, Orbit: []primitives.ValidatorIndex{7, 41}, OrbitCandidateCount: 125}
		return nil
	})
	require.NoError(t, err)
	bs := &Server{
		GenesisTimeFetcher: &mock.ChainService{Genesis: time.Now().Add(-params.SlotsDuration(cfg.SlotsPerEpoch.Mul(uint64(epoch)), cfg))},
		ReplayerBuilder:    mockstategen.NewReplayerBuilder(mockstategen.WithMockState(st)),
	}

	res, err := bs.ListValidatorAssignments(t.Context(), &ethpb.ListValidatorAssignmentsRequest{
		QueryFilter: &ethpb.ListValidatorAssignmentsRequest_Epoch{Epoch: epoch},
		Indices:     []primitives.ValidatorIndex{40, 5},
	})
	require.NoError(t, err)
	require.Equal(t, 2, len(res.Assignments))

	want, err := helpers.CommitteeAssignments(t.Context(), st, epoch, []primitives.ValidatorIndex{40})
	require.NoError(t, err)
	inside := res.Assignments[0]
	require.Equal(t, primitives.ValidatorIndex(40), inside.ValidatorIndex)
	require.DeepEqual(t, want[40].Committee, inside.BeaconCommittees)
	require.Equal(t, want[40].AttesterSlot, inside.AttesterSlot)

	outside := res.Assignments[1]
	require.Equal(t, primitives.ValidatorIndex(5), outside.ValidatorIndex)
	require.Equal(t, 0, len(outside.BeaconCommittees))
	pubkey := st.PubkeyAtIndex(5)
	require.DeepEqual(t, pubkey[:], outside.PublicKey)
}
