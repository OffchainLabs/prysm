package blockchain

import (
	"bytes"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	statefeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db/filesystem"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/execution"
	mockExecution "github.com/OffchainLabs/prysm/v7/beacon-chain/execution/testing"
	state_native "github.com/OffchainLabs/prysm/v7/beacon-chain/state/state-native"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	payloadattribute "github.com/OffchainLabs/prysm/v7/consensus-types/payload-attribute"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	logTest "github.com/sirupsen/logrus/hooks/test"
)

func gloasEnvelopeFixture(t *testing.T, blockRoot [32]byte) (*ethpb.BeaconStateGloas, *ethpb.SignedBeaconBlockGloas, *ethpb.SignedExecutionPayloadEnvelope) {
	t.Helper()

	cfg := params.BeaconConfig()
	slot := primitives.Slot(5)
	parentBeaconRoot := bytes.Repeat([]byte{0x11}, 32)
	blockHash := bytesutil.ToBytes32([]byte("payload-hash"))

	sk, err := bls.RandKey()
	require.NoError(t, err)
	pk := sk.PublicKey().Marshal()

	// Get base state and patch the state to be consistent with the payload we will build and sign.
	base, blk := testGloasState(t, slot, bytesutil.ToBytes32(parentBeaconRoot), blockHash)
	base.LatestBlockHeader.Slot = slot
	base.LatestExecutionPayloadBid.Slot = slot
	base.Fork = &ethpb.Fork{
		CurrentVersion:  bytes.Repeat([]byte{0x01}, 4),
		PreviousVersion: bytes.Repeat([]byte{0x01}, 4),
		Epoch:           0,
	}
	base.GenesisValidatorsRoot = make([]byte, 32)
	base.Builders = []*ethpb.Builder{{
		Pubkey:           pk,
		Version:          []byte{0},
		ExecutionAddress: make([]byte, 20),
	}}

	emptyRequestsRoot, err := enginev1.EmptyExecutionRequestsHashTreeRoot()
	require.NoError(t, err)

	base.LatestExecutionPayloadBid.ExecutionRequestsRoot = emptyRequestsRoot[:]
	base.LatestExecutionPayloadBid.BlobKzgCommitments = nil

	// Build a payload that is consistent with the committed bid and the state.
	bid := base.LatestExecutionPayloadBid
	payload := &enginev1.ExecutionPayloadGloas{
		ParentHash:    base.LatestBlockHash,
		FeeRecipient:  make([]byte, 20),
		StateRoot:     make([]byte, 32),
		ReceiptsRoot:  make([]byte, 32),
		LogsBloom:     make([]byte, 256),
		PrevRandao:    bid.PrevRandao,
		BlockNumber:   1,
		GasLimit:      bid.GasLimit,
		Timestamp:     uint64(slot) * cfg.SecondsPerSlot,
		ExtraData:     []byte{},
		BaseFeePerGas: make([]byte, 32),
		BlockHash:     bid.BlockHash,
		Transactions:  &enginev1.ProgressiveTransactionList{},
		Withdrawals:   []*enginev1.Withdrawal{},
		SlotNumber:    slot,
	}

	// Build and sign the envelope.
	envelope := &ethpb.ExecutionPayloadEnvelope{
		BuilderIndex:          0,
		BeaconBlockRoot:       blockRoot[:],
		ParentBeaconBlockRoot: parentBeaconRoot,
		Payload:               payload,
		ExecutionRequests:     &enginev1.ExecutionRequestsGloas{},
	}

	domain, err := signing.Domain(base.Fork, slots.ToEpoch(slot), cfg.DomainBeaconBuilder, base.GenesisValidatorsRoot)
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRoot(envelope, domain)
	require.NoError(t, err)
	signedProto := &ethpb.SignedExecutionPayloadEnvelope{
		Message:   envelope,
		Signature: sk.Sign(signingRoot[:]).Marshal(),
	}

	return base, blk, signedProto
}

