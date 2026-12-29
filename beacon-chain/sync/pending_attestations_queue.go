package sync

import (
	"bytes"
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/blockchain"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	"github.com/OffchainLabs/prysm/v7/crypto/rand"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	pubsub "github.com/libp2p/go-libp2p-pubsub"
	"github.com/libp2p/go-libp2p/core/network"
	"github.com/libp2p/go-libp2p/core/peer"
	"github.com/sirupsen/logrus"
)

// pendingAttsLimit is the maximum number of attestations and aggregates, summed over all block roots,
// waiting in the pending queue for their block. Further ones are dropped.
const pendingAttsLimit = 32768

type (
	aggregatorIndexFilter int // Defines whether the aggregator index is compared.

	// attestationBucket groups attestations with the same AttestationData for batch processing.
	attestationBucket struct {
		dataHash     [32]byte
		data         *ethpb.AttestationData
		attestations []ethpb.Att
	}

	// aggregateWithSignatures is a signed aggregate and proof, with the batch of its three signatures:
	// the selection proof, the aggregator signature and the aggregated attestation signature.
	aggregateWithSignatures struct {
		aggregate  ethpb.SignedAggregateAttAndProof
		signatures *bls.SignatureBatch
	}
)

const (
	// ignoreAggregatorIndex means the aggregator index is not compared.
	ignoreAggregatorIndex aggregatorIndexFilter = iota
	// includeAggregatorIndex means the aggregator index is also compared.
	includeAggregatorIndex
)

// processPendingAttsForBlock processes pending attestations as a "known" block as arrived. With validations,
// the valid attestations get saved into the operation mem pool, and the invalid attestations gets deleted
// from the sync pending pool.
func (s *Service) processPendingAttsForBlock(ctx context.Context, bRoot [32]byte) error {
	ctx, span := trace.StartSpan(ctx, "processPendingAttsForBlock")
	defer span.End()

	// Confirm that the pending attestation's missing block arrived and the node processed the block.
	if !s.cfg.beaconDB.HasBlock(ctx, bRoot) || !(s.cfg.beaconDB.HasState(ctx, bRoot) || s.cfg.beaconDB.HasStateSummary(ctx, bRoot)) || !s.cfg.chain.InForkchoice(bRoot) {
		return fmt.Errorf("could not process unknown block root %#x", bRoot)
	}

	// Before a node processes pending attestations queue, it verifies
	// the attestations in the queue are still valid. Attestations will
	// be deleted from the queue if invalid (i.e. getting stalled from falling too many slots behind).
	s.pruneOldPendingAtts(ctx, s.cfg.clock.CurrentSlot())

	s.pendingAttsLock.RLock()
	attestations := s.blkRootToPendingAtts[bRoot]
	s.pendingAttsLock.RUnlock()

	s.processAttestations(ctx, attestations)

	// Delete the missing block root key from pending attestation queue so a node will not request for the block again.
	s.pendingAttsLock.Lock()
	delete(s.blkRootToPendingAtts, bRoot)
	delete(s.pendingAttSenders, bRoot)
	delete(s.pendingAttVerifiedRoots, bRoot)
	delete(s.pendingAttRequestedRoots, bRoot)

	maxRoots := params.MaxRequestBlock(slots.ToEpoch(s.cfg.clock.CurrentSlot()))
	randGen := rand.NewGenerator()
	requests := make(map[peer.ID][][32]byte)

	s.pendingQueueLock.RLock()
	for root, senders := range s.pendingAttSenders {
		if s.hasPendingBlock(root) || s.cfg.chain.InForkchoice(root) || s.cfg.chain.BlockBeingSynced(root) {
			continue
		}

		available := make([]peer.ID, 0, len(senders))
		for sender, eligible := range senders {
			if s.cfg.p2p.Host().Network().Connectedness(sender) != network.Connected {
				delete(senders, sender)
				continue
			}

			if eligible && !s.pendingAttRequestPeers[sender] && uint64(len(requests[sender])) < maxRoots {
				available = append(available, sender)
			}
		}

		if len(senders) == 0 {
			delete(s.pendingAttSenders, root)
			continue
		}

		if len(available) == 0 {
			continue
		}

		sender := available[randGen.Intn(len(available))]
		requests[sender] = append(requests[sender], root)
	}

	s.pendingQueueLock.RUnlock()
	for pid := range requests {
		s.pendingAttRequestPeers[pid] = true
	}
	s.pendingAttsLock.Unlock()

	// Request the blocks for the pending attestations that could not be processed.
	for pid, roots := range requests {
		s.requestPendingAttBlocks(pid, roots)
	}

	return nil
}

