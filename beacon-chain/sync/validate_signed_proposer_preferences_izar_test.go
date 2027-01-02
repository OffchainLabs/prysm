package sync

import (
	"bytes"
	"testing"

	mockChain "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
)

var izarPreferencesDependentRoot = [32]byte{0x0d}

func izarProposerPreferences(slot primitives.Slot) *ethpb.ProposerPreferences {
	return &ethpb.ProposerPreferences{
		DependentRoot:  izarPreferencesDependentRoot[:],
		ProposalSlot:   slot,
		ValidatorIndex: 3,
		FeeRecipient:   bytes.Repeat([]byte{0x01}, 20),
		TargetGasLimit: 30_000_000,
	}
}

func izarSignedProposerPreferences(slot primitives.Slot) *ethpb.SignedProposerPreferencesIzar {
	return &ethpb.SignedProposerPreferencesIzar{
		Message:   izarProposerPreferences(slot),
		Signature: bytes.Repeat([]byte{0x02}, fieldparams.XMSSSignatureLength),
	}
}

type izarPreferencesGossip struct {
	s        *Service
	p        *p2ptest.TestP2P
	chain    *izarHeadChain
	verifier *mockSignedProposerPreferencesVerifier
}

func newIzarPreferencesGossip(t *testing.T, currentSlot primitives.Slot, head, upgraded state.BeaconState) *izarPreferencesGossip {
	p := p2ptest.NewTestP2P(t)
	chain := &izarHeadChain{
		ChainService: &mockChain.ChainService{
			Genesis:         izarGossipGenesis(t, currentSlot),
			ValidatorsRoot:  [32]byte{'A'},
			State:           head,
			Root:            bytes.Repeat([]byte{0x0e}, 32),
			TargetRoot:      izarPreferencesDependentRoot,
			ForkchoiceRoots: map[[32]byte]bool{izarPreferencesDependentRoot: true},
		},
		target: upgraded,
	}
	newVerifier, verifier := capturingSignedProposerPreferencesVerifier(mockSignedProposerPreferencesVerifier{})
	s := &Service{
		proposerPreferencesCache:             cache.NewProposerPreferencesCache(),
		newSignedProposerPreferencesVerifier: newVerifier,
		cfg: &config{
			p2p:         p,
			initialSync: &mockSync.Sync{},
			chain:       chain,
			beaconDB:    dbtest.SetupDB(t),
			clock:       startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
		},
	}
	require.Equal(t, currentSlot, s.cfg.clock.CurrentSlot())
	return &izarPreferencesGossip{s: s, p: p, chain: chain, verifier: verifier}
}