// TestReceiveExecutionPayloadEnvelope_EmitEvents verifies the event(`execution_payload`
// and `execution_payload_available`) emission behavior of receiver.
// Key regression: Independent of EL validation, `execution_payload_available`
// must be emitted as soon as the payload data is available,
// while `execution_payload` must only be emitted if the payload is imported successfully.
func TestReceiveExecutionPayloadEnvelope_EmitEvents(t *testing.T) {
	tests := []struct {
		name          string
		engine        *mockExecution.EngineClient
		wantErr       bool
		wantAvailable int
		wantProcessed int
	}{
		{
			name:          "valid payload emits available and processed",
			engine:        &mockExecution.EngineClient{},
			wantErr:       false,
			wantAvailable: 1,
			wantProcessed: 1,
		},
		{
			name:          "EL-invalid still emits available but not processed",
			engine:        &mockExecution.EngineClient{ErrNewPayload: execution.ErrInvalidPayloadStatus},
			wantErr:       true,
			wantAvailable: 1,
			wantProcessed: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, _ := setupGloasService(t, tt.engine)
			ctx := t.Context()

			blockRoot := bytesutil.ToBytes32([]byte("envelope-root"))
			base, blk, signedProto := gloasEnvelopeFixture(t, blockRoot)
			insertGloasBlock(t, s, base, blk, blockRoot)

			events := make(chan *feed.Event, 10)
			sub := s.cfg.StateNotifier.StateFeed().Subscribe(events)
			defer sub.Unsubscribe()

			signed, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signedProto)
			require.NoError(t, err)

			err = s.ReceiveExecutionPayloadEnvelope(ctx, signed)
			if tt.wantErr {
				require.NotNil(t, err)
				require.Equal(t, true, IsInvalidBlock(err))
			} else {
				require.NoError(t, err)
			}

			got := countStateEventsByType(events)
			require.Equal(t, tt.wantAvailable, got[statefeed.ExecutionPayloadAvailable])
			require.Equal(t, tt.wantProcessed, got[statefeed.ExecutionPayloadProcessed])
			require.Equal(t, !tt.wantErr, s.cfg.BeaconDB.HasExecutionPayloadEnvelope(ctx, blockRoot))
		})
	}
}

// TestReceiveExecutionPayloadEnvelope_EnvelopeSavedBeforeAvailableEvent verifies that the
// envelope is retrievable from the DB by the time `execution_payload_available` is emitted,
// so API consumers reacting to the event do not race the DB write.
func TestReceiveExecutionPayloadEnvelope_EnvelopeSavedBeforeAvailableEvent(t *testing.T) {
	s, _ := setupGloasService(t, &mockExecution.EngineClient{})
	ctx := t.Context()

	blockRoot := bytesutil.ToBytes32([]byte("envelope-root"))
	base, blk, signedProto := gloasEnvelopeFixture(t, blockRoot)
	insertGloasBlock(t, s, base, blk, blockRoot)

	events := make(chan *feed.Event, 10)
	sub := s.cfg.StateNotifier.StateFeed().Subscribe(events)
	defer sub.Unsubscribe()

	savedAtEvent := make(chan bool, 1)
	go func() {
		for ev := range events {
			if ev.Type == statefeed.ExecutionPayloadAvailable {
				savedAtEvent <- s.cfg.BeaconDB.HasExecutionPayloadEnvelope(ctx, blockRoot)
				return
			}
		}
	}()

	signed, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signedProto)
	require.NoError(t, err)
	require.NoError(t, s.ReceiveExecutionPayloadEnvelope(ctx, signed))

	select {
	case saved := <-savedAtEvent:
		require.Equal(t, true, saved)
	case <-time.After(5 * time.Second):
		t.Fatal("execution_payload_available event was not received")
	}
}