// shouldVerifyForUnknownBlock reports whether an attestation for the unknown block root should be fully verified
// against its target state so that the block can be requested right away. Only one valid attestation per root is needed.
func (s *Service) shouldVerifyForUnknownBlock(root [32]byte, target *ethpb.Checkpoint) bool {
	s.pendingAttsLock.RLock()
	verified := s.pendingAttVerifiedRoots[root]
	s.pendingAttsLock.RUnlock()
	if verified || s.isBlockKnownOrIncoming(root) {
		return false
	}
	return s.cfg.chain.InForkchoice(bytesutil.ToBytes32(target.Root))
}

// isBlockKnownOrIncoming returns true if the block is in fork choice, in the pending blocks queue, or being synced.
func (s *Service) isBlockKnownOrIncoming(root [32]byte) bool {
	return s.isBlockInQueue(root) || s.cfg.chain.InForkchoice(root) || s.cfg.chain.BlockBeingSynced(root)
}

// requestBlockForPendingAtt requests the unknown block root from pid once a valid attestation for it has been seen.
func (s *Service) requestBlockForPendingAtt(pid peer.ID, root [32]byte, verified bool) {
	s.pendingAttsLock.Lock()
	defer s.pendingAttsLock.Unlock()

	if len(s.blkRootToPendingAtts[root]) == 0 {
		return
	}
	if verified {
		s.pendingAttVerifiedRoots[root] = true
	}
	if !s.pendingAttVerifiedRoots[root] || s.pendingAttRequestedRoots[root] || s.pendingAttRequestPeers[pid] || !s.pendingAttSenders[root][pid] {
		return
	}
	if s.isBlockKnownOrIncoming(root) {
		return
	}
	s.pendingAttRequestedRoots[root] = true
	s.pendingAttRequestPeers[pid] = true
	s.requestPendingAttBlocks(pid, [][32]byte{root})
}

// requestPendingAttBlocks requests the blocks for roots from pid in the background.
// If pid does not serve all of them, it is downscored.
func (s *Service) requestPendingAttBlocks(pid peer.ID, roots [][32]byte) {
	pendingAttBlockRequestCount.Inc()
	go func() {
		missing := s.requestBlocksAccountable(s.ctx, pid, roots, nil)
		if s.ctx.Err() != nil {
			return
		}

		// Stop asking pid for the blocks it did not serve. Later sweeps ask the other senders, if any.
		s.pendingAttsLock.Lock()
		delete(s.pendingAttRequestPeers, pid)

		for _, root := range missing {
			delete(s.pendingAttRequestedRoots, root)
			if senders := s.pendingAttSenders[root]; senders != nil {
				senders[pid] = false
			}
		}
		s.pendingAttsLock.Unlock()
	}()
}

