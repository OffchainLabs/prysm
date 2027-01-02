package doublylinkedtree

import (
	"context"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	forkchoicetypes "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	forkchoice2 "github.com/OffchainLabs/prysm/v7/consensus-types/forkchoice"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

func setupGloas(t testing.TB, justified, finalized primitives.Epoch) *ForkChoice {
	t.Helper()
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
	return setup(justified, finalized)
}

func prepareGloasForkchoiceState(
	_ context.Context,
	slot primitives.Slot,
	blockRoot [32]byte,
	parentRoot [32]byte,
	blockHash [32]byte,
	parentBlockHash [32]byte,
	justifiedEpoch primitives.Epoch,
	finalizedEpoch primitives.Epoch,
) (state.BeaconState, blocks.ROBlock, error) {
	blockHeader := &ethpb.BeaconBlockHeader{
		ParentRoot: parentRoot[:],
	}

	justifiedCheckpoint := &ethpb.Checkpoint{
		Epoch: justifiedEpoch,
	}

	finalizedCheckpoint := &ethpb.Checkpoint{
		Epoch: finalizedEpoch,
	}

	builderPendingPayments := make([]*ethpb.BuilderPendingPayment, 64)
	for i := range builderPendingPayments {
		builderPendingPayments[i] = &ethpb.BuilderPendingPayment{
			Withdrawal: &ethpb.BuilderPendingWithdrawal{
				FeeRecipient: make([]byte, 20),
			},
		}
	}

	base := &ethpb.BeaconStateGloas{
		Slot:                       slot,
		RandaoMixes:                make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
		CurrentJustifiedCheckpoint: justifiedCheckpoint,
		FinalizedCheckpoint:        finalizedCheckpoint,
		LatestBlockHeader:          blockHeader,
		LatestExecutionPayloadBid: &ethpb.ExecutionPayloadBid{
			BlockHash:             blockHash[:],
			ParentBlockHash:       parentBlockHash[:],
			ParentBlockRoot:       make([]byte, 32),
			PrevRandao:            make([]byte, 32),
			FeeRecipient:          make([]byte, 20),
			BlobKzgCommitments:    [][]byte{make([]byte, 48)},
			ExecutionRequestsRoot: make([]byte, 32),
		},
		Builders:                     make([]*ethpb.Builder, 0),
		BuilderPendingPayments:       builderPendingPayments,
		ExecutionPayloadAvailability: make([]byte, 1024),
		LatestBlockHash:              make([]byte, 32),
		PayloadExpectedWithdrawals:   make([]*enginev1.Withdrawal, 0),
		ProposerLookahead:            make([]primitives.ValidatorIndex, 64),
	}

	st, err := state_native.NewUnsafe(base)
	if err != nil {
		return nil, blocks.ROBlock{}, err
	}

	bid := util.HydrateSignedExecutionPayloadBid(&ethpb.SignedExecutionPayloadBid{
		Message: &ethpb.ExecutionPayloadBid{
			BlockHash:       blockHash[:],
			ParentBlockHash: parentBlockHash[:],
		},
	})

	blk := util.HydrateSignedBeaconBlockGloas(&ethpb.SignedBeaconBlockGloas{
		Block: &ethpb.BeaconBlockGloas{
			Slot:       slot,
			ParentRoot: parentRoot[:],
			Body: &ethpb.BeaconBlockBodyGloas{
				SignedExecutionPayloadBid: bid,
			},
		},
	})

	signed, err := blocks.NewSignedBeaconBlock(blk)
	if err != nil {
		return nil, blocks.ROBlock{}, err
	}
	roblock, err := blocks.NewROBlockWithRoot(signed, blockRoot)
	return st, roblock, err
}

func prepareGloasForkchoicePayload(
	blockRoot [32]byte,
) (interfaces.ROExecutionPayloadEnvelope, error) {
	env := &ethpb.ExecutionPayloadEnvelope{
		BeaconBlockRoot:       blockRoot[:],
		ParentBeaconBlockRoot: make([]byte, 32),
		Payload:               &enginev1.ExecutionPayloadGloas{BlockHash: make([]byte, 32), ParentHash: make([]byte, 32)},
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
	}
	return blocks.WrappedROExecutionPayloadEnvelope(env)
}

func TestInsertGloasBlock_EmptyNodeOnly(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	root := indexToHash(1)
	blockHash := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, root, params.BeaconConfig().ZeroHash, blockHash, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	// Empty node should exist.
	en := f.store.emptyNodeByRoot[root]
	require.NotNil(t, en)

	// Full node should NOT exist.
	_, hasFull := f.store.fullNodeByRoot[root]
	assert.Equal(t, false, hasFull)

	// Parent should be the genesis full node.
	genesisRoot := params.BeaconConfig().ZeroHash
	genesisFull := f.store.fullNodeByRoot[genesisRoot]
	require.NotNil(t, genesisFull)
	assert.Equal(t, genesisFull, en.node.parent)
}

func TestInsertPayload_CreatesFullNode(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	root := indexToHash(1)
	blockHash := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, root, params.BeaconConfig().ZeroHash, blockHash, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))
	require.Equal(t, 2, len(f.store.emptyNodeByRoot))
	require.Equal(t, 1, len(f.store.fullNodeByRoot))

	pe, err := prepareGloasForkchoicePayload(root)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))
	require.Equal(t, 2, len(f.store.fullNodeByRoot))

	fn := f.store.fullNodeByRoot[root]
	require.NotNil(t, fn)

	en := f.store.emptyNodeByRoot[root]
	require.NotNil(t, en)

	// Empty and full share the same *Node.
	assert.Equal(t, en.node, fn.node)
	assert.Equal(t, true, fn.optimistic)
	assert.Equal(t, true, fn.full)
}

func TestInsertPayload_DuplicateIsNoop(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	root := indexToHash(1)
	blockHash := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, root, params.BeaconConfig().ZeroHash, blockHash, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	pe, err := prepareGloasForkchoicePayload(root)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))
	require.Equal(t, 2, len(f.store.fullNodeByRoot))

	fn := f.store.fullNodeByRoot[root]
	require.NotNil(t, fn)

	// Insert again — should be a no-op.
	require.NoError(t, f.InsertPayload(pe))
	assert.Equal(t, fn, f.store.fullNodeByRoot[root])
	require.Equal(t, 2, len(f.store.fullNodeByRoot))
}

func TestMarkFullNode_SetsGasLimit(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	root := indexToHash(1)
	blockHash := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, root, params.BeaconConfig().ZeroHash, blockHash, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	f.MarkFullNode(root, 30_000_000)

	fn := f.store.fullNodeByRoot[root]
	require.NotNil(t, fn)
	assert.Equal(t, uint64(30_000_000), fn.gasLimit)

	gl, err := f.GasLimit(root, blockHash)
	require.NoError(t, err)
	assert.Equal(t, uint64(30_000_000), gl)
}

func TestInsertChain_SetsFullNodeGasLimit(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	root := indexToHash(1)
	blockHash := indexToHash(100)
	bid := util.HydrateSignedExecutionPayloadBid(&ethpb.SignedExecutionPayloadBid{
		Message: &ethpb.ExecutionPayloadBid{
			BlockHash:       blockHash[:],
			ParentBlockHash: params.BeaconConfig().ZeroHash[:],
			GasLimit:        36_000_000,
		},
	})
	blk := util.HydrateSignedBeaconBlockGloas(&ethpb.SignedBeaconBlockGloas{
		Block: &ethpb.BeaconBlockGloas{
			Slot:       1,
			ParentRoot: params.BeaconConfig().ZeroHash[:],
			Body:       &ethpb.BeaconBlockBodyGloas{SignedExecutionPayloadBid: bid},
		},
	})
	signed, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	roblock, err := blocks.NewROBlockWithRoot(signed, root)
	require.NoError(t, err)

	require.NoError(t, f.InsertChain(ctx, []*forkchoicetypes.BlockAndCheckpoints{{
		Block:               roblock,
		JustifiedCheckpoint: &ethpb.Checkpoint{},
		FinalizedCheckpoint: &ethpb.Checkpoint{},
		HasPayload:          true,
	}}))

	fn := f.store.fullNodeByRoot[root]
	require.NotNil(t, fn)
	assert.Equal(t, uint64(36_000_000), fn.gasLimit)

	gl, err := f.GasLimit(root, blockHash)
	require.NoError(t, err)
	assert.Equal(t, uint64(36_000_000), gl)
}

func TestInsertPayload_WithoutEmptyNode_Errors(t *testing.T) {
	f := setupGloas(t, 0, 0)

	root := indexToHash(99)
	pe, err := prepareGloasForkchoicePayload(root)
	require.NoError(t, err)

	err = f.InsertPayload(pe)
	require.ErrorContains(t, ErrNilNode.Error(), err)
}

func TestGloasBlock_ChildBuildsOnEmpty(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	// Insert Gloas block A (empty only).
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, rootA, params.BeaconConfig().ZeroHash, blockHashA, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	// Insert Gloas block B as child of (A, empty)
	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	nonMatchingParentHash := indexToHash(999)
	st, roblock, err = prepareGloasForkchoiceState(ctx, 2, rootB, rootA, blockHashB, nonMatchingParentHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	emptyA := f.store.emptyNodeByRoot[rootA]
	require.NotNil(t, emptyA)
	nodeB := f.store.emptyNodeByRoot[rootB]
	require.NotNil(t, nodeB)
	require.Equal(t, emptyA, nodeB.node.parent)
}

func TestGloasBlock_ChildrenOfEmptyAndFull(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	// Insert Gloas block A (empty only).
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, rootA, params.BeaconConfig().ZeroHash, blockHashA, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))
	// Insert payload for A
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	// Insert Gloas block B as child of (A, empty)
	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	nonMatchingParentHash := indexToHash(999)
	st, roblock, err = prepareGloasForkchoiceState(ctx, 2, rootB, rootA, blockHashB, nonMatchingParentHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	// Insert Gloas block C as child of (A, full)
	rootC := indexToHash(3)
	blockHashC := indexToHash(201)
	st, roblock, err = prepareGloasForkchoiceState(ctx, 3, rootC, rootA, blockHashC, blockHashA, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	emptyA := f.store.emptyNodeByRoot[rootA]
	require.NotNil(t, emptyA)
	nodeB := f.store.emptyNodeByRoot[rootB]
	require.NotNil(t, nodeB)
	require.Equal(t, emptyA, nodeB.node.parent)
	nodeC := f.store.emptyNodeByRoot[rootC]
	require.NotNil(t, nodeC)
	fullA := f.store.fullNodeByRoot[rootA]
	require.NotNil(t, fullA)
	require.Equal(t, fullA, nodeC.node.parent)
}

func TestBlockHash_ReturnsBlockHash(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	root := indexToHash(1)
	blockHash := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, root, params.BeaconConfig().ZeroHash, blockHash, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	got, err := f.BlockHash(root)
	require.NoError(t, err)
	assert.Equal(t, blockHash, got)
}

func TestBuilderIndex(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	root := indexToHash(1)
	st, _, err := prepareGloasForkchoiceState(ctx, 1, root, params.BeaconConfig().ZeroHash, indexToHash(100), params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	// Rebuild the block with a non-default builder index.
	blk := util.HydrateSignedBeaconBlockGloas(&ethpb.SignedBeaconBlockGloas{
		Block: &ethpb.BeaconBlockGloas{
			Slot: 1,
			Body: &ethpb.BeaconBlockBodyGloas{
				SignedExecutionPayloadBid: util.HydrateSignedExecutionPayloadBid(&ethpb.SignedExecutionPayloadBid{
					Message: &ethpb.ExecutionPayloadBid{BuilderIndex: 42},
				}),
			},
		},
	})
	signed, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	roblock, err := blocks.NewROBlockWithRoot(signed, root)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	got, err := f.BuilderIndex(root)
	require.NoError(t, err)
	assert.Equal(t, primitives.BuilderIndex(42), got)

	_, err = f.BuilderIndex(indexToHash(999))
	require.ErrorContains(t, ErrNilNode.Error(), err)
}

func TestBlockHash_UnknownRoot(t *testing.T) {
	f := setupGloas(t, 0, 0)

	unknownRoot := indexToHash(999)
	_, err := f.BlockHash(unknownRoot)
	require.ErrorContains(t, ErrNilNode.Error(), err)
}

func TestBlockHash_GenesisRoot(t *testing.T) {
	f := setupGloas(t, 0, 0)

	got, err := f.BlockHash(params.BeaconConfig().ZeroHash)
	require.NoError(t, err)
	assert.Equal(t, [32]byte{}, got)
}

func TestParentHash(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, rootA, params.BeaconConfig().ZeroHash, blockHashA, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	st, roblock, err = prepareGloasForkchoiceState(ctx, 2, rootB, rootA, blockHashB, blockHashA, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	assert.Equal(t, blockHashA, f.ParentHash(rootB))
}

func TestParentHash_SkipsEmptyParents(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, rootA, params.BeaconConfig().ZeroHash, blockHashA, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	st, roblock, err = prepareGloasForkchoiceState(ctx, 2, rootB, rootA, blockHashB, blockHashA, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	rootC := indexToHash(3)
	blockHashC := indexToHash(300)
	st, roblock, err = prepareGloasForkchoiceState(ctx, 3, rootC, rootB, blockHashC, indexToHash(999), 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	assert.Equal(t, blockHashA, f.ParentHash(rootC))
}

func TestParentHash_UnknownRoot(t *testing.T) {
	f := setupGloas(t, 0, 0)

	assert.Equal(t, [32]byte{}, f.ParentHash(indexToHash(999)))
}

func TestParentHash_TreeRootBuildsOnPayload(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
	f := New()
	f.SetBalancesByRooter(func(_ context.Context, _ [32]byte) ([]uint64, error) { return f.justifiedBalances, nil })
	ctx := t.Context()

	// Genesis-shaped anchor: the bid carries no payload of its own (zero block hash) but records the payload it builds on.
	rootA := indexToHash(1)
	preAnchorHash := indexToHash(50)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 0, rootA, [32]byte{}, params.BeaconConfig().ZeroHash, preAnchorHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	// B builds on A's empty variant, so no full parent exists in the tree.
	rootB := indexToHash(2)
	st, roblock, err = prepareGloasForkchoiceState(ctx, 1, rootB, rootA, indexToHash(200), preAnchorHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	assert.Equal(t, preAnchorHash, f.ConfirmedPayloadBlockHash(rootA))
	assert.Equal(t, preAnchorHash, f.ConfirmedPayloadBlockHash(rootB))
	assert.Equal(t, preAnchorHash, f.ParentHash(rootB))
}

func TestParentHash_PrunePreservesLastFullAncestor(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.GloasForkEpoch = 0
	params.OverrideBeaconConfig(cfg)
	f := New()
	f.SetBalancesByRooter(func(_ context.Context, _ [32]byte) ([]uint64, error) { return f.justifiedBalances, nil })
	ctx := t.Context()

	h0, h1, h2 := indexToHash(50), indexToHash(100), indexToHash(200)
	rootA, rootB, rootC, rootD := indexToHash(1), indexToHash(2), indexToHash(3), indexToHash(4)

	// A: genesis-shaped root building on h0. B: builds on A's empty variant and its payload h1 arrives.
	st, blk, err := prepareGloasForkchoiceState(ctx, 0, rootA, [32]byte{}, params.BeaconConfig().ZeroHash, h0, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))
	st, blk, err = prepareGloasForkchoiceState(ctx, 1, rootB, rootA, h1, h0, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))
	pe, err := prepareGloasForkchoicePayload(rootB)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))
	// C builds on full B but its own payload never arrives; D builds on C's empty variant.
	st, blk, err = prepareGloasForkchoiceState(ctx, 2, rootC, rootB, h2, h1, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))
	st, blk, err = prepareGloasForkchoiceState(ctx, 3, rootD, rootC, indexToHash(300), h1, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))
	require.Equal(t, h1, f.ParentHash(rootD))

	// Finalizing C prunes B, the only full ancestor. The walk from D now falls off the root and must still resolve to h1, not h0.
	f.store.finalizedCheckpoint = &forkchoicetypes.Checkpoint{Epoch: 0, Root: rootC}
	require.NoError(t, f.store.prune(ctx))
	require.Equal(t, rootC, f.store.treeRootNode.root)
	assert.Equal(t, h1, f.ParentHash(rootD))
	assert.Equal(t, h1, f.ConfirmedPayloadBlockHash(rootC))
	assert.Equal(t, h1, f.FinalizedPayloadBlockHash())
}