// TestReceiveExecutionPayloadEnvelope_EmitsHeadV2Event verifies the second head_v2
// emission: importing the execution payload envelope for the current head flips its
// fork-choice payload status from empty to full and emits a head_v2 event for the same
// (block, slot) carrying payload_status "full". A duplicate import must not re-emit.
func TestReceiveExecutionPayloadEnvelope_EmitsHeadV2Event(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.InitializeForkSchedule()
	params.OverrideBeaconConfig(cfg)

	setupEmptyHead := func(t *testing.T) (*Service, chan *feed.Event, interfaces.ROSignedExecutionPayloadEnvelope, [32]byte, primitives.Slot) {
		s, _ := setupGloasService(t, &mockExecution.EngineClient{})
		ctx := t.Context()

		blockRoot := bytesutil.ToBytes32([]byte("envelope-root"))
		base, blk, signedProto := gloasEnvelopeFixture(t, blockRoot)

		parentRoot := bytesutil.ToBytes32(bytes.Repeat([]byte{0x11}, 32))
		parentBlockHash := [32]byte{0xaa}
		zeroHash := params.BeaconConfig().ZeroHash
		pst, parentROBlock, err := prepareGloasForkchoiceState(ctx, 4, parentRoot, zeroHash, parentBlockHash, zeroHash, 0, 0)
		require.NoError(t, err)
		require.NoError(t, s.cfg.ForkChoiceStore.InsertNode(ctx, pst, parentROBlock))

		insertGloasBlock(t, s, base, blk, blockRoot)

		headBlock, err := blocks.NewSignedBeaconBlock(blk)
		require.NoError(t, err)
		headState, err := state_native.NewUnsafe(base)
		require.NoError(t, err)
		s.head = &head{
			root:  blockRoot,
			block: headBlock,
			state: headState,
			slot:  blk.Block.Slot,
			full:  false, // head is not full until the payload is imported
		}

		events := make(chan *feed.Event, 10)
		sub := s.cfg.StateNotifier.StateFeed().Subscribe(events)
		t.Cleanup(sub.Unsubscribe)

		signed, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signedProto)
		require.NoError(t, err)
		return s, events, signed, blockRoot, blk.Block.Slot
	}

	// drainHeadV2 returns every head_v2 event currently buffered on the feed.
	drainHeadV2 := func(t *testing.T, events chan *feed.Event) []*statefeed.HeadV2Data {
		var got []*statefeed.HeadV2Data
		for {
			select {
			case e := <-events:
				if e.Type == statefeed.NewHeadV2 {
					d, ok := e.Data.(*statefeed.HeadV2Data)
					require.Equal(t, true, ok)
					got = append(got, d)
				}
				continue
			default:
			}
			break
		}
		return got
	}

	t.Run("emits once for the empty->full transition", func(t *testing.T) {
		s, events, signed, blockRoot, headSlot := setupEmptyHead(t)
		require.NoError(t, s.ReceiveExecutionPayloadEnvelope(t.Context(), signed))

		headV2 := drainHeadV2(t, events)
		require.Equal(t, 1, len(headV2))
		require.Equal(t, blockRoot, headV2[0].Block)
		require.Equal(t, headSlot, headV2[0].Slot)
		require.Equal(t, version.Gloas, headV2[0].Version)
		require.Equal(t, "full", headV2[0].PayloadStatus.String())
	})

	t.Run("does not re-emit when the same envelope is imported again", func(t *testing.T) {
		s, events, signed, blockRoot, _ := setupEmptyHead(t)
		// The payload is only newly full on the first import; the duplicate is a no-op.
		require.NoError(t, s.ReceiveExecutionPayloadEnvelope(t.Context(), signed))
		require.NoError(t, s.ReceiveExecutionPayloadEnvelope(t.Context(), signed))

		headV2 := drainHeadV2(t, events)
		require.Equal(t, 1, len(headV2))
		require.Equal(t, blockRoot, headV2[0].Block)
		require.Equal(t, "full", headV2[0].PayloadStatus.String())
	})
}

func TestDataAvailable(t *testing.T) {
	saveGloasBlock := func(t *testing.T, service *Service, commitments [][]byte) [32]byte {
		b := util.NewBeaconBlockGloas()
		b.Block.Body.SignedExecutionPayloadBid.Message.BlobKzgCommitments = commitments
		sb, err := blocks.NewSignedBeaconBlock(b)
		require.NoError(t, err)
		root, err := sb.Block().HashTreeRoot()
		require.NoError(t, err)
		require.NoError(t, service.cfg.BeaconDB.SaveBlock(t.Context(), sb))
		return root
	}

	t.Run("unknown block returns error", func(t *testing.T) {
		service, _ := minimalTestService(t, WithDataColumnStorage(filesystem.NewEphemeralDataColumnStorage(t)))
		_, err := service.DataAvailable(t.Context(), [32]byte{'a'}, 0)
		require.NotNil(t, err)
	})
	t.Run("no blob commitments", func(t *testing.T) {
		service, _ := minimalTestService(t, WithDataColumnStorage(filesystem.NewEphemeralDataColumnStorage(t)))
		root := saveGloasBlock(t, service, nil)
		available, err := service.DataAvailable(t.Context(), root, 0)
		require.NoError(t, err)
		require.Equal(t, true, available)
	})
	t.Run("commitments with no columns stored", func(t *testing.T) {
		service, _ := minimalTestService(t, WithDataColumnStorage(filesystem.NewEphemeralDataColumnStorage(t)))
		root := saveGloasBlock(t, service, [][]byte{bytesutil.PadTo([]byte{0x01}, 48)})
		available, err := service.DataAvailable(t.Context(), root, 0)
		require.NoError(t, err)
		require.Equal(t, false, available)
	})
}

