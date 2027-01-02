package backfill

import (
	"context"
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state/stateutil"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	xmsstest "github.com/OffchainLabs/prysm/v7/crypto/xmss/testing"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/proto/dbval"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/libp2p/go-libp2p/core/peer"
)

func izarBackfillForkSlot(t *testing.T) primitives.Slot {
	params.SetupTestConfigCleanup(t)
	cfg := params.MainnetConfig()
	cfg.FuluForkEpoch = cfg.ElectraForkEpoch + 4096*2
	cfg.GloasForkEpoch = cfg.FuluForkEpoch + 8
	cfg.HezeForkEpoch = cfg.GloasForkEpoch + 8
	cfg.IzarForkEpoch = cfg.HezeForkEpoch + 8
	params.OverrideBeaconConfig(cfg)
	return primitives.Slot(cfg.IzarForkEpoch) * cfg.SlotsPerEpoch
}

type izarChain struct {
	blks       []blocks.ROBlock
	signers    []xmsstest.Key
	keys       [][fieldparams.BLSPubkeyLength]byte
	builderKey xmsstest.Key
	builders   []*ethpb.Builder
	vr         []byte
}

func izarSigningRoot(t *testing.T, vr []byte, domainType [4]byte, slot primitives.Slot, root [32]byte) [32]byte {
	dc, err := newDomainCache(vr, domainType)
	require.NoError(t, err)
	dom, err := dc.forEpoch(slots.ToEpoch(slot))
	require.NoError(t, err)
	sr, err := signing.ComputeSigningRootForRoot(root, dom)
	require.NoError(t, err)
	return sr
}

func izarROBlock(t *testing.T, blk *ethpb.SignedBeaconBlockIzar) blocks.ROBlock {
	sb, err := blocks.NewSignedBeaconBlock(blk)
	require.NoError(t, err)
	rob, err := blocks.NewROBlock(sb)
	require.NoError(t, err)
	return rob
}

// The first block links to parent, every block is signed by its proposer and carries a bid for the payload the fixture builds.
func makeIzarChain(t *testing.T, start primitives.Slot, n int, parent [32]byte, builderAt func(i int) primitives.BuilderIndex) *izarChain {
	t.Helper()
	c := &izarChain{vr: bytesutil.PadTo([]byte("izar-backfill-root"), 32), builderKey: xmsstest.NewKey(t, 200)}
	for i := range n {
		key := xmsstest.NewKey(t, byte(i+1))
		c.signers = append(c.signers, key)
		c.keys = append(c.keys, stateutil.PadXMSSPubkey(key.Pubkey))
	}
	builderPubkey := stateutil.PadXMSSPubkey(c.builderKey.Pubkey)
	c.builders = []*ethpb.Builder{{Pubkey: builderPubkey[:]}}
	reqRoot, err := (&enginev1.ExecutionRequestsIzar{}).HashTreeRoot()
	require.NoError(t, err)

	prevRoot := parent
	prevHash := testEnvHash("izar-el", 0)
	for i := range n {
		blk := util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{})
		blk.Block.Slot = start + primitives.Slot(i)
		blk.Block.ProposerIndex = primitives.ValidatorIndex(i)
		blk.Block.ParentRoot = bytesutil.SafeCopyBytes(prevRoot[:])
		payload := testGloasPayload(blk.Block.Slot, nil, bytesutil.SafeCopyBytes(prevHash[:]))
		bh, err := executionBlockHashGloas(payload, &enginev1.ExecutionRequestsIzar{}, prevRoot)
		require.NoError(t, err)
		bid := blk.Block.Body.SignedExecutionPayloadBid.Message
		bid.Slot = blk.Block.Slot
		bid.BuilderIndex = params.BeaconConfig().BuilderIndexSelfBuild
		if builderAt != nil {
			bid.BuilderIndex = builderAt(i)
		}
		bid.BlockHash = bh[:]
		bid.ParentBlockHash = bytesutil.SafeCopyBytes(prevHash[:])
		bid.ParentBlockRoot = bytesutil.SafeCopyBytes(prevRoot[:])
		bid.ExecutionRequestsRoot = bytesutil.SafeCopyBytes(reqRoot[:])
		root, err := blk.Block.HashTreeRoot()
		require.NoError(t, err)
		blk.Signature = c.signers[i].Sign(t, izarSigningRoot(t, c.vr, params.BeaconConfig().DomainBeaconProposer, blk.Block.Slot, root))
		c.blks = append(c.blks, izarROBlock(t, blk))
		prevRoot = root
		prevHash = bh
	}
	return c
}

