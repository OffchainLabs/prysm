package operations

import (
	"context"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/requests"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	common "github.com/OffchainLabs/prysm/v7/testing/spectest/shared/common/operations"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/golang/snappy"
)

func runRequestTest(t *testing.T, config, handler string, operationFn func(context.Context, state.BeaconState, []byte) (state.BeaconState, error)) {
	runOperationCases(t, config, handler, func(t *testing.T, folderPath string) {
		file, err := util.BazelFileBytes(folderPath, handler+".ssz_snappy")
		require.NoError(t, err)
		ssz, err := snappy.Decode(nil /* dst */, file)
		require.NoError(t, err, "Failed to decompress")
		blk, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockIzar{Block: &ethpb.BeaconBlockIzar{Body: &ethpb.BeaconBlockBodyIzar{}}})
		require.NoError(t, err)
		common.RunBlockOperationTest(t, folderPath, blk, sszToState, func(ctx context.Context, s state.BeaconState, _ interfaces.ReadOnlySignedBeaconBlock) (state.BeaconState, error) {
			return operationFn(ctx, s, ssz)
		})
	})
}

func RunWithdrawalRequestTest(t *testing.T, config string) {
	runRequestTest(t, config, "withdrawal_request", func(ctx context.Context, s state.BeaconState, ssz []byte) (state.BeaconState, error) {
		request := &enginev1.WithdrawalRequest{}
		if err := request.UnmarshalSSZ(ssz); err != nil {
			return nil, err
		}
		return requests.ProcessWithdrawalRequests(ctx, s, []*enginev1.WithdrawalRequest{request})
	})
}

func RunConsolidationRequestTest(t *testing.T, config string) {
	runRequestTest(t, config, "consolidation_request", func(ctx context.Context, s state.BeaconState, ssz []byte) (state.BeaconState, error) {
		request := &enginev1.ConsolidationRequest{}
		if err := request.UnmarshalSSZ(ssz); err != nil {
			return nil, err
		}
		return s, requests.ProcessConsolidationRequests(ctx, s, []*enginev1.ConsolidationRequest{request})
	})
}

func RunBuilderDepositRequestTest(t *testing.T, config string) {
	runRequestTest(t, config, "builder_deposit_request", func(_ context.Context, s state.BeaconState, ssz []byte) (state.BeaconState, error) {
		request := &enginev1.BuilderDepositRequestIzar{}
		if err := request.UnmarshalSSZ(ssz); err != nil {
			return nil, err
		}
		return s, gloas.ProcessBuilderDepositRequestsIzar(s, []*enginev1.BuilderDepositRequestIzar{request})
	})
}

func RunBuilderExitRequestTest(t *testing.T, config string) {
	runRequestTest(t, config, "builder_exit_request", func(ctx context.Context, s state.BeaconState, ssz []byte) (state.BeaconState, error) {
		request := &enginev1.BuilderExitRequest{}
		if err := request.UnmarshalSSZ(ssz); err != nil {
			return nil, err
		}
		return s, gloas.ProcessBuilderExitRequests(ctx, s, []*enginev1.BuilderExitRequest{request})
	})
}
