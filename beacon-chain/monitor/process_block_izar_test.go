package monitor

import (
	"bytes"
	"testing"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	logTest "github.com/sirupsen/logrus/hooks/test"
)

func TestProcessSlashings_Izar(t *testing.T) {
	hook := logTest.NewGlobal()
	s := setupService(t)
	header := func(proposer primitives.ValidatorIndex, body byte) *ethpb.SignedBeaconBlockHeaderIzar {
		return &ethpb.SignedBeaconBlockHeaderIzar{
			Header: &ethpb.BeaconBlockHeader{
				ProposerIndex: proposer,
				Slot:          5,
				ParentRoot:    make([]byte, fieldparams.RootLength),
				StateRoot:     make([]byte, fieldparams.RootLength),
				BodyRoot:      bytes.Repeat([]byte{body}, fieldparams.RootLength),
			},
			Signature: make([]byte, fieldparams.XMSSSignatureLength),
		}
	}
	b := util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{})
	b.Block.Slot = 9
	b.Block.Body.ProposerSlashings = []*ethpb.ProposerSlashingIzar{
		{Header_1: header(2, 1), Header_2: header(2, 2)},
		{Header_1: header(3, 1), Header_2: header(3, 2)},
	}
	wsb, err := blocks.NewSignedBeaconBlock(b)
	require.NoError(t, err)

	s.processSlashings(wsb.Block())
	require.LogsContain(t, hook, "\"Proposer slashing was included\" bodyRoot1=0x010101010101... bodyRoot2=0x020202020202... package=beacon-chain/monitor proposerIndex=2 slashingSlot=5 slot=9")
	require.LogsDoNotContain(t, hook, "proposerIndex=3")
}

func TestSyncCommittee_IzarIsSkipped(t *testing.T) {
	hook := logTest.NewGlobal()
	s := setupService(t)
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(16, 32_000_000_000))
	require.NoError(t, err)
	wsb, err := blocks.NewSignedBeaconBlock(util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{}))
	require.NoError(t, err)

	s.updateSyncCommitteeTrackedVals(st)
	require.Equal(t, 0, len(s.trackedSyncCommitteeIndices))
	s.processSyncAggregate(st, wsb.Block())
	require.LogsDoNotContain(t, hook, "Sync committee assignments will not be reported")
	require.LogsDoNotContain(t, hook, "Could not get SyncAggregate")
}
