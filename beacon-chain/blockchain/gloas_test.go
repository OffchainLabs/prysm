package blockchain

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/execution"
	mockExecution "github.com/OffchainLabs/prysm/v7/beacon-chain/execution/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	payloadattribute "github.com/OffchainLabs/prysm/v7/consensus-types/payload-attribute"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	logTest "github.com/sirupsen/logrus/hooks/test"
)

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

func testGloasState(t *testing.T, slot primitives.Slot, parentRoot [32]byte, blockHash [32]byte) (*ethpb.BeaconStateGloas, *ethpb.SignedBeaconBlockGloas) {
	t.Helper()
	builderPendingPayments := make([]*ethpb.BuilderPendingPayment, 64)
	for i := range builderPendingPayments {
		builderPendingPayments[i] = &ethpb.BuilderPendingPayment{
			Withdrawal: &ethpb.BuilderPendingWithdrawal{FeeRecipient: make([]byte, 20)},
		}
	}
	base := &ethpb.BeaconStateGloas{
		Slot:                       slot,
		RandaoMixes:                make([][]byte, params.BeaconConfig().EpochsPerHistoricalVector),
		BlockRoots:                 make([][]byte, params.BeaconConfig().SlotsPerHistoricalRoot),
		StateRoots:                 make([][]byte, params.BeaconConfig().SlotsPerHistoricalRoot),
		Slashings:                  make([]uint64, params.BeaconConfig().EpochsPerSlashingsVector),
		CurrentJustifiedCheckpoint: &ethpb.Checkpoint{Root: make([]byte, 32)},
		FinalizedCheckpoint:        &ethpb.Checkpoint{Root: make([]byte, 32)},
		LatestBlockHeader: &ethpb.BeaconBlockHeader{
			ParentRoot: parentRoot[:],
			StateRoot:  make([]byte, 32),
			BodyRoot:   make([]byte, 32),
		},
		Eth1Data: &ethpb.Eth1Data{
			DepositRoot: make([]byte, 32),
			BlockHash:   make([]byte, 32),
		},
		LatestExecutionPayloadBid: &ethpb.ExecutionPayloadBid{
			BlockHash:             blockHash[:],
			ParentBlockHash:       make([]byte, 32),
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

	bid := util.HydrateSignedExecutionPayloadBid(&ethpb.SignedExecutionPayloadBid{
		Message: &ethpb.ExecutionPayloadBid{
			BlockHash:       blockHash[:],
			ParentBlockHash: make([]byte, 32),
		},
	})

	blk := util.HydrateSignedBeaconBlockGloas(&ethpb.SignedBeaconBlockGloas{
		Block: &ethpb.BeaconBlockGloas{
			Slot:       slot,
			ParentRoot: parentRoot[:],
			Body:       &ethpb.BeaconBlockBodyGloas{SignedExecutionPayloadBid: bid},
		},
	})
	return base, blk
}

func testSignedEnvelope(t *testing.T, blockRoot [32]byte, slot primitives.Slot, blockHash []byte) *ethpb.SignedExecutionPayloadEnvelope {
	t.Helper()
	return &ethpb.SignedExecutionPayloadEnvelope{
		Message: &ethpb.ExecutionPayloadEnvelope{
			Payload: &enginev1.ExecutionPayloadGloas{
				ParentHash:    make([]byte, 32),
				FeeRecipient:  make([]byte, 20),
				StateRoot:     make([]byte, 32),
				ReceiptsRoot:  make([]byte, 32),
				LogsBloom:     make([]byte, 256),
				PrevRandao:    make([]byte, 32),
				BaseFeePerGas: make([]byte, 32),
				BlockHash:     blockHash,
				Transactions:  &enginev1.ProgressiveTransactionList{},
				Withdrawals:   []*enginev1.Withdrawal{},
			},
			ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
			BuilderIndex:          0,
			BeaconBlockRoot:       blockRoot[:],
			ParentBeaconBlockRoot: make([]byte, 32),
		},
		Signature: make([]byte, 96),
	}
}

func setupGloasService(t *testing.T, engineClient *mockExecution.EngineClient) (*Service, *testServiceRequirements) {
	t.Helper()
	return minimalTestService(t,
		WithPayloadIDCache(cache.NewPayloadIDCache()),
		WithExecutionEngineCaller(engineClient),
	)
}

func insertGloasBlock(t *testing.T, s *Service, base *ethpb.BeaconStateGloas, blk *ethpb.SignedBeaconBlockGloas, blockRoot [32]byte) {
	t.Helper()
	ctx := t.Context()
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)
	signed, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	roblock, err := blocks.NewROBlockWithRoot(signed, blockRoot)
	require.NoError(t, err)
	require.NoError(t, s.cfg.BeaconDB.SaveBlock(ctx, signed))
	require.NoError(t, s.cfg.BeaconDB.SaveStateSummary(ctx, &ethpb.StateSummary{Root: blockRoot[:], Slot: blk.Block.Slot}))
	require.NoError(t, s.cfg.StateGen.SaveState(ctx, blockRoot, st))
	require.NoError(t, s.InsertNode(ctx, st, roblock))
}

func TestGetPayloadEnvelopePrestate_UnknownRoot(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	ctx := t.Context()
	unknownRoot := bytesutil.ToBytes32([]byte("unknown"))
	env := &ethpb.ExecutionPayloadEnvelope{
		BeaconBlockRoot:       unknownRoot[:],
		ParentBeaconBlockRoot: make([]byte, 32),
		Payload:               &enginev1.ExecutionPayloadGloas{},
	}
	envelope, err := blocks.WrappedROExecutionPayloadEnvelope(env)
	require.NoError(t, err)
	_, err = s.getPayloadEnvelopePrestate(ctx, envelope)
	require.ErrorContains(t, "not found in forkchoice", err)
}

func TestGetPayloadEnvelopePrestate_OK(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	ctx := t.Context()

	blockRoot := bytesutil.ToBytes32([]byte("root1"))
	parentRoot := params.BeaconConfig().ZeroHash
	blockHash := bytesutil.ToBytes32([]byte("hash1"))

	base, blk := testGloasState(t, 1, parentRoot, blockHash)
	insertGloasBlock(t, s, base, blk, blockRoot)

	env := &ethpb.ExecutionPayloadEnvelope{
		BeaconBlockRoot:       blockRoot[:],
		ParentBeaconBlockRoot: make([]byte, 32),
		Payload:               &enginev1.ExecutionPayloadGloas{},
	}
	envelope, err := blocks.WrappedROExecutionPayloadEnvelope(env)
	require.NoError(t, err)
	st, err := s.getPayloadEnvelopePrestate(ctx, envelope)
	require.NoError(t, err)
	require.Equal(t, primitives.Slot(1), st.Slot())
	// The pre-state is the cached instance rather than a copy of it.
	cached := s.cfg.StateGen.StateByRootIfCachedNoCopy(blockRoot)
	require.NotNil(t, cached)
	require.Equal(t, true, st == cached, "pre-state should be the cached state, not a copy")
}

func TestComputePayloadWithdrawals_FullHeadDoesNotMutateState(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	require.NoError(t, params.SetActive(cfg))

	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	ctx := t.Context()

	parentRoot := bytesutil.ToBytes32([]byte("parent"))
	blockHash := bytesutil.ToBytes32([]byte("hash1"))
	base, _ := testGloasState(t, 1, params.BeaconConfig().ZeroHash, blockHash)
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)
	require.NoError(t, s.cfg.BeaconDB.SaveExecutionPayloadEnvelope(ctx, gloasEnvelope(parentRoot, blockHash[:])))
	s.head = &head{slot: 1}

	before, err := st.Copy().HashTreeRoot(ctx)
	require.NoError(t, err)

	_, err = s.computePayloadWithdrawals(ctx, st, parentRoot, true)
	require.NoError(t, err)

	after, err := st.Copy().HashTreeRoot(ctx)
	require.NoError(t, err)
	require.Equal(t, before, after, "the input state is shared with the caches and must not be mutated")
}