// processAttestations processes a list of attestations.
// It assumes (for logging purposes only) that all attestations pertain to the same block.
func (s *Service) processAttestations(ctx context.Context, attestations []any) {
	if len(attestations) == 0 {
		return
	}

	firstAttestation := attestations[0]
	var blockRoot []byte
	switch v := firstAttestation.(type) {
	case ethpb.Att:
		blockRoot = v.GetData().BeaconBlockRoot
	case ethpb.SignedAggregateAttAndProof:
		blockRoot = v.AggregateAttestationAndProof().AggregateVal().GetData().BeaconBlockRoot
	default:
		log.Warnf("Unexpected attestation type %T, skipping processing", v)
		return
	}

	startAggregate := time.Now()
	atts := make([]ethpb.Att, 0, len(attestations))
	aggregates := make([]ethpb.SignedAggregateAttAndProof, 0, len(attestations))
	for _, att := range attestations {
		switch v := att.(type) {
		case ethpb.Att:
			atts = append(atts, v)
		case ethpb.SignedAggregateAttAndProof:
			aggregates = append(aggregates, v)
		default:
			log.Warnf("Unexpected attestation type %T, skipping", v)
		}
	}

	validAggregates := s.verifyAggregates(ctx, aggregates)
	for _, aggregate := range validAggregates {
		s.processVerifiedAggregate(ctx, aggregate)
	}
	durationAggregateAttAndProof := time.Since(startAggregate)

	startAtts := time.Now()
	for _, bucket := range bucketAttestationsByData(atts) {
		s.processAttestationBucket(ctx, bucket)
	}

	durationAtts := time.Since(startAtts)

	log.WithFields(logrus.Fields{
		"blockRoot":                       bytesutil.ShortRoot(blockRoot),
		"totalCount":                      len(attestations),
		"aggregateAttAndProofCount":       len(aggregates),
		"uniqueAggregateAttAndProofCount": len(validAggregates),
		"attCount":                        len(atts),
		"durationTotal":                   durationAggregateAttAndProof + durationAtts,
		"durationAggregateAttAndProof":    durationAggregateAttAndProof,
		"durationAtts":                    durationAtts,
	}).Debug("Verified and saved pending attestations to pool")
}

// processAttestationBucket processes a bucket of attestations with shared AttestationData.
func (s *Service) processAttestationBucket(ctx context.Context, bucket *attestationBucket) {
	if bucket == nil || len(bucket.attestations) == 0 {
		return
	}

	data := bucket.data

	// Shared validations for the entire bucket.
	if !s.cfg.chain.InForkchoice(bytesutil.ToBytes32(data.BeaconBlockRoot)) {
		log.WithError(blockchain.ErrNotDescendantOfFinalized).WithField("root", bytesutil.ShortRoot(data.BeaconBlockRoot)).Debug("Failed forkchoice check for bucket")
		return
	}

	preState, err := s.cfg.chain.AttestationTargetState(ctx, data.Target)
	if err != nil {
		log.WithError(err).Debug("Failed to get attestation prestate for bucket")
		return
	}

	if err := s.cfg.chain.VerifyLmdFfgConsistency(ctx, bucket.attestations[0]); err != nil {
		log.WithError(err).Debug("Failed FFG consistency check for bucket")
		return
	}

	if res, err := s.validateGloasCommitteeIndexForKnownBlock(ctx, bucket.attestations[0]); res != pubsub.ValidationAccept {
		log.WithError(err).Debug("Failed committee index check for bucket")
		return
	}

	// Collect valid attestations for both single and electra formats.
	// Broadcast takes single format but attestation pool and batch signature verification take electra format.
	forBroadcast := make([]ethpb.Att, 0, len(bucket.attestations))
	forPool := make([]ethpb.Att, 0, len(bucket.attestations))

	for _, att := range bucket.attestations {
		if _, _, res, err := s.validateCommitteeIndexAndCount(ctx, att, preState); res != pubsub.ValidationAccept {
			log.WithError(err).Debug("Pending attestation failed committee index validation")
			continue
		}

		committee, err := helpers.BeaconCommitteeFromState(ctx, preState, data.Slot, att.GetCommitteeIndex())
		if err != nil {
			log.WithError(err).Debug("Failed to get committee from state")
			continue
		}

		valid, err := validateAttesterData(ctx, att, committee)
		if err != nil {
			log.WithError(err).Debug("Failed attester data validation")
			continue
		}
		if valid != pubsub.ValidationAccept {
			log.Debug("Pending attestation rejected due to invalid data")
			continue
		}

		var conv ethpb.Att
		if att.Version() >= version.Electra {
			single, ok := att.(*ethpb.SingleAttestation)
			if !ok {
				log.Debugf("Wrong type: expected %T, got %T", &ethpb.SingleAttestation{}, att)
				continue
			}
			conv = single.ToAttestationElectra(committee)
		} else {
			conv = att
		}

		forBroadcast = append(forBroadcast, att)
		forPool = append(forPool, conv)
	}

	if len(forPool) == 0 {
		return
	}

	verified := s.batchVerifyAttestationSignatures(ctx, forPool, preState)
	verifiedSet := make(map[ethpb.Att]struct{}, len(verified))
	for _, att := range verified {
		verifiedSet[att] = struct{}{}
	}

	for i, poolAtt := range forPool {
		if _, ok := verifiedSet[poolAtt]; ok {
			s.processVerifiedAttestation(ctx, forBroadcast[i], poolAtt, preState)
		}
	}
}

