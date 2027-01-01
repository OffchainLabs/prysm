package evaluators

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/proto/prysm/wrappers"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/testing/endtoend/policies"
	e2etypes "github.com/OffchainLabs/prysm/v7/testing/endtoend/types"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

// BuilderIsActive checks that the builder is indeed producing the respective payloads
var BuilderIsActive = e2etypes.Evaluator{
	Name: "builder_is_active_at_epoch_%d",
	// The builder is not used in the first epochs, because the validators register there.
	Policy:     policies.AfterNthEpoch(2),
	Evaluation: builderActive,
}

// maxNonBuilderBlocks is the maximum number of blocks that can be built locally
// instead of by the builder before the test fails. This allows tolerance for
// occasional builder timeouts or failures.
const maxNonBuilderBlocks = 2

func builderActive(_ *e2etypes.EvaluationContext, conns ...*grpc.ClientConn) error {
	conn := conns[0]
	client := ethpb.NewNodeClient(conn)
	beaconClient := ethpb.NewBeaconChainClient(conn)
	genesis, err := client.GetGenesis(context.Background(), &emptypb.Empty{})
	if err != nil {
		return errors.Wrap(err, "failed to get genesis data")
	}
	currSlot := slots.CurrentSlot(genesis.GenesisTime.AsTime())
	currEpoch := slots.ToEpoch(currSlot)
	emptyRt, err := wrappers.TransactionsRoot([][]byte{})
	if err != nil {
		return err
	}

	nonBuilderBlocks := 0
	builderBlocks := 0

	for epoch := currEpoch.Sub(1); epoch <= currEpoch; epoch++ {
		blockCtrs, err := beaconClient.ListBeaconBlocks(context.Background(), &ethpb.ListBlocksRequest{QueryFilter: &ethpb.ListBlocksRequest_Epoch{Epoch: epoch}})
		if err != nil {
			return errors.Wrap(err, "failed to get beacon blocks")
		}
		for _, ctr := range blockCtrs.BlockContainers {
			b, err := blocks.BeaconBlockContainerToSignedBeaconBlock(ctr)
			if err != nil {
				return errors.Wrapf(err, "failed to convert block at epoch %d", epoch)
			}
			execPayload, err := b.Block().Body().Execution()
			if err != nil {
				return err
			}
			txRoot, err := execPayload.TransactionsRoot()
			if err != nil {
				return err
			}
			if [32]byte(txRoot) == emptyRt && string(execPayload.ExtraData()) != "prysm-builder" {
				// If a local payload is built with 0 transactions, builder cannot build a payload with more transactions
				// since they both utilize the same EL.
				continue
			}
			if string(execPayload.ExtraData()) != "prysm-builder" {
				nonBuilderBlocks++
				continue
			}
			builderBlocks++
			if execPayload.GasLimit() == 0 {
				return errors.Errorf("%s block with slot %d has a gas limit of 0, when it should be in the 30M range", version.String(b.Version()), b.Block().Slot())
			}
		}
	}
	if nonBuilderBlocks > maxNonBuilderBlocks {
		return errors.Errorf("too many non-builder blocks: %d (max allowed: %d), builder blocks: %d", nonBuilderBlocks, maxNonBuilderBlocks, builderBlocks)
	}
	return nil
}