func TestNotifyNewEnvelope_Valid(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	ctx := t.Context()

	blockRoot := bytesutil.ToBytes32([]byte("root1"))
	parentRoot := params.BeaconConfig().ZeroHash
	blockHash := bytesutil.ToBytes32([]byte("hash1"))

	base, _ := testGloasState(t, 1, parentRoot, blockHash)
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)

	env := &ethpb.ExecutionPayloadEnvelope{
		BeaconBlockRoot:       blockRoot[:],
		ParentBeaconBlockRoot: make([]byte, 32),
		Payload:               &enginev1.ExecutionPayloadGloas{BlockHash: blockHash[:]},
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
	}
	envelope, err := blocks.WrappedROExecutionPayloadEnvelope(env)
	require.NoError(t, err)

	isValid, err := s.notifyNewEnvelope(ctx, st, envelope)
	require.NoError(t, err)
	require.Equal(t, true, isValid)
}

func TestNotifyNewEnvelope_Syncing(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{
		ErrNewPayload: execution.ErrAcceptedSyncingPayloadStatus,
	})
	ctx := t.Context()

	blockRoot := bytesutil.ToBytes32([]byte("root1"))
	parentRoot := params.BeaconConfig().ZeroHash
	blockHash := bytesutil.ToBytes32([]byte("hash1"))

	base, _ := testGloasState(t, 1, parentRoot, blockHash)
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)

	env := &ethpb.ExecutionPayloadEnvelope{
		BeaconBlockRoot:       blockRoot[:],
		ParentBeaconBlockRoot: make([]byte, 32),
		Payload:               &enginev1.ExecutionPayloadGloas{BlockHash: blockHash[:]},
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
	}
	envelope, err := blocks.WrappedROExecutionPayloadEnvelope(env)
	require.NoError(t, err)

	isValid, err := s.notifyNewEnvelope(ctx, st, envelope)
	require.NoError(t, err)
	require.Equal(t, false, isValid)
}

func TestNotifyNewEnvelope_Invalid(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{
		ErrNewPayload: execution.ErrInvalidPayloadStatus,
	})
	ctx := t.Context()

	blockRoot := bytesutil.ToBytes32([]byte("root1"))
	parentRoot := params.BeaconConfig().ZeroHash
	blockHash := bytesutil.ToBytes32([]byte("hash1"))

	base, _ := testGloasState(t, 1, parentRoot, blockHash)
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)

	env := &ethpb.ExecutionPayloadEnvelope{
		BeaconBlockRoot:       blockRoot[:],
		ParentBeaconBlockRoot: make([]byte, 32),
		Payload:               &enginev1.ExecutionPayloadGloas{BlockHash: blockHash[:]},
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
	}
	envelope, err := blocks.WrappedROExecutionPayloadEnvelope(env)
	require.NoError(t, err)

	_, err = s.notifyNewEnvelope(ctx, st, envelope)
	require.Equal(t, true, IsInvalidBlock(err))
}

