package forkchoice

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db/iface"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/execution"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice"
	doublylinkedtree "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/doubly-linked-tree"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stategen"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/ethereum/go-ethereum/common"
)

type Builder struct {
	service  *blockchain.Service
	lastTick int64
	execMock *engineMock
	vwait    *verification.InitializerWaiter
	fc       forkchoice.ForkChoicer
	sg       *stategen.State
	db       iface.HeadAccessDatabase
	ppc      *cache.ProposerPreferencesCache
	fcr      bool
}

// NewFCRBuilder creates a Builder with fast confirmation rule enabled.
func NewFCRBuilder(t testing.TB, initialState state.BeaconState, initialBlock interfaces.ReadOnlySignedBeaconBlock) *Builder {
	resetFeatures := features.InitWithReset(&features.Flags{EnableFastConfirmation: true, RejectAttesterSlashings: true})

	b := NewBuilder(t, initialState, initialBlock)
	b.fcr = true
	b.service.InitFastConfirmation()
	t.Cleanup(resetFeatures)

	return b
}

func NewBuilder(t testing.TB, initialState state.BeaconState, initialBlock interfaces.ReadOnlySignedBeaconBlock) *Builder {
	return NewBuilderWithContext(t.Context(), t, initialState, initialBlock)
}

// NewBuilderWithContext creates a Builder whose chain service runs with ctx and opts.
func NewBuilderWithContext(ctx context.Context, t testing.TB, initialState state.BeaconState, initialBlock interfaces.ReadOnlySignedBeaconBlock, opts ...blockchain.Option) *Builder {
	execMock := &engineMock{
		powBlocks: make(map[[32]byte]*ethpb.PowBlock),
	}
	cw := startup.NewClockSynchronizer()
	service, sg, fc, beaconDB, ppc := startChainService(ctx, t, initialState, initialBlock, execMock, cw, opts...)
	// blob spectests use a weird Fork in the genesis beacon state that has different previous and current versions.
	// This trips up the lite fork lookup code in the blob verifier that figures out the fork
	// based on the slot of the block. So just for spectests we override that behavior and get the fork from the state
	// which matches the behavior of block verification.
	getFork := func(targetEpoch primitives.Epoch) (*ethpb.Fork, error) {
		return initialState.Fork(), nil
	}
	bvw := verification.NewInitializerWaiter(cw, fc, sg, service, verification.WithForkLookup(getFork))
	return &Builder{
		service:  service,
		execMock: execMock,
		vwait:    bvw,
		fc:       fc,
		sg:       sg,
		db:       beaconDB,
		ppc:      ppc,
	}
}

// Service returns the chain service.
func (bb *Builder) Service() *blockchain.Service { return bb.service }

// ForkChoicer returns the fork choice store.
func (bb *Builder) ForkChoicer() forkchoice.ForkChoicer { return bb.fc }

// StateGen returns the state generator.
func (bb *Builder) StateGen() *stategen.State { return bb.sg }

// DB returns the beacon database.
func (bb *Builder) DB() iface.HeadAccessDatabase { return bb.db }

// ProposerPreferencesCache returns the proposer preferences cache of the chain service.
func (bb *Builder) ProposerPreferencesCache() *cache.ProposerPreferencesCache { return bb.ppc }

func hasFCRFields(c *Check) bool {
	return c.ConfirmedRoot != nil || c.PreviousSlotHead != nil || c.CurrentSlotHead != nil ||
		c.PreviousEpochObservedJustifiedCheckpoint != nil || c.CurrentEpochObservedJustifiedCheckpoint != nil ||
		c.PreviousEpochGreatestUnrealizedCheckpoint != nil || c.SafeExecutionBlockHash != nil
}

func (bb *Builder) runFCR(ctx context.Context, slot primitives.Slot) {
	fcr := bb.service.FCR()
	if fcr == nil {
		return
	}
	fcr.OnFastConfirmation(ctx, slot)
}