// countStateEventsByType is a helper function for counting the number of events
// of each type received on a channel.
func countStateEventsByType(ch chan *feed.Event) map[feed.EventType]int {
	got := make(map[feed.EventType]int)
	for {
		select {
		case e := <-ch:
			got[e.Type]++
		default:
			return got
		}
	}
}

func TestCallNewPayload_HezeDispatch(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.HezeForkEpoch = 1
	params.OverrideBeaconConfig(cfg)

	payload, err := blocks.WrappedExecutionPayloadGloas(&enginev1.ExecutionPayloadGloas{BlockHash: make([]byte, 32)})
	require.NoError(t, err)
	hezeSlot := primitives.Slot(cfg.SlotsPerEpoch)
	notSatisfied := false

	for _, tc := range []struct {
		name   string
		slot   primitives.Slot
		wantV6 bool
	}{
		{name: "Gloas slot uses NewPayload", slot: hezeSlot - 1},
		{name: "Heze slot uses NewPayloadWithInclusionList", slot: hezeSlot, wantV6: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			engine := &mockExecution.EngineClient{InclusionListSatisfied: &notSatisfied}
			s := &Service{cfg: &config{ExecutionEngineCaller: engine}}
			claims := []*enginev1.OmissionClaim{{TransactionHash: make([]byte, 32), EvaluationIndex: 1}}
			valid, ilSatisfied, err := s.callNewPayload(t.Context(), payload, nil, [32]byte{}, &enginev1.ExecutionRequestsGloas{}, tc.slot, nil, claims)
			require.NoError(t, err)
			require.Equal(t, true, valid)
			require.Equal(t, !tc.wantV6, ilSatisfied)
			require.Equal(t, tc.wantV6, engine.RecordedInclusionLists != nil)
			if tc.wantV6 {
				require.DeepEqual(t, emptyInclusionLists(), engine.RecordedInclusionLists)
				require.Equal(t, claims[0], engine.RecordedOmissionClaims[0])
			}
		})
	}
}

// receiveHezeEnvelope imports the fixture envelope at slot 5 with Heze active and one timely and one late inclusion list for slot 4.
func receiveHezeEnvelope(t *testing.T, engine *mockExecution.EngineClient) (*Service, [32]byte, [32]byte) {
	setHezeAtGenesis(t)
	s, _ := setupGloasService(t, engine)
	blockRoot := bytesutil.ToBytes32([]byte("envelope-root"))
	base, blk, signedProto := gloasEnvelopeFixture(t, blockRoot)
	for range 64 {
		base.Validators = append(base.Validators, &ethpb.Validator{
			PublicKey:             make([]byte, 48),
			WithdrawalCredentials: make([]byte, 32),
			EffectiveBalance:      params.BeaconConfig().MaxEffectiveBalance,
			ExitEpoch:             params.BeaconConfig().FarFutureEpoch,
			WithdrawableEpoch:     params.BeaconConfig().FarFutureEpoch,
		})
		base.Balances = append(base.Balances, params.BeaconConfig().MaxEffectiveBalance)
	}
	insertGloasBlock(t, s, base, blk, blockRoot)

	// The IL slot is in epoch 0, so its dependent root is the origin block root.
	st, err := state_native.NewUnsafe(base)
	require.NoError(t, err)
	committee, err := helpers.InclusionListCommittee(t.Context(), st, 4)
	require.NoError(t, err)
	for i, tx := range []string{"timely-tx", "late-tx"} {
		il := &ethpb.InclusionList{Slot: 4, ValidatorIndex: committee[i], DependentRoot: s.originBlockRoot[:], Transactions: ilTransactions(t, []byte(tx))}
		s.InclusionListStore().Process(&ethpb.SignedInclusionList{Message: il, Signature: make([]byte, 96)}, i == 0)
	}
	signed, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signedProto)
	require.NoError(t, err)
	require.NoError(t, s.ReceiveExecutionPayloadEnvelope(t.Context(), signed))
	want := emptyInclusionLists()
	for i, idx := range committee {
		if idx == committee[0] {
			want[i] = [][]byte{[]byte("timely-tx")}
		}
	}
	require.DeepEqual(t, want, engine.RecordedInclusionLists)
	return s, blockRoot, bytesutil.ToBytes32(signedProto.Message.Payload.BlockHash)
}

