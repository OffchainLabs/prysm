package validator

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/OffchainLabs/prysm/v7/api"
	builderapi "github.com/OffchainLabs/prysm/v7/api/client/builder"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	blockfeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/block"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/peerdas"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/transition"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	cltel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/cl"
	pqtel "github.com/OffchainLabs/prysm/v7/monitoring/telemetry/pq"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	emptypb "github.com/golang/protobuf/ptypes/empty"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// eth1DataNotification is a latch to stop flooding logs with the same warning.
var eth1DataNotification bool

const (
	eth1dataTimeout           = 2 * time.Second
	defaultBuilderBoostFactor = primitives.Gwei(100)
)

// Deprecated: The gRPC API will remain the default and fully supported through v8 (expected in 2026) but will be eventually removed in favor of REST API.
//
// GetBeaconBlock is called by a proposer during its assigned slot to request a block to sign
// by passing in the slot and the signed randao reveal of the slot.
func (vs *Server) GetBeaconBlock(ctx context.Context, req *ethpb.BlockRequest) (*ethpb.GenericBeaconBlock, error) {
	ctx, span := trace.StartSpan(ctx, "ProposerServer.GetBeaconBlock")
	defer span.End()
	span.SetAttributes(trace.Int64Attribute("slot", int64(req.Slot)))

	t, err := slots.StartTime(vs.TimeFetcher.GenesisTime(), req.Slot)
	if err != nil {
		log.WithError(err).Error("Could not convert slot to time")
	}

	log := log.WithField("slot", req.Slot)
	log.WithField("sinceSlotStartTime", time.Since(t)).Info("Building block")

	// A syncing validator should not produce a block.
	if vs.SyncChecker.Syncing() {
		log.Error("Fail to build block: node is syncing")
		return nil, status.Error(codes.Unavailable, "Syncing to latest head, not ready to respond")
	}
	// An optimistic validator MUST NOT produce a block (i.e., sign across the DOMAIN_BEACON_PROPOSER domain).
	if slots.ToEpoch(req.Slot) >= params.BeaconConfig().BellatrixForkEpoch {
		if err := vs.optimisticStatus(ctx); err != nil {
			log.WithError(err).Error("Fail to build block: node is optimistic")
			return nil, status.Errorf(codes.Unavailable, "Validator is not ready to propose: %v", err)
		}
	}

	head, parentRoot, full, err := vs.getParentState(ctx, req.Slot)
	if err != nil {
		log.WithError(err).Error("Fail to build block: could not get parent state")
		return nil, err
	}
	sBlk, err := getEmptyBlock(req.Slot)
	if err != nil {
		log.WithError(err).Error("Fail to build block: could not get empty block")
		return nil, status.Errorf(codes.Internal, "Could not prepare block: %v", err)
	}
	// Set slot, graffiti, randao reveal, and parent root.
	sBlk.SetSlot(req.Slot)
	// Generate graffiti with client version info using flexible standard
	if vs.GraffitiInfo != nil {
		graffiti := vs.GraffitiInfo.GenerateGraffiti(req.Graffiti)
		sBlk.SetGraffiti(graffiti[:])
	} else {
		sBlk.SetGraffiti(req.Graffiti)
	}
	sBlk.SetRandaoReveal(req.RandaoReveal)
	sBlk.SetParentRoot(parentRoot[:])

	// Set proposer index.
	idx, err := helpers.BeaconProposerIndex(ctx, head)
	if err != nil {
		return nil, fmt.Errorf("could not calculate proposer index %w", err)
	}
	sBlk.SetProposerIndex(idx)

	builderBoostFactor := defaultBuilderBoostFactor
	if req.BuilderBoostFactor != nil {
		builderBoostFactor = primitives.Gwei(req.BuilderBoostFactor.Value)
	}

	resp, err := vs.BuildBlockParallel(ctx, sBlk, head, req.SkipMevBoost, builderBoostFactor, full, req.EagerPayloadStateRoot, req.BuilderConfig)
	l := log.WithFields(logrus.Fields{
		"sinceSlotStartTime": time.Since(t),
		"validator":          sBlk.Block().ProposerIndex(),
	})

	if err != nil {
		l.WithError(err).Error("Could not build block")
		return nil, errors.Wrap(err, "could not build block in parallel")
	}

	l.Info("Finished building block")
	return resp, nil
}

