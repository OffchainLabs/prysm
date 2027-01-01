package operations

import (
	"context"
	"path"
	"testing"

	coreblocks "github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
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

func runSlashingTest(t *testing.T, config, handler string, bodyWithSlashing func([]byte) (*ethpb.BeaconBlockBodyIzar, error), operationFn common.BlockOperation) {
	require.NoError(t, utils.SetConfig(t, config))

	base := params.BeaconConfig().Copy()
	defer params.OverrideBeaconConfig(base)
	testPath := "operations/" + handler + "/pyspec_tests"
	testFolders, testsFolderPath := utils.TestFolders(t, config, version.String(version.Izar), testPath)
	if len(testFolders) == 0 {
		t.Fatalf("No test folders found for %s/%s/%s", config, version.String(version.Izar), testPath)
	}
	for _, folder := range testFolders {
		t.Run(folder.Name(), func(t *testing.T) {
			folderPath := path.Join(testsFolderPath, folder.Name())
			params.OverrideBeaconConfig(utils.CaseConfig(t, base, folderPath))
			file, err := util.BazelFileBytes(folderPath, handler+".ssz_snappy")
			require.NoError(t, err)
			ssz, err := snappy.Decode(nil /* dst */, file)
			require.NoError(t, err, "Failed to decompress")
			body, err := bodyWithSlashing(ssz)
			require.NoError(t, err)
			blk, err := blocks.NewSignedBeaconBlock(&ethpb.SignedBeaconBlockIzar{Block: &ethpb.BeaconBlockIzar{Body: body}})
			require.NoError(t, err)
			common.RunBlockOperationTest(t, folderPath, blk, sszToState, operationFn)
		})
	}
}

func RunProposerSlashingTest(t *testing.T, config string) {
	body := func(ssz []byte) (*ethpb.BeaconBlockBodyIzar, error) {
		slashing := &ethpb.ProposerSlashingIzar{}
		if err := slashing.UnmarshalSSZ(ssz); err != nil {
			return nil, err
		}
		return &ethpb.BeaconBlockBodyIzar{ProposerSlashings: []*ethpb.ProposerSlashingIzar{slashing}}, nil
	}
	runSlashingTest(t, config, "proposer_slashing", body, func(ctx context.Context, s state.BeaconState, b interfaces.ReadOnlySignedBeaconBlock) (state.BeaconState, error) {
		slashings, err := b.Block().Body().ProposerSlashingsIzar()
		if err != nil {
			return nil, err
		}
		return coreblocks.ProcessProposerSlashingsIzar(ctx, s, slashings)
	})
}

func RunAttesterSlashingTest(t *testing.T, config string) {
	body := func(ssz []byte) (*ethpb.BeaconBlockBodyIzar, error) {
		slashing := &ethpb.AttesterSlashingIzar{}
		if err := slashing.UnmarshalSSZ(ssz); err != nil {
			return nil, err
		}
		return &ethpb.BeaconBlockBodyIzar{AttesterSlashings: []*ethpb.AttesterSlashingIzar{slashing}}, nil
	}
	runSlashingTest(t, config, "attester_slashing", body, func(ctx context.Context, s state.BeaconState, b interfaces.ReadOnlySignedBeaconBlock) (state.BeaconState, error) {
		return coreblocks.ProcessAttesterSlashings(ctx, s, b.Block().Body().AttesterSlashings(), nil /* post-Electra */)
	})
}