// batchVerifyAttestationSignatures attempts batch verification, with individual fallback on failure.
func (s *Service) batchVerifyAttestationSignatures(
	ctx context.Context,
	attestations []ethpb.Att,
	preState state.ReadOnlyBeaconState,
) []ethpb.Att {
	const fallbackMsg = "batch verification failed, using individual checks"

	set, err := blocks.AttestationSignatureBatch(ctx, preState, attestations)
	if err != nil {
		log.WithError(err).Debug(fallbackMsg)
		return s.fallbackToIndividualVerification(ctx, attestations, preState)
	}

	ok, err := set.Verify()
	if err != nil || !ok {
		if err != nil {
			log.WithError(err).Debug(fallbackMsg)
		} else {
			log.Debug(fallbackMsg)
		}
		return s.fallbackToIndividualVerification(ctx, attestations, preState)
	}

	return attestations
}

// fallbackToIndividualVerification verifies each attestation individually if batch verification fails.
func (s *Service) fallbackToIndividualVerification(
	ctx context.Context,
	attestations []ethpb.Att,
	preState state.ReadOnlyBeaconState,
) []ethpb.Att {
	verified := make([]ethpb.Att, 0, len(attestations))

	for _, att := range attestations {
		res, err := s.validateUnaggregatedAttWithState(ctx, att, preState)
		if err != nil {
			log.WithError(err).Debug("Individual signature verification error")
			continue
		}
		if res == pubsub.ValidationAccept {
			verified = append(verified, att)
		}
	}

	return verified
}

// saveAttestation saves an attestation to the appropriate pool.
func (s *Service) saveAttestation(att ethpb.Att) error {
	if features.Get().EnableExperimentalAttestationPool {
		return s.cfg.attestationCache.Add(att)
	}
	if att.IsAggregated() {
		return s.cfg.attPool.SaveAggregatedAttestation(att)
	}
	return s.cfg.attPool.SaveUnaggregatedAttestation(att)
}