func TestNotifyForkchoiceUpdateGloas_Valid(t *testing.T) {
	pid := &enginev1.PayloadIDBytes{1, 2, 3, 4, 5, 6, 7, 8}
	s, _ := setupGloasService(t, &mockExecution.EngineClient{PayloadIDBytes: pid})
	ctx := t.Context()

	blockHash := bytesutil.ToBytes32([]byte("hash1"))
	attr := payloadattribute.EmptyWithVersion(version.Gloas)

	retPid, _, err := s.notifyForkchoiceUpdateGloas(ctx, blockHash, attr)
	require.NoError(t, err)
	require.DeepEqual(t, pid, retPid)
}

func TestNotifyForkchoiceUpdateGloas_Syncing(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{
		ErrForkchoiceUpdated: execution.ErrAcceptedSyncingPayloadStatus,
	})
	ctx := t.Context()

	blockHash := bytesutil.ToBytes32([]byte("hash1"))
	_, _, err := s.notifyForkchoiceUpdateGloas(ctx, blockHash, nil)
	require.NoError(t, err)
}

func TestNotifyForkchoiceUpdateGloas_Invalid(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{
		ErrForkchoiceUpdated: execution.ErrInvalidPayloadStatus,
	})
	ctx := t.Context()

	blockHash := bytesutil.ToBytes32([]byte("hash1"))
	_, _, err := s.notifyForkchoiceUpdateGloas(ctx, blockHash, nil)
	require.Equal(t, true, IsInvalidBlock(err))
}

func TestNotifyForkchoiceUpdateGloas_NilAttributes(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	ctx := t.Context()

	blockHash := bytesutil.ToBytes32([]byte("hash1"))
	_, _, err := s.notifyForkchoiceUpdateGloas(ctx, blockHash, nil)
	require.NoError(t, err)
}

func TestNotifyForkchoiceUpdateGloas_UndefinedError(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{
		ErrForkchoiceUpdated: errors.New("engine timeout"),
	})
	ctx := t.Context()

	blockHash := bytesutil.ToBytes32([]byte("hash1"))
	_, _, err := s.notifyForkchoiceUpdateGloas(ctx, blockHash, nil)
	require.ErrorIs(t, err, ErrUndefinedExecutionEngineError)
}

func TestFcuFromReorgData_CachesPayloadID(t *testing.T) {
	logHook := logTest.NewGlobal()
	pid := &enginev1.PayloadIDBytes{1, 2, 3, 4, 5, 6, 7, 8}
	s, _ := setupGloasService(t, &mockExecution.EngineClient{PayloadIDBytes: pid})

	headRoot := bytesutil.ToBytes32([]byte("headroot"))
	headHash := bytesutil.ToBytes32([]byte("headhash"))
	proposingSlot := primitives.Slot(2)
	attr, err := payloadattribute.New(&enginev1.PayloadAttributesV4{
		Timestamp:             1,
		PrevRandao:            make([]byte, 32),
		SuggestedFeeRecipient: make([]byte, 20),
		Withdrawals:           []*enginev1.Withdrawal{},
		ParentBeaconBlockRoot: make([]byte, 32),
	})
	require.NoError(t, err)
	require.Equal(t, false, attr.IsEmpty())

	s.fcuFromReorgData(nil, headRoot, headHash, false, attr, proposingSlot)

	require.LogsDoNotContain(t, logHook, "Could not update forkchoice with engine")
	cachedPid, has := s.cfg.PayloadIDCache.PayloadID(proposingSlot, headRoot, false)
	require.Equal(t, true, has)
	require.Equal(t, primitives.PayloadID(pid[:]), cachedPid)
}

func TestFcuFromReorgData_NilPayloadID_NoCache(t *testing.T) {
	// Engine returns no payload ID (nil), so nothing should be cached.
	s, _ := setupGloasService(t, &mockExecution.EngineClient{})

	headRoot := bytesutil.ToBytes32([]byte("headroot"))
	headHash := bytesutil.ToBytes32([]byte("headhash"))
	proposingSlot := primitives.Slot(2)
	attr := payloadattribute.EmptyWithVersion(version.Gloas)

	s.fcuFromReorgData(nil, headRoot, headHash, false, attr, proposingSlot)

	_, has := s.cfg.PayloadIDCache.PayloadID(proposingSlot, headRoot, false)
	require.Equal(t, false, has)
}

func TestFcuFromReorgData_EngineError(t *testing.T) {
	logHook := logTest.NewGlobal()
	// An invalid-payload status surfaces as an error from notifyForkchoiceUpdateGloas.
	s, _ := setupGloasService(t, &mockExecution.EngineClient{
		ErrForkchoiceUpdated: execution.ErrInvalidPayloadStatus,
	})

	headRoot := bytesutil.ToBytes32([]byte("headroot"))
	headHash := bytesutil.ToBytes32([]byte("headhash"))
	proposingSlot := primitives.Slot(2)
	attr := payloadattribute.EmptyWithVersion(version.Gloas)

	s.fcuFromReorgData(nil, headRoot, headHash, false, attr, proposingSlot)

	require.LogsContain(t, logHook, "Could not update forkchoice with engine")
	_, has := s.cfg.PayloadIDCache.PayloadID(proposingSlot, headRoot, false)
	require.Equal(t, false, has)
}

