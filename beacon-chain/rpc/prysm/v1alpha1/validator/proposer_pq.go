package validator

import (
	"context"

	coregloas "github.com/OffchainLabs/prysm/v7/beacon-chain/core/gloas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/pq"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations/pqpool"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	cltel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/cl"
	orbittel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/orbit"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Self-build only, builder bids are not ported.
func (vs *Server) buildBlockPQ(ctx context.Context, sBlk interfaces.SignedBeaconBlock, head state.BeaconState, parentFull bool) (_ *ethpb.GenericBeaconBlock, err error) {
	attempt := orbittel.Building(sBlk.Block().Slot(), sBlk.Block().ProposerIndex(), sBlk.Block().ParentRoot())
	defer func() { attempt.Done(ctx, err) }()
	parentRequests, err := vs.parentExecutionRequestsPQ(ctx, sBlk.Block().ParentRoot(), parentFull)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not get parent execution requests: %v", err)
	}
	sBlk.SetParentExecutionRequestsPQ(parentRequests)
	// Withdrawals for the payload are computed on the state after the parent's requests.
	if parentFull {
		if err := coregloas.ApplyParentExecutionPayloadPQ(ctx, head, parentRequests); err != nil {
			return nil, status.Errorf(codes.Internal, "Could not apply parent execution payload: %v", err)
		}
	}
	singles := vs.PQAttPool.All()
	atts, err := pqpool.Pack(attempt.Packing(ctx), head, singles)
	attempt.Packed(err)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not pack attestations: %v", err)
	}
	if err := sBlk.SetAttestations(atts); err != nil {
		return nil, status.Errorf(codes.Internal, "Could not set attestations: %v", err)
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
	root, err := vs.storeExecutionPayloadEnvelopePQ(sBlk, local)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not build execution payload envelope: %v", err)
	}
	attempt.Candidate(root)
	cltel.Built(cltel.Block(sBlk.Block().Slot(), sBlk.Block().ProposerIndex(), root))

	return vs.constructGenericBeaconBlock(sBlk, nil, primitives.ZeroWei())
}