func TestValidateSignedProposerPreferencesGossip_Izar(t *testing.T) {
	cfg := izarGossipConfig(t)
	fork := cfg.IzarForkEpoch
	forkSlot := primitives.Slot(fork) * cfg.SlotsPerEpoch
	nextEpochSlot := forkSlot + cfg.SlotsPerEpoch + 1
	xmssKey := make([]byte, fieldparams.XMSSPubkeyLength)

	t.Run("accepts an Izar message and caches its XMSS signature", func(t *testing.T) {
		g := newIzarPreferencesGossip(t, forkSlot, izarProposerState(t, forkSlot, xmssKey), nil)
		signed := izarSignedProposerPreferences(nextEpochSlot)
		msg := izarGossipPubsub(t, g.p, p2p.SignedProposerPreferencesTopicFormat, fork, signed)

		res, err := g.s.validateSignedProposerPreferencesGossip(t.Context(), "", msg)
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationAccept, res)
		got, ok := msg.ValidatorData.(*ethpb.SignedProposerPreferencesIzar)
		require.Equal(t, true, ok)
		require.DeepEqual(t, signed, got)

		pref, ok := g.s.proposerPreferencesCache.Get(izarPreferencesDependentRoot, nextEpochSlot)
		require.Equal(t, true, ok)
		require.DeepEqual(t, signed.Signature, pref.XMSSSignature)
		require.Equal(t, [fieldparams.BLSSignatureLength]byte{}, pref.Signature)
		require.Equal(t, primitives.ValidatorIndex(3), pref.ValidatorIndex)
		require.Equal(t, uint64(30_000_000), pref.TargetGasLimit)
		require.Equal(t, 0, len(g.chain.checkpoints))
		require.Equal(t, forkSlot, g.verifier.signatureStateSlot)
	})

	t.Run("ignores an Izar message for the upgrade epoch", func(t *testing.T) {
		g := newIzarPreferencesGossip(t, forkSlot, izarProposerState(t, forkSlot, xmssKey), nil)
		for _, slot := range []primitives.Slot{forkSlot + 1, forkSlot + cfg.SlotsPerEpoch - 1} {
			msg := izarGossipPubsub(t, g.p, p2p.SignedProposerPreferencesTopicFormat, fork, izarSignedProposerPreferences(slot))

			res, err := g.s.validateSignedProposerPreferencesGossip(t.Context(), "", msg)
			require.NoError(t, err)
			require.Equal(t, pubsub.ValidationIgnore, res)
			require.Equal(t, false, g.s.proposerPreferencesCache.Has(izarPreferencesDependentRoot, slot))
			require.Equal(t, nil, msg.ValidatorData)
		}
	})

	t.Run("verifies an Izar message against the upgraded head state", func(t *testing.T) {
		before, err := util.NewBeaconStateElectra()
		require.NoError(t, err)
		require.NoError(t, before.SetSlot(forkSlot-1))
		g := newIzarPreferencesGossip(t, forkSlot, before, izarProposerState(t, forkSlot, xmssKey))
		msg := izarGossipPubsub(t, g.p, p2p.SignedProposerPreferencesTopicFormat, fork, izarSignedProposerPreferences(nextEpochSlot))

		res, err := g.s.validateSignedProposerPreferencesGossip(t.Context(), "", msg)
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationAccept, res)
		require.Equal(t, 1, len(g.chain.checkpoints))
		require.Equal(t, fork, g.chain.checkpoints[0].Epoch)
		require.DeepEqual(t, g.chain.Root, g.chain.checkpoints[0].Root)
		require.Equal(t, forkSlot, g.verifier.signatureStateSlot)
	})

	t.Run("a BLS message for the upgrade epoch is verified against the head state", func(t *testing.T) {
		before, err := util.NewBeaconStateElectra()
		require.NoError(t, err)
		headSlot := forkSlot - 2
		require.NoError(t, before.SetSlot(headSlot))
		g := newIzarPreferencesGossip(t, forkSlot-1, before, izarProposerState(t, forkSlot, xmssKey))
		signed := &ethpb.SignedProposerPreferences{
			Message:   izarProposerPreferences(forkSlot + 1),
			Signature: bytes.Repeat([]byte{0x03}, fieldparams.BLSSignatureLength),
		}
		msg := izarGossipPubsub(t, g.p, p2p.SignedProposerPreferencesTopicFormat, fork-1, signed)

		res, err := g.s.validateSignedProposerPreferencesGossip(t.Context(), "", msg)
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationAccept, res)
		require.Equal(t, 0, len(g.chain.checkpoints))
		require.Equal(t, headSlot, g.verifier.signatureStateSlot)

		pref, ok := g.s.proposerPreferencesCache.Get(izarPreferencesDependentRoot, forkSlot+1)
		require.Equal(t, true, ok)
		require.DeepEqual(t, signed.Signature, pref.Signature[:])
		require.Equal(t, 0, len(pref.XMSSSignature))
	})
}

func TestValidateSignedProposerPreferencesGossip_IzarAtGenesis(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.MainnetConfig()
	cfg.AltairForkEpoch, cfg.BellatrixForkEpoch, cfg.CapellaForkEpoch, cfg.DenebForkEpoch = 0, 0, 0, 0
	cfg.ElectraForkEpoch, cfg.FuluForkEpoch, cfg.GloasForkEpoch, cfg.HezeForkEpoch, cfg.IzarForkEpoch = 0, 0, 0, 0, 0
	params.OverrideBeaconConfig(cfg)

	g := newIzarPreferencesGossip(t, 0, izarProposerState(t, 0, make([]byte, fieldparams.XMSSPubkeyLength)), nil)
	msg := izarGossipPubsub(t, g.p, p2p.SignedProposerPreferencesTopicFormat, 0, izarSignedProposerPreferences(5))

	res, err := g.s.validateSignedProposerPreferencesGossip(t.Context(), "", msg)
	require.NoError(t, err)
	require.Equal(t, pubsub.ValidationAccept, res)
	require.Equal(t, true, g.s.proposerPreferencesCache.Has(izarPreferencesDependentRoot, 5))
}

func TestSignedProposerPreferencesSubscriber_Izar(t *testing.T) {
	notifier := &mockChain.MockOperationNotifier{}
	events := make(chan *feed.Event, 2)
	sub := notifier.OperationFeed().Subscribe(events)
	defer sub.Unsubscribe()
	s := &Service{cfg: &config{operationNotifier: notifier}}

	require.NoError(t, s.signedProposerPreferencesSubscriber(t.Context(), izarSignedProposerPreferences(40)))
	require.Equal(t, 0, len(events))

	bls := &ethpb.SignedProposerPreferences{Message: izarProposerPreferences(40), Signature: make([]byte, fieldparams.BLSSignatureLength)}
	require.NoError(t, s.signedProposerPreferencesSubscriber(t.Context(), bls))
	require.Equal(t, 1, len(events))
}
