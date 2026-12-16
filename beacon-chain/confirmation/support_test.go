package confirmation

import (
	"context"
	"math/rand/v2"
	"slices"
	"testing"

	forkchoicetypes "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/types"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/time/slots"
)

// testForkchoiceReader extends the mock to support parent chain walking for TotalSupport.
type testForkchoiceReader struct {
	mockForkchoiceReader
	parents map[[32]byte][32]byte // root → parent root
}

func (m *testForkchoiceReader) ParentRoot(root [32]byte) ([32]byte, error) {
	p, ok := m.parents[root]
	if !ok {
		return [32]byte{}, nil
	}
	return p, nil
}

// addTestSupport registers a fresh synthetic validator voting for root, assigned to
// attest in the given slot.
func addTestSupport(sm *SupportMap, slot primitives.Slot, root [32]byte, balance uint64) {
	idx := primitives.ValidatorIndex(len(sm.balances))
	sm.balances = append(sm.balances, balance)
	sm.votes = append(sm.votes, forkchoicetypes.VoteData{Root: root, Slot: slot})

	epochStart, err := slots.EpochStart(slots.ToEpoch(slot))
	if err != nil {
		panic(err)
	}
	spe := primitives.Slot(params.BeaconConfig().SlotsPerEpoch)
	if len(sm.tables) == 0 {
		sm.tables = []*epochSlotTable{{start: epochStart}}
	}
	for sm.tables[0].start > epochStart {
		sm.tables = slices.Insert(sm.tables, 0, &epochSlotTable{start: sm.tables[0].start - spe})
	}
	for last := sm.tables[len(sm.tables)-1]; last.start < epochStart; last = sm.tables[len(sm.tables)-1] {
		sm.tables = append(sm.tables, &epochSlotTable{start: last.start + spe})
	}
	table := sm.tables[(epochStart-sm.tables[0].start)/spe]
	for int(idx) >= len(table.slotOffset) {
		table.slotOffset = append(table.slotOffset, noAssignment)
	}
	table.slotOffset[idx] = uint8(slot - epochStart)
}

// rebuildTotalSupportFromSlotRoot rebuilds totalSupport from the registered votes by walking the ancestor chain.
func rebuildTotalSupportFromSlotRoot(sm *SupportMap, fc ForkchoiceReader) {
	sm.weights = newCommitteeWeights(sm.balances, sm.slashedBalances, sm.tables)
	sm.totalSupport = make(map[[32]byte]uint64)
	globalVotes := make(map[[32]byte]uint64)
	for i, vote := range sm.votes {
		if vote.Root == ([32]byte{}) {
			continue
		}
		globalVotes[vote.Root] += sm.balances[i]
	}
	for root, bal := range globalVotes {
		if bal == 0 {
			continue
		}
		r := root
		for {
			sm.totalSupport[r] += bal
			parent, err := fc.ParentRoot(r)
			if err != nil || parent == ([32]byte{}) {
				break
			}
			r = parent
		}
	}
}

// testCommitteeAccessor returns fixed committee assignments.
type testCommitteeAccessor struct {
	committees map[primitives.Slot][]primitives.ValidatorIndex
	seeds      map[primitives.Epoch][32]byte
}

func (m *testCommitteeAccessor) Committee(_ context.Context, slot primitives.Slot) ([]primitives.ValidatorIndex, error) {
	return m.committees[slot], nil
}

func (m *testCommitteeAccessor) Seed(_ context.Context, epoch primitives.Epoch) ([32]byte, error) {
	if s, ok := m.seeds[epoch]; ok {
		return s, nil
	}
	// Derive a distinct default per epoch.
	return [32]byte{0x5E, byte(epoch), byte(epoch >> 8)}, nil
}

// buildTestTables builds assignment tables for the given epochs from the accessor.
func buildTestTables(t testing.TB, ca CommitteeAccessor, epochs []primitives.Epoch, sizeHint int) []*epochSlotTable {
	tables := make([]*epochSlotTable, 0, len(epochs))
	for _, e := range epochs {
		seed, err := ca.Seed(context.Background(), e)
		require.NoError(t, err)
		table, err := newEpochSlotTable(context.Background(), ca, e, seed, sizeHint)
		require.NoError(t, err)
		tables = append(tables, table)
	}
	return tables
}

