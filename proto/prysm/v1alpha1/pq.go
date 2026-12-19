package eth

import (
	"slices"

	"github.com/OffchainLabs/go-bitfield"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
)

// The spec hashes a VRF proof as a vector of nodes, the node keeps it as their concatenation.
func VRFProofNodes(proof []byte) [][]byte {
	nodes := make([][]byte, 0, len(proof)/fieldparams.VRFNodeLength)
	for chunk := range slices.Chunk(proof, fieldparams.VRFNodeLength) {
		nodes = append(nodes, chunk)
	}
	return nodes
}

func (v *ValidatorPQ) Copy() *ValidatorPQ {
	if v == nil {
		return nil
	}
	return &ValidatorPQ{
		Version:                    bytesutil.SafeCopyBytes(v.Version),
		PublicKey:                  bytesutil.SafeCopyBytes(v.PublicKey),
		VrfRoot:                    bytesutil.SafeCopyBytes(v.VrfRoot),
		ExecutionAddress:           bytesutil.SafeCopyBytes(v.ExecutionAddress),
		MaxEffectiveBalance:        v.MaxEffectiveBalance,
		EffectiveBalance:           v.EffectiveBalance,
		Slashed:                    v.Slashed,
		ActivationEligibilityEpoch: v.ActivationEligibilityEpoch,
		ActivationEpoch:            v.ActivationEpoch,
		ExitEpoch:                  v.ExitEpoch,
		WithdrawableEpoch:          v.WithdrawableEpoch,
	}
}

func (b *BuilderPQ) Copy() *BuilderPQ {
	if b == nil {
		return nil
	}
	return &BuilderPQ{
		Pubkey:            bytesutil.SafeCopyBytes(b.Pubkey),
		Version:           bytesutil.SafeCopyBytes(b.Version),
		ExecutionAddress:  bytesutil.SafeCopyBytes(b.ExecutionAddress),
		Balance:           b.Balance,
		DepositEpoch:      b.DepositEpoch,
		WithdrawableEpoch: b.WithdrawableEpoch,
	}
}

func (p *ValidatorPreregistration) Copy() *ValidatorPreregistration {
	if p == nil {
		return nil
	}
	return &ValidatorPreregistration{
		Pubkey:                bytesutil.SafeCopyBytes(p.Pubkey),
		WithdrawalCredentials: bytesutil.SafeCopyBytes(p.WithdrawalCredentials),
		VrfRoot:               bytesutil.SafeCopyBytes(p.VrfRoot),
		ExpiryEpoch:           p.ExpiryEpoch,
	}
}

func (p *BuilderPreregistration) Copy() *BuilderPreregistration {
	if p == nil {
		return nil
	}
	return &BuilderPreregistration{
		Pubkey:                bytesutil.SafeCopyBytes(p.Pubkey),
		WithdrawalCredentials: bytesutil.SafeCopyBytes(p.WithdrawalCredentials),
		ExpiryEpoch:           p.ExpiryEpoch,
	}
}

func (a *AttestationPQ) Version() int {
	return version.PQ
}

func (a *AttestationPQ) IsNil() bool {
	return a == nil || a.Data == nil
}

func (*AttestationPQ) IsSingle() bool {
	return false
}

func (a *AttestationPQ) IsAggregated() bool {
	return a.AggregationBits.Count() > 1
}

func (a *AttestationPQ) Clone() Att {
	return a.Copy()
}

func (a *AttestationPQ) Copy() *AttestationPQ {
	if a == nil {
		return nil
	}
	return &AttestationPQ{
		AggregationBits: bytesutil.SafeCopyBytes(a.AggregationBits),
		Data:            a.Data.Copy(),
		Signatures:      bytesutil.SafeCopy2dBytes(a.Signatures),
		CommitteeBits:   bytesutil.SafeCopyBytes(a.CommitteeBits),
	}
}

func (*AttestationPQ) GetAttestingIndex() primitives.ValidatorIndex {
	return 0
}

func (a *AttestationPQ) CommitteeBitsVal() bitfield.Bitfield {
	return a.CommitteeBits
}

func (a *AttestationPQ) GetSignature() []byte {
	if a == nil {
		return nil
	}
	return slices.Concat(a.Signatures...)
}

func (a *AttestationPQ) SetSignature(sig []byte) {
	a.Signatures = splitXMSSSignatures(sig)
}

func (a *IndexedAttestationPQ) GetSignature() []byte {
	if a == nil {
		return nil
	}
	return slices.Concat(a.Signatures...)
}

func splitXMSSSignatures(sig []byte) [][]byte {
	sigs := make([][]byte, 0, len(sig)/fieldparams.XMSSSignatureLength)
	for c := range slices.Chunk(sig, fieldparams.XMSSSignatureLength) {
		sigs = append(sigs, c)
	}
	return sigs
}

