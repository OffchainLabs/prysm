package lookup

import (
	"bytes"
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/db"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stategen"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/math"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/pkg/errors"
)

type FetchStateError struct {
	message string
	cause   error
}

func NewFetchStateError(cause error) *FetchStateError {
	return &FetchStateError{
		message: "could not fetch state",
		cause:   cause,
	}
}

func (e *FetchStateError) Error() string {
	if e.cause != nil {
		return e.message + ": " + e.cause.Error()
	}
	return e.message
}

func (e *FetchStateError) Unwrap() error { return e.cause }

// StateIdParseError represents an error scenario where a state ID could not be parsed.
type StateIdParseError struct {
	message string
}

// NewStateIdParseError creates a new error instance.
func NewStateIdParseError(reason error) StateIdParseError {
	return StateIdParseError{
		message: errors.Wrapf(reason, "could not parse state ID").Error(),
	}
}

// Error returns the underlying error message.
func (e *StateIdParseError) Error() string {
	return e.message
}

// StateNotFoundError represents an error scenario where a state could not be found.
type StateNotFoundError struct {
	message string
}

// NewStateNotFoundError creates a new error instance.
func NewStateNotFoundError(stateRootsSize int, stateRoot []byte) StateNotFoundError {
	return StateNotFoundError{
		message: fmt.Sprintf("state not found in the last %d state roots, looking for state root: %#x", stateRootsSize, stateRoot),
	}
}

// newStateNotFoundErrorf creates a new error instance with a formatted message.
func newStateNotFoundErrorf(format string, args ...any) *StateNotFoundError {
	return &StateNotFoundError{message: fmt.Sprintf(format, args...)}
}

// Error returns the underlying error message.
func (e *StateNotFoundError) Error() string {
	return e.message
}

// StateRootNotFoundError represents an error scenario where a state root could not be found.
type StateRootNotFoundError struct {
	message string
}

// NewStateRootNotFoundError creates a new error instance.
func NewStateRootNotFoundError(stateRootsSize int) StateRootNotFoundError {
	return StateRootNotFoundError{
		message: fmt.Sprintf("state root not found in the last %d state roots", stateRootsSize),
	}
}

// Error returns the underlying error message.
func (e *StateRootNotFoundError) Error() string {
	return e.message
}

// Stater is responsible for retrieving states.
type Stater interface {
	State(ctx context.Context, id []byte) (state.BeaconState, error)
	StateRoot(ctx context.Context, id []byte) ([]byte, error)
	StateBySlot(ctx context.Context, slot primitives.Slot) (state.BeaconState, error)
	StateByEpoch(ctx context.Context, epoch primitives.Epoch) (state.BeaconState, error)
}

// BeaconDbStater is an implementation of Stater. It retrieves states from the beacon chain database.
type BeaconDbStater struct {
	BeaconDB           db.ReadOnlyDatabase
	ChainInfoFetcher   blockchain.ChainInfoFetcher
	GenesisTimeFetcher blockchain.TimeFetcher
	StateGenService    stategen.StateManager
	ReplayerBuilder    stategen.ReplayerBuilder
}