func (vs *Server) handleSuccesfulReorgAttempt(ctx context.Context, slot primitives.Slot, parentRoot [32]byte) (state.BeaconState, error) {
	head := transition.NextSlotState(parentRoot[:], slot)
	if head != nil {
		return head, nil
	}
	head, err := vs.StateGen.StateByRoot(ctx, parentRoot)
	if err != nil {
		return nil, status.Error(codes.Unavailable, "could not obtain head state")
	}
	return head, nil
}

func logFailedReorgAttempt(slot primitives.Slot, oldHeadRoot, headRoot [32]byte) {
	blockchain.LateBlockAttemptedReorgCount.Inc()
	log.WithFields(logrus.Fields{
		"slot":        slot,
		"oldHeadRoot": fmt.Sprintf("%#x", oldHeadRoot),
		"headRoot":    fmt.Sprintf("%#x", headRoot),
	}).Warn("Late block attempted reorg failed")
}

func (vs *Server) getHeadNoReorg(ctx context.Context, slot primitives.Slot, parentRoot [32]byte) (state.BeaconState, error) {
	head := transition.NextSlotState(parentRoot[:], slot)
	if head != nil {
		return head, nil
	}
	head, err := vs.HeadFetcher.HeadState(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not get head state: %v", err)
	}
	return head, nil
}

func (vs *Server) getParentStateFromReorgData(ctx context.Context, slot primitives.Slot, oldHeadRoot, parentRoot, headRoot [32]byte) (head state.BeaconState, err error) {
	if parentRoot != headRoot {
		head, err = vs.handleSuccesfulReorgAttempt(ctx, slot, parentRoot)
	} else {
		if oldHeadRoot != headRoot {
			logFailedReorgAttempt(slot, oldHeadRoot, headRoot)
		}
		head, err = vs.getHeadNoReorg(ctx, slot, parentRoot)
	}
	if err != nil {
		return nil, err
	}
	if head.Slot() >= slot {
		return head, nil
	}
	head, err = transition.ProcessSlotsUsingNextSlotCache(ctx, head, parentRoot[:], slot)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not process slots up to %d: %v", slot, err)
	}
	return head, nil
}

func (vs *Server) parentFull(parentRoot [32]byte) bool {
	if parentSlot, err := vs.ForkchoiceFetcher.RecentBlockSlot(parentRoot); err == nil && slots.ToEpoch(parentSlot) < params.BeaconConfig().GloasForkEpoch {
		return true
	}
	root, full := vs.HeadFetcher.HeadRootAndFull()
	if root == parentRoot {
		return full
	}
	return vs.ForkchoiceFetcher.FullBeatsEmpty(parentRoot)
}

func (vs *Server) getParentState(ctx context.Context, slot primitives.Slot) (state.BeaconState, [32]byte, bool, error) {
	// process attestations and update head in forkchoice
	oldHeadRoot := vs.ForkchoiceFetcher.CachedHeadRoot()
	vs.ForkchoiceFetcher.UpdateHead(ctx, vs.TimeFetcher.CurrentSlot())
	headRoot := vs.ForkchoiceFetcher.CachedHeadRoot()
	parentRoot, err := vs.ForkchoiceFetcher.ProposerParent(slot)
	if err != nil {
		return nil, [32]byte{}, false, status.Errorf(codes.Unavailable, "Validator is not ready to propose: %v", err)
	}
	head, err := vs.getParentStateFromReorgData(ctx, slot, oldHeadRoot, parentRoot, headRoot)
	return head, parentRoot, vs.parentFull(parentRoot), err
}

func (vs *Server) BuildBlockParallel(ctx context.Context, sBlk interfaces.SignedBeaconBlock, head state.BeaconState, skipMevBoost bool, builderBoostFactor primitives.Gwei, parentFull, eagerPayloadStateRoot bool, builderConfig *ethpb.BuilderConfig) (*ethpb.GenericBeaconBlock, error) {
	if sBlk.Version() == version.PQ {
		return vs.buildBlockPQ(ctx, sBlk, head, parentFull)
	}
	if sBlk.Version() >= version.Gloas {
		return vs.buildBlockGloas(ctx, sBlk, head, skipMevBoost, parentFull, eagerPayloadStateRoot, builderConfig)
	}
	return vs.buildBlockFulu(ctx, sBlk, head, skipMevBoost, builderBoostFactor, parentFull)
}