// Tick resets the genesis time to now()-tick and adjusts the slot to the appropriate value.
func (bb *Builder) Tick(t testing.TB, tick int64) {
	now := time.Now()
	bb.service.SetGenesisTime(time.Unix(now.Unix()-tick, 0))
	bb.service.SetForkChoiceGenesisTime(now.Add(-1 * time.Duration(tick) * time.Second))
	lastSlot := uint64(bb.lastTick) / params.BeaconConfig().SecondsPerSlot
	currentSlot := uint64(tick) / params.BeaconConfig().SecondsPerSlot
	for lastSlot < currentSlot {
		lastSlot++
		bb.service.SetForkChoiceGenesisTime(time.Now().Add(-1 * time.Duration(params.BeaconConfig().SecondsPerSlot*lastSlot) * time.Second))
		require.NoError(t, bb.service.NewSlot(t.Context(), primitives.Slot(lastSlot)))
	}
	if tick > int64(params.BeaconConfig().SecondsPerSlot*lastSlot) {
		bb.service.SetForkChoiceGenesisTime(time.Now().Add(-1 * time.Duration(tick) * time.Second))
	}
	bb.lastTick = tick
}

// SetPayloadStatus sets the payload status that the engine will return
func (bb *Builder) SetPayloadStatus(resp *MockEngineResp) error {
	if resp == nil {
		return errors.New("invalid nil payload status")
	}
	if resp.LatestValidHash == nil {
		bb.execMock.latestValidHash = common.FromHex("0x0000000000000000000000000000000000000000000000000000000000000000")
	} else {
		bb.execMock.latestValidHash = common.FromHex(*resp.LatestValidHash)
	}
	if resp.Status == nil {
		return errors.New("invalid nil status")
	}
	switch *resp.Status {
	case "SYNCING":
		bb.execMock.payloadStatus = execution.ErrAcceptedSyncingPayloadStatus
	case "VALID":
		bb.execMock.payloadStatus = nil
	case "INVALID":
		bb.execMock.payloadStatus = execution.ErrInvalidPayloadStatus
	default:
		return errors.New("unknown payload status")
	}
	return nil
}

// SetEngineStatus sets the error the engine returns for new payloads and fork choice updates.
func (bb *Builder) SetEngineStatus(err error) {
	bb.execMock.payloadStatus = err
}

// block returns the block root.
func (bb *Builder) block(t testing.TB, b interfaces.ReadOnlySignedBeaconBlock) [32]byte {
	r, err := b.Block().HashTreeRoot()
	require.NoError(t, err)
	return r
}

// InvalidBlock receives the invalid block and notifies forkchoice.
func (bb *Builder) InvalidBlock(t testing.TB, b interfaces.ReadOnlySignedBeaconBlock) {
	r := bb.block(t, b)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	require.Equal(t, true, bb.service.ReceiveBlock(ctx, b, r, nil) != nil)
}

// ValidBlock receives the valid block and notifies forkchoice.
func (bb *Builder) ValidBlock(t testing.TB, b interfaces.ReadOnlySignedBeaconBlock) {
	r := bb.block(t, b)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	require.NoError(t, bb.service.ReceiveBlock(ctx, b, r, nil))
	bb.recordIfEarly(b, r)
}

func (bb *Builder) recordIfEarly(b interfaces.ReadOnlySignedBeaconBlock, root [32]byte) {
	cfg := params.BeaconConfig()
	slot := b.Block().Slot()
	if uint64(bb.lastTick)/cfg.SecondsPerSlot != uint64(slot) {
		return
	}
	slotStart := int64(uint64(slot) * cfg.SecondsPerSlot)
	if time.Duration(bb.lastTick-slotStart)*time.Second >= cfg.SlotComponentDuration(cfg.EquivocationEarlyDueBPS) {
		return
	}
	bb.service.RecordBlockForEquivocation(slot, b.Block().ProposerIndex(), root)
}

// ExecutionPayloadEnvelope receives an envelope and notifies the chain service.
// If expectValid is false the receive call must error; otherwise it must succeed.
func (bb *Builder) ExecutionPayloadEnvelope(t testing.TB, signed *ethpb.SignedExecutionPayloadEnvelope, expectValid bool) {
	ro, err := blocks.WrappedROSignedExecutionPayloadEnvelope(signed)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	err = bb.service.ReceiveExecutionPayloadEnvelope(ctx, ro)
	if expectValid {
		require.NoError(t, err)
	} else {
		require.NotNil(t, err)
	}
}

// PayloadAttestationMessage feeds the message to the chain service.
// If expectValid is false the receive call must error; otherwise it must succeed.
func (bb *Builder) PayloadAttestationMessage(t testing.TB, m *ethpb.PayloadAttestationMessage, expectValid bool) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	err := bb.service.ReceivePayloadAttestationMessage(ctx, m)
	if expectValid {
		require.NoError(t, err)
	} else {
		require.NotNil(t, err, "expected payload attestation message to be rejected")
	}
}