// State returns the BeaconState for a given identifier. The identifier can be one of:
//   - "head" (canonical head in node's view)
//   - "genesis"
//   - "finalized"
//   - "justified"
//   - <slot>
//   - <hex encoded state root with '0x' prefix>
//   - <state root>
func (p *BeaconDbStater) State(ctx context.Context, stateId []byte) (state.BeaconState, error) {
	var (
		s   state.BeaconState
		err error
	)

	stateIdString := strings.ToLower(string(stateId))
	switch stateIdString {
	case "head":
		s, err = p.ChainInfoFetcher.HeadState(ctx)
		if err != nil {
			return nil, errors.Wrap(err, "could not get head state")
		}
	case "genesis":
		s, err = p.StateBySlot(ctx, params.BeaconConfig().GenesisSlot)
		if err != nil {
			return nil, errors.Wrap(err, "could not get genesis state")
		}
	case "finalized":
		checkpoint := p.ChainInfoFetcher.FinalizedCheckpt()
		targetSlot, err := slots.EpochStart(checkpoint.Epoch)
		if err != nil {
			return nil, errors.Wrap(err, "could not get start slot")
		}
		// We use the stategen replayer to fetch the finalized state and then
		// replay it to the start slot of our checkpoint's epoch. The replayer
		// only ever accesses our canonical history, so the state retrieved will
		// always be the finalized state at that epoch.
		s, err = p.ReplayerBuilder.ReplayerForSlot(targetSlot).ReplayToSlot(ctx, targetSlot)
		if err != nil {
			return nil, errors.Wrap(err, "could not get finalized state")
		}
	case "justified":
		checkpoint := p.ChainInfoFetcher.CurrentJustifiedCheckpt()
		targetSlot, err := slots.EpochStart(checkpoint.Epoch)
		if err != nil {
			return nil, errors.Wrap(err, "could not get start slot")
		}
		// We use the stategen replayer to fetch the justified state and then
		// replay it to the start slot of our checkpoint's epoch. The replayer
		// only ever accesses our canonical history, so the state retrieved will
		// always be the justified state at that epoch.
		s, err = p.ReplayerBuilder.ReplayerForSlot(targetSlot).ReplayToSlot(ctx, targetSlot)
		if err != nil {
			return nil, errors.Wrap(err, "could not get justified state")
		}
	default:
		if bytesutil.IsHex(stateId) {
			decoded, parseErr := hexutil.Decode(string(stateId))
			if parseErr != nil {
				e := NewStateIdParseError(parseErr)
				return nil, &e
			}
			s, err = p.stateByRoot(ctx, decoded)
		} else if len(stateId) == 32 {
			s, err = p.stateByRoot(ctx, stateId)
		} else {
			slotNumber, parseErr := strconv.ParseUint(stateIdString, 10, 64)
			if parseErr != nil {
				// ID format does not match any valid options.
				e := NewStateIdParseError(parseErr)
				return nil, &e
			}
			s, err = p.StateBySlot(ctx, primitives.Slot(slotNumber))
		}
	}

	return s, err
}

// StateRoot returns a beacon state root for a given identifier. The identifier can be one of:
//   - "head" (canonical head in node's view)
//   - "genesis"
//   - "finalized"
//   - "justified"
//   - <slot>
//   - <hex encoded state root with '0x' prefix>
func (p *BeaconDbStater) StateRoot(ctx context.Context, stateId []byte) (root []byte, err error) {
	stateIdString := strings.ToLower(string(stateId))
	switch stateIdString {
	case "head":
		root, err = p.headStateRoot(ctx)
	case "genesis":
		root, err = p.genesisStateRoot(ctx)
	case "finalized":
		root, err = p.finalizedStateRoot(ctx)
	case "justified":
		root, err = p.justifiedStateRoot(ctx)
	default:
		if bytesutil.IsHex(stateId) {
			var decoded []byte
			decoded, err = hexutil.Decode(string(stateId))
			if err != nil {
				e := NewStateIdParseError(err)
				return nil, &e
			}
			root, err = p.stateRootByRoot(ctx, decoded)
		} else if len(stateId) == 32 {
			root, err = p.stateRootByRoot(ctx, stateId)
		} else {
			slotNumber, parseErr := strconv.ParseUint(stateIdString, 10, 64)
			if parseErr != nil {
				e := NewStateIdParseError(parseErr)
				// ID format does not match any valid options.
				return nil, &e
			}
			root, err = p.stateRootBySlot(ctx, primitives.Slot(slotNumber))
		}
	}

	return root, err
}

