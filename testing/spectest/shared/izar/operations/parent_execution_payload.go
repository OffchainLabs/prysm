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

func RunParentExecutionPayloadTest(t *testing.T, config string) {
	runOperationCases(t, config, "parent_execution_payload", func(t *testing.T, folderPath string) {
		helpers.ClearCache()
		file, err := util.BazelFileBytes(folderPath, "block.ssz_snappy")
		require.NoError(t, err)
		ssz, err := snappy.Decode(nil /* dst */, file)
		require.NoError(t, err, "Failed to decompress")
		block := &ethpb.BeaconBlockIzar{}
		require.NoError(t, block.UnmarshalSSZ(ssz))
		blk, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockIzar{Block: block})
		require.NoError(t, err)
		common.RunBlockOperationTest(t, folderPath, blk, sszToState, func(ctx context.Context, s state.BeaconState, b interfaces.ReadOnlySignedBeaconBlock) (state.BeaconState, error) {
			return s, gloas.ProcessParentExecutionPayloadIzar(ctx, s, b.Block())
		})
	})
}
