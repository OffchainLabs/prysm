// Package transition implements the whole state transition
// function which consists of per slot, per-epoch transitions.
// It also bootstraps the genesis beacon state for slot 0.
package transition

import (
	"bytes"
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/altair"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/capella"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/deneb"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/electra"
	e "github.com/OffchainLabs/prysm/v7/beacon-chain/core/epoch"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/epoch/precompute"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/execution"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/fulu"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/heze"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/time"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing"
	prysmTrace "github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"go.opentelemetry.io/otel/trace"
)

type customProcessingFn func(context.Context, state.BeaconState) error

// ExecuteStateTransition defines the procedure for a state transition function.
//
// Note: This method differs from the spec pseudocode as it uses a batch signature verification.
// See: ExecuteStateTransitionNoVerifyAnySig
//
// Spec pseudocode definition:
//
//	def state_transition(state: BeaconState, signed_block: ReadOnlySignedBeaconBlock, validate_result: bool=True) -> None:
//	  block = signed_block.message
//	  # Process slots (including those with no blocks) since block
//	  process_slots(state, block.slot)
//	  # Verify signature
//	  if validate_result:
//	      assert verify_block_signature(state, signed_block)
//	  # Process block
//	  process_block(state, block)
//	  # Verify state root
//	  if validate_result:
//	      assert block.state_root == hash_tree_root(state)
func ExecuteStateTransition(
	ctx context.Context,
	state state.BeaconState,
	signed interfaces.ReadOnlySignedBeaconBlock,
) (state.BeaconState, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if err := blocks.BeaconBlockIsNil(signed); err != nil {
		return nil, err
	}

	ctx, span := prysmTrace.StartSpan(ctx, "core.state.ExecuteStateTransition")
	defer span.End()
	var err error

	set, postState, err := ExecuteStateTransitionNoVerifyAnySig(ctx, state, signed)
	if err != nil {
		return nil, errors.Wrap(err, "could not execute state transition")
	}
	// Izar block processing leaves nothing for a BLS batch, and an empty batch verifies as false.
	if signed.Block().Version() >= version.Izar {
		return postState, nil
	}

	var valid bool
	if features.Get().EnableVerboseSigVerification {
		valid, err = set.VerifyVerbosely()
	} else {
		valid, err = set.Verify()
	}
	if err != nil {
		return nil, errors.Wrap(err, "could not batch verify signature")
	}
	if !valid {
		return nil, errors.New("signature in block failed to verify")
	}

	return postState, nil
}