// PoWBlock receives the block and notifies a mocked execution engine.
func (bb *Builder) PoWBlock(pb *ethpb.PowBlock) {
	bb.execMock.powBlocks[bytesutil.ToBytes32(pb.BlockHash)] = pb
}

// Attestation receives the attestation and updates forkchoice.
func (bb *Builder) Attestation(t testing.TB, a ethpb.Att) {
	require.NoError(t, bb.service.OnAttestation(context.TODO(), a, params.BeaconConfig().MaximumGossipClockDisparityDuration()))
}

// AttesterSlashing receives an attester slashing and feeds it to forkchoice.
func (bb *Builder) AttesterSlashing(s ethpb.AttSlashing) {
	slashings := []ethpb.AttSlashing{s}
	bb.service.InsertSlashingsToForkChoiceStore(context.TODO(), slashings)
}

// Check evaluates the fork choice results and compares them to the expected values.
func (bb *Builder) Check(t testing.TB, c *Check) {
	if c == nil {
		return
	}
	ctx := t.Context()
	require.NoError(t, bb.service.UpdateAndSaveHeadWithBalances(ctx))
	// The generator yields a checks step with FCR fields after every on_fast_confirmation call, so the rule runs once per such step, not on ticks.
	if bb.fcr && hasFCRFields(c) {
		bb.runFCR(ctx, primitives.Slot(uint64(bb.lastTick)/params.BeaconConfig().SecondsPerSlot))
	}
	if c.Head != nil {
		r, err := bb.service.HeadRoot(ctx)
		require.NoError(t, err)
		wantedRoot := common.FromHex(c.Head.Root)
		require.Equal(t, true, bytes.Equal(wantedRoot, r), fmt.Sprintf("Roots differ. wanted %#x, got %#x", wantedRoot, r))
		require.Equal(t, primitives.Slot(c.Head.Slot), bb.service.HeadSlot())
		if c.Head.PayloadStatus != nil {
			_, _, full, err := bb.fc.FullHead(ctx)
			require.NoError(t, err)
			got := 0
			if full {
				got = 1
			}
			require.Equal(t, *c.Head.PayloadStatus, got, "head payload status mismatch")
		}
	}
	if c.JustifiedCheckPoint != nil {
		cp := &ethpb.Checkpoint{
			Epoch: primitives.Epoch(c.JustifiedCheckPoint.Epoch),
			Root:  common.FromHex(c.JustifiedCheckPoint.Root),
		}
		got := bb.service.CurrentJustifiedCheckpt()
		require.DeepEqual(t, cp, got)
	}
	if c.FinalizedCheckPoint != nil {
		cp := &ethpb.Checkpoint{
			Epoch: primitives.Epoch(c.FinalizedCheckPoint.Epoch),
			Root:  common.FromHex(c.FinalizedCheckPoint.Root),
		}
		got := bb.service.FinalizedCheckpt()
		require.DeepSSZEqual(t, cp, got)
	}
	if c.ProposerBoostRoot != nil {
		want := fmt.Sprintf("%#x", common.FromHex(*c.ProposerBoostRoot))
		got := fmt.Sprintf("%#x", bb.service.ProposerBoost())
		require.Equal(t, want, got)
	}
	if c.GetProposerHead != nil {
		want := fmt.Sprintf("%#x", common.FromHex(*c.GetProposerHead))
		got := fmt.Sprintf("%#x", bb.service.GetProposerHead())
		require.Equal(t, want, got)
	}
	if c.PayloadTimelinessVote != nil || c.PayloadDataAvailabilityVote != nil {
		dlt, ok := bb.fc.(*doublylinkedtree.ForkChoice)
		require.Equal(t, true, ok, "forkchoice is not a doubly linked tree")
		bb.fc.Lock()
		defer bb.fc.Unlock()
		if c.PayloadTimelinessVote != nil {
			root := bytesutil.ToBytes32(common.FromHex(c.PayloadTimelinessVote.BlockRoot))
			attesters, present, _, ok := dlt.PTCVotes(root)
			require.Equal(t, true, ok, "no forkchoice node for payload_timeliness_vote root")
			checkPTCVotes(t, "payload_timeliness_vote", c.PayloadTimelinessVote, attesters, present)
		}
		if c.PayloadDataAvailabilityVote != nil {
			root := bytesutil.ToBytes32(common.FromHex(c.PayloadDataAvailabilityVote.BlockRoot))
			attesters, _, da, ok := dlt.PTCVotes(root)
			require.Equal(t, true, ok, "no forkchoice node for payload_data_availability_vote root")
			checkPTCVotes(t, "payload_data_availability_vote", c.PayloadDataAvailabilityVote, attesters, da)
		}
	}

	fcr := bb.service.FCR()
	if c.ConfirmedRoot != nil && fcr != nil {
		want := fmt.Sprintf("%#x", common.FromHex(*c.ConfirmedRoot))
		got := fmt.Sprintf("%#x", fcr.ConfirmedRoot())
		require.Equal(t, want, got, "confirmed_root mismatch")
	}
	if c.PreviousSlotHead != nil && fcr != nil {
		want := fmt.Sprintf("%#x", common.FromHex(*c.PreviousSlotHead))
		got := fmt.Sprintf("%#x", fcr.PreviousSlotHead())
		require.Equal(t, want, got, "previous_slot_head mismatch")
	}
	if c.CurrentSlotHead != nil && fcr != nil {
		want := fmt.Sprintf("%#x", common.FromHex(*c.CurrentSlotHead))
		got := fmt.Sprintf("%#x", fcr.CurrentSlotHead())
		require.Equal(t, want, got, "current_slot_head mismatch")
	}
	if c.PreviousEpochObservedJustifiedCheckpoint != nil && fcr != nil {
		cp := fcr.PreviousEpochObservedJustifiedCheckpoint()
		require.Equal(t, primitives.Epoch(c.PreviousEpochObservedJustifiedCheckpoint.Epoch), cp.Epoch, "previous_epoch_observed_justified_checkpoint epoch mismatch")
		wantRoot := fmt.Sprintf("%#x", common.FromHex(c.PreviousEpochObservedJustifiedCheckpoint.Root))
		gotRoot := fmt.Sprintf("%#x", cp.Root)
		require.Equal(t, wantRoot, gotRoot, "previous_epoch_observed_justified_checkpoint root mismatch")
	}
	if c.CurrentEpochObservedJustifiedCheckpoint != nil && fcr != nil {
		cp := fcr.CurrentEpochObservedJustifiedCheckpoint()
		require.Equal(t, primitives.Epoch(c.CurrentEpochObservedJustifiedCheckpoint.Epoch), cp.Epoch, "current_epoch_observed_justified_checkpoint epoch mismatch")
		wantRoot := fmt.Sprintf("%#x", common.FromHex(c.CurrentEpochObservedJustifiedCheckpoint.Root))
		gotRoot := fmt.Sprintf("%#x", cp.Root)
		require.Equal(t, wantRoot, gotRoot, "current_epoch_observed_justified_checkpoint root mismatch")
	}
	if c.PreviousEpochGreatestUnrealizedCheckpoint != nil && fcr != nil {
		cp := fcr.PreviousEpochGreatestUnrealizedCheckpoint()
		require.Equal(t, primitives.Epoch(c.PreviousEpochGreatestUnrealizedCheckpoint.Epoch), cp.Epoch, "previous_epoch_greatest_unrealized_checkpoint epoch mismatch")
		wantRoot := fmt.Sprintf("%#x", common.FromHex(c.PreviousEpochGreatestUnrealizedCheckpoint.Root))
		gotRoot := fmt.Sprintf("%#x", cp.Root)
		require.Equal(t, wantRoot, gotRoot, "previous_epoch_greatest_unrealized_checkpoint root mismatch")
	}
	if c.SafeExecutionBlockHash != nil && fcr != nil {
		want := fmt.Sprintf("%#x", common.FromHex(*c.SafeExecutionBlockHash))
		got := fmt.Sprintf("%#x", bb.service.SafeBlockHash())
		require.Equal(t, want, got, "safe_execution_block_hash mismatch")
	}
}

func checkPTCVotes(t testing.TB, name string, want *PTCVotes, attesters, values bitfield.Bitvector512) {
	for i, v := range want.Votes {
		voted := attesters.BitAt(uint64(i))
		if v == nil {
			require.Equal(t, false, voted, fmt.Sprintf("%s: unexpected vote at index %d", name, i))
			continue
		}
		require.Equal(t, true, voted, fmt.Sprintf("%s: expected vote at index %d", name, i))
		require.Equal(t, *v, values.BitAt(uint64(i)), fmt.Sprintf("%s: vote value mismatch at index %d", name, i))
	}
}
