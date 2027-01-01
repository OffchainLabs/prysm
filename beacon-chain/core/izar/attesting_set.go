package izar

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
	"github.com/pkg/errors"
)

type candidate struct {
	index    primitives.ValidatorIndex
	balance  uint64
	tiebreak uint64
	exiting  bool
}

// Spec: get_attesting_candidates
func attestingCandidates(st state.ReadOnlyBeaconState, epoch primitives.Epoch) []candidate {
	farFuture := params.BeaconConfig().FarFutureEpoch
	candidates := make([]candidate, 0, st.NumValidators())
	for idx, val := range st.ValidatorsReadOnlySeq() {
		if helpers.IsActiveNonSlashedValidatorUsingTrie(val, epoch) {
			candidates = append(candidates, candidate{
				index:   idx,
				balance: val.EffectiveBalance(),
				exiting: val.ExitEpoch() != farFuture,
			})
		}
	}
	return candidates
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

// Candidates below the balance of the last seat cannot rank in the top, so they are dropped before hashing.
func topCandidates(seed [32]byte, cs []candidate, size uint64) []candidate {
	if size > 0 && uint64(len(cs)) > size {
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
func updateCore(st state.BeaconState, epoch primitives.Epoch, seed [32]byte, candidates []candidate) ([]primitives.ValidatorIndex, error) {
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
	total, err := helpers.TotalCoreBalance(st)
	if err != nil {
		return nil, err
	}
	budget := uint64(carry + helpers.CoreEntryChurnLimit(primitives.Gwei(total)))

	coreSize := params.BeaconConfig().CoreSize
	eligible := make([]candidate, len(core), len(core)+len(candidates))
	copy(eligible, core)
	for _, c := range candidates {
		if _, ok := inCore[c.index]; !ok && !c.exiting {
			eligible = append(eligible, c)
		}
	}
	target := topCandidates(seed, eligible, coreSize)
	rankCandidates(seed, core)

	admitted := make([]candidate, 0, len(target))
	waiting := false
	for _, c := range target {
		if _, ok := inCore[c.index]; ok {
			continue
		}
		// A displaced core validator moves the quorum twice as much as an entrant, so it costs double.
		cost := c.balance
		displaces := uint64(len(core)+len(admitted)) >= coreSize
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
	return coreIndices(append(core, admitted...)), nil
}

func coreIndices(core []candidate) []primitives.ValidatorIndex {
	indices := make([]primitives.ValidatorIndex, len(core))
	for i, c := range core {
		indices[i] = c.index
	}
	slices.Sort(indices)
	return indices
}

// Spec: compute_orbit_indices
func orbitIndices(seed [32]byte, pool []primitives.ValidatorIndex) ([]primitives.ValidatorIndex, error) {
	total := uint64(len(pool))
	orbit := make([]primitives.ValidatorIndex, min(params.BeaconConfig().OrbitSize, total))
	for i := range orbit {
		shuffled, err := helpers.ShuffledIndex(primitives.ValidatorIndex(i), total, seed)
		if err != nil {
			return nil, err
		}
		orbit[i] = pool[shuffled]
	}
	slices.Sort(orbit)
	return orbit, nil
}

// Spec: process_attesting_set_update
func ProcessAttestingSetUpdate(st state.BeaconState) error {
	cfg := params.BeaconConfig()
	epoch := time.CurrentEpoch(st) + cfg.MinSeedLookahead + 1
	seed, err := helpers.Seed(st, epoch, cfg.DomainOrbit)
	if err != nil {
		return errors.Wrap(err, "could not get orbit seed")
	}
	candidates := attestingCandidates(st, epoch)
	core, err := updateCore(st, epoch, seed, candidates)
	if err != nil {
		return errors.Wrap(err, "could not update core")
	}
	return setAttestingSet(st, epoch, seed, core, candidates)
}

func setAttestingSet(st state.BeaconState, epoch primitives.Epoch, seed [32]byte, core []primitives.ValidatorIndex, candidates []candidate) error {
	pool := make([]primitives.ValidatorIndex, 0, len(candidates))
	for _, c := range candidates {
		if _, ok := slices.BinarySearch(core, c.index); !ok {
			pool = append(pool, c.index)
		}
	}
	orbit, err := orbitIndices(seed, pool)
	if err != nil {
		return errors.Wrap(err, "could not draw orbit")
	}
	return st.SetAttestingSet(&ethpb.AttestingSet{
		Epoch:               epoch,
		Core:                core,
		Orbit:               orbit,
		OrbitCandidateCount: uint64(len(pool)),
	})
}

// Spec: initialize_attesting_sets
func InitializeAttestingSets(st state.BeaconState) error {
	cfg := params.BeaconConfig()
	current := time.CurrentEpoch(st)
	if current > 0 {
		if err := st.SetAttestingSet(&ethpb.AttestingSet{Epoch: current - 1}); err != nil {
			return err
		}
	}
	var core []primitives.ValidatorIndex
	for _, epoch := range []primitives.Epoch{current, current + 1} {
		seed, err := helpers.Seed(st, epoch, cfg.DomainOrbit)
		if err != nil {
			return errors.Wrap(err, "could not get orbit seed")
		}
		candidates := attestingCandidates(st, epoch)
		if epoch == current {
			staying := slices.DeleteFunc(slices.Clone(candidates), func(c candidate) bool { return c.exiting })
			core = coreIndices(topCandidates(seed, staying, cfg.CoreSize))
		}
		if err := setAttestingSet(st, epoch, seed, core, candidates); err != nil {
			return err
		}
	}
	return nil
}