func (c *izarChain) resignBlock(t *testing.T, i int, signer xmsstest.Key, domainType [4]byte, edit func(*ethpb.BeaconBlockIzar)) {
	t.Helper()
	pb, err := c.blks[i].Proto()
	require.NoError(t, err)
	blk, ok := pb.(*ethpb.SignedBeaconBlockIzar)
	require.Equal(t, true, ok)
	if edit != nil {
		edit(blk.Block)
	}
	root, err := blk.Block.HashTreeRoot()
	require.NoError(t, err)
	blk.Signature = signer.Sign(t, izarSigningRoot(t, c.vr, domainType, blk.Block.Slot, root))
	c.blks[i] = izarROBlock(t, blk)
}

func (c *izarChain) verifier(t *testing.T) *verifier {
	v, err := newBackfillVerifier(c.vr, c.keys)
	require.NoError(t, err)
	v.xmssKeys = true
	return v
}

func (c *izarChain) envelope(t *testing.T, i int, signer xmsstest.Key, domainType [4]byte) *ethpb.SignedExecutionPayloadEnvelopeIzar {
	t.Helper()
	b := c.blks[i]
	sb, err := b.Block().Body().SignedExecutionPayloadBid()
	require.NoError(t, err)
	bid := sb.Bid()
	root := b.Root()
	parentRoot := b.Block().ParentRoot()
	blockHash := bid.BlockHash()
	parentBlockHash := bid.ParentBlockHash()
	msg := &ethpb.ExecutionPayloadEnvelopeIzar{
		Payload:               testGloasPayload(b.Block().Slot(), blockHash[:], parentBlockHash[:]),
		ExecutionRequests:     &enginev1.ExecutionRequestsIzar{},
		BuilderIndex:          bid.BuilderIndex(),
		BeaconBlockRoot:       root[:],
		ParentBeaconBlockRoot: parentRoot[:],
	}
	msgRoot, err := msg.HashTreeRoot()
	require.NoError(t, err)
	return &ethpb.SignedExecutionPayloadEnvelopeIzar{
		Message:   msg,
		Signature: signer.Sign(t, izarSigningRoot(t, c.vr, params.BeaconConfig().DomainBeaconBuilder, b.Block().Slot(), msgRoot)),
	}
}

func izarEnvelopeFetcher(t *testing.T, responses ...[]any) envelopeFetcher {
	call := 0
	return func(context.Context, peer.ID, *ethpb.ExecutionPayloadEnvelopesByRangeRequest) ([]interfaces.ROSignedExecutionPayloadEnvelope, error) {
		if call >= len(responses) {
			return nil, nil
		}
		out := make([]interfaces.ROSignedExecutionPayloadEnvelope, 0, len(responses[call]))
		for _, env := range responses[call] {
			wrapped, err := blocks.WrappedROSignedExecutionPayloadEnvelope(env)
			require.NoError(t, err)
			out = append(out, wrapped)
		}
		call++
		return out, nil
	}
}

func izarEnvSyncCfg(t *testing.T, vr []byte, keys [][fieldparams.BLSPubkeyLength]byte, builders []*ethpb.Builder, ds *downscoreRecorder) *envelopeSyncCfg {
	cfg := testEnvSyncCfg(t, &envChain{vr: vr, keys: keys, builders: builders}, ds)
	cfg.verifier.xmssKeys = true
	return cfg
}

