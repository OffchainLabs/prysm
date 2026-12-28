// Package helpers contains helper functions outlined in the Ethereum Beacon Chain spec, such as
// computing committees, randao, rewards/penalties, and more.
package helpers

import (
	"context"
	"fmt"
	"slices"
	stdtime "time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/time"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/container/slice"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/math"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

var committeeCache = cache.NewCommitteesCache()

const committeeCacheWriteTimeout = 5 * stdtime.Second

type beaconCommitteeFunc = func(
	ctx context.Context,
	state state.ReadOnlyBeaconState,
	slot primitives.Slot,
	committeeIndex primitives.CommitteeIndex,
) ([]primitives.ValidatorIndex, error)

// SlotCommitteeCount returns the number of beacon committees of a slot. The
// active validator count is provided as an argument rather than an imported implementation
// from the spec definition. Having the active validator count as an argument allows for
// cheaper computation, instead of retrieving head state, one can retrieve the validator
// count.
//
// Spec pseudocode definition:
//
//	def get_committee_count_per_slot(state: BeaconState, epoch: Epoch) -> uint64:
//	 """
//	 Return the number of committees in each slot for the given ``epoch``.
//	 """
//	 return max(uint64(1), min(
//	     MAX_COMMITTEES_PER_SLOT,
//	     uint64(len(get_active_validator_indices(state, epoch))) // SLOTS_PER_EPOCH // TARGET_COMMITTEE_SIZE,
//	 ))
func SlotCommitteeCount(activeValidatorCount uint64) uint64 {
	return slotCommitteeCount(activeValidatorCount, params.BeaconConfig().MaxCommitteesPerSlot)
}

func slotCommitteeCount(activeValidatorCount, maxCommitteesPerSlot uint64) uint64 {
	var committeesPerSlot = activeValidatorCount / uint64(params.BeaconConfig().SlotsPerEpoch) / params.BeaconConfig().TargetCommitteeSize

	if committeesPerSlot > maxCommitteesPerSlot {
		return maxCommitteesPerSlot
	}
	if committeesPerSlot == 0 {
		return 1
	}

	return committeesPerSlot
}

// AttestationCommitteesFromState returns beacon state committees that reflect attestation's committee indices.
func AttestationCommitteesFromState(ctx context.Context, st state.ReadOnlyBeaconState, att ethpb.Att) ([][]primitives.ValidatorIndex, error) {
	return attestationCommittees(ctx, st, att, BeaconCommitteeFromState)
}

// AttestationCommitteesFromCache has the same functionality as AttestationCommitteesFromState, but only returns a value
// when all attestation committees are already cached.
func AttestationCommitteesFromCache(ctx context.Context, st state.ReadOnlyBeaconState, att ethpb.Att) (bool, [][]primitives.ValidatorIndex, error) {
	committees, err := attestationCommittees(ctx, st, att, BeaconCommitteeFromCache)
	if err != nil {
		return false, nil, err
	}
	if len(committees) == 0 {
		return false, nil, nil
	}
	for _, c := range committees {
		if len(c) == 0 {
			return false, nil, nil
		}
	}
	return true, committees, nil
}

// AttestationCommitteeAggregatesFromCache returns the cached aggregate public key of each attestation committee.
func AttestationCommitteeAggregatesFromCache(ctx context.Context, st state.ReadOnlyBeaconState, att ethpb.Att) ([]bls.PublicKey, error) {
	slot := att.GetData().Slot
	seed, err := Seed(st, slots.ToEpoch(slot), params.BeaconConfig().DomainBeaconAttester)
	if err != nil {
		return nil, fmt.Errorf("get seed: %w", err)
	}
	cacheKey, err := committeeCacheKey(st, slots.ToEpoch(slot), seed)
	if err != nil {
		return nil, fmt.Errorf("get committee cache key: %w", err)
	}

	committeeIndices := []primitives.CommitteeIndex{att.GetData().CommitteeIndex}
	if att.Version() >= version.Electra {
		committeeIndices = CommitteeIndices(att.CommitteeBitsVal())
	}

	cc := committeeCacheFrom(ctx)
	keys := make([]bls.PublicKey, len(committeeIndices))
	for i, ci := range committeeIndices {
		key, err := cc.CommitteeAggregatePubkey(slot, cacheKey, ci)
		if err != nil {
			return nil, fmt.Errorf("committee aggregate pubkey for committee %d: %w", ci, err)
		}
		if key == nil {
			// Cache miss, fallback to aggregating the attesting keys.
			return nil, nil
		}
		keys[i] = key
	}
	return keys, nil
}

func attestationCommittees(
	ctx context.Context,
	st state.ReadOnlyBeaconState,
	att ethpb.Att,
	committeeFunc beaconCommitteeFunc,
) ([][]primitives.ValidatorIndex, error) {
	var committees [][]primitives.ValidatorIndex
	if att.Version() >= version.Electra {
		committeeIndices := att.CommitteeBitsVal().BitIndices()
		committees = make([][]primitives.ValidatorIndex, len(committeeIndices))
		for i, ci := range committeeIndices {
			committee, err := committeeFunc(ctx, st, att.GetData().Slot, primitives.CommitteeIndex(ci))
			if err != nil {
				return nil, err
			}
			committees[i] = committee
		}
	} else {
		committee, err := committeeFunc(ctx, st, att.GetData().Slot, att.GetData().CommitteeIndex)
		if err != nil {
			return nil, err
		}
		committees = [][]primitives.ValidatorIndex{committee}
	}
	return committees, nil
}

// BeaconCommittees returns the list of all beacon committees for a given state at a given slot.
func BeaconCommittees(ctx context.Context, state state.ReadOnlyBeaconState, slot primitives.Slot) ([][]primitives.ValidatorIndex, error) {
	ctx, span := trace.StartSpan(ctx, "helpers.BeaconCommittees")
	defer span.End()

	epoch := slots.ToEpoch(slot)
	activeCount, err := ActiveValidatorCount(ctx, state, epoch)
	if err != nil {
		return nil, errors.Wrap(err, "could not compute active validator count")
	}
	committeesPerSlot := SlotCommitteeCount(activeCount)
	seed, err := Seed(state, epoch, params.BeaconConfig().DomainBeaconAttester)
	if err != nil {
		return nil, errors.Wrap(err, "could not get seed")
	}
	cacheKey, err := committeeCacheKey(state, epoch, seed)
	if err != nil {
		return nil, errors.Wrap(err, "could not get committee cache key")
	}

	cc := committeeCacheFrom(ctx)
	committees := make([][]primitives.ValidatorIndex, committeesPerSlot)
	var activeIndices []primitives.ValidatorIndex

	for idx := primitives.CommitteeIndex(0); idx < primitives.CommitteeIndex(len(committees)); idx++ {
		committee, err := cc.Committee(ctx, slot, cacheKey, idx)
		if err != nil {
			return nil, errors.Wrap(err, "could not interface with committee cache")
		}
		if committee != nil {
			committees[idx] = committee
			continue
		}

		if len(activeIndices) == 0 {
			activeIndices, err = ActiveValidatorIndices(ctx, state, epoch)
			if err != nil {
				return nil, errors.Wrap(err, "could not get active indices")
			}
		}
		committee, err = computeBeaconCommittee(activeIndices, seed, slot, idx)
		if err != nil {
			return nil, errors.Wrap(err, "could not compute beacon committee")
		}
		committees[idx] = committee
	}
	return committees, nil
}

// BeaconCommitteeFromState returns the crosslink committee of a given slot and committee index. This
// is a spec implementation where state is used as an argument. In case of state retrieval
// becomes expensive, consider using BeaconCommittee below.
//
// Spec pseudocode definition:
//
//	def get_beacon_committee(state: BeaconState, slot: Slot, index: CommitteeIndex) -> Sequence[ValidatorIndex]:
//	 """
//	 Return the beacon committee at ``slot`` for ``index``.
//	 """
//	 epoch = compute_epoch_at_slot(slot)
//	 committees_per_slot = get_committee_count_per_slot(state, epoch)
//	 return compute_committee(
//	     indices=get_active_validator_indices(state, epoch),
//	     seed=get_seed(state, epoch, DOMAIN_BEACON_ATTESTER),
//	     index=(slot % SLOTS_PER_EPOCH) * committees_per_slot + index,
//	     count=committees_per_slot * SLOTS_PER_EPOCH,
//	 )
func BeaconCommitteeFromState(ctx context.Context, state state.ReadOnlyBeaconState, slot primitives.Slot, committeeIndex primitives.CommitteeIndex) ([]primitives.ValidatorIndex, error) {
	epoch := slots.ToEpoch(slot)
	seed, err := Seed(state, epoch, params.BeaconConfig().DomainBeaconAttester)
	if err != nil {
		return nil, errors.Wrap(err, "could not get seed")
	}
	cacheKey, err := committeeCacheKey(state, epoch, seed)
	if err != nil {
		return nil, errors.Wrap(err, "could not get committee cache key")
	}

	committee, err := committeeCacheFrom(ctx).Committee(ctx, slot, cacheKey, committeeIndex)
	if err != nil {
		return nil, errors.Wrap(err, "could not interface with committee cache")
	}
	if committee != nil {
		return committee, nil
	}

	activeIndices, err := ActiveValidatorIndices(ctx, state, epoch)
	if err != nil {
		return nil, errors.Wrap(err, "could not get active indices")
	}

	return computeBeaconCommittee(activeIndices, seed, slot, committeeIndex)
}

// BeaconCommitteeFromCache has the same functionality as BeaconCommitteeFromState, but only returns a value
// when the committee is already cached.
func BeaconCommitteeFromCache(
	ctx context.Context,
	state state.ReadOnlyBeaconState,
	slot primitives.Slot,
	committeeIndex primitives.CommitteeIndex,
) ([]primitives.ValidatorIndex, error) {
	epoch := slots.ToEpoch(slot)
	seed, err := Seed(state, epoch, params.BeaconConfig().DomainBeaconAttester)
	if err != nil {
		return nil, errors.Wrap(err, "could not get seed")
	}
	cacheKey, err := committeeCacheKey(state, epoch, seed)
	if err != nil {
		return nil, errors.Wrap(err, "could not get committee cache key")
	}

	committee, err := committeeCacheFrom(ctx).Committee(ctx, slot, cacheKey, committeeIndex)
	if err != nil {
		return nil, errors.Wrap(err, "could not interface with committee cache")
	}
	return committee, nil
}

// BeaconCommittee returns the beacon committee of a given slot and committee index. The
// validator indices and seed are provided as an argument rather than an imported implementation
// from the spec definition. Having them as an argument allows for cheaper computation run time.
//
// Spec pseudocode definition:
//
//	def get_beacon_committee(state: BeaconState, slot: Slot, index: CommitteeIndex) -> Sequence[ValidatorIndex]:
//	 """
//	 Return the beacon committee at ``slot`` for ``index``.
//	 """
//	 epoch = compute_epoch_at_slot(slot)
//	 committees_per_slot = get_committee_count_per_slot(state, epoch)
//	 return compute_committee(
//	     indices=get_active_validator_indices(state, epoch),
//	     seed=get_seed(state, epoch, DOMAIN_BEACON_ATTESTER),
//	     index=(slot % SLOTS_PER_EPOCH) * committees_per_slot + index,
//	     count=committees_per_slot * SLOTS_PER_EPOCH,
//	 )
func BeaconCommittee(
	ctx context.Context,
	validatorIndices []primitives.ValidatorIndex,
	seed [32]byte,
	slot primitives.Slot,
	committeeIndex primitives.CommitteeIndex,
) ([]primitives.ValidatorIndex, error) {
	ctx, span := trace.StartSpan(ctx, "helpers.BeaconCommittee")
	defer span.End()

	committee, err := committeeCacheFrom(ctx).Committee(ctx, slot, seed, committeeIndex)
	if err != nil {
		return nil, errors.Wrap(err, "could not interface with committee cache")
	}
	if committee != nil {
		return committee, nil
	}

	return computeBeaconCommittee(validatorIndices, seed, slot, committeeIndex)
}

// Callers that already missed the cache under the fork aware key must not look it up again by the plain seed.
func computeBeaconCommittee(validatorIndices []primitives.ValidatorIndex, seed [32]byte, slot primitives.Slot, committeeIndex primitives.CommitteeIndex) ([]primitives.ValidatorIndex, error) {
	committeesPerSlot := SlotCommitteeCount(uint64(len(validatorIndices)))

	indexOffset, err := math.Add64(uint64(committeeIndex), uint64(slot.ModSlot(params.BeaconConfig().SlotsPerEpoch).Mul(committeesPerSlot)))
	if err != nil {
		return nil, errors.Wrap(err, "could not add calculate index offset")
	}
	count := committeesPerSlot * uint64(params.BeaconConfig().SlotsPerEpoch)

	return ComputeCommittee(validatorIndices, seed, indexOffset, count)
}

// CommitteeAssignment represents committee list, committee index, and to be attested slot for a given epoch.
type CommitteeAssignment struct {
	Committee      []primitives.ValidatorIndex
	AttesterSlot   primitives.Slot
	CommitteeIndex primitives.CommitteeIndex
}

// VerifyAssignmentEpoch verifies if the given epoch is valid for assignment based on the provided state.
// It checks if the epoch is not greater than the next epoch, and if the start slot of the epoch is greater
// than or equal to the minimum valid start slot calculated based on the state's current slot and historical roots.
func VerifyAssignmentEpoch(epoch primitives.Epoch, state state.ReadOnlyBeaconState) error {
	nextEpoch := time.NextEpoch(state)
	if epoch > nextEpoch {
		return fmt.Errorf("epoch %d can't be greater than next epoch %d", epoch, nextEpoch)
	}

	startSlot, err := slots.EpochStart(epoch)
	if err != nil {
		return err
	}
	minValidStartSlot := primitives.Slot(0)
	if stateSlot := state.Slot(); stateSlot >= params.BeaconConfig().SlotsPerHistoricalRoot {
		minValidStartSlot = stateSlot - params.BeaconConfig().SlotsPerHistoricalRoot
	}
	if startSlot < minValidStartSlot {
		return fmt.Errorf("start slot %d is smaller than the minimum valid start slot %d", startSlot, minValidStartSlot)
	}
	return nil
}

// ProposerAssignments calculates proposer assignments for each validator during the specified epoch.
// It verifies the validity of the epoch, then iterates through each slot in the epoch to determine the
// proposer for that slot and assigns them accordingly.
func ProposerAssignments(ctx context.Context, state state.ReadOnlyBeaconState, epoch primitives.Epoch) (map[primitives.ValidatorIndex][]primitives.Slot, error) {
	ctx, span := trace.StartSpan(ctx, "helpers.ProposerAssignments")
	defer span.End()

	// Verify if the epoch is valid for assignment based on the provided state.
	if err := VerifyAssignmentEpoch(epoch, state); err != nil {
		return nil, err
	}
	startSlot, err := slots.EpochStart(epoch)
	if err != nil {
		return nil, err
	}

	proposerAssignments := make(map[primitives.ValidatorIndex][]primitives.Slot)
	for slot := startSlot; slot < startSlot+params.BeaconConfig().SlotsPerEpoch; slot++ {
		// Skip proposer assignment for genesis slot.
		if slot == 0 {
			continue
		}
		// Determine the proposer index for the current slot.
		i, err := BeaconProposerIndexAtSlot(ctx, state, slot)
		if err != nil {
			return nil, errors.Wrapf(err, "could not check proposer at slot %d", slot)
		}

		// Append the slot to the proposer's assignments.
		if _, ok := proposerAssignments[i]; !ok {
			proposerAssignments[i] = make([]primitives.Slot, 0)
		}
		proposerAssignments[i] = append(proposerAssignments[i], slot)
	}
	return proposerAssignments, nil
}

// CommitteeAssignments calculates committee assignments for each validator during the specified epoch.
// It retrieves active validator indices, determines the number of committees per slot, and computes
// assignments for each validator based on their presence in the provided validators slice.
func CommitteeAssignments(ctx context.Context, state state.ReadOnlyBeaconState, epoch primitives.Epoch, validators []primitives.ValidatorIndex) (map[primitives.ValidatorIndex]*CommitteeAssignment, error) {
	ctx, span := trace.StartSpan(ctx, "helpers.CommitteeAssignments")
	defer span.End()

	if err := VerifyAssignmentEpoch(epoch, state); err != nil {
		return nil, err
	}
	startSlot, err := slots.EpochStart(epoch)
	if err != nil {
		return nil, err
	}

	// Deduplicate and make set for O(1) membership checks.
	vals := make(map[primitives.ValidatorIndex]struct{}, len(validators))
	for _, v := range validators {
		vals[v] = struct{}{}
	}
	remaining := len(vals)

	assignments := make(map[primitives.ValidatorIndex]*CommitteeAssignment, len(vals))
	for slot := startSlot; slot < startSlot+params.BeaconConfig().SlotsPerEpoch; slot++ {
		committees, err := BeaconCommittees(ctx, state, slot)
		if err != nil {
			return nil, errors.Wrap(err, "could not compute beacon committees")
		}
		for j, committee := range committees {
			for _, vIndex := range committee {
				if _, ok := vals[vIndex]; !ok {
					continue
				}
				if _, ok := assignments[vIndex]; !ok {
					assignments[vIndex] = &CommitteeAssignment{}
				}
				assignments[vIndex].Committee = committee
				assignments[vIndex].AttesterSlot = slot
				assignments[vIndex].CommitteeIndex = primitives.CommitteeIndex(j)
				delete(vals, vIndex)
				remaining--
				if remaining == 0 {
					return assignments, nil // early exit
				}
			}
		}
	}
	return assignments, nil
}

// VerifyBitfieldLength verifies that a bitfield length matches the given committee size.
func VerifyBitfieldLength(bf bitfield.Bitfield, committeeSize uint64) error {
	if bf.Len() != committeeSize {
		return fmt.Errorf(
			"wanted participants bitfield length %d, got: %d",
			committeeSize,
			bf.Len())
	}
	return nil
}

// ShuffledIndices uses input beacon state and returns the shuffled indices of the input epoch,
// the shuffled indices then can be used to break up into committees.
func ShuffledIndices(ctx context.Context, s state.ReadOnlyBeaconState, epoch primitives.Epoch) ([]primitives.ValidatorIndex, error) {
	_, span := trace.StartSpan(ctx, "helpers.ShuffledIndices")
	defer span.End()

	seed, err := Seed(s, epoch, params.BeaconConfig().DomainBeaconAttester)
	if err != nil {
		return nil, errors.Wrapf(err, "could not get seed for epoch %d", epoch)
	}

	indices, err := activeIndices(s, epoch)
	if err != nil {
		return nil, err
	}

	// UnshuffleList is used as an optimized implementation for raw speed.
	return UnshuffleList(indices, seed)
}

// CommitteeIndices return beacon committee indices corresponding to bits that are set on the argument bitfield.
//
// Spec pseudocode definition:
//
//	def get_committee_indices(committee_bits: Bitvector) -> Sequence[CommitteeIndex]:
//	   return [CommitteeIndex(index) for index, bit in enumerate(committee_bits) if bit]
func CommitteeIndices(committeeBits bitfield.Bitfield) []primitives.CommitteeIndex {
	indices := committeeBits.BitIndices()
	committeeIndices := make([]primitives.CommitteeIndex, len(indices))
	for i, ix := range indices {
		committeeIndices[i] = primitives.CommitteeIndex(uint64(ix))
	}
	return committeeIndices
}

// UpdateCommitteeCache gets called at the beginning of every epoch to cache the committee shuffled indices
// list with committee index and epoch number. It caches the shuffled indices for the input epoch.
// It also starts computing the aggregate public key of every committee in the background.
func UpdateCommitteeCache(ctx context.Context, state state.ReadOnlyBeaconState, e primitives.Epoch) error {
	ctx, span := trace.StartSpan(ctx, "committeeCache.UpdateCommitteeCache")
	defer span.End()

	seed, err := Seed(state, e, params.BeaconConfig().DomainBeaconAttester)
	if err != nil {
		return err
	}
	cacheKey, err := committeeCacheKey(state, e, seed)
	if err != nil {
		return err
	}
	cc := committeeCacheFrom(ctx)
	// The entry can already exist without aggregates: the active indices scan also fills the cache.
	if committees := cc.Entry(string(cacheKey[:])); committees != nil {
		fillCommitteeAggregatesAsync(cc, committees, state)
		return nil
	}
	shuffledIndices, err := ShuffledIndices(ctx, state, e)
	if err != nil {
		return err
	}
	count := SlotCommitteeCount(uint64(len(shuffledIndices)))
	committeeCount := uint64(params.BeaconConfig().SlotsPerEpoch.Mul(count))

	sorted := make([]primitives.ValidatorIndex, len(shuffledIndices))
	copy(sorted, shuffledIndices)
	slices.Sort(sorted)

	committees := &cache.Committees{
		ShuffledIndices: shuffledIndices,
		CommitteeCount:  committeeCount,
		Seed:            cacheKey,
		SortedIndices:   sorted,
	}
	if err := cc.AddCommitteeShuffledList(ctx, committees); err != nil {
		return fmt.Errorf("add committee shuffled list: %w", err)
	}
	fillCommitteeAggregatesAsync(cc, committees, state)
	return nil
}

// ExpandCommitteeCache resizes the cache to a higher limit.
func ExpandCommitteeCache() {
	committeeCache.ExpandCommitteeCache()
}

// CompressCommitteeCache resizes the cache to a lower limit.
func CompressCommitteeCache() {
	committeeCache.CompressCommitteeCache()
}

// ClearCache clears the beacon committee cache and sync committee cache.
func ClearCache() {
	pendingSyncCommitteeCacheFills.Wait()
	committeeCache.Clear()
	syncCommitteeCache.Clear()
	balanceCache.Clear()
}

// ComputeCommittee returns the requested shuffled committee out of the total committees using
// validator indices and seed.
//
// Spec pseudocode definition:
//
//	def compute_committee(indices: Sequence[ValidatorIndex],
//	                    seed: Bytes32,
//	                    index: uint64,
//	                    count: uint64) -> Sequence[ValidatorIndex]:
//	  """
//	  Return the committee corresponding to ``indices``, ``seed``, ``index``, and committee ``count``.
//	  """
//	  start = (len(indices) * index) // count
//	  end = (len(indices) * uint64(index + 1)) // count
//	  return [indices[compute_shuffled_index(uint64(i), uint64(len(indices)), seed)] for i in range(start, end)]
func ComputeCommittee(
	indices []primitives.ValidatorIndex,
	seed [32]byte,
	index, count uint64,
) ([]primitives.ValidatorIndex, error) {
	validatorCount := uint64(len(indices))
	start := slice.SplitOffset(validatorCount, count, index)
	end := slice.SplitOffset(validatorCount, count, index+1)

	if start > validatorCount || end > validatorCount {
		return nil, errors.New("index out of range")
	}

	// UnshuffleList shuffles in place, so work on a copy to leave the caller's indices untouched.
	shuffledIndices := make([]primitives.ValidatorIndex, len(indices))
	copy(shuffledIndices, indices)
	// UnshuffleList is used here as it is an optimized implementation created
	// for fast computation of committees.
	// Reference implementation: https://github.com/protolambda/eth2-shuffle
	shuffledList, err := UnshuffleList(shuffledIndices, seed)
	if err != nil {
		return nil, err
	}

	committee := make([]primitives.ValidatorIndex, end-start)
	copy(committee, shuffledList[start:end])
	return committee, nil
}

// InitializeProposerLookahead computes the list of the proposer indices for the next MIN_SEED_LOOKAHEAD + 1 epochs.
func InitializeProposerLookahead(ctx context.Context, state state.ReadOnlyBeaconState, epoch primitives.Epoch) ([]primitives.ValidatorIndex, error) {
	lookAhead := make([]primitives.ValidatorIndex, 0, uint64(params.BeaconConfig().MinSeedLookahead+1)*uint64(params.BeaconConfig().SlotsPerEpoch))
	activeIndices := ActiveValidatorIndices
	if state.Version() == version.PQ {
		activeIndices = ActiveNonSlashedValidatorIndices
	}
	for i := range params.BeaconConfig().MinSeedLookahead + 1 {
		indices, err := activeIndices(ctx, state, epoch+i)
		if err != nil {
			return nil, errors.Wrap(err, "could not get active indices")
		}
		proposerIndices, err := PrecomputeProposerIndices(state, indices, epoch+i)
		if err != nil {
			return nil, errors.Wrap(err, "could not compute proposer indices")
		}
		lookAhead = append(lookAhead, proposerIndices...)
	}
	return lookAhead, nil
}

// PrecomputeProposerIndices computes proposer indices of the current epoch and returns a list of proposer indices,
// the index of the list represents the slot number.
func PrecomputeProposerIndices(state state.ReadOnlyBeaconState, activeIndices []primitives.ValidatorIndex, e primitives.Epoch) ([]primitives.ValidatorIndex, error) {
	hashFunc := hash.CustomSHA256Hasher()
	proposerIndices := make([]primitives.ValidatorIndex, params.BeaconConfig().SlotsPerEpoch)

	seed, err := Seed(state, e, params.BeaconConfig().DomainBeaconProposer)
	if err != nil {
		return nil, errors.Wrap(err, "could not generate seed")
	}
	slot, err := slots.EpochStart(e)
	if err != nil {
		return nil, err
	}
	for i := uint64(0); i < uint64(params.BeaconConfig().SlotsPerEpoch); i++ {
		seedWithSlot := append(seed[:], bytesutil.Bytes8(uint64(slot)+i)...)
		seedWithSlotHash := hashFunc(seedWithSlot)
		index, err := ComputeProposerIndex(state, activeIndices, seedWithSlotHash)
		if err != nil {
			return nil, err
		}
		proposerIndices[i] = index
	}

	return proposerIndices, nil
}

// Spec: get_active_validator_indices, which at PQ is the attesting set.
func activeIndices(s state.ReadOnlyBeaconState, epoch primitives.Epoch) ([]primitives.ValidatorIndex, error) {
	if s.Version() == version.PQ {
		set, err := s.AttestingSet(epoch)
		if err != nil {
			return nil, err
		}
		indices := append(set.Core, set.Orbit...)
		slices.Sort(indices)
		return indices, nil
	}
	indices := make([]primitives.ValidatorIndex, 0, s.NumValidators())
	for idx, val := range s.ValidatorsReadOnlySeq() {
		if IsActiveValidatorUsingTrie(val, epoch) {
			indices = append(indices, idx)
		}
	}
	return indices, nil
}

func scanActiveValidatorIndices(cc *cache.CommitteeCache, s state.ReadOnlyBeaconState, epoch primitives.Epoch, seed, cacheKey [32]byte) ([]primitives.ValidatorIndex, error) {
	v, err, shared := cc.Sf.Do(string(cacheKey[:]), func() (any, error) {
		indices, err := activeIndices(s, epoch)
		if err != nil {
			return nil, err
		}

		fillCommitteeCacheAsync(cc, seed, cacheKey, indices, epoch)
		return indices, nil
	})
	if err != nil {
		return nil, err
	}
	if shared {
		CommitteeCacheInProgressHit.Inc()
	}

	return v.([]primitives.ValidatorIndex), nil
}

func fillCommitteeCacheAsync(cc *cache.CommitteeCache, seed, cacheKey [32]byte, indices []primitives.ValidatorIndex, epoch primitives.Epoch) {
	if len(indices) == 0 {
		return
	}

	seedKey := string(cacheKey[:])

	// This check is not stricly needed since it is also checked in the goroutine,
	// but it is a quick check to avoid spawning unnecessary goroutines.
	if cc.HasEntry(seedKey) {
		return
	}

	count := SlotCommitteeCount(uint64(len(indices)))
	committeeCount := uint64(params.BeaconConfig().SlotsPerEpoch.Mul(count))
	// Read the config before spawning the goroutine.
	rounds := shuffleRoundCount()

	cc.Wg.Go(func() {
		if cc.HasEntry(seedKey) {
			return
		}

		// UnshuffleList sorts in place.
		// Clone so we never touch the caller's slice.
		shuffled, err := innerShuffleList(slices.Clone(indices), seed, rounds, false /* un-shuffle */)
		if err != nil {
			log.WithError(err).Error("Could not shuffle indices for committee cache update")
			return
		}

		sorted := slices.Clone(shuffled)
		slices.Sort(sorted)

		ctx, cancel := context.WithTimeout(context.Background(), committeeCacheWriteTimeout)
		defer cancel()

		if err := cc.AddCommitteeShuffledList(ctx, &cache.Committees{
			Seed:            cacheKey,
			ShuffledIndices: shuffled,
			SortedIndices:   sorted,
			CommitteeCount:  committeeCount,
		}); err != nil {
			log.WithError(err).Error("Could not update committee cache")
		}
	})
}

// fillCommitteeAggregatesAsync computes the aggregate public key of every committee in the background.
// It returns early when another call already computed or is computing them.
func fillCommitteeAggregatesAsync(cc *cache.CommitteeCache, c *cache.Committees, s state.ReadOnlyBeaconState) {
	// XMSS keys do not aggregate.
	if s.Version() == version.PQ {
		return
	}
	if !c.TryStartAggregating() {
		return
	}

	cc.Wg.Go(func() {
		n := uint64(len(c.ShuffledIndices))
		keys := make([]bls.PublicKey, c.CommitteeCount)
		for i := range c.CommitteeCount {
			committee := c.ShuffledIndices[slice.SplitOffset(n, c.CommitteeCount, i):slice.SplitOffset(n, c.CommitteeCount, i+1)]
			if len(committee) == 0 {
				// No attestation can name an empty committee. A nil key makes lookups fall back.
				continue
			}
			indices := make([]uint64, len(committee))
			for j, v := range committee {
				indices[j] = uint64(v)
			}
			key, err := s.AggregateKeyFromIndices(indices)
			if err != nil {
				log.WithError(err).Debug("Could not aggregate committee key")
				return
			}
			keys[i] = key
		}
		c.SetAggregatePubkeys(keys)
	})
}
