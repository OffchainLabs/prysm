package doublylinkedtree

import (
	"bytes"
	"context"
	"slices"
	"time"

	"github.com/OffchainLabs/go-bitfield"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	forkchoice2 "github.com/OffchainLabs/prysm/v7/consensus-types/forkchoice"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// CanonicalNodeAtSlot returns the full node that exists at the given slot in the canonical chain.
// The boolean indicates whether the payload was present for the returned blockroot.
// If the slot for the given blockroot is the current wall clock slot, it returns the pending node, that is, it sets the boolean to false.
// If the slot is in the past the boolean indicates between full or empty.
func (f *ForkChoice) CanonicalNodeAtSlot(slot primitives.Slot) ([32]byte, bool) {
	s := f.store
	n := s.headNode
	for n != nil && n.slot > slot {
		if n.parent == nil {
			n = nil
		} else {
			n = n.parent.node
		}
	}
	if n == nil {
		return [32]byte{}, false
	}
	if n.slot == s.currentSlot() {
		return n.root, false
	}
	pn := s.choosePayloadContent(n)
	return pn.node.root, pn.full
}

func (s *Store) resolveParentPayloadStatus(block interfaces.ReadOnlyBeaconBlock) (*PayloadNode, [32]byte, primitives.BuilderIndex, error) {
	bid, err := block.Body().ExecutionPayloadBid()
	if err != nil {
		return nil, [32]byte{}, 0, errors.Wrap(err, "failed to get execution payload bid")
	}
	blockHash := bid.BlockHash()
	builderIndex := bid.BuilderIndex()
	parent := s.emptyNodeByRoot[block.ParentRoot()]
	if parent == nil {
		// This is the tree root node: remember the payload it builds on.
		if s.treeRootNode == nil {
			s.treeRootParentHash = bid.ParentBlockHash()
		}
		return nil, blockHash, builderIndex, nil
	}
	if bid.ParentBlockHash() == parent.node.blockHash {
		// block builds on full
		parent = s.fullNodeByRoot[parent.node.root]
	}
	return parent, blockHash, builderIndex, nil
}

// applyWeightChangesConsensusNode recomputes the weight of the node passed as an argument and all of its descendants,
// using the current balance stored in each node.
func (s *Store) applyWeightChangesConsensusNode(ctx context.Context, n *Node) error {
	// Recursively calling the children to sum their weights.
	en := s.emptyNodeByRoot[n.root]
	if err := s.applyWeightChangesPayloadNode(ctx, en); err != nil {
		return err
	}
	childrenWeight := en.weight
	fn := s.fullNodeByRoot[n.root]
	if fn != nil {
		if err := s.applyWeightChangesPayloadNode(ctx, fn); err != nil {
			return err
		}
		childrenWeight += fn.weight
	}
	if n.root == params.BeaconConfig().ZeroHash {
		return nil
	}
	n.weight = n.balance + childrenWeight
	return nil
}

// applyWeightChangesPayloadNode recomputes the weight of the node passed as an argument and all of its descendants,
// using the current balance stored in each node.
func (s *Store) applyWeightChangesPayloadNode(ctx context.Context, n *PayloadNode) error {
	if n == nil {
		log.Error("tried to apply weight changes to a nil payload node")
		return nil
	}
	// Recursively calling the children to sum their weights.
	childrenWeight := uint64(0)
	for _, child := range n.children {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err := s.applyWeightChangesConsensusNode(ctx, child); err != nil {
			return err
		}
		childrenWeight += child.weight
	}
	n.weight = n.balance + childrenWeight
	return nil
}

// allConsensusChildren returns the list of all consensus blocks that build on the given node.
func (s *Store) allConsensusChildren(n *Node) []*Node {
	en := s.emptyNodeByRoot[n.root]
	fn, ok := s.fullNodeByRoot[n.root]
	if ok {
		return append(slices.Clone(en.children), fn.children...)
	}
	return en.children
}

// hasConsensusChildren reports whether any consensus block builds on the given node.
// It avoids the allocation allConsensusChildren makes when only the count is needed.
func (s *Store) hasConsensusChildren(n *Node) bool {
	en := s.emptyNodeByRoot[n.root]
	fn, ok := s.fullNodeByRoot[n.root]
	return len(en.children) > 0 || (ok && len(fn.children) > 0)
}

// setNodeAndParentValidated sets the current node and all the ancestors as validated (i.e. non-optimistic).
func (s *Store) setNodeAndParentValidated(ctx context.Context, pn *PayloadNode) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	if !pn.optimistic {
		return nil
	}
	pn.optimistic = false
	if pn.full {
		// set the empty node also a as valid
		en := s.emptyNodeByRoot[pn.node.root]
		en.optimistic = false
	}
	if pn.node.parent == nil {
		return nil
	}
	return s.setNodeAndParentValidated(ctx, pn.node.parent)
}