// setPreGloasConsensusFields fills the consensus body fields introduced before Gloas, shared by both build paths.
func (vs *Server) setPreGloasConsensusFields(ctx context.Context, sBlk interfaces.SignedBeaconBlock, head state.BeaconState) {
	// Copy the head state as slashing selection modifies this state.
	head = head.Copy()
	eth1Data, err := vs.eth1DataMajorityVote(ctx, head)
	if err != nil {
		eth1Data = &ethpb.Eth1Data{DepositRoot: params.BeaconConfig().ZeroHash[:], BlockHash: params.BeaconConfig().ZeroHash[:]}
		log.WithError(err).Error("Could not get eth1data")
	}
	sBlk.SetEth1Data(eth1Data)

	if sBlk.Version() >= version.Decoupled { // the Decoupled body has no legacy attestation list
		deposits, err := vs.deposits(ctx, head, eth1Data)
		if err != nil {
			log.WithError(err).Error("Could not pack deposits")
		}
		sBlk.SetDeposits(deposits)
	} else {
		deposits, atts, err := vs.packDepositsAndAttestations(ctx, head, sBlk.Block().Slot(), eth1Data) // TODO: split attestations and deposits
		if err != nil {
			sBlk.SetDeposits([]*ethpb.Deposit{})
			if err := sBlk.SetAttestations([]ethpb.Att{}); err != nil {
				log.WithError(err).Error("Could not set attestations on block")
			}
			log.WithError(err).Error("Could not pack deposits and attestations")
		} else {
			sBlk.SetDeposits(deposits)
			if err := sBlk.SetAttestations(atts); err != nil {
				log.WithError(err).Error("Could not set attestations on block")
			}
		}
	}

	validProposerSlashings, validAttSlashings := vs.getSlashings(ctx, head)
	sBlk.SetProposerSlashings(validProposerSlashings)
	if err := sBlk.SetAttesterSlashings(validAttSlashings); err != nil {
		log.WithError(err).Error("Could not set attester slashings on block")
	}

	sBlk.SetVoluntaryExits(vs.getExits(head, sBlk.Block().Slot()))
	vs.setSyncAggregate(ctx, sBlk, head) // no-op pre-Altair
	vs.setBlsToExecData(sBlk, head)      // no-op pre-Capella
}

// buildBlockFulu builds a pre-Gloas block (phase0 through Fulu), whose body embeds the
// execution payload itself or a blinded builder header.
func (vs *Server) buildBlockFulu(ctx context.Context, sBlk interfaces.SignedBeaconBlock, head state.BeaconState, skipMevBoost bool, builderBoostFactor primitives.Gwei, parentFull bool) (*ethpb.GenericBeaconBlock, error) {
	var wg sync.WaitGroup
	wg.Go(func() { vs.setPreGloasConsensusFields(ctx, sBlk, head) })

	winningBid := primitives.ZeroWei()
	var bundle enginev1.BlobsBundler
	if sBlk.Version() >= version.Bellatrix {
		local, err := vs.getLocalPayload(ctx, sBlk.Block(), head, parentFull)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "Could not get local payload: %v", err)
		}

		// There's no reason to try to get a builder bid if local override is true.
		var builderBid builderapi.Bid
		if !(local.OverrideBuilder || skipMevBoost) {
			latestHeader, err := head.LatestExecutionPayloadHeader()
			if err != nil {
				return nil, status.Errorf(codes.Internal, "Could not get latest execution payload header: %v", err)
			}
			parentGasLimit := latestHeader.GasLimit()
			builderBid, err = vs.getBuilderPayloadAndBlobs(ctx, sBlk.Block().Slot(), sBlk.Block().ProposerIndex(), parentGasLimit)
			if err != nil {
				builderGetPayloadMissCount.Inc()
				log.WithError(err).Error("Could not get builder payload")
			}
		}

		winningBid, bundle, err = setExecutionData(ctx, sBlk, local, builderBid, builderBoostFactor)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "Could not set execution data: %v", err)
		}
	}

	wg.Wait()

	sr, _, err := vs.computePostBlockStateAndRoot(ctx, sBlk)
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not compute state root: %v", err)
	}
	sBlk.SetStateRoot(sr)

	return vs.constructGenericBeaconBlock(sBlk, bundle, winningBid)
}

// builderUrlFromContext returns the winning builder url echoed by the validator
// client as request metadata (the Eth-Builder-Url header on the REST API).
func builderUrlFromContext(ctx context.Context) string {
	md, ok := metadata.FromIncomingContext(ctx)
	if !ok {
		return ""
	}
	if vals := md.Get(api.BuilderUrlHeader); len(vals) > 0 {
		return vals[0]
	}
	return ""
}