// ProcessSlot happens every slot and focuses on the slot counter and block roots record updates.
// It happens regardless if there's an incoming block or not.
// Spec pseudocode definition:
//
//	def process_slot(state: BeaconState) -> None:
//	  # Cache state root
//	  previous_state_root = hash_tree_root(state)
//	  state.state_roots[state.slot % SLOTS_PER_HISTORICAL_ROOT] = previous_state_root
//	  # Cache latest block header state root
//	  if state.latest_block_header.state_root == Bytes32():
//	      state.latest_block_header.state_root = previous_state_root
//	  # Cache block root
//	  previous_block_root = hash_tree_root(state.latest_block_header)
//	  state.block_roots[state.slot % SLOTS_PER_HISTORICAL_ROOT] = previous_block_root
func ProcessSlot(ctx context.Context, state state.BeaconState) (state.BeaconState, error) {
	ctx, span := prysmTrace.StartSpan(ctx, "core.state.ProcessSlot")
	defer span.End()
	span.SetAttributes(prysmTrace.Int64Attribute("slot", int64(state.Slot()))) // lint:ignore uintcast -- This is OK for tracing.

	prevStateRoot, err := state.HashTreeRoot(ctx)
	if err != nil {
		return nil, err
	}
	if err := state.UpdateStateRootAtIndex(
		uint64(state.Slot()%params.BeaconConfig().SlotsPerHistoricalRoot),
		prevStateRoot,
	); err != nil {
		return nil, err
	}

	zeroHash := params.BeaconConfig().ZeroHash
	// Cache latest block header state root.
	header := state.LatestBlockHeader()
	if header.StateRoot == nil || bytes.Equal(header.StateRoot, zeroHash[:]) {
		header.StateRoot = prevStateRoot[:]
		if err := state.SetLatestBlockHeader(header); err != nil {
			return nil, err
		}
	}
	prevBlockRoot, err := state.LatestBlockHeader().HashTreeRoot()
	if err != nil {
		tracing.AnnotateError(span, err)
		return nil, errors.Wrap(err, "could not determine prev block root")
	}
	// Cache the block root.
	if err := state.UpdateBlockRootAtIndex(
		uint64(state.Slot()%params.BeaconConfig().SlotsPerHistoricalRoot),
		prevBlockRoot,
	); err != nil {
		return nil, err
	}

	// <spec fn="process_slot" fork="gloas" lines="11-13" hash="2b894194">
	// state.block_roots[slot_index] = previous_block_root
	// # [New in Gloas:EIP7732]
	// # Unset the next payload availability
	// </spec>
	if state.Version() >= version.Gloas {
		index := uint64((state.Slot() + 1) % params.BeaconConfig().SlotsPerHistoricalRoot)
		if err := state.UpdateExecutionPayloadAvailabilityAtIndex(index, 0x0); err != nil {
			return nil, err
		}
	}

	return state, nil
}

// ProcessSlotsIfNeeded advances st to slot with at most one Copy; NextSlotState returns its own.
func ProcessSlotsIfNeeded(ctx context.Context, st state.ReadOnlyBeaconState, parentRoot []byte, slot primitives.Slot) (state.ReadOnlyBeaconState, error) {
	if slot <= st.Slot() {
		return st, nil
	}
	if cached := NextSlotStateReadOnly(parentRoot, slot); cached != nil {
		if cached.Slot() >= slot {
			return cached, nil
		}
		return ProcessSlots(ctx, cached.Copy(), slot)
	}
	return ProcessSlots(ctx, st.Copy(), slot)
}

// ProcessSlotsUsingNextSlotCache processes slots by using next slot cache for higher efficiency.
func ProcessSlotsUsingNextSlotCache(
	ctx context.Context,
	parentState state.BeaconState,
	parentRoot []byte,
	slot primitives.Slot) (state.BeaconState, error) {
	ctx, span := prysmTrace.StartSpan(ctx, "core.state.ProcessSlotsUsingNextSlotCache")
	defer span.End()

	nextSlotState := NextSlotState(parentRoot, slot)
	if nextSlotState != nil {
		parentState = nextSlotState
	}
	if parentState.Slot() == slot {
		return parentState, nil
	}

	var err error
	parentState, err = ProcessSlots(ctx, parentState, slot)
	if err != nil {
		return nil, errors.Wrap(err, "could not process slots")
	}
	return parentState, nil
}

// ProcessSlotsIfPossible executes ProcessSlots on the input state when target slot is above the state's slot.
// Otherwise, it returns the input state unchanged.
func ProcessSlotsIfPossible(ctx context.Context, state state.BeaconState, targetSlot primitives.Slot) (state.BeaconState, error) {
	if targetSlot > state.Slot() {
		return ProcessSlots(ctx, state, targetSlot)
	}
	return state, nil
}

