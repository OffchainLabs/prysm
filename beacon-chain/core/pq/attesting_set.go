package pq

import (
	"cmp"
	"crypto/sha256"
	"encoding/binary"
	"slices"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/time"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

type candidate struct {
	index    primitives.ValidatorIndex
	balance  uint64
	tiebreak uint64
	exiting  bool
}

// Spec: get_attesting_candidates
func attestingCandidates(st state.ReadOnlyBeaconState, epoch primitives.Epoch) ([]candidate, error) {
	candidates := make([]candidate, 0, st.NumValidators())
	for idx, val := range st.ValidatorsReadOnlySeq() {
		if helpers.IsActiveNonSlashedValidatorUsingTrie(val, epoch) {
			candidates = append(candidates, candidate{
				index:   idx,
				balance: val.EffectiveBalance(),
				exiting: val.ExitEpoch() != params.BeaconConfig().FarFutureEpoch,
			})
		}
	}
	return candidates, nil
}

// Spec: get_attesting_candidates
func AttestingCandidates(st state.ReadOnlyBeaconState, epoch primitives.Epoch) ([]primitives.ValidatorIndex, error) {
	candidates, err := attestingCandidates(st, epoch)
	if err != nil {
		return nil, err
	}
	indices := make([]primitives.ValidatorIndex, len(candidates))
	for i, c := range candidates {
		indices[i] = c.index
	}
	return indices, nil
}

// Spec: get_core_rank
func rankCandidates(seed [32]byte, cs []candidate) {
	var buf [40]byte
	copy(buf[:32], seed[:])
	for i := range cs {
		binary.LittleEndian.PutUint64(buf[32:], uint64(cs[i].index))
		h := sha256.Sum256(buf[:])
		cs[i].tiebreak = binary.LittleEndian.Uint64(h[:8])
	}
	slices.SortFunc(cs, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(b.balance, a.balance), cmp.Compare(a.tiebreak, b.tiebreak), cmp.Compare(a.index, b.index))
	})
}

// Candidates below the balance of the last core seat cannot rank in the top, so they are dropped before hashing.
func topCandidates(seed [32]byte, cs []candidate) []candidate {
	size := params.BeaconConfig().CoreSize
	if uint64(len(cs)) > size {
		balances := make([]uint64, len(cs))
		for i, c := range cs {
			balances[i] = c.balance
		}
		slices.Sort(balances)
		cutoff := balances[uint64(len(balances))-size]
		cs = slices.DeleteFunc(cs, func(c candidate) bool { return c.balance < cutoff })
	}
	rankCandidates(seed, cs)
	return cs[:min(uint64(len(cs)), size)]
}

// Spec: compute_core_indices_and_update_churn
func updateCore(st state.BeaconState, epoch primitives.Epoch, candidates []candidate) ([]primitives.ValidatorIndex, error) {
	previous, err := st.AttestingSet(epoch - 1)
	if err != nil {
		return nil, err
	}
	// Slashed core validators stay until their exit epoch, so this reads activity and not the candidates.
	inCore := make(map[primitives.ValidatorIndex]struct{}, len(previous.Core))
	core := make([]candidate, 0, len(previous.Core))
	for _, idx := range previous.Core {
		val, err := st.ValidatorAtIndexReadOnly(idx)
		if err != nil {
			return nil, err
		}
		if !helpers.IsActiveValidatorUsingTrie(val, epoch) {
			continue
		}
		inCore[idx] = struct{}{}
		core = append(core, candidate{index: idx, balance: val.EffectiveBalance()})
	}
	if len(core) > 0 && helpers.IsInInactivityLeak(time.PrevEpoch(st), st.FinalizedCheckpointEpoch()) {
		return coreIndices(core), nil
	}

	carry, err := st.CoreEntryBalance()
	if err != nil {
		return nil, err
	}
	set, err := st.AttestingSet(time.CurrentEpoch(st))
	if err != nil {
		return nil, err
	}
	// Effective balances changed earlier in this epoch processing, so the cached total is stale.
	total := helpers.TotalBalance(st, slices.Concat(set.Core, set.Orbit))
	// Spec: get_core_entry_churn_limit
	budget := uint64(carry) + uint64(helpers.ExitChurnLimitForVersion(st.Version(), primitives.Gwei(total)))

	cfg := params.BeaconConfig()
	seed, err := helpers.Seed(st, epoch, cfg.DomainOrbit)
	if err != nil {
		return nil, err
	}
	eligible := slices.Clone(core)
	for _, c := range candidates {
		if _, ok := inCore[c.index]; !ok && !c.exiting {
			eligible = append(eligible, c)
		}
	}
	target := topCandidates(seed, eligible)
	rankCandidates(seed, core)

	admitted := make([]candidate, 0, len(target))
	waiting := false
	for _, c := range target {
		if _, ok := inCore[c.index]; ok {
			continue
		}
		// A displaced core validator moves the quorum twice as much as an entrant, so it costs double.
		cost := c.balance
		displaces := uint64(len(core)+len(admitted)) >= cfg.CoreSize
		if displaces {
			cost += 2 * core[len(core)-1].balance
		}
		if cost > budget {
			waiting = true
			break
		}
		if displaces {
			core = core[:len(core)-1]
		}
		admitted = append(admitted, c)
		budget -= cost
	}
	if !waiting {
		budget = 0
	}
	if err := st.SetCoreEntryBalance(primitives.Gwei(budget)); err != nil {
		return nil, err
	}
	core = append(core, admitted...)
	rankCandidates(seed, core)
	return coreIndices(core), nil
}