// Deprecated: The gRPC API will remain the default and fully supported through v8 (expected in 2026) but will be eventually removed in favor of REST API.
//
// ProposeBeaconBlock handles the proposal of beacon blocks.
func (vs *Server) ProposeBeaconBlock(ctx context.Context, req *ethpb.GenericSignedBeaconBlock) (*ethpb.ProposeResponse, error) {
	var (
		blobSidecars       []*ethpb.BlobSidecar
		dataColumnSidecars []blocks.RODataColumn
		partialColumns     []blocks.PartialDataColumn
	)

	ctx, span := trace.StartSpan(ctx, "ProposerServer.ProposeBeaconBlock")
	defer span.End()

	if req == nil {
		return nil, status.Errorf(codes.InvalidArgument, "empty request")
	}

	block, err := blocks.NewSignedBeaconBlock(req.Block)
	if err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "%s: %v", "decode block failed", err)
	}
	root, err := block.Block().HashTreeRoot()
	if err != nil {
		return nil, status.Errorf(codes.Internal, "Could not hash tree root: %v", err)
	}

	// For post-Fulu blinded blocks, submit to relay and return early
	if block.IsBlinded() && slots.ToEpoch(block.Block().Slot()) >= params.BeaconConfig().FuluForkEpoch {
		err := vs.BlockBuilder.SubmitBlindedBlockPostFulu(ctx, block)
		if err != nil {
			return nil, status.Errorf(codes.Internal, "Could not submit blinded block post-Fulu: %v", err)
		}
		return &ethpb.ProposeResponse{BlockRoot: root[:]}, nil
	}

	rob, err := blocks.NewROBlockWithRoot(block, root)
	if block.IsBlinded() {
		block, blobSidecars, err = vs.handleBlindedBlock(ctx, block)
		if errors.Is(err, builderapi.ErrBadGateway) {
			log.WithError(err).Info("Optimistically proposed block - builder relay temporarily unavailable, block may arrive over P2P")
			return &ethpb.ProposeResponse{BlockRoot: root[:]}, nil
		}
	} else if block.Version() >= version.Deneb && block.Version() < version.Gloas {
		blobSidecars, dataColumnSidecars, partialColumns, err = vs.handleUnblindedBlock(rob, req)
	}
	if err != nil {
		return nil, status.Errorf(codes.Internal, "%s: %v", "handle block failed", err)
	}

	var wg sync.WaitGroup
	errChan := make(chan error, 1)

	wg.Add(1)
	go func() {
		if err := vs.broadcastReceiveBlock(ctx, &wg, block, root); err != nil {
			errChan <- errors.Wrap(err, "broadcast/receive block failed")
			return
		}
		errChan <- nil
	}()

	wg.Wait()

	if block.Version() < version.Gloas {
		if err := vs.broadcastAndReceiveSidecars(ctx, block, root, blobSidecars, dataColumnSidecars, partialColumns); err != nil {
			return nil, status.Errorf(codes.Internal, "Could not broadcast/receive sidecars: %v", err)
		}
	}

	if builderURL := builderUrlFromContext(ctx); block.Version() >= version.Gloas && builderURL != "" {
		go vs.submitBlockToBuilder(block, builderURL)
	}

	if err := <-errChan; err != nil {
		return nil, status.Errorf(codes.Internal, "Could not broadcast/receive block: %v", err)
	}

	return &ethpb.ProposeResponse{BlockRoot: root[:]}, nil
}

// broadcastAndReceiveSidecars broadcasts and receives sidecars.
func (vs *Server) broadcastAndReceiveSidecars(
	ctx context.Context,
	block interfaces.SignedBeaconBlock,
	root [fieldparams.RootLength]byte,
	blobSidecars []*ethpb.BlobSidecar,
	dataColumnSidecars []blocks.RODataColumn,
	partialColumns []blocks.PartialDataColumn,
) error {
	if block.Version() >= version.Fulu {
		if err := vs.broadcastAndReceiveDataColumns(ctx, dataColumnSidecars, partialColumns); err != nil {
			return errors.Wrap(err, "broadcast and receive data columns")
		}
		return nil
	}

	if err := vs.broadcastAndReceiveBlobs(ctx, blobSidecars, root); err != nil {
		return errors.Wrap(err, "broadcast and receive blobs")
	}

	return nil
}

