package sync

import (
	"bytes"
	"testing"
	"time"

	mockChain "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/slashings"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	lruwrpr "github.com/OffchainLabs/prysm/v7/cache/lru"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	xmsstest "github.com/OffchainLabs/prysm/v7/crypto/xmss/testing"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
)

type izarSlashingGossip struct {
	s     *Service
	p     *p2ptest.TestP2P
	chain *izarHeadChain
	pool  *slashings.Pool
	st    state.BeaconState
	key   xmsstest.Key
	slot  primitives.Slot
}

// The clock and the head state are at the upgrade slot and every validator holds the same key.
func newIzarSlashingGossip(t *testing.T) *izarSlashingGossip {
	cfg := izarGossipConfig(t)
	g := &izarSlashingGossip{
		p:    p2ptest.NewTestP2P(t),
		pool: slashings.NewPool(),
		key:  xmsstest.NewKey(t, 1),
		slot: primitives.Slot(cfg.IzarForkEpoch) * cfg.SlotsPerEpoch,
	}
	g.st = izarProposerState(t, g.slot, g.key.Pubkey)
	g.chain = &izarHeadChain{ChainService: &mockChain.ChainService{
		State:          g.st,
		Genesis:        izarGossipGenesis(t, g.slot),
		ValidatorsRoot: [32]byte{'A'},
		Root:           bytes.Repeat([]byte{'h'}, fieldparams.RootLength),
	}}
	g.s = &Service{
		seenProposerSlashingCache: lruwrpr.New(10),
		cfg: &config{
			p2p:               g.p,
			chain:             g.chain,
			clock:             startup.NewClock(g.chain.Genesis, g.chain.ValidatorsRoot),
			initialSync:       &mockSync.Sync{},
			operationNotifier: g.chain.OperationNotifier(),
			slashingPool:      g.pool,
		},
	}
	return g
}

func (g *izarSlashingGossip) header(t *testing.T, signer xmsstest.Key, index primitives.ValidatorIndex, body byte) *ethpb.SignedBeaconBlockHeaderIzar {
	header := &ethpb.BeaconBlockHeader{
		Slot:          g.slot,
		ProposerIndex: index,
		ParentRoot:    make([]byte, fieldparams.RootLength),
		StateRoot:     make([]byte, fieldparams.RootLength),
		BodyRoot:      bytes.Repeat([]byte{body}, fieldparams.RootLength),
	}
	domain, err := signing.Domain(g.st.Fork(), slots.ToEpoch(g.slot), params.BeaconConfig().DomainBeaconProposer, g.st.GenesisValidatorsRoot())
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRoot(header, domain)
	require.NoError(t, err)
	return &ethpb.SignedBeaconBlockHeaderIzar{Header: header, Signature: signer.Sign(t, signingRoot)}
}

func (g *izarSlashingGossip) slashing(t *testing.T, index primitives.ValidatorIndex) *ethpb.ProposerSlashingIzar {
	return &ethpb.ProposerSlashingIzar{Header_1: g.header(t, g.key, index, 1), Header_2: g.header(t, g.key, index, 2)}
}

func (g *izarSlashingGossip) message(t *testing.T, slashing *ethpb.ProposerSlashingIzar) *pubsub.Message {
	return izarGossipPubsub(t, g.p, p2p.ProposerSlashingSubnetTopicFormat, params.BeaconConfig().IzarForkEpoch, slashing)
}