// processVerifiedAttestation handles a signature-verified attestation.
func (s *Service) processVerifiedAttestation(
	ctx context.Context,
	broadcastAtt ethpb.Att,
	poolAtt ethpb.Att,
	preState state.ReadOnlyBeaconState,
) {
	data := broadcastAtt.GetData()

	if err := s.saveAttestation(poolAtt); err != nil {
		log.WithError(err).Debug("Failed to save unaggregated attestation")
		return
	}

	if key, err := generateUnaggregatedAttCacheKey(broadcastAtt); err != nil {
		log.WithError(err).Error("Failed to generate cache key for attestation tracking")
	} else {
		_ = s.setSeenUnaggregatedAtt(key)
	}

	valCount, err := helpers.ActiveValidatorCount(ctx, preState, slots.ToEpoch(data.Slot))
	if err != nil {
		log.WithError(err).Debug("Failed to retrieve active validator count")
		return
	}

	if err := s.cfg.p2p.BroadcastAttestation(ctx, helpers.ComputeSubnetForAttestation(valCount, broadcastAtt), broadcastAtt); err != nil {
		log.WithError(err).Debug("Failed to broadcast attestation")
	}

	var (
		eventType feed.EventType
		eventData any
	)

	switch {
	case broadcastAtt.Version() >= version.Electra:
		if sa, ok := broadcastAtt.(*ethpb.SingleAttestation); ok {
			eventType = operation.SingleAttReceived
			eventData = &operation.SingleAttReceivedData{Attestation: sa}
			break
		}
		fallthrough
	default:
		eventType = operation.UnaggregatedAttReceived
		eventData = &operation.UnAggregatedAttReceivedData{Attestation: broadcastAtt}
	}

	// Send event notification
	s.cfg.attestationNotifier.OperationFeed().Send(&feed.Event{
		Type: eventType,
		Data: eventData,
	})
}

// verifyAggregates returns the valid aggregates. Among valid aggregates only differing by their aggregator index,
// it returns a single one.
func (s *Service) verifyAggregates(ctx context.Context, aggregates []ethpb.SignedAggregateAttAndProof) []ethpb.SignedAggregateAttAndProof {
	valid := make([]ethpb.SignedAggregateAttAndProof, 0, len(aggregates))

	for len(aggregates) > 0 {
		candidates := make([]aggregateWithSignatures, 0, len(aggregates))
		duplicates := make([]ethpb.SignedAggregateAttAndProof, 0, len(aggregates))

		for _, aggregate := range aggregates {
			isDuplicateOf := func(candidate aggregateWithSignatures) bool {
				return aggregatesHaveSameAttesters(aggregate, candidate.aggregate, ignoreAggregatorIndex)
			}

			// Keep the duplicate aside. It is only needed if the candidate has an invalid signature.
			if slices.ContainsFunc(candidates, isDuplicateOf) {
				duplicates = append(duplicates, aggregate)
				continue
			}

			signatures, result, err := s.validateAggregatedAttExceptSignatures(ctx, aggregate)
			if result != pubsub.ValidationAccept {
				log.WithError(err).Debug("Pending aggregated attestation failed validation")
				continue
			}

			candidates = append(candidates, aggregateWithSignatures{aggregate: aggregate, signatures: signatures})
		}

		valid = append(valid, verifyAggregateSignatures(candidates)...)

		// Only retry the duplicates of the candidates with an invalid signature.
		aggregates = slices.DeleteFunc(duplicates, func(duplicate ethpb.SignedAggregateAttAndProof) bool {
			return slices.ContainsFunc(valid, func(other ethpb.SignedAggregateAttAndProof) bool {
				return aggregatesHaveSameAttesters(duplicate, other, ignoreAggregatorIndex)
			})
		})
	}

	return valid
}

// verifyAggregateSignatures returns the aggregates with valid signatures. It verifies all the signatures in one batch.
// If the batch is invalid, it splits the batch in halves until the invalid aggregates are isolated.
func verifyAggregateSignatures(candidates []aggregateWithSignatures) []ethpb.SignedAggregateAttAndProof {
	if len(candidates) == 0 {
		return nil
	}

	set := bls.NewSet()
	for _, candidate := range candidates {
		set.Join(candidate.signatures)
	}

	ok, err := set.Verify()
	if err == nil && ok {
		valid := make([]ethpb.SignedAggregateAttAndProof, 0, len(candidates))
		for _, candidate := range candidates {
			valid = append(valid, candidate.aggregate)
		}

		return valid
	}

	if len(candidates) == 1 {
		log.WithError(err).Debug("Pending aggregated attestation has an invalid signature")
		return nil
	}

	middle := len(candidates) / 2
	return append(verifyAggregateSignatures(candidates[:middle]), verifyAggregateSignatures(candidates[middle:])...)
}