func TestReceiveExecutionPayloadEnvelope_InclusionListSatisfaction(t *testing.T) {
	satisfied, unsatisfied := true, false
	tests := []struct {
		name           string
		engine         *mockExecution.EngineClient
		want           bool
		wantOptimistic bool
		wantWarning    bool
	}{
		{name: "VALID and satisfied", engine: &mockExecution.EngineClient{InclusionListSatisfied: &satisfied}, want: true},
		{name: "VALID and not satisfied", engine: &mockExecution.EngineClient{InclusionListSatisfied: &unsatisfied}, want: false},
		{name: "VALID without the flag is satisfied", engine: &mockExecution.EngineClient{}, want: true, wantWarning: true},
		{name: "SYNCING is satisfied", engine: &mockExecution.EngineClient{ErrNewPayload: execution.ErrAcceptedSyncingPayloadStatus}, want: true, wantOptimistic: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hook := logTest.NewGlobal()
			s, root, _ := receiveHezeEnvelope(t, tt.engine)
			s.cfg.ForkChoiceStore.RLock()
			got := s.cfg.ForkChoiceStore.IsPayloadInclusionListSatisfied(root)
			optimistic, err := s.cfg.ForkChoiceStore.IsOptimistic(root)
			s.cfg.ForkChoiceStore.RUnlock()
			require.NoError(t, err)
			require.Equal(t, tt.want, got)
			require.Equal(t, tt.wantOptimistic, optimistic)
			if tt.wantWarning {
				require.LogsContain(t, hook, "without inclusionListSatisfied")
			} else {
				require.LogsDoNotContain(t, hook, "without inclusionListSatisfied")
			}
		})
	}
}

func TestNotifyForkchoiceUpdateGloas_InclusionListSatisfaction(t *testing.T) {
	satisfied, unsatisfied := true, false
	isSatisfied := func(s *Service, root [32]byte) bool {
		s.cfg.ForkChoiceStore.RLock()
		defer s.cfg.ForkChoiceStore.RUnlock()
		return s.cfg.ForkChoiceStore.IsPayloadInclusionListSatisfied(root)
	}
	t.Run("VALID and false records an optimistic payload as not satisfied", func(t *testing.T) {
		engine := &mockExecution.EngineClient{ErrNewPayload: execution.ErrAcceptedSyncingPayloadStatus}
		s, root, hash := receiveHezeEnvelope(t, engine)
		require.Equal(t, true, isSatisfied(s, root))
		engine.ForkchoiceInclusionListSatisfied = &unsatisfied
		_, _, err := s.notifyForkchoiceUpdateGloas(t.Context(), root, hash, payloadattribute.EmptyWithVersion(version.Heze))
		require.NoError(t, err)
		require.Equal(t, false, isSatisfied(s, root))
	})
	t.Run("VALID and false on an empty child head records the optimistic parent payload", func(t *testing.T) {
		engine := &mockExecution.EngineClient{ErrNewPayload: execution.ErrAcceptedSyncingPayloadStatus}
		s, root, hash := receiveHezeEnvelope(t, engine)
		// The child is an empty node: its own payload is not revealed, so the forkchoice update carries the parent payload hash.
		childRoot := bytesutil.ToBytes32([]byte("empty-child-root"))
		childBase, childBlk := testGloasState(t, 6, root, bytesutil.ToBytes32([]byte("child-hash")))
		insertGloasBlock(t, s, childBase, childBlk, childRoot)
		engine.ForkchoiceInclusionListSatisfied = &unsatisfied
		_, _, err := s.notifyForkchoiceUpdateGloas(t.Context(), childRoot, hash, payloadattribute.EmptyWithVersion(version.Heze))
		require.NoError(t, err)
		require.Equal(t, false, isSatisfied(s, root))
	})
	t.Run("a VALID payload keeps its newPayload flag", func(t *testing.T) {
		engine := &mockExecution.EngineClient{InclusionListSatisfied: &satisfied}
		s, root, hash := receiveHezeEnvelope(t, engine)
		engine.ForkchoiceInclusionListSatisfied = &unsatisfied
		_, _, err := s.notifyForkchoiceUpdateGloas(t.Context(), root, hash, payloadattribute.EmptyWithVersion(version.Heze))
		require.NoError(t, err)
		require.Equal(t, true, isSatisfied(s, root))
	})
	t.Run("another head hash leaves the payload unchanged", func(t *testing.T) {
		engine := &mockExecution.EngineClient{ErrNewPayload: execution.ErrAcceptedSyncingPayloadStatus}
		s, root, _ := receiveHezeEnvelope(t, engine)
		engine.ForkchoiceInclusionListSatisfied = &unsatisfied
		_, _, err := s.notifyForkchoiceUpdateGloas(t.Context(), root, [32]byte{'x'}, payloadattribute.EmptyWithVersion(version.Heze))
		require.NoError(t, err)
		require.Equal(t, true, isSatisfied(s, root))
	})
	t.Run("a null flag leaves the payload unchanged", func(t *testing.T) {
		engine := &mockExecution.EngineClient{ErrNewPayload: execution.ErrAcceptedSyncingPayloadStatus}
		s, root, hash := receiveHezeEnvelope(t, engine)
		_, _, err := s.notifyForkchoiceUpdateGloas(t.Context(), root, hash, payloadattribute.EmptyWithVersion(version.Heze))
		require.NoError(t, err)
		require.Equal(t, true, isSatisfied(s, root))
	})
}