// TestSupportMap_Build tests the full build path including ancestor-based TotalSupport.
//
// Tree: root0 → root1 → root2 → root3
// Slot:   0       1       2       3
//
// Committees:
//
//	slot 1: validators [0, 1]
//	slot 2: validators [2, 3]
//	slot 3: validator  [4]
//
// Votes:
//
//	validator 0: votes for root1 (slot 1)
//	validator 1: votes for root2 (slot 2)
//	validator 2: votes for root3 (slot 3)
//	validator 3: votes for root1 (slot 1)
//	validator 4: votes for root3 (slot 3)
//
// Balances: [100, 200, 300, 400, 500]
func TestSupportMap_Build(t *testing.T) {
	root0 := [32]byte{0x10}
	root1 := [32]byte{1}
	root2 := [32]byte{2}
	root3 := [32]byte{3}

	fc := &testForkchoiceReader{
		parents: map[[32]byte][32]byte{
			root1: root0,
			root2: root1,
			root3: root2,
		},
	}
	committees := &testCommitteeAccessor{
		committees: map[primitives.Slot][]primitives.ValidatorIndex{
			1: {0, 1},
			2: {2, 3},
			3: {4},
		},
	}
	votes := []forkchoicetypes.VoteData{
		{Root: root1, Slot: 1},
		{Root: root2, Slot: 2},
		{Root: root3, Slot: 3},
		{Root: root1, Slot: 1},
		{Root: root3, Slot: 3},
	}
	balances := []uint64{100, 200, 300, 400, 500}

	// sizeHint 0 exercises the table's grow-on-demand path.
	tables := buildTestTables(t, committees, []primitives.Epoch{0}, 0)

	sm := NewSupportMap()
	sm.Build(votes, balances, nil, tables, nil)
	sm.Accumulate(fc)

	// --- BlockSupportBetweenSlots (direct votes) ---
	// Slot 1: validator 0 (100) votes root1, validator 1 (200) votes root2
	require.Equal(t, uint64(100), sm.NodeSupportBetweenSlots(root1, 0, false, 1, 1))
	require.Equal(t, uint64(200), sm.NodeSupportBetweenSlots(root2, 0, false, 1, 1))

	// Slot 2: validator 2 (300) votes root3, validator 3 (400) votes root1
	require.Equal(t, uint64(400), sm.NodeSupportBetweenSlots(root1, 0, false, 2, 2))
	require.Equal(t, uint64(300), sm.NodeSupportBetweenSlots(root3, 0, false, 2, 2))

	// Slot 3: validator 4 (500) votes root3
	require.Equal(t, uint64(500), sm.NodeSupportBetweenSlots(root3, 0, false, 3, 3))

	// Range: slots 1-2 for root1 = 100 + 400 = 500
	require.Equal(t, uint64(500), sm.NodeSupportBetweenSlots(root1, 0, false, 1, 2))

	// Range: slots 2-3 for root3 = 300 + 500 = 800
	require.Equal(t, uint64(800), sm.NodeSupportBetweenSlots(root3, 0, false, 2, 3))

	// No support for root0 in any slot
	require.Equal(t, uint64(0), sm.NodeSupportBetweenSlots(root0, 0, false, 1, 3))

	// --- AttestationScore (ancestor-based LMD) ---
	// Votes: root1 gets 100+400=500, root2 gets 200, root3 gets 300+500=800
	// Ancestor credit:
	//   root3 (800) credits root2, root1, root0
	//   root2 (200) credits root1, root0
	//   root1 (500) credits root0
	// TotalSupport:
	//   root3 = 800
	//   root2 = 200 + 800 = 1000
	//   root1 = 500 + 200 + 800 = 1500
	//   root0 = 500 + 200 + 800 = 1500
	require.Equal(t, uint64(800), sm.AttestationScore(root3))
	require.Equal(t, uint64(1000), sm.AttestationScore(root2))
	require.Equal(t, uint64(1500), sm.AttestationScore(root1))
	require.Equal(t, uint64(1500), sm.AttestationScore(root0))
}

