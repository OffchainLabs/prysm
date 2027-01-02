//go:build minimal

package validator

import (
	"bytes"
	"context"
	"math/big"
	"testing"

	mock "github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain/testing"
	builderTest "github.com/OffchainLabs/prysm/v7/beacon-chain/builder/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	opfeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/signing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	dbutil "github.com/OffchainLabs/prysm/v7/beacon-chain/db/testing"
	mockExecution "github.com/OffchainLabs/prysm/v7/beacon-chain/execution/testing"
	doublylinkedtree "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/doubly-linked-tree"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations/izarpool"
	slashingsmock "github.com/OffchainLabs/prysm/v7/beacon-chain/operations/slashings/mock"
	p2pmock "github.com/OffchainLabs/prysm/v7/beacon-chain/p2p/testing"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	mockSync "github.com/OffchainLabs/prysm/v7/beacon-chain/sync/initial-sync/testing"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	xmsstest "github.com/OffchainLabs/prysm/v7/crypto/xmss/testing"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/OffchainLabs/prysm/v7/testing/util"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
)

func izarForkConfig(t *testing.T) {
	helpers.ClearCache()
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.AltairForkEpoch, cfg.BellatrixForkEpoch, cfg.CapellaForkEpoch, cfg.DenebForkEpoch = 0, 0, 0, 0
	cfg.ElectraForkEpoch, cfg.FuluForkEpoch, cfg.GloasForkEpoch, cfg.HezeForkEpoch, cfg.IzarForkEpoch = 0, 0, 0, 0, 0
	params.OverrideBeaconConfig(cfg)
}

func izarEmptyBlock(t *testing.T, slot primitives.Slot, parentRoot [32]byte) interfaces.SignedBeaconBlock {
	sBlk, err := getEmptyBlock(slot)
	require.NoError(t, err)
	require.Equal(t, version.Izar, sBlk.Version())
	sBlk.SetSlot(slot)
	sBlk.SetParentRoot(parentRoot[:])
	return sBlk
}

func izarBodyProto(t *testing.T, sBlk interfaces.ReadOnlySignedBeaconBlock) *ethpb.BeaconBlockBodyIzar {
	pb, err := sBlk.Block().Body().Proto()
	require.NoError(t, err)
	body, ok := pb.(*ethpb.BeaconBlockBodyIzar)
	require.Equal(t, true, ok)
	return body
}

func izarLocalPayload(t *testing.T, slot primitives.Slot, parentHash [32]byte, requests *enginev1.ExecutionRequestsIzar) *consensusblocks.GetPayloadResponse {
	payload := testEnvelope(slot).Payload
	payload.ParentHash = parentHash[:]
	payload.BlockHash = bytes.Repeat([]byte{0xbb}, 32)
	ed, err := consensusblocks.WrappedExecutionPayloadGloas(payload)
	require.NoError(t, err)
	return &consensusblocks.GetPayloadResponse{
		ExecutionData:         ed,
		Bid:                   big.NewInt(0),
		BlobsBundler:          &enginev1.BlobsBundleV2{},
		ExecutionRequestsIzar: requests,
	}
}

func izarP2PBid(slot primitives.Slot, parentHash, parentRoot [32]byte, builder primitives.BuilderIndex, value primitives.Gwei) *ethpb.SignedExecutionPayloadBidIzar {
	return &ethpb.SignedExecutionPayloadBidIzar{
		Message: &ethpb.ExecutionPayloadBid{
			Slot:                  slot,
			ParentBlockHash:       parentHash[:],
			ParentBlockRoot:       parentRoot[:],
			BlockHash:             make([]byte, 32),
			BuilderIndex:          builder,
			Value:                 value,
			FeeRecipient:          make([]byte, 20),
			GasLimit:              30_000_000,
			PrevRandao:            make([]byte, 32),
			BlobKzgCommitments:    [][]byte{},
			ExecutionRequestsRoot: make([]byte, 32),
		},
		Signature: bytes.Repeat([]byte{7}, fieldparams.XMSSSignatureLength),
	}
}

func TestGetEmptyBlock_Izar(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch, cfg.HezeForkEpoch, cfg.IzarForkEpoch = 1, 2, 3
	params.OverrideBeaconConfig(cfg)
	forkSlot := 3 * cfg.SlotsPerEpoch

	before, err := getEmptyBlock(forkSlot - 1)
	require.NoError(t, err)
	require.Equal(t, version.Heze, before.Version())
	at, err := getEmptyBlock(forkSlot)
	require.NoError(t, err)
	require.Equal(t, version.Izar, at.Version())
}

