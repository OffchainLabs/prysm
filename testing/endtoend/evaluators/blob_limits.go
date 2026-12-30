package evaluators

import (
	"context"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/api/client/beacon"
	"github.com/OffchainLabs/prysm/v7/config/params"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	e2e "github.com/OffchainLabs/prysm/v7/testing/endtoend/params"
	"github.com/OffchainLabs/prysm/v7/testing/endtoend/policies"
	e2etypes "github.com/OffchainLabs/prysm/v7/testing/endtoend/types"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc"
	"google.golang.org/protobuf/types/known/emptypb"
)

// Minimum blob utilization percentage required to pass the evaluator.
// We expect the transaction generator to produce enough blobs to hit at least this threshold.
const minBlobUtilizationPercent = 50

// BlobsIncludedInBlocks verifies that blocks contain blobs and that the blob count
// does not exceed the maximum allowed for the epoch (respecting BPO schedule).
var BlobsIncludedInBlocks = e2etypes.Evaluator{
	Name: "blobs_included_in_blocks_epoch_%d",
	// The transaction generator starts late, after the post-genesis deposits.
	Policy:     policies.AfterNthEpoch(2),
	Evaluation: blobsIncludedInBlocks,
}

// BlobLimitsRespected verifies that the BPO (Blob Parameter Optimization) limits
// are correctly enforced, checking that:
// 1. Blocks don't exceed MaxBlobsPerBlock for their respective epoch
// 2. We're utilizing the increased capacity (at least 50% utilization)
// 3. When BPO activates (limit increases), blocks actually use the new higher limit
var BlobLimitsRespected = e2etypes.Evaluator{
	Name:       "blob_limits_respected_epoch_%d",
	Policy:     policies.AllEpochs,
	Evaluation: blobLimitsRespected,
}

func blobsIncludedInBlocks(_ *e2etypes.EvaluationContext, conns ...*grpc.ClientConn) error {
	conn := conns[0]
	client := ethpb.NewBeaconChainClient(conn)

	chainHead, err := client.GetChainHead(context.Background(), &emptypb.Empty{})
	if err != nil {
		return errors.Wrap(err, "failed to get chain head")
	}

	// Check blocks from the previous epoch
	epoch := chainHead.HeadEpoch
	if epoch > 0 {
		epoch = epoch - 1
	}

	beaconAPIClient, err := beacon.NewClient(fmt.Sprintf("http://localhost:%d", e2e.TestParams.Ports.PrysmBeaconNodeHTTPPort))
	if err != nil {
		return fmt.Errorf("create beacon API client: %w", err)
	}

	blks, err := getBlocksForEpoch(context.Background(), beaconAPIClient, epoch)
	if err != nil {
		return errors.Wrap(err, "failed to get blocks from beacon-chain")
	}

	blocksWithBlobs := 0
	for _, blk := range blks {
		commitments, err := blk.Block().Body().BlobKzgCommitments()
		if err != nil {
			return errors.Wrap(err, "failed to get blob kzg commitments")
		}

		if len(commitments) > 0 {
			blocksWithBlobs++
		}
	}

	// We expect at least some blocks to have blobs since we're sending blob transactions
	if blocksWithBlobs == 0 {
		return errors.Errorf("no blocks with blobs found in epoch %d", epoch)
	}

	return nil
}

