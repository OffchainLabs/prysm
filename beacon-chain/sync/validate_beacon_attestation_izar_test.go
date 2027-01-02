package sync

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	mockChain "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations/izarpool"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	lruwrpr "github.com/OffchainLabs/prysm/v7/cache/lru"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	xmsstest "github.com/OffchainLabs/prysm/v7/crypto/xmss/testing"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
)

const izarGossipValidators = 64

func izarGossipConfig(t *testing.T) *params.BeaconChainConfig {
	params.SetupTestConfigCleanup(t)
	cfg := params.MainnetConfig()
	cfg.FuluForkEpoch = cfg.ElectraForkEpoch + 4096*2
	cfg.GloasForkEpoch = cfg.FuluForkEpoch + 8
	cfg.HezeForkEpoch = cfg.GloasForkEpoch + 8
	cfg.IzarForkEpoch = cfg.HezeForkEpoch + 8
	params.OverrideBeaconConfig(cfg)
	return params.BeaconConfig()
}

func izarGossipGenesis(t *testing.T, currentSlot primitives.Slot) time.Time {
	base := time.Unix(0, 0)
	start, err := slots.StartTime(base, currentSlot)
	require.NoError(t, err)
	return time.Now().Add(-start.Sub(base)).Add(-time.Second)
}

type izarAttestationGossip struct {
	s     *Service
	p     *p2ptest.TestP2P
	chain *mockChain.ChainService
	pool  *izarpool.Pool
	st    state.BeaconState
	key   xmsstest.Key
	slot  primitives.Slot
	root  [32]byte
}

// The clock is at the second slot of the upgrade epoch and every validator holds the same key.
func newIzarAttestationGossip(t *testing.T) *izarAttestationGossip {
	helpers.ClearCache()
	cfg := izarGossipConfig(t)
	fork := cfg.IzarForkEpoch
	slot := primitives.Slot(fork)*cfg.SlotsPerEpoch + 1
	key := xmsstest.NewKey(t, 1)

	everyone := make([]primitives.ValidatorIndex, izarGossipValidators)
	for i := range everyone {
		everyone[i] = primitives.ValidatorIndex(i)
	}
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(izarGossipValidators, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = slot
		for _, v := range s.Validators {
			v.PublicKey = key.Pubkey
		}
		for _, epoch := range []primitives.Epoch{fork - 1, fork} {
			s.AttestingSets[epoch%primitives.Epoch(len(s.AttestingSets))] = &ethpb.AttestingSet{Epoch: epoch, Core: everyone}
		}
		return nil
	})
	require.NoError(t, err)

	p := p2ptest.NewTestP2P(t)
	db := dbtest.SetupDB(t)
	blk := util.NewBeaconBlock()
	blk.Block.Slot = slot
	util.SaveBlock(t, t.Context(), db, blk)
	root, err := blk.Block.HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveStateSummary(t.Context(), &ethpb.StateSummary{Slot: slot, Root: root[:]}))

	chain := &mockChain.ChainService{
		Genesis:          izarGossipGenesis(t, slot),
		ValidatorsRoot:   [32]byte{'A'},
		ValidAttestation: true,
		DB:               db,
		State:            st,
		BlockSlot:        slot,
	}
	pool := izarpool.New()
	ctx, cancel := context.WithCancel(t.Context())
	t.Cleanup(cancel)
	s := &Service{
		ctx: ctx,
		cfg: &config{
			initialSync: &mockSync.Sync{IsSyncing: false},
			p2p:         p,
			beaconDB:    db,
			chain:       chain,
			clock:       startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
			izarAttPool: pool,
		},
		blkRootToPendingAtts:             make(map[[32]byte][]any),
		seenUnAggregatedAttestationCache: lruwrpr.New(10),
	}
	require.Equal(t, slot, s.cfg.clock.CurrentSlot())
	s.initCaches()
	return &izarAttestationGossip{s: s, p: p, chain: chain, pool: pool, st: st, key: key, slot: slot, root: root}
}

