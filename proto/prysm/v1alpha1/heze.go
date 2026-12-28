package eth

import (
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
)

// CopySignedBeaconBlockHeze copies the provided signed beacon block Heze object.
func CopySignedBeaconBlockHeze(sb *SignedBeaconBlockHeze) *SignedBeaconBlockHeze {
	if sb == nil {
		return nil
	}
	return &SignedBeaconBlockHeze{
		Block:     copyBeaconBlockHeze(sb.Block),
		Signature: bytesutil.SafeCopyBytes(sb.Signature),
	}
}

// copyBeaconBlockHeze copies the provided beacon block Heze object.
func copyBeaconBlockHeze(b *BeaconBlockHeze) *BeaconBlockHeze {
	if b == nil {
		return nil
	}
	return &BeaconBlockHeze{
		Slot:          b.Slot,
		ProposerIndex: b.ProposerIndex,
		ParentRoot:    bytesutil.SafeCopyBytes(b.ParentRoot),
		StateRoot:     bytesutil.SafeCopyBytes(b.StateRoot),
		Body:          copyBeaconBlockBodyHeze(b.Body),
	}
}

// copyBeaconBlockBodyHeze copies the provided beacon block body Heze object.
func copyBeaconBlockBodyHeze(body *BeaconBlockBodyHeze) *BeaconBlockBodyHeze {
	if body == nil {
		return nil
	}
	copied := &BeaconBlockBodyHeze{
		RandaoReveal:              bytesutil.SafeCopyBytes(body.RandaoReveal),
		Graffiti:                  bytesutil.SafeCopyBytes(body.Graffiti),
		ProposerSlashings:         CopySlice(body.ProposerSlashings),
		AttesterSlashings:         CopySlice(body.AttesterSlashings),
		Attestations:              CopySlice(body.Attestations),
		VoluntaryExits:            CopySlice(body.VoluntaryExits),
		BlsToExecutionChanges:     CopySlice(body.BlsToExecutionChanges),
		SignedExecutionPayloadBid: copySignedExecutionPayloadBid(body.SignedExecutionPayloadBid),
		PayloadAttestations:       copyPayloadAttestations(body.PayloadAttestations),
		ParentExecutionRequests:   CopyExecutionRequestsGloas(body.ParentExecutionRequests),
	}
	if body.SyncAggregate != nil {
		copied.SyncAggregate = body.SyncAggregate.Copy()
	}
	return copied
}

func CopyExecutionRequestsHeze(e *enginev1.ExecutionRequestsHeze) *enginev1.ExecutionRequestsHeze {
	if e == nil {
		return nil
	}
	copied := CopyExecutionRequestsGloas(e.Gloas()).Heze()
	copied.ValidatorPqRegistrations = make([]*enginev1.ValidatorPQRegistrationRequest, len(e.ValidatorPqRegistrations))
	for i, r := range e.ValidatorPqRegistrations {
		copied.ValidatorPqRegistrations[i] = r.Copy()
	}
	copied.BuilderPqRegistrations = make([]*enginev1.BuilderPQRegistrationRequest, len(e.BuilderPqRegistrations))
	for i, r := range e.BuilderPqRegistrations {
		copied.BuilderPqRegistrations[i] = r.Copy()
	}
	return copied
}

func (r *ValidatorPQRegistration) Copy() *ValidatorPQRegistration {
	if r == nil {
		return nil
	}
	return &ValidatorPQRegistration{
		ValidatorIndex: r.ValidatorIndex,
		PqData:         bytesutil.SafeCopyBytes(r.PqData),
		TargetIndex:    r.TargetIndex,
		SweepThreshold: bytesutil.SafeCopyBytes(r.SweepThreshold),
		Slot:           r.Slot,
	}
}

func (r *BuilderPQRegistration) Copy() *BuilderPQRegistration {
	if r == nil {
		return nil
	}
	return &BuilderPQRegistration{BuilderPubkey: bytesutil.SafeCopyBytes(r.BuilderPubkey), PqData: bytesutil.SafeCopyBytes(r.PqData), Slot: r.Slot}
}