// fullParent returns the latest full node that this block builds on.
func (s *Store) fullParent(pn *PayloadNode) *PayloadNode {
	parent := pn.node.parent
	for ; parent != nil && !parent.full; parent = parent.node.parent {
	}
	return parent
}

// parentHash returns the payload hash of the latest full node that this block builds on.
func (s *Store) parentHash(pn *PayloadNode) [32]byte {
	fullParent := s.fullParent(pn)
	if fullParent == nil {
		return s.treeRootParentHash
	}
	return fullParent.node.blockHash
}

// checkpointPayloadHashForRoot returns the payload hash associated with a checkpoint root.
// Before Gloas, there is no empty/full ambiguity, so the checkpoint payload hash is the
// block's own payload hash. In Gloas, a checkpoint finalizes a beacon block root, not a
// payload, and the child block that disambiguates full vs empty is not itself finalized,
// so we return the latest known parent payload hash instead.
func (s *Store) checkpointPayloadHashForRoot(root [32]byte) [32]byte {
	en := s.emptyNodeByRoot[root]
	if en == nil {
		return [32]byte{}
	}
	if slots.ToEpoch(en.node.slot) < params.BeaconConfig().GloasForkEpoch {
		return en.node.blockHash
	}
	return s.parentHash(en)
}

// updateBestDescendantPayloadNode updates the best descendant of this node and its
// children.
func (s *Store) updateBestDescendantPayloadNode(ctx context.Context, n *PayloadNode, justifiedEpoch, finalizedEpoch, currentEpoch primitives.Epoch) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}

	var bestChild *Node
	bestWeight := uint64(0)
	for _, child := range n.children {
		if child == nil {
			return errors.Wrap(ErrNilNode, "could not update best descendant")
		}
		if err := s.updateBestDescendantConsensusNode(ctx, child, justifiedEpoch, finalizedEpoch, currentEpoch); err != nil {
			return err
		}
		childLeadsToViableHead := child.leadsToViableHead(justifiedEpoch, currentEpoch)
		if childLeadsToViableHead && bestChild == nil {
			// The child leads to a viable head, but the current
			// parent's best child doesn't.
			bestWeight = child.weight
			bestChild = child
		} else if childLeadsToViableHead {
			// If both are viable, compare their weights.
			if child.weight == bestWeight {
				// Tie-breaker of equal weights by root.
				if bytes.Compare(child.root[:], bestChild.root[:]) > 0 {
					bestChild = child
				}
			} else if child.weight > bestWeight {
				bestChild = child
				bestWeight = child.weight
			}
		}
	}
	if bestChild == nil {
		n.bestDescendant = nil
	} else {
		if bestChild.bestDescendant == nil {
			n.bestDescendant = bestChild
		} else {
			n.bestDescendant = bestChild.bestDescendant
		}
	}
	return nil
}

// updateBestDescendantConsensusNode updates the best descendant of this node and its
// children.
func (s *Store) updateBestDescendantConsensusNode(ctx context.Context, n *Node, justifiedEpoch, finalizedEpoch, currentEpoch primitives.Epoch) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !s.hasConsensusChildren(n) {
		n.bestDescendant = nil
		return nil
	}

	en := s.emptyNodeByRoot[n.root]
	if err := s.updateBestDescendantPayloadNode(ctx, en, justifiedEpoch, finalizedEpoch, currentEpoch); err != nil {
		return err
	}
	fn := s.fullNodeByRoot[n.root]
	if fn == nil {
		n.bestDescendant = en.bestDescendant
		return nil
	}
	if err := s.updateBestDescendantPayloadNode(ctx, fn, justifiedEpoch, finalizedEpoch, currentEpoch); err != nil {
		return err
	}
	n.bestDescendant = s.choosePayloadContent(n).bestDescendant
	return nil
}