// ProcessSlots includes core slot processing as well as a cache
func ProcessSlots(ctx context.Context, state state.BeaconState, slot primitives.Slot) (state.BeaconState, error) {
	ctx, span := prysmTrace.StartSpan(ctx, "core.state.ProcessSlots")
	defer span.End()
	if state == nil || state.IsNil() {
		return nil, errors.New("nil state")
	}
	span.SetAttributes(prysmTrace.Int64Attribute("slots", int64(slot)-int64(state.Slot()))) // lint:ignore uintcast -- This is OK for tracing.

	// The block must have a higher slot than parent state.
	if state.Slot() >= slot {
		err := fmt.Errorf("expected state.slot %d < slot %d", state.Slot(), slot)
		tracing.AnnotateError(span, err)
		return nil, err
	}

	highestSlot := state.Slot()
	key, err := cacheKey(ctx, state)
	if err != nil {
		return nil, err
	}

	// Restart from cached value, if one exists.
	cachedState, err := SkipSlotCache.Get(ctx, key)
	if err != nil {
		return nil, err
	}

	if cachedState != nil && !cachedState.IsNil() && cachedState.Slot() < slot {
		highestSlot = cachedState.Slot()
		state = cachedState
	}
	if err := SkipSlotCache.MarkInProgress(key); errors.Is(err, cache.ErrAlreadyInProgress) {
		cachedState, err = SkipSlotCache.Get(ctx, key)
		if err != nil {
			return nil, err
		}
		if cachedState != nil && !cachedState.IsNil() && cachedState.Slot() < slot {
			highestSlot = cachedState.Slot()
			state = cachedState
		}
	} else if err != nil {
		return nil, err
	}
	defer func() {
		SkipSlotCache.MarkNotInProgress(key)
	}()
	state, err = ProcessSlotsCore(ctx, span, state, slot, cacheBestBeaconStateOnErrFn(highestSlot, key))
	if err != nil {
		return nil, err
	}
	if highestSlot < state.Slot() {
		SkipSlotCache.Put(ctx, key, state)
	}

	return state, nil
}

func cacheBestBeaconStateOnErrFn(highestSlot primitives.Slot, key [32]byte) customProcessingFn {
	return func(ctx context.Context, state state.BeaconState) error {
		if ctx.Err() != nil {
			// Cache last best value.
			if highestSlot < state.Slot() {
				SkipSlotCache.Put(ctx, key, state)
			}
			return ctx.Err()
		}
		return nil
	}
}

// ProcessSlotsCore process through skip slots and apply epoch transition when it's needed
//
// Spec pseudocode definition:
//
//	def process_slots(state: BeaconState, slot: Slot) -> None:
//	  assert state.slot < slot
//	  while state.slot < slot:
//	      process_slot(state)
//	      # Process epoch on the start slot of the next epoch
//	      if (state.slot + 1) % SLOTS_PER_EPOCH == 0:
//	          process_epoch(state)
//	      state.slot = Slot(state.slot + 1)
func ProcessSlotsCore(ctx context.Context, span trace.Span, state state.BeaconState, slot primitives.Slot, fn customProcessingFn) (state.BeaconState, error) {
	var err error
	for state.Slot() < slot {
		if fn != nil {
			if err = fn(ctx, state); err != nil {
				tracing.AnnotateError(span, err)
				return nil, err
			}
		}
		state, err = ProcessSlot(ctx, state)
		if err != nil {
			tracing.AnnotateError(span, err)
			return nil, errors.Wrap(err, "could not process slot")
		}

		state, err = ProcessEpoch(ctx, state)
		if err != nil {
			tracing.AnnotateError(span, err)
			return nil, err
		}

		if err := state.SetSlot(state.Slot() + 1); err != nil {
			tracing.AnnotateError(span, err)
			return nil, errors.Wrap(err, "failed to increment state slot")
		}

		state, err = UpgradeState(ctx, state)
		if err != nil {
			tracing.AnnotateError(span, err)
			return nil, errors.Wrap(err, "failed to upgrade state")
		}

		logBlobLimitIncrease(state.Slot())
	}
	return state, nil
}