func TestHasPayloadBlockHash(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	root := indexToHash(1)
	fullHash := indexToHash(100)
	emptyHash := params.BeaconConfig().ZeroHash
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, root, emptyHash, fullHash, emptyHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	assert.Equal(t, true, f.HasPayloadBlockHash(root, emptyHash))
	assert.Equal(t, false, f.HasPayloadBlockHash(root, fullHash))
	assert.Equal(t, false, f.HasPayloadBlockHash(root, indexToHash(999)))

	pe, err := prepareGloasForkchoicePayload(root)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))
	assert.Equal(t, true, f.HasPayloadBlockHash(root, fullHash))
	assert.Equal(t, false, f.HasPayloadBlockHash(indexToHash(999), fullHash))
}

func TestGloasBlock_ChildBuildsOnFull(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	// Insert Gloas block A (empty only).
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, rootA, params.BeaconConfig().ZeroHash, blockHashA, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	// Insert payload for A → creates the full node.
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	fullA := f.store.fullNodeByRoot[rootA]
	require.NotNil(t, fullA)

	// Child for (A, full)
	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	st, roblock, err = prepareGloasForkchoiceState(ctx, 2, rootB, rootA, blockHashB, blockHashA, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	nodeB := f.store.emptyNodeByRoot[rootB]
	require.NotNil(t, nodeB)
	assert.Equal(t, fullA, nodeB.node.parent)
}

func TestGloasHeadComputation(t *testing.T) {
	f := setupGloas(t, 1, 1)
	s := f.store
	ctx := t.Context()
	balances := make([]uint64, 64)
	// 10 validators with balance 10: proposer boost = 8
	for i := range balances {
		balances[i] = 10
	}
	f.justifiedBalances = balances
	f.store.committeeWeight = uint64(len(balances)*10) / uint64(params.BeaconConfig().SlotsPerEpoch)
	zeroHash := params.BeaconConfig().ZeroHash

	// Head starts at finalized (genesis).
	headRoot, err := f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, zeroHash, headRoot)

	// Insert block A at slot 32, building on genesis.
	//   genesis(full)
	//       |
	//      A(empty) <- head
	slotA := primitives.Slot(32)
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	driftGenesisTime(f, slotA, 0)
	st, blk, err := prepareGloasForkchoiceState(ctx, slotA, rootA, zeroHash, blockHashA, zeroHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootA, headRoot)
	emptyA := s.choosePayloadContent(s.headNode)
	require.NotNil(t, emptyA)
	require.Equal(t, false, emptyA.full)
	assert.Equal(t, uint64(8), s.headNode.weight) // head node has proposer boost
	assert.Equal(t, uint64(8), s.headNode.balance)
	assert.Equal(t, uint64(0), emptyA.balance) // The empty node does not get proposer boost, just the pending one
	assert.Equal(t, uint64(0), emptyA.weight)

	// Insert payload for A, head is still A.
	//   genesis(full)
	//       |
	//      A(pending)
	//       |
	//      A(full) <- head
	payloadDelay := time.Duration(params.BeaconConfig().SecondsPerSlot/2) * time.Second
	driftGenesisTime(f, slotA, payloadDelay)
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootA, headRoot)
	fullA := s.choosePayloadContent(s.headNode)
	require.NotNil(t, fullA)
	require.Equal(t, true, fullA.full)
	assert.Equal(t, uint64(8), s.headNode.weight) // head node still has proposer boost
	assert.Equal(t, uint64(8), s.headNode.balance)
	assert.Equal(t, uint64(0), fullA.balance) // The full node does not get proposer boost, just the pending one
	assert.Equal(t, uint64(0), fullA.weight)

	// We move to the next slot. full remains head
	slotB := slotA + 1
	driftGenesisTime(f, slotB, 0)
	require.NoError(t, f.NewSlot(ctx, slotB))
	headRoot, headHash, full, err := f.FullHead(ctx)
	require.NoError(t, err)
	require.Equal(t, rootA, headRoot)
	require.Equal(t, blockHashA, headHash)
	require.Equal(t, true, full)
	fullA = s.choosePayloadContent(s.headNode)
	require.NotNil(t, fullA)
	require.Equal(t, true, fullA.full)
	assert.Equal(t, uint64(0), s.headNode.weight) // head node no longer has proposer boost
	assert.Equal(t, uint64(0), s.headNode.balance)
	assert.Equal(t, uint64(0), fullA.balance)
	assert.Equal(t, uint64(0), fullA.weight)

	// Insert block B at slotB, building on full A.
	//   genesis(full)
	//       |
	//      A(pending)
	//       |
	//      A(full)
	//       |
	//      B(empty) <- head
	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotB, rootB, rootA, blockHashB, blockHashA, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootB, headRoot)
	emptyB := s.choosePayloadContent(s.headNode)
	require.NotNil(t, emptyB)
	require.Equal(t, false, emptyB.full)
	assert.Equal(t, uint64(8), s.headNode.weight) // proposer boost applied (no equivocation evidence)
	assert.Equal(t, uint64(8), s.headNode.balance)
	assert.Equal(t, uint64(0), emptyB.balance)
	assert.Equal(t, uint64(0), emptyB.weight)
	assert.Equal(t, s.headNode.parent, fullA) // parent of head is full A
	assert.Equal(t, uint64(0), fullA.weight)  // the parent does not inherit proposer boost
	assert.Equal(t, uint64(0), fullA.balance)
	assert.Equal(t, uint64(0), fullA.node.balance)
	assert.Equal(t, uint64(0), emptyA.weight) // neither does the empty block of A
	assert.Equal(t, uint64(8), fullA.node.weight)

	// Process an attestation for rootA at slotB, voting empty (payloadStatus=false).
	attesters := []uint64{0}
	f.ProcessAttestation(ctx, attesters, rootA, slotB, false)
	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	assert.Equal(t, rootA, headRoot) // head should now switch back to A since it has the attestation vote
	hn := s.choosePayloadContent(s.headNode)
	assert.Equal(t, emptyA, hn)

	assert.Equal(t, uint64(10), emptyA.balance)
	assert.Equal(t, uint64(10), emptyA.weight)
	assert.Equal(t, uint64(0), fullA.balance)
	assert.Equal(t, uint64(0), fullA.weight)
	assert.Equal(t, uint64(18), emptyA.node.weight)
	assert.Equal(t, uint64(0), emptyA.node.balance)
	assert.Equal(t, uint64(0), fullA.weight)  // Full node of A has no proposer boost and no votes.
	assert.Equal(t, uint64(0), fullA.balance) // Full node of A has no proposer boost and no votes.

	// Process an attestation for rootA at slotB, voting full (payloadStatus=true).
	attesters = []uint64{1}
	f.ProcessAttestation(ctx, attesters, rootA, slotB, true)
	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	assert.Equal(t, rootB, headRoot) // head now switches to B pending
	hn = s.choosePayloadContent(s.headNode)
	assert.Equal(t, emptyB, hn)

	assert.Equal(t, uint64(10), emptyA.balance)
	assert.Equal(t, uint64(10), emptyA.weight)
	assert.Equal(t, uint64(10), fullA.balance)
	assert.Equal(t, uint64(10), fullA.weight)
	assert.Equal(t, uint64(28), emptyA.node.weight)
	assert.Equal(t, uint64(0), emptyA.node.balance)
	assert.Equal(t, uint64(8), emptyB.node.weight)

	// Move to next slot, head should still be B but without proposer boost.
	slotC := slotB + 1
	driftGenesisTime(f, slotC, 0)
	require.NoError(t, f.NewSlot(ctx, slotC))
	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootB, headRoot)
	hn = s.choosePayloadContent(s.headNode)
	require.Equal(t, emptyB, hn)

	assert.Equal(t, uint64(0), emptyB.node.weight) // head node no longer has proposer boost
	assert.Equal(t, uint64(0), emptyB.node.balance)

	assert.Equal(t, uint64(10), emptyA.balance) // empty A still has the vote from the attestation
	assert.Equal(t, uint64(10), emptyA.weight)
	assert.Equal(t, uint64(10), fullA.balance)
	assert.Equal(t, uint64(10), fullA.weight)
	assert.Equal(t, uint64(20), emptyA.node.weight)
	assert.Equal(t, uint64(0), emptyA.node.balance)

	// Insert block C at slotC, building on empty B (no full B exists).
	//   genesis(full)
	//       |
	//      A(pending)
	//      /       \
	//   A(empty)  A(full)
	//              |
	//            B(pending)
	//              |
	//            B(empty)
	//              |
	//            C(pending)
	//              |
	//            C(empty) <- head
	rootC := indexToHash(3)
	blockHashC := indexToHash(300)
	nonMatchingHash := indexToHash(999)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotC, rootC, rootB, blockHashC, nonMatchingHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootC, headRoot)
	emptyC := s.choosePayloadContent(s.headNode)
	require.NotNil(t, emptyC)
	require.Equal(t, false, emptyC.full)
	assert.Equal(t, uint64(8), s.headNode.weight)

	assert.Equal(t, uint64(0), emptyB.weight)
	assert.Equal(t, uint64(8), emptyB.node.weight)

	assert.Equal(t, uint64(10), emptyA.weight)
	assert.Equal(t, uint64(18), fullA.weight)
	assert.Equal(t, uint64(28), emptyA.node.weight)

	// Insert payload for C, head should be C full.
	pe, err = prepareGloasForkchoicePayload(rootC)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootC, headRoot)
	fullC := s.choosePayloadContent(s.headNode)
	require.NotNil(t, fullC)
	require.Equal(t, true, fullC.full)

	// Move to slot D, insert block D building on C empty (not C full).
	// D has proposer boost but C full should still be head because
	// shouldExtendPayload returns true (D builds on empty C, not full C).
	slotD := slotC + 1
	driftGenesisTime(f, slotD, 0)
	require.NoError(t, f.NewSlot(ctx, slotD))
	rootD := indexToHash(4)
	blockHashD := indexToHash(400)
	nonMatchingHashD := indexToHash(998)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotD, rootD, rootC, blockHashD, nonMatchingHashD, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	assert.Equal(t, rootD, headRoot)
	emptyD := s.emptyNodeByRoot[rootD]
	require.NotNil(t, emptyD)
	hn = s.choosePayloadContent(s.headNode)
	assert.Equal(t, emptyD, hn)

	assert.Equal(t, uint64(0), emptyD.weight)
	assert.Equal(t, uint64(8), emptyD.node.weight)

	assert.Equal(t, uint64(0), emptyC.weight)
	assert.Equal(t, uint64(0), fullC.weight)
	assert.Equal(t, uint64(8), emptyC.node.weight)

	// Set full PTC votes for C's payload. Head is still D
	for i := range uint64(fieldparams.PTCSize) {
		emptyC.node.payloadAvailabilityVote.SetBitAt(i, true)
	}

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootD, headRoot)

	// Set data availability votes now for C, head should become C full
	for i := range uint64(fieldparams.PTCSize) {
		emptyC.node.payloadDataAvailabilityVote.SetBitAt(i, true)
	}
	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	assert.Equal(t, rootC, headRoot)
	hn = s.choosePayloadContent(s.headNode)
	assert.Equal(t, fullC, hn) // C full is head, D cannot reorg the payload even though it has proposer boost.

	// Process an attestations for rootD this is the current slot. Three evil validators and 4 honest ones for full C.
	attesters = []uint64{2, 3, 4}
	f.ProcessAttestation(ctx, attesters, rootD, slotD, false)
	attesters = []uint64{5, 6, 7, 8}
	f.ProcessAttestation(ctx, attesters, rootC, slotD, true)
	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	assert.Equal(t, rootC, headRoot) // C is still head, D cannot reorg the payload even with the attestation votes.
	hn = s.choosePayloadContent(s.headNode)
	require.Equal(t, fullC, hn)

	assert.Equal(t, uint64(0), emptyD.weight)
	assert.Equal(t, uint64(38), emptyD.node.weight)

	assert.Equal(t, uint64(30), emptyC.weight) // No PB to the empty and full nodes, just the pending one
	assert.Equal(t, uint64(40), fullC.weight)
	assert.Equal(t, uint64(78), emptyC.node.weight)

	assert.Equal(t, uint64(78), emptyB.weight)
}