func TestSavePostPayload(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	ctx := t.Context()

	blockRoot := bytesutil.ToBytes32([]byte("root1"))
	blockHash := bytesutil.ToBytes32([]byte("hash1"))

	protoEnv := testSignedEnvelope(t, blockRoot, 1, blockHash[:])
	signed, err := blocks.WrappedROSignedExecutionPayloadEnvelope(protoEnv)
	require.NoError(t, err)

	require.NoError(t, s.savePostPayload(ctx, signed))

	// Verify the envelope was saved in the DB.
	require.Equal(t, true, s.cfg.BeaconDB.HasExecutionPayloadEnvelope(ctx, blockRoot))
}

func TestValidateExecutionOnEnvelope_Valid(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	ctx := t.Context()

	blockRoot := bytesutil.ToBytes32([]byte("root1"))
	parentRoot := params.BeaconConfig().ZeroHash
	blockHash := bytesutil.ToBytes32([]byte("hash1"))

	base, _ := testGloasState(t, 1, parentRoot, blockHash)
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)

	env := &ethpb.ExecutionPayloadEnvelope{
		BeaconBlockRoot:       blockRoot[:],
		ParentBeaconBlockRoot: make([]byte, 32),
		Payload:               &enginev1.ExecutionPayloadGloas{BlockHash: blockHash[:], ParentHash: make([]byte, 32)},
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
	}
	envelope, err := blocks.WrappedROExecutionPayloadEnvelope(env)
	require.NoError(t, err)

	isValid, err := s.validateExecutionOnEnvelope(ctx, st, envelope)
	require.NoError(t, err)
	require.Equal(t, true, isValid)
}

func TestPostPayloadTasks_NotHead(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	ctx := t.Context()

	root := bytesutil.ToBytes32([]byte("root1"))
	headRoot := bytesutil.ToBytes32([]byte("different"))
	blockHash := bytesutil.ToBytes32([]byte("hash1"))

	base, _ := testGloasState(t, 1, params.BeaconConfig().ZeroHash, blockHash)
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)

	env := &ethpb.ExecutionPayloadEnvelope{
		BeaconBlockRoot:       root[:],
		ParentBeaconBlockRoot: make([]byte, 32),
		Payload:               &enginev1.ExecutionPayloadGloas{BlockHash: blockHash[:]},
	}
	envelope, err := blocks.WrappedROExecutionPayloadEnvelope(env)
	require.NoError(t, err)

	s.head = &head{root: headRoot}
	require.NoError(t, s.postPayloadTasks(ctx, envelope, st))
}

func TestPostPayloadTasks_DoesNotMutateHead(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	ctx := t.Context()

	root := bytesutil.ToBytes32([]byte("root1"))
	blockHash := bytesutil.ToBytes32([]byte("hash1"))

	base, blk := testGloasState(t, 1, params.BeaconConfig().ZeroHash, blockHash)
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)
	oldBase, _ := testGloasState(t, 0, params.BeaconConfig().ZeroHash, blockHash)
	oldSt, err := state_native.NewUnsafe(oldBase)
	require.NoError(t, err)
	signed, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)

	s.head = &head{root: root, block: signed, state: st, slot: 1}
	s.head.state = oldSt

	env := &ethpb.ExecutionPayloadEnvelope{
		BeaconBlockRoot:       root[:],
		ParentBeaconBlockRoot: make([]byte, 32),
		Payload:               &enginev1.ExecutionPayloadGloas{BlockHash: blockHash[:], ParentHash: make([]byte, 32)},
	}
	envelope, err := blocks.WrappedROExecutionPayloadEnvelope(env)
	require.NoError(t, err)
	insertGloasBlock(t, s, base, blk, root)
	require.NoError(t, s.InsertPayload(envelope))

	require.NoError(t, s.postPayloadTasks(ctx, envelope, st))

	s.headLock.RLock()
	require.Equal(t, root, s.head.root)
	require.Equal(t, primitives.Slot(0), s.head.state.Slot())
	s.headLock.RUnlock()
}

func recordTestPayloadArrival(t *testing.T, service *Service, root [32]byte, slot primitives.Slot, early bool) {
	t.Helper()
	slotStart, err := slots.StartTime(service.genesisTime, slot)
	require.NoError(t, err)
	due := slotStart.Add(params.BeaconConfig().SlotComponentDuration(params.BeaconConfig().PayloadDueBPS))
	if early {
		service.recordPayloadArrival(root, slot, due.Add(-time.Millisecond))
		return
	}
	service.recordPayloadArrival(root, slot, due.Add(time.Millisecond))
}

func setTestPTCVotes(service *Service, root [32]byte, payloadPresent, blobDataAvailable bool) {
	majority := fieldparams.PTCSize/2 + 1
	for i := range majority {
		service.cfg.ForkChoiceStore.SetPTCVote(root, uint64(i), payloadPresent, blobDataAvailable)
	}
}

