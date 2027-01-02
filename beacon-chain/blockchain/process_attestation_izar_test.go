package blockchain

import (
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/pkg/errors"
)

const izarTestForkEpoch = primitives.Epoch(4)

func scheduleIzar(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.IzarForkEpoch = izarTestForkEpoch
	cfg.InitializeForkSchedule()
	params.OverrideBeaconConfig(cfg)
}

func genesisForEpoch(epoch primitives.Epoch) time.Time {
	cfg := params.BeaconConfig()
	return time.Now().Add(-params.SlotsDuration(cfg.SlotsPerEpoch.Mul(uint64(epoch)), cfg))
}

func izarBlock(t *testing.T, slot primitives.Slot, parentRoot [32]byte) (interfaces.SignedBeaconBlock, [32]byte) {
	b := util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{})
	b.Block.Slot = slot
	b.Block.ParentRoot = parentRoot[:]
	wsb, err := consensusblocks.NewSignedBeaconBlock(b)
	require.NoError(t, err)
	root, err := b.Block.HashTreeRoot()
	require.NoError(t, err)
	return wsb, root
}

func TestTargetBeforeIzar(t *testing.T) {
	scheduleIzar(t)
	tests := []struct {
		name   string
		target primitives.Epoch
		clock  primitives.Epoch
		want   bool
	}{
		{name: "before the fork", target: izarTestForkEpoch - 1, clock: izarTestForkEpoch - 1, want: false},
		{name: "old target at the fork epoch", target: izarTestForkEpoch - 1, clock: izarTestForkEpoch, want: true},
		{name: "fork epoch target", target: izarTestForkEpoch, clock: izarTestForkEpoch, want: false},
		{name: "later target", target: izarTestForkEpoch + 1, clock: izarTestForkEpoch + 1, want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &Service{genesisTime: genesisForEpoch(tt.clock)}
			require.Equal(t, tt.want, s.targetBeforeIzar(tt.target))
		})
	}
}

func TestOnAttestation_TargetBeforeIzar(t *testing.T) {
	scheduleIzar(t)
	service, tr := minimalTestService(t)
	att := util.HydrateAttestation(&ethpb.Attestation{Data: &ethpb.AttestationData{
		Slot:   params.BeaconConfig().SlotsPerEpoch.Mul(uint64(izarTestForkEpoch - 1)),
		Target: &ethpb.Checkpoint{Epoch: izarTestForkEpoch - 1},
	}})

	service.genesisTime = genesisForEpoch(izarTestForkEpoch - 1)
	err := service.OnAttestation(tr.ctx, att, 0)
	require.NotNil(t, err)
	require.Equal(t, false, errors.Is(err, errTargetBeforeIzar))

	service.genesisTime = genesisForEpoch(izarTestForkEpoch)
	require.ErrorIs(t, service.OnAttestation(tr.ctx, att, 0), errTargetBeforeIzar)
}

func TestHandleBlockAttestations_SkipsTargetsBeforeIzar(t *testing.T) {
	scheduleIzar(t)
	service, tr := minimalTestService(t)
	service.genesisTime = genesisForEpoch(izarTestForkEpoch)

	b := util.NewBeaconBlock()
	b.Block.Body.Attestations = []*ethpb.Attestation{util.HydrateAttestation(&ethpb.Attestation{Data: &ethpb.AttestationData{
		Target: &ethpb.Checkpoint{Epoch: izarTestForkEpoch - 1},
	}})}
	wsb, err := consensusblocks.NewSignedBeaconBlock(b)
	require.NoError(t, err)

	// The committees are never read, so the missing state is not touched.
	require.NoError(t, service.handleBlockAttestations(tr.ctx, wsb.Block(), nil))
	require.Equal(t, 0, len(service.cfg.AttPool.BlockAttestations()))
}

func TestIzarBlock_RemovedFieldsAreNotRead(t *testing.T) {
	service, tr := minimalTestService(t)
	wsb, _ := izarBlock(t, 1, [32]byte{})

	require.NoError(t, service.handleBlockPayloadAttestations(tr.ctx, wsb.Block(), nil))
	require.NoError(t, service.markIncludedBlockBLSToExecChanges(wsb.Block()))
	require.NoError(t, logStateTransitionData(wsb.Block()))
}

func TestSaveOrphanedOperations_IzarBlock(t *testing.T) {
	service, tr := minimalTestService(t)
	ctx := tr.ctx
	service.genesisTime = time.Now()

	genesis, genesisRoot := izarBlock(t, 0, [32]byte{})
	b := util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{})
	b.Block.Slot = 1
	b.Block.ParentRoot = genesisRoot[:]
	b.Block.Body.Attestations = []*ethpb.AttestationIzar{{
		AggregationBits: bitfield.Bitlist{0b11},
		Data:            util.HydrateAttestationData(&ethpb.AttestationData{}),
		Signatures:      [][]byte{make([]byte, fieldparams.XMSSSignatureLength)},
		CommitteeBits:   primitives.NewAttestationCommitteeBits(),
	}}
	orphaned, err := consensusblocks.NewSignedBeaconBlock(b)
	require.NoError(t, err)
	orphanedRoot, err := b.Block.HashTreeRoot()
	require.NoError(t, err)
	head, headRoot := izarBlock(t, 2, genesisRoot)
	cp := &ethpb.Checkpoint{Root: params.BeaconConfig().ZeroHash[:]}
	for _, b := range []interfaces.SignedBeaconBlock{genesis, orphaned, head} {
		root, err := b.Block().HashTreeRoot()
		require.NoError(t, err)
		st, roblock, err := prepareForkchoiceState(ctx, b.Block().Slot(), root, b.Block().ParentRoot(), [32]byte{}, cp, cp)
		require.NoError(t, err)
		require.NoError(t, service.cfg.ForkChoiceStore.InsertNode(ctx, st, roblock))
		require.NoError(t, service.cfg.BeaconDB.SaveBlock(ctx, b))
	}

	require.NoError(t, service.saveOrphanedOperations(ctx, orphanedRoot, headRoot))
	require.Equal(t, 0, len(service.cfg.AttPool.BlockAttestations()))
}