func TestConstructGenericBeaconBlock_Izar(t *testing.T) {
	izarForkConfig(t)
	sBlk := izarEmptyBlock(t, 5, [32]byte{1})
	got, err := (&Server{}).constructGenericBeaconBlock(sBlk, nil, big.NewInt(12))
	require.NoError(t, err)
	require.Equal(t, "12", got.PayloadValue)
	require.Equal(t, primitives.Slot(5), got.GetIzar().Slot)

	envelope := func(pb any) interfaces.ROExecutionPayloadEnvelope {
		e, err := consensusblocks.WrappedROExecutionPayloadEnvelope(pb)
		require.NoError(t, err)
		return e
	}
	izarEnvelope := &ethpb.ExecutionPayloadEnvelopeIzar{
		Payload:               testEnvelope(5).Payload,
		ExecutionRequests:     &enginev1.ExecutionRequestsIzar{},
		BeaconBlockRoot:       make([]byte, 32),
		ParentBeaconBlockRoot: make([]byte, 32),
	}
	wrong := &ethpb.GenericBeaconBlock{Block: got.Block}
	require.ErrorContains(t, "for an Izar block", bundleBlockContents(wrong, envelope(testEnvelope(5)), nil, nil))

	proofs, blobs := [][]byte{{1}}, [][]byte{{2}}
	require.NoError(t, bundleBlockContents(got, envelope(izarEnvelope), proofs, blobs))
	contents := got.GetIzarContents()
	require.NotNil(t, contents)
	require.Equal(t, primitives.Slot(5), contents.Block.Slot)
	require.DeepEqual(t, izarEnvelope, contents.ExecutionPayloadEnvelope)
	require.DeepEqual(t, proofs, contents.KzgProofs)
	require.DeepEqual(t, blobs, contents.Blobs)
}

func TestSetBlockParentExecutionRequests_Izar(t *testing.T) {
	izarForkConfig(t)
	withdrawal := []*enginev1.WithdrawalRequest{{SourceAddress: make([]byte, 20), ValidatorPubkey: make([]byte, 48), Amount: 9}}
	legacy := []*enginev1.BuilderDepositRequest{{Pubkey: make([]byte, 48), WithdrawalCredentials: make([]byte, 32), Amount: 3, Signature: make([]byte, 96)}}
	registration := []*enginev1.ValidatorPQRegistrationRequest{{SourceAddress: make([]byte, 20), ValidatorPubkey: make([]byte, 48), PqData: make([]byte, 80)}}
	deposit := []*enginev1.ValidatorDepositRequest{{Pubkey: make([]byte, 40), VrfRoot: make([]byte, 40), ExecutionAddress: make([]byte, 20), Amount: 4}}

	tests := []struct {
		name     string
		requests interfaces.ExecutionRequests
		want     *enginev1.ExecutionRequestsIzar
	}{
		{
			name:     "gloas parent",
			requests: &enginev1.ExecutionRequestsGloas{Withdrawals: withdrawal, BuilderDeposits: legacy},
			want:     &enginev1.ExecutionRequestsIzar{Withdrawals: withdrawal, LegacyBuilderDeposits: legacy},
		},
		{
			name:     "heze parent",
			requests: &enginev1.ExecutionRequestsHeze{Withdrawals: withdrawal, BuilderDeposits: legacy, ValidatorPqRegistrations: registration},
			want:     &enginev1.ExecutionRequestsIzar{Withdrawals: withdrawal, LegacyBuilderDeposits: legacy, ValidatorPqRegistrations: registration},
		},
		{
			name:     "izar parent",
			requests: &enginev1.ExecutionRequestsIzar{Withdrawals: withdrawal, ValidatorDeposits: deposit},
			want:     &enginev1.ExecutionRequestsIzar{Withdrawals: withdrawal, ValidatorDeposits: deposit},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sBlk := izarEmptyBlock(t, 5, [32]byte{1})
			require.NoError(t, setBlockParentExecutionRequests(sBlk, tt.requests))
			got, err := sBlk.Block().Body().ParentExecutionRequestsIzar()
			require.NoError(t, err)
			require.DeepEqual(t, tt.want, got)
		})
	}

	t.Run("unsupported type", func(t *testing.T) {
		sBlk := izarEmptyBlock(t, 5, [32]byte{1})
		require.ErrorContains(t, "unsupported execution requests type", setBlockParentExecutionRequests(sBlk, nil))
	})
}

func TestStoreExecutionPayloadEnvelope_Izar(t *testing.T) {
	izarForkConfig(t)
	parentRoot := [32]byte{1, 2, 3}
	requests := &enginev1.ExecutionRequestsIzar{
		ValidatorDeposits: []*enginev1.ValidatorDepositRequest{{Pubkey: make([]byte, 40), VrfRoot: make([]byte, 40), ExecutionAddress: make([]byte, 20), Amount: 4}},
	}
	sBlk, err := consensusblocks.NewSignedBeaconBlock(util.HydrateSignedBeaconBlockIzar(&ethpb.SignedBeaconBlockIzar{
		Block: &ethpb.BeaconBlockIzar{Slot: 5, ParentRoot: parentRoot[:]},
	}))
	require.NoError(t, err)
	local := izarLocalPayload(t, 5, [32]byte{9}, requests)
	vs := &Server{ExecutionPayloadEnvelopeCache: cache.NewExecutionPayloadEnvelopeCache()}

	stored, err := vs.storeExecutionPayloadEnvelope(sBlk, local)
	require.NoError(t, err)
	require.Equal(t, version.Izar, stored.Version())
	blockRoot, err := sBlk.Block().HashTreeRoot()
	require.NoError(t, err)

	resp, err := vs.GetExecutionPayloadEnvelopeV2(t.Context(), &ethpb.ExecutionPayloadEnvelopeRequest{Slot: 5})
	require.NoError(t, err)
	require.Equal(t, true, resp.GetGloas() == nil)
	require.Equal(t, true, resp.GetHeze() == nil)
	envelope := resp.GetIzar()
	require.NotNil(t, envelope)
	require.DeepEqual(t, requests, envelope.ExecutionRequests)
	require.DeepEqual(t, local.ExecutionData.BlockHash(), envelope.Payload.BlockHash)
	require.Equal(t, params.BeaconConfig().BuilderIndexSelfBuild, envelope.BuilderIndex)
	require.DeepEqual(t, blockRoot[:], envelope.BeaconBlockRoot)
	require.DeepEqual(t, parentRoot[:], envelope.ParentBeaconBlockRoot)
}

