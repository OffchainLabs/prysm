package sync_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
)

func TestStateFieldOffsets(t *testing.T) {
	newStates := map[int]func() (state.BeaconState, error){
		version.Phase0:    func() (state.BeaconState, error) { return util.NewBeaconState() },
		version.Altair:    func() (state.BeaconState, error) { return util.NewBeaconStateAltair() },
		version.Bellatrix: func() (state.BeaconState, error) { return util.NewBeaconStateBellatrix() },
		version.Capella:   func() (state.BeaconState, error) { return util.NewBeaconStateCapella() },
		version.Deneb:     func() (state.BeaconState, error) { return util.NewBeaconStateDeneb() },
		version.Electra:   func() (state.BeaconState, error) { return util.NewBeaconStateElectra() },
		version.Fulu:      func() (state.BeaconState, error) { return util.NewBeaconStateFulu() },
	}
	for v, newState := range newStates {
		t.Run(version.String(v), func(t *testing.T) {
			st, err := newState()
			require.NoError(t, err)
			require.Equal(t, v, st.Version())
			root := make([]byte, 32)
			for i := range root {
				root[i] = byte(i + 1)
			}
			cp := &ethpb.Checkpoint{Epoch: 0x0102030405, Root: root}
			require.NoError(t, st.SetFinalizedCheckpoint(cp))
			require.NoError(t, st.SetJustificationBits([]byte{0xff}))
			require.NoError(t, st.SetCurrentJustifiedCheckpoint(&ethpb.Checkpoint{Epoch: 7, Root: make([]byte, 32)}))
			require.NoError(t, st.SetLatestBlockHeader(&ethpb.BeaconBlockHeader{
				Slot: 0x0a0b0c0d, ParentRoot: make([]byte, 32), StateRoot: make([]byte, 32), BodyRoot: make([]byte, 32),
			}))
			b, err := st.MarshalSSZ()
			require.NoError(t, err)

			slot, err := stateHeaderSlot(b)
			require.NoError(t, err)
			require.Equal(t, primitives.Slot(0x0a0b0c0d), slot)
			got, err := stateFinalized(b)
			require.NoError(t, err)
			require.DeepEqual(t, cp, got)
		})
	}
}
