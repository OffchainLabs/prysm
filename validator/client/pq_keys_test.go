package client

import (
	"context"
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	validatormock "github.com/OffchainLabs/prysm/v7/testing/validator-mock"
	"go.uber.org/mock/gomock"
	"google.golang.org/protobuf/types/known/emptypb"
)

// setPQForkEpoch schedules the PQ fork at `epoch` for the duration of the test.
func setPQForkEpoch(t *testing.T, epoch primitives.Epoch) {
	params.SetupTestConfigCleanup(t)
	config := params.BeaconConfig().Copy()
	config.PQForkEpoch = epoch
	params.OverrideBeaconConfig(config)
}

func TestIsPQSlot(t *testing.T) {
	t.Run("not scheduled", func(t *testing.T) {
		setPQForkEpoch(t, params.BeaconConfig().FarFutureEpoch)

		require.Equal(t, false, isPQSlot(0))
		require.Equal(t, false, isPQSlot(1_000_000))
	})

	t.Run("at genesis", func(t *testing.T) {
		setPQForkEpoch(t, 0)

		require.Equal(t, true, isPQSlot(0))
	})

	t.Run("after genesis", func(t *testing.T) {
		setPQForkEpoch(t, 2)
		forkSlot := 2 * params.BeaconConfig().SlotsPerEpoch

		require.Equal(t, false, isPQSlot(0))
		require.Equal(t, false, isPQSlot(forkSlot-1))
		require.Equal(t, true, isPQSlot(forkSlot))
		require.Equal(t, true, isPQSlot(forkSlot+1))
	})
}

func TestSubmitProposerPreferences(t *testing.T) {
	// signed returns signed proposer preferences of the proposal slot `slot`.
	signed := func(slot primitives.Slot) *ethpb.SignedProposerPreferences {
		return &ethpb.SignedProposerPreferences{Message: &ethpb.ProposerPreferences{ProposalSlot: slot}}
	}

	// slotsOf returns the proposal slots of `prefs`.
	slotsOf := func(prefs []*ethpb.SignedProposerPreferences) []primitives.Slot {
		slots := make([]primitives.Slot, 0, len(prefs))
		for _, pref := range prefs {
			slots = append(slots, pref.Message.ProposalSlot)
		}

		return slots
	}

	t.Run("before the fork only", func(t *testing.T) {
		setPQForkEpoch(t, 2)
		forkSlot := 2 * params.BeaconConfig().SlotsPerEpoch

		client := validatormock.NewMockValidatorClient(gomock.NewController(t))
		v := &validator{validatorClient: client}

		var submitted []primitives.Slot
		client.EXPECT().SubmitSignedProposerPreferences(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, request *ethpb.SubmitSignedProposerPreferencesRequest) (*emptypb.Empty, error) {
				submitted = slotsOf(request.SignedProposerPreferences)
				return &emptypb.Empty{}, nil
			},
		)

		require.NoError(t, v.submitProposerPreferences(t.Context(), []*ethpb.SignedProposerPreferences{signed(1), signed(forkSlot - 1)}))
		require.DeepEqual(t, []primitives.Slot{1, forkSlot - 1}, submitted)
	})

	t.Run("across the fork", func(t *testing.T) {
		setPQForkEpoch(t, 2)
		forkSlot := 2 * params.BeaconConfig().SlotsPerEpoch

		client := validatormock.NewMockValidatorClient(gomock.NewController(t))
		v := &validator{validatorClient: client}

		var submitted []primitives.Slot
		client.EXPECT().SubmitSignedProposerPreferences(gomock.Any(), gomock.Any()).DoAndReturn(
			func(_ context.Context, request *ethpb.SubmitSignedProposerPreferencesRequest) (*emptypb.Empty, error) {
				submitted = slotsOf(request.SignedProposerPreferences)
				return &emptypb.Empty{}, nil
			},
		)

		// The validator has no PQ beacon API client: submitting the preferences of the PQ fork fails.
		err := v.submitProposerPreferences(t.Context(), []*ethpb.SignedProposerPreferences{signed(forkSlot - 1), signed(forkSlot)})
		require.ErrorContains(t, "submit PQ proposer preferences", err)
		require.DeepEqual(t, []primitives.Slot{forkSlot - 1}, submitted)
	})

	t.Run("after the fork only", func(t *testing.T) {
		setPQForkEpoch(t, 0)

		// No call is expected on the BLS endpoint.
		client := validatormock.NewMockValidatorClient(gomock.NewController(t))
		v := &validator{validatorClient: client}

		err := v.submitProposerPreferences(t.Context(), []*ethpb.SignedProposerPreferences{signed(1)})
		require.ErrorContains(t, "submit PQ proposer preferences", err)
	})
}