// TestSupportMap_Equivocation tests that equivocating validators are excluded
// from the support maps and counted by the equivocation score.
func TestSupportMap_Equivocation(t *testing.T) {
	root1 := [32]byte{1}

	fc := &testForkchoiceReader{
		parents: map[[32]byte][32]byte{},
	}
	committees := &testCommitteeAccessor{
		committees: map[primitives.Slot][]primitives.ValidatorIndex{
			1: {0, 1, 2},
		},
	}
	votes := []forkchoicetypes.VoteData{
		{Root: root1, Slot: 1},
		{Root: root1, Slot: 1},
		{Root: root1, Slot: 1},
	}
	balances := []uint64{100, 200, 300}
	equivocating := map[primitives.ValidatorIndex]bool{
		1: true, // validator 1 is equivocating
	}

	tables := buildTestTables(t, committees, []primitives.Epoch{0}, len(balances))

	sm := NewSupportMap()
	sm.Build(votes, balances, nil, tables, equivocating)
	sm.Accumulate(fc)

	// Validator 1 (200) is equivocating: excluded from support
	require.Equal(t, uint64(400), sm.NodeSupportBetweenSlots(root1, 0, false, 1, 1)) // 100 + 300
	require.Equal(t, uint64(400), sm.AttestationScore(root1))

	// ... but counted by the equivocation score in its assigned slot only.
	require.Equal(t, uint64(200), sm.EquivocationScore(1, 1))
	require.Equal(t, uint64(0), sm.EquivocationScore(2, 5))

	balances[1] = 0
	slashed := map[primitives.ValidatorIndex]uint64{1: 200}
	sm.Build(votes, balances, slashed, tables, equivocating)
	sm.Accumulate(fc)
	require.Equal(t, uint64(400), sm.AttestationScore(root1))
	require.Equal(t, uint64(200), sm.EquivocationScore(1, 1))
}

// TestSupportMap_EmptySlots tests that querying slots with no committees returns 0.
func TestSupportMap_EmptySlots(t *testing.T) {
	sm := NewSupportMap()
	require.Equal(t, uint64(0), sm.NodeSupportBetweenSlots([32]byte{1}, 0, false, 5, 10))
	require.Equal(t, uint64(0), sm.AttestationScore([32]byte{1}))
	require.Equal(t, uint64(0), sm.EquivocationScore(5, 10))
}

func TestRebuildTables_SeedKeyed(t *testing.T) {
	ctx := context.Background()
	ca := &testCommitteeAccessor{
		committees: map[primitives.Slot][]primitives.ValidatorIndex{},
		seeds: map[primitives.Epoch][32]byte{
			0: {1}, 1: {2}, 2: {3}, 3: {4},
		},
	}
	fcr := New(&mockForkchoiceReader{}, ca, &mockBalanceAccessor{}, forkchoicetypes.Checkpoint{})
	spe := primitives.Slot(params.BeaconConfig().SlotsPerEpoch)

	// Epoch 2: builds tables for epochs 0..2.
	require.NoError(t, fcr.rebuildTables(ctx, 2*spe, 0))
	require.Equal(t, 3, len(fcr.tables))
	e1, e2 := fcr.tables[1], fcr.tables[2]

	// Next slot, same seeds: every table is reused.
	prev := fcr.tables
	require.NoError(t, fcr.rebuildTables(ctx, 2*spe+1, 0))
	require.Equal(t, 3, len(fcr.tables))
	for i := range prev {
		require.Equal(t, true, prev[i] == fcr.tables[i])
	}

	// Epoch rotation to epochs 1..3: 1 and 2 reused, 3 freshly built.
	require.NoError(t, fcr.rebuildTables(ctx, 3*spe, 0))
	require.Equal(t, 3, len(fcr.tables))
	require.Equal(t, true, e1 == fcr.tables[0])
	require.Equal(t, true, e2 == fcr.tables[1])
	require.Equal(t, 3*spe, fcr.tables[2].start)

	// A deep reorg changes epoch 2's shuffling: only that table is rebuilt.
	e3 := fcr.tables[2]
	ca.seeds[2] = [32]byte{9}
	require.NoError(t, fcr.rebuildTables(ctx, 3*spe+1, 0))
	require.Equal(t, true, e1 == fcr.tables[0])
	require.Equal(t, true, e2 != fcr.tables[1])
	require.Equal(t, 2*spe, fcr.tables[1].start)
	require.Equal(t, true, e3 == fcr.tables[2])
}

func TestCommitteeWeigher(t *testing.T) {
	spe := primitives.Slot(params.BeaconConfig().SlotsPerEpoch)
	inc := params.BeaconConfig().EffectiveBalanceIncrement
	bal := 32 * inc
	total := uint64(1_000) * inc

	// Validator 0 attests in slot 1, validator 1 in slots 2 and spe+1, validator 2 (slashed) in slot spe+1,
	// validator 3 is inactive in the balance source and attests in slot 1.
	ca := &testCommitteeAccessor{committees: map[primitives.Slot][]primitives.ValidatorIndex{
		1:       {0, 3},
		2:       {1},
		spe + 1: {1, 2},
	}}
	tables := buildTestTables(t, ca, []primitives.Epoch{0, 1}, 4)
	weigh := newCommitteeWeights([]uint64{bal, 2 * bal, 0, 0}, map[primitives.ValidatorIndex]uint64{2: 3 * bal}, tables).weigher(total)

	t.Run("start after end", func(t *testing.T) {
		require.Equal(t, uint64(0), weigh(5, 3))
	})
	t.Run("full epoch returns total active balance", func(t *testing.T) {
		require.Equal(t, total, weigh(0, spe-1))
		require.Equal(t, total, weigh(1, 2*spe))
	})
	t.Run("inactive validator is skipped", func(t *testing.T) {
		require.Equal(t, bal, weigh(1, 1))
	})
	t.Run("slashed validator counts", func(t *testing.T) {
		require.Equal(t, 5*bal, weigh(spe+1, spe+1))
	})
	t.Run("validator in two epochs counts once", func(t *testing.T) {
		require.Equal(t, 6*bal, weigh(1, spe+1))
	})
	t.Run("empty range returns one increment", func(t *testing.T) {
		require.Equal(t, inc, weigh(3, 4))
	})
}

