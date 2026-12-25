package operations

import (
	"context"
	"path"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	common "github.com/OffchainLabs/prysm/v7/testing/spectest/shared/common/operations"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/utils"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/golang/snappy"
)

func RunExecutionPayloadBidTest(t *testing.T, config string) {
	require.NoError(t, utils.SetConfig(t, config))
	params.SetGenesisFork(t, params.BeaconConfig(), version.PQ)
	testFolders, testsFolderPath := utils.TestFolders(t, config, version.String(version.PQ), "operations/execution_payload_bid/pyspec_tests")
	if len(testFolders) == 0 {
		t.Fatalf("No test folders found for %s/%s/%s", config, version.String(version.PQ), "operations/execution_payload_bid/pyspec_tests")
	}
	for _, folder := range testFolders {
		t.Run(folder.Name(), func(t *testing.T) {
			helpers.ClearCache()
			folderPath := path.Join(testsFolderPath, folder.Name())
			file, err := util.BazelFileBytes(folderPath, "execution_payload_bid.ssz_snappy")
			require.NoError(t, err)
			ssz, err := snappy.Decode(nil /* dst */, file)
			require.NoError(t, err, "Failed to decompress")
			signedBid := &ethpb.SignedExecutionPayloadBidPQ{}
			require.NoError(t, signedBid.UnmarshalSSZ(ssz))
			common.RunBlockOperationTest(t, folderPath, nil, sszToState, func(ctx context.Context, s state.BeaconState, _ interfaces.ReadOnlySignedBeaconBlock) (state.BeaconState, error) {
				proposerIndex, err := helpers.BeaconProposerIndex(ctx, s)
				if err != nil {
					return nil, err
				}
				wsb, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockPQ{Block: &ethpb.BeaconBlockPQ{
					Slot:          signedBid.Message.Slot,
					ProposerIndex: proposerIndex,
					ParentRoot:    signedBid.Message.ParentBlockRoot,
					Body:          &ethpb.BeaconBlockBodyPQ{SignedExecutionPayloadBid: signedBid},
				}})
				if err != nil {
					return nil, err
				}
				return s, gloas.ProcessExecutionPayloadBid(s, wsb.Block())
			})
		})
	}
}