func TestGloasHeadComputation_FullPayloadWithPTCBeatsEmptyChildBoost(t *testing.T) {
	f := setupGloas(t, 1, 1)
	s := f.store
	ctx := t.Context()
	balances := make([]uint64, 64)
	for i := range balances {
		balances[i] = 10
	}
	f.justifiedBalances = balances
	s.committeeWeight = uint64(len(balances)*10) / uint64(params.BeaconConfig().SlotsPerEpoch)
	zeroHash := params.BeaconConfig().ZeroHash

	headRoot, err := f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, zeroHash, headRoot)

	slotA := primitives.Slot(32)
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	driftGenesisTime(f, slotA, 0)
	st, blk, err := prepareGloasForkchoiceState(ctx, slotA, rootA, zeroHash, blockHashA, zeroHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootA, headRoot)
	emptyA := s.emptyNodeByRoot[rootA]
	require.NotNil(t, emptyA)
	assert.Equal(t, emptyA, s.choosePayloadContent(s.headNode))
	assert.Equal(t, uint64(8), s.headNode.weight)
	assert.Equal(t, uint64(0), emptyA.weight)

	payloadDelay := time.Duration(params.BeaconConfig().SecondsPerSlot/2) * time.Second
	driftGenesisTime(f, slotA, payloadDelay)
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	headRoot, headHash, full, err := f.FullHead(ctx)
	require.NoError(t, err)
	require.Equal(t, rootA, headRoot)
	require.Equal(t, blockHashA, headHash)
	require.Equal(t, true, full)
	fullA := s.fullNodeByRoot[rootA]
	require.NotNil(t, fullA)
	assert.Equal(t, fullA, s.choosePayloadContent(s.headNode))
	assert.Equal(t, uint64(8), s.headNode.weight)
	assert.Equal(t, uint64(0), fullA.weight)

	for i := range uint64(fieldparams.PTCSize) {
		f.SetPTCVote(rootA, i, true, true)
	}
	headRoot, headHash, full, err = f.FullHead(ctx)
	require.NoError(t, err)
	require.Equal(t, rootA, headRoot)
	require.Equal(t, blockHashA, headHash)
	require.Equal(t, true, full)
	assert.Equal(t, fullA, s.choosePayloadContent(s.headNode))

	slotB := slotA + 1
	driftGenesisTime(f, slotB, 0)
	require.NoError(t, f.NewSlot(ctx, slotB))

	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	nonMatchingHash := indexToHash(999)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotB, rootB, rootA, blockHashB, nonMatchingHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	headRoot, headHash, full, err = f.FullHead(ctx)
	require.NoError(t, err)
	require.Equal(t, rootA, headRoot)
	require.Equal(t, blockHashA, headHash)
	require.Equal(t, true, full)
	assert.Equal(t, fullA, s.choosePayloadContent(s.headNode))

	emptyB := s.emptyNodeByRoot[rootB]
	require.NotNil(t, emptyB)
	assert.Equal(t, emptyA, emptyB.node.parent)
	assert.Equal(t, uint64(0), emptyA.weight)
	assert.Equal(t, uint64(0), fullA.weight)
	assert.Equal(t, uint64(8), emptyA.node.weight)
	assert.Equal(t, uint64(8), emptyB.node.weight)
}

func TestGloasCouldBuilderWithhold(t *testing.T) {
	f := setupGloas(t, 1, 1)
	cfg := params.BeaconConfig()
	cfg.BuilderFailureWeightThreshold = 60
	params.OverrideBeaconConfig(cfg)

	ctx := t.Context()
	root := indexToHash(1)
	st, blk, err := prepareGloasForkchoiceState(
		ctx, 1, root, params.BeaconConfig().ZeroHash, indexToHash(100), params.BeaconConfig().ZeroHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))
	en := f.store.emptyNodeByRoot[root]

	t.Run("unknown root", func(t *testing.T) {
		require.Equal(t, true, f.CouldBuilderWithhold(indexToHash(99)))
	})

	t.Run("zero committee weight", func(t *testing.T) {
		en.node.balance = 100
		require.Equal(t, true, f.CouldBuilderWithhold(root))
	})

	f.store.committeeWeight = 100

	t.Run("at the threshold", func(t *testing.T) {
		en.node.balance = 60
		require.Equal(t, true, f.CouldBuilderWithhold(root))
	})

	t.Run("above the threshold", func(t *testing.T) {
		en.node.balance = 61
		require.Equal(t, false, f.CouldBuilderWithhold(root))
	})

	// Subtree weight is where proposer boost lands, so it must not lift a weak block over the bar.
	t.Run("ignores subtree weight", func(t *testing.T) {
		en.node.balance = 10
		en.node.weight = 1000
		en.weight = 1000
		require.Equal(t, true, f.CouldBuilderWithhold(root))
	})
}

// TestGloasProposerBoostWithParentWeight is similar to TestGloasHeadComputation
// but adds an attestation on the parent so that shouldApplyProposerBoost
// passes at consecutive slots (parent.weight >= committeeWeight * threshold / 100).
func TestGloasProposerBoostWithParentWeight(t *testing.T) {
	f := setupGloas(t, 1, 1)
	s := f.store
	ctx := t.Context()
	balances := make([]uint64, 64)
	for i := range balances {
		balances[i] = 10
	}
	f.justifiedBalances = balances
	f.store.committeeWeight = uint64(len(balances)*10) / uint64(params.BeaconConfig().SlotsPerEpoch)
	zeroHash := params.BeaconConfig().ZeroHash

	// Insert A at slot 32 building on genesis.
	// Genesis at slot 0: slot gap (0+1 != 32) → boost always applies.
	slotA := primitives.Slot(32)
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	driftGenesisTime(f, slotA, 0)
	st, blk, err := prepareGloasForkchoiceState(ctx, slotA, rootA, zeroHash, blockHashA, zeroHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	headRoot, err := f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootA, headRoot)
	assert.Equal(t, uint64(8), s.headNode.weight) // A gets boost (slot gap with genesis)
	assert.Equal(t, uint64(8), s.headNode.balance)

	// Insert payload for A.
	payloadDelay := time.Duration(params.BeaconConfig().SecondsPerSlot/2) * time.Second
	driftGenesisTime(f, slotA, payloadDelay)
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	// Attest for fullA so the parent has enough weight for consecutive-slot boost.
	// committeeWeight=20, threshold=20 → need parent.weight >= 4.
	// Vote slot must be later than A's slot: same-slot votes cannot be payload-present.
	f.ProcessAttestation(ctx, []uint64{9}, rootA, slotA+1, true)

	// Move to slot 33. Head() propagates the attestation weight.
	slotB := slotA + 1
	driftGenesisTime(f, slotB, 0)
	require.NoError(t, f.NewSlot(ctx, slotB))
	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootA, headRoot)

	fullA := s.fullNodeByRoot[rootA]
	require.NotNil(t, fullA)
	assert.Equal(t, uint64(10), fullA.weight)
	assert.Equal(t, uint64(10), fullA.balance)

	// Insert B at slot 33 building on fullA (consecutive slot).
	// shouldApplyProposerBoost: parent=fullA, weight=10 >= 4 → boost applies.
	//   genesis(full)
	//       |
	//      A(pending)
	//       |
	//      A(full)
	//       |
	//      B(pending)
	//       |
	//      B(empty) <- head
	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotB, rootB, rootA, blockHashB, blockHashA, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootB, headRoot)

	emptyA := s.emptyNodeByRoot[rootA]
	emptyB := s.emptyNodeByRoot[rootB]
	require.NotNil(t, emptyB)

	assert.Equal(t, uint64(8), s.headNode.weight) // B has proposer boost
	assert.Equal(t, uint64(8), s.headNode.balance)
	assert.Equal(t, uint64(0), emptyB.weight)
	assert.Equal(t, uint64(0), emptyB.balance)
	assert.Equal(t, s.headNode.parent, fullA)
	assert.Equal(t, uint64(10), fullA.weight) // fullA.balance(10) + B.node(8) - removeBoost(8) = 10
	assert.Equal(t, uint64(10), fullA.balance)
	assert.Equal(t, uint64(0), fullA.node.balance)
	assert.Equal(t, uint64(0), emptyA.weight)
	assert.Equal(t, uint64(18), fullA.node.weight) // A.node: 0 + fullA(18 pre-remove) + emptyA(0)

	// Move to slot 34. Boost clears, parent attestation persists.
	slotC := slotB + 1
	driftGenesisTime(f, slotC, 0)
	require.NoError(t, f.NewSlot(ctx, slotC))
	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootB, headRoot)

	assert.Equal(t, uint64(0), s.headNode.weight) // boost cleared
	assert.Equal(t, uint64(0), s.headNode.balance)
	assert.Equal(t, uint64(10), fullA.weight) // attestation weight persists
	assert.Equal(t, uint64(10), fullA.balance)
	assert.Equal(t, uint64(0), emptyA.weight)
	assert.Equal(t, uint64(10), fullA.node.weight) // A.node: 0 + fullA(10) + emptyA(0)

	// Insert C at slot 34 building on B. B has no attestation weight, but the
	// equivocation map has no non-parent root for (slotB, proposerB), so boost applies.
	rootC := indexToHash(3)
	blockHashC := indexToHash(300)
	nonMatchingHash := indexToHash(999)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotC, rootC, rootB, blockHashC, nonMatchingHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootC, headRoot)

	assert.Equal(t, uint64(8), s.headNode.weight)
	assert.Equal(t, uint64(8), s.headNode.balance)
}

// TestGloasProposerBoostBlockedByEquivocation: a recorded non-parent root for B's
// (slot, proposer) denies the proposer boost to C even with B's weight below the threshold.
func TestGloasProposerBoostBlockedByEquivocation(t *testing.T) {
	f := setupGloas(t, 1, 1)
	s := f.store
	ctx := t.Context()
	balances := make([]uint64, 64)
	for i := range balances {
		balances[i] = 10
	}
	f.justifiedBalances = balances
	f.store.committeeWeight = uint64(len(balances)*10) / uint64(params.BeaconConfig().SlotsPerEpoch)
	zeroHash := params.BeaconConfig().ZeroHash

	slotA := primitives.Slot(32)
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	driftGenesisTime(f, slotA, 0)
	st, blk, err := prepareGloasForkchoiceState(ctx, slotA, rootA, zeroHash, blockHashA, zeroHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))
	_, err = f.Head(ctx)
	require.NoError(t, err)

	payloadDelay := time.Duration(params.BeaconConfig().SecondsPerSlot/2) * time.Second
	driftGenesisTime(f, slotA, payloadDelay)
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	f.ProcessAttestation(ctx, []uint64{9}, rootA, slotA+1, true)

	slotB := slotA + 1
	driftGenesisTime(f, slotB, 0)
	require.NoError(t, f.NewSlot(ctx, slotB))
	_, err = f.Head(ctx)
	require.NoError(t, err)

	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotB, rootB, rootA, blockHashB, blockHashA, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))
	_, err = f.Head(ctx)
	require.NoError(t, err)

	slotC := slotB + 1
	driftGenesisTime(f, slotC, 0)
	require.NoError(t, f.NewSlot(ctx, slotC))
	_, err = f.Head(ctx)
	require.NoError(t, err)

	// Equivocation evidence for B's (slot, proposer).
	f.RecordBlockForEquivocation(slotB, blk.Block().ProposerIndex(), indexToHash(99))

	rootC := indexToHash(3)
	blockHashC := indexToHash(300)
	nonMatchingHash := indexToHash(999)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotC, rootC, rootB, blockHashC, nonMatchingHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	headRoot, err := f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootC, headRoot)

	assert.Equal(t, uint64(0), s.headNode.weight)
	assert.Equal(t, uint64(0), s.headNode.balance)
}