func TestSetExecutionPayloadBid_Izar(t *testing.T) {
	izarForkConfig(t)
	slot := primitives.Slot(5)
	parentHash, parentRoot := [32]byte{10, 20, 30}, [32]byte{1, 2, 3}
	requests := &enginev1.ExecutionRequestsIzar{
		BuilderDeposits: []*enginev1.BuilderDepositRequestIzar{{Pubkey: make([]byte, 40), ExecutionAddress: make([]byte, 20), Amount: 7}},
	}
	st, err := util.NewBeaconStateIzar()
	require.NoError(t, err)
	newServer := func(bids ...cache.SignedExecutionPayloadBid) *Server {
		bidCache := cache.NewHighestExecutionPayloadBidCache()
		for _, bid := range bids {
			bidCache.SetIfHigher(bid)
		}
		return &Server{HighestBidCache: bidCache}
	}
	set := func(t *testing.T, vs *Server, selfBuildOnly bool) (bidSource, *ethpb.SignedExecutionPayloadBidIzar) {
		sBlk := izarEmptyBlock(t, slot, parentRoot)
		src, err := vs.setExecutionPayloadBid(t.Context(), sBlk, st, izarLocalPayload(t, slot, parentHash, requests), nil, nil, selfBuildOnly)
		require.NoError(t, err)
		return src, izarBodyProto(t, sBlk).SignedExecutionPayloadBid
	}
	requireSelfBuild := func(t *testing.T, src bidSource, signed *ethpb.SignedExecutionPayloadBidIzar) {
		require.Equal(t, bidSourceSelfBuild, src)
		require.DeepEqual(t, make([]byte, fieldparams.XMSSSignatureLength), signed.Signature)
		bid := signed.Message
		require.Equal(t, params.BeaconConfig().BuilderIndexSelfBuild, bid.BuilderIndex)
		require.Equal(t, primitives.Gwei(0), bid.Value)
		require.Equal(t, slot, bid.Slot)
		require.DeepEqual(t, parentHash[:], bid.ParentBlockHash)
		require.DeepEqual(t, parentRoot[:], bid.ParentBlockRoot)
		require.DeepEqual(t, bytes.Repeat([]byte{0xbb}, 32), bid.BlockHash)
		wantRoot, err := requests.HashTreeRoot()
		require.NoError(t, err)
		require.DeepEqual(t, wantRoot[:], bid.ExecutionRequestsRoot)
	}

	t.Run("self-build with no cached bid", func(t *testing.T) {
		src, signed := set(t, newServer(), false)
		requireSelfBuild(t, src, signed)
	})
	t.Run("self-build with no bid cache", func(t *testing.T) {
		src, signed := set(t, &Server{}, false)
		requireSelfBuild(t, src, signed)
	})
	t.Run("p2p bid beats the local payload", func(t *testing.T) {
		p2p := izarP2PBid(slot, parentHash, parentRoot, 5, 1000)
		src, signed := set(t, newServer(p2p), false)
		require.Equal(t, bidSourceP2P, src)
		require.DeepEqual(t, p2p, signed)
	})
	t.Run("self-build only ignores the p2p bid", func(t *testing.T) {
		src, signed := set(t, newServer(izarP2PBid(slot, parentHash, parentRoot, 5, 1000)), true)
		requireSelfBuild(t, src, signed)
	})
	t.Run("a zero value p2p bid loses to the local payload", func(t *testing.T) {
		src, signed := set(t, newServer(izarP2PBid(slot, parentHash, parentRoot, 5, 0)), false)
		requireSelfBuild(t, src, signed)
	})
	t.Run("bid on another parent hash", func(t *testing.T) {
		src, signed := set(t, newServer(izarP2PBid(slot, [32]byte{99}, parentRoot, 5, 1000)), false)
		requireSelfBuild(t, src, signed)
	})
	t.Run("blacklisted builder", func(t *testing.T) {
		vs := newServer(izarP2PBid(slot, parentHash, parentRoot, 5, 1000))
		vs.BuilderCircuitBreaker = blacklistedBreaker(t, 5, slot)
		src, signed := set(t, vs, false)
		requireSelfBuild(t, src, signed)
	})
	t.Run("gloas typed bid in the cache", func(t *testing.T) {
		izar := izarP2PBid(slot, parentHash, parentRoot, 5, 1000)
		src, signed := set(t, newServer(&ethpb.SignedExecutionPayloadBid{Message: izar.Message, Signature: make([]byte, 96)}), false)
		requireSelfBuild(t, src, signed)
	})
	t.Run("nil local payload", func(t *testing.T) {
		sBlk := izarEmptyBlock(t, slot, parentRoot)
		_, err := newServer().setExecutionPayloadBid(t.Context(), sBlk, st, nil, nil, nil, false)
		require.ErrorContains(t, "local execution payload is nil", err)
	})
}