func (p *BeaconDbStater) stateByRoot(ctx context.Context, stateRoot []byte) (state.BeaconState, error) {
	headState, err := p.ChainInfoFetcher.HeadStateReadOnly(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "could not get head state")
	}

	stateRoots := headState.StateRoots()
	blkRoots := headState.BlockRoots()
	n := len(stateRoots)
	s, err := math.Int(uint64(headState.Slot()))
	if err != nil {
		return nil, errors.Wrap(err, "could not convert slot to int")
	}
	startIdx := s % n
	isPostGloas := slots.ToEpoch(p.ChainInfoFetcher.CurrentSlot()) >= params.BeaconConfig().GloasForkEpoch

	// iterate from the head state backwards, wrapping the list.
	for i := range n {
		idx := (startIdx - i + n) % n

		if bytes.Equal(stateRoots[idx], stateRoot) {
			blockRoot := blkRoots[idx]
			st, err := p.StateGenService.StateByRoot(ctx, bytesutil.ToBytes32(blockRoot))
			if err != nil {
				return nil, err
			}
			// The entry was written i slots before the head slot, or n slots before it for i == 0.
			back := primitives.Slot(i)
			if i == 0 {
				back = primitives.Slot(n)
			}
			// A root recorded at an empty slot is the root of the state advanced through that slot.
			if headState.Slot() >= back {
				if entrySlot := headState.Slot() - back; st.Slot() < entrySlot {
					return p.StateBySlot(ctx, entrySlot)
				}
			}
			return st, nil
		}

		// this is to support fetching states by pre-payload state roots after gloas
		if isPostGloas {
			r := bytesutil.ToBytes32(blkRoots[idx])
			if r == params.BeaconConfig().ZeroHash {
				continue
			}
			b, err := p.BeaconDB.Block(ctx, r)
			if err != nil || b == nil || b.IsNil() {
				continue
			}
			if b.Block().StateRoot() == bytesutil.ToBytes32(stateRoot) {
				return p.StateGenService.StateByRoot(ctx, r)
			}
		}
	}

	stateNotFoundErr := NewStateNotFoundError(len(headState.StateRoots()), stateRoot)
	return nil, &stateNotFoundErr
}

// StateBySlot returns the post-state for the requested slot. To generate the state, it uses the
// most recent canonical state prior to the target slot, and all canonical blocks
// between the found state's slot and the target slot.
// process_blocks is applied for all canonical blocks, and process_slots is called for any skipped
// slots, or slots following the most recent canonical block up to and including the target slot.
func (p *BeaconDbStater) StateBySlot(ctx context.Context, target primitives.Slot) (state.BeaconState, error) {
	ctx, span := trace.StartSpan(ctx, "statefetcher.StateBySlot")
	defer span.End()

	if currentSlot := p.GenesisTimeFetcher.CurrentSlot(); target > currentSlot {
		return nil, newStateNotFoundErrorf("requested slot is in the future (requested %d, current %d)", target, currentSlot)
	}

	if p.BeaconDB != nil {
		earliestSlot, err := p.BeaconDB.EarliestSlot(ctx)
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			return nil, errors.Wrap(err, "could not determine state availability")
		}
		if err == nil && target > 0 && target < earliestSlot {
			return nil, newStateNotFoundErrorf("requested slot %d is unavailable; earliest available slot is %d", target, earliestSlot)
		}

		backfillStatus, err := p.BeaconDB.BackfillStatus(ctx)
		if err != nil && !errors.Is(err, db.ErrNotFound) {
			return nil, errors.Wrap(err, "could not determine state availability")
		}
		if err == nil && backfillStatus != nil {
			if target > 0 && target < primitives.Slot(backfillStatus.LowSlot) {
				return nil, newStateNotFoundErrorf("requested slot %d is unavailable; backfill starts at slot %d", target, backfillStatus.LowSlot)
			}
		}
	}

	start := time.Now()
	// An archive node holds a state at every state-diff tree boundary. Serve those directly: addressing the
	// tree by slot also reaches boundaries whose slot had no block, which no root can identify.
	if st, ok := p.stateFromDiffTree(ctx, target); ok {
		stateBySlotMilliseconds.WithLabelValues(pathDiffTree).Observe(time.Since(start).Seconds() * 1000)
		return st, nil
	}

	start = time.Now()
	st, err := p.ReplayerBuilder.ReplayerForSlot(target).ReplayBlocks(ctx)
	if err != nil {
		if errors.Is(err, stategen.ErrNoDataForSlot) {
			return nil, newStateNotFoundErrorf("requested slot %d is unavailable; historical data not available", target)
		}
		msg := fmt.Sprintf("error while replaying history to slot=%d", target)
		return nil, errors.Wrap(err, msg)
	}
	stateBySlotMilliseconds.WithLabelValues(pathReplay).Observe(time.Since(start).Seconds() * 1000)
	return st, nil
}