func (a *AttestationPQ) GetCommitteeIndex() primitives.CommitteeIndex {
	indices := a.CommitteeBits.BitIndices()
	if len(indices) == 0 {
		return 0
	}
	return primitives.CommitteeIndex(uint64(indices[0]))
}

func (a *SingleAttestationPQ) Version() int {
	return version.PQ
}

func (a *SingleAttestationPQ) IsNil() bool {
	return a == nil || a.Data == nil
}

func (*SingleAttestationPQ) IsSingle() bool {
	return true
}

func (*SingleAttestationPQ) IsAggregated() bool {
	return false
}

func (a *SingleAttestationPQ) Clone() Att {
	return a.Copy()
}

func (a *SingleAttestationPQ) Copy() *SingleAttestationPQ {
	if a == nil {
		return nil
	}
	return &SingleAttestationPQ{
		CommitteeId:   a.CommitteeId,
		AttesterIndex: a.AttesterIndex,
		Data:          a.Data.Copy(),
		Signature:     bytesutil.SafeCopyBytes(a.Signature),
	}
}

func (a *SingleAttestationPQ) GetAttestingIndex() primitives.ValidatorIndex {
	return a.AttesterIndex
}

func (a *SingleAttestationPQ) CommitteeBitsVal() bitfield.Bitfield {
	cb := primitives.NewAttestationCommitteeBitsPQ()
	cb.SetBitAt(uint64(a.CommitteeId), true)
	return cb
}

func (*SingleAttestationPQ) GetAggregationBits() bitfield.Bitlist {
	return nil
}

func (a *SingleAttestationPQ) SetSignature(sig []byte) {
	a.Signature = sig
}

func (a *SingleAttestationPQ) GetCommitteeIndex() primitives.CommitteeIndex {
	return a.CommitteeId
}

func (a *IndexedAttestationPQ) Version() int {
	return version.PQ
}

func (a *IndexedAttestationPQ) IsNil() bool {
	return a == nil || a.Data == nil
}

func (a *IndexedAttestationPQ) Copy() *IndexedAttestationPQ {
	if a == nil {
		return nil
	}
	var indices []uint64
	if a.AttestingIndices != nil {
		indices = make([]uint64, len(a.AttestingIndices))
		copy(indices, a.AttestingIndices)
	}
	return &IndexedAttestationPQ{
		AttestingIndices: indices,
		Data:             a.Data.Copy(),
		Signatures:       bytesutil.SafeCopy2dBytes(a.Signatures),
	}
}

func (a *AttesterSlashingPQ) Version() int {
	return version.PQ
}

func (a *AttesterSlashingPQ) IsNil() bool {
	return a == nil || a.Attestation_1.IsNil() || a.Attestation_2.IsNil()
}

func (a *AttesterSlashingPQ) FirstAttestation() IndexedAtt {
	return a.Attestation_1
}

func (a *AttesterSlashingPQ) SecondAttestation() IndexedAtt {
	return a.Attestation_2
}

func (a *AttesterSlashingPQ) Copy() *AttesterSlashingPQ {
	if a == nil {
		return nil
	}
	return &AttesterSlashingPQ{
		Attestation_1: a.Attestation_1.Copy(),
		Attestation_2: a.Attestation_2.Copy(),
	}
}

func (h *SignedBeaconBlockHeaderPQ) Copy() *SignedBeaconBlockHeaderPQ {
	if h == nil {
		return nil
	}
	return &SignedBeaconBlockHeaderPQ{
		Header:    h.Header.Copy(),
		Signature: bytesutil.SafeCopyBytes(h.Signature),
	}
}

func (s *ProposerSlashingPQ) Copy() *ProposerSlashingPQ {
	if s == nil {
		return nil
	}
	return &ProposerSlashingPQ{
		Header_1: s.Header_1.Copy(),
		Header_2: s.Header_2.Copy(),
	}
}

func (sb *SignedExecutionPayloadBidPQ) Copy() *SignedExecutionPayloadBidPQ {
	if sb == nil {
		return nil
	}
	return &SignedExecutionPayloadBidPQ{
		Message:   sb.Message.Copy(),
		Signature: bytesutil.SafeCopyBytes(sb.Signature),
	}
}