// ProcessEpoch is a wrapper on fork specific epoch processing
func ProcessEpoch(ctx context.Context, state state.BeaconState) (state.BeaconState, error) {
	ctx, span := prysmTrace.StartSpan(ctx, "core.state.ProcessEpoch")
	defer span.End()

	var err error
	if time.CanProcessEpoch(state) {
		if state.Version() >= version.Gloas {
			if err = processEpochGloas(ctx, state); err != nil {
				return nil, errors.Wrap(err, fmt.Sprintf("could not process %s epoch", version.String(state.Version())))
			}
		} else if state.Version() >= version.Fulu {
			if err = fulu.ProcessEpoch(ctx, state); err != nil {
				return nil, errors.Wrap(err, fmt.Sprintf("could not process %s epoch", version.String(state.Version())))
			}
		} else if state.Version() >= version.Electra {
			if err = electra.ProcessEpoch(ctx, state); err != nil {
				return nil, errors.Wrap(err, fmt.Sprintf("could not process %s epoch", version.String(state.Version())))
			}
		} else if state.Version() >= version.Altair {
			if err = altair.ProcessEpoch(ctx, state); err != nil {
				return nil, errors.Wrap(err, fmt.Sprintf("could not process %s epoch", version.String(state.Version())))
			}
		} else {
			state, err = ProcessEpochPrecompute(ctx, state)
			if err != nil {
				return nil, errors.Wrap(err, "could not process epoch with optimizations")
			}
		}
	}
	return state, err
}

// UpgradeState upgrades the state to the next version if possible.
func UpgradeState(ctx context.Context, state state.BeaconState) (state.BeaconState, error) {
	ctx, span := prysmTrace.StartSpan(ctx, "core.state.UpgradeState")
	defer span.End()

	var err error

	slot := state.Slot()
	cfg := params.BeaconConfig()
	upgraded := false

	if time.CanUpgradeTo(slot, cfg.AltairForkEpoch) {
		state, err = altair.UpgradeToAltair(ctx, state)
		if err != nil {
			tracing.AnnotateError(span, err)
			return nil, fmt.Errorf("upgrade state to Altair: %w", err)
		}
		upgraded = true
	}

	if time.CanUpgradeTo(slot, cfg.BellatrixForkEpoch) {
		state, err = execution.UpgradeToBellatrix(state)
		if err != nil {
			tracing.AnnotateError(span, err)
			return nil, fmt.Errorf("upgrade state to Bellatrix: %w", err)
		}
		upgraded = true
	}

	if time.CanUpgradeTo(slot, cfg.CapellaForkEpoch) {
		state, err = capella.UpgradeToCapella(state)
		if err != nil {
			tracing.AnnotateError(span, err)
			return nil, fmt.Errorf("upgrade state to Capella: %w", err)
		}
		upgraded = true
	}

	if time.CanUpgradeTo(slot, cfg.DenebForkEpoch) {
		state, err = deneb.UpgradeToDeneb(state)
		if err != nil {
			tracing.AnnotateError(span, err)
			return nil, fmt.Errorf("upgrade state to Deneb: %w", err)
		}
		upgraded = true
	}

	if time.CanUpgradeTo(slot, cfg.ElectraForkEpoch) {
		state, err = electra.UpgradeToElectra(ctx, state)
		if err != nil {
			tracing.AnnotateError(span, err)
			return nil, fmt.Errorf("upgrade state to Electra: %w", err)
		}
		upgraded = true
	}

	if time.CanUpgradeTo(slot, cfg.FuluForkEpoch) {
		state, err = fulu.UpgradeToFulu(ctx, state)
		if err != nil {
			tracing.AnnotateError(span, err)
			return nil, fmt.Errorf("upgrade state to Fulu: %w", err)
		}
		upgraded = true
	}

	if time.CanUpgradeTo(slot, cfg.GloasForkEpoch) {
		state, err = gloas.UpgradeToGloas(ctx, state)
		if err != nil {
			tracing.AnnotateError(span, err)
			return nil, fmt.Errorf("upgrade state to Gloas: %w", err)
		}
		upgraded = true
	}

	if time.CanUpgradeTo(slot, cfg.HezeForkEpoch) {
		state, err = heze.UpgradeToHeze(state)
		if err != nil {
			tracing.AnnotateError(span, err)
			return nil, fmt.Errorf("upgrade state to Heze: %w", err)
		}
		upgraded = true
	}

	if time.CanUpgradeTo(slot, cfg.IzarForkEpoch) {
		state, err = gloas.UpgradeToIzar(ctx, state)
		if err != nil {
			tracing.AnnotateError(span, err)
			return nil, fmt.Errorf("upgrade state to Izar: %w", err)
		}
		upgraded = true
	}

	if upgraded {
		log.WithField("version", version.String(state.Version())).Info("Upgraded state to")
	}

	return state, nil
}