func TestSetRemoteBidFallback_Izar(t *testing.T) {
	izarForkConfig(t)
	slot := primitives.Slot(5)
	parentHash, parentRoot := [32]byte{10, 20, 30}, [32]byte{1, 2, 3}
	st, err := util.NewBeaconStateIzar(func(s *ethpb.BeaconStateIzar) error {
		s.LatestExecutionPayloadBid.BlockHash = bytes.Repeat([]byte{0xaa}, 32)
		s.LatestExecutionPayloadBid.ParentBlockHash = parentHash[:]
		return nil
	})
	require.NoError(t, err)
	newServer := func(bids ...cache.SignedExecutionPayloadBid) *Server {
		bidCache := cache.NewHighestExecutionPayloadBidCache()
		for _, bid := range bids {
			bidCache.SetIfHigher(bid)
		}
		return &Server{HighestBidCache: bidCache, ForkchoiceFetcher: getProposerServer(t.Context(), nil, st, nil).ForkchoiceFetcher}
	}

	t.Run("cached p2p bid", func(t *testing.T) {
		p2p := izarP2PBid(slot, parentHash, parentRoot, 7, 0)
		vs := newServer(p2p)
		vs.BuilderCircuitBreaker = blacklistedBreaker(t, 7, slot)
		sBlk := izarEmptyBlock(t, slot, parentRoot)
		src, err := vs.setRemoteBidFallback(t.Context(), sBlk, st, false, nil, nil)
		require.NoError(t, err)
		require.Equal(t, bidSourceP2P, src)
		require.DeepEqual(t, p2p, izarBodyProto(t, sBlk).SignedExecutionPayloadBid)
	})
	t.Run("bid is looked up on the state derived parent hash", func(t *testing.T) {
		sBlk := izarEmptyBlock(t, slot, parentRoot)
		_, err := newServer(izarP2PBid(slot, parentHash, parentRoot, 7, 1000)).setRemoteBidFallback(t.Context(), sBlk, st, true, nil, nil)
		require.ErrorContains(t, "no cached P2P bid available", err)
	})
	t.Run("no bid", func(t *testing.T) {
		sBlk := izarEmptyBlock(t, slot, parentRoot)
		_, err := newServer().setRemoteBidFallback(t.Context(), sBlk, st, false, nil, nil)
		require.ErrorContains(t, "no cached P2P bid available", err)
	})
	t.Run("gloas typed bid in the cache", func(t *testing.T) {
		izar := izarP2PBid(slot, parentHash, parentRoot, 7, 1000)
		sBlk := izarEmptyBlock(t, slot, parentRoot)
		_, err := newServer(&ethpb.SignedExecutionPayloadBid{Message: izar.Message, Signature: make([]byte, 96)}).setRemoteBidFallback(t.Context(), sBlk, st, false, nil, nil)
		require.ErrorContains(t, "no cached P2P bid available", err)
	})
}

const izarPackSlot = primitives.Slot(2*8 + 5)

// A state at slot 21 of epoch 2 where every validator signs with key.
func izarPackState(t *testing.T, key xmsstest.Key) state.BeaconState {
	span := func(from, to primitives.ValidatorIndex) []primitives.ValidatorIndex {
		indices := make([]primitives.ValidatorIndex, 0, to-from)
		for i := from; i < to; i++ {
			indices = append(indices, i)
		}
		return indices
	}
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(256, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		s.Slot = izarPackSlot
		s.LatestBlockHeader.Slot = izarPackSlot - 1
		for i := range uint64(izarPackSlot) {
			s.BlockRoots[i][0] = byte(i + 1)
		}
		for _, v := range s.Validators {
			v.PublicKey = key.Pubkey
		}
		s.AttestingSets[0] = &ethpb.AttestingSet{Epoch: 3}
		s.AttestingSets[1] = &ethpb.AttestingSet{Epoch: 1, Core: span(0, 128), Orbit: span(128, 256), OrbitCandidateCount: 128}
		s.AttestingSets[2] = &ethpb.AttestingSet{Epoch: 2, Core: span(0, 192), Orbit: span(192, 256), OrbitCandidateCount: 64}
		s.PreviousJustifiedCheckpoint = &ethpb.Checkpoint{Epoch: 0, Root: make([]byte, 32)}
		s.CurrentJustifiedCheckpoint = &ethpb.Checkpoint{Epoch: 1, Root: bytes.Repeat([]byte{0x11}, 32)}
		return nil
	})
	require.NoError(t, err)
	return st
}

func izarPackVote(t *testing.T, st state.BeaconState, slot primitives.Slot) *ethpb.SingleAttestationIzar {
	epoch := slots.ToEpoch(slot)
	head, err := helpers.BlockRootAtSlot(st, slot)
	require.NoError(t, err)
	target, err := helpers.BlockRoot(st, epoch)
	require.NoError(t, err)
	committee, err := helpers.BeaconCommitteeFromState(t.Context(), st, slot, 0)
	require.NoError(t, err)
	return &ethpb.SingleAttestationIzar{
		AttesterIndex: committee[0],
		Data: &ethpb.AttestationData{
			Slot:            slot,
			BeaconBlockRoot: head,
			Source:          st.CurrentJustifiedCheckpoint(),
			Target:          &ethpb.Checkpoint{Epoch: epoch, Root: target},
		},
		Signature: bytes.Repeat([]byte{3}, fieldparams.XMSSSignatureLength),
	}
}

