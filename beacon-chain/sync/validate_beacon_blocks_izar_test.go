package sync

import (
	"bytes"
	"context"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/async/event"
	mockChain "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	dbtest "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/p2p"
	p2ptest "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/startup"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	lruwrpr "github.com/OffchainLabs/prysm/v7/cache/lru"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	xmsstest "github.com/OffchainLabs/prysm/v7/crypto/xmss/testing"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	pubsubpb "github.com/libp2p/go-libp2p-pubsub/pb"
	gcache "github.com/patrickmn/go-cache"
)

func izarBlockAttestation(attesters, signatures int) *ethpb.AttestationIzar {
	bits := bitfield.NewBitlist(uint64(attesters) + 1)
	for i := range attesters {
		bits.SetBitAt(uint64(i), true)
	}
	sigs := make([][]byte, signatures)
	for i := range sigs {
		sigs[i] = make([]byte, fieldparams.XMSSSignatureLength)
	}
	return &ethpb.AttestationIzar{
		AggregationBits: bits,
		Data: &ethpb.AttestationData{
			BeaconBlockRoot: make([]byte, fieldparams.RootLength),
			Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
			Target:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
		},
		Signatures:    sigs,
		CommitteeBits: bitfield.NewBitvector64(),
	}
}

func TestValidateAttestationSignatureCounts(t *testing.T) {
	limit := int(params.BeaconConfig().MaxAttestationSignaturesPerBlock)
	for _, tt := range []struct {
		name string
		atts []ethpb.Att
		err  string
	}{
		{name: "no attestations"},
		{name: "one signature per attester", atts: []ethpb.Att{izarBlockAttestation(2, 2), izarBlockAttestation(3, 3)}},
		{name: "as many signatures as a block can hold", atts: []ethpb.Att{izarBlockAttestation(limit-1, limit-1), izarBlockAttestation(1, 1)}},
		{name: "one signature over the block limit", atts: []ethpb.Att{izarBlockAttestation(limit, limit), izarBlockAttestation(1, 1)}, err: "the limit is"},
		{name: "a signature short", atts: []ethpb.Att{izarBlockAttestation(2, 2), izarBlockAttestation(3, 2)}, err: "2 signatures for 3 attesters"},
		{name: "a signature extra", atts: []ethpb.Att{izarBlockAttestation(2, 3)}, err: "3 signatures for 2 attesters"},
		{name: "an attestation from before the upgrade", atts: []ethpb.Att{&ethpb.AttestationElectra{AggregationBits: bitfield.NewBitlist(1)}}, err: "unexpected attestation type"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			err := validateAttestationSignatureCounts(tt.atts)
			if tt.err == "" {
				require.NoError(t, err)
				return
			}
			require.ErrorContains(t, tt.err, err)
		})
	}
}

func TestValidateBeaconBlockPubSub_IzarSignatureCounts(t *testing.T) {
	cfg := izarGossipConfig(t)
	slot := primitives.Slot(cfg.IzarForkEpoch)*cfg.SlotsPerEpoch + 1

	for _, tt := range []struct {
		name string
		att  *ethpb.AttestationIzar
		want pubsub.ValidationResult
		err  string
	}{
		{name: "one signature per attester", att: izarBlockAttestation(2, 2), want: pubsub.ValidationIgnore},
		{name: "a signature short", att: izarBlockAttestation(2, 1), want: pubsub.ValidationReject, err: "1 signatures for 2 attesters"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			p := p2ptest.NewTestP2P(t)
			chain := &mockChain.ChainService{Genesis: izarGossipGenesis(t, slot)}
			s := &Service{
				cfg: &config{
					p2p:               p,
					beaconDB:          dbtest.SetupDB(t),
					initialSync:       &mockSync.Sync{IsSyncing: false},
					chain:             chain,
					clock:             startup.NewClock(chain.Genesis, chain.ValidatorsRoot),
					blockNotifier:     chain.BlockNotifier(),
					operationNotifier: chain.OperationNotifier(),
				},
				chainStarted:        &atomic.Bool{},
				seenBlockCache:      lruwrpr.New(10),
				badBlockCache:       lruwrpr.New(10),
				slotToPendingBlocks: gcache.New(time.Second, 2*time.Second),
				seenPendingBlocks:   make(map[[32]byte]parentLink),
			}

			// A far future slot makes a block that passes the count checks stop at the slot time IGNORE.
			blk := util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{Block: &ethpb.BeaconBlockIzar{Slot: slot + 1000}})
			blk.Block.Body.Attestations = []*ethpb.AttestationIzar{tt.att}
			buf := new(bytes.Buffer)
			_, err := p.Encoding().EncodeGossip(buf, blk)
			require.NoError(t, err)
			topic := p2p.GossipTypeMapping[reflect.TypeFor[*ethpb.SignedBeaconBlock]()]
			topic = s.addDigestToTopic(topic, s.currentForkDigest())
			msg := &pubsub.Message{Message: &pubsubpb.Message{Data: buf.Bytes(), Topic: &topic}}

			headers := make(chan *ethpb.SignedBeaconBlockHeader, 1)
			s.slasherEnabled = true
			s.cfg.slasherBlockHeadersFeed = new(event.Feed)
			defer s.cfg.slasherBlockHeadersFeed.Subscribe(headers).Unsubscribe()

			res, err := s.validateBeaconBlockPubSub(t.Context(), "", msg)
			require.Equal(t, tt.want, res)
			if tt.err != "" {
				require.ErrorContains(t, tt.err, err)
				return
			}
			require.NoError(t, err)
			select {
			case <-headers:
				t.Fatal("the slasher got a BLS header of an Izar block")
			case <-time.After(100 * time.Millisecond):
			}
		})
	}
}