func (s *Store) currentSlot() primitives.Slot {
	return slots.CurrentSlot(s.genesisTime)
}

func (s *Store) shouldExtendPayload(fn *PayloadNode) bool {
	if fn == nil {
		return false
	}
	n := fn.node
	if ptcVotedEarlyAndAvailable(n) {
		return true
	}
	if s.proposerBoostRoot == [32]byte{} {
		return true
	}
	pn := s.emptyNodeByRoot[s.proposerBoostRoot]
	if pn == nil {
		return true
	}
	if pn.node.parent.node != fn.node {
		return true
	}
	return pn.node.parent.full
}

func ptcVotedEarlyAndAvailable(n *Node) bool {
	return n != nil &&
		n.payloadAvailabilityVote.Count() > fieldparams.PTCSize/2 &&
		n.payloadDataAvailabilityVote.Count() > fieldparams.PTCSize/2
}

func ptcVotedLate(n *Node) bool {
	if n == nil {
		return false
	}
	attesters := n.payloadAttesters.Count()
	present := min(attesters, n.payloadAvailabilityVote.Count())
	dataAvailable := min(attesters, n.payloadDataAvailabilityVote.Count())
	return attesters-present > fieldparams.PTCSize/2 || attesters-dataAvailable > fieldparams.PTCSize/2
}

// choosePayloadContent chooses between empty or full for the passed consensus node.
func (s *Store) choosePayloadContent(n *Node) *PayloadNode {
	if n == nil {
		return nil
	}
	fn := s.fullNodeByRoot[n.root]
	en := s.emptyNodeByRoot[n.root]
	if fn == nil {
		return en
	}
	if fn.weight > en.weight {
		return fn
	} else if fn.weight < en.weight {
		return en
	}
	previousSlot := n.slot+1 == s.currentSlot()
	if !previousSlot || s.shouldExtendPayload(fn) {
		return fn
	}
	return en
}

// nodeTreeDump appends to the given list all the nodes descending from this one
func (s *Store) nodeTreeDump(ctx context.Context, n *Node, nodes []*forkchoice2.Node) ([]*forkchoice2.Node, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	var parentRoot [32]byte
	if n.parent != nil {
		parentRoot = n.parent.node.root
	}
	target := [32]byte{}
	if n.target != nil {
		target = n.target.root
	}
	optimistic := false
	if n.parent != nil {
		optimistic = n.parent.optimistic
	}
	en := s.emptyNodeByRoot[n.root]
	timestamp := en.timestamp
	fn := s.fullNodeByRoot[n.root]
	if fn != nil {
		optimistic = fn.optimistic
		timestamp = fn.timestamp
	}
	thisNode := &forkchoice2.Node{
		Slot:                     n.slot,
		BlockRoot:                n.root[:],
		ParentRoot:               parentRoot[:],
		JustifiedEpoch:           n.justifiedEpoch,
		FinalizedEpoch:           n.finalizedEpoch,
		UnrealizedJustifiedEpoch: n.unrealizedJustified.Epoch,
		UnrealizedFinalizedEpoch: n.unrealizedFinalizedEpoch,
		Balance:                  n.balance,
		Weight:                   n.weight,
		ExecutionOptimistic:      optimistic,
		ExecutionBlockHash:       n.blockHash[:],
		Timestamp:                timestamp,
		Target:                   target[:],
	}
	if optimistic {
		thisNode.Validity = forkchoice2.Optimistic
	} else {
		thisNode.Validity = forkchoice2.Valid
	}

	nodes = append(nodes, thisNode)
	var err error
	children := s.allConsensusChildren(n)
	for _, child := range children {
		nodes, err = s.nodeTreeDump(ctx, child, nodes)
		if err != nil {
			return nil, err
		}
	}
	return nodes, nil
}

// checkpointForNode returns a zero root when it cannot be recovered from the in-memory fork choice store.
func (s *Store) checkpointForNode(n *Node, epoch primitives.Epoch) *ethpb.Checkpoint {
	var root [32]byte
	if epoch > 0 {
		switch {
		case epoch == n.unrealizedJustified.Epoch:
			root = n.unrealizedJustified.Root
		case epoch == s.finalizedCheckpoint.Epoch:
			root = s.finalizedCheckpoint.Root
		default:
			root, _ = s.targetRootForEpoch(n.root, epoch)
		}
	}
	return &ethpb.Checkpoint{Epoch: epoch, Root: root[:]}
}

