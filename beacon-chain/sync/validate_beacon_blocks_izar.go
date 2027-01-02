package sync

import (
	"bytes"
	"context"
	"time"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/izar"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/features"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
)

// Spec: validate_beacon_block_gossip, the signature count conditions.
func validateAttestationSignatureCounts(atts []ethpb.Att) error {
	if err := izar.VerifyAttestationSignatureCount(atts); err != nil {
		return err
	}
	for _, att := range atts {
		a, ok := att.(*ethpb.AttestationIzar)
		if !ok {
			return errors.Errorf("unexpected attestation type %T", att)
		}
		if uint64(len(a.Signatures)) != a.AggregationBits.Count() {
			return errors.Errorf("attestation has %d signatures for %d attesters", len(a.Signatures), a.AggregationBits.Count())
		}
	}
	return nil
}

// Spec: get_head_state, a head state from before the upgrade holds BLS keys.
func (s *Service) headStateIzar(ctx context.Context) (state.ReadOnlyBeaconState, error) {
	st, err := s.cfg.chain.HeadStateReadOnly(ctx)
	if err != nil {
		return nil, err
	}
	fork := params.BeaconConfig().IzarForkEpoch
	if slots.ToEpoch(st.Slot()) >= fork {
		return st, nil
	}
	root, err := s.cfg.chain.HeadRoot(ctx)
	if err != nil {
		return nil, err
	}
	return s.cfg.chain.AttestationTargetState(ctx, &ethpb.Checkpoint{Epoch: fork, Root: root})
}

func (s *Service) headStateForSlot(ctx context.Context, slot primitives.Slot) (state.ReadOnlyBeaconState, error) {
	if slots.ToEpoch(slot) < params.BeaconConfig().IzarForkEpoch {
		return s.cfg.chain.HeadStateReadOnly(ctx)
	}
	return s.headStateIzar(ctx)
}

func (s *Service) detectAndBroadcastEquivocationIzar(ctx context.Context, blk, headBlock interfaces.ReadOnlySignedBeaconBlock, receivedTime time.Time) error {
	if bytes.Equal(blk.XMSSSignature(), headBlock.XMSSSignature()) {
		return nil
	}
	header1, err := interfaces.BeaconBlockHeaderFromBlockInterface(blk.Block())
	if err != nil {
		return errors.Wrap(err, "could not get header from new block")
	}
	header2, err := interfaces.BeaconBlockHeaderFromBlockInterface(headBlock.Block())
	if err != nil {
		return errors.Wrap(err, "could not get header from head block")
	}
	slashing := &ethpb.ProposerSlashingIzar{
		Header_1: &ethpb.SignedBeaconBlockHeaderIzar{Header: header1, Signature: blk.XMSSSignature()},
		Header_2: &ethpb.SignedBeaconBlockHeaderIzar{Header: header2, Signature: headBlock.XMSSSignature()},
	}
	headState, err := s.cfg.chain.HeadStateReadOnly(ctx)
	if err != nil {
		return errors.Wrap(err, "could not get head state")
	}
	if err := blocks.VerifyProposerSlashingIzar(headState, slashing); err != nil {
		if errors.Is(err, blocks.ErrCouldNotVerifyBlockHeader) {
			return errors.Wrap(ErrSlashingSignatureFailure, err.Error())
		}
		return errors.Wrap(err, "could not verify proposer slashing")
	}
	if features.Get().TrackEquivocations {
		root, err := blk.Block().HashTreeRoot()
		if err != nil {
			return errors.Wrap(err, "could not compute block root")
		}
		s.recordEarlyEquivocation(blk.Block().Slot(), blk.Block().ProposerIndex(), root, receivedTime)
	}
	if !features.Get().DisableBroadcastSlashings {
		if err := s.cfg.p2p.Broadcast(ctx, slashing); err != nil {
			return errors.Wrap(err, "could not broadcast slashing object")
		}
	}
	if err := s.cfg.slashingPool.InsertProposerSlashingIzar(ctx, headState, slashing); err != nil {
		return errors.Wrap(err, "could not insert proposer slashing into pool")
	}
	return nil
}
