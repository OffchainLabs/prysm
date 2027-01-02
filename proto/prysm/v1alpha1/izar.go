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

func VRFProofNodes(proof []byte) [][]byte {
	nodes := make([][]byte, 0, len(proof)/fieldparams.VRFNodeLength)
	for chunk := range slices.Chunk(proof, fieldparams.VRFNodeLength) {
		nodes = append(nodes, chunk)
	}
	return nodes
}

func (v *ValidatorIzar) Copy() *ValidatorIzar {
	if v == nil {
		return nil
	}
	return &ValidatorIzar{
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

func (d *PendingValidatorDeposit) Copy() *PendingValidatorDeposit {
	if d == nil {
		return nil
	}
	return &PendingValidatorDeposit{
		Pubkey:              bytesutil.SafeCopyBytes(d.Pubkey),
		VrfRoot:             bytesutil.SafeCopyBytes(d.VrfRoot),
		ExecutionAddress:    bytesutil.SafeCopyBytes(d.ExecutionAddress),
		MaxEffectiveBalance: d.MaxEffectiveBalance,
		Amount:              d.Amount,
		Slot:                d.Slot,
	}
}

func (b *BuilderIzar) Copy() *BuilderIzar {
	if b == nil {
		return nil
	}
	return &BuilderIzar{
		Pubkey:            bytesutil.SafeCopyBytes(b.Pubkey),
		Version:           bytesutil.SafeCopyBytes(b.Version),
		ExecutionAddress:  bytesutil.SafeCopyBytes(b.ExecutionAddress),
		Balance:           b.Balance,
		DepositEpoch:      b.DepositEpoch,
		WithdrawableEpoch: b.WithdrawableEpoch,
	}
}

func (a *AttestationIzar) Version() int {
	return version.Izar
}

func (a *AttestationIzar) IsNil() bool {
	return a == nil || a.Data == nil
}

func (*AttestationIzar) IsSingle() bool {
	return false
}

func (a *AttestationIzar) IsAggregated() bool {
	return a.AggregationBits.Count() > 1
}

func (a *AttestationIzar) Clone() Att {
	return a.Copy()
}

func (a *AttestationIzar) Copy() *AttestationIzar {
	if a == nil {
		return nil
	}
	return &AttestationIzar{
		AggregationBits: bytesutil.SafeCopyBytes(a.AggregationBits),
		Data:            a.Data.Copy(),
		Signatures:      bytesutil.SafeCopy2dBytes(a.Signatures),
		CommitteeBits:   bytesutil.SafeCopyBytes(a.CommitteeBits),
	}
}

func (*AttestationIzar) GetAttestingIndex() primitives.ValidatorIndex {
	return 0
}

func (a *AttestationIzar) CommitteeBitsVal() bitfield.Bitfield {
	return a.CommitteeBits
}

func (a *AttestationIzar) GetSignature() []byte {
	if a == nil {
		return nil
	}
	return slices.Concat(a.Signatures...)
}

func (a *AttestationIzar) SetSignature(sig []byte) {
	a.Signatures = splitXMSSSignatures(sig)
}

func (a *IndexedAttestationIzar) GetSignature() []byte {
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

func (a *AttestationIzar) GetCommitteeIndex() primitives.CommitteeIndex {
	indices := a.CommitteeBits.BitIndices()
	if len(indices) == 0 {
		return 0
	}
	return primitives.CommitteeIndex(uint64(indices[0]))
}

func (a *SingleAttestationIzar) Version() int {
	return version.Izar
}

func (a *SingleAttestationIzar) IsNil() bool {
	return a == nil || a.Data == nil
}

func (*SingleAttestationIzar) IsSingle() bool {
	return true
}

func (*SingleAttestationIzar) IsAggregated() bool {
	return false
}

func (a *SingleAttestationIzar) Clone() Att {
	return a.Copy()
}

func (a *SingleAttestationIzar) Copy() *SingleAttestationIzar {
	if a == nil {
		return nil
	}
	return &SingleAttestationIzar{
		CommitteeId:   a.CommitteeId,
		AttesterIndex: a.AttesterIndex,
		Data:          a.Data.Copy(),
		Signature:     bytesutil.SafeCopyBytes(a.Signature),
	}
}

func (a *SingleAttestationIzar) GetAttestingIndex() primitives.ValidatorIndex {
	return a.AttesterIndex
}

func (a *SingleAttestationIzar) CommitteeBitsVal() bitfield.Bitfield {
	cb := primitives.NewAttestationCommitteeBits()
	cb.SetBitAt(uint64(a.CommitteeId), true)
	return cb
}

func (*SingleAttestationIzar) GetAggregationBits() bitfield.Bitlist {
	return nil
}

func (a *SingleAttestationIzar) SetSignature(sig []byte) {
	a.Signature = sig
}

func (a *SingleAttestationIzar) GetCommitteeIndex() primitives.CommitteeIndex {
	return a.CommitteeId
}

func (a *IndexedAttestationIzar) Version() int {
	return version.Izar
}

func (a *IndexedAttestationIzar) IsNil() bool {
	return a == nil || a.Data == nil
}

func (a *IndexedAttestationIzar) Copy() *IndexedAttestationIzar {
	if a == nil {
		return nil
	}
	var indices []uint64
	if a.AttestingIndices != nil {
		indices = make([]uint64, len(a.AttestingIndices))
		copy(indices, a.AttestingIndices)
	}
	return &IndexedAttestationIzar{
		AttestingIndices: indices,
		Data:             a.Data.Copy(),
		Signatures:       bytesutil.SafeCopy2dBytes(a.Signatures),
	}
}

func (a *AttesterSlashingIzar) Version() int {
	return version.Izar
}

func (a *AttesterSlashingIzar) IsNil() bool {
	return a == nil || a.Attestation_1.IsNil() || a.Attestation_2.IsNil()
}

func (a *AttesterSlashingIzar) FirstAttestation() IndexedAtt {
	return a.Attestation_1
}

func (a *AttesterSlashingIzar) SecondAttestation() IndexedAtt {
	return a.Attestation_2
}

func (a *AttesterSlashingIzar) Copy() *AttesterSlashingIzar {
	if a == nil {
		return nil
	}
	return &AttesterSlashingIzar{
		Attestation_1: a.Attestation_1.Copy(),
		Attestation_2: a.Attestation_2.Copy(),
	}
}

func (h *SignedBeaconBlockHeaderIzar) Copy() *SignedBeaconBlockHeaderIzar {
	if h == nil {
		return nil
	}
	return &SignedBeaconBlockHeaderIzar{
		Header:    h.Header.Copy(),
		Signature: bytesutil.SafeCopyBytes(h.Signature),
	}
}

func (s *ProposerSlashingIzar) Copy() *ProposerSlashingIzar {
	if s == nil {
		return nil
	}
	return &ProposerSlashingIzar{
		Header_1: s.Header_1.Copy(),
		Header_2: s.Header_2.Copy(),
	}
}

func (sb *SignedExecutionPayloadBidIzar) Copy() *SignedExecutionPayloadBidIzar {
	if sb == nil {
		return nil
	}
	return &SignedExecutionPayloadBidIzar{
		Message:   sb.Message.Copy(),
		Signature: bytesutil.SafeCopyBytes(sb.Signature),
	}
}

func CopyExecutionRequestsIzar(e *enginev1.ExecutionRequestsIzar) *enginev1.ExecutionRequestsIzar {
	if e == nil {
		return nil
	}
	copied := enginev1.ExecutionRequestsIzarFromHeze(CopyExecutionRequestsHeze(e.Heze()))
	copied.ValidatorDeposits = make([]*enginev1.ValidatorDepositRequest, len(e.ValidatorDeposits))
	for i, r := range e.ValidatorDeposits {
		copied.ValidatorDeposits[i] = &enginev1.ValidatorDepositRequest{
			Pubkey:              bytesutil.SafeCopyBytes(r.Pubkey),
			VrfRoot:             bytesutil.SafeCopyBytes(r.VrfRoot),
			ExecutionAddress:    bytesutil.SafeCopyBytes(r.ExecutionAddress),
			MaxEffectiveBalance: r.MaxEffectiveBalance,
			Amount:              r.Amount,
		}
	}
	copied.BuilderDeposits = make([]*enginev1.BuilderDepositRequestIzar, len(e.BuilderDeposits))
	for i, r := range e.BuilderDeposits {
		copied.BuilderDeposits[i] = &enginev1.BuilderDepositRequestIzar{
			Pubkey:           bytesutil.SafeCopyBytes(r.Pubkey),
			ExecutionAddress: bytesutil.SafeCopyBytes(r.ExecutionAddress),
			Amount:           r.Amount,
		}
	}
	return copied
}

func CopySignedBeaconBlockIzar(sb *SignedBeaconBlockIzar) *SignedBeaconBlockIzar {
	if sb == nil {
		return nil
	}
	return &SignedBeaconBlockIzar{
		Block:     copyBeaconBlockIzar(sb.Block),
		Signature: bytesutil.SafeCopyBytes(sb.Signature),
	}
}

func copyBeaconBlockIzar(b *BeaconBlockIzar) *BeaconBlockIzar {
	if b == nil {
		return nil
	}
	return &BeaconBlockIzar{
		Slot:          b.Slot,
		ProposerIndex: b.ProposerIndex,
		ParentRoot:    bytesutil.SafeCopyBytes(b.ParentRoot),
		StateRoot:     bytesutil.SafeCopyBytes(b.StateRoot),
		Body:          copyBeaconBlockBodyIzar(b.Body),
	}
}

func copyBeaconBlockBodyIzar(body *BeaconBlockBodyIzar) *BeaconBlockBodyIzar {
	if body == nil {
		return nil
	}
	return &BeaconBlockBodyIzar{
		RandaoReveal:              bytesutil.SafeCopy2dBytes(body.RandaoReveal),
		Graffiti:                  bytesutil.SafeCopyBytes(body.Graffiti),
		ProposerSlashings:         CopySlice(body.ProposerSlashings),
		AttesterSlashings:         CopySlice(body.AttesterSlashings),
		Attestations:              CopySlice(body.Attestations),
		SignedExecutionPayloadBid: body.SignedExecutionPayloadBid.Copy(),
		ParentExecutionRequests:   CopyExecutionRequestsIzar(body.ParentExecutionRequests),
	}
}