// nodeTreeDumpV2 appends to the given list one entry per (root, payload_status) tuple descending from n.
func (s *Store) nodeTreeDumpV2(ctx context.Context, n *Node, nodes []*forkchoice2.NodeV2) ([]*forkchoice2.NodeV2, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	parentRoot := s.finalizedDependentRoot
	if n.parent != nil {
		parentRoot = n.parent.node.root
	}
	isGloas := slots.ToEpoch(n.slot) >= params.BeaconConfig().GloasForkEpoch
	var target [32]byte
	if n.target != nil {
		target = n.target.root
	}
	en := s.emptyNodeByRoot[n.root]
	fn := s.fullNodeByRoot[n.root]
	parentHash := s.parentHash(en)
	optimistic := false
	if parent := s.fullParent(en); parent != nil {
		optimistic = parent.optimistic
	}
	entry := &forkchoice2.NodeV2{
		PayloadStatus:            forkchoice2.PayloadStatusPending,
		BlockRoot:                n.root[:],
		ParentRoot:               parentRoot[:],
		Slot:                     n.slot,
		Weight:                   n.weight,
		Balance:                  n.balance,
		ExecutionOptimistic:      optimistic,
		Timestamp:                en.timestamp,
		ExecutionBlockHash:       parentHash[:],
		Target:                   target[:],
		JustifiedCheckpoint:      s.checkpointForNode(n, n.justifiedEpoch),
		FinalizedCheckpoint:      s.checkpointForNode(n, n.finalizedEpoch),
		UnrealizedJustifiedEpoch: n.unrealizedJustified.Epoch,
		UnrealizedFinalizedEpoch: n.unrealizedFinalizedEpoch,
	}
	if n.parent != nil {
		status := forkchoice2.PayloadStatusEmpty
		if n.parent.full {
			status = forkchoice2.PayloadStatusFull
		}
		entry.ParentPayloadStatus = &status
	}
	if !isGloas {
		entry.PayloadStatus = forkchoice2.PayloadStatusFull
		entry.ExecutionBlockHash = n.blockHash[:]
		entry.ExecutionOptimistic = fn.optimistic
		entry.Timestamp = fn.timestamp
		entry.GasLimit = fn.gasLimit
	} else {
		entry.PayloadAttesterCount = n.payloadAttesters.Count()
		entry.PayloadAvailabilityYesCount = n.payloadAvailabilityVote.Count()
		entry.PayloadDataAvailabilityYesCount = n.payloadDataAvailabilityVote.Count()
	}
	if entry.ExecutionOptimistic {
		entry.Validity = forkchoice2.Optimistic
	} else {
		entry.Validity = forkchoice2.Valid
	}
	nodes = append(nodes, entry)

	if isGloas {
		pendingStatus := forkchoice2.PayloadStatusPending
		emptyEntry := *entry
		emptyEntry.PayloadStatus = forkchoice2.PayloadStatusEmpty
		emptyEntry.ParentRoot = n.root[:]
		emptyEntry.ParentPayloadStatus = &pendingStatus
		emptyEntry.Weight = en.weight
		emptyEntry.Balance = en.balance
		nodes = append(nodes, &emptyEntry)

		if fn != nil {
			fullEntry := emptyEntry
			fullEntry.PayloadStatus = forkchoice2.PayloadStatusFull
			fullEntry.Weight = fn.weight
			fullEntry.Balance = fn.balance
			fullEntry.ExecutionOptimistic = fn.optimistic
			fullEntry.Timestamp = fn.timestamp
			fullEntry.ExecutionBlockHash = n.blockHash[:]
			fullEntry.GasLimit = fn.gasLimit
			if fn.optimistic {
				fullEntry.Validity = forkchoice2.Optimistic
			} else {
				fullEntry.Validity = forkchoice2.Valid
			}
			nodes = append(nodes, &fullEntry)
		}
	}

	var err error
	for _, child := range s.allConsensusChildren(n) {
		nodes, err = s.nodeTreeDumpV2(ctx, child, nodes)
		if err != nil {
			return nil, err
		}
	}
	return nodes, nil
}