func (g *izarAttestationGossip) attestation(t *testing.T, slot primitives.Slot, signer xmsstest.Key) *ethpb.SingleAttestationIzar {
	committee, err := helpers.BeaconCommitteeFromState(t.Context(), g.st, slot, 0)
	require.NoError(t, err)
	data := &ethpb.AttestationData{
		Slot:            slot,
		BeaconBlockRoot: g.root[:],
		Source:          &ethpb.Checkpoint{Root: make([]byte, 32)},
		Target:          &ethpb.Checkpoint{Epoch: slots.ToEpoch(slot), Root: g.root[:]},
	}
	domain, err := signing.Domain(g.st.Fork(), data.Target.Epoch, params.BeaconConfig().DomainBeaconAttester, g.st.GenesisValidatorsRoot())
	require.NoError(t, err)
	signingRoot, err := signing.ComputeSigningRoot(data, domain)
	require.NoError(t, err)
	return &ethpb.SingleAttestationIzar{AttesterIndex: committee[0], Data: data, Signature: signer.Sign(t, signingRoot)}
}

func (g *izarAttestationGossip) message(t *testing.T, att *ethpb.SingleAttestationIzar) *pubsub.Message {
	buf := new(bytes.Buffer)
	_, err := g.p.Encoding().EncodeGossip(buf, att)
	require.NoError(t, err)
	topic := fmt.Sprintf("/eth2/%x/beacon_attestation_0", g.s.currentForkDigest()) + g.p.Encoding().ProtocolSuffix()
	return &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}
}

func TestValidateCommitteeIndexBeaconAttestation_Izar(t *testing.T) {
	t.Run("accepts a signed vote once per target epoch", func(t *testing.T) {
		g := newIzarAttestationGossip(t)
		att := g.attestation(t, g.slot, g.key)
		msg := g.message(t, att)

		res, err := g.s.validateCommitteeIndexBeaconAttestation(t.Context(), "", msg)
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationAccept, res)
		got, ok := msg.ValidatorData.(*ethpb.SingleAttestationIzar)
		require.Equal(t, true, ok)
		require.DeepEqual(t, att, got)
		require.Equal(t, true, g.s.hasSeenUnaggregatedAtt(izarAttCacheKey(att)))

		res, err = g.s.validateCommitteeIndexBeaconAttestation(t.Context(), "", g.message(t, att))
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationIgnore, res)
	})

	t.Run("ignores a target epoch before the upgrade", func(t *testing.T) {
		g := newIzarAttestationGossip(t)
		msg := g.message(t, g.attestation(t, g.slot-2, g.key))

		res, err := g.s.validateCommitteeIndexBeaconAttestation(t.Context(), "", msg)
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationIgnore, res)
		require.Equal(t, nil, msg.ValidatorData)
	})

	t.Run("ignores a vote for a block whose state dropped the attesting set", func(t *testing.T) {
		g := newIzarAttestationGossip(t)
		g.chain.BlockSlot = g.slot + 2*params.BeaconConfig().SlotsPerEpoch
		msg := g.message(t, g.attestation(t, g.slot, g.key))

		res, err := g.s.validateCommitteeIndexBeaconAttestation(t.Context(), "", msg)
		require.NoError(t, err)
		require.Equal(t, pubsub.ValidationIgnore, res)
		require.Equal(t, nil, msg.ValidatorData)
	})

	t.Run("rejects a signature by another key", func(t *testing.T) {
		g := newIzarAttestationGossip(t)
		att := g.attestation(t, g.slot, xmsstest.NewKey(t, 2))
		msg := g.message(t, att)

		res, err := g.s.validateCommitteeIndexBeaconAttestation(t.Context(), "", msg)
		require.NotNil(t, err)
		require.Equal(t, pubsub.ValidationReject, res)
		require.Equal(t, false, g.s.hasSeenUnaggregatedAtt(izarAttCacheKey(att)))
	})

	t.Run("rejects an attester outside the committee", func(t *testing.T) {
		g := newIzarAttestationGossip(t)
		att := g.attestation(t, g.slot, g.key)
		committee, err := helpers.BeaconCommitteeFromState(t.Context(), g.st, g.slot, 0)
		require.NoError(t, err)
		for att.AttesterIndex = 0; ; att.AttesterIndex++ {
			inCommittee := false
			for _, member := range committee {
				inCommittee = inCommittee || member == att.AttesterIndex
			}
			if !inCommittee {
				break
			}
		}

		res, err := g.s.validateCommitteeIndexBeaconAttestation(t.Context(), "", g.message(t, att))
		require.NotNil(t, err)
		require.Equal(t, pubsub.ValidationReject, res)
	})
}