// scanCommitteeWeight transcribes compute_committee_weight_between_slots, the reference for committeeWeights.
func scanCommitteeWeight(
	balances []uint64,
	slashedBalances map[primitives.ValidatorIndex]uint64,
	totalActiveBalance uint64,
	tables []*epochSlotTable,
	startSlot, endSlot primitives.Slot,
) uint64 {
	if startSlot > endSlot {
		return 0
	}
	if IsFullValidatorSetCovered(startSlot, endSlot) {
		return totalActiveBalance
	}
	inRange := func(v primitives.ValidatorIndex) bool {
		for _, t := range tables {
			if sl, ok := t.assignedSlot(v); ok && sl >= startSlot && sl <= endSlot {
				return true
			}
		}
		return false
	}
	total := uint64(0)
	for i, bal := range balances {
		if bal != 0 && inRange(primitives.ValidatorIndex(i)) {
			total += bal
		}
	}
	for idx, bal := range slashedBalances {
		if inRange(idx) {
			total += bal
		}
	}
	return max(total, params.BeaconConfig().EffectiveBalanceIncrement)
}

func TestCommitteeWeigher_MatchesScan(t *testing.T) {
	spe := uint64(params.BeaconConfig().SlotsPerEpoch)
	rng := rand.New(rand.NewPCG(1, 2))
	for round := range 50 {
		n := 1 + rng.IntN(300)
		balances := make([]uint64, n)
		slashed := make(map[primitives.ValidatorIndex]uint64)
		total := uint64(0)
		for i := range balances {
			bal := (1 + rng.Uint64N(32)) * eth
			switch rng.IntN(10) {
			case 0: // inactive
				continue
			case 1:
				slashed[primitives.ValidatorIndex(i)] = bal
			default:
				balances[i] = bal
			}
			total += bal
		}
		// Tables may be shorter than the registry.
		var tables []*epochSlotTable
		for e := range 1 + rng.Uint64N(3) {
			offs := make([]uint8, rng.IntN(n+1))
			for i := range offs {
				offs[i] = uint8(rng.Uint64N(spe))
				if rng.IntN(8) == 0 {
					offs[i] = noAssignment
				}
			}
			tables = append(tables, &epochSlotTable{start: primitives.Slot((e + 1) * spe), slotOffset: offs})
		}
		weigh := newCommitteeWeights(balances, slashed, tables).weigher(total)
		for range 100 {
			start := primitives.Slot(rng.Uint64N(5 * spe))
			end := start + primitives.Slot(rng.Uint64N(2*spe))
			if start > 0 && rng.IntN(10) == 0 {
				end = start - 1
			}
			want := scanCommitteeWeight(balances, slashed, total, tables, start, end)
			require.Equal(t, want, weigh(start, end), "round %d range [%d, %d]", round, start, end)
		}
	}
}

func TestSupportMap_NodeSupportBetweenSlotsGloas(t *testing.T) {
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	params.SetActiveTestCleanup(t, cfg)

	root := [32]byte{1}
	sm := NewSupportMap()
	// Validator 0 votes in the block's slot (pending), 1 votes full, 2 votes empty.
	addTestSupport(sm, 1, root, 100)
	addTestSupport(sm, 2, root, 200)
	addTestSupport(sm, 3, root, 400)
	sm.votes[0].Slot = 1
	sm.votes[1].PayloadStatus = true

	t.Run("full", func(t *testing.T) {
		require.Equal(t, uint64(300), sm.NodeSupportBetweenSlots(root, 1, true, 1, 3))
	})
	t.Run("empty", func(t *testing.T) {
		require.Equal(t, uint64(500), sm.NodeSupportBetweenSlots(root, 1, false, 1, 3))
	})
}