func TestShouldExtendPayload(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, rootA, params.BeaconConfig().ZeroHash, blockHashA, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	fn := f.store.fullNodeByRoot[rootA]
	require.NotNil(t, fn)
	n := fn.node

	t.Run("nil full node returns false", func(t *testing.T) {
		assert.Equal(t, false, f.store.shouldExtendPayload(nil))
	})

	t.Run("no votes and no proposer boost returns true", func(t *testing.T) {
		f.store.proposerBoostRoot = [32]byte{}
		assert.Equal(t, true, f.store.shouldExtendPayload(fn))
	})

	t.Run("quorum met returns true", func(t *testing.T) {
		for i := uint64(0); i <= fieldparams.PTCSize/2; i++ {
			n.payloadAvailabilityVote.SetBitAt(i, true)
			n.payloadDataAvailabilityVote.SetBitAt(i, true)
		}
		assert.Equal(t, true, f.store.shouldExtendPayload(fn))
		n.payloadAvailabilityVote = bitfield.NewBitvector512()
		n.payloadDataAvailabilityVote = bitfield.NewBitvector512()
	})

	t.Run("only availability quorum not enough", func(t *testing.T) {
		for i := uint64(0); i <= fieldparams.PTCSize/2; i++ {
			n.payloadAvailabilityVote.SetBitAt(i, true)
		}
		// Set a proposer boost so we don't short-circuit on empty boost root.
		rootB := indexToHash(2)
		f.store.proposerBoostRoot = rootB
		// No empty node for boost root -> returns true.
		assert.Equal(t, true, f.store.shouldExtendPayload(fn))
		n.payloadAvailabilityVote = bitfield.NewBitvector512()
	})

	t.Run("proposer boost root has no empty node returns true", func(t *testing.T) {
		f.store.proposerBoostRoot = indexToHash(99)
		assert.Equal(t, true, f.store.shouldExtendPayload(fn))
	})

	t.Run("boost child parent differs from fn returns true", func(t *testing.T) {
		rootB := indexToHash(2)
		blockHashB := indexToHash(200)
		st, roblock, err := prepareGloasForkchoiceState(ctx, 2, rootB, rootA, blockHashB, blockHashA, 0, 0)
		require.NoError(t, err)
		require.NoError(t, f.InsertNode(ctx, st, roblock))

		f.store.proposerBoostRoot = rootB
		boostNode := f.store.emptyNodeByRoot[rootB]
		require.NotNil(t, boostNode)
		// B's parent is full A, so parent.node == fn.node -> condition is false, falls through.
		assert.Equal(t, boostNode.node.parent.full, f.store.shouldExtendPayload(fn))
	})

	t.Run("boost child parent is fn and full returns true", func(t *testing.T) {
		rootB := indexToHash(2)
		f.store.proposerBoostRoot = rootB
		boostNode := f.store.emptyNodeByRoot[rootB]
		require.NotNil(t, boostNode)
		require.Equal(t, fn, boostNode.node.parent)
		assert.Equal(t, true, f.store.shouldExtendPayload(fn))
	})

	t.Run("boost child parent is fn but empty returns false", func(t *testing.T) {
		rootC := indexToHash(3)
		blockHashC := indexToHash(300)
		nonMatchingHash := indexToHash(999)
		st, roblock, err := prepareGloasForkchoiceState(ctx, 2, rootC, rootA, blockHashC, nonMatchingHash, 0, 0)
		require.NoError(t, err)
		require.NoError(t, f.InsertNode(ctx, st, roblock))

		f.store.proposerBoostRoot = rootC
		boostNode := f.store.emptyNodeByRoot[rootC]
		require.NotNil(t, boostNode)
		emptyA := f.store.emptyNodeByRoot[rootA]
		require.Equal(t, emptyA, boostNode.node.parent)
		assert.Equal(t, false, f.store.shouldExtendPayload(fn))
	})
}

func TestChoosePayloadContent(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	t.Run("nil node returns nil", func(t *testing.T) {
		assert.Equal(t, (*PayloadNode)(nil), f.store.choosePayloadContent(nil))
	})

	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, rootA, params.BeaconConfig().ZeroHash, blockHashA, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	emptyA := f.store.emptyNodeByRoot[rootA]
	require.NotNil(t, emptyA)
	n := emptyA.node

	t.Run("no full node returns empty", func(t *testing.T) {
		driftGenesisTime(f, 2, 0)
		assert.Equal(t, emptyA, f.store.choosePayloadContent(n))
	})

	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))
	fullA := f.store.fullNodeByRoot[rootA]
	require.NotNil(t, fullA)

	t.Run("full has more weight returns full", func(t *testing.T) {
		fullA.weight = 10
		emptyA.weight = 5
		assert.Equal(t, fullA, f.store.choosePayloadContent(n))
		fullA.weight = 0
		emptyA.weight = 0
	})

	t.Run("empty has more weight returns empty", func(t *testing.T) {
		fullA.weight = 5
		emptyA.weight = 10
		assert.Equal(t, emptyA, f.store.choosePayloadContent(n))
		fullA.weight = 0
		emptyA.weight = 0
	})

	t.Run("equal weight not previous slot returns full", func(t *testing.T) {
		driftGenesisTime(f, 3, 0)
		assert.Equal(t, fullA, f.store.choosePayloadContent(n))
	})

	t.Run("equal weight previous slot with extend returns full", func(t *testing.T) {
		driftGenesisTime(f, 2, 0)
		f.store.proposerBoostRoot = [32]byte{}
		assert.Equal(t, fullA, f.store.choosePayloadContent(n))
	})

	t.Run("equal weight previous slot without extend returns empty", func(t *testing.T) {
		driftGenesisTime(f, 2, 0)
		rootB := indexToHash(2)
		blockHashB := indexToHash(200)
		nonMatchingHash := indexToHash(999)
		st, roblock, err := prepareGloasForkchoiceState(ctx, 2, rootB, rootA, blockHashB, nonMatchingHash, 0, 0)
		require.NoError(t, err)
		require.NoError(t, f.InsertNode(ctx, st, roblock))
		f.store.proposerBoostRoot = rootB
		assert.Equal(t, emptyA, f.store.choosePayloadContent(n))
	})
}

func TestGloasForkedBranches(t *testing.T) {
	f := setupGloas(t, 1, 1)
	s := f.store
	ctx := t.Context()
	balances := make([]uint64, 64)
	for i := range balances {
		balances[i] = 10
	}
	f.justifiedBalances = balances
	s.committeeWeight = uint64(len(balances)*10) / uint64(params.BeaconConfig().SlotsPerEpoch)
	zeroHash := params.BeaconConfig().ZeroHash

	// Build:
	//   genesis(full)
	//       |
	//     A(pending) -- slot 32
	//     /        \
	//   A(empty)  A(full)
	//     |          |
	//   B(pending) C(pending) -- slot 33
	//     |          |
	//   B(empty)  C(empty) + C(full)

	slotA := primitives.Slot(32)
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	driftGenesisTime(f, slotA, 0)
	st, blk, err := prepareGloasForkchoiceState(ctx, slotA, rootA, zeroHash, blockHashA, zeroHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	slotB := slotA + 1
	driftGenesisTime(f, slotB, 0)
	require.NoError(t, f.NewSlot(ctx, slotB))

	// B builds on A(empty) — non-matching parent hash. Gets proposer boost.
	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	nonMatchingHash := indexToHash(999)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotB, rootB, rootA, blockHashB, nonMatchingHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	// C builds on A(full) — matching blockHashA.
	rootC := indexToHash(3)
	blockHashC := indexToHash(300)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotB, rootC, rootA, blockHashC, blockHashA, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	pe, err = prepareGloasForkchoicePayload(rootC)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	emptyA := s.emptyNodeByRoot[rootA]
	fullA := s.fullNodeByRoot[rootA]
	emptyB := s.emptyNodeByRoot[rootB]
	emptyC := s.emptyNodeByRoot[rootC]
	fullC := s.fullNodeByRoot[rootC]

	// B wins via proposer boost. And no payload attestations for A's payload yet, so A(empty) wins over A(full).
	headRoot, err := f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootB, headRoot)

	assert.Equal(t, uint64(0), emptyB.weight)
	assert.Equal(t, uint64(8), emptyB.node.weight) // proposer boost applied (no equivocation evidence)
	assert.Equal(t, uint64(0), emptyC.weight)
	assert.Equal(t, uint64(0), fullC.weight)
	assert.Equal(t, uint64(0), emptyC.node.weight)
	assert.Equal(t, uint64(0), emptyA.weight)
	assert.Equal(t, uint64(0), fullA.weight)
	assert.Equal(t, uint64(8), emptyA.node.weight)

	// Attestations shift head to C.
	// Validators 0,1 vote for B (payloadStatus=false → pending B).
	f.ProcessAttestation(ctx, []uint64{0, 1}, rootB, slotB, false)

	f.ProcessAttestation(ctx, []uint64{2, 3, 4}, rootC, slotB, false)

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootC, headRoot)

	assert.Equal(t, uint64(0), emptyB.weight)
	assert.Equal(t, uint64(28), emptyB.node.weight)
	assert.Equal(t, uint64(0), fullC.weight)
	assert.Equal(t, uint64(0), emptyC.weight)
	assert.Equal(t, uint64(30), emptyC.node.weight)
	assert.Equal(t, uint64(20), emptyA.weight)
	assert.Equal(t, uint64(30), fullA.weight)

	// Move to slot 34, boost clears.
	slot34 := slotB + 1
	driftGenesisTime(f, slot34, 0)
	require.NoError(t, f.NewSlot(ctx, slot34))

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootC, headRoot)

	assert.Equal(t, uint64(20), emptyB.node.weight)
	assert.Equal(t, uint64(30), emptyC.node.weight)
	assert.Equal(t, uint64(20), emptyA.weight)
	assert.Equal(t, uint64(30), fullA.weight)

	// More attestations for B overtake C.
	f.ProcessAttestation(ctx, []uint64{5, 6, 7, 8}, rootB, slot34, false)

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootB, headRoot)

	assert.Equal(t, uint64(60), emptyB.node.weight)
	assert.Equal(t, uint64(30), emptyC.node.weight)
	assert.Equal(t, uint64(60), emptyA.weight)
	assert.Equal(t, uint64(30), fullA.weight)
}

func TestGloasPTCOverridesProposerBoost(t *testing.T) {
	f := setupGloas(t, 1, 1)
	s := f.store
	ctx := t.Context()
	balances := make([]uint64, 64)
	for i := range balances {
		balances[i] = 10
	}
	f.justifiedBalances = balances
	s.committeeWeight = uint64(len(balances)*10) / uint64(params.BeaconConfig().SlotsPerEpoch)
	zeroHash := params.BeaconConfig().ZeroHash

	slotA := primitives.Slot(32)
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	driftGenesisTime(f, slotA, 0)
	st, blk, err := prepareGloasForkchoiceState(ctx, slotA, rootA, zeroHash, blockHashA, zeroHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	// PTC quorum for A's payload.
	emptyA := s.emptyNodeByRoot[rootA]
	for i := range uint64(fieldparams.PTCSize) {
		emptyA.node.payloadAvailabilityVote.SetBitAt(i, true)
		emptyA.node.payloadDataAvailabilityVote.SetBitAt(i, true)
	}

	slotB := slotA + 1
	driftGenesisTime(f, slotB, 0)
	require.NoError(t, f.NewSlot(ctx, slotB))

	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	nonMatchingHash := indexToHash(999)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotB, rootB, rootA, blockHashB, nonMatchingHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	rootC := indexToHash(3)
	blockHashC := indexToHash(300)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotB, rootC, rootA, blockHashC, blockHashA, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	fullA := s.fullNodeByRoot[rootA]
	emptyB := s.emptyNodeByRoot[rootB]
	emptyC := s.emptyNodeByRoot[rootC]

	// C wins despite B having proposer boost.
	// After boost removal weights tie at 0; PTC quorum on A makes
	// shouldExtendPayload return true, so choosePayloadContent picks fullA → C.
	headRoot, err := f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootC, headRoot)

	assert.Equal(t, uint64(8), emptyB.node.weight) // proposer boost applied (no equivocation evidence)
	assert.Equal(t, uint64(0), emptyC.node.weight)
	assert.Equal(t, uint64(0), emptyA.weight)
	assert.Equal(t, uint64(0), fullA.weight)

	// Equal attestations on both sides, PTC still tips to C.
	f.ProcessAttestation(ctx, []uint64{0, 1}, rootB, slotB, false)
	f.ProcessAttestation(ctx, []uint64{2, 3}, rootC, slotB, false)

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootC, headRoot)

	// emptyA.weight = 20 (B votes), fullA.weight = 20 (C votes) → tied, PTC wins.
	assert.Equal(t, uint64(28), emptyB.node.weight)
	assert.Equal(t, uint64(20), emptyC.node.weight)
	assert.Equal(t, uint64(20), emptyA.weight)
	assert.Equal(t, uint64(20), fullA.weight)

	f.ProcessAttestation(ctx, []uint64{4}, rootB, slotB, false)

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootB, headRoot)

	assert.Equal(t, uint64(38), emptyB.node.weight)
	assert.Equal(t, uint64(20), emptyC.node.weight)
	assert.Equal(t, uint64(30), emptyA.weight)
	assert.Equal(t, uint64(20), fullA.weight)
}