func TestShouldBuildOnFull(t *testing.T) {
	resetCfg := features.InitWithReset(&features.Flags{ReorgLatePayloads: true})
	defer resetCfg()

	setup := func(t *testing.T, name string) (*Service, [32]byte, primitives.Slot) {
		t.Helper()
		service, _ := setupGloasService(t, &mockExecution.EngineClient{})
		root := bytesutil.ToBytes32([]byte(name))
		blockHash := bytesutil.ToBytes32([]byte("block-hash-" + name))
		blockSlot := primitives.Slot(1)
		base, blk := testGloasState(t, blockSlot, params.BeaconConfig().ZeroHash, blockHash)
		insertGloasBlock(t, service, base, blk, root)
		return service, root, blockSlot
	}

	assertBuild := func(t *testing.T, service *Service, root [32]byte, slot primitives.Slot, proposing, wantBuild bool, wantReason string) {
		t.Helper()
		buildFull, reason := service.shouldBuildOnFullLocked(root, slot, proposing)
		require.Equal(t, wantBuild, buildFull)
		require.Equal(t, wantReason, reason)
	}

	t.Run("only the previous slot is reorgable", func(t *testing.T) {
		service, root, blockSlot := setup(t, "wrong-slot")
		env := &ethpb.ExecutionPayloadEnvelope{
			BeaconBlockRoot:       root[:],
			ParentBeaconBlockRoot: make([]byte, 32),
			Payload:               &enginev1.ExecutionPayloadGloas{},
		}
		envelope, err := blocks.WrappedROExecutionPayloadEnvelope(env)
		require.NoError(t, err)
		require.NoError(t, service.InsertPayload(envelope))
		recordTestPayloadArrival(t, service, root, blockSlot, false)
		assertBuild(t, service, root, blockSlot+2, true, true, "")
	})

	t.Run("settled slot follows forkchoice weight", func(t *testing.T) {
		service, root, blockSlot := setup(t, "settled-empty")
		recordTestPayloadArrival(t, service, root, blockSlot, false)
		assertBuild(t, service, root, blockSlot+2, true, false, "forkchoice prefers empty")
	})

	t.Run("unknown root is not reorgable", func(t *testing.T) {
		service, _, blockSlot := setup(t, "known")
		assertBuild(t, service, bytesutil.ToBytes32([]byte("unknown")), blockSlot+1, true, true, "")
	})

	t.Run("ptc late verdict reorgs even an early payload", func(t *testing.T) {
		service, root, blockSlot := setup(t, "ptc-late")
		recordTestPayloadArrival(t, service, root, blockSlot, true)
		setTestPTCVotes(service, root, false, false)
		assertBuild(t, service, root, blockSlot+1, true, false, "ptc voted against payload")
		assertBuild(t, service, root, blockSlot+1, false, false, "ptc voted against payload")
	})

	t.Run("ptc certification keeps even a late payload", func(t *testing.T) {
		service, root, blockSlot := setup(t, "ptc-certified")
		recordTestPayloadArrival(t, service, root, blockSlot, false)
		setTestPTCVotes(service, root, true, true)
		assertBuild(t, service, root, blockSlot+1, true, true, "")
	})

	t.Run("no verdict early payload stays", func(t *testing.T) {
		service, root, blockSlot := setup(t, "early")
		recordTestPayloadArrival(t, service, root, blockSlot, true)
		assertBuild(t, service, root, blockSlot+1, true, true, "")
	})

	t.Run("no verdict late payload is bet against", func(t *testing.T) {
		service, root, blockSlot := setup(t, "late")
		recordTestPayloadArrival(t, service, root, blockSlot, false)
		assertBuild(t, service, root, blockSlot+1, true, false, "arrived late, betting on empty")
		assertBuild(t, service, root, blockSlot+1, false, true, "")
	})

	t.Run("no verdict late payload stays with flag off", func(t *testing.T) {
		service, root, blockSlot := setup(t, "late-flag-off")
		recordTestPayloadArrival(t, service, root, blockSlot, false)
		reset := features.InitWithReset(&features.Flags{})
		defer reset()
		assertBuild(t, service, root, blockSlot+1, true, true, "")
	})

	t.Run("no verdict unknown arrival stays", func(t *testing.T) {
		service, root, blockSlot := setup(t, "unknown-arrival")
		assertBuild(t, service, root, blockSlot+1, true, true, "")
	})

	t.Run("late without data availability is still bet against", func(t *testing.T) {
		service, root, blockSlot := setup(t, "late-unavailable")
		recordTestPayloadArrival(t, service, root, blockSlot, false)
		setTestPTCVotes(service, root, true, false)
		assertBuild(t, service, root, blockSlot+1, true, false, "ptc voted against payload")
	})

	t.Run("ptc data unavailable verdict reorgs an early payload", func(t *testing.T) {
		service, root, blockSlot := setup(t, "early-unavailable")
		recordTestPayloadArrival(t, service, root, blockSlot, true)
		setTestPTCVotes(service, root, true, false)
		assertBuild(t, service, root, blockSlot+1, true, false, "ptc voted against payload")
		assertBuild(t, service, root, blockSlot+1, false, false, "ptc voted against payload")
	})
}

func testROBid(t *testing.T, slot primitives.Slot, parentRoot, parentHash [32]byte) interfaces.ROExecutionPayloadBid {
	t.Helper()
	signed := util.HydrateSignedExecutionPayloadBid(&ethpb.SignedExecutionPayloadBid{
		Message: &ethpb.ExecutionPayloadBid{
			Slot:            slot,
			ParentBlockRoot: parentRoot[:],
			ParentBlockHash: parentHash[:],
		},
	})
	wrapped, err := blocks.WrappedROSignedExecutionPayloadBid(signed)
	require.NoError(t, err)
	return wrapped.Bid()
}