func TestIzarAttCacheKey(t *testing.T) {
	att := func(slot primitives.Slot, target primitives.Epoch, attester primitives.ValidatorIndex) ethpb.Att {
		return &ethpb.SingleAttestationIzar{
			AttesterIndex: attester,
			Data:          &ethpb.AttestationData{Slot: slot, Target: &ethpb.Checkpoint{Epoch: target}},
		}
	}
	key := izarAttCacheKey(att(65, 2, 7))
	require.Equal(t, key, izarAttCacheKey(att(70, 2, 7)))
	require.NotEqual(t, key, izarAttCacheKey(att(65, 3, 7)))
	require.NotEqual(t, key, izarAttCacheKey(att(65, 2, 8)))
	require.NotEqual(t, key, izarAttCacheKey(att(65, 7, 2)))

	generated, err := generateUnaggregatedAttCacheKey(att(65, 2, 7))
	require.NoError(t, err)
	require.Equal(t, key, generated)
}

func TestBlockStateHoldsAttestingSet(t *testing.T) {
	slotsPerEpoch := params.BeaconConfig().SlotsPerEpoch
	chain := &mockChain.ChainService{}
	s := &Service{cfg: &config{chain: chain}}
	for _, tt := range []struct {
		name      string
		blockSlot primitives.Slot
		want      bool
	}{
		{"block in the target epoch", 5 * slotsPerEpoch, true},
		{"block at the end of the next epoch", 7*slotsPerEpoch - 1, true},
		{"block two epochs after the target", 7 * slotsPerEpoch, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			chain.BlockSlot = tt.blockSlot
			require.Equal(t, tt.want, s.blockStateHoldsAttestingSet([32]byte{1}, 5))
		})
	}
	chain.BlockSlot = 5 * slotsPerEpoch
	chain.RecentBlockSlotErr = fmt.Errorf("unknown block")
	require.Equal(t, false, s.blockStateHoldsAttestingSet([32]byte{1}, 5))
}

func TestProcessPendingAttestationIzar(t *testing.T) {
	t.Run("pools and broadcasts a signed vote", func(t *testing.T) {
		g := newIzarAttestationGossip(t)
		att := g.attestation(t, g.slot, g.key)

		g.s.processPendingAttestationIzar(t.Context(), att, g.st)
		require.DeepEqual(t, []*ethpb.SingleAttestationIzar{att}, g.pool.Pending())
		require.Equal(t, true, g.s.hasSeenUnaggregatedAtt(izarAttCacheKey(att)))
		require.Equal(t, true, g.p.BroadcastCalled.Load())
	})

	t.Run("the pending queue hands the vote over", func(t *testing.T) {
		g := newIzarAttestationGossip(t)
		att := g.attestation(t, g.slot, g.key)

		g.s.processAttestations(t.Context(), []any{att})
		require.DeepEqual(t, []*ethpb.SingleAttestationIzar{att}, g.pool.Pending())
	})

	for _, tt := range []struct {
		name  string
		setup func(g *izarAttestationGossip, att *ethpb.SingleAttestationIzar)
	}{
		{"drops a vote seen before", func(g *izarAttestationGossip, att *ethpb.SingleAttestationIzar) {
			g.s.setSeenUnaggregatedAtt(izarAttCacheKey(att))
		}},
		{"drops a vote for a block whose state dropped the attesting set", func(g *izarAttestationGossip, _ *ethpb.SingleAttestationIzar) {
			g.chain.BlockSlot = g.slot + 2*params.BeaconConfig().SlotsPerEpoch
		}},
		{"drops a signature by another key", func(_ *izarAttestationGossip, att *ethpb.SingleAttestationIzar) {
			att.Signature[0] ^= 0xff
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			g := newIzarAttestationGossip(t)
			att := g.attestation(t, g.slot, g.key)
			tt.setup(g, att)

			g.s.processPendingAttestationIzar(t.Context(), att, g.st)
			require.Equal(t, 0, len(g.pool.Pending()))
			require.Equal(t, false, g.p.BroadcastCalled.Load())
		})
	}
}

func TestCommitteeIndexBeaconAttestationSubscriber_Izar(t *testing.T) {
	g := newIzarAttestationGossip(t)
	att := g.attestation(t, g.slot, g.key)

	require.NoError(t, g.s.committeeIndexBeaconAttestationSubscriber(t.Context(), att))
	require.DeepEqual(t, []*ethpb.SingleAttestationIzar{att}, g.pool.Pending())
}