func izarProposerSlashing(t *testing.T, st state.BeaconState, key xmsstest.Key, index primitives.ValidatorIndex) *ethpb.ProposerSlashingIzar {
	sign := func(body byte) *ethpb.SignedBeaconBlockHeaderIzar {
		header := &ethpb.BeaconBlockHeader{
			Slot:          5,
			ProposerIndex: index,
			ParentRoot:    make([]byte, fieldparams.RootLength),
			StateRoot:     make([]byte, fieldparams.RootLength),
			BodyRoot:      bytes.Repeat([]byte{body}, fieldparams.RootLength),
		}
		domain, err := signing.Domain(st.Fork(), slots.ToEpoch(header.Slot), params.BeaconConfig().DomainBeaconProposer, st.GenesisValidatorsRoot())
		require.NoError(t, err)
		signingRoot, err := signing.ComputeSigningRoot(header, domain)
		require.NoError(t, err)
		return &ethpb.SignedBeaconBlockHeaderIzar{Header: header, Signature: key.Sign(t, signingRoot)}
	}
	return &ethpb.ProposerSlashingIzar{Header_1: sign(1), Header_2: sign(2)}
}

func izarAttesterSlashing(t *testing.T, st state.BeaconState, key xmsstest.Key, index uint64) *ethpb.AttesterSlashingIzar {
	sign := func(root byte) *ethpb.IndexedAttestationIzar {
		data := &ethpb.AttestationData{
			BeaconBlockRoot: bytes.Repeat([]byte{root}, fieldparams.RootLength),
			Source:          &ethpb.Checkpoint{Root: make([]byte, fieldparams.RootLength)},
			Target:          &ethpb.Checkpoint{Epoch: 1, Root: make([]byte, fieldparams.RootLength)},
		}
		domain, err := signing.Domain(st.Fork(), data.Target.Epoch, params.BeaconConfig().DomainBeaconAttester, st.GenesisValidatorsRoot())
		require.NoError(t, err)
		signingRoot, err := signing.ComputeSigningRoot(data, domain)
		require.NoError(t, err)
		return &ethpb.IndexedAttestationIzar{AttestingIndices: []uint64{index}, Data: data, Signatures: [][]byte{key.Sign(t, signingRoot)}}
	}
	return &ethpb.AttesterSlashingIzar{Attestation_1: sign(1), Attestation_2: sign(2)}
}

func TestSetIzarConsensusFields(t *testing.T) {
	izarForkConfig(t)
	key := xmsstest.NewKey(t, 1)
	head := izarPackState(t, key)
	vote := izarPackVote(t, head, izarPackSlot-1)
	pool := izarpool.New()
	require.Equal(t, true, pool.Save(vote))

	unsigned := izarProposerSlashing(t, head, key, 4)
	unsigned.Header_2.Signature = make([]byte, fieldparams.XMSSSignatureLength)
	proposerSlashings := []*ethpb.ProposerSlashingIzar{
		izarProposerSlashing(t, head, key, 3),
		unsigned,
		izarProposerSlashing(t, head, key, 3),
		izarProposerSlashing(t, head, key, 5),
	}
	badAttesterSlashing := izarAttesterSlashing(t, head, key, 7)
	badAttesterSlashing.Attestation_2.Signatures[0] = make([]byte, fieldparams.XMSSSignatureLength)
	attesterSlashings := []ethpb.AttSlashing{
		&ethpb.AttesterSlashingElectra{},
		badAttesterSlashing,
		izarAttesterSlashing(t, head, key, 8),
		izarAttesterSlashing(t, head, key, 9),
	}
	vs := &Server{
		IzarAttPool:   pool,
		SlashingsPool: &slashingsmock.PoolMock{PendingPropSlashingsIzar: proposerSlashings, PendingAttSlashings: attesterSlashings},
	}
	rootBefore, err := head.HashTreeRoot(t.Context())
	require.NoError(t, err)

	sBlk := izarEmptyBlock(t, izarPackSlot, [32]byte{1})
	vs.setIzarConsensusFields(t.Context(), sBlk, head)
	body := izarBodyProto(t, sBlk)

	t.Run("pooled vote is packed", func(t *testing.T) {
		require.Equal(t, 1, len(body.Attestations))
		require.DeepEqual(t, vote.Data, body.Attestations[0].Data)
		require.DeepEqual(t, [][]byte{vote.Signature}, body.Attestations[0].Signatures)
	})
	t.Run("valid proposer slashings once each", func(t *testing.T) {
		require.Equal(t, 2, len(body.ProposerSlashings))
		require.Equal(t, primitives.ValidatorIndex(3), body.ProposerSlashings[0].Header_1.Header.ProposerIndex)
		require.Equal(t, primitives.ValidatorIndex(5), body.ProposerSlashings[1].Header_1.Header.ProposerIndex)
	})
	t.Run("first valid izar attester slashing", func(t *testing.T) {
		require.Equal(t, 1, len(body.AttesterSlashings))
		require.DeepEqual(t, []uint64{8}, body.AttesterSlashings[0].Attestation_1.AttestingIndices)
	})
	t.Run("head state is not changed", func(t *testing.T) {
		rootAfter, err := head.HashTreeRoot(t.Context())
		require.NoError(t, err)
		require.Equal(t, rootBefore, rootAfter)
	})

	t.Run("attester slashings rejected by the flag", func(t *testing.T) {
		resetCfg := features.InitWithReset(&features.Flags{RejectAttesterSlashings: true})
		defer resetCfg()
		cfg := params.BeaconConfig().Copy()
		cfg.AttesterSlashingsDisabledEpoch = 2
		params.OverrideBeaconConfig(cfg)
		proposerSlashings, attSlashings := vs.getSlashingsIzar(t.Context(), head.Copy())
		require.Equal(t, 2, len(proposerSlashings))
		require.Equal(t, 0, len(attSlashings))

		cfg = params.BeaconConfig().Copy()
		cfg.AttesterSlashingsDisabledEpoch = 3
		params.OverrideBeaconConfig(cfg)
		_, attSlashings = vs.getSlashingsIzar(t.Context(), head.Copy())
		require.Equal(t, 1, len(attSlashings))
	})
}

