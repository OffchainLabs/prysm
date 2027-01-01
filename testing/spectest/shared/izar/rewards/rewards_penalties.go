package rewards

import (
	"encoding/binary"
	"path"
	"strings"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/spectest/utils"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/golang/snappy"
)

func RunPrecomputeRewardsAndPenaltiesTests(t *testing.T, config string) {
	require.NoError(t, utils.SetConfig(t, config))

	base := params.BeaconConfig().Copy()
	defer params.OverrideBeaconConfig(base)
	_, rewardsPath := utils.TestFolders(t, config, version.String(version.Izar), "rewards")
	handlers, err := util.BazelListDirectories(rewardsPath)
	require.NoError(t, err)
	if len(handlers) == 0 {
		t.Fatalf("No test folders found for %s/%s/rewards", config, version.String(version.Izar))
	}
	for _, handler := range handlers {
		testFolders, testsFolderPath := utils.TestFolders(t, config, version.String(version.Izar), "rewards/"+handler+"/pyspec_tests")
		for _, folder := range testFolders {
			t.Run(handler+"/"+folder.Name(), func(t *testing.T) {
				folderPath := path.Join(testsFolderPath, folder.Name())
				params.OverrideBeaconConfig(utils.CaseConfig(t, base, folderPath))
				helpers.ClearCache()
				runPrecomputeRewardsAndPenaltiesTest(t, folderPath)
			})
		}
	}
}

func runPrecomputeRewardsAndPenaltiesTest(t *testing.T, testFolderPath string) {
	preFile, err := util.BazelFileBytes(path.Join(testFolderPath, "pre.ssz_snappy"))
	require.NoError(t, err)
	preSSZ, err := snappy.Decode(nil, preFile)
	require.NoError(t, err)
	base := &ethpb.BeaconStateIzar{}
	require.NoError(t, base.UnmarshalSSZ(preSSZ))
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)

	vp, bp, err := electra.InitializePrecomputeValidators(t.Context(), st)
	require.NoError(t, err)
	vp, bp, err = electra.ProcessEpochParticipation(t.Context(), st, bp, vp)
	require.NoError(t, err)
	deltas, err := electra.AttestationsDelta(st, bp, vp)
	require.NoError(t, err)
	rewards := make([]uint64, len(deltas))
	penalties := make([]uint64, len(deltas))
	for i, d := range deltas {
		rewards[i] = d.HeadReward + d.SourceReward + d.TargetReward
		penalties[i] = d.SourcePenalty + d.TargetPenalty + d.InactivityPenalty
	}

	files, err := util.BazelListFiles(testFolderPath)
	require.NoError(t, err)
	wantRewards := make([]uint64, len(deltas))
	wantPenalties := make([]uint64, len(deltas))
	found := 0
	for _, file := range files {
		if !strings.Contains(file, "deltas") {
			continue
		}
		found++
		deltaFile, err := util.BazelFileBytes(path.Join(testFolderPath, file))
		require.NoError(t, err)
		buf, err := snappy.Decode(nil, deltaFile)
		require.NoError(t, err)
		// A deltas file holds the offsets of two lists, rewards then penalties, each of one uint64 per validator.
		require.Equal(t, 8+16*len(deltas), len(buf))
		for i := range deltas {
			wantRewards[i] += binary.LittleEndian.Uint64(buf[8+8*i:])
			wantPenalties[i] += binary.LittleEndian.Uint64(buf[8+8*len(deltas)+8*i:])
		}
	}
	require.NotEqual(t, 0, found, "No delta files")
	require.DeepEqual(t, wantRewards, rewards)
	require.DeepEqual(t, wantPenalties, penalties)
}