// processVerifiedAggregate saves a verified aggregate to the pool, marks its aggregator as seen and broadcasts it.
func (s *Service) processVerifiedAggregate(ctx context.Context, aggregate ethpb.SignedAggregateAttAndProof) {
	att := aggregate.AggregateAttestationAndProof().AggregateVal()
	if err := s.saveAttestation(att); err != nil {
		log.WithError(err).Debug("Failed to save aggregated attestation")
		return
	}

	_ = s.setAggregatorIndexEpochSeen(att.GetData().Target.Epoch, aggregate.AggregateAttestationAndProof().GetAggregatorIndex())

	if err := s.cfg.p2p.Broadcast(ctx, aggregate); err != nil {
		log.WithError(err).Debug("Could not broadcast aggregated attestation")
	}
}

// This defines how pending aggregates are saved in the map. The key is the
// root of the missing block. The value is the list of pending attestations/aggregates
// that voted for that block root. The caller of this function is responsible
// for not sending repeated aggregates to the pending queue.
func (s *Service) savePendingAggregate(pid peer.ID, agg ethpb.SignedAggregateAttAndProof) {
	root := bytesutil.ToBytes32(agg.AggregateAttestationAndProof().AggregateVal().GetData().BeaconBlockRoot)

	s.savePending(root, pid, agg, func(other any) bool {
		a, ok := other.(ethpb.SignedAggregateAttAndProof)
		return ok && aggregatesHaveSameAttesters(agg, a, includeAggregatorIndex)
	})
}

// This defines how pending attestations are saved in the map. The key is the
// root of the missing block. The value is the list of pending attestations/aggregates
// that voted for that block root. The caller of this function is responsible
// for not sending repeated attestations to the pending queue.
func (s *Service) savePendingAtt(pid peer.ID, att ethpb.Att) {
	if att.Version() >= version.Electra && !att.IsSingle() {
		log.Debug("Non-single attestation sent to pending attestation pool. Attestation will be ignored")
		return
	}

	root := bytesutil.ToBytes32(att.GetData().BeaconBlockRoot)

	s.savePending(root, pid, att, func(other any) bool {
		a, ok := other.(ethpb.Att)
		return ok && attsHaveSameAttesters(att, a)
	})
}

// We want to avoid saving duplicate items, which is the purpose of the passed-in closure.
// It is the responsibility of the caller to provide a function that correctly determines quality
// in the context of the pending queue.
func (s *Service) savePending(root [32]byte, pid peer.ID, pending any, isEqual func(other any) bool) {
	s.pendingAttsLock.Lock()
	defer s.pendingAttsLock.Unlock()

	numOfPendingAtts := 0
	for _, v := range s.blkRootToPendingAtts {
		numOfPendingAtts += len(v)
	}
	// Exit early if we exceed the pending attestations limit.
	if numOfPendingAtts >= pendingAttsLimit {
		return
	}

	// Skip if the attestation/aggregate from the same validator already exists in
	// the pending queue.
	if slices.ContainsFunc(s.blkRootToPendingAtts[root], isEqual) {
		return
	}

	pendingAttCount.Inc()
	s.blkRootToPendingAtts[root] = append(s.blkRootToPendingAtts[root], pending)

	// Remember who sent it.
	if s.pendingAttSenders[root] == nil {
		s.pendingAttSenders[root] = make(map[peer.ID]bool)
	}
	if _, known := s.pendingAttSenders[root][pid]; !known {
		s.pendingAttSenders[root][pid] = true
	}
}