func izarBuildSetup(t *testing.T) (*Server, state.BeaconState, interfaces.SignedBeaconBlock, *consensusblocks.GetPayloadResponse) {
	izarForkConfig(t)
	transition.SkipSlotCache.Disable()
	ctx := t.Context()
	db := dbutil.SetupDB(t)
	parentHash := [32]byte{0x11}
	key := xmsstest.NewKey(t, 1)
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(64, 32_000_000_000), func(s *ethpb.BeaconStateIzar) error {
		for _, v := range s.Validators {
			v.PublicKey = key.Pubkey
		}
		s.LatestBlockHash = parentHash[:]
		s.LatestExecutionPayloadBid.ParentBlockHash = parentHash[:]
		s.LatestExecutionPayloadBid.BlockHash = bytes.Repeat([]byte{0xaa}, 32)
		return nil
	})
	require.NoError(t, err)
	head, err := transition.ProcessSlots(ctx, st.Copy(), 1)
	require.NoError(t, err)
	parentRoot, err := head.LatestBlockHeader().HashTreeRoot()
	require.NoError(t, err)
	require.NoError(t, db.SaveState(ctx, st, parentRoot))

	random, err := helpers.RandaoMix(head, 0)
	require.NoError(t, err)
	requests := &enginev1.ExecutionRequestsIzar{
		ValidatorDeposits: []*enginev1.ValidatorDepositRequest{{Pubkey: make([]byte, 40), VrfRoot: make([]byte, 40), ExecutionAddress: make([]byte, 20), Amount: 4}},
	}
	local := izarLocalPayload(t, 1, parentHash, requests)
	payload, ok := local.ExecutionData.Proto().(*enginev1.ExecutionPayloadGloas)
	require.Equal(t, true, ok)
	payload.PrevRandao = random

	vs := getProposerServer(ctx, db, st, parentRoot[:])
	vs.IzarAttPool = izarpool.New()
	require.NoError(t, vs.SlashingsPool.InsertProposerSlashingIzar(ctx, head, izarProposerSlashing(t, head, key, 3)))
	vs.HighestBidCache = cache.NewHighestExecutionPayloadBidCache()
	vs.ExecutionPayloadEnvelopeCache = cache.NewExecutionPayloadEnvelopeCache()
	vs.ExecutionEngineCaller = &mockExecution.EngineClient{PayloadIDBytes: &enginev1.PayloadIDBytes{1}, GetPayloadResponse: local}

	sBlk := izarEmptyBlock(t, 1, parentRoot)
	sBlk.SetRandaoReveal(bytes.Repeat([]byte{5}, vrfProofLength))
	return vs, head, sBlk, local
}