// handleBlindedBlock processes blinded beacon blocks (pre-Fulu only).
// Post-Fulu blinded blocks are handled directly in ProposeBeaconBlock.
func (vs *Server) handleBlindedBlock(ctx context.Context, block interfaces.SignedBeaconBlock) (interfaces.SignedBeaconBlock, []*ethpb.BlobSidecar, error) {
	if block.Version() < version.Bellatrix {
		return nil, nil, errors.New("pre-Bellatrix blinded block")
	}

	if vs.BlockBuilder == nil || !vs.BlockBuilder.Configured() {
		return nil, nil, errors.New("unconfigured block builder")
	}

	copiedBlock, err := block.Copy()
	if err != nil {
		return nil, nil, err
	}

	payload, bundle, err := vs.BlockBuilder.SubmitBlindedBlock(ctx, block)
	if err != nil {
		return nil, nil, errors.Wrap(err, "submit blinded block failed")
	}

	if err := copiedBlock.Unblind(payload); err != nil {
		return nil, nil, errors.Wrap(err, "unblind failed")
	}

	sidecars, err := unblindBlobsSidecars(copiedBlock, bundle)
	if err != nil {
		return nil, nil, errors.Wrap(err, "unblind blobs sidecars: commitment value doesn't match block")
	}

	return copiedBlock, sidecars, nil
}

func (vs *Server) handleUnblindedBlock(
	block blocks.ROBlock,
	req *ethpb.GenericSignedBeaconBlock,
) ([]*ethpb.BlobSidecar, []blocks.RODataColumn, []blocks.PartialDataColumn, error) {
	rawBlobs, proofs, err := blobsAndProofs(req)
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "blobs and proofs")
	}

	if block.Version() >= version.Fulu {
		// Compute cells and proofs from the blobs and cell proofs.
		cellsPerBlob, proofsPerBlob, err := peerdas.ComputeCellsAndProofsFromFlat(rawBlobs, proofs)
		if err != nil {
			return nil, nil, nil, errors.Wrap(err, "compute cells and proofs")
		}

		source := peerdas.PopulateFromBlock(block)

		// Construct data column sidecars from the signed block and cells and proofs.
		roDataColumnSidecars, err := peerdas.DataColumnSidecars(cellsPerBlob, proofsPerBlob, source)
		if err != nil {
			return nil, nil, nil, errors.Wrap(err, "data column sidecars")
		}

		if len(cellsPerBlob) == 0 {
			return nil, roDataColumnSidecars, nil, nil
		}

		var partialColumns []blocks.PartialDataColumn
		if vs.ExecutionEngineCaller.PartialColumnsSupported() {
			// We built this block ourselves, so we can upgrade the read only data column sidecar into a verified one.
			for _, sidecar := range roDataColumnSidecars {
				verifiedSidecar := blocks.NewVerifiedRODataColumn(sidecar)
				pc, err := blocks.NewPartialDataColumnFromVerifiedRODataColumn(verifiedSidecar)
				if err != nil {
					return nil, nil, nil, errors.Wrap(err, "partial column from verified ro data column")
				}
				partialColumns = append(partialColumns, pc)
			}
		}

		return nil, roDataColumnSidecars, partialColumns, nil
	}

	blobSidecars, err := BuildBlobSidecars(block, rawBlobs, proofs)
	if err != nil {
		return nil, nil, nil, errors.Wrap(err, "build blob sidecars")
	}

	return blobSidecars, nil, nil, nil
}

// broadcastReceiveBlock broadcasts a block and handles its reception.
func (vs *Server) broadcastReceiveBlock(ctx context.Context, wg *sync.WaitGroup, block interfaces.SignedBeaconBlock, root [fieldparams.RootLength]byte) error {
	if err := vs.broadcastBlock(ctx, wg, block, root); err != nil {
		return errors.Wrap(err, "broadcast block")
	}

	vs.BlockNotifier.BlockFeed().Send(&feed.Event{
		Type: blockfeed.ReceivedBlock,
		Data: &blockfeed.ReceivedBlockData{SignedBlock: block},
	})

	if err := vs.BlockReceiver.ReceiveBlock(cltel.Local(ctx), block, root, nil); err != nil {
		return errors.Wrap(err, "receive block")
	}

	return nil
}

func (vs *Server) broadcastBlock(ctx context.Context, wg *sync.WaitGroup, block interfaces.SignedBeaconBlock, root [fieldparams.RootLength]byte) error {
	defer wg.Done()

	protoBlock, err := block.Proto()
	if err != nil {
		return errors.Wrap(err, "protobuf conversion failed")
	}
	duty := pqtel.ProposalDutyAt(uint64(block.Block().Slot()))
	var publish *pqtel.Publish
	if duty != nil {
		ctx, publish = pqtel.WithPublish(ctx)
	}
	object := cltel.Block(block.Block().Slot(), block.Block().ProposerIndex(), root)
	err = vs.P2P.Broadcast(cltel.Submitted(ctx, object), protoBlock)
	if publish != nil && publish.Err == nil {
		publish.Err = err
	}
	duty.Published(publish, block.Block().ParentRoot(), block.Block().Body().AttestationProof())
	if err != nil {
		return errors.Wrap(err, "broadcast failed")
	}

	log.WithFields(logrus.Fields{
		"slot": block.Block().Slot(),
		"root": fmt.Sprintf("%#x", root),
	}).Debug("Broadcasted block")

	return nil
}