func TestIsBidCompatibleWithHead(t *testing.T) {
	headParentRoot := bytesutil.ToBytes32([]byte("head-parent-root"))
	headRoot := bytesutil.ToBytes32([]byte("compat-head-root"))
	headBlockHash := bytesutil.ToBytes32([]byte("compat-head-hash"))
	headParentHash := bytesutil.ToBytes32([]byte("compat-parent-hash"))
	headSlot := primitives.Slot(1)

	setupAt := func(t *testing.T, timely bool) *Service {
		service, _ := setupGloasService(t, &mockExecution.EngineClient{})
		if timely {
			// The head slot starts now, so the head is inserted before the attestation deadline.
			genesis := time.Now().Add(-time.Duration(headSlot) * params.BeaconConfig().SlotDuration())
			service.SetGenesisTime(genesis)
			service.cfg.ForkChoiceStore.SetGenesisTime(genesis)
		}
		// The head builds on the empty variant of its parent, so the parent bid has the same parent hash.
		parentBase, parentBlk := testGloasState(t, headSlot-1, [32]byte{}, bytesutil.ToBytes32([]byte("parent-own-hash")))
		parentBlk.Block.Body.SignedExecutionPayloadBid.Message.ParentBlockHash = headParentHash[:]
		insertGloasBlock(t, service, parentBase, parentBlk, headParentRoot)
		base, blk := testGloasState(t, headSlot, headParentRoot, headBlockHash)
		blk.Block.Body.SignedExecutionPayloadBid.Message.ParentBlockHash = headParentHash[:]
		insertGloasBlock(t, service, base, blk, headRoot)
		st, err := state_native.NewUnsafe(base)
		require.NoError(t, err)
		signed, err := blocks.NewSignedBeaconBlock(blk)
		require.NoError(t, err)
		service.head = &head{root: headRoot, block: signed, state: st, slot: headSlot}
		return service
	}
	setup := func(t *testing.T) *Service { return setupAt(t, false) }
	insertSibling := func(t *testing.T, service *Service, proposer primitives.ValidatorIndex) {
		base, blk := testGloasState(t, headSlot, headParentRoot, headBlockHash)
		blk.Block.ProposerIndex = proposer
		blk.Block.Body.Graffiti = bytesutil.PadTo([]byte("sibling"), 32)
		insertGloasBlock(t, service, base, blk, bytesutil.ToBytes32([]byte("sibling-root")))
	}

	t.Run("no head", func(t *testing.T) {
		service, _ := setupGloasService(t, &mockExecution.EngineClient{})
		require.Equal(t, false, service.IsBidCompatibleWithHead(testROBid(t, headSlot+1, headRoot, headBlockHash)))
	})

	t.Run("builds on head parent when the head is late", func(t *testing.T) {
		service := setup(t)
		require.Equal(t, true, service.IsBidCompatibleWithHead(testROBid(t, headSlot+1, headParentRoot, headParentHash)))
	})

	t.Run("builds on head parent for a later slot", func(t *testing.T) {
		service := setup(t)
		require.Equal(t, false, service.IsBidCompatibleWithHead(testROBid(t, headSlot+2, headParentRoot, headParentHash)))
	})

	t.Run("builds on head parent when the head is timely", func(t *testing.T) {
		service := setupAt(t, true)
		require.Equal(t, false, service.IsBidCompatibleWithHead(testROBid(t, headSlot+1, headParentRoot, headParentHash)))
	})

	t.Run("builds on head parent when the head proposer equivocates", func(t *testing.T) {
		service := setupAt(t, true)
		insertSibling(t, service, 0)
		require.Equal(t, true, service.IsBidCompatibleWithHead(testROBid(t, headSlot+1, headParentRoot, headParentHash)))
		require.Equal(t, false, service.IsBidCompatibleWithHead(testROBid(t, headSlot+2, headParentRoot, headParentHash)))
	})

	t.Run("builds on head parent with a sibling from another proposer", func(t *testing.T) {
		service := setupAt(t, true)
		insertSibling(t, service, 1)
		require.Equal(t, false, service.IsBidCompatibleWithHead(testROBid(t, headSlot+1, headParentRoot, headParentHash)))
	})

	t.Run("builds on head parent block with wrong payload", func(t *testing.T) {
		service := setup(t)
		other := bytesutil.ToBytes32([]byte("other-hash"))
		require.Equal(t, false, service.IsBidCompatibleWithHead(testROBid(t, headSlot+1, headParentRoot, other)))
	})

	t.Run("unknown parent root", func(t *testing.T) {
		service := setup(t)
		other := bytesutil.ToBytes32([]byte("other-root"))
		require.Equal(t, false, service.IsBidCompatibleWithHead(testROBid(t, headSlot+1, other, headParentHash)))
	})

	t.Run("builds on head full payload when full expected", func(t *testing.T) {
		service := setup(t)
		service.head.full = true
		require.Equal(t, true, service.IsBidCompatibleWithHead(testROBid(t, headSlot+1, headRoot, headBlockHash)))
		require.Equal(t, false, service.IsBidCompatibleWithHead(testROBid(t, headSlot+1, headRoot, headParentHash)))
	})

	t.Run("builds on head parent payload when head payload is missing", func(t *testing.T) {
		service := setup(t)
		require.Equal(t, true, service.IsBidCompatibleWithHead(testROBid(t, headSlot+1, headRoot, headParentHash)))
		require.Equal(t, false, service.IsBidCompatibleWithHead(testROBid(t, headSlot+1, headRoot, headBlockHash)))
	})

	t.Run("builds on head empty variant when forkchoice prefers empty", func(t *testing.T) {
		service := setup(t)
		require.Equal(t, true, service.IsBidCompatibleWithHead(testROBid(t, headSlot+2, headRoot, headParentHash)))
		require.Equal(t, false, service.IsBidCompatibleWithHead(testROBid(t, headSlot+2, headRoot, headBlockHash)))
	})

}