// aggregatesHaveSameAttesters returns true if two aggregates have the same version, slot, committee index and aggregation
// bits. The filter parameter controls whether the aggregator index is also compared.
// The rest of the attestation data is not compared: aggregates with the same attesters can vote for different blocks.
func aggregatesHaveSameAttesters(a, b ethpb.SignedAggregateAttAndProof, filter aggregatorIndexFilter) bool {
	if a.Version() != b.Version() {
		return false
	}

	if filter == includeAggregatorIndex {
		if a.AggregateAttestationAndProof().GetAggregatorIndex() != b.AggregateAttestationAndProof().GetAggregatorIndex() {
			return false
		}
	}

	aAtt := a.AggregateAttestationAndProof().AggregateVal()
	bAtt := b.AggregateAttestationAndProof().AggregateVal()
	if aAtt.GetData().Slot != bAtt.GetData().Slot {
		return false
	}
	if aAtt.GetCommitteeIndex() != bAtt.GetCommitteeIndex() {
		return false
	}
	return bytes.Equal(aAtt.GetAggregationBits(), bAtt.GetAggregationBits())
}

// attsHaveSameAttesters returns true if two unaggregated attestations have the same version, slot and attester.
// The rest of the attestation data is not compared: attestations with the same attester can vote for different blocks.
func attsHaveSameAttesters(a, b ethpb.Att) bool {
	if a.Version() != b.Version() {
		return false
	}
	if a.GetData().Slot != b.GetData().Slot {
		return false
	}
	if a.Version() >= version.Electra {
		return a.GetAttestingIndex() == b.GetAttestingIndex()
	}
	if a.GetCommitteeIndex() != b.GetCommitteeIndex() {
		return false
	}
	return bytes.Equal(a.GetAggregationBits(), b.GetAggregationBits())
}

// pruneOldPendingAtts removes from the queue the pending attestations and aggregates that are at least one epoch older than
// the given slot.
func (s *Service) pruneOldPendingAtts(ctx context.Context, slot primitives.Slot) {
	_, span := trace.StartSpan(ctx, "pruneOldPendingAtts")
	defer span.End()

	s.pendingAttsLock.Lock()
	defer s.pendingAttsLock.Unlock()

	for bRoot, atts := range s.blkRootToPendingAtts {
		for i := len(atts) - 1; i >= 0; i-- {
			var attSlot primitives.Slot
			switch t := atts[i].(type) {
			case ethpb.Att:
				attSlot = t.GetData().Slot
			case ethpb.SignedAggregateAttAndProof:
				attSlot = t.AggregateAttestationAndProof().AggregateVal().GetData().Slot
			default:
				log.Debugf("Unexpected item of type %T in pending attestation queue. Item will be removed", t)
				// Remove the pending attestation from the map in place.
				atts[i] = atts[len(atts)-1]
				atts = atts[:len(atts)-1]
				continue
			}
			if slot >= attSlot+params.BeaconConfig().SlotsPerEpoch {
				// Remove the pending attestation from the map in place.
				atts[i] = atts[len(atts)-1]
				atts = atts[:len(atts)-1]
			}
		}
		s.blkRootToPendingAtts[bRoot] = atts

		// If the pending attestations list of a given block root is empty,
		// a node will remove the key from the map to avoid dangling keys.
		if len(s.blkRootToPendingAtts[bRoot]) == 0 {
			delete(s.blkRootToPendingAtts, bRoot)
			delete(s.pendingAttSenders, bRoot)
			delete(s.pendingAttVerifiedRoots, bRoot)
			delete(s.pendingAttRequestedRoots, bRoot)
		}
	}
}

// bucketAttestationsByData groups attestations by their AttestationData hash.
func bucketAttestationsByData(attestations []ethpb.Att) map[[32]byte]*attestationBucket {
	bucketMap := make(map[[32]byte]*attestationBucket)

	for _, att := range attestations {
		data := att.GetData()
		dataHash, err := data.HashTreeRoot()
		if err != nil {
			log.WithError(err).Debug("Failed to hash attestation data, skipping attestation")
			continue
		}

		if bucket, ok := bucketMap[dataHash]; ok {
			bucket.attestations = append(bucket.attestations, att)
		} else {
			bucketMap[dataHash] = &attestationBucket{
				dataHash:     dataHash,
				data:         data,
				attestations: []ethpb.Att{att},
			}
		}
	}

	return bucketMap
}