// stateFromDiffTree returns the state at the given slot if it is a state-diff tree boundary that has been
// written. A miss is not an error: the caller falls back to replaying.
func (p *BeaconDbStater) stateFromDiffTree(ctx context.Context, target primitives.Slot) (state.BeaconState, bool) {
	if p.BeaconDB == nil || !features.Get().EnableStateDiff {
		return nil, false
	}
	_, lvl, err := p.BeaconDB.SlotInDiffTree(target)
	if err != nil {
		if errors.Is(err, db.ErrSlotBeforeOffset) {
			stateFromDiffTreeMiss.WithLabelValues(missSlotBeforeOffset).Inc()
		} else {
			stateFromDiffTreeMiss.WithLabelValues(missError).Inc()
		}
		return nil, false
	}
	if lvl < 0 {
		stateFromDiffTreeMiss.WithLabelValues(missNotBoundary).Inc()
		return nil, false
	}
	st, err := p.BeaconDB.StateBySlotFromDiffTree(ctx, target)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			stateFromDiffTreeMiss.WithLabelValues(missNotFound).Inc()
			return nil, false
		}
		stateFromDiffTreeMiss.WithLabelValues(missError).Inc()
		return nil, false
	}
	if st == nil || st.IsNil() {
		stateFromDiffTreeMiss.WithLabelValues(missNilState).Inc()
		return nil, false
	}
	return st, true
}

// StateByEpoch returns the state for the start of the requested epoch.
// For current or next epoch, it uses the head state and next slot cache for efficiency.
// For past epochs, it replays blocks from the most recent canonical state.
func (p *BeaconDbStater) StateByEpoch(ctx context.Context, epoch primitives.Epoch) (state.BeaconState, error) {
	ctx, span := trace.StartSpan(ctx, "statefetcher.StateByEpoch")
	defer span.End()

	targetSlot, err := slots.EpochStart(epoch)
	if err != nil {
		return nil, errors.Wrap(err, "could not get epoch start slot")
	}

	currentSlot := p.GenesisTimeFetcher.CurrentSlot()
	currentEpoch := slots.ToEpoch(currentSlot)

	// For past epochs, use the replay mechanism
	if epoch < currentEpoch {
		return p.StateBySlot(ctx, targetSlot)
	}

	// For current or next epoch, use head state + next slot cache (much faster)
	headState, err := p.ChainInfoFetcher.HeadState(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "could not get head state")
	}

	// If head state is already at or past the target slot, return it
	if headState.Slot() >= targetSlot {
		return headState, nil
	}

	// Process slots using the next slot cache
	headRoot := p.ChainInfoFetcher.CachedHeadRoot()
	st, err := transition.ProcessSlotsUsingNextSlotCache(ctx, headState, headRoot[:], targetSlot)
	if err != nil {
		return nil, errors.Wrapf(err, "could not process slots up to %d", targetSlot)
	}
	return st, nil
}

func (p *BeaconDbStater) headStateRoot(ctx context.Context) ([]byte, error) {
	b, err := p.ChainInfoFetcher.HeadBlock(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "could not get head block")
	}
	if err = blocks.BeaconBlockIsNil(b); err != nil {
		return nil, newStateNotFoundErrorf("head block is unavailable: %s", err.Error())
	}
	stateRoot := b.Block().StateRoot()
	return stateRoot[:], nil
}

func (p *BeaconDbStater) genesisStateRoot(ctx context.Context) ([]byte, error) {
	b, err := p.BeaconDB.GenesisBlock(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "could not get genesis block")
	}
	if err := blocks.BeaconBlockIsNil(b); err != nil {
		return nil, newStateNotFoundErrorf("genesis block is unavailable: %s", err.Error())
	}
	stateRoot := b.Block().StateRoot()
	return stateRoot[:], nil
}

func (p *BeaconDbStater) finalizedStateRoot(ctx context.Context) ([]byte, error) {
	cp, err := p.BeaconDB.FinalizedCheckpoint(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "could not get finalized checkpoint")
	}
	b, err := p.BeaconDB.Block(ctx, bytesutil.ToBytes32(cp.Root))
	if err != nil {
		return nil, errors.Wrap(err, "could not get finalized block")
	}
	if err := blocks.BeaconBlockIsNil(b); err != nil {
		return nil, newStateNotFoundErrorf("finalized block %#x is unavailable: %s", cp.Root, err.Error())
	}
	return p.checkpointStateRoot(ctx, b, cp.Epoch)
}