// MarkFullNode creates a full payload node for an existing empty node during
// tree reconstruction, the caller must hold the forkchoice write lock.
func (f *ForkChoice) MarkFullNode(root [32]byte, gasLimit uint64) {
	s := f.store
	en := s.emptyNodeByRoot[root]
	if en == nil {
		return
	}
	if _, ok := s.fullNodeByRoot[root]; ok {
		return
	}
	s.fullNodeByRoot[root] = &PayloadNode{
		node:       en.node,
		optimistic: true,
		timestamp:  time.Now(),
		full:       true,
		gasLimit:   gasLimit,
		children:   make([]*Node, 0),
	}
	en.node.builderPubkey = nil
}

// InsertPayload inserts a full node into forkchoice after the Gloas fork.
func (f *ForkChoice) InsertPayload(pe interfaces.ROExecutionPayloadEnvelope) error {
	if pe.IsNil() {
		return errors.New("cannot insert nil payload")
	}
	s := f.store
	root := pe.BeaconBlockRoot()
	en := s.emptyNodeByRoot[root]
	if en == nil {
		return errors.Wrap(ErrNilNode, "cannot insert full node without an empty one")
	}
	if _, ok := s.fullNodeByRoot[root]; ok {
		// We don't import two payloads for the same root
		return nil
	}
	exec, err := pe.Execution()
	if err != nil {
		return errors.Wrap(err, "could not get execution from payload envelope")
	}
	fn := &PayloadNode{
		node:       en.node,
		optimistic: true,
		timestamp:  time.Now(),
		full:       true,
		gasLimit:   exec.GasLimit(),
		children:   make([]*Node, 0),
	}
	s.fullNodeByRoot[root] = fn
	en.node.builderPubkey = nil
	payloadInsertedCount.Inc()
	updatePayloadNodeMetrics(s)
	f.updateNewFullNodeWeight(fn)
	return nil
}

func (f *ForkChoice) updateNewFullNodeWeight(fn *PayloadNode) {
	for index, vote := range f.votes {
		// Equivocating validators carry no weight.
		if f.store.slashedIndices[primitives.ValidatorIndex(index)] {
			continue
		}

		if vote.currentRoot == fn.node.root && vote.nextPayloadStatus && index < len(f.balances) {
			fn.balance += f.balances[index]
		}
	}
	fn.weight = fn.balance
}

// SetPTCVote records ptcIdx's vote on root, overwriting any previous vote from the same index.
func (f *ForkChoice) SetPTCVote(root [32]byte, ptcIdx uint64, payloadPresent, blobDataAvailable bool) {
	n := f.store.emptyNodeByRoot[root]
	if n == nil {
		return
	}
	if !n.node.payloadAttesters.BitAt(ptcIdx) {
		ptcVoteCount.Inc()
	}
	n.node.payloadAttesters.SetBitAt(ptcIdx, true)
	n.node.payloadAvailabilityVote.SetBitAt(ptcIdx, payloadPresent)
	n.node.payloadDataAvailabilityVote.SetBitAt(ptcIdx, blobDataAvailable)
}

// PTCVotes returns the recorded PTC vote bitvectors for the given root. The caller MUST hold the forkchoice lock.
func (f *ForkChoice) PTCVotes(root [32]byte) (attesters, payloadPresent, blobDataAvailable bitfield.Bitvector512, ok bool) {
	n := f.store.emptyNodeByRoot[root]
	if n == nil {
		return nil, nil, nil, false
	}
	return n.node.payloadAttesters, n.node.payloadAvailabilityVote, n.node.payloadDataAvailabilityVote, true
}

// resolveVoteNode returns the node that should receive the balance of a vote. It returns always a PayloadNode, but the boolean indicates
// whether the vote should be applied to the pending node (true) or not.
func (s *Store) resolveVoteNode(r [32]byte, slot primitives.Slot, payloadStatus bool) (*PayloadNode, bool) {
	en := s.emptyNodeByRoot[r]
	if en == nil {
		return nil, true
	}
	if payloadStatus {
		return s.fullNodeByRoot[r], false
	}
	return en, slot == en.node.slot
}