func TestVerify_Izar(t *testing.T) {
	forkSlot := izarBackfillForkSlot(t)
	proposer := params.BeaconConfig().DomainBeaconProposer

	t.Run("blocks signed by their proposers verify", func(t *testing.T) {
		c := makeIzarChain(t, forkSlot, 3, [32]byte{}, nil)
		vbs, err := c.verifier(t).verify(c.blks)
		require.NoError(t, err)
		require.Equal(t, 3, len(vbs))
	})
	t.Run("a block signed by another validator fails", func(t *testing.T) {
		c := makeIzarChain(t, forkSlot, 2, [32]byte{}, nil)
		c.resignBlock(t, 1, c.signers[0], proposer, nil)
		_, err := c.verifier(t).verify(c.blks[1:])
		require.ErrorIs(t, err, errBatchSignatureFailed)
		require.Equal(t, true, shouldDownscore(err))
	})
	t.Run("a block signed over the builder domain fails", func(t *testing.T) {
		c := makeIzarChain(t, forkSlot, 1, [32]byte{}, nil)
		c.resignBlock(t, 0, c.signers[0], params.BeaconConfig().DomainBeaconBuilder, nil)
		_, err := c.verifier(t).verify(c.blks)
		require.ErrorIs(t, err, errBatchSignatureFailed)
	})
	t.Run("a proposer index beyond the origin registry fails", func(t *testing.T) {
		c := makeIzarChain(t, forkSlot, 1, [32]byte{}, nil)
		c.resignBlock(t, 0, c.signers[0], proposer, func(b *ethpb.BeaconBlockIzar) { b.ProposerIndex = 1 })
		_, err := c.verifier(t).verify(c.blks)
		require.ErrorIs(t, err, errProposerIndexTooHigh)
	})
	t.Run("a broken parent chain fails", func(t *testing.T) {
		c := makeIzarChain(t, forkSlot, 2, [32]byte{}, nil)
		c.resignBlock(t, 1, c.signers[1], proposer, func(b *ethpb.BeaconBlockIzar) { b.ParentRoot = bytesutil.PadTo([]byte("other"), 32) })
		_, err := c.verifier(t).verify(c.blks)
		require.ErrorIs(t, err, errInvalidBatchChain)
	})
	t.Run("a block from before the fork passes without a signature check", func(t *testing.T) {
		before := makeEnvChain(t, envChainCfg{start: forkSlot - 1, n: 1}).blks[0]
		c := makeIzarChain(t, forkSlot, 1, before.Root(), nil)
		batch := []blocks.ROBlock{before, c.blks[0]}
		vbs, err := c.verifier(t).verify(batch)
		require.NoError(t, err)
		require.Equal(t, 2, len(vbs))

		blsOnly, err := newBackfillVerifier(c.vr, c.keys)
		require.NoError(t, err)
		_, err = blsOnly.verify(batch)
		require.NotNil(t, err)
	})
	t.Run("a block before the fork still has to link to its parent", func(t *testing.T) {
		before := makeEnvChain(t, envChainCfg{start: forkSlot - 2, n: 2}).blks
		c := makeIzarChain(t, forkSlot, 1, [32]byte{}, nil)
		_, err := c.verifier(t).verify([]blocks.ROBlock{before[0], before[1], c.blks[0]})
		require.ErrorIs(t, err, errInvalidBatchChain)
	})
	t.Run("a block without an XMSS signature at a fork slot fails", func(t *testing.T) {
		c := makeIzarChain(t, forkSlot, 1, [32]byte{}, nil)
		old := makeEnvChain(t, envChainCfg{start: forkSlot, n: 1}).blks
		_, err := c.verifier(t).verify(old)
		require.ErrorIs(t, err, errBatchSignatureFailed)
	})
}

func TestEnvelopeExpectations_Izar(t *testing.T) {
	forkSlot := izarBackfillForkSlot(t)
	ctx := t.Context()

	t.Run("a builder that deposited at the block epoch is skipped", func(t *testing.T) {
		c := makeIzarChain(t, forkSlot, 2, [32]byte{}, func(int) primitives.BuilderIndex { return 0 })
		c.builders[0].DepositEpoch = slots.ToEpoch(forkSlot)
		es, err := newEnvelopeSync(ctx, c.blks, izarEnvSyncCfg(t, c.vr, c.keys, c.builders, &downscoreRecorder{}))
		require.NoError(t, err)
		require.Equal(t, 0, es.unresolved())
		require.DeepEqual(t, []primitives.Slot{forkSlot}, es.skips[envSkipSigUnverifiable])
	})
	t.Run("an envelope from before the fork is expected whoever built it", func(t *testing.T) {
		c := makeEnvChain(t, envChainCfg{start: forkSlot - 2, n: 2, builderAt: func(int) primitives.BuilderIndex { return 99 }})
		es, err := newEnvelopeSync(ctx, c.blks, izarEnvSyncCfg(t, c.vr, c.keys, c.builders, &downscoreRecorder{}))
		require.NoError(t, err)
		require.Equal(t, 2, es.unresolved())
		require.Equal(t, 0, len(es.skips))
		require.IsNil(t, es.pending[forkSlot-2].xmssPubkey)
	})
}