func TestSetPTCVote(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	root := indexToHash(1)
	blockHash := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, root, params.BeaconConfig().ZeroHash, blockHash, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	t.Run("unknown root is no-op", func(t *testing.T) {
		f.SetPTCVote(indexToHash(999), 0, true, true)
		en := f.store.emptyNodeByRoot[root]
		require.NotNil(t, en)
		assert.Equal(t, uint64(0), en.node.payloadAttesters.Count())
	})

	t.Run("payload present only", func(t *testing.T) {
		f.SetPTCVote(root, 5, true, false)
		en := f.store.emptyNodeByRoot[root]
		require.NotNil(t, en)
		assert.Equal(t, true, en.node.payloadAvailabilityVote.BitAt(5))
		assert.Equal(t, false, en.node.payloadDataAvailabilityVote.BitAt(5))
		assert.Equal(t, true, en.node.payloadAttesters.BitAt(5))
	})

	t.Run("blob data available only", func(t *testing.T) {
		f.SetPTCVote(root, 7, false, true)
		en := f.store.emptyNodeByRoot[root]
		require.NotNil(t, en)
		assert.Equal(t, false, en.node.payloadAvailabilityVote.BitAt(7))
		assert.Equal(t, true, en.node.payloadDataAvailabilityVote.BitAt(7))
		assert.Equal(t, true, en.node.payloadAttesters.BitAt(7))
	})

	t.Run("both flags", func(t *testing.T) {
		f.SetPTCVote(root, 10, true, true)
		en := f.store.emptyNodeByRoot[root]
		require.NotNil(t, en)
		assert.Equal(t, true, en.node.payloadAvailabilityVote.BitAt(10))
		assert.Equal(t, true, en.node.payloadDataAvailabilityVote.BitAt(10))
		assert.Equal(t, true, en.node.payloadAttesters.BitAt(10))
	})

	t.Run("neither flag", func(t *testing.T) {
		f.SetPTCVote(root, 15, false, false)
		en := f.store.emptyNodeByRoot[root]
		require.NotNil(t, en)
		assert.Equal(t, false, en.node.payloadAvailabilityVote.BitAt(15))
		assert.Equal(t, false, en.node.payloadDataAvailabilityVote.BitAt(15))
		assert.Equal(t, true, en.node.payloadAttesters.BitAt(15))
	})

	t.Run("later vote overwrites earlier", func(t *testing.T) {
		f.SetPTCVote(root, 5, false, true)
		en := f.store.emptyNodeByRoot[root]
		require.NotNil(t, en)
		assert.Equal(t, false, en.node.payloadAvailabilityVote.BitAt(5))
		assert.Equal(t, true, en.node.payloadDataAvailabilityVote.BitAt(5))
		assert.Equal(t, true, en.node.payloadAttesters.BitAt(5))
	})

	t.Run("attester count reflects distinct voters", func(t *testing.T) {
		en := f.store.emptyNodeByRoot[root]
		require.NotNil(t, en)
		assert.Equal(t, uint64(4), en.node.payloadAttesters.Count())
	})
}

func TestPTCVotedEarlyAndAvailableAndLate(t *testing.T) {
	setupForkchoice := func(t *testing.T) (*ForkChoice, [32]byte) {
		t.Helper()
		f := setupGloas(t, 0, 0)
		ctx := t.Context()
		root := indexToHash(1)
		blockHash := indexToHash(100)
		st, roblock, err := prepareGloasForkchoiceState(ctx, 1, root, params.BeaconConfig().ZeroHash, blockHash, params.BeaconConfig().ZeroHash, 0, 0)
		require.NoError(t, err)
		require.NoError(t, f.InsertNode(ctx, st, roblock))
		return f, root
	}

	t.Run("unknown root", func(t *testing.T) {
		f, _ := setupForkchoice(t)
		root := indexToHash(999)
		assert.Equal(t, false, f.PTCVotedEarlyAndAvailable(root))
		assert.Equal(t, false, f.PTCVotedLate(root))
	})

	t.Run("early requires payload and blob data majorities", func(t *testing.T) {
		f, root := setupForkchoice(t)
		majority := uint64(fieldparams.PTCSize/2) + 1
		for i := range majority {
			f.SetPTCVote(root, i, true, true)
		}
		assert.Equal(t, true, f.PTCVotedEarlyAndAvailable(root))
		assert.Equal(t, false, f.PTCVotedLate(root))
	})

	t.Run("blob data unavailable majority is a late verdict", func(t *testing.T) {
		f, root := setupForkchoice(t)
		majority := uint64(fieldparams.PTCSize/2) + 1
		for i := range majority {
			f.SetPTCVote(root, i, true, false)
		}
		assert.Equal(t, false, f.PTCVotedEarlyAndAvailable(root))
		assert.Equal(t, true, f.PTCVotedLate(root))
	})

	t.Run("late requires payload not present majority", func(t *testing.T) {
		f, root := setupForkchoice(t)
		majority := uint64(fieldparams.PTCSize/2) + 1
		for i := range majority {
			f.SetPTCVote(root, i, false, false)
		}
		assert.Equal(t, false, f.PTCVotedEarlyAndAvailable(root))
		assert.Equal(t, true, f.PTCVotedLate(root))
	})

	t.Run("half is not a majority", func(t *testing.T) {
		f, root := setupForkchoice(t)
		half := uint64(fieldparams.PTCSize / 2)
		for i := range half {
			f.SetPTCVote(root, i, false, false)
		}
		assert.Equal(t, false, f.PTCVotedEarlyAndAvailable(root))
		assert.Equal(t, false, f.PTCVotedLate(root))
	})
}

func TestForkChoiceDumpV2(t *testing.T) {
	f := setupGloas(t, 0, 0)
	params.BeaconConfig().GloasForkEpoch = 1
	f.SetGenesisTime(time.Now())
	gloasSlot := params.BeaconConfig().SlotsPerEpoch
	ctx := t.Context()
	zeroHash := params.BeaconConfig().ZeroHash
	require.NoError(t, f.SetOptimisticToValid(ctx, zeroHash))

	rootA, rootB, rootC := indexToHash(1), indexToHash(2), indexToHash(3)
	blockHashA := indexToHash(100)
	st, blk, err := prepareGloasForkchoiceState(ctx, gloasSlot, rootA, zeroHash, blockHashA, zeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))
	justifiedRoot := indexToHash(21)
	f.store.emptyNodeByRoot[rootA].node.unrealizedJustified = forkchoicetypes.Checkpoint{Epoch: 2, Root: justifiedRoot}
	f.store.emptyNodeByRoot[rootA].node.justifiedEpoch = 2
	f.store.emptyNodeByRoot[rootA].node.finalizedEpoch = 1
	f.store.emptyNodeByRoot[rootA].node.weight = 11
	f.store.emptyNodeByRoot[rootA].weight = 12
	f.store.fullNodeByRoot[rootA].weight = 13

	st, blk, err = prepareGloasForkchoiceState(ctx, gloasSlot+1, rootB, rootA, indexToHash(200), zeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))
	st, blk, err = prepareGloasForkchoiceState(ctx, gloasSlot+1, rootC, rootA, indexToHash(300), blockHashA, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	f.SetPTCVote(rootA, 1, true, true)
	f.SetPTCVote(rootA, 2, true, false)
	f.SetPTCVote(rootA, 3, false, false)
	dump, err := f.ForkChoiceDumpV2(ctx)
	require.NoError(t, err)
	require.Equal(t, 8, len(dump.ForkChoiceNodes))

	byRoot := make(map[[32]byte]map[forkchoice2.PayloadStatus]*forkchoice2.NodeV2)
	for _, n := range dump.ForkChoiceNodes {
		r := [32]byte(n.BlockRoot)
		if byRoot[r] == nil {
			byRoot[r] = make(map[forkchoice2.PayloadStatus]*forkchoice2.NodeV2)
		}
		byRoot[r][n.PayloadStatus] = n
	}

	t.Run("pre-Gloas block has one full node", func(t *testing.T) {
		require.Equal(t, 1, len(byRoot[zeroHash]))
		n := byRoot[zeroHash][forkchoice2.PayloadStatusFull]
		require.NotNil(t, n)
		require.Equal(t, true, n.ParentPayloadStatus == nil)
		assert.Equal(t, uint64(0), n.PayloadAttesterCount)
	})
	t.Run("node variants retain checkpoints and PTC counts", func(t *testing.T) {
		for _, status := range []forkchoice2.PayloadStatus{forkchoice2.PayloadStatusPending, forkchoice2.PayloadStatusEmpty, forkchoice2.PayloadStatusFull} {
			n := byRoot[rootA][status]
			require.NotNil(t, n, "%s", status)
			assert.DeepEqual(t, &ethpb.Checkpoint{Epoch: 2, Root: justifiedRoot[:]}, n.JustifiedCheckpoint, "%s", status)
			assert.DeepEqual(t, &ethpb.Checkpoint{Epoch: 1, Root: rootA[:]}, n.FinalizedCheckpoint, "%s", status)
			assert.Equal(t, uint64(3), n.PayloadAttesterCount, "%s", status)
			assert.Equal(t, uint64(2), n.PayloadAvailabilityYesCount, "%s", status)
			assert.Equal(t, uint64(1), n.PayloadDataAvailabilityYesCount, "%s", status)
		}
	})
	t.Run("parents and execution status follow each variant", func(t *testing.T) {
		for _, tc := range []struct {
			root         [32]byte
			status       forkchoice2.PayloadStatus
			parentRoot   [32]byte
			parentStatus forkchoice2.PayloadStatus
			hash         [32]byte
			validity     forkchoice2.NodeValidity
			weight       uint64
		}{
			{rootA, forkchoice2.PayloadStatusPending, zeroHash, forkchoice2.PayloadStatusFull, zeroHash, forkchoice2.Valid, 11},
			{rootA, forkchoice2.PayloadStatusEmpty, rootA, forkchoice2.PayloadStatusPending, zeroHash, forkchoice2.Valid, 12},
			{rootA, forkchoice2.PayloadStatusFull, rootA, forkchoice2.PayloadStatusPending, blockHashA, forkchoice2.Optimistic, 13},
			{rootB, forkchoice2.PayloadStatusPending, rootA, forkchoice2.PayloadStatusEmpty, zeroHash, forkchoice2.Valid, 0},
			{rootC, forkchoice2.PayloadStatusPending, rootA, forkchoice2.PayloadStatusFull, blockHashA, forkchoice2.Optimistic, 0},
		} {
			n := byRoot[tc.root][tc.status]
			require.NotNil(t, n)
			require.NotNil(t, n.ParentPayloadStatus)
			assert.DeepEqual(t, tc.parentRoot[:], n.ParentRoot, "%x/%s", tc.root, tc.status)
			assert.Equal(t, tc.parentStatus, *n.ParentPayloadStatus, "%x/%s", tc.root, tc.status)
			assert.DeepEqual(t, tc.hash[:], n.ExecutionBlockHash, "%x/%s", tc.root, tc.status)
			assert.Equal(t, tc.validity, n.Validity, "%x/%s", tc.root, tc.status)
			assert.Equal(t, tc.weight, n.Weight, "%x/%s", tc.root, tc.status)
		}
	})
	t.Run("validity follows the included execution payload", func(t *testing.T) {
		require.NoError(t, f.SetOptimisticToValid(ctx, rootA))
		dump, err := f.ForkChoiceDumpV2(ctx)
		require.NoError(t, err)
		for _, node := range dump.ForkChoiceNodes {
			assert.Equal(t, forkchoice2.Valid, node.Validity, "%x/%s", node.BlockRoot, node.PayloadStatus)
		}
	})
	t.Run("pruning preserves parent root and execution hash", func(t *testing.T) {
		f.store.emptyNodeByRoot[rootC].node.justifiedEpoch = 1
		f.store.emptyNodeByRoot[rootC].node.finalizedEpoch = 1
		f.store.finalizedCheckpoint.Root = rootC
		require.NoError(t, f.store.prune(ctx))
		dump, err := f.ForkChoiceDumpV2(ctx)
		require.NoError(t, err)
		require.Equal(t, 2, len(dump.ForkChoiceNodes))
		n := dump.ForkChoiceNodes[0]
		assert.DeepEqual(t, rootA[:], n.ParentRoot)
		assert.Equal(t, true, n.ParentPayloadStatus == nil)
		assert.DeepEqual(t, blockHashA[:], n.ExecutionBlockHash)
		assert.Equal(t, forkchoice2.Valid, n.Validity)
		assert.DeepEqual(t, &ethpb.Checkpoint{Epoch: 1, Root: zeroHash[:]}, n.JustifiedCheckpoint)
		assert.DeepEqual(t, &ethpb.Checkpoint{Epoch: 1, Root: zeroHash[:]}, n.FinalizedCheckpoint)
		assert.DeepEqual(t, rootC[:], dump.ForkChoiceNodes[1].ParentRoot)
		assert.Equal(t, forkchoice2.PayloadStatusPending, *dump.ForkChoiceNodes[1].ParentPayloadStatus)
	})
}

