package evaluators

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/api/client/beacon"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	e2e "github.com/OffchainLabs/prysm/v7/testing/endtoend/params"
	"github.com/OffchainLabs/prysm/v7/testing/endtoend/policies"
	e2etypes "github.com/OffchainLabs/prysm/v7/testing/endtoend/types"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

// maxEmptyPayloads is the number of blocks in the previous and current epochs that may miss their payload.
const maxEmptyPayloads = 1

// PayloadsArePresent verifies that the payloads of Gloas blocks are part of the canonical chain.
var PayloadsArePresent = e2etypes.Evaluator{
	Name: "payloads_are_present_epoch_%d",
	Policy: func(e primitives.Epoch) bool {
		return policies.AfterNthEpoch(params.BeaconConfig().GloasForkEpoch)(e)
	},
	Evaluation: payloadsArePresent,
}

func payloadsArePresent(_ *e2etypes.EvaluationContext, conns ...*grpc.ClientConn) error {
	ctx := context.Background()
	chainHead, err := ethpb.NewBeaconChainClient(conns[0]).GetChainHead(ctx, &emptypb.Empty{})
	if err != nil {
		return fmt.Errorf("get chain head: %w", err)
	}

	beaconAPIClient, err := beacon.NewClient(fmt.Sprintf("http://localhost:%d", e2e.TestParams.Ports.PrysmBeaconNodeHTTPPort))
	if err != nil {
		return fmt.Errorf("create beacon API client: %w", err)
	}

	var blks []interfaces.ReadOnlySignedBeaconBlock
	for epoch := chainHead.HeadEpoch.Sub(1); epoch <= chainHead.HeadEpoch; epoch++ {
		b, err := getBlocksForEpoch(ctx, beaconAPIClient, epoch)
		if err != nil {
			return fmt.Errorf("get blocks at epoch %d: %w", epoch, err)
		}

		blks = append(blks, b...)
	}

	// The parent hash in a bid names the parent's payload only if that payload is canonical.
	var parentHash [32]byte
	var parentSlot primitives.Slot
	var checked int
	var empty []primitives.Slot
	for _, blk := range blks {
		if blk.Version() < version.Gloas {
			continue
		}

		bid, err := blk.Block().Body().ExecutionPayloadBid()
		if err != nil {
			return fmt.Errorf("get bid at slot %d: %w", blk.Block().Slot(), err)
		}

		if parentHash != [32]byte{} {
			checked++
			if bid.ParentBlockHash() != parentHash {
				empty = append(empty, parentSlot)
			}
		}

		parentHash, parentSlot = bid.BlockHash(), blk.Block().Slot()
	}

	if checked == 0 {
		return fmt.Errorf("no Gloas block with a child in %d blocks", len(blks))
	}

	if len(empty) > maxEmptyPayloads {
		return fmt.Errorf("%d of %d blocks have no payload, max allowed is %d, slots %v", len(empty), checked, maxEmptyPayloads, empty)
	}

	return nil
}