func CopyExecutionRequestsPQ(e *enginev1.ExecutionRequestsPQ) *enginev1.ExecutionRequestsPQ {
	if e == nil {
		return nil
	}
	gloas := CopyExecutionRequestsGloas(&enginev1.ExecutionRequestsGloas{
		Deposits:        e.Deposits,
		Withdrawals:     e.Withdrawals,
		Consolidations:  e.Consolidations,
		BuilderDeposits: e.BuilderDeposits,
		BuilderExits:    e.BuilderExits,
	})
	out := &enginev1.ExecutionRequestsPQ{
		Deposits:                  gloas.Deposits,
		Withdrawals:               gloas.Withdrawals,
		Consolidations:            gloas.Consolidations,
		BuilderDeposits:           gloas.BuilderDeposits,
		BuilderExits:              gloas.BuilderExits,
		ValidatorPqRegistrations:  make([]*enginev1.ValidatorPQRegistrationRequest, len(e.ValidatorPqRegistrations)),
		BuilderPqRegistrations:    make([]*enginev1.BuilderPQRegistrationRequest, len(e.BuilderPqRegistrations)),
		ValidatorPreregistrations: make([]*enginev1.ValidatorPreregistrationRequest, len(e.ValidatorPreregistrations)),
		BuilderPreregistrations:   make([]*enginev1.BuilderPreregistrationRequest, len(e.BuilderPreregistrations)),
		VoluntaryExits:            make([]*enginev1.VoluntaryExitRequest, len(e.VoluntaryExits)),
		SweepThresholds:           make([]*enginev1.SetSweepThresholdRequest, len(e.SweepThresholds)),
	}
	for i, r := range e.ValidatorPqRegistrations {
		out.ValidatorPqRegistrations[i] = &enginev1.ValidatorPQRegistrationRequest{
			SourceAddress:   bytesutil.SafeCopyBytes(r.SourceAddress),
			ValidatorPubkey: bytesutil.SafeCopyBytes(r.ValidatorPubkey),
			PqData:          bytesutil.SafeCopyBytes(r.PqData),
		}
	}
	for i, r := range e.BuilderPqRegistrations {
		out.BuilderPqRegistrations[i] = &enginev1.BuilderPQRegistrationRequest{
			SourceAddress: bytesutil.SafeCopyBytes(r.SourceAddress),
			BuilderPubkey: bytesutil.SafeCopyBytes(r.BuilderPubkey),
			PqData:        bytesutil.SafeCopyBytes(r.PqData),
		}
	}
	for i, r := range e.ValidatorPreregistrations {
		out.ValidatorPreregistrations[i] = &enginev1.ValidatorPreregistrationRequest{
			Pubkey:                bytesutil.SafeCopyBytes(r.Pubkey),
			WithdrawalCredentials: bytesutil.SafeCopyBytes(r.WithdrawalCredentials),
			VrfRoot:               bytesutil.SafeCopyBytes(r.VrfRoot),
		}
	}
	for i, r := range e.BuilderPreregistrations {
		out.BuilderPreregistrations[i] = &enginev1.BuilderPreregistrationRequest{
			Pubkey:                bytesutil.SafeCopyBytes(r.Pubkey),
			WithdrawalCredentials: bytesutil.SafeCopyBytes(r.WithdrawalCredentials),
		}
	}
	for i, r := range e.VoluntaryExits {
		out.VoluntaryExits[i] = &enginev1.VoluntaryExitRequest{Pubkey: bytesutil.SafeCopyBytes(r.Pubkey)}
	}
	for i, r := range e.SweepThresholds {
		out.SweepThresholds[i] = &enginev1.SetSweepThresholdRequest{
			SourceAddress:   bytesutil.SafeCopyBytes(r.SourceAddress),
			ValidatorPubkey: bytesutil.SafeCopyBytes(r.ValidatorPubkey),
			Threshold:       r.Threshold,
		}
	}
	return out
}

func CopySignedBeaconBlockPQ(sb *SignedBeaconBlockPQ) *SignedBeaconBlockPQ {
	if sb == nil {
		return nil
	}
	return &SignedBeaconBlockPQ{
		Block:     copyBeaconBlockPQ(sb.Block),
		Signature: bytesutil.SafeCopyBytes(sb.Signature),
	}
}

func copyBeaconBlockPQ(b *BeaconBlockPQ) *BeaconBlockPQ {
	if b == nil {
		return nil
	}
	return &BeaconBlockPQ{
		Slot:          b.Slot,
		ProposerIndex: b.ProposerIndex,
		ParentRoot:    bytesutil.SafeCopyBytes(b.ParentRoot),
		StateRoot:     bytesutil.SafeCopyBytes(b.StateRoot),
		Body:          copyBeaconBlockBodyPQ(b.Body),
	}
}

func copyBeaconBlockBodyPQ(body *BeaconBlockBodyPQ) *BeaconBlockBodyPQ {
	if body == nil {
		return nil
	}
	return &BeaconBlockBodyPQ{
		RandaoReveal:              bytesutil.SafeCopy2dBytes(body.RandaoReveal),
		Graffiti:                  bytesutil.SafeCopyBytes(body.Graffiti),
		ProposerSlashings:         CopySlice(body.ProposerSlashings),
		AttesterSlashings:         CopySlice(body.AttesterSlashings),
		Attestations:              CopySlice(body.Attestations),
		SignedExecutionPayloadBid: body.SignedExecutionPayloadBid.Copy(),
		ParentExecutionRequests:   CopyExecutionRequestsPQ(body.ParentExecutionRequests),
	}
}
