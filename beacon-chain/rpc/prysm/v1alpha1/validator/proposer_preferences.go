package validator

import (
	"context"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/cache"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed"
	opfeed "github.com/OffchainLabs/prysm/v7/beacon-chain/core/feed/operation"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/tracing/trace"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/time/slots"
	"github.com/sirupsen/logrus"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/emptypb"
)

// SubmitSignedProposerPreferences broadcasts signed proposer preferences and
// caches them locally for subsequent bid validation.
// Local submissions intentionally bypass full gossip verification (proposer
// lookahead, signature) because the validator client is trusted.
func (vs *Server) SubmitSignedProposerPreferences(
	ctx context.Context,
	req *ethpb.SubmitSignedProposerPreferencesRequest,
) (*emptypb.Empty, error) {
	ctx, span := trace.StartSpan(ctx, "ValidatorServer.SubmitSignedProposerPreferences")
	defer span.End()

	if req == nil || len(req.SignedProposerPreferences) == 0 {
		return nil, status.Errorf(codes.InvalidArgument, "signed proposer preferences request is empty")
	}
	if err := submitSignedProposerPreferences(ctx, vs, req.SignedProposerPreferences); err != nil {
		return nil, err
	}
	return &emptypb.Empty{}, nil
}

type signedProposerPreferences interface {
	proto.Message
	GetMessage() *ethpb.ProposerPreferences
	GetSignature() []byte
}

func submitSignedProposerPreferences[T signedProposerPreferences](ctx context.Context, vs *Server, msgs []T) error {
	if vs.SyncChecker.Syncing() {
		return status.Errorf(codes.Unavailable, "Syncing to latest head, not ready to respond")
	}

	currentEpoch := slots.ToEpoch(vs.TimeFetcher.CurrentSlot())

	var broadcast, duplicate int
	for _, msg := range msgs {
		message := msg.GetMessage()
		if message == nil {
			return status.Errorf(codes.InvalidArgument, "signed proposer preferences message is nil")
		}

		proposalSlot := message.ProposalSlot
		if slots.ToEpoch(proposalSlot) < params.BeaconConfig().GloasForkEpoch {
			return status.Errorf(
				codes.InvalidArgument,
				"signed proposer preferences are not supported before Gloas fork (slot %d)",
				proposalSlot,
			)
		}

		proposalEpoch := slots.ToEpoch(proposalSlot)
		_, isIzar := any(msg).(*ethpb.SignedProposerPreferencesIzar)
		if isIzar != (proposalEpoch >= params.BeaconConfig().IzarForkEpoch) {
			return status.Errorf(codes.InvalidArgument, "signed proposer preferences of type %T do not match the fork of slot %d", msg, proposalSlot)
		}
		if proposalEpoch < currentEpoch || proposalEpoch > currentEpoch.Add(1) {
			return status.Errorf(
				codes.InvalidArgument,
				"signed proposer preferences proposal slot must be in the current or next epoch: slot %d currentEpoch %d",
				proposalSlot,
				currentEpoch,
			)
		}

		currentSlot := vs.TimeFetcher.CurrentSlot()
		if proposalSlot <= currentSlot {
			return status.Errorf(
				codes.InvalidArgument,
				"signed proposer preferences proposal slot has already passed: proposalSlot %d currentSlot %d",
				proposalSlot,
				currentSlot,
			)
		}

		if len(message.DependentRoot) != fieldparams.RootLength {
			return status.Errorf(codes.InvalidArgument,
				"signed proposer preferences dependent_root must be %d bytes (got %d)",
				fieldparams.RootLength, len(message.DependentRoot),
			)
		}
		dependentRoot := bytesutil.ToBytes32(message.DependentRoot)

		if vs.ProposerPreferencesCache.Has(dependentRoot, proposalSlot) {
			duplicate++
			continue
		}

		if err := vs.P2P.BroadcastForEpoch(ctx, msg, slots.ToEpoch(proposalSlot)); err != nil {
			return status.Errorf(codes.Internal,
				"Could not broadcast signed proposer preferences (broadcast %d/%d): %v",
				broadcast, len(msgs), err)
		}

		pref := cache.ProposerPreference{
			DependentRoot:  dependentRoot,
			ValidatorIndex: message.ValidatorIndex,
			FeeRecipient:   bytesutil.ToBytes20(message.FeeRecipient),
			TargetGasLimit: message.TargetGasLimit,
		}
		if isIzar {
			pref.XMSSSignature = msg.GetSignature()
		} else {
			pref.Signature = bytesutil.ToBytes96(msg.GetSignature())
		}
		vs.ProposerPreferencesCache.Add(pref, proposalSlot)

		// The event feed takes BLS preferences.
		if bls, ok := any(msg).(*ethpb.SignedProposerPreferences); ok {
			vs.OperationNotifier.OperationFeed().Send(&feed.Event{
				Type: opfeed.ProposerPreferencesReceived,
				Data: &opfeed.ProposerPreferencesReceivedData{Data: bls},
			})
		}
		broadcast++
	}

	log.WithFields(logrus.Fields{
		"total":     len(msgs),
		"broadcast": broadcast,
		"duplicate": duplicate,
	}).Debug("Processed signed proposer preferences")
	return nil
}