// CouldBuilderWithhold reports whether root drew too little committee support to blame its builder
// for a missing payload. The node balance holds the same-slot votes and carries no proposer boost.
func (f *ForkChoice) CouldBuilderWithhold(root [32]byte) bool {
	en, ok := f.store.emptyNodeByRoot[root]
	if !ok || en == nil || en.node == nil {
		return true
	}
	if f.store.committeeWeight == 0 {
		return true
	}
	return en.node.balance*100 <= f.store.committeeWeight*params.BeaconConfig().BuilderFailureWeightThreshold
}

// HasFullNode returns true if a full (payload) node exists for the given beacon block root.
func (f *ForkChoice) HasFullNode(root [32]byte) bool {
	_, ok := f.store.fullNodeByRoot[root]
	return ok
}

// ArrivedLate reports whether the block at root arrived after the attestation deadline of its slot.
func (f *ForkChoice) ArrivedLate(root [32]byte) bool {
	en := f.store.emptyNodeByRoot[root]
	if en == nil {
		return false
	}
	early, _ := en.arrivedEarly(f.store.genesisTime)
	return !early
}

// IsProposerEquivocation reports whether another block has the same slot and proposer as the block at root.
func (f *ForkChoice) IsProposerEquivocation(root [32]byte) bool {
	en := f.store.emptyNodeByRoot[root]
	if en == nil {
		return false
	}
	for r, n := range f.store.emptyNodeByRoot {
		if r != root && n.node.slot == en.node.slot && n.node.proposerIndex == en.node.proposerIndex {
			return true
		}
	}
	return false
}

// HasPayloadBlockHash reports whether blockHash is an available payload parent at root.
func (f *ForkChoice) HasPayloadBlockHash(root, blockHash [32]byte) bool {
	en := f.store.emptyNodeByRoot[root]
	if en == nil || en.node == nil {
		return false
	}
	if blockHash == en.node.blockHash {
		_, ok := f.store.fullNodeByRoot[root]
		return ok
	}
	return blockHash == f.store.parentHash(en)
}

// FullBeatsEmpty returns whether fork choice would select the full payload variant
// for the given beacon block root. The caller MUST hold the forkchoice lock.
func (f *ForkChoice) FullBeatsEmpty(root [32]byte) bool {
	en := f.store.emptyNodeByRoot[root]
	if en == nil || en.node == nil {
		return false
	}
	pn := f.store.choosePayloadContent(en.node)
	return pn != nil && pn.full
}

// PTCVotedEarlyAndAvailable returns whether the PTC has majority-voted that the payload and blob data are available.
func (f *ForkChoice) PTCVotedEarlyAndAvailable(root [32]byte) bool {
	en := f.store.emptyNodeByRoot[root]
	if en == nil || en.node == nil {
		return false
	}
	return ptcVotedEarlyAndAvailable(en.node)
}

// PTCVotedLate returns whether the PTC has majority-voted that the payload is not present or its blob data is unavailable.
func (f *ForkChoice) PTCVotedLate(root [32]byte) bool {
	en := f.store.emptyNodeByRoot[root]
	if en == nil || en.node == nil {
		return false
	}
	return ptcVotedLate(en.node)
}

// ParentHash returns the payload hash of the latest full parent that the given block builds on.
func (f *ForkChoice) ParentHash(root [32]byte) [32]byte {
	en := f.store.emptyNodeByRoot[root]
	if en == nil || en.node == nil {
		return [32]byte{}
	}
	return f.store.parentHash(en)
}

// BuilderIndex returns the builder index committed in the given block's bid.
func (f *ForkChoice) BuilderIndex(root [32]byte) (primitives.BuilderIndex, error) {
	en := f.store.emptyNodeByRoot[root]
	if en == nil || en.node == nil {
		return 0, errors.Wrap(ErrNilNode, "could not get builder index for root")
	}
	return en.node.builderIndex, nil
}

// BuilderPubkey returns the pubkey of the builder committed in the given block's bid, nil for self-built blocks.
func (f *ForkChoice) BuilderPubkey(root [32]byte) (*[fieldparams.BLSPubkeyLength]byte, error) {
	en := f.store.emptyNodeByRoot[root]
	if en == nil || en.node == nil {
		return nil, errors.Wrap(ErrNilNode, "could not get builder pubkey for root")
	}
	return en.node.builderPubkey, nil
}

