package fork

import (
	"fmt"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/utils"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func init() {
	transition.SkipSlotCache.Disable()
}

type transitionMeta struct {
	ForkEpoch   int  `json:"fork_epoch"`
	ForkBlock   *int `json:"fork_block"`
	BlocksCount int  `json:"blocks_count"`
}

func RunForkTransitionTest(t *testing.T, config string) {
	runCases(t, config, "transition/core/pyspec_tests", func(t *testing.T, casePath string) {
		file, err := util.BazelFileBytes(casePath, "meta.yaml")
		require.NoError(t, err)
		meta := &transitionMeta{}
		require.NoError(t, utils.UnmarshalYaml(file, meta), "Failed to Unmarshal")

		bc := params.BeaconConfig().Copy()
		bc.FuluForkEpoch = 0
		bc.GloasForkEpoch = 0
		bc.HezeForkEpoch = 0
		bc.IzarForkEpoch = primitives.Epoch(meta.ForkEpoch)
		params.OverrideBeaconConfig(bc)

		pre := &ethpb.BeaconStateHeze{}
		require.NoError(t, pre.UnmarshalSSZ(readSSZ(t, casePath, "pre.ssz_snappy")), "Failed to unmarshal")
		var st state.BeaconState
		st, err = state_native.New(pre)
		require.NoError(t, err)

		preForkBlocks := 0
		if meta.ForkBlock != nil {
			preForkBlocks = *meta.ForkBlock + 1
		}
		var transitionErr error
		for i := range meta.BlocksCount {
			ssz := readSSZ(t, casePath, fmt.Sprintf("blocks_%d.ssz_snappy", i))
			var wsb interfaces.ReadOnlySignedBeaconBlock
			if i < preForkBlocks {
				block := &ethpb.SignedBeaconBlockHeze{}
				require.NoError(t, block.UnmarshalSSZ(ssz), "Failed to unmarshal")
				wsb, err = blocks.NewSignedBeaconBlock(block)
			} else {
				block := &ethpb.SignedBeaconBlockIzar{}
				require.NoError(t, block.UnmarshalSSZ(ssz), "Failed to unmarshal")
				wsb, err = blocks.NewSignedBeaconBlock(block)
			}
			require.NoError(t, err)
			processed, err := transition.ExecuteStateTransition(t.Context(), st, wsb)
			if err != nil {
				if i != meta.BlocksCount-1 {
					t.Fatalf("Only the last block may fail, block %d failed: %v", i, err)
				}
				transitionErr = err
				break
			}
			st = processed
		}

		if _, err := util.BazelFileBytes(casePath, "post.ssz_snappy"); err != nil {
			if transitionErr == nil {
				t.Fatal("Did not fail when expected")
			}
			t.Logf("Expected failure; failure reason = %v", transitionErr)
			return
		}
		require.NoError(t, transitionErr)

		expected := &ethpb.BeaconStateIzar{}
		require.NoError(t, expected.UnmarshalSSZ(readSSZ(t, casePath, "post.ssz_snappy")), "Failed to unmarshal")
		require.DeepSSZEqual(t, expected, st.ToContainerUnsafe(), "Did not get expected post state")
	})
}
