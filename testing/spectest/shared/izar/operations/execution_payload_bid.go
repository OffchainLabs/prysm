package operations

import (
	"context"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	common "github.com/OffchainLabs/prysm/v7/testing/spectest/shared/common/operations"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/golang/snappy"
)

func RunExecutionPayloadBidTest(t *testing.T, config string) {
	runOperationCases(t, config, "execution_payload_bid", func(t *testing.T, folderPath string) {
		helpers.ClearCache()
		file, err := util.BazelFileBytes(folderPath, "execution_payload_bid.ssz_snappy")
		require.NoError(t, err)
		ssz, err := snappy.Decode(nil /* dst */, file)
		require.NoError(t, err, "Failed to decompress")
		signedBid := &ethpb.SignedExecutionPayloadBidIzar{}
		require.NoError(t, signedBid.UnmarshalSSZ(ssz))
		common.RunBlockOperationTest(t, folderPath, nil, sszToState, func(ctx context.Context, s state.BeaconState, _ interfaces.ReadOnlySignedBeaconBlock) (state.BeaconState, error) {
			proposerIndex, err := helpers.BeaconProposerIndex(ctx, s)
			if err != nil {
				return nil, err
			}
			wsb, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockIzar{Block: &ethpb.BeaconBlockIzar{
				Slot:          signedBid.Message.Slot,
				ProposerIndex: proposerIndex,
				ParentRoot:    signedBid.Message.ParentBlockRoot,
				Body:          &ethpb.BeaconBlockBodyIzar{SignedExecutionPayloadBid: signedBid},
			}})
			if err != nil {
				return nil, err
			}
			return s, gloas.ProcessExecutionPayloadBid(s, wsb.Block())
		})
	})
}
