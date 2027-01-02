package validator

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/blocks"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/operations/attestations/izarpool"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	"github.com/OffchainLabs/prysm/v7/config/features"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	consensusblocks "github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/pkg/errors"
	"github.com/sirupsen/logrus"
)

const vrfProofLength = fieldparams.VRFProofNodes * fieldparams.VRFNodeLength

func (vs *Server) setIzarConsensusFields(ctx context.Context, sBlk interfaces.SignedBeaconBlock, head state.BeaconState) {
	// Slashing selection mutates the state.
	head = head.Copy()
	atts, err := izarpool.BlockAttestations(ctx, head, vs.IzarAttPool.Pending())
	if err != nil {
		log.WithError(err).Error("Could not pack attestations")
		atts = []ethpb.Att{}
	}
	if err := sBlk.SetAttestations(atts); err != nil {
		log.WithError(err).Error("Could not set attestations on block")
	}

	proposerSlashings, attSlashings := vs.getSlashingsIzar(ctx, head)
	if err := sBlk.SetProposerSlashingsIzar(proposerSlashings); err != nil {
		log.WithError(err).Error("Could not set proposer slashings on block")
	}
	if err := sBlk.SetAttesterSlashings(attSlashings); err != nil {
		log.WithError(err).Error("Could not set attester slashings on block")
	}
}

func (vs *Server) getSlashingsIzar(ctx context.Context, head state.BeaconState) ([]*ethpb.ProposerSlashingIzar, []ethpb.AttSlashing) {
	pending := vs.SlashingsPool.PendingProposerSlashingsIzar(ctx, head, false /*noLimit*/)
	proposerSlashings := make([]*ethpb.ProposerSlashingIzar, 0, len(pending))
	for _, slashing := range pending {
		if _, err := blocks.ProcessProposerSlashingsIzar(ctx, head, []*ethpb.ProposerSlashingIzar{slashing}); err != nil {
			log.WithError(err).Warn("Could not validate proposer slashing for block inclusion")
			continue
		}
		proposerSlashings = append(proposerSlashings, slashing)
	}

	attSlashings := make([]ethpb.AttSlashing, 0, params.BeaconConfig().MaxAttesterSlashingsElectra)
	if features.RejectAttesterSlashings(slots.ToEpoch(head.Slot())) {
		return proposerSlashings, attSlashings
	}
	// The pool can still hold slashings from before the fork, which fail here and would use up its own per block limit.
	for _, slashing := range vs.SlashingsPool.PendingAttesterSlashings(ctx, head, true /*noLimit*/) {
		if uint64(len(attSlashings)) >= params.BeaconConfig().MaxAttesterSlashingsElectra {
			break
		}
		if _, err := blocks.ProcessAttesterSlashing(ctx, head, slashing, nil /* post-Electra */); err != nil {
			log.WithError(err).Warn("Could not validate attester slashing for block inclusion")
			continue
		}
		attSlashings = append(attSlashings, slashing)
	}
	return proposerSlashings, attSlashings
}

func (vs *Server) setExecutionPayloadBidIzar(
	sBlk interfaces.SignedBeaconBlock,
	head state.BeaconState,
	local *consensusblocks.GetPayloadResponse,
	builderConfig *ethpb.BuilderConfig,
	selfBuildOnly bool,
) (bidSource, error) {
	if !selfBuildOnly {
		var parentHash [32]byte
		copy(parentHash[:], local.ExecutionData.ParentHash())
		p2pBid := vs.cachedP2PBidIzar(sBlk, parentHash)
		// The bid may have been cached before the builder was blacklisted.
		if p2pBid != nil && vs.BuilderCircuitBreaker.Blacklisted(p2pBid.Message.BuilderIndex, slots.ToEpoch(sBlk.Block().Slot())) {
			p2pBid = nil
		}
		if src, ok, err := setBestP2PBidIzar(sBlk, head, local, p2pBid, builderConfig); err != nil || ok {
			return src, err
		}
	}

	bid, err := vs.createSelfBuildExecutionPayloadBid(local, sBlk.Block())
	if err != nil {
		return bidSourceSelfBuild, errors.Wrap(err, "could not create execution payload bid")
	}
	// Spec: a self-build bid carries the empty XMSS signature.
	ro, err := consensusblocks.WrappedROSignedExecutionPayloadBidIzar(&ethpb.SignedExecutionPayloadBidIzar{
		Message:   bid,
		Signature: make([]byte, fieldparams.XMSSSignatureLength),
	})
	if err != nil {
		return bidSourceSelfBuild, errors.Wrap(err, "could not wrap signed execution payload bid")
	}
	if err := sBlk.SetSignedExecutionPayloadBid(ro); err != nil {
		return bidSourceSelfBuild, errors.Wrap(err, "could not set signed execution payload bid")
	}
	log.WithFields(logrus.Fields{
		"slot":      sBlk.Block().Slot(),
		"source":    bidSourceSelfBuild,
		"valueGwei": uint64(primitives.WeiToGwei(local.Bid)),
	}).Info("Chose payload bid")
	return bidSourceSelfBuild, nil
}