func (p *BeaconDbStater) justifiedStateRoot(ctx context.Context) ([]byte, error) {
	cp, err := p.BeaconDB.JustifiedCheckpoint(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "could not get justified checkpoint")
	}
	b, err := p.BeaconDB.Block(ctx, bytesutil.ToBytes32(cp.Root))
	if err != nil {
		return nil, errors.Wrap(err, "could not get justified block")
	}
	if err := blocks.BeaconBlockIsNil(b); err != nil {
		return nil, newStateNotFoundErrorf("justified block %#x is unavailable: %s", cp.Root, err.Error())
	}
	return p.checkpointStateRoot(ctx, b, cp.Epoch)
}

// checkpointStateRoot returns the root of the state at the start slot of the checkpoint epoch, the state that State serves for "finalized" and "justified".
func (p *BeaconDbStater) checkpointStateRoot(ctx context.Context, b interfaces.ReadOnlySignedBeaconBlock, epoch primitives.Epoch) ([]byte, error) {
	targetSlot, err := slots.EpochStart(epoch)
	if err != nil {
		return nil, errors.Wrap(err, "could not get start slot")
	}
	if b.Block().Slot() == targetSlot {
		stateRoot := b.Block().StateRoot()
		return stateRoot[:], nil
	}
	// The start slot is empty, so the state differs from the post-state of the checkpoint block.
	st, err := p.ReplayerBuilder.ReplayerForSlot(targetSlot).ReplayToSlot(ctx, targetSlot)
	if err != nil {
		return nil, errors.Wrap(err, "could not replay to the checkpoint epoch start")
	}
	stateRoot, err := st.HashTreeRoot(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "could not compute state root")
	}
	return stateRoot[:], nil
}

func (p *BeaconDbStater) stateRootByRoot(ctx context.Context, stateRoot []byte) ([]byte, error) {
	var r [32]byte
	copy(r[:], stateRoot)
	headState, err := p.ChainInfoFetcher.HeadStateReadOnly(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "could not get head state")
	}
	for _, root := range headState.StateRoots() {
		if bytes.Equal(root, r[:]) {
			return r[:], nil
		}
	}

	rootNotFoundErr := NewStateRootNotFoundError(len(headState.StateRoots()))
	return nil, &rootNotFoundErr
}

func (p *BeaconDbStater) stateRootBySlot(ctx context.Context, slot primitives.Slot) ([]byte, error) {
	currentSlot := p.GenesisTimeFetcher.CurrentSlot()
	if slot > currentSlot {
		return nil, newStateNotFoundErrorf("slot cannot be in the future (requested %d, current %d)", slot, currentSlot)
	}
	_, roots, err := p.BeaconDB.BlockRootsBySlot(ctx, slot)
	if err != nil {
		return nil, errors.Wrap(err, "could not get block roots")
	}
	for _, root := range roots {
		canonical, err := p.ChainInfoFetcher.IsCanonical(ctx, root)
		if err != nil {
			return nil, errors.Wrap(err, "could not determine if block root is canonical")
		}
		if !canonical {
			continue
		}
		b, err := p.BeaconDB.Block(ctx, root)
		if err != nil {
			return nil, errors.Wrap(err, "could not get block")
		}
		if err := blocks.BeaconBlockIsNil(b); err != nil {
			return nil, newStateNotFoundErrorf("canonical block %#x at slot %d is unavailable: %s", root, slot, err.Error())
		}
		stateRoot := b.Block().StateRoot()
		return stateRoot[:], nil
	}
	// No canonical block at this slot: State serves the state advanced through the empty slot.
	st, err := p.StateBySlot(ctx, slot)
	if err != nil {
		return nil, err
	}
	stateRoot, err := st.HashTreeRoot(ctx)
	if err != nil {
		return nil, errors.Wrap(err, "could not compute state root")
	}
	return stateRoot[:], nil
}