// VerifyOperationLengths verifies that block operation lengths are valid.
func VerifyOperationLengths(_ context.Context, state state.BeaconState, b interfaces.ReadOnlyBeaconBlock) (state.BeaconState, error) {
	if b == nil || b.IsNil() {
		return nil, blocks.ErrNilBeaconBlock
	}
	body := b.Body()

	proposerSlashings := len(body.ProposerSlashings())
	if body.Version() >= version.Izar {
		slashings, err := body.ProposerSlashingsIzar()
		if err != nil {
			return nil, errors.Wrap(err, "could not get proposer slashings")
		}
		proposerSlashings = len(slashings)
	}
	if uint64(proposerSlashings) > params.BeaconConfig().MaxProposerSlashings {
		return nil, fmt.Errorf(
			"number of proposer slashings (%d) in block body exceeds allowed threshold of %d",
			proposerSlashings,
			params.BeaconConfig().MaxProposerSlashings,
		)
	}

	maxSlashings := params.BeaconConfig().MaxAttesterSlashings
	if body.Version() >= version.Electra {
		maxSlashings = params.BeaconConfig().MaxAttesterSlashingsElectra
	}
	if uint64(len(body.AttesterSlashings())) > maxSlashings {
		return nil, fmt.Errorf(
			"number of attester slashings (%d) in block body exceeds allowed threshold of %d",
			len(body.AttesterSlashings()),
			maxSlashings,
		)
	}

	maxAttestations := params.BeaconConfig().MaxAttestations
	if body.Version() >= version.Electra {
		maxAttestations = params.BeaconConfig().MaxAttestationsElectra
	}
	if body.Version() >= version.Izar {
		maxAttestations = params.BeaconConfig().MaxAttestationsIzar
	}
	if uint64(len(body.Attestations())) > maxAttestations {
		return nil, fmt.Errorf(
			"number of attestations (%d) in block body exceeds allowed threshold of %d",
			len(body.Attestations()),
			maxAttestations,
		)
	}
	if body.Version() >= version.Izar {
		if err := izar.VerifyAttestationSignatureCount(body.Attestations()); err != nil {
			return nil, err
		}
		// Spec: BeaconBlockBody, Izar carries none of the operations checked below.
		return state, nil
	}

	if uint64(len(body.VoluntaryExits())) > params.BeaconConfig().MaxVoluntaryExits {
		return nil, fmt.Errorf(
			"number of voluntary exits (%d) in block body exceeds allowed threshold of %d",
			len(body.VoluntaryExits()),
			params.BeaconConfig().MaxVoluntaryExits,
		)
	}

	if body.Version() >= version.Capella {
		changes, err := body.BLSToExecutionChanges()
		if err != nil {
			return nil, errors.Wrap(err, "could not get BLS to execution changes")
		}
		if uint64(len(changes)) > params.BeaconConfig().MaxBlsToExecutionChanges {
			return nil, fmt.Errorf(
				"number of BLS to execution changes (%d) in block body exceeds allowed threshold of %d",
				len(changes),
				params.BeaconConfig().MaxBlsToExecutionChanges,
			)
		}
	}

	if body.Version() >= version.Gloas {
		payloadAtts, err := body.PayloadAttestations()
		if err != nil {
			return nil, errors.Wrap(err, "could not get payload attestations")
		}
		if len(payloadAtts) > fieldparams.MaxPayloadAttestations {
			return nil, fmt.Errorf(
				"number of payload attestations (%d) in block body exceeds allowed threshold of %d",
				len(payloadAtts),
				fieldparams.MaxPayloadAttestations,
			)
		}
	}

	// Heze removes the deposits field from the block body and the eth1 data from the state (EIP-8015).
	if state.Version() >= version.Heze {
		return state, nil
	}

	eth1Data := state.Eth1Data()
	if eth1Data == nil {
		return nil, errors.New("nil eth1data in state")
	}

	if state.Version() < version.Electra {
		// Deneb specs
		//  # Verify that outstanding deposits are processed up to the maximum number of deposits
		//    assert len(body.deposits) == min(MAX_DEPOSITS, state.eth1_data.deposit_count - state.eth1_deposit_index)
		if state.Eth1DepositIndex() > eth1Data.DepositCount {
			return nil, fmt.Errorf("expected state.deposit_index %d <= eth1data.deposit_count %d", state.Eth1DepositIndex(), eth1Data.DepositCount)
		}
		maxDeposits := min(params.BeaconConfig().MaxDeposits, eth1Data.DepositCount-state.Eth1DepositIndex())
		// Verify outstanding deposits are processed up to max number of deposits
		if uint64(len(body.Deposits())) != maxDeposits {
			return nil, fmt.Errorf("incorrect outstanding deposits in block body, wanted: %d, got: %d",
				maxDeposits, len(body.Deposits()))
		}
	} else {
		// Electra
		if err := electra.VerifyBlockDepositLength(body, state); err != nil {
			return nil, errors.Wrap(err, "failed to verify block deposit length")
		}
	}

	return state, nil
}

