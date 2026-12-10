package pq

import (
	"cmp"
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
	index   primitives.ValidatorIndex
	balance uint64
	exiting bool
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

// Spec: get_core_entrants
func sortEntrants(entrants []candidate) {
	slices.SortFunc(entrants, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(b.balance, a.balance), cmp.Compare(a.index, b.index))
	})
}

// Spec: update_core
func updateCore(st state.BeaconState, epoch primitives.Epoch, candidates []candidate) ([]primitives.ValidatorIndex, error) {
	previous, err := st.AttestingSet(epoch - 1)
	if err != nil {
		return nil, err
	}
	byIndex := make(map[primitives.ValidatorIndex]candidate, len(previous.Core))
	inPrevious := make(map[primitives.ValidatorIndex]struct{}, len(previous.Core))
	for _, idx := range previous.Core {
		inPrevious[idx] = struct{}{}
	}
	for _, c := range candidates {
		if _, ok := inPrevious[c.index]; ok {
			byIndex[c.index] = c
		}
	}
	var departed uint64
	core := make([]candidate, 0, len(previous.Core))
	for _, idx := range previous.Core {
		if c, ok := byIndex[idx]; ok {
			core = append(core, c)
			continue
		}
		val, err := st.ValidatorAtIndexReadOnly(idx)
		if err != nil {
			return nil, err
		}
		departed += val.EffectiveBalance()
	}

	carry, err := st.CoreEntryBalance()
	if err != nil {
		return nil, err
	}
	cfg := params.BeaconConfig()
	if helpers.IsInInactivityLeak(time.PrevEpoch(st), st.FinalizedCheckpointEpoch()) {
		banked := min(uint64(carry)+departed, cfg.MaxEffectiveBalancePQ)
		if err := st.SetCoreEntryBalance(primitives.Gwei(banked)); err != nil {
			return nil, err
		}
		return coreIndices(core), nil
	}

	// Lowest balance first, highest index first on a tie, the order the spec removes them in.
	slices.SortFunc(core, func(a, b candidate) int {
		return cmp.Or(cmp.Compare(a.balance, b.balance), cmp.Compare(b.index, a.index))
	})
	full := uint64(len(core)) >= cfg.CoreSize
	entrants := make([]candidate, 0)
	for _, c := range candidates {
		if _, ok := byIndex[c.index]; ok || c.exiting {
			continue
		}
		// Only a balance above the lowest core validator can enter a full core.
		if full && (len(core) == 0 || c.balance <= core[0].balance) {
			continue
		}
		entrants = append(entrants, c)
	}
	sortEntrants(entrants)

	set, err := st.AttestingSet(time.CurrentEpoch(st))
	if err != nil {
		return nil, err
	}
	// Effective balances changed earlier in this epoch processing, so the cached total is stale.
	total := helpers.TotalBalance(st, slices.Concat(set.Core, set.Orbit))
	churn := uint64(helpers.ConsolidationChurnLimitForVersion(st.Version(), primitives.Gwei(total))) / 2
	budget := uint64(carry) + churn + departed
	size, lowest := uint64(len(core)), 0
	entered := make([]candidate, 0)
	newCarry := uint64(0)
	for _, e := range entrants {
		if size >= cfg.CoreSize && (lowest >= len(core) || e.balance <= core[lowest].balance) {
			break
		}
		if e.balance > budget {
			newCarry = budget
			break
		}
		if size >= cfg.CoreSize {
			lowest++
		} else {
			size++
		}
		entered = append(entered, e)
		budget -= e.balance
	}
	if err := st.SetCoreEntryBalance(primitives.Gwei(newCarry)); err != nil {
		return nil, err
	}
	return coreIndices(append(core[lowest:], entered...)), nil
}

func coreIndices(core []candidate) []primitives.ValidatorIndex {
	indices := make([]primitives.ValidatorIndex, len(core))
	for i, c := range core {
		indices[i] = c.index
	}
	slices.Sort(indices)
	return indices
}

// Spec: compute_attesting_set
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

// Spec: compute_upgrade_attesting_set, run at genesis because this chain starts at PQ.
func SetGenesisAttestingSets(st state.BeaconState) error {
	if st.Version() != version.PQ {
		return nil
	}
	current := time.CurrentEpoch(st)
	if set, err := st.AttestingSet(current); err == nil && len(set.Core) > 0 {
		return nil
	}
	for _, epoch := range []primitives.Epoch{current, current + 1} {
		candidates, err := attestingCandidates(st, epoch)
		if err != nil {
			return err
		}
		entrants := make([]candidate, 0, len(candidates))
		for _, c := range candidates {
			if !c.exiting {
				entrants = append(entrants, c)
			}
		}
		sortEntrants(entrants)
		entrants = entrants[:min(uint64(len(entrants)), params.BeaconConfig().CoreSize)]
		set, err := computeAttestingSet(st, epoch, coreIndices(entrants), candidates)
		if err != nil {
			return err
		}
		if err := st.SetAttestingSet(set); err != nil {
			return err
		}
	}
	return nil
}