func TestBuildBlockParallel_Izar(t *testing.T) {
	t.Run("self-build passes the state transition", func(t *testing.T) {
		vs, head, sBlk, local := izarBuildSetup(t)
		got, err := vs.BuildBlockParallel(t.Context(), sBlk, head, false, 0, false, false, nil)
		require.NoError(t, err)
		blk := got.GetIzar()
		require.NotNil(t, blk)
		require.Equal(t, "", got.BuilderUrl)
		require.NotEqual(t, [32]byte{}, [32]byte(blk.StateRoot))
		require.Equal(t, fieldparams.VRFProofNodes, len(blk.Body.RandaoReveal))

		signed := blk.Body.SignedExecutionPayloadBid
		require.Equal(t, params.BeaconConfig().BuilderIndexSelfBuild, signed.Message.BuilderIndex)
		require.DeepEqual(t, make([]byte, fieldparams.XMSSSignatureLength), signed.Signature)
		wantRoot, err := local.ExecutionRequestsIzar.HashTreeRoot()
		require.NoError(t, err)
		require.DeepEqual(t, wantRoot[:], signed.Message.ExecutionRequestsRoot)
		require.NotNil(t, blk.Body.ParentExecutionRequests)
		require.Equal(t, 1, len(blk.Body.ProposerSlashings))
		require.Equal(t, primitives.ValidatorIndex(3), blk.Body.ProposerSlashings[0].Header_1.Header.ProposerIndex)

		contents, ok := vs.ExecutionPayloadEnvelopeCache.Contents()
		require.Equal(t, true, ok)
		require.Equal(t, version.Izar, contents.Envelope.Version())
		blockRoot, err := blk.HashTreeRoot()
		require.NoError(t, err)
		require.Equal(t, blockRoot, contents.Envelope.BeaconBlockRoot())
	})

	t.Run("eager self-build returns the contents", func(t *testing.T) {
		vs, head, sBlk, local := izarBuildSetup(t)
		got, err := vs.BuildBlockParallel(t.Context(), sBlk, head, false, 0, false, true, nil)
		require.NoError(t, err)
		contents := got.GetIzarContents()
		require.NotNil(t, contents)
		require.DeepEqual(t, local.ExecutionRequestsIzar, contents.ExecutionPayloadEnvelope.ExecutionRequests)
	})

	t.Run("builder API is never asked", func(t *testing.T) {
		vs, head, sBlk, _ := izarBuildSetup(t)
		builder := &builderTest.MockBuilderService{HasConfigured: true}
		vs.BlockBuilder = builder
		chain, ok := vs.ForkchoiceFetcher.(*mock.ChainService)
		require.Equal(t, true, ok)
		chain.ForkchoiceGasLimits = map[[32]byte]uint64{sBlk.Block().ParentRoot(): 30_000_000}
		config := &ethpb.BuilderConfig{Builders: []*ethpb.BuilderEntry{{Url: []byte("http://builder")}}}
		got, err := vs.BuildBlockParallel(t.Context(), sBlk, head, false, 0, false, false, config)
		require.NoError(t, err)
		require.Equal(t, params.BeaconConfig().BuilderIndexSelfBuild, got.GetIzar().Body.SignedExecutionPayloadBid.Message.BuilderIndex)
		require.Equal(t, 0, len(builder.RequestedBidUrls()))
	})

	t.Run("invalid proposer slashing is dropped on retry", func(t *testing.T) {
		vs, head, sBlk, _ := izarBuildSetup(t)
		got, err := vs.BuildBlockParallel(t.Context(), sBlk, head, false, 0, false, false, nil)
		require.NoError(t, err)
		require.Equal(t, 1, len(got.GetIzar().Body.ProposerSlashings))
		invalid := got.GetIzar().Body.ProposerSlashings[0]
		invalid.Header_2 = invalid.Header_1
		require.NoError(t, sBlk.SetProposerSlashingsIzar([]*ethpb.ProposerSlashingIzar{invalid}))

		_, _, err = vs.computePostBlockStateAndRoot(t.Context(), sBlk)
		require.NoError(t, err)
		slashings, err := sBlk.Block().Body().ProposerSlashingsIzar()
		require.NoError(t, err)
		require.Equal(t, 0, len(slashings))
	})

	t.Run("no local payload and no bid", func(t *testing.T) {
		vs, head, sBlk, _ := izarBuildSetup(t)
		vs.ExecutionEngineCaller = &mockExecution.EngineClient{PayloadIDBytes: &enginev1.PayloadIDBytes{1}, ErrGetPayload: errNoTerminalBlockHash}
		_, err := vs.BuildBlockParallel(t.Context(), sBlk, head, false, 0, false, false, nil)
		require.ErrorContains(t, "no cached P2P bid available", err)
	})
}

