package blockchain

import (
	"bytes"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/slashings"
	slashingsmock "github.com/OffchainLabs/prysm/v7/beacon-chain/operations/slashings/mock"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	xmsstest "github.com/OffchainLabs/prysm/v7/crypto/xmss/testing"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

func izarBlockWithProposerSlashing(t *testing.T, slot primitives.Slot, parentRoot [32]byte, slashing *ethpb.ProposerSlashingIzar) (interfaces.SignedBeaconBlock, [32]byte) {
	b := util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{})
	b.Block.Slot = slot
	b.Block.ParentRoot = parentRoot[:]
	b.Block.Body.ProposerSlashings = []*ethpb.ProposerSlashingIzar{slashing}
	wsb, err := consensusblocks.NewSignedBeaconBlock(b)
	require.NoError(t, err)
	root, err := b.Block.HashTreeRoot()
	require.NoError(t, err)
	return wsb, root
}

func TestSaveOrphanedOperations_IzarProposerSlashings(t *testing.T) {
	service, tr := minimalTestService(t)
	ctx := tr.ctx
	service.genesisTime = time.Now()
	pool := &slashingsmock.PoolMock{}
	service.cfg.SlashingPool = pool
	st, err := util.NewBeaconStateIzar()
	require.NoError(t, err)
	service.head = &head{state: st}

	header := func(body byte) *ethpb.SignedBeaconBlockHeaderIzar {
		return &ethpb.SignedBeaconBlockHeaderIzar{
			Header: &ethpb.BeaconBlockHeader{
				ProposerIndex: 3,
				ParentRoot:    make([]byte, fieldparams.RootLength),
				StateRoot:     make([]byte, fieldparams.RootLength),
				BodyRoot:      bytes.Repeat([]byte{body}, fieldparams.RootLength),
			},
			Signature: make([]byte, fieldparams.XMSSSignatureLength),
		}
	}
	slashing := &ethpb.ProposerSlashingIzar{Header_1: header(1), Header_2: header(2)}
	genesis, genesisRoot := izarBlock(t, 0, [32]byte{})
	orphaned, orphanedRoot := izarBlockWithProposerSlashing(t, 1, genesisRoot, slashing)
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
	require.Equal(t, 1, len(pool.PendingPropSlashingsIzar))
	require.DeepSSZEqual(t, slashing, pool.PendingPropSlashingsIzar[0])
	require.Equal(t, 0, len(pool.PendingPropSlashings))
}

func TestPrunePostBlockOperationPools_IzarProposerSlashings(t *testing.T) {
	service, tr := minimalTestService(t)
	ctx := tr.ctx
	pool := slashings.NewPool()
	service.cfg.SlashingPool = pool

	key := xmsstest.NewKey(t, 1)
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(8, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = 9
		for _, v := range s.Validators {
			v.PublicKey = key.Pubkey
		}
		return nil
	})
	require.NoError(t, err)
	sign := func(body byte) *ethpb.SignedBeaconBlockHeaderIzar {
		header := &ethpb.BeaconBlockHeader{
			Slot:          5,
			ProposerIndex: 3,
			ParentRoot:    make([]byte, fieldparams.RootLength),
			StateRoot:     make([]byte, fieldparams.RootLength),
			BodyRoot:      bytes.Repeat([]byte{body}, fieldparams.RootLength),
		}
		domain, err := signing.Domain(st.Fork(), slots.ToEpoch(header.Slot), params.BeaconConfig().DomainBeaconProposer, st.GenesisValidatorsRoot())
		require.NoError(t, err)
		signingRoot, err := signing.ComputeSigningRoot(header, domain)
		require.NoError(t, err)
		return &ethpb.SignedBeaconBlockHeaderIzar{Header: header, Signature: key.Sign(t, signingRoot)}
	}
	slashing := &ethpb.ProposerSlashingIzar{Header_1: sign(1), Header_2: sign(2)}
	require.NoError(t, pool.InsertProposerSlashingIzar(ctx, st, slashing))
	blk, root := izarBlockWithProposerSlashing(t, 10, [32]byte{}, slashing)

	service.head = &head{root: [32]byte{'o', 't', 'h', 'e', 'r'}}
	require.NoError(t, service.prunePostBlockOperationPools(ctx, blk, root))
	require.Equal(t, 1, len(pool.PendingProposerSlashingsIzar(ctx, st, true)))

	service.head = &head{root: root}
	require.NoError(t, service.prunePostBlockOperationPools(ctx, blk, root))
	require.Equal(t, 0, len(pool.PendingProposerSlashingsIzar(ctx, st, true)))
	require.ErrorContains(t, "validator at index 3 cannot be slashed", pool.InsertProposerSlashingIzar(ctx, st, slashing))
}