func TestGloasDeepForkWeightPropagation(t *testing.T) {
	f := setupGloas(t, 1, 1)
	s := f.store
	ctx := t.Context()
	balances := make([]uint64, 64)
	for i := range balances {
		balances[i] = 10
	}
	f.justifiedBalances = balances
	s.committeeWeight = uint64(len(balances)*10) / uint64(params.BeaconConfig().SlotsPerEpoch)
	zeroHash := params.BeaconConfig().ZeroHash

	// Build:
	//   genesis(full)
	//       |
	//     A(pending) -- slot 32
	//       |
	//     A(full)
	//       |
	//     B(pending) -- slot 33
	//     /        \
	//   B(empty)  B(full)
	//     |          |
	//   C(pending) D(pending) -- slot 34
	//     |          |
	//   C(empty)  D(empty) + D(full)

	slotA := primitives.Slot(32)
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	driftGenesisTime(f, slotA, 0)
	st, blk, err := prepareGloasForkchoiceState(ctx, slotA, rootA, zeroHash, blockHashA, zeroHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	slotB := slotA + 1
	driftGenesisTime(f, slotB, 0)
	require.NoError(t, f.NewSlot(ctx, slotB))

	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotB, rootB, rootA, blockHashB, blockHashA, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	pe, err = prepareGloasForkchoicePayload(rootB)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	slotC := slotB + 1
	driftGenesisTime(f, slotC, 0)
	require.NoError(t, f.NewSlot(ctx, slotC))

	// C builds on B(empty) — non-matching hash. Gets proposer boost.
	rootC := indexToHash(3)
	blockHashC := indexToHash(300)
	nonMatchingHash := indexToHash(999)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotC, rootC, rootB, blockHashC, nonMatchingHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	// D builds on B(full) — matching blockHashB.
	rootD := indexToHash(4)
	blockHashD := indexToHash(400)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotC, rootD, rootB, blockHashD, blockHashB, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	pe, err = prepareGloasForkchoicePayload(rootD)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	emptyB := s.emptyNodeByRoot[rootB]
	fullB := s.fullNodeByRoot[rootB]
	emptyC := s.emptyNodeByRoot[rootC]
	emptyD := s.emptyNodeByRoot[rootD]
	fullD := s.fullNodeByRoot[rootD]

	// C wins via proposer boost.
	headRoot, err := f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootC, headRoot)

	assert.Equal(t, uint64(8), emptyC.node.weight) // proposer boost applied (no equivocation evidence)
	assert.Equal(t, uint64(0), emptyD.node.weight)
	assert.Equal(t, uint64(0), emptyB.weight)
	assert.Equal(t, uint64(0), fullB.weight)
	assert.Equal(t, uint64(8), emptyB.node.weight)

	// Attestations at different levels.
	// Validators 0,1 vote for C (payloadStatus=false → pending C).
	f.ProcessAttestation(ctx, []uint64{0, 1}, rootC, slotC, false)

	// Vote slot must be later than D's slot: same-slot votes cannot be payload-present.
	f.ProcessAttestation(ctx, []uint64{2, 3, 4}, rootD, slotC+1, true)
	// Validators 5,6 vote for B (payloadStatus=true → fullB).
	f.ProcessAttestation(ctx, []uint64{5, 6}, rootB, slotC, true)

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootD, headRoot)

	assert.Equal(t, uint64(28), emptyC.node.weight)
	assert.Equal(t, uint64(30), fullD.weight)
	assert.Equal(t, uint64(30), emptyD.node.weight)
	assert.Equal(t, uint64(20), emptyB.weight)
	assert.Equal(t, uint64(50), fullB.weight)
	assert.Equal(t, uint64(78), emptyB.node.weight)

	// Heavy votes for C branch flip the head back.
	f.ProcessAttestation(ctx, []uint64{7, 8, 9, 10, 11}, rootC, slotC, false)

	headRoot, err = f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootC, headRoot)

	assert.Equal(t, uint64(78), emptyC.node.weight)
	assert.Equal(t, uint64(30), emptyD.node.weight)
	assert.Equal(t, uint64(70), emptyB.weight)
	assert.Equal(t, uint64(50), fullB.weight)
}

