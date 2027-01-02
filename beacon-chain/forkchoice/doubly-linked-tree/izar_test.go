package doublylinkedtree

import (
	"context"
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

const izarTestForkEpoch = primitives.Epoch(4)

func scheduleIzar(t *testing.T, epoch primitives.Epoch) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch = 0
	cfg.IzarForkEpoch = epoch
	params.OverrideBeaconConfig(cfg)
}

func ptcNode(slot primitives.Slot, attesters, timely, available uint64) *Node {
	n := &Node{
		slot:                        slot,
		payloadAttesters:            bitfield.NewBitvector512(),
		payloadAvailabilityVote:     bitfield.NewBitvector512(),
		payloadDataAvailabilityVote: bitfield.NewBitvector512(),
	}
	for i := range attesters {
		n.payloadAttesters.SetBitAt(i, true)
		n.payloadAvailabilityVote.SetBitAt(i, i < timely)
		n.payloadDataAvailabilityVote.SetBitAt(i, i < available)
	}
	return n
}

func TestJustifiedBalancesEpoch(t *testing.T) {
	scheduleIzar(t, izarTestForkEpoch)
	forkStart := params.BeaconConfig().SlotsPerEpoch.Mul(uint64(izarTestForkEpoch))
	tests := []struct {
		name      string
		justified primitives.Epoch
		highest   *Node
		want      primitives.Epoch
	}{
		{name: "no block", justified: 2, want: 2},
		{name: "no Izar block", justified: 2, highest: &Node{slot: forkStart - 1}, want: 2},
		{name: "checkpoint before the fork with the first Izar block", justified: 2, highest: &Node{slot: forkStart}, want: izarTestForkEpoch},
		{name: "checkpoint before the fork with a later Izar block", justified: 3, highest: &Node{slot: forkStart + 70}, want: izarTestForkEpoch},
		{name: "checkpoint at the fork", justified: izarTestForkEpoch, highest: &Node{slot: forkStart + 70}, want: izarTestForkEpoch},
		{name: "checkpoint after the fork", justified: izarTestForkEpoch + 1, highest: &Node{slot: forkStart + 70}, want: izarTestForkEpoch + 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := New()
			f.store.justifiedCheckpoint.Epoch = tt.justified
			f.store.highestReceivedNode = tt.highest
			assert.Equal(t, tt.want, f.store.justifiedBalancesEpoch())
		})
	}
}

// The handler records the epochs it is asked for.
func recordBalanceEpochs(f *ForkChoice) *[]primitives.Epoch {
	var got []primitives.Epoch
	f.SetBalancesByRooter(func(_ context.Context, _ [32]byte, epoch primitives.Epoch) ([]uint64, error) {
		got = append(got, epoch)
		return []uint64{96, 64}, nil
	})
	return &got
}

func TestInsertNode_FirstIzarBlockSwitchesToTheCore(t *testing.T) {
	scheduleIzar(t, izarTestForkEpoch)
	cfg := params.BeaconConfig()
	ctx := t.Context()
	forkStart := cfg.SlotsPerEpoch.Mul(uint64(izarTestForkEpoch))
	f := setup(2, 2)
	got := recordBalanceEpochs(f)
	parent := cfg.ZeroHash
	insert := func(slot primitives.Slot) {
		root := indexToHash(uint64(slot))
		st, roblock, err := prepareGloasForkchoiceState(ctx, slot, root, parent, indexToHash(uint64(slot)+1000), indexToHash(999), 2, 2)
		require.NoError(t, err)
		require.NoError(t, f.InsertNode(ctx, st, roblock))
		parent = root
	}

	insert(forkStart - 1)
	assert.Equal(t, 0, len(*got))
	assert.Equal(t, false, f.store.coreBalances)

	insert(forkStart)
	assert.DeepEqual(t, []primitives.Epoch{izarTestForkEpoch}, *got)
	assert.Equal(t, true, f.store.coreBalances)
	assert.DeepEqual(t, []uint64{96, 64}, f.justifiedBalances)
	assert.Equal(t, uint64(160)/uint64(cfg.SlotsPerEpoch), f.store.committeeWeight)

	insert(forkStart + 1)
	assert.Equal(t, 1, len(*got))
}

func TestUpdateJustifiedBalances_TracksTheCore(t *testing.T) {
	scheduleIzar(t, izarTestForkEpoch)
	forkStart := params.BeaconConfig().SlotsPerEpoch.Mul(uint64(izarTestForkEpoch))
	f := setup(2, 2)
	got := recordBalanceEpochs(f)

	require.NoError(t, f.updateJustifiedBalances(t.Context(), [32]byte{}))
	assert.Equal(t, false, f.store.coreBalances)

	f.store.highestReceivedNode = &Node{slot: forkStart}
	require.NoError(t, f.updateJustifiedBalances(t.Context(), [32]byte{}))
	assert.Equal(t, true, f.store.coreBalances)
	assert.DeepEqual(t, []primitives.Epoch{2, izarTestForkEpoch}, *got)

	// The weights are not read again once they hold the core.
	require.NoError(t, f.weighVotesByCore(t.Context()))
	assert.Equal(t, 2, len(*got))
}

