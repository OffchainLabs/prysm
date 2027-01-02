package validator

import (
	"context"
	"fmt"
	"math/big"
	"sync"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// buildBlockGloas builds a Gloas (ePBS) block, whose body carries an execution payload bid
// rather than the payload itself. The payload is revealed separately via the envelope.
func (vs *Server) buildBlockGloas(ctx context.Context, sBlk interfaces.SignedBeaconBlock, head state.BeaconState, skipBuilder, parentFull, eagerPayloadStateRoot bool, builderConfig *ethpb.BuilderConfig) (*ethpb.GenericBeaconBlock, error) {
	if parentFull {
		if err := vs.applyParentExecutionPayloadToHead(ctx, head, sBlk.Block().ParentRoot()); err != nil {
			return nil, status.Errorf(codes.Internal, "Could not apply parent execution payload: %v", err)
		}
	}

	var wg sync.WaitGroup
	wg.Go(func() {
		if sBlk.Version() >= version.Izar {
			vs.setIzarConsensusFields(ctx, sBlk, head)
		} else {
			vs.setPreGloasConsensusFields(ctx, sBlk, head)
			if err := sBlk.SetPayloadAttestations(vs.getPayloadAttestations(ctx, head, sBlk.Block().ParentRoot())); err != nil {
				log.WithError(err).Error("Could not set payload attestations")
			}
		}
		if err := vs.setParentExecutionRequests(ctx, sBlk, head, parentFull); err != nil {
			log.WithError(err).Error("Could not set parent execution requests")
		}
	})

	// The circuit breaker gate is applied here rather than at bid selection so the builder-API
	// round trip is skipped too.
	epoch := slots.ToEpoch(sBlk.Block().Slot())
	skipBuilderAPI := skipBuilder || vs.BuilderCircuitBreaker.SelfBuildOnly(epoch)
	var pending *pendingBuilderBid
	// The builder API carries BLS signed bids only, so an Izar block takes its remote bids from P2P.
	if !skipBuilderAPI && sBlk.Version() < version.Izar {
		pending = vs.requestBuilderBid(ctx, sBlk.Block(), head, parentFull, builderConfig)
	}
	defer pending.abort()

	// local is our self-build candidate and the baseline for comparing incoming bids.
	var builderWin *winningBuilderBid
	var src bidSource
	local, err := vs.getLocalPayload(ctx, sBlk.Block(), head, parentFull)
	if err != nil {
		log.WithError(err).Warn("Could not get local payload, falling back to remote bids")
		builderWin = pending.wait()
		var fbErr error
		src, fbErr = vs.setRemoteBidFallback(ctx, sBlk, head, parentFull, builderWin, builderConfig)
		if fbErr != nil {
			return nil, status.Errorf(codes.Internal, "Could not get local payload and no remote bid fallback: %v", fbErr)
		}
	} else {
		if local.OverrideBuilder {
			pending.abort()
		} else {
			builderWin = pending.wait()
		}
		var bidErr error
		src, bidErr = vs.setExecutionPayloadBid(ctx, sBlk, head, local, builderWin, builderConfig, local.OverrideBuilder || skipBuilderAPI)
		if bidErr != nil {
			return nil, status.Errorf(codes.Internal, "Could not set execution payload bid: %v", bidErr)
		}
	}
	var builderURL string
	if src == bidSourceBuilderAPI && builderWin != nil {
		builderURL = string(builderWin.entry.GetUrl())
	}
	selfBuilt := src == bidSourceSelfBuild

	wg.Wait()

	sr, _, err := vs.computePostBlockStateAndRoot(ctx, sBlk)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not compute state root: %v", err)
	}
	sBlk.SetStateRoot(sr)

	var envelope interfaces.ROExecutionPayloadEnvelope
	if selfBuilt { // self-build reveals its own payload later, so cache the envelope now
		envelope, err = vs.storeExecutionPayloadEnvelope(sBlk, local)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "Could not build execution payload envelope: %v", err)
		}
	}

	blk, err := vs.constructGenericBeaconBlock(sBlk, nil, vs.gloasPayloadValue(sBlk, local, selfBuilt))
	if err != nil {
		return nil, err
	}
	blk.BuilderUrl = builderURL

	// Eager (stateless) self-build: bundle envelope + blobs inline; stateful publishes from the cache.
	if eagerPayloadStateRoot && envelope != nil {
		var blobs, kzgProofs [][]byte
		if local.BlobsBundler != nil {
			blobs = local.BlobsBundler.GetBlobs()
			kzgProofs = local.BlobsBundler.GetProofs()
		}
		if err := bundleBlockContents(blk, envelope, kzgProofs, blobs); err != nil {
			return nil, status.Errorf(codes.Internal, "Could not bundle block contents: %v", err)
		}
	}
	return blk, nil
}

// bundleBlockContents replaces the bare block in blk with the block contents that carry the
// execution payload envelope and blob data.
func bundleBlockContents(blk *ethpb.GenericBeaconBlock, envelope interfaces.ROExecutionPayloadEnvelope, kzgProofs, blobs [][]byte) error {
	switch b := blk.Block.(type) {
	case *ethpb.GenericBeaconBlock_Gloas:
		e, ok := envelope.Proto().(*ethpb.ExecutionPayloadEnvelope)
		if !ok {
			return fmt.Errorf("unexpected envelope type %T for a Gloas block", envelope.Proto())
		}
		blk.Block = &ethpb.GenericBeaconBlock_GloasContents{GloasContents: &ethpb.BeaconBlockContentsGloas{
			Block:                    b.Gloas,
			ExecutionPayloadEnvelope: e,
			KzgProofs:                kzgProofs,
			Blobs:                    blobs,
		}}
	case *ethpb.GenericBeaconBlock_Heze:
		e, ok := envelope.Proto().(*ethpb.ExecutionPayloadEnvelopeHeze)
		if !ok {
			return fmt.Errorf("unexpected envelope type %T for a Heze block", envelope.Proto())
		}
		blk.Block = &ethpb.GenericBeaconBlock_HezeContents{HezeContents: &ethpb.BeaconBlockContentsHeze{
			Block:                    b.Heze,
			ExecutionPayloadEnvelope: e,
			KzgProofs:                kzgProofs,
			Blobs:                    blobs,
		}}
	case *ethpb.GenericBeaconBlock_Izar:
		e, ok := envelope.Proto().(*ethpb.ExecutionPayloadEnvelopeIzar)
		if !ok {
			return fmt.Errorf("unexpected envelope type %T for an Izar block", envelope.Proto())
		}
		blk.Block = &ethpb.GenericBeaconBlock_IzarContents{IzarContents: &ethpb.BeaconBlockContentsIzar{
			Block:                    b.Izar,
			ExecutionPayloadEnvelope: e,
			KzgProofs:                kzgProofs,
			Blobs:                    blobs,
		}}
	default:
		return fmt.Errorf("unexpected block type %T", blk.Block)
	}
	return nil
}

// gloasPayloadValue is the local payload value when self-building, or the bid
// value when committing to an external bid.
func (vs *Server) gloasPayloadValue(sBlk interfaces.SignedBeaconBlock, local *consensusblocks.GetPayloadResponse, selfBuilt bool) primitives.Wei {
	if selfBuilt {
		if local == nil || local.Bid == nil {
			return primitives.ZeroWei()
		}
		return local.Bid
	}
	bid, err := sBlk.Block().Body().ExecutionPayloadBid()
	if err != nil {
		return primitives.ZeroWei()
	}
	value := new(big.Int).SetUint64(uint64(bid.Value()))
	return value.Mul(value, big.NewInt(1e9))
}
