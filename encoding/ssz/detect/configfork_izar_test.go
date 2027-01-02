package detect

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

func TestUnmarshalState_Izar(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	params.SetGenesisFork(t, cfg, version.Izar)
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(4, cfg.MinActivationBalance))
	require.NoError(t, err)
	require.NoError(t, st.SetFork(&ethpb.Fork{
		PreviousVersion: cfg.HezeForkVersion,
		CurrentVersion:  cfg.IzarForkVersion,
	}))
	want, err := st.HashTreeRoot(t.Context())
	require.NoError(t, err)
	marshaled, err := st.MarshalSSZ()
	require.NoError(t, err)

	vu, err := FromState(marshaled)
	require.NoError(t, err)
	require.Equal(t, version.Izar, vu.Fork)
	got, err := vu.UnmarshalBeaconState(marshaled)
	require.NoError(t, err)
	require.Equal(t, version.Izar, got.Version())
	root, err := got.HashTreeRoot(t.Context())
	require.NoError(t, err)
	require.Equal(t, want, root)
}

func TestUnmarshalBlock_Izar(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.IzarForkEpoch = 3
	cfg.InitializeForkSchedule()
	params.OverrideBeaconConfig(cfg)
	slot, err := slots.EpochStart(cfg.IzarForkEpoch)
	require.NoError(t, err)
	b := util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{})
	b.Block.Slot = slot
	signed, err := blocks.NewSignedBeaconBlock(b)
	require.NoError(t, err)
	want, err := signed.Block().HashTreeRoot()
	require.NoError(t, err)
	marshaled, err := signed.MarshalSSZ()
	require.NoError(t, err)

	got, err := slotFromBlock(marshaled)
	require.NoError(t, err)
	require.Equal(t, slot, got)

	vu, err := FromForkVersion(bytesutil.ToBytes4(cfg.IzarForkVersion))
	require.NoError(t, err)
	require.Equal(t, version.Izar, vu.Fork)
	full, err := vu.UnmarshalBeaconBlock(marshaled)
	require.NoError(t, err)
	require.Equal(t, version.Izar, full.Version())
	root, err := full.Block().HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, want, root)
	blinded, err := vu.UnmarshalBlindedBeaconBlock(marshaled)
	require.NoError(t, err)
	require.Equal(t, version.Izar, blinded.Version())

	b.Block.Slot = slot - 1
	before, err := b.MarshalSSZ()
	require.NoError(t, err)
	_, err = vu.UnmarshalBeaconBlock(before)
	require.ErrorIs(t, err, errBlockForkMismatch)
}

func TestSlotFromBlock_OffsetOutOfRange(t *testing.T) {
	_, err := slotFromBlock([]byte{0xff, 0xff, 0xff, 0x7f, 0, 0, 0, 0})
	require.ErrorIs(t, err, errIndexOutOfRange)
}