// broadcastAndReceiveBlobs handles the broadcasting and reception of blob sidecars.
func (vs *Server) broadcastAndReceiveBlobs(ctx context.Context, sidecars []*ethpb.BlobSidecar, root [fieldparams.RootLength]byte) error {
	eg, eCtx := errgroup.WithContext(ctx)
	for subIdx, sc := range sidecars {
		eg.Go(func() error {
			if err := vs.P2P.BroadcastBlob(eCtx, uint64(subIdx), sc); err != nil {
				return errors.Wrap(err, "broadcast blob failed")
			}
			readOnlySc, err := blocks.NewROBlobWithRoot(sc, root)
			if err != nil {
				return errors.Wrap(err, "ROBlob creation failed")
			}
			verifiedBlob := blocks.NewVerifiedROBlob(readOnlySc)
			if err := vs.BlobReceiver.ReceiveBlob(ctx, verifiedBlob); err != nil {
				return errors.Wrap(err, "receive blob failed")
			}
			vs.OperationNotifier.OperationFeed().Send(&feed.Event{
				Type: operation.BlobSidecarReceived,
				Data: &operation.BlobSidecarReceivedData{Blob: &verifiedBlob},
			})
			return nil
		})
	}
	return eg.Wait()
}

// broadcastAndReceiveDataColumns handles the broadcasting and reception of data columns sidecars.
func (vs *Server) broadcastAndReceiveDataColumns(ctx context.Context, roSidecars []blocks.RODataColumn, partialColumns []blocks.PartialDataColumn) error {
	// We built this block ourselves, so we can upgrade the read only data column sidecar into a verified one.
	verifiedSidecars := make([]blocks.VerifiedRODataColumn, 0, len(roSidecars))
	for _, sidecar := range roSidecars {
		verifiedSidecar := blocks.NewVerifiedRODataColumn(sidecar)
		verifiedSidecars = append(verifiedSidecars, verifiedSidecar)
	}

	// Broadcast sidecars (non blocking).
	if err := vs.P2P.BroadcastDataColumnSidecars(ctx, verifiedSidecars, partialColumns); err != nil {
		return errors.Wrap(err, "broadcast data column sidecars")
	}

	// In parallel, receive sidecars.
	if err := vs.DataColumnReceiver.ReceiveDataColumns(verifiedSidecars); err != nil {
		return errors.Wrap(err, "receive data columns")
	}

	return nil
}

// Deprecated: The gRPC API will remain the default and fully supported through v8 (expected in 2026) but will be eventually removed in favor of REST API.
//
// PrepareBeaconProposer caches a per-validator fee-recipient default. Post-Gloas
// SignedProposerPreferences replaces this endpoint; requests are accepted as a no-op.
func (vs *Server) PrepareBeaconProposer(
	_ context.Context, request *ethpb.PrepareBeaconProposerRequest,
) (*emptypb.Empty, error) {
	if slots.ToEpoch(vs.TimeFetcher.CurrentSlot()) >= params.BeaconConfig().GloasForkEpoch {
		log.Warn("PrepareBeaconProposer is deprecated post-Gloas; use SignedProposerPreferences. Request accepted as a no-op.")
		return &emptypb.Empty{}, nil
	}
	for _, r := range request.Recipients {
		recipient := hexutil.Encode(r.FeeRecipient)
		if !common.IsHexAddress(recipient) {
			return nil, status.Errorf(codes.InvalidArgument, "Invalid fee recipient address: %v", recipient)
		}
		feeRecipient := r.FeeRecipient
		if common.BytesToAddress(feeRecipient) == (common.Address{}) {
			feeRecipient = params.BeaconConfig().DefaultFeeRecipient.Bytes()
		}
		vs.ProposerPreferencesCache.SetDefault(cache.ProposerPreference{
			ValidatorIndex: r.ValidatorIndex,
			FeeRecipient:   bytesutil.ToBytes20(feeRecipient),
		})
		// Pre-Gloas only (we return early above otherwise): track the validator
		// here so old VCs that don't populate validator_indices in
		// SubscribeCommitteeSubnets still keep the BN's attached-set up to date
		// for CGC and validating(). Old VCs are unsupported post-Gloas.
		vs.SubscribedValidatorsCache.Add(r.ValidatorIndex)
	}
	if len(request.Recipients) > 0 {
		log.WithField("validatorCount", len(request.Recipients)).Debug("Updated fee recipient addresses")
	}
	return &emptypb.Empty{}, nil
}