func TestCanonicalNodeAtSlot(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()
	zeroHash := params.BeaconConfig().ZeroHash

	// Insert block A at slot 1 building on genesis.
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, blk, err := prepareGloasForkchoiceState(ctx, 1, rootA, zeroHash, blockHashA, zeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	// Insert payload for A.
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	// Insert block B at slot 2 building on A(full).
	rootB := indexToHash(2)
	blockHashB := indexToHash(101)
	driftGenesisTime(f, 2, 0)
	require.NoError(t, f.NewSlot(ctx, 2))
	st, blk, err = prepareGloasForkchoiceState(ctx, 2, rootB, rootA, blockHashB, blockHashA, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	// Compute head so headNode is set.
	headRoot, err := f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootB, headRoot)

	// Slot 0 (genesis): should return the genesis root.
	root, full := f.CanonicalNodeAtSlot(0)
	assert.Equal(t, zeroHash, root)
	assert.Equal(t, true, full)

	// Slot 1: A has a payload, should return full=true.
	root, full = f.CanonicalNodeAtSlot(1)
	assert.Equal(t, rootA, root)
	assert.Equal(t, true, full)

	// Slot 2 is the current wall clock slot, so it returns the pending node (full=false).
	root, full = f.CanonicalNodeAtSlot(2)
	assert.Equal(t, rootB, root)
	assert.Equal(t, false, full)
}

func TestCanonicalNodeAtSlot_EmptyPayload(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()
	zeroHash := params.BeaconConfig().ZeroHash

	// Insert block A at slot 1 without a payload.
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, blk, err := prepareGloasForkchoiceState(ctx, 1, rootA, zeroHash, blockHashA, zeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	// Insert block B at slot 2 building on A(empty).
	rootB := indexToHash(2)
	blockHashB := indexToHash(101)
	driftGenesisTime(f, 2, 0)
	require.NoError(t, f.NewSlot(ctx, 2))
	st, blk, err = prepareGloasForkchoiceState(ctx, 2, rootB, rootA, blockHashB, zeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	headRoot, err := f.Head(ctx)
	require.NoError(t, err)
	require.Equal(t, rootB, headRoot)

	// Slot 1: A has no payload, so full should be false.
	root, full := f.CanonicalNodeAtSlot(1)
	assert.Equal(t, rootA, root)
	assert.Equal(t, false, full)
}

func TestCanonicalNodeAtSlot_NilHead(t *testing.T) {
	f := setupGloas(t, 0, 0)

	// headNode is nil before calling Head.
	f.store.headNode = nil
	root, full := f.CanonicalNodeAtSlot(0)
	assert.Equal(t, [32]byte{}, root)
	assert.Equal(t, false, full)
}

func TestCanonicalNodeAtSlot_NilParent(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()
	zeroHash := params.BeaconConfig().ZeroHash

	// Compute head so headNode is set to genesis.
	_, err := f.Head(ctx)
	require.NoError(t, err)

	// Simulate a checkpoint-synced tree where the root is at a nonzero slot.
	// The genesis node's parent is nil, so walking past it must not panic.
	genesisNode := f.store.emptyNodeByRoot[zeroHash].node
	genesisNode.slot = 5
	f.store.headNode = genesisNode
	root, full := f.CanonicalNodeAtSlot(3)
	assert.Equal(t, [32]byte{}, root)
	assert.Equal(t, false, full)
}

func TestFullHead_FullPayload(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()
	zeroHash := params.BeaconConfig().ZeroHash

	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, blk, err := prepareGloasForkchoiceState(ctx, 1, rootA, zeroHash, blockHashA, zeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	driftGenesisTime(f, 1, 0)
	require.NoError(t, f.NewSlot(ctx, 1))

	hr, bh, full, err := f.FullHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, rootA, hr)
	assert.Equal(t, blockHashA, bh)
	assert.Equal(t, true, full)
}

func TestFullHead_EmptyPayload(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()
	zeroHash := params.BeaconConfig().ZeroHash

	// Insert block A at slot 1 with payload.
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, blk, err := prepareGloasForkchoiceState(ctx, 1, rootA, zeroHash, blockHashA, zeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	// Insert block B at slot 2 without payload.
	rootB := indexToHash(2)
	blockHashB := indexToHash(101)
	driftGenesisTime(f, 2, 0)
	require.NoError(t, f.NewSlot(ctx, 2))
	st, blk, err = prepareGloasForkchoiceState(ctx, 2, rootB, rootA, blockHashB, blockHashA, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	// Head is B (empty), so blockHash should come from ancestor A.
	hr, bh, full, err := f.FullHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, rootB, hr)
	assert.Equal(t, blockHashA, bh)
	assert.Equal(t, false, full)
}

// TestFullHead_PreGloasBlock_ReturnsFalse verifies that FullHead returns full=false
// for pre-Gloas (Fulu) blocks even though the fork choice store internally creates a
// fullNodeByRoot entry with full=true for them (for EL optimistic validation tracking).
// Without the epoch guard in FullHead, isNewHead would spuriously fire every ticker
// tick because FullHead returned full=true while saveHead stored head.full=false.
func TestFullHead_PreGloasBlock_ReturnsTrue(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig()
	cfg.GloasForkEpoch = 100 // Gloas activates far in the future; slot 1 is pre-Gloas
	params.OverrideBeaconConfig(cfg)

	f := setup(0, 0)
	ctx := t.Context()
	zeroHash := params.BeaconConfig().ZeroHash

	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, blk, err := prepareForkchoiceState(ctx, 1, rootA, zeroHash, blockHashA, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	driftGenesisTime(f, 1, 0)
	require.NoError(t, f.NewSlot(ctx, 1))

	hr, _, full, err := f.FullHead(ctx)
	require.NoError(t, err)
	assert.Equal(t, rootA, hr)
	assert.Equal(t, true, full, "pre-Gloas block must return full=true from FullHead")
}

func TestUpdateBalances_SlotChangeMovesBalance(t *testing.T) {
	f := setupGloas(t, 1, 1)
	ctx := t.Context()
	zeroHash := params.BeaconConfig().ZeroHash

	// Insert block B at slot 100 and block C at slot 101.
	slotB := primitives.Slot(100)
	rootB := indexToHash(1)
	blockHashB := indexToHash(100)
	driftGenesisTime(f, slotB, 0)
	st, blk, err := prepareGloasForkchoiceState(ctx, slotB, rootB, zeroHash, blockHashB, zeroHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	slotC := primitives.Slot(101)
	rootC := indexToHash(2)
	blockHashC := indexToHash(200)
	driftGenesisTime(f, slotC, 0)
	// Use zeroHash as parentBlockHash so C builds on B's empty node (no full node needed).
	st, blk, err = prepareGloasForkchoiceState(ctx, slotC, rootC, rootB, blockHashC, zeroHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	s := f.store
	validatorBalance := uint64(32000000000)
	f.justifiedBalances = []uint64{validatorBalance}

	// Step 1: Validator attests for block B at slot 100 (same slot as block) with payloadStatus=false.
	// resolveVoteNode(B, 100, false) → pending = (100 == 100) = true → Node.balance.
	f.votes = []Vote{
		{currentRoot: zeroHash, nextRoot: rootB, nextSlot: slotB, currentSlot: 0, nextPayloadStatus: false, currentPayloadStatus: false},
	}
	require.NoError(t, f.updateBalances())

	emptyB := s.emptyNodeByRoot[rootB]
	require.NotNil(t, emptyB)
	assert.Equal(t, validatorBalance, emptyB.node.balance, "balance should be in Node.balance (pending)")
	assert.Equal(t, uint64(0), emptyB.balance, "PayloadNode.balance should be zero")

	// Step 2: Validator re-attests for the same block B but at slot 140 (new epoch, different slot).
	// payloadStatus and root are unchanged, only the slot changes.
	laterSlot := primitives.Slot(140)
	f.votes[0].nextSlot = laterSlot
	// nextRoot is still B, nextPayloadStatus is still false.

	// Step 3: updateBalances should detect the slot change and reprocess.
	// It should subtract from Node.balance (pending, old slot 100==100) and
	// add to PayloadNode.balance (non-pending, new slot 140!=100).
	require.NoError(t, f.updateBalances())

	assert.Equal(t, uint64(0), emptyB.node.balance, "Node.balance should be zero after slot change moved balance out")
	assert.Equal(t, validatorBalance, emptyB.balance, "balance should have moved to PayloadNode.balance (non-pending)")

	// Step 4: Validator switches vote to block C at slot 101.
	// The subtract from B should now correctly target PayloadNode.balance (non-pending).
	f.votes[0].nextRoot = rootC
	f.votes[0].nextSlot = slotC
	require.NoError(t, f.updateBalances())

	// B's balances should both be zero (balance was correctly subtracted).
	assert.Equal(t, uint64(0), emptyB.node.balance, "Node.balance should remain zero")
	assert.Equal(t, uint64(0), emptyB.balance, "PayloadNode.balance should be zero after vote moved to C")

	// C should have received the balance.
	emptyC := s.emptyNodeByRoot[rootC]
	require.NotNil(t, emptyC)
	// slot 101 == C.node.slot(101) → pending=true → Node.balance
	assert.Equal(t, validatorBalance, emptyC.node.balance, "C should have the validator's balance")
}

func TestLatestCanonicalHashForRoot_SameParentReorg(t *testing.T) {
	f := setupGloas(t, 1, 1)
	ctx := t.Context()
	s := f.store
	zeroHash := params.BeaconConfig().ZeroHash

	balances := make([]uint64, 64)
	for i := range balances {
		balances[i] = 10
	}
	f.justifiedBalances = balances
	s.committeeWeight = uint64(len(balances)*10) / uint64(params.BeaconConfig().SlotsPerEpoch)

	// Slot A at epoch boundary (slot 32). Bid blockHashA, parentHash = genesis (zeroHash).
	slotA := primitives.Slot(32)
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	driftGenesisTime(f, slotA, 0)
	st, blk, err := prepareGloasForkchoiceState(ctx, slotA, rootA, zeroHash, blockHashA, zeroHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))
	// Insert payload for A.
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	// Slot B at slot 33. Bid blockHashB, parentHash = zeroHash (same EL parent as A!).
	// This means B builds on A's EMPTY node, not A's full node.
	slotB := primitives.Slot(33)
	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	driftGenesisTime(f, slotB, 0)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotB, rootB, rootA, blockHashB, zeroHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))
	// Insert payload for B.
	pe, err = prepareGloasForkchoicePayload(rootB)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	// Slot C at slot 34, building on B's full node.
	slotC := primitives.Slot(34)
	rootC := indexToHash(3)
	blockHashC := indexToHash(300)
	driftGenesisTime(f, slotC, 0)
	st, blk, err = prepareGloasForkchoiceState(ctx, slotC, rootC, rootB, blockHashC, blockHashB, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	// Verify B builds on A's empty node.
	nodeB := s.emptyNodeByRoot[rootB]
	require.NotNil(t, nodeB)
	emptyA := s.emptyNodeByRoot[rootA]
	require.NotNil(t, emptyA)
	require.Equal(t, emptyA, nodeB.node.parent, "B should build on A's empty node")

	// Give the empty path weight so choosePayloadContent picks empty for A.
	// B is a child of emptyA, so emptyA gets weight while fullA stays at 0.
	emptyA.weight = 100
	fullA := s.fullNodeByRoot[rootA]
	require.NotNil(t, fullA)
	fullA.weight = 0

	// Verify choosePayloadContent picks empty for A.
	pn := s.choosePayloadContent(emptyA.node)
	require.Equal(t, false, pn.full, "canonical choice for A should be empty")

	// latestCanonicalHashForRoot(rootA) should return the parent hash
	// (genesis = zeroHash), NOT blockHashA.
	f.store.unrealizedJustifiedCheckpoint.Root = rootA
	got := f.UnrealizedJustifiedPayloadBlockHash()
	require.NotEqual(t, blockHashA, got, "should NOT return A's reorged-out payload hash")
	require.Equal(t, zeroHash, got, "should return the common EL ancestor hash (genesis)")
}

// Regression test for the prune fix that removes children of the full
// finalized node with slot <= checkpointMaxSlot. Without the fix, a child
// built on the full payload of the finalized block survives in
// fullNodeByRoot/emptyNodeByRoot and can later trigger a panic.
func TestStore_Prune_IncompatibleFullFinalizedChildren(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	// Block A at slot 30 (epoch 0), child of genesis.
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 30, rootA, params.BeaconConfig().ZeroHash, blockHashA, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	// Insert payload for A so fullNodeByRoot[A] exists.
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	// Block C at slot 31 builds on full A.
	rootC := indexToHash(2)
	blockHashC := indexToHash(101)
	st, roblock, err = prepareGloasForkchoiceState(ctx, 31, rootC, rootA, blockHashC, blockHashA, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	s := f.store
	fullA := s.fullNodeByRoot[rootA]
	require.NotNil(t, fullA)
	require.Equal(t, 1, len(fullA.children))
	require.Equal(t, rootC, fullA.children[0].root)
	require.NotNil(t, s.emptyNodeByRoot[rootC])

	// Finalize A in epoch 1: checkpointMaxSlot = 32, so C (slot 31) is incompatible.
	s.finalizedCheckpoint.Root = rootA
	s.finalizedCheckpoint.Epoch = 1
	require.NoError(t, s.prune(ctx))

	_, emptyOk := s.emptyNodeByRoot[rootC]
	require.Equal(t, false, emptyOk)
	_, fullOk := s.fullNodeByRoot[rootC]
	require.Equal(t, false, fullOk)
}

func TestGasLimit_UnknownRootErrors(t *testing.T) {
	f := setupGloas(t, 0, 0)
	_, err := f.GasLimit(indexToHash(999), [32]byte{})
	require.ErrorContains(t, ErrNilNode.Error(), err)
}

func TestGasLimit_GloasEmptyNodeWalksToFullAncestor(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, rootA, params.BeaconConfig().ZeroHash, blockHashA, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	const gl = uint64(42_000_000)
	env := &ethpb.ExecutionPayloadEnvelope{
		BeaconBlockRoot:       rootA[:],
		ParentBeaconBlockRoot: make([]byte, 32),
		Payload:               &enginev1.ExecutionPayloadGloas{GasLimit: gl, BlockHash: make([]byte, 32), ParentHash: make([]byte, 32)},
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
	}
	pe, err := blocks.WrappedROExecutionPayloadEnvelope(env)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	// Child B builds on full A (matching parent hash) — gas limit lookup walks to full ancestor A.
	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	st, roblock, err = prepareGloasForkchoiceState(ctx, 2, rootB, rootA, blockHashB, blockHashA, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	// B has no full node — GasLimit should walk to A's full ancestor.
	_, hasFullB := f.store.fullNodeByRoot[rootB]
	require.Equal(t, false, hasFullB)

	got, err := f.GasLimit(rootB, blockHashA)
	require.NoError(t, err)
	assert.Equal(t, gl, got)

	// Direct full lookup on A also returns gl.
	got, err = f.GasLimit(rootA, blockHashA)
	require.NoError(t, err)
	assert.Equal(t, gl, got)
}

func TestGasLimit_GloasParentPayloadVsOwnPayload(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	// A is full with gas limit glA.
	rootA := indexToHash(1)
	blockHashA := indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, rootA, params.BeaconConfig().ZeroHash, blockHashA, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))
	const glA = uint64(42_000_000)
	pe, err := blocks.WrappedROExecutionPayloadEnvelope(&ethpb.ExecutionPayloadEnvelope{
		BeaconBlockRoot:       rootA[:],
		ParentBeaconBlockRoot: make([]byte, 32),
		Payload:               &enginev1.ExecutionPayloadGloas{GasLimit: glA, BlockHash: make([]byte, 32), ParentHash: make([]byte, 32)},
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
	})
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	// B builds on A's payload; its own payload is revealed with gas limit glB.
	rootB := indexToHash(2)
	blockHashB := indexToHash(200)
	st, roblock, err = prepareGloasForkchoiceState(ctx, 2, rootB, rootA, blockHashB, blockHashA, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))

	// Before B's payload is imported, a bid on B's own payload cannot be checked,
	// while a bid treating B as empty is checked against A's payload.
	_, err = f.GasLimit(rootB, blockHashB)
	require.ErrorContains(t, "payload for root has not been imported", err)
	got, err := f.GasLimit(rootB, blockHashA)
	require.NoError(t, err)
	assert.Equal(t, glA, got)

	const glB = uint64(43_000_000)
	pe, err = blocks.WrappedROExecutionPayloadEnvelope(&ethpb.ExecutionPayloadEnvelope{
		BeaconBlockRoot:       rootB[:],
		ParentBeaconBlockRoot: rootA[:],
		Payload:               &enginev1.ExecutionPayloadGloas{GasLimit: glB, BlockHash: make([]byte, 32), ParentHash: make([]byte, 32)},
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
	})
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	// A bid with parent_block_root B and parent_block_hash B's payload uses glB.
	got, err = f.GasLimit(rootB, blockHashB)
	require.NoError(t, err)
	assert.Equal(t, glB, got)
	// A bid with parent_block_root B and parent_block_hash A's payload (B treated as empty) still uses glA.
	got, err = f.GasLimit(rootB, blockHashA)
	require.NoError(t, err)
	assert.Equal(t, glA, got)
	// Any other hash is neither B's payload nor the payload B builds on.
	_, err = f.GasLimit(rootB, indexToHash(300))
	require.ErrorContains(t, "neither the root's payload nor its parent payload", err)
	// Unknown root.
	_, err = f.GasLimit(indexToHash(3), blockHashA)
	require.ErrorContains(t, "could not get gas limit for root", err)
}

func TestProcessAttestation_SameSlotPayloadVote(t *testing.T) {
	f := setupGloas(t, 1, 1)
	ctx := t.Context()
	zeroHash := params.BeaconConfig().ZeroHash

	slotA := primitives.Slot(32)
	rootA := indexToHash(1)
	driftGenesisTime(f, slotA, 0)
	st, blk, err := prepareGloasForkchoiceState(ctx, slotA, rootA, zeroHash, indexToHash(100), zeroHash, 1, 1)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, blk))

	// Same-slot payload-present vote is dropped.
	f.ProcessAttestation(ctx, []uint64{0}, rootA, slotA, true)
	require.Equal(t, 0, len(f.votes))

	// Same-slot payload-absent vote is recorded.
	f.ProcessAttestation(ctx, []uint64{0}, rootA, slotA, false)
	require.Equal(t, 1, len(f.votes))
	require.Equal(t, rootA, f.votes[0].nextRoot)
	require.Equal(t, false, f.votes[0].nextPayloadStatus)

	// Later-slot payload-present vote is recorded once the payload is known.
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))
	f.ProcessAttestation(ctx, []uint64{1}, rootA, slotA+1, true)
	require.Equal(t, 2, len(f.votes))
	require.Equal(t, rootA, f.votes[1].nextRoot)
	require.Equal(t, true, f.votes[1].nextPayloadStatus)
}

func TestProcessAttestation_UnknownPayloadVote(t *testing.T) {
	ctx := t.Context()
	zeroHash := params.BeaconConfig().ZeroHash
	validatorBalance := uint64(32000000000)
	slotA := primitives.Slot(32)
	rootA := indexToHash(1)

	// setupA returns a forkchoice with block A inserted as an empty node only.
	setupA := func(t *testing.T) *ForkChoice {
		f := setupGloas(t, 1, 1)
		driftGenesisTime(f, slotA, 0)
		st, blk, err := prepareGloasForkchoiceState(ctx, slotA, rootA, zeroHash, indexToHash(100), zeroHash, 1, 1)
		require.NoError(t, err)
		require.NoError(t, f.InsertNode(ctx, st, blk))
		f.justifiedBalances = []uint64{validatorBalance, validatorBalance}
		return f
	}

	t.Run("no full node drops the vote", func(t *testing.T) {
		f := setupA(t)
		// Validator 0 first votes payload-absent for A.
		f.ProcessAttestation(ctx, []uint64{0}, rootA, slotA+1, false)
		require.Equal(t, 1, len(f.votes))
		before := f.votes[0]

		// A later-epoch payload-present vote for A, whose payload is unknown, is not recorded.
		f.ProcessAttestation(ctx, []uint64{0, 1}, rootA, slotA+params.BeaconConfig().SlotsPerEpoch, true)
		require.Equal(t, 1, len(f.votes))
		assert.DeepEqual(t, before, f.votes[0])
		require.NoError(t, f.updateBalances())

		// The envelope arriving later must not credit the dropped vote to the full node.
		pe, err := prepareGloasForkchoicePayload(rootA)
		require.NoError(t, err)
		require.NoError(t, f.InsertPayload(pe))
		fn := f.store.fullNodeByRoot[rootA]
		require.NotNil(t, fn)
		assert.Equal(t, uint64(0), fn.balance)
		assert.Equal(t, uint64(0), fn.weight)
		assert.Equal(t, validatorBalance, f.store.emptyNodeByRoot[rootA].balance)
	})

	t.Run("full node present counts the vote", func(t *testing.T) {
		f := setupA(t)
		pe, err := prepareGloasForkchoicePayload(rootA)
		require.NoError(t, err)
		require.NoError(t, f.InsertPayload(pe))

		f.ProcessAttestation(ctx, []uint64{0}, rootA, slotA+1, true)
		require.Equal(t, 1, len(f.votes))
		assert.Equal(t, rootA, f.votes[0].nextRoot)
		assert.Equal(t, true, f.votes[0].nextPayloadStatus)
		require.NoError(t, f.updateBalances())
		assert.Equal(t, validatorBalance, f.store.fullNodeByRoot[rootA].balance)
	})
}