func TestValidateProposerSlashing_Izar(t *testing.T) {
	t.Run("accepts two signed headers of one slot", func(t *testing.T) {
		g := newIzarSlashingGossip(t)
		events := make(chan *feed.Event, 1)
		defer g.s.cfg.operationNotifier.OperationFeed().Subscribe(events).Unsubscribe()
		slashing := g.slashing(t, 1)
		msg := g.message(t, slashing)

		res, err := g.s.validateProposerSlashing(t.Context(), "", msg)
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationAccept, res)
		got, ok := msg.ValidatorData.(*ethpb.ProposerSlashingIzar)
		require.Equal(t, true, ok)
		require.DeepSSZEqual(t, slashing, got)
		require.Equal(t, 0, len(g.chain.checkpoints))
		select {
		case <-events:
			t.Fatal("the event feed got an Izar proposer slashing")
		case <-time.After(100 * time.Millisecond):
		}
	})

	t.Run("uses the upgraded state when the head is from before the upgrade", func(t *testing.T) {
		g := newIzarSlashingGossip(t)
		before, err := util.NewBeaconStateElectra()
		require.NoError(t, err)
		require.NoError(t, before.SetSlot(g.slot-1))
		g.chain.State, g.chain.target = before, g.st

		res, err := g.s.validateProposerSlashing(t.Context(), "", g.message(t, g.slashing(t, 1)))
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationAccept, res)
		require.DeepEqual(t, []*ethpb.Checkpoint{{Epoch: params.BeaconConfig().IzarForkEpoch, Root: g.chain.Root}}, g.chain.checkpoints)
	})

	for _, tt := range []struct {
		name     string
		slashing func(t *testing.T, g *izarSlashingGossip) *ethpb.ProposerSlashingIzar
		want     pubsub.ValidationResult
		err      string
	}{
		{
			name: "ignores a proposer with a slashing seen before",
			slashing: func(t *testing.T, g *izarSlashingGossip) *ethpb.ProposerSlashingIzar {
				g.s.setProposerSlashingIndexSeen(1)
				return g.slashing(t, 1)
			},
			want: pubsub.ValidationIgnore,
		},
		{
			name: "rejects an unknown proposer",
			slashing: func(t *testing.T, g *izarSlashingGossip) *ethpb.ProposerSlashingIzar {
				return g.slashing(t, primitives.ValidatorIndex(g.st.NumValidators()))
			},
			want: pubsub.ValidationReject,
			err:  "out of bounds",
		},
		{
			name: "ignores a proposer slashed before",
			slashing: func(t *testing.T, g *izarSlashingGossip) *ethpb.ProposerSlashingIzar {
				val, err := g.st.ValidatorAtIndex(1)
				require.NoError(t, err)
				val.Slashed = true
				require.NoError(t, g.st.UpdateValidatorAtIndex(1, val))
				return g.slashing(t, 1)
			},
			want: pubsub.ValidationIgnore,
			err:  "proposer is already slashed: 1",
		},
		{
			name: "rejects the same header twice",
			slashing: func(t *testing.T, g *izarSlashingGossip) *ethpb.ProposerSlashingIzar {
				header := g.header(t, g.key, 1, 1)
				return &ethpb.ProposerSlashingIzar{Header_1: header, Header_2: header}
			},
			want: pubsub.ValidationReject,
			err:  "expected slashing headers to differ",
		},
		{
			name: "rejects a header signed by another key",
			slashing: func(t *testing.T, g *izarSlashingGossip) *ethpb.ProposerSlashingIzar {
				return &ethpb.ProposerSlashingIzar{Header_1: g.header(t, g.key, 1, 1), Header_2: g.header(t, xmsstest.NewKey(t, 2), 1, 2)}
			},
			want: pubsub.ValidationReject,
			err:  "could not verify beacon block header",
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newIzarSlashingGossip(t)
			msg := g.message(t, tt.slashing(t, g))

			res, err := g.s.validateProposerSlashing(t.Context(), "", msg)
			require.Equal(t, tt.want, res)
			if tt.err == "" {
				require.NoError(t, err)
			} else {
				require.ErrorContains(t, tt.err, err)
			}
			require.Equal(t, true, msg.ValidatorData == nil)
		})
	}

	t.Run("rejects a missing header", func(t *testing.T) {
		g := newIzarSlashingGossip(t)
		for _, slashing := range []*ethpb.ProposerSlashingIzar{
			{Header_2: g.header(t, g.key, 1, 2)},
			{Header_1: g.header(t, g.key, 1, 1)},
			{Header_1: &ethpb.SignedBeaconBlockHeaderIzar{}, Header_2: g.header(t, g.key, 1, 2)},
			{Header_1: g.header(t, g.key, 1, 1), Header_2: &ethpb.SignedBeaconBlockHeaderIzar{}},
		} {
			res, err := g.s.validateProposerSlashingIzar(t.Context(), &pubsub.Message{}, slashing)
			require.ErrorIs(t, err, errNilMessage)
			require.Equal(t, pubsub.ValidationReject, res)
		}
	})
}

func TestProposerSlashingSubscriber_Izar(t *testing.T) {
	t.Run("marks the proposer seen and pools the slashing", func(t *testing.T) {
		g := newIzarSlashingGossip(t)
		slashing := g.slashing(t, 1)

		require.NoError(t, g.s.proposerSlashingSubscriber(t.Context(), slashing))
		require.Equal(t, true, g.s.hasSeenProposerSlashingIndex(1))
		require.DeepEqual(t, []*ethpb.ProposerSlashingIzar{slashing}, g.pool.PendingProposerSlashingsIzar(t.Context(), g.st, true))
		require.Equal(t, 0, len(g.pool.PendingProposerSlashings(t.Context(), g.st, true)))
	})

	t.Run("pools against the upgraded state when the head is from before the upgrade", func(t *testing.T) {
		g := newIzarSlashingGossip(t)
		before, err := util.NewBeaconStateElectra()
		require.NoError(t, err)
		require.NoError(t, before.SetSlot(g.slot-1))
		g.chain.State, g.chain.target = before, g.st

		require.NoError(t, g.s.proposerSlashingSubscriber(t.Context(), g.slashing(t, 1)))
		require.Equal(t, 1, len(g.pool.PendingProposerSlashingsIzar(t.Context(), g.st, true)))
	})

	t.Run("skips a slashing with a missing header", func(t *testing.T) {
		g := newIzarSlashingGossip(t)
		require.NoError(t, g.s.proposerSlashingSubscriber(t.Context(), &ethpb.ProposerSlashingIzar{Header_1: g.header(t, g.key, 1, 1)}))
		require.Equal(t, false, g.s.hasSeenProposerSlashingIndex(1))
		require.Equal(t, 0, len(g.pool.PendingProposerSlashingsIzar(t.Context(), g.st, true)))
	})

	t.Run("reports a slashing the pool refuses", func(t *testing.T) {
		g := newIzarSlashingGossip(t)
		require.NoError(t, g.s.proposerSlashingSubscriber(t.Context(), g.slashing(t, 1)))
		err := g.s.proposerSlashingSubscriber(t.Context(), g.slashing(t, 1))
		require.ErrorContains(t, "could not insert proposer slashing into pool", err)
	})
}