// Deprecated: The gRPC API will remain the default and fully supported through v8 (expected in 2026) but will be eventually removed in favor of REST API.
//
// GetFeeRecipientByPubKey returns a fee recipient from the beacon node's settings or the proposer
// preferences cache based on a given public key.
func (vs *Server) GetFeeRecipientByPubKey(ctx context.Context, request *ethpb.FeeRecipientByPubKeyRequest) (*ethpb.FeeRecipientByPubKeyResponse, error) {
	ctx, span := trace.StartSpan(ctx, "validator.GetFeeRecipientByPublicKey")
	defer span.End()
	if request == nil {
		return nil, status.Errorf(codes.InvalidArgument, "request was empty")
	}

	resp, err := vs.ValidatorIndex(ctx, &ethpb.ValidatorIndexRequest{PublicKey: request.PublicKey})
	if err != nil {
		if strings.Contains(err.Error(), "Could not find validator index") {
			return &ethpb.FeeRecipientByPubKeyResponse{
				FeeRecipient: params.BeaconConfig().DefaultFeeRecipient.Bytes(),
			}, nil
		} else {
			log.WithError(err).Error("An error occurred while retrieving validator index")
			return nil, err
		}
	}
	// Only the default set by PrepareBeaconProposer. Post-Gloas, per-slot preferences arrive by
	// gossip keyed by (dependentRoot, slot), which this request has no way to name; the endpoint
	// is deprecated alongside PrepareBeaconProposer itself.
	pref, _ := vs.ProposerPreferencesCache.DefaultFor(resp.GetIndex())
	feeRecipient := pref.FeeRecipientOrDefault()
	return &ethpb.FeeRecipientByPubKeyResponse{
		FeeRecipient: feeRecipient[:],
	}, nil
}

// computePostBlockStateAndRoot computes the state root after a block has been processed through a state transition and
// returns both the state root bytes and the full post-block state.
func (vs *Server) computePostBlockStateAndRoot(ctx context.Context, block interfaces.SignedBeaconBlock) ([]byte, state.BeaconState, error) {
	st, err := vs.computePostBlockState(ctx, block)
	if err != nil {
		return nil, nil, err
	}
	root, err := st.HashTreeRoot(ctx)
	if err != nil {
		return nil, nil, errors.Wrap(err, "could not compute state root")
	}
	log.WithField("beaconStateRoot", fmt.Sprintf("%#x", root)).Debugf("Computed state root")
	return root[:], st, nil
}

// computePostBlockState computes the post-block state by running the state transition.
// It uses the same logic as CalculateStateRoot (Copy, feature flags, slot processing)
// but returns the full state instead of just its hash.
func (vs *Server) computePostBlockState(ctx context.Context, block interfaces.SignedBeaconBlock) (state.BeaconState, error) {
	roblock, err := blocks.NewROBlockWithRoot(block, [32]byte{}) // root is not used
	if err != nil {
		return nil, errors.Wrap(err, "could not create ROBlock")
	}

	beaconState, err := vs.StateGen.StateByRoot(ctx, roblock.Block().ParentRoot())
	if err != nil {
		return nil, errors.Wrapf(err, "could not get pre state for slot %d", roblock.Block().Slot())
	}
	st, err := transition.CalculatePostState(ctx, beaconState, block)
	if err != nil {
		return vs.handlePostBlockStateError(ctx, block, err)
	}
	return st, nil
}

type computeStateRootAttemptsKeyType string

const (
	computeStateRootAttemptsKey = computeStateRootAttemptsKeyType("compute-state-root-attempts")
	maxComputeStateRootAttempts = 3
)

