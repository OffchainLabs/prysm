package blockchain

import (
	"bytes"
	"context"
	"fmt"
	"slices"

	forkchoicetypes "github.com/OffchainLabs/prysm/v7/beacon-chain/forkchoice/types"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	prysmTime "github.com/OffchainLabs/prysm/v7/time"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

func (s *Service) setupForkchoice(st state.BeaconState) error {
	if err := s.setupForkchoiceCheckpoints(); err != nil {
		return errors.Wrap(err, "could not set up forkchoice checkpoints")
	}
	if err := s.setupForkchoiceTree(st); err != nil {
		return errors.Wrap(err, "could not set up forkchoice tree")
	}
	if err := s.initializeHead(s.ctx, st); err != nil {
		return errors.Wrap(err, "could not initialize head from db")
	}
	return nil
}

func (s *Service) startupHeadRoot() [32]byte {
	headStr := features.Get().ForceHead
	jp := s.CurrentJustifiedCheckpt()
	jRoot := s.ensureRootNotZeros([32]byte(jp.Root))
	if headStr == "" {
		return jRoot
	}
	if headStr == "head" {
		root, err := s.cfg.BeaconDB.HeadBlockRoot()
		if err != nil {
			log.WithError(err).Error("Could not get head block root, starting with justified block as head")
			return jRoot
		}
		log.Infof("Using Head root of %#x", root)
		return root
	}
	root, err := bytesutil.DecodeHexWithLength(headStr, 32)
	if err != nil {
		log.WithError(err).Error("Could not parse head root, starting with justified block as head")
		return jRoot
	}
	return [32]byte(root)
}

func (s *Service) setupForkchoiceTree(st state.BeaconState) error {
	headRoot := s.startupHeadRoot()
	cp := s.FinalizedCheckpt()
	fRoot := s.ensureRootNotZeros([32]byte(cp.Root))
	// F and J can still be pre-fork with Decoupled blocks after them, and sync never saves the head.
	head, err := s.cfg.BeaconDB.HeadBlock(s.ctx)
	headDecoupled := err == nil && blocks.BeaconBlockIsNil(head) == nil && head.Version() >= version.Decoupled
	if cp.Epoch >= params.BeaconConfig().DecoupledForkEpoch || headDecoupled {
		// The registry only grows, so a Decoupled head's state sizes the committee rather than F's.
		registry := st
		if headDecoupled {
			hRoot, err := s.cfg.BeaconDB.HeadBlockRoot()
			if err != nil {
				return errors.Wrap(err, "could not get head block root")
			}
			if registry, err = s.cfg.StateGen.StateByRoot(s.ctx, hRoot); err != nil {
				return errors.Wrap(err, "could not get head state")
			}
		}
		s.cfg.ForkChoiceStore.Lock()
		err := s.startDecoupled(s.ctx, fRoot, fRoot, uint64(registry.NumValidators()), prysmTime.Now())
		s.cfg.ForkChoiceStore.Unlock()
		if err != nil {
			return errors.Wrap(err, "could not start the decoupled fork choice")
		}
	}
	if err := s.setupForkchoiceRoot(st); err != nil {
		return errors.Wrap(err, "could not set up forkchoice root")
	}
	if headRoot == fRoot {
		return nil
	}
	blk, err := s.cfg.BeaconDB.Block(s.ctx, headRoot)
	if err != nil {
		log.WithError(err).Error("Could not get head block, starting with finalized block as head")
		return nil
	}
	if err := blocks.BeaconBlockIsNil(blk); err != nil {
		log.WithError(err).WithField("headRoot", fmt.Sprintf("%#x", headRoot)).Error("Head block is nil, starting with finalized block as head")
		return nil
	}
	if slots.ToEpoch(blk.Block().Slot()) < cp.Epoch {
		log.WithField("headRoot", fmt.Sprintf("%#x", headRoot)).Error("Head block is older than finalized block, starting with finalized block as head")
		return nil
	}
	chain, err := s.buildForkchoiceChain(s.ctx, blk)
	if err != nil {
		log.WithError(err).Error("Could not build forkchoice chain, starting with finalized block as head")
		return nil
	}
	s.resolveChainPayloadStatus(s.ctx, chain)
	s.cfg.ForkChoiceStore.Lock()
	defer s.cfg.ForkChoiceStore.Unlock()
	if err := s.markFinalizedRootFull(chain, fRoot); err != nil {
		log.WithError(err).Error("Could not mark finalized root as full in forkchoice")
	}
	if err := s.insertChain(s.ctx, chain, 0); err != nil {
		return err
	}
	s.publishSyncHead(chain[len(chain)-1].Block.Root())
	return nil
}

func (s *Service) buildForkchoiceChain(ctx context.Context, head interfaces.ReadOnlySignedBeaconBlock) ([]*forkchoicetypes.BlockAndCheckpoints, error) {
	chain := []*forkchoicetypes.BlockAndCheckpoints{}
	cp := s.FinalizedCheckpt()
	fRoot := s.ensureRootNotZeros([32]byte(cp.Root))
	jp := s.CurrentJustifiedCheckpt()
	root, err := head.Block().HashTreeRoot()
	if err != nil {
		return nil, errors.Wrap(err, "could not get head block root")
	}
	for {
		roblock, err := blocks.NewROBlockWithRoot(head, root)
		if err != nil {
			return nil, err
		}
		// This chain sets the justified checkpoint for every block, including some that are older than jp.
		// This should be however safe for forkchoice at startup. An alternative would be to hook during the
		// block processing pipeline when setting the head state, to compute the right states for the justified
		// checkpoint.
		chain = append(chain, &forkchoicetypes.BlockAndCheckpoints{Block: roblock, JustifiedCheckpoint: jp, FinalizedCheckpoint: cp})
		root = head.Block().ParentRoot()
		if root == fRoot {
			break
		}
		head, err = s.cfg.BeaconDB.Block(s.ctx, root)
		if err != nil {
			return nil, errors.Wrap(err, "could not get block")
		}
		if slots.ToEpoch(head.Block().Slot()) < cp.Epoch {
			return nil, errors.New("head block is not a descendant of the finalized checkpoint")
		}
	}
	slices.Reverse(chain)
	return chain, nil
}

func (s *Service) setupForkchoiceRoot(st state.BeaconState) error {
	cp := s.FinalizedCheckpt()
	fRoot := s.ensureRootNotZeros([32]byte(cp.Root))
	finalizedBlock, err := s.cfg.BeaconDB.Block(s.ctx, fRoot)
	if err != nil {
		return errors.Wrap(err, "could not get finalized checkpoint block")
	}
	roblock, err := blocks.NewROBlockWithRoot(finalizedBlock, fRoot)
	if err != nil {
		return err
	}
	if err := s.cfg.ForkChoiceStore.InsertNode(s.ctx, st, roblock); err != nil {
		return errors.Wrap(err, "could not insert finalized block to forkchoice")
	}
	// Re-apply now that the node exists, so the finalized payload hash is resolvable.
	if err := s.cfg.ForkChoiceStore.UpdateFinalizedCheckpoint(&forkchoicetypes.Checkpoint{Epoch: cp.Epoch, Root: fRoot}); err != nil {
		return errors.Wrap(err, "could not update finalized checkpoint")
	}
	if !features.Get().EnableStartOptimistic {
		lastValidatedCheckpoint, err := s.cfg.BeaconDB.LastValidatedCheckpoint(s.ctx)
		if err != nil {
			return errors.Wrap(err, "could not get last validated checkpoint")
		}
		if bytes.Equal(fRoot[:], lastValidatedCheckpoint.Root) {
			if err := s.cfg.ForkChoiceStore.SetOptimisticToValid(s.ctx, fRoot); err != nil {
				return errors.Wrap(err, "could not set finalized block as validated")
			}
		}
	}
	return nil
}

// resolveChainPayloadStatus determines which blocks in the chain had their
// execution payloads delivered by checking if consecutive blocks' bids indicate
// payload delivery. For each pair of blocks (chain[i], chain[i+1]), if the next
// block's bid parentBlockHash equals the current block's bid blockHash, the
// current block's payload was delivered. The last block in the chain has no
// successor to witness it, so its payload status is read from the database.
func (s *Service) resolveChainPayloadStatus(ctx context.Context, chain []*forkchoicetypes.BlockAndCheckpoints) {
	for i := 0; i < len(chain)-1; i++ {
		curr := chain[i].Block.Block()
		next := chain[i+1].Block.Block()
		if curr.Version() < version.Gloas || next.Version() < version.Gloas {
			continue
		}
		builtOn, err := blocks.BlockBuiltOnParentPayload(curr, next)
		if err != nil {
			continue
		}
		if builtOn {
			chain[i].HasPayload = true
		}
	}
	if len(chain) == 0 {
		return
	}
	last := chain[len(chain)-1]
	if last.Block.Version() < version.Gloas {
		return
	}
	if s.cfg.BeaconDB.HasExecutionPayloadEnvelope(ctx, last.Block.Root()) {
		last.HasPayload = true
	}
}

// markFinalizedRootFull checks whether the finalized root block's execution
// payload was delivered by inspecting the first block in the chain. If the first
// block's bid parentBlockHash equals the finalized block's bid blockHash, the
// finalized block's payload was delivered and a full node must be created in
// forkchoice. The caller must hold the forkchoice lock.
func (s *Service) markFinalizedRootFull(chain []*forkchoicetypes.BlockAndCheckpoints, fRoot [32]byte) error {
	if len(chain) == 0 {
		return nil
	}
	firstBlock := chain[0].Block.Block()
	if firstBlock.Version() < version.Gloas {
		return nil
	}
	fBlock, err := s.cfg.BeaconDB.Block(s.ctx, fRoot)
	if err != nil {
		return errors.Wrap(err, "could not get finalized block")
	}
	if fBlock.Block().Version() < version.Gloas {
		return nil
	}
	builtOn, err := blocks.BlockBuiltOnParentPayload(fBlock.Block(), firstBlock)
	if err != nil || !builtOn {
		return nil
	}
	bid, err := fBlock.Block().Body().ExecutionPayloadBid()
	if err != nil {
		return nil
	}
	// The finalized block's payload was delivered. Create the full node.
	s.cfg.ForkChoiceStore.MarkFullNode(fRoot, bid.GasLimit())
	return nil
}

func (s *Service) setupForkchoiceCheckpoints() error {
	justified, err := s.cfg.BeaconDB.JustifiedCheckpoint(s.ctx)
	if err != nil {
		return errors.Wrap(err, "could not get justified checkpoint")
	}
	if justified == nil {
		return errNilJustifiedCheckpoint
	}
	finalized, err := s.cfg.BeaconDB.FinalizedCheckpoint(s.ctx)
	if err != nil {
		return errors.Wrap(err, "could not get finalized checkpoint")
	}
	if finalized == nil {
		return errNilFinalizedCheckpoint
	}

	fRoot := s.ensureRootNotZeros(bytesutil.ToBytes32(finalized.Root))
	s.cfg.ForkChoiceStore.Lock()
	defer s.cfg.ForkChoiceStore.Unlock()
	if err := s.cfg.ForkChoiceStore.UpdateJustifiedCheckpoint(s.ctx, &forkchoicetypes.Checkpoint{Epoch: justified.Epoch,
		Root: bytesutil.ToBytes32(justified.Root)}); err != nil {
		log.WithError(err).Error("Could not update forkchoice's justified checkpoint, trying to update finalized checkpoint anyway")
	}
	if err := s.cfg.ForkChoiceStore.UpdateFinalizedCheckpoint(&forkchoicetypes.Checkpoint{Epoch: finalized.Epoch,
		Root: fRoot}); err != nil {
		log.WithError(err).Error("Could not update forkchoice's finalized checkpoint")
	}
	s.cfg.ForkChoiceStore.SetGenesisTime(s.genesisTime)
	return nil
}