// ProcessEpochPrecompute describes the per epoch operations that are performed on the beacon state.
// It's optimized by pre computing validator attested info and epoch total/attested balances upfront.
func ProcessEpochPrecompute(ctx context.Context, state state.BeaconState) (state.BeaconState, error) {
	ctx, span := prysmTrace.StartSpan(ctx, "core.state.ProcessEpochPrecompute")
	defer span.End()
	span.SetAttributes(prysmTrace.Int64Attribute("epoch", int64(time.CurrentEpoch(state)))) // lint:ignore uintcast -- This is OK for tracing.

	if state == nil || state.IsNil() {
		return nil, errors.New("nil state")
	}
	vp, bp, err := precompute.New(ctx, state)
	if err != nil {
		return nil, err
	}
	vp, bp, err = precompute.ProcessAttestations(ctx, state, vp, bp)
	if err != nil {
		return nil, err
	}

	state, err = precompute.ProcessJustificationAndFinalizationPreCompute(state, bp)
	if err != nil {
		return nil, errors.Wrap(err, "could not process justification")
	}

	state, err = precompute.ProcessRewardsAndPenaltiesPrecompute(state, bp, vp, precompute.AttestationsDelta, precompute.ProposersDelta)
	if err != nil {
		return nil, errors.Wrap(err, "could not process rewards and penalties")
	}

	state, err = e.ProcessRegistryUpdates(ctx, state)
	if err != nil {
		return nil, errors.Wrap(err, "could not process registry updates")
	}

	err = precompute.ProcessSlashingsPrecompute(state, bp)
	if err != nil {
		return nil, err
	}

	state, err = e.ProcessFinalUpdates(state)
	if err != nil {
		return nil, errors.Wrap(err, "could not process final updates")
	}
	return state, nil
}

func logBlobLimitIncrease(slot primitives.Slot) {
	if !slots.IsEpochStart(slot) {
		return
	}

	epoch := slots.ToEpoch(slot)
	for _, entry := range params.BeaconConfig().BlobSchedule {
		if entry.Epoch == epoch {
			log.WithFields(logrus.Fields{
				"epoch":     epoch,
				"blobLimit": entry.MaxBlobsPerBlock,
			}).Info("Blob limit updated")
		}
	}
}