func TestSetHeadFull(t *testing.T) {
	service, _ := setupGloasService(t, &mockExecution.EngineClient{})
	root := bytesutil.ToBytes32([]byte("head"))
	_, blk := testGloasState(t, 1, params.BeaconConfig().ZeroHash, bytesutil.ToBytes32([]byte("hash")))
	signed, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)

	headBlock := service.setHeadFull(root)
	require.IsNil(t, headBlock)

	service.head = &head{root: bytesutil.ToBytes32([]byte("other")), block: signed}
	headBlock = service.setHeadFull(root)
	require.IsNil(t, headBlock)

	service.head = &head{root: root, block: signed}
	headBlock = service.setHeadFull(root)
	require.NotNil(t, headBlock)
	require.Equal(t, true, service.head.full)

	headBlock = service.setHeadFull(root)
	require.NotNil(t, headBlock)
	require.Equal(t, true, service.head.full)
}

func TestPostPayloadTasks_BetsAgainstLatePayload(t *testing.T) {
	logHook := logTest.NewGlobal()
	service, _ := setupGloasService(t, &mockExecution.EngineClient{})
	resetCfg := features.InitWithReset(&features.Flags{ReorgLatePayloads: true, PrepareAllPayloads: true})
	defer resetCfg()

	root := bytesutil.ToBytes32([]byte("late-head"))
	blockHash := bytesutil.ToBytes32([]byte("hash1"))
	service.SetGenesisTime(time.Now().Add(-time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second))
	blockSlot := service.CurrentSlot()

	base, blk := testGloasState(t, blockSlot, params.BeaconConfig().ZeroHash, blockHash)
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)
	signed, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	insertGloasBlock(t, service, base, blk, root)

	env := &ethpb.ExecutionPayloadEnvelope{
		BeaconBlockRoot:       root[:],
		ParentBeaconBlockRoot: make([]byte, 32),
		Payload:               &enginev1.ExecutionPayloadGloas{BlockHash: blockHash[:], ParentHash: make([]byte, 32)},
	}
	envelope, err := blocks.WrappedROExecutionPayloadEnvelope(env)
	require.NoError(t, err)
	require.NoError(t, service.InsertPayload(envelope))

	service.head = &head{root: root, block: signed, state: st, slot: blockSlot}
	recordTestPayloadArrival(t, service, root, blockSlot, false)

	require.NoError(t, service.postPayloadTasks(t.Context(), envelope, st))

	require.LogsContain(t, logHook, "Not building on payload")
	service.headLock.RLock()
	require.Equal(t, false, service.head.full)
	service.headLock.RUnlock()
}

func TestLatePayloadTasks_ReturnsEarlyWhenBlockLate(t *testing.T) {
	logHook := logTest.NewGlobal()
	service, tr := setupGloasService(t, &mockExecution.EngineClient{})

	blockHash := bytesutil.ToBytes32([]byte("hash1"))
	base, _ := testGloasState(t, 1, params.BeaconConfig().ZeroHash, blockHash)
	base.LatestBlockHash = blockHash[:]
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)

	headRoot := bytesutil.ToBytes32([]byte("headroot"))
	service.head = &head{
		root:  headRoot,
		state: st,
		slot:  1,
	}
	// Set genesis time so CurrentSlot > HeadSlot.
	service.SetGenesisTime(time.Now().Add(-2 * time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second))

	service.latePayloadTasks(tr.ctx)
	require.LogsDoNotContain(t, logHook, "Could not notify forkchoice update")
	// No payload ID should have been cached.
	_, has := service.cfg.PayloadIDCache.PayloadID(service.CurrentSlot()+1, headRoot, false)
	require.Equal(t, false, has)
}

func TestLatePayloadTasks_SendsFCU(t *testing.T) {
	logHook := logTest.NewGlobal()
	resetCfg := features.InitWithReset(&features.Flags{
		PrepareAllPayloads: true,
	})
	defer resetCfg()

	pid := &enginev1.PayloadIDBytes{1, 2, 3, 4, 5, 6, 7, 8}
	service, tr := setupGloasService(t, &mockExecution.EngineClient{PayloadIDBytes: pid})

	blockHash := bytesutil.ToBytes32([]byte("hash1"))
	base, blk := testGloasState(t, 1, params.BeaconConfig().ZeroHash, blockHash)
	base.LatestBlockHash = blockHash[:]
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)

	signed, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)

	headRoot := bytesutil.ToBytes32([]byte("headroot"))
	insertGloasBlock(t, service, base, blk, headRoot)
	service.head = &head{
		root:  headRoot,
		block: signed,
		state: st,
		slot:  1,
	}
	// CurrentSlot == HeadSlot == 1: place genesis 1.5 slots ago so we're solidly in slot 1.
	service.SetGenesisTime(time.Now().Add(-3 * time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second / 2))
	service.SetForkChoiceGenesisTime(service.genesisTime)

	service.latePayloadTasks(tr.ctx)
	require.LogsDoNotContain(t, logHook, "Could not notify forkchoice update")
	require.LogsDoNotContain(t, logHook, "Could not get")
	// Payload ID should have been cached.
	cachedPid, has := service.cfg.PayloadIDCache.PayloadID(service.CurrentSlot()+1, headRoot, false)
	require.Equal(t, true, has)
	require.Equal(t, primitives.PayloadID(pid[:]), cachedPid)
}