func TestNotifyNewEnvelopeFromBlock_HezeUnderForkchoiceLock(t *testing.T) {
	setHezeAtGenesis(t)
	engine := &mockExecution.EngineClient{}
	s, _ := setupGloasService(t, engine)
	slot := 2*params.BeaconConfig().SlotsPerEpoch + 1
	blockRoot := bytesutil.ToBytes32([]byte("batch-root"))
	blockHash := bytesutil.ToBytes32([]byte("batch-hash"))
	_, blk := testGloasState(t, slot, [32]byte{}, blockHash)
	signed, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	roblock, err := blocks.NewROBlockWithRoot(signed, blockRoot)
	require.NoError(t, err)
	env := testSignedEnvelope(t, blockRoot, slot, blockHash[:]).Message
	env.Payload.SlotNumber = slot
	envelope, err := blocks.WrappedROExecutionPayloadEnvelope(env)
	require.NoError(t, err)
	require.Equal(t, slot, envelope.Slot())

	// The batch import path holds the forkchoice write lock, so it must not read the inclusion list dependent root.
	s.cfg.ForkChoiceStore.Lock()
	defer s.cfg.ForkChoiceStore.Unlock()
	done := make(chan error, 1)
	go func() {
		_, err := s.notifyNewEnvelopeFromBlock(t.Context(), roblock, envelope)
		done <- err
	}()
	select {
	case err := <-done:
		require.NoError(t, err)
	case <-time.After(5 * time.Second):
		t.Fatal("notifyNewEnvelopeFromBlock blocked on the forkchoice lock")
	}
	require.DeepEqual(t, emptyInclusionLists(), engine.RecordedInclusionLists)
}

func TestNotifyForkchoiceUpdateGloas_NilAttributesVersion(t *testing.T) {
	t.Run("Gloas head sends Gloas attributes", func(t *testing.T) {
		engine := &mockExecution.EngineClient{}
		s, _ := setupGloasService(t, engine)
		_, _, err := s.notifyForkchoiceUpdateGloas(t.Context(), [32]byte{}, [32]byte{'h'}, nil)
		require.NoError(t, err)
		require.Equal(t, version.Gloas, engine.FetchedAttributes.Version())
	})
	t.Run("Heze head sends Heze attributes", func(t *testing.T) {
		engine := &mockExecution.EngineClient{}
		s, root, hash := receiveHezeEnvelope(t, engine)
		_, _, err := s.notifyForkchoiceUpdateGloas(t.Context(), root, hash, nil)
		require.NoError(t, err)
		require.Equal(t, version.Heze, engine.FetchedAttributes.Version())
	})
}