func blobLimitsRespected(_ *e2etypes.EvaluationContext, conns ...*grpc.ClientConn) error {
	conn := conns[0]
	nodeClient := ethpb.NewNodeClient(conn)

	genesis, err := nodeClient.GetGenesis(context.Background(), &emptypb.Empty{})
	if err != nil {
		return errors.Wrap(err, "failed to get genesis")
	}

	currSlot := slots.CurrentSlot(genesis.GenesisTime.AsTime())
	currEpoch := slots.ToEpoch(currSlot)

	// Check the previous epoch to ensure blocks are finalized
	epochToCheck := currEpoch
	if epochToCheck > 0 {
		epochToCheck = epochToCheck - 1
	}

	beaconAPIClient, err := beacon.NewClient(fmt.Sprintf("http://localhost:%d", e2e.TestParams.Ports.PrysmBeaconNodeHTTPPort))
	if err != nil {
		return fmt.Errorf("create beacon API client: %w", err)
	}

	blks, err := getBlocksForEpoch(context.Background(), beaconAPIClient, epochToCheck)
	if err != nil {
		return errors.Wrap(err, "failed to get blocks from beacon-chain")
	}

	cfg := params.BeaconConfig()
	maxBlobsForEpoch := cfg.MaxBlobsPerBlockAtEpoch(epochToCheck)

	// Get the previous epoch's limit to detect BPO transitions
	var prevEpochMaxBlobs int
	if epochToCheck > 0 {
		prevEpochMaxBlobs = cfg.MaxBlobsPerBlockAtEpoch(epochToCheck - 1)
	}

	// Check if this is a BPO transition epoch (limit increased from previous epoch)
	isBPOTransitionEpoch := epochToCheck > 0 && maxBlobsForEpoch > prevEpochMaxBlobs

	var totalBlobs int
	var maxBlobsInBlock int
	var blockCount int

	for _, blk := range blks {
		slot := blk.Block().Slot()
		blockEpoch := slots.ToEpoch(slot)

		commitments, err := blk.Block().Body().BlobKzgCommitments()
		if err != nil {
			return errors.Wrap(err, "failed to get blob kzg commitments")
		}

		blobCount := len(commitments)

		// Verify we don't exceed the limit
		if blobCount > maxBlobsForEpoch {
			return errors.Errorf(
				"block at slot %d (epoch %d) has %d blobs, exceeding max allowed %d for this epoch",
				slot, blockEpoch, blobCount, maxBlobsForEpoch,
			)
		}

		totalBlobs += blobCount
		blockCount++
		if blobCount > maxBlobsInBlock {
			maxBlobsInBlock = blobCount
		}
	}

	// Calculate utilization
	if blockCount == 0 {
		return errors.Errorf("no blocks found in epoch %d", epochToCheck)
	}

	utilizationPercent := (maxBlobsInBlock * 100) / maxBlobsForEpoch

	logrus.WithFields(logrus.Fields{
		"epoch":                epochToCheck,
		"maxBlobsForEpoch":     maxBlobsForEpoch,
		"prevEpochMaxBlobs":    prevEpochMaxBlobs,
		"maxBlobsInBlock":      maxBlobsInBlock,
		"totalBlobs":           totalBlobs,
		"blockCount":           blockCount,
		"utilizationPercent":   utilizationPercent,
		"isBPOTransitionEpoch": isBPOTransitionEpoch,
	}).Info("Blob utilization stats for epoch")

	// For BPO transition epochs, verify that BPO actually activated by checking
	// that at least one block exceeded the previous epoch's limit
	if isBPOTransitionEpoch {
		if maxBlobsInBlock <= prevEpochMaxBlobs {
			return errors.Errorf(
				"BPO transition at epoch %d: limit increased from %d to %d, but no block exceeded the old limit. "+
					"Max blobs in any block was %d. This indicates BPO may not be working correctly or "+
					"the transaction generator is not producing enough blobs to test the increased limit.",
				epochToCheck, prevEpochMaxBlobs, maxBlobsForEpoch, maxBlobsInBlock,
			)
		}
		logrus.WithFields(logrus.Fields{
			"epoch":           epochToCheck,
			"prevLimit":       prevEpochMaxBlobs,
			"newLimit":        maxBlobsForEpoch,
			"maxBlobsInBlock": maxBlobsInBlock,
		}).Info("BPO activation verified: blocks are using capacity beyond previous limit")
	}

	// For all BPO epochs (where limit > Electra's 9), verify we're utilizing the capacity
	electraMax := cfg.DeprecatedMaxBlobsPerBlockElectra
	if maxBlobsForEpoch > electraMax {
		if utilizationPercent < minBlobUtilizationPercent {
			return errors.Errorf(
				"BPO epoch %d has max blobs %d but only achieved %d%% utilization (max blobs in any block: %d). "+
					"Expected at least %d%% utilization to verify BPO is working. "+
					"This may indicate the transaction generator is not producing enough blobs.",
				epochToCheck, maxBlobsForEpoch, utilizationPercent, maxBlobsInBlock, minBlobUtilizationPercent,
			)
		}
	}

	return nil
}