func TestGetBeaconBlock_IzarVRFProofLength(t *testing.T) {
	izarForkConfig(t)
	transition.SkipSlotCache.Disable()
	db := dbutil.SetupDB(t)
	st, err := util.NewBeaconStateIzar(util.WithActiveValidatorsIzar(64, 32_000_000_000))
	require.NoError(t, err)
	vs := getProposerServer(t.Context(), db, st, make([]byte, 32))
	fcs := doublylinkedtree.New()
	fcs.SetBalancesByRooter(func(context.Context, [32]byte, primitives.Epoch) ([]uint64, error) { return st.Balances(), nil })
	chain := &mock.ChainService{State: st, Root: make([]byte, 32), ForkChoiceStore: fcs}
	vs.ForkchoiceFetcher, vs.HeadFetcher = chain, chain

	_, err = vs.GetBeaconBlock(t.Context(), &ethpb.BlockRequest{Slot: 1, RandaoReveal: make([]byte, vrfProofLength-1)})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
	require.ErrorContains(t, "VRF proof is 1319 bytes, want 1320", err)
	_, err = vs.GetBeaconBlock(t.Context(), &ethpb.BlockRequest{Slot: 1, RandaoReveal: make([]byte, vrfProofLength+1)})
	require.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestSubmitSignedProposerPreferencesIzar(t *testing.T) {
	params.SetupTestConfigCleanup(t)
	cfg := params.BeaconConfig().Copy()
	cfg.GloasForkEpoch, cfg.HezeForkEpoch, cfg.IzarForkEpoch = 0, 0, 1
	params.OverrideBeaconConfig(cfg)
	forkSlot := cfg.SlotsPerEpoch
	xmssSig := bytes.Repeat([]byte{0x5a}, fieldparams.XMSSSignatureLength)
	blsSig := bytes.Repeat([]byte{0x6b}, fieldparams.BLSSignatureLength)
	root := [32]byte{0xcc}

	message := func(slot primitives.Slot) *ethpb.ProposerPreferences {
		return &ethpb.ProposerPreferences{
			DependentRoot:  root[:],
			ProposalSlot:   slot,
			ValidatorIndex: 2,
			FeeRecipient:   bytes.Repeat([]byte{0x11}, 20),
			TargetGasLimit: 30_000_000,
		}
	}
	setup := func(t *testing.T, currentSlot primitives.Slot) (*Server, *p2pmock.MockBroadcaster, chan *feed.Event) {
		chain := &mock.ChainService{Slot: &currentSlot}
		p2p := &p2pmock.MockBroadcaster{}
		vs := &Server{
			SyncChecker:              &mockSync.Sync{IsSyncing: false},
			TimeFetcher:              chain,
			OperationNotifier:        chain.OperationNotifier(),
			P2P:                      p2p,
			ProposerPreferencesCache: cache.NewProposerPreferencesCache(),
		}
		events := make(chan *feed.Event, 1)
		sub := vs.OperationNotifier.OperationFeed().Subscribe(events)
		t.Cleanup(sub.Unsubscribe)
		return vs, p2p, events
	}

	t.Run("cached with the XMSS signature and broadcast for the proposal epoch", func(t *testing.T) {
		vs, p2p, events := setup(t, forkSlot-1)
		signed := &ethpb.SignedProposerPreferencesIzar{Message: message(forkSlot), Signature: xmssSig}
		require.NoError(t, vs.SubmitSignedProposerPreferencesIzar(t.Context(), []*ethpb.SignedProposerPreferencesIzar{signed}))
		require.DeepEqual(t, []proto.Message{signed}, p2p.BroadcastMessages)
		require.DeepEqual(t, []primitives.Epoch{1}, p2p.BroadcastEpochs)
		pref, ok := vs.ProposerPreferencesCache.Get(root, forkSlot)
		require.Equal(t, true, ok)
		require.DeepEqual(t, cache.ProposerPreference{
			DependentRoot:  root,
			ValidatorIndex: 2,
			FeeRecipient:   primitives.ExecutionAddress(bytes.Repeat([]byte{0x11}, 20)),
			TargetGasLimit: 30_000_000,
			XMSSSignature:  xmssSig,
		}, pref)
		require.Equal(t, 0, len(events))
	})

	t.Run("BLS preferences keep the BLS signature and reach the event feed", func(t *testing.T) {
		vs, _, events := setup(t, forkSlot-2)
		signed := &ethpb.SignedProposerPreferences{Message: message(forkSlot - 1), Signature: blsSig}
		_, err := vs.SubmitSignedProposerPreferences(t.Context(), &ethpb.SubmitSignedProposerPreferencesRequest{SignedProposerPreferences: []*ethpb.SignedProposerPreferences{signed}})
		require.NoError(t, err)
		pref, ok := vs.ProposerPreferencesCache.Get(root, forkSlot-1)
		require.Equal(t, true, ok)
		require.Equal(t, [fieldparams.BLSSignatureLength]byte(blsSig), pref.Signature)
		require.Equal(t, 0, len(pref.XMSSSignature))
		require.Equal(t, 1, len(events))
		event := <-events
		require.Equal(t, opfeed.ProposerPreferencesReceived, int(event.Type))
		require.DeepEqual(t, &opfeed.ProposerPreferencesReceivedData{Data: signed}, event.Data)
	})

	t.Run("Izar preferences for a slot before the fork", func(t *testing.T) {
		vs, p2p, _ := setup(t, forkSlot-2)
		signed := &ethpb.SignedProposerPreferencesIzar{Message: message(forkSlot - 1), Signature: xmssSig}
		err := vs.SubmitSignedProposerPreferencesIzar(t.Context(), []*ethpb.SignedProposerPreferencesIzar{signed})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		require.ErrorContains(t, "do not match the fork of slot", err)
		require.Equal(t, 0, p2p.NumMessages())
		require.Equal(t, false, vs.ProposerPreferencesCache.Has(root, forkSlot-1))
	})

	t.Run("BLS preferences for a slot after the fork", func(t *testing.T) {
		vs, p2p, _ := setup(t, forkSlot-1)
		signed := &ethpb.SignedProposerPreferences{Message: message(forkSlot), Signature: blsSig}
		_, err := vs.SubmitSignedProposerPreferences(t.Context(), &ethpb.SubmitSignedProposerPreferencesRequest{SignedProposerPreferences: []*ethpb.SignedProposerPreferences{signed}})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		require.ErrorContains(t, "do not match the fork of slot", err)
		require.Equal(t, 0, p2p.NumMessages())
		require.Equal(t, false, vs.ProposerPreferencesCache.Has(root, forkSlot))
	})

	t.Run("nil message", func(t *testing.T) {
		vs, _, _ := setup(t, forkSlot-1)
		err := vs.SubmitSignedProposerPreferencesIzar(t.Context(), []*ethpb.SignedProposerPreferencesIzar{nil})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
		err = vs.SubmitSignedProposerPreferencesIzar(t.Context(), []*ethpb.SignedProposerPreferencesIzar{{Signature: xmssSig}})
		require.Equal(t, codes.InvalidArgument, status.Code(err))
	})

	t.Run("syncing", func(t *testing.T) {
		vs, _, _ := setup(t, forkSlot-1)
		vs.SyncChecker = &mockSync.Sync{IsSyncing: true}
		signed := &ethpb.SignedProposerPreferencesIzar{Message: message(forkSlot), Signature: xmssSig}
		err := vs.SubmitSignedProposerPreferencesIzar(t.Context(), []*ethpb.SignedProposerPreferencesIzar{signed})
		require.Equal(t, codes.Unavailable, status.Code(err))
	})
}