func TestPTCSize(t *testing.T) {
	scheduleIzar(t, izarTestForkEpoch)
	forkStart := params.BeaconConfig().SlotsPerEpoch.Mul(uint64(izarTestForkEpoch))
	assert.Equal(t, uint64(fieldparams.PTCSize), ptcSize(&Node{slot: forkStart - 1}))
	assert.Equal(t, uint64(fieldparams.PTCSizeIzar), ptcSize(&Node{slot: forkStart}))
}

func TestPTCVotes_IzarCommitteeSize(t *testing.T) {
	scheduleIzar(t, 0)
	half := uint64(fieldparams.PTCSizeIzar / 2)

	assert.Equal(t, false, ptcVotedEarlyAndAvailable(ptcNode(1, half, half, half)))
	assert.Equal(t, true, ptcVotedEarlyAndAvailable(ptcNode(1, half+1, half+1, half+1)))
	assert.Equal(t, false, ptcVotedEarlyAndAvailable(ptcNode(1, half+1, half+1, half)))

	assert.Equal(t, false, ptcVotedLate(ptcNode(1, half, 0, 0)))
	assert.Equal(t, true, ptcVotedLate(ptcNode(1, half+1, 0, half+1)))
	assert.Equal(t, true, ptcVotedLate(ptcNode(1, half+1, half+1, 0)))
}

func TestHasPayloadVoteMargin(t *testing.T) {
	scheduleIzar(t, izarTestForkEpoch)
	cfg := params.BeaconConfig()
	forkStart := cfg.SlotsPerEpoch.Mul(uint64(izarTestForkEpoch))
	size := uint64(fieldparams.PTCSizeIzar)
	boost := size * cfg.ProposerScoreBoost / 100
	// The fewest yes votes of a full committee that clear the margin.
	enough := (size+boost)/2 + 1
	// A vote count that leaves the margin exactly equal to the boost.
	tied := size - (size+boost)%2
	tie := (tied + boost) / 2
	oldSize := uint64(fieldparams.PTCSize)
	oldEnough := (oldSize+oldSize*cfg.ProposerScoreBoost/100)/2 + 1

	tests := []struct {
		name string
		node *Node
		want bool
	}{
		{name: "both votes clear the margin", node: ptcNode(forkStart, size, enough, enough), want: true},
		{name: "margin equal to the boost is not enough", node: ptcNode(forkStart, size, enough-1, enough-1), want: false},
		{name: "timeliness vote short of the margin", node: ptcNode(forkStart, size, enough-1, enough), want: false},
		{name: "data availability vote short of the margin", node: ptcNode(forkStart, size, enough, enough-1), want: false},
		{name: "one vote over a margin equal to the boost", node: ptcNode(forkStart, tied, tie+1, tie+1), want: true},
		{name: "timeliness margin equal to the boost", node: ptcNode(forkStart, tied, tie, tie+1), want: false},
		{name: "data availability margin equal to the boost", node: ptcNode(forkStart, tied, tie+1, tie), want: false},
		{name: "absent members do not count against", node: ptcNode(forkStart, boost+1, boost+1, boost+1), want: true},
		{name: "no votes", node: ptcNode(forkStart, 0, 0, 0), want: false},
		{name: "block before the fork", node: ptcNode(forkStart-2, oldSize, 0, 0), want: true},
		{name: "last block before the fork clears the margin of its own committee", node: ptcNode(forkStart-1, oldSize, oldEnough, oldEnough), want: true},
		{name: "last block before the fork short of the margin", node: ptcNode(forkStart-1, oldSize, oldEnough-1, oldEnough), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, hasPayloadVoteMargin(tt.node))
		})
	}
}

func TestShouldExtendPayload_IzarVoteMargin(t *testing.T) {
	scheduleIzar(t, 0)
	cfg := params.BeaconConfig()
	f := setup(0, 0)
	ctx := t.Context()

	rootA, hashA := indexToHash(1), indexToHash(100)
	st, roblock, err := prepareGloasForkchoiceState(ctx, 1, rootA, cfg.ZeroHash, hashA, cfg.ZeroHash, 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))
	pe, err := prepareGloasForkchoicePayload(rootA)
	require.NoError(t, err)
	require.NoError(t, f.InsertPayload(pe))

	// The boosted child builds on the empty parent, so only the PTC can extend the payload.
	rootB := indexToHash(2)
	st, roblock, err = prepareGloasForkchoiceState(ctx, 2, rootB, rootA, indexToHash(200), indexToHash(999), 0, 0)
	require.NoError(t, err)
	require.NoError(t, f.InsertNode(ctx, st, roblock))
	f.store.proposerBoostRoot = rootB

	fn := f.store.fullNodeByRoot[rootA]
	require.NotNil(t, fn)
	size := uint64(fieldparams.PTCSizeIzar)
	enough := (size+size*cfg.ProposerScoreBoost/100)/2 + 1
	vote := func(yes uint64) {
		votes := ptcNode(1, size, yes, yes)
		fn.node.payloadAttesters = votes.payloadAttesters
		fn.node.payloadAvailabilityVote = votes.payloadAvailabilityVote
		fn.node.payloadDataAvailabilityVote = votes.payloadDataAvailabilityVote
	}

	vote(size/2 + 1)
	require.Equal(t, true, ptcVotedEarlyAndAvailable(fn.node))
	assert.Equal(t, false, f.store.shouldExtendPayload(fn))

	vote(enough)
	assert.Equal(t, true, f.store.shouldExtendPayload(fn))
}
