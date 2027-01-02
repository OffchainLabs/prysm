package sanity

import (
	"strconv"
	"strings"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func RunSlotProcessingTests(t *testing.T, config string) {
	runCases(t, config, "sanity/slots/pyspec_tests", func(t *testing.T, casePath string) {
		st := readState(t, casePath, "pre.ssz_snappy")

		file, err := util.BazelFileBytes(casePath, "slots.yaml")
		require.NoError(t, err)
		slotsCount, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(string(file)), "\n..."), 10, 64)
		require.NoError(t, err)

		post, err := transition.ProcessSlots(t.Context(), st, st.Slot().Add(slotsCount))
		require.NoError(t, err)
		require.DeepSSZEqual(t, post.ToContainerUnsafe(), readState(t, casePath, "post.ssz_snappy").ToContainerUnsafe(), "Did not receive expected post state")
	})
}