func TestEnvelopeFetchAndVerify_Izar(t *testing.T) {
	forkSlot := izarBackfillForkSlot(t)
	ctx := t.Context()
	builder := params.BeaconConfig().DomainBeaconBuilder

	t.Run("a self-built envelope verifies with the proposer key", func(t *testing.T) {
		c := makeIzarChain(t, forkSlot, 2, [32]byte{}, nil)
		ds := &downscoreRecorder{}
		es, err := newEnvelopeSync(ctx, c.blks, izarEnvSyncCfg(t, c.vr, c.keys, c.builders, ds))
		require.NoError(t, err)
		require.Equal(t, 2, es.unresolved())
		es.fetchPass(ctx, "peer-a", izarEnvelopeFetcher(t, []any{c.envelope(t, 0, c.signers[0], builder), c.envelope(t, 1, c.signers[1], builder)}))
		require.Equal(t, 0, es.unresolved())
		require.Equal(t, 0, len(ds.calls))
		require.Equal(t, 2, len(es.held))
		sb, err := c.blks[0].Block().Body().SignedExecutionPayloadBid()
		require.NoError(t, err)
		require.Equal(t, sb.Bid().BlockHash(), es.held[forkSlot].Envelope().BlockHash())
	})
	t.Run("an envelope signed by another validator is rejected and retried", func(t *testing.T) {
		c := makeIzarChain(t, forkSlot, 2, [32]byte{}, nil)
		ds := &downscoreRecorder{}
		es, err := newEnvelopeSync(ctx, c.blks, izarEnvSyncCfg(t, c.vr, c.keys, c.builders, ds))
		require.NoError(t, err)
		fetch := izarEnvelopeFetcher(t,
			[]any{c.envelope(t, 0, c.signers[0], builder), c.envelope(t, 1, c.signers[0], builder)},
			[]any{c.envelope(t, 0, c.signers[0], builder), c.envelope(t, 1, c.signers[1], builder)},
		)
		es.fetchPass(ctx, "peer-a", fetch)
		require.DeepEqual(t, []string{"invalid ExecutionPayloadEnvelope batch signature"}, ds.calls)
		require.Equal(t, 2, es.unresolved())
		require.Equal(t, 0, len(es.held))
		es.fetchPass(ctx, "peer-b", fetch)
		require.Equal(t, 0, es.unresolved())
		require.Equal(t, 2, len(es.held))
	})
	t.Run("an envelope signed over the proposer domain is rejected", func(t *testing.T) {
		c := makeIzarChain(t, forkSlot, 1, [32]byte{}, nil)
		ds := &downscoreRecorder{}
		es, err := newEnvelopeSync(ctx, c.blks, izarEnvSyncCfg(t, c.vr, c.keys, c.builders, ds))
		require.NoError(t, err)
		env := c.envelope(t, 0, c.signers[0], builder)
		root, err := env.Message.HashTreeRoot()
		require.NoError(t, err)
		env.Signature = c.signers[0].Sign(t, izarSigningRoot(t, c.vr, params.BeaconConfig().DomainBeaconProposer, forkSlot, root))
		es.fetchPass(ctx, "peer-a", izarEnvelopeFetcher(t, []any{env}))
		require.Equal(t, 1, len(ds.calls))
		require.Equal(t, 0, len(es.held))
	})
	t.Run("a registry builder key verifies", func(t *testing.T) {
		c := makeIzarChain(t, forkSlot, 2, [32]byte{}, func(int) primitives.BuilderIndex { return 0 })
		ds := &downscoreRecorder{}
		es, err := newEnvelopeSync(ctx, c.blks, izarEnvSyncCfg(t, c.vr, c.keys, c.builders, ds))
		require.NoError(t, err)
		es.fetchPass(ctx, "peer-a", izarEnvelopeFetcher(t,
			[]any{c.envelope(t, 0, c.signers[0], builder)},
			[]any{c.envelope(t, 0, c.builderKey, builder), c.envelope(t, 1, c.builderKey, builder)},
		))
		require.Equal(t, 1, len(ds.calls))
		require.Equal(t, 0, len(es.held))
		es.fetchPass(ctx, "peer-b", izarEnvelopeFetcher(t, []any{c.envelope(t, 0, c.builderKey, builder), c.envelope(t, 1, c.builderKey, builder)}))
		require.Equal(t, 1, len(ds.calls))
		require.Equal(t, 2, len(es.held))
	})
	t.Run("an envelope from before the fork is held without a signature check", func(t *testing.T) {
		c := makeEnvChain(t, envChainCfg{start: forkSlot - 2, n: 2})
		ds := &downscoreRecorder{}
		es, err := newEnvelopeSync(ctx, c.blks, izarEnvSyncCfg(t, c.vr, c.keys, c.builders, ds))
		require.NoError(t, err)
		first, second := c.envelope(t, 0, nil), c.envelope(t, 1, nil)
		first.Signature = make([]byte, fieldparams.BLSSignatureLength)
		es.fetchPass(ctx, "peer-a", izarEnvelopeFetcher(t, []any{first, second}))
		require.Equal(t, 0, len(ds.calls))
		require.Equal(t, 2, len(es.held))
	})
	t.Run("an envelope from before the fork still has to match the bid", func(t *testing.T) {
		c := makeEnvChain(t, envChainCfg{start: forkSlot - 2, n: 2})
		ds := &downscoreRecorder{}
		es, err := newEnvelopeSync(ctx, c.blks, izarEnvSyncCfg(t, c.vr, c.keys, c.builders, ds))
		require.NoError(t, err)
		env := c.envelope(t, 0, nil)
		env.Message.Payload.GasUsed++
		es.fetchPass(ctx, "peer-a", izarEnvelopeFetcher(t, []any{env}))
		require.DeepEqual(t, []string{"envelope payload does not match bid block hash"}, ds.calls)
		require.Equal(t, 0, len(es.held))
	})
	t.Run("a local signing failure skips the slot without blaming the peer", func(t *testing.T) {
		c := makeIzarChain(t, forkSlot, 2, [32]byte{}, nil)
		ds := &downscoreRecorder{}
		cfg := izarEnvSyncCfg(t, c.vr, c.keys, c.builders, ds)
		cfg.verifier.domain = &domainCache{forkDomains: map[[4]byte][]byte{}}
		es, err := newEnvelopeSync(ctx, c.blks, cfg)
		require.NoError(t, err)
		es.fetchPass(ctx, "peer-a", izarEnvelopeFetcher(t, []any{c.envelope(t, 0, c.signers[0], builder)}))
		require.Equal(t, 0, len(ds.calls))
		require.Equal(t, 0, len(es.held))
		require.DeepEqual(t, []primitives.Slot{forkSlot}, es.skips[envSkipSigUnverifiable])
	})
}

func TestInitWorkerCfg_XMSSKeysFollowTheOriginFork(t *testing.T) {
	izarBackfillForkSlot(t)
	izarState, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(2, params.BeaconConfig().MaxEffectiveBalance))
	require.NoError(t, err)
	gloasState, err := util.NewBeaconStateGloas()
	require.NoError(t, err)

	for _, tt := range []struct {
		name   string
		origin [32]byte
		want   bool
	}{
		{name: "an Izar origin verifies with XMSS", origin: [32]byte{1}, want: true},
		{name: "an origin before Izar verifies with BLS", origin: [32]byte{2}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			store := &Store{
				store: &mockBackfillDB{states: map[[32]byte]state.BeaconState{{1}: izarState, {2}: gloasState}},
				bs:    &dbval.BackfillStatus{OriginRoot: tt.origin[:]},
			}
			cfg := &workerCfg{}
			require.NoError(t, initWorkerCfg(t.Context(), cfg, &mockInitalizerWaiter{}, store))
			require.Equal(t, tt.want, cfg.verifier.xmssKeys)
			require.Equal(t, tt.want, cfg.envVerifier.xmssKeys)
		})
	}
}