// handlePostBlockStateError retries block construction in some error cases.
func (vs *Server) handlePostBlockStateError(ctx context.Context, block interfaces.SignedBeaconBlock, err error) (state.BeaconState, error) {
	if ctx.Err() != nil {
		return nil, status.Errorf(codes.Canceled, "context error: %v", ctx.Err())
	}
	switch {
	case errors.Is(err, transition.ErrAttestationsSignatureInvalid),
		errors.Is(err, transition.ErrProcessAttestationsFailed):
		log.WithError(err).Warn("Retrying block construction without attestations")
		if err := block.SetAttestations([]ethpb.Att{}); err != nil {
			return nil, errors.Wrap(err, "could not set attestations")
		}
		if block.Version() == version.PQ {
			block.SetAttestationProof(nil)
		}
	case errors.Is(err, transition.ErrProcessBLSChangesFailed), errors.Is(err, transition.ErrBLSToExecutionChangesSignatureInvalid):
		log.WithError(err).Warn("Retrying block construction without BLS to execution changes")
		if err := block.SetBLSToExecutionChanges([]*ethpb.SignedBLSToExecutionChange{}); err != nil {
			return nil, errors.Wrap(err, "could not set BLS to execution changes")
		}
	case errors.Is(err, transition.ErrProcessProposerSlashingsFailed):
		log.WithError(err).Warn("Retrying block construction without proposer slashings")
		block.SetProposerSlashings([]*ethpb.ProposerSlashing{})
	case errors.Is(err, transition.ErrProcessAttesterSlashingsFailed):
		log.WithError(err).Warn("Retrying block construction without attester slashings")
		if err := block.SetAttesterSlashings([]ethpb.AttSlashing{}); err != nil {
			return nil, errors.Wrap(err, "could not set attester slashings")
		}
	case errors.Is(err, transition.ErrProcessVoluntaryExitsFailed):
		log.WithError(err).Warn("Retrying block construction without voluntary exits")
		block.SetVoluntaryExits([]*ethpb.SignedVoluntaryExit{})
	case errors.Is(err, transition.ErrProcessPayloadAttestationsFailed):
		log.WithError(err).Warn("Retrying block construction without payload attestations")
		if err := block.SetPayloadAttestations([]*ethpb.PayloadAttestation{}); err != nil {
			return nil, errors.Wrap(err, "could not set payload attestations")
		}
	case errors.Is(err, transition.ErrProcessSyncAggregateFailed):
		log.WithError(err).Warn("Retrying block construction without sync aggregate")
		emptySig := [96]byte{0xC0}
		emptyAggregate := &ethpb.SyncAggregate{
			SyncCommitteeBits:      make([]byte, params.BeaconConfig().SyncCommitteeSize/8),
			SyncCommitteeSignature: emptySig[:],
		}
		if err := block.SetSyncAggregate(emptyAggregate); err != nil {
			log.WithError(err).Error("Could not set sync aggregate")
		}

	default:
		return nil, errors.Wrap(err, "could not compute state root")
	}
	// prevent deep recursion by limiting max attempts.
	if v, ok := ctx.Value(computeStateRootAttemptsKey).(int); !ok {
		ctx = context.WithValue(ctx, computeStateRootAttemptsKey, int(1))
	} else if v >= maxComputeStateRootAttempts {
		return nil, fmt.Errorf("attempted max compute state root attempts %d", maxComputeStateRootAttempts)
	} else {
		ctx = context.WithValue(ctx, computeStateRootAttemptsKey, v+1)
	}
	// recursive call to compute post-block state again
	return vs.computePostBlockState(ctx, block)
}

// Deprecated: The gRPC API will remain the default and fully supported through v8 (expected in 2026) but will be eventually removed in favor of REST API.
//
// SubmitValidatorRegistrations submits validator registrations.
func (vs *Server) SubmitValidatorRegistrations(ctx context.Context, reg *ethpb.SignedValidatorRegistrationsV1) (*emptypb.Empty, error) {
	if vs.BlockBuilder == nil || !vs.BlockBuilder.Configured() {
		return &emptypb.Empty{}, status.Errorf(codes.FailedPrecondition, "Could not register block builder: not configured")
	}

	if err := vs.BlockBuilder.RegisterValidator(ctx, reg.Messages); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "Could not register block builder: %v", err)
	}

	return &emptypb.Empty{}, nil
}

func blobsAndProofs(req *ethpb.GenericSignedBeaconBlock) ([][]byte, [][]byte, error) {
	switch {
	case req.GetDeneb() != nil:
		dbBlockContents := req.GetDeneb()
		return dbBlockContents.Blobs, dbBlockContents.KzgProofs, nil
	case req.GetElectra() != nil:
		dbBlockContents := req.GetElectra()
		return dbBlockContents.Blobs, dbBlockContents.KzgProofs, nil
	case req.GetFulu() != nil:
		dbBlockContents := req.GetFulu()
		return dbBlockContents.Blobs, dbBlockContents.KzgProofs, nil
	default:
		return nil, nil, errors.Errorf("unknown request type provided: %T", req)
	}
}