func coreIndices(core []candidate) []primitives.ValidatorIndex {
	indices := make([]primitives.ValidatorIndex, len(core))
	for i, c := range core {
		indices[i] = c.index
	}
	return indices
}

// Spec: compute_orbit_indices
func computeAttestingSet(st state.ReadOnlyBeaconState, epoch primitives.Epoch, core []primitives.ValidatorIndex, candidates []candidate) (*ethpb.AttestingSet, error) {
	inCore := make(map[primitives.ValidatorIndex]struct{}, len(core))
	for _, idx := range core {
		inCore[idx] = struct{}{}
	}
	pool := make([]primitives.ValidatorIndex, 0, len(candidates))
	for _, c := range candidates {
		if _, ok := inCore[c.index]; !ok {
			pool = append(pool, c.index)
		}
	}
	seed, err := helpers.Seed(st, epoch, params.BeaconConfig().DomainOrbit)
	if err != nil {
		return nil, err
	}
	size := min(params.BeaconConfig().OrbitSize, uint64(len(pool)))
	orbit := make([]primitives.ValidatorIndex, size)
	for i := range orbit {
		shuffled, err := helpers.ShuffledIndex(primitives.ValidatorIndex(i), uint64(len(pool)), seed)
		if err != nil {
			return nil, err
		}
		orbit[i] = pool[shuffled]
	}
	slices.Sort(orbit)
	return &ethpb.AttestingSet{
		Epoch:               epoch,
		Core:                core,
		Orbit:               orbit,
		OrbitCandidateCount: uint64(len(pool)),
	}, nil
}

// Spec: process_attesting_set_update
func ProcessAttestingSetUpdate(st state.BeaconState) error {
	epoch := time.CurrentEpoch(st) + params.BeaconConfig().MinSeedLookahead + 1
	candidates, err := attestingCandidates(st, epoch)
	if err != nil {
		return err
	}
	core, err := updateCore(st, epoch, candidates)
	if err != nil {
		return err
	}
	set, err := computeAttestingSet(st, epoch, core, candidates)
	if err != nil {
		return err
	}
	return st.SetAttestingSet(set)
}

// Spec: initialize_attesting_sets
func InitializeAttestingSets(st state.BeaconState) error {
	if st.Version() != version.PQ {
		return nil
	}
	current := time.CurrentEpoch(st)
	if set, err := st.AttestingSet(current); err == nil && len(set.Core) > 0 {
		return nil
	}
	if current > 0 {
		if err := st.SetAttestingSet(&ethpb.AttestingSet{Epoch: current - 1}); err != nil {
			return err
		}
	}
	candidates, err := attestingCandidates(st, current)
	if err != nil {
		return err
	}
	seed, err := helpers.Seed(st, current, params.BeaconConfig().DomainOrbit)
	if err != nil {
		return err
	}
	core := coreIndices(topCandidates(seed, slices.DeleteFunc(slices.Clone(candidates), func(c candidate) bool { return c.exiting })))
	for _, epoch := range []primitives.Epoch{current, current + 1} {
		if epoch != current {
			if candidates, err = attestingCandidates(st, epoch); err != nil {
				return err
			}
		}
		set, err := computeAttestingSet(st, epoch, core, candidates)
		if err != nil {
			return err
		}
		if err := st.SetAttestingSet(set); err != nil {
			return err
		}
	}
	return nil
}