func (g *izarSlashingGossip) block(t *testing.T, signer xmsstest.Key, index primitives.ValidatorIndex, graffiti byte) interfaces.ReadOnlySignedBeaconBlock {
	blk := util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{Block: &ethpb.BeaconBlockIzar{Slot: g.slot, ProposerIndex: index}})
	blk.Block.Body.Graffiti = bytes.Repeat([]byte{graffiti}, fieldparams.RootLength)
	domain, err := signing.Domain(g.st.Fork(), slots.ToEpoch(g.slot), params.BeaconConfig().DomainBeaconProposer, g.st.GenesisValidatorsRoot())
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRoot(blk.Block, domain)
	require.NoError(t, err)
	blk.Signature = signer.Sign(t, signingRoot)
	signed, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	return signed
}

func TestDetectAndBroadcastEquivocation_Izar(t *testing.T) {
	t.Run("a second block of the head proposer becomes a pooled and broadcast slashing", func(t *testing.T) {
		g := newIzarSlashingGossip(t)
		head, second := g.block(t, g.key, 1, 1), g.block(t, g.key, 1, 2)
		g.chain.Block = head

		require.NoError(t, g.s.detectAndBroadcastEquivocation(t.Context(), second, time.Now()))
		require.Equal(t, true, g.p.BroadcastCalled.Load())
		pending := g.pool.PendingProposerSlashingsIzar(t.Context(), g.st, true)
		require.Equal(t, 1, len(pending))
		secondHeader, err := interfaces.BeaconBlockHeaderFromBlockInterface(second.Block())
		require.NoError(t, err)
		headHeader, err := interfaces.BeaconBlockHeaderFromBlockInterface(head.Block())
		require.NoError(t, err)
		require.DeepSSZEqual(t, &ethpb.ProposerSlashingIzar{
			Header_1: &ethpb.SignedBeaconBlockHeaderIzar{Header: secondHeader, Signature: second.XMSSSignature()},
			Header_2: &ethpb.SignedBeaconBlockHeaderIzar{Header: headHeader, Signature: head.XMSSSignature()},
		}, pending[0])
	})

	t.Run("the slashing is pooled and kept off gossip when broadcasts are disabled", func(t *testing.T) {
		g := newIzarSlashingGossip(t)
		resetCfg := features.InitWithReset(&features.Flags{DisableBroadcastSlashings: true})
		defer resetCfg()
		g.chain.Block = g.block(t, g.key, 1, 1)

		require.NoError(t, g.s.detectAndBroadcastEquivocation(t.Context(), g.block(t, g.key, 1, 2), time.Now()))
		require.Equal(t, false, g.p.BroadcastCalled.Load())
		require.Equal(t, 1, len(g.pool.PendingProposerSlashingsIzar(t.Context(), g.st, true)))
	})

	for _, tt := range []struct {
		name   string
		second func(t *testing.T, g *izarSlashingGossip) interfaces.ReadOnlySignedBeaconBlock
		err    error
	}{
		{
			name: "the head block again",
			second: func(t *testing.T, g *izarSlashingGossip) interfaces.ReadOnlySignedBeaconBlock {
				return g.chain.Block
			},
		},
		{
			name: "a block of another proposer",
			second: func(t *testing.T, g *izarSlashingGossip) interfaces.ReadOnlySignedBeaconBlock {
				return g.block(t, g.key, 2, 2)
			},
		},
		{
			name: "a second block signed by another key",
			second: func(t *testing.T, g *izarSlashingGossip) interfaces.ReadOnlySignedBeaconBlock {
				return g.block(t, xmsstest.NewKey(t, 2), 1, 2)
			},
			err: ErrSlashingSignatureFailure,
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newIzarSlashingGossip(t)
			g.chain.Block = g.block(t, g.key, 1, 1)

			err := g.s.detectAndBroadcastEquivocation(t.Context(), tt.second(t, g), time.Now())
			if tt.err == nil {
				require.NoError(t, err)
			} else {
				require.ErrorIs(t, err, tt.err)
			}
			require.Equal(t, false, g.p.BroadcastCalled.Load())
			require.Equal(t, 0, len(g.pool.PendingProposerSlashingsIzar(t.Context(), g.st, true)))
		})
	}
}
