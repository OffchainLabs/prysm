package operations

import (
	"context"
	"path"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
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

func RunRandaoTest(t *testing.T, config string) {
	require.NoError(t, utils.SetConfig(t, config))
	testFolders, testsFolderPath := utils.TestFolders(t, config, version.String(version.Izar), "operations/randao/pyspec_tests")
	if len(testFolders) == 0 {
		t.Fatalf("No test folders found for %s/%s/%s", config, version.String(version.Izar), "operations/randao/pyspec_tests")
	}
	for _, folder := range testFolders {
		t.Run(folder.Name(), func(t *testing.T) {
			folderPath := path.Join(testsFolderPath, folder.Name())
			file, err := util.BazelFileBytes(folderPath, "body.ssz_snappy")
			require.NoError(t, err)
			ssz, err := snappy.Decode(nil /* dst */, file)
			require.NoError(t, err, "Failed to decompress")
			body := &ethpb.BeaconBlockBodyIzar{}
			require.NoError(t, body.UnmarshalSSZ(ssz))
			blk, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockIzar{Block: &ethpb.BeaconBlockIzar{Body: body}})
			require.NoError(t, err)
			common.RunBlockOperationTest(t, folderPath, blk, sszToState, func(ctx context.Context, s state.BeaconState, b interfaces.ReadOnlySignedBeaconBlock) (state.BeaconState, error) {
				if err := izar.VerifyRandaoReveal(ctx, s, b.Block().Body()); err != nil {
					return nil, err
				}
				return s, izar.ProcessRandaoNoVerify(s, b.Block().Body())
			})
		})
	}
}