func TestLatePayloadTasks_SendsFCUWhilePayloadSyncing(t *testing.T) {
	resetCfg := features.InitWithReset(&features.Flags{
		PrepareAllPayloads: true,
	})
	defer resetCfg()

	pid := &enginev1.PayloadIDBytes{1, 2, 3, 4, 5, 6, 7, 8}
	service, tr := setupGloasService(t, &mockExecution.EngineClient{PayloadIDBytes: pid})

	blockHash := bytesutil.ToBytes32([]byte("hash1"))
	base, blk := testGloasState(t, 1, params.BeaconConfig().ZeroHash, blockHash)
	base.LatestBlockHash = blockHash[:]
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)

	signed, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)

	headRoot := bytesutil.ToBytes32([]byte("headroot"))
	insertGloasBlock(t, service, base, blk, headRoot)
	service.head = &head{
		root:  headRoot,
		block: signed,
		state: st,
		slot:  1,
	}
	service.SetGenesisTime(time.Now().Add(-3 * time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second / 2))
	service.SetForkChoiceGenesisTime(service.genesisTime)

	// The envelope validating past the 9s mark must not starve the proposer of the empty build.
	require.NoError(t, service.payloadBeingSynced.set(headRoot))
	defer service.payloadBeingSynced.unset(headRoot)

	service.latePayloadTasks(tr.ctx)
	cachedPid, has := service.cfg.PayloadIDCache.PayloadID(service.CurrentSlot()+1, headRoot, false)
	require.Equal(t, true, has)
	require.Equal(t, primitives.PayloadID(pid[:]), cachedPid)
}

func TestLateBlockTasks_GloasFCU(t *testing.T) {
	logHook := logTest.NewGlobal()
	resetCfg := features.InitWithReset(&features.Flags{
		PrepareAllPayloads: true,
	})
	defer resetCfg()

	pid := &enginev1.PayloadIDBytes{1, 2, 3, 4, 5, 6, 7, 8}
	service, tr := setupGloasService(t, &mockExecution.EngineClient{PayloadIDBytes: pid})

	blockHash := bytesutil.ToBytes32([]byte("hash1"))
	base, blk := testGloasState(t, 1, params.BeaconConfig().ZeroHash, blockHash)
	base.LatestBlockHash = blockHash[:]
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)

	headRoot := bytesutil.ToBytes32([]byte("headroot"))
	insertGloasBlock(t, service, base, blk, headRoot)
	service.head = &head{
		root:  headRoot,
		state: st,
		slot:  1,
	}

	// Set genesis time so CurrentSlot > HeadSlot, triggering late block logic.
	service.SetGenesisTime(time.Now().Add(-2 * time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second))
	service.SetForkChoiceGenesisTime(service.genesisTime)

	service.lateBlockTasks(tr.ctx)
	require.LogsDoNotContain(t, logHook, "could not perform late block tasks")

	// Payload ID should have been cached by the Gloas FCU path.
	cachedPid, has := service.cfg.PayloadIDCache.PayloadID(service.CurrentSlot()+1, headRoot, false)
	require.Equal(t, true, has)
	require.Equal(t, primitives.PayloadID(pid[:]), cachedPid)
}

// TestLateBlockTasks_GloasForkBoundary_PreforkBidUsesHeadRoot verifies that lateBlockTasks
// uses headRoot for the next-slot cache lookup even at the fork boundary.
func TestLateBlockTasks_GloasForkBoundary_PreforkBidUsesHeadRoot(t *testing.T) {
	logHook := logTest.NewGlobal()
	resetCfg := features.InitWithReset(&features.Flags{
		PrepareAllPayloads: true,
	})
	defer resetCfg()

	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 1
	cfg.InitializeForkSchedule()
	params.OverrideBeaconConfig(cfg)

	pid := &enginev1.PayloadIDBytes{1, 2, 3, 4, 5, 6, 7, 8}
	service, tr := setupGloasService(t, &mockExecution.EngineClient{PayloadIDBytes: pid})

	blockHash := bytesutil.ToBytes32([]byte("hash1"))
	base, blk := testGloasState(t, 1, params.BeaconConfig().ZeroHash, blockHash)
	// Make LatestBlockHashMatchesBidBlockHash() true: bid.BlockHash == LatestBlockHash.
	base.LatestBlockHash = blockHash[:]
	// bid.Slot is 0 (pre-fork epoch).

	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)

	headRoot := bytesutil.ToBytes32([]byte("headroot"))
	insertGloasBlock(t, service, base, blk, headRoot)
	service.head = &head{
		root:  headRoot,
		state: st,
		slot:  1,
	}

	// Trigger late block logic: CurrentSlot > HeadSlot.
	service.SetGenesisTime(time.Now().Add(-2 * time.Duration(params.BeaconConfig().SecondsPerSlot) * time.Second))
	service.SetForkChoiceGenesisTime(service.genesisTime)

	service.lateBlockTasks(tr.ctx)
	require.LogsDoNotContain(t, logHook, "could not perform late block tasks")
}