// BenchmarkConsensusChildrenLen compares the older length-only use of
// allConsensusChildren (which clones+appends a slice) against hasConsensusChildren
// on a node that has both an empty child and a full child.
//
// goos: darwin, goarch: arm64, cpu: Apple M4 Pro
// BenchmarkConsensusChildrenLen/allConsensusChildren-14   39.17 ns/op   24 B/op   2 allocs/op
// BenchmarkConsensusChildrenLen/hasConsensusChildren-14   12.09 ns/op    0 B/op   0 allocs/op
func BenchmarkConsensusChildrenLen(b *testing.B) {
	f := setupGloas(b, 0, 0)
	ctx := b.Context()

	rootA, blockHashA := indexToHash(1), indexToHash(100)
	st, blk, err := prepareGloasForkchoiceState(ctx, 1, rootA, params.BeaconConfig().ZeroHash, blockHashA, params.BeaconConfig().ZeroHash, 0, 0)
	require.NoError(b, err)
	require.NoError(b, f.InsertNode(ctx, st, blk))
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(b, err)
	require.NoError(b, f.InsertPayload(pe))

	// Block B builds on (A, empty); block C builds on (A, full).
	st, blk, err = prepareGloasForkchoiceState(ctx, 2, indexToHash(2), rootA, indexToHash(200), indexToHash(999), 0, 0)
	require.NoError(b, err)
	require.NoError(b, f.InsertNode(ctx, st, blk))
	st, blk, err = prepareGloasForkchoiceState(ctx, 3, indexToHash(3), rootA, indexToHash(201), blockHashA, 0, 0)
	require.NoError(b, err)
	require.NoError(b, f.InsertNode(ctx, st, blk))

	s := f.store
	n := s.emptyNodeByRoot[rootA].node

	b.Run("allConsensusChildren", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = len(s.allConsensusChildren(n)) == 0
		}
	})
	b.Run("hasConsensusChildren", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			_ = !s.hasConsensusChildren(n)
		}
	})
}

func TestUpdateNewFullNodeWeight_SkipsSlashed(t *testing.T) {
	zeroHash := params.BeaconConfig().ZeroHash

	// Setup:
	// - block at slot 1
	// - validator 0 and 1 vote payload-present for it at slot 2 (before payload is known)
	setupParkedVotes := func(t *testing.T) (*ForkChoice, [32]byte) {
		f := setupGloas(t, 0, 0)
		ctx := t.Context()
		root := indexToHash(1)
		st, blk, err := prepareGloasForkchoiceState(ctx, 1, root, zeroHash, indexToHash(100), zeroHash, 0, 0)
		require.NoError(t, err)
		require.NoError(t, f.InsertNode(ctx, st, blk))
		f.votes = []Vote{
			{nextRoot: root, nextSlot: 2, nextPayloadStatus: true},
			{nextRoot: root, nextSlot: 2, nextPayloadStatus: true},
		}
		f.justifiedBalances = []uint64{100, 200}
		require.NoError(t, f.updateBalances())
		require.Equal(t, true, f.votes[0].currentPayloadStatus)
		return f, root
	}

	t.Run("slashed before payload arrives", func(t *testing.T) {
		f, root := setupParkedVotes(t)

		f.InsertSlashedIndex(t.Context(), 0)
		pe, err := prepareGloasForkchoicePayload(root)
		require.NoError(t, err)
		require.NoError(t, f.InsertPayload(pe))

		fn := f.store.fullNodeByRoot[root]
		require.NotNil(t, fn)
		assert.Equal(t, uint64(200), fn.balance)
		assert.Equal(t, uint64(200), fn.weight)
	})

	t.Run("slashed after payload arrives", func(t *testing.T) {
		f, root := setupParkedVotes(t)
		pe, err := prepareGloasForkchoicePayload(root)
		require.NoError(t, err)
		require.NoError(t, f.InsertPayload(pe))
		fn := f.store.fullNodeByRoot[root]
		require.NotNil(t, fn)
		require.Equal(t, uint64(300), fn.balance)

		f.InsertSlashedIndex(t.Context(), 0)
		assert.Equal(t, uint64(200), fn.balance)
	})
}

func TestBuilderPubkey(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	insert := func(root [32]byte, slot primitives.Slot, builderIndex primitives.BuilderIndex) {
		st, _, err := prepareGloasForkchoiceState(ctx, slot, root, params.BeaconConfig().ZeroHash, indexToHash(100), params.BeaconConfig().ZeroHash, 0, 0)
		require.NoError(t, err)
		require.NoError(t, st.AddBuilderFromDeposit([fieldparams.BLSPubkeyLength]byte{0xaa}, [32]byte{}, 1))
		blk := util.HydrateSignedBeaconBlockGloas(&ethpb.SignedBeaconBlockGloas{
			Block: &ethpb.BeaconBlockGloas{
				Slot: slot,
				Body: &ethpb.BeaconBlockBodyGloas{
					SignedExecutionPayloadBid: util.HydrateSignedExecutionPayloadBid(&ethpb.SignedExecutionPayloadBid{
						Message: &ethpb.ExecutionPayloadBid{BuilderIndex: builderIndex},
					}),
				},
			},
		})
		signed, err := blocks.NewSignedBeaconBlock(blk)
		require.NoError(t, err)
		roblock, err := blocks.NewROBlockWithRoot(signed, root)
		require.NoError(t, err)
		require.NoError(t, f.InsertNode(ctx, st, roblock))
	}

	builderRoot := indexToHash(1)
	insert(builderRoot, 1, 0)
	pk, err := f.BuilderPubkey(builderRoot)
	require.NoError(t, err)
	require.NotNil(t, pk)
	assert.Equal(t, [fieldparams.BLSPubkeyLength]byte{0xaa}, *pk)

	selfBuildRoot := indexToHash(2)
	insert(selfBuildRoot, 2, params.BeaconConfig().BuilderIndexSelfBuild)
	pk, err = f.BuilderPubkey(selfBuildRoot)
	require.NoError(t, err)
	require.IsNil(t, pk)

	pe, err := prepareGloasForkchoicePayload(builderRoot)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))
	pk, err = f.BuilderPubkey(builderRoot)
	require.NoError(t, err)
	require.IsNil(t, pk)

	markedRoot := indexToHash(3)
	insert(markedRoot, 3, 0)
	f.MarkFullNode(markedRoot, 0)
	pk, err = f.BuilderPubkey(markedRoot)
	require.NoError(t, err)
	require.IsNil(t, pk)

	_, err = f.BuilderPubkey(indexToHash(999))
	require.ErrorContains(t, ErrNilNode.Error(), err)
}

func TestInsertChain_SetsBuilderPubkey(t *testing.T) {
	f := setupGloas(t, 0, 0)
	ctx := t.Context()

	root := indexToHash(1)
	blk := util.HydrateSignedBeaconBlockGloas(&ethpb.SignedBeaconBlockGloas{
		Block: &ethpb.BeaconBlockGloas{
			Slot:       1,
			ParentRoot: params.BeaconConfig().ZeroHash[:],
		},
	})
	signed, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	roblock, err := blocks.NewROBlockWithRoot(signed, root)
	require.NoError(t, err)

	want := &[fieldparams.BLSPubkeyLength]byte{0xbb}
	require.NoError(t, f.InsertChain(ctx, []*forkchoicetypes.BlockAndCheckpoints{{
		Block:               roblock,
		JustifiedCheckpoint: &ethpb.Checkpoint{},
		FinalizedCheckpoint: &ethpb.Checkpoint{},
		BuilderPubkey:       want,
	}}))

	pk, err := f.BuilderPubkey(root)
	require.NoError(t, err)
	assert.Equal(t, want, pk)

	fullRoot := indexToHash(2)
	blk = util.HydrateSignedBeaconBlockGloas(&ethpb.SignedBeaconBlockGloas{
		Block: &ethpb.BeaconBlockGloas{
			Slot:       2,
			ParentRoot: params.BeaconConfig().ZeroHash[:],
		},
	})
	signed, err = blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	roblock, err = blocks.NewROBlockWithRoot(signed, fullRoot)
	require.NoError(t, err)
	require.NoError(t, f.InsertChain(ctx, []*forkchoicetypes.BlockAndCheckpoints{{
		Block:               roblock,
		JustifiedCheckpoint: &ethpb.Checkpoint{},
		FinalizedCheckpoint: &ethpb.Checkpoint{},
		HasPayload:          true,
		BuilderPubkey:       want,
	}}))
	pk, err = f.BuilderPubkey(fullRoot)
	require.NoError(t, err)
	require.IsNil(t, pk)
}

func TestArrivedLate(t *testing.T) {
	f := New()
	f.store.genesisTime = time.Now().Truncate(time.Second).Add(-time.Hour)
	slot := primitives.Slot(3)
	slotStart, err := slots.StartTime(f.store.genesisTime, slot)
	require.NoError(t, err)
	due := params.BeaconConfig().SlotComponentDuration(params.BeaconConfig().AttestationDueBPSAtSlot(slot))
	timely, late := [32]byte{'t'}, [32]byte{'l'}
	f.store.emptyNodeByRoot[timely] = &PayloadNode{node: &Node{slot: slot}, timestamp: slotStart.Add(due - time.Second)}
	f.store.emptyNodeByRoot[late] = &PayloadNode{node: &Node{slot: slot}, timestamp: slotStart.Add(due)}

	require.Equal(t, false, f.ArrivedLate(timely))
	require.Equal(t, true, f.ArrivedLate(late))
	require.Equal(t, false, f.ArrivedLate([32]byte{'u'}))
}

func TestIsProposerEquivocation(t *testing.T) {
	newStore := func(second *Node) *ForkChoice {
		f := New()
		f.store.emptyNodeByRoot[[32]byte{'a'}] = &PayloadNode{node: &Node{slot: 5, proposerIndex: 7}}
		f.store.emptyNodeByRoot[[32]byte{'p'}] = &PayloadNode{node: &Node{slot: 4, proposerIndex: 7}}
		if second != nil {
			f.store.emptyNodeByRoot[[32]byte{'b'}] = &PayloadNode{node: second}
		}
		return f
	}

	require.Equal(t, false, newStore(nil).IsProposerEquivocation([32]byte{'a'}))
	require.Equal(t, true, newStore(&Node{slot: 5, proposerIndex: 7}).IsProposerEquivocation([32]byte{'a'}))
	require.Equal(t, false, newStore(&Node{slot: 5, proposerIndex: 8}).IsProposerEquivocation([32]byte{'a'}))
	require.Equal(t, false, newStore(&Node{slot: 6, proposerIndex: 7}).IsProposerEquivocation([32]byte{'a'}))
	require.Equal(t, false, newStore(nil).IsProposerEquivocation([32]byte{'u'}))
}

func TestForkChoice_ZeroRootCheckpointPayloadHash_Genesis(t *testing.T) {
	elGenesis := [32]byte{'E'}
	tests := []struct {
		name           string
		gloasForkEpoch primitives.Epoch
		prepare        func(ctx context.Context) (state.BeaconState, blocks.ROBlock, error)
	}{
		{
			name:           "gloas",
			gloasForkEpoch: 0,
			prepare: func(ctx context.Context) (state.BeaconState, blocks.ROBlock, error) {
				return prepareGloasForkchoiceState(ctx, 0, [32]byte{'g'}, params.BeaconConfig().ZeroHash, params.BeaconConfig().ZeroHash, elGenesis, 0, 0)
			},
		},
		{
			name:           "pre-gloas",
			gloasForkEpoch: 100,
			prepare: func(ctx context.Context) (state.BeaconState, blocks.ROBlock, error) {
				return prepareForkchoiceState(ctx, 0, [32]byte{'g'}, params.BeaconConfig().ZeroHash, elGenesis, 0, 0)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			params.SetupTestConfigCleanup(t)
			cfg := params.BeaconConfig()
			cfg.GloasForkEpoch = tt.gloasForkEpoch
			params.OverrideBeaconConfig(cfg)
			ctx := t.Context()
			f := New()

			st, blk, err := tt.prepare(ctx)
			require.NoError(t, err)
			require.NoError(t, f.InsertNode(ctx, st, blk))
			require.Equal(t, [32]byte{'g'}, f.store.treeRootNode.root)
			require.Equal(t, [32]byte{}, f.store.justifiedCheckpoint.Root)
			require.Equal(t, [32]byte{}, f.store.unrealizedJustifiedCheckpoint.Root)
			require.NoError(t, f.UpdateFinalizedCheckpoint(&forkchoicetypes.Checkpoint{}))

			require.Equal(t, elGenesis, f.JustifiedPayloadBlockHash())
			require.Equal(t, elGenesis, f.UnrealizedJustifiedPayloadBlockHash())
			require.Equal(t, elGenesis, f.FinalizedPayloadBlockHash())
		})
	}
}