// BlockHash returns the hash committed in the given block
func (f *ForkChoice) BlockHash(root [32]byte) ([32]byte, error) {
	s := f.store
	en := s.emptyNodeByRoot[root]
	if en == nil || en.node == nil {
		return [32]byte{}, errors.Wrap(ErrNilNode, "could not get block hash for root")
	}
	return en.node.blockHash, nil
}

// GasLimit returns the gas limit of the payload with the given block hash as seen from the
// block with the given root: either the block's own payload (full node) or the latest full
// payload the block builds on. A bid whose parent_block_hash is the parent payload of its
// parent_block_root builds on the root as an empty node and must be checked against the
// parent payload's gas limit, not the root's own payload.
func (f *ForkChoice) GasLimit(root, blockHash [32]byte) (uint64, error) {
	s := f.store
	en := s.emptyNodeByRoot[root]
	if en == nil || en.node == nil {
		return 0, errors.Wrap(ErrNilNode, "could not get gas limit for root")
	}
	if blockHash == en.node.blockHash {
		fn := s.fullNodeByRoot[root]
		if fn == nil {
			return 0, errors.New("payload for root has not been imported")
		}
		return fn.gasLimit, nil
	}
	fp := s.fullParent(en)
	if fp == nil {
		return 0, errors.New("no full ancestor with gas limit")
	}
	if blockHash != fp.node.blockHash {
		return 0, errors.New("block hash is neither the root's payload nor its parent payload")
	}
	return fp.gasLimit, nil
}

func (s *Store) shouldApplyProposerBoost() bool {
	if s.proposerBoostRoot == [32]byte{} {
		return false
	}
	if slots.ToEpoch(s.currentSlot()) < params.BeaconConfig().GloasForkEpoch {
		return true
	}
	en := s.emptyNodeByRoot[s.proposerBoostRoot]
	if en == nil {
		return false
	}
	n := en.node
	p := n.parent
	if p == nil {
		return true
	}

	if p.node.slot+1 != n.slot {
		return true
	}
	if p.node.weight*100 >= s.committeeWeight*params.BeaconConfig().ReorgHeadWeightThreshold {
		return true
	}
	// Weak parent: boost unless an equivocation was recorded for (parent slot, proposer).
	roots := s.blockRootsBySlotProposer[proposerSlotKey{slot: p.node.slot, proposer: p.node.proposerIndex}]
	for _, r := range roots {
		if r != p.node.root {
			return false
		}
	}
	return true
}

// removeProposerBoostFromParent removes the proposer boost that must have been applied to the parent of the current proposer boost node
// in some circumstances.
func (s *Store) removeProposerBoostFromParent() {
	if s.proposerBoostRoot == [32]byte{} {
		return
	}
	pn := s.emptyNodeByRoot[s.proposerBoostRoot]
	if pn == nil {
		return
	}
	n := pn.node
	p := n.parent
	if p.node.slot+1 != s.currentSlot() {
		return
	}
	if p.weight < s.previousProposerBoostScore {
		p.weight = 0
	} else {
		p.weight -= s.previousProposerBoostScore
	}
	return
}

// FullHead returns the head root and the head blockhash of the chain. It also
// returns whether the head is full or not, that is if the blockhash is for the same
// slot as the beacon root or some previous slots.
func (f *ForkChoice) FullHead(ctx context.Context) ([32]byte, [32]byte, bool, error) {
	hr, err := f.Head(ctx)
	if err != nil {
		return [32]byte{}, [32]byte{}, false, err
	}
	n := f.store.headNode
	if n == nil {
		return hr, [32]byte{}, false, nil
	}
	if slots.ToEpoch(n.slot) < params.BeaconConfig().GloasForkEpoch {
		return hr, n.blockHash, true, nil
	}
	pn := f.store.choosePayloadContent(n)
	if pn == nil {
		return hr, [32]byte{}, false, nil
	}
	if pn.full {
		return hr, pn.node.blockHash, true, nil
	}
	fullAncestor := f.store.fullParent(pn)
	if fullAncestor == nil {
		return hr, [32]byte{}, false, nil
	}
	return hr, fullAncestor.node.blockHash, false, nil
}
