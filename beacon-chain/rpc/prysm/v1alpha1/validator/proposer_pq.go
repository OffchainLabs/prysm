package validator

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	cltel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/cl"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Self-build only, builder bids are not ported.
func (vs *Server) buildBlockPQ(ctx context.Context, sBlk interfaces.SignedBeaconBlock, head state.BeaconState, parentFull bool) (*ethpb.GenericBeaconBlock, error) {
	eth1Data, err := vs.eth1DataMajorityVote(ctx, head)
	if err != nil {
		eth1Data = &ethpb.Eth1Data{DepositRoot: params.BeaconConfig().ZeroHash[:], BlockHash: params.BeaconConfig().ZeroHash[:]}
		log.WithError(err).Error("Could not get eth1data")
	}
	sBlk.SetEth1Data(eth1Data)
	parentRequests, err := vs.parentExecutionRequestsPQ(ctx, sBlk.Block().ParentRoot(), parentFull)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not get parent execution requests: %v", err)
	}
	sBlk.SetParentExecutionRequestsPQ(parentRequests)
	if sBlk.Version() >= version.Decoupled {
		if err := vs.setDecoupledFields(sBlk, head); err != nil {
			return nil, status.Errorf(codes.Internal, "Could not set decoupled fields: %v", err)
		}
	} else {
		atts, proof, err := vs.packPQ(ctx, sBlk.Block().Slot(), sBlk.Block().ParentRoot(), head)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "Could not pack attestations: %v", err)
		}
		if err := sBlk.SetAttestations(atts); err != nil {
			return nil, status.Errorf(codes.Internal, "Could not set attestations: %v", err)
		}
		sBlk.SetAttestationProof(proof)
	}

	proposerSlashings, attSlashings := vs.getSlashingsPQ(ctx, head)
	sBlk.SetProposerSlashingsPQ(proposerSlashings)
	if err := sBlk.SetAttesterSlashings(attSlashings); err != nil {
		return nil, status.Errorf(codes.Internal, "Could not set attester slashings: %v", err)
	}

	local, err := vs.getLocalPayload(ctx, sBlk.Block(), head, parentFull)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not get local payload: %v", err)
	}
	bid, err := vs.createSelfBuildExecutionPayloadBid(local, sBlk.Block())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not create execution payload bid: %v", err)
	}
	requestsRoot, err := executionRequestsPQ(local).HashTreeRoot()
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not hash execution requests: %v", err)
	}
	bid.ExecutionRequestsRoot = requestsRoot[:]
	sBlk.SetSignedExecutionPayloadBidPQ(&ethpb.SignedExecutionPayloadBidPQ{
		Message:   bid,
		Signature: make([]byte, pq.XMSSSignatureLength),
	})

	sr, _, err := vs.computePostBlockStateAndRoot(ctx, sBlk)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not compute state root: %v", err)
	}
	sBlk.SetStateRoot(sr)
	if cltel.Enabled() {
		if root, err := sBlk.Block().HashTreeRoot(); err == nil {
			cltel.Built(cltel.Block(sBlk.Block().Slot(), sBlk.Block().ProposerIndex(), root))
		}
	}
	if err := vs.storeExecutionPayloadEnvelopePQ(sBlk, local); err != nil {
		return nil, status.Errorf(codes.Internal, "Could not build execution payload envelope: %v", err)
	}

	return vs.constructGenericBeaconBlock(sBlk, nil, primitives.ZeroWei())
}