func (vs *Server) setRemoteBidFallbackIzar(
	ctx context.Context,
	sBlk interfaces.SignedBeaconBlock,
	head state.BeaconState,
	parentFull bool,
	builderConfig *ethpb.BuilderConfig,
) (bidSource, error) {
	parentHash, err := vs.getParentBlockHash(ctx, head, sBlk.Block().Slot(), sBlk.Block().ParentRoot(), parentFull)
	if err != nil {
		return bidSourceSelfBuild, errors.Wrap(err, "could not get parent block hash")
	}
	src, ok, err := setBestP2PBidIzar(sBlk, head, nil, vs.cachedP2PBidIzar(sBlk, [32]byte(parentHash)), builderConfig)
	if err != nil {
		return bidSourceSelfBuild, err
	}
	if !ok {
		return bidSourceSelfBuild, errors.New("no cached P2P bid available")
	}
	return src, nil
}

func (vs *Server) cachedP2PBidIzar(sBlk interfaces.SignedBeaconBlock, parentHash [32]byte) *ethpb.SignedExecutionPayloadBidIzar {
	if vs.HighestBidCache == nil {
		return nil
	}
	highest, ok := vs.HighestBidCache.Get(sBlk.Block().Slot(), parentHash, sBlk.Block().ParentRoot())
	if !ok {
		return nil
	}
	cached, _ := highest.(*ethpb.SignedExecutionPayloadBidIzar)
	return cached
}

func setBestP2PBidIzar(
	sBlk interfaces.SignedBeaconBlock,
	head state.BeaconState,
	local *consensusblocks.GetPayloadResponse,
	p2pBid *ethpb.SignedExecutionPayloadBidIzar,
	builderConfig *ethpb.BuilderConfig,
) (bidSource, bool, error) {
	if p2pBid == nil || p2pBid.Message == nil {
		return bidSourceSelfBuild, false, nil
	}
	// Bid comparison reads the message alone, which an Izar bid shares with a Gloas bid.
	won, src, effective := bestBid(head, local, &ethpb.SignedExecutionPayloadBid{Message: p2pBid.Message}, nil, builderConfig)
	if won == nil {
		return bidSourceSelfBuild, false, nil
	}
	ro, err := consensusblocks.WrappedROSignedExecutionPayloadBidIzar(p2pBid)
	if err != nil {
		return bidSourceSelfBuild, false, errors.Wrap(err, "could not wrap remote execution payload bid")
	}
	if err := sBlk.SetSignedExecutionPayloadBid(ro); err != nil {
		return bidSourceSelfBuild, false, errors.Wrap(err, "could not set remote execution payload bid")
	}
	log.WithFields(logrus.Fields{
		"slot":      sBlk.Block().Slot(),
		"source":    src,
		"builder":   p2pBid.Message.BuilderIndex,
		"valueGwei": uint64(effective),
	}).Info("Chose payload bid")
	return src, true, nil
}

func (vs *Server) SubmitSignedProposerPreferencesIzar(ctx context.Context, prefs []*ethpb.SignedProposerPreferencesIzar) error {
	return submitSignedProposerPreferences(ctx, vs, prefs)
}