type izarHeadChain struct {
	*mockChain.ChainService
	target      state.ReadOnlyBeaconState
	checkpoints []*ethpb.Checkpoint
}

func (c *izarHeadChain) AttestationTargetState(_ context.Context, cp *ethpb.Checkpoint) (state.ReadOnlyBeaconState, error) {
	c.checkpoints = append(c.checkpoints, cp)
	return c.target, nil
}

func izarProposerState(t *testing.T, slot primitives.Slot, pubkey []byte) state.BeaconState {
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(8, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = slot
		for _, v := range s.Validators {
			v.PublicKey = pubkey
		}
		return nil
	})
	require.NoError(t, err)
	return st
}

func TestHeadStateIzar(t *testing.T) {
	cfg := izarGossipConfig(t)
	forkSlot := primitives.Slot(cfg.IzarForkEpoch) * cfg.SlotsPerEpoch
	headRoot := [32]byte{'h', 'e', 'a', 'd'}
	upgraded := izarProposerState(t, forkSlot, make([]byte, fieldparams.XMSSPubkeyLength))

	t.Run("a head from before the upgrade is processed to the fork epoch", func(t *testing.T) {
		before, err := util.NewBeaconStateElectra()
		require.NoError(t, err)
		require.NoError(t, before.SetSlot(forkSlot-1))
		chain := &izarHeadChain{ChainService: &mockChain.ChainService{State: before, Root: headRoot[:]}, target: upgraded}
		s := &Service{cfg: &config{chain: chain}}

		got, err := s.headStateIzar(t.Context())
		require.NoError(t, err)
		require.Equal(t, state.ReadOnlyBeaconState(upgraded), got)
		require.DeepEqual(t, []*ethpb.Checkpoint{{Epoch: cfg.IzarForkEpoch, Root: headRoot[:]}}, chain.checkpoints)
	})

	t.Run("a head at the upgrade is used as it is", func(t *testing.T) {
		chain := &izarHeadChain{ChainService: &mockChain.ChainService{State: upgraded, Root: headRoot[:]}}
		s := &Service{cfg: &config{chain: chain}}

		got, err := s.headStateIzar(t.Context())
		require.NoError(t, err)
		require.Equal(t, state.ReadOnlyBeaconState(upgraded), got)
		require.Equal(t, 0, len(chain.checkpoints))
	})
}

func TestVerifyPendingBlockSignature_IzarBlockOnHeadBeforeTheUpgrade(t *testing.T) {
	cfg := izarGossipConfig(t)
	epoch := cfg.IzarForkEpoch
	forkSlot := primitives.Slot(epoch) * cfg.SlotsPerEpoch
	key := xmsstest.NewKey(t, 1)
	upgraded := izarProposerState(t, forkSlot, key.Pubkey)
	before, err := util.NewBeaconStateElectra()
	require.NoError(t, err)
	require.NoError(t, before.SetSlot(forkSlot-1))

	for _, tt := range []struct {
		name   string
		signer xmsstest.Key
		want   pubsub.ValidationResult
	}{
		{"signed by the proposer", key, pubsub.ValidationAccept},
		{"signed by another key", xmsstest.NewKey(t, 2), pubsub.ValidationReject},
	} {
		t.Run(tt.name, func(t *testing.T) {
			chain := &izarHeadChain{ChainService: &mockChain.ChainService{State: before}, target: upgraded}
			s := &Service{cfg: &config{chain: chain, p2p: p2ptest.NewTestP2P(t)}}

			blk := util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{Block: &ethpb.BeaconBlockIzar{Slot: forkSlot + 1, ProposerIndex: 3}})
			fork, err := params.Fork(epoch)
			require.NoError(t, err)
			domain, err := signing.Domain(fork, epoch, cfg.DomainBeaconProposer, upgraded.GenesisValidatorsRoot())
			require.NoError(t, err)
			signingRoot, err := signing.ComputeSigningRoot(blk.Block, domain)
			require.NoError(t, err)
			blk.Signature = tt.signer.Sign(t, signingRoot)
			signed, err := blocks.NewSignedBeaconBlock(blk)
			require.NoError(t, err)
			root, err := blk.Block.HashTreeRoot()
			require.NoError(t, err)

			res, err := s.verifyPendingBlockSignature(t.Context(), "", signed, root)
			require.Equal(t, tt.want, res)
			require.Equal(t, tt.want == pubsub.ValidationAccept, err == nil)
			require.Equal(t, 1, len(chain.checkpoints))
		})
	}
}
