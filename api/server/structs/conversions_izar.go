package structs

import (
	"fmt"
	"strconv"

	"github.com/OffchainLabs/prysm/v7/api/server"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/container/slice"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

func VRFProofToConsensus(nodes []string) ([][]byte, error) {
	if len(nodes) != fieldparams.VRFProofNodes {
		return nil, fmt.Errorf("VRF proof of %d nodes, expected %d", len(nodes), fieldparams.VRFProofNodes)
	}
	return decodeHexSlice(nodes, fieldparams.VRFNodeLength, "")
}

func ValidatorIzarFromConsensus(v *eth.ValidatorIzar) *ValidatorIzar {
	var validatorVersion uint8
	if len(v.Version) == 1 {
		validatorVersion = v.Version[0]
	}
	return &ValidatorIzar{
		Version:                    strconv.FormatUint(uint64(validatorVersion), 10),
		Pubkey:                     hexutil.Encode(v.PublicKey),
		VrfRoot:                    hexutil.Encode(v.VrfRoot),
		ExecutionAddress:           hexutil.Encode(v.ExecutionAddress),
		MaxEffectiveBalance:        fmt.Sprintf("%d", v.MaxEffectiveBalance),
		EffectiveBalance:           fmt.Sprintf("%d", v.EffectiveBalance),
		Slashed:                    v.Slashed,
		ActivationEligibilityEpoch: fmt.Sprintf("%d", v.ActivationEligibilityEpoch),
		ActivationEpoch:            fmt.Sprintf("%d", v.ActivationEpoch),
		ExitEpoch:                  fmt.Sprintf("%d", v.ExitEpoch),
		WithdrawableEpoch:          fmt.Sprintf("%d", v.WithdrawableEpoch),
	}
}

func (v *ValidatorIzar) ToConsensus() (*eth.ValidatorIzar, error) {
	if v == nil {
		return nil, errNilValue
	}

	pubkey, err := bytesutil.DecodeHexWithLength(v.Pubkey, fieldparams.XMSSPubkeyLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "Pubkey")
	}

	vrfRoot, err := bytesutil.DecodeHexWithLength(v.VrfRoot, fieldparams.VRFNodeLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "VrfRoot")
	}

	validatorVersion, err := strconv.ParseUint(v.Version, 10, 8)
	if err != nil {
		return nil, server.NewDecodeError(err, "Version")
	}

	executionAddress, err := bytesutil.DecodeHexWithLength(v.ExecutionAddress, fieldparams.FeeRecipientLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "ExecutionAddress")
	}

	maxEffectiveBalance, err := strconv.ParseUint(v.MaxEffectiveBalance, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "MaxEffectiveBalance")
	}

	effectiveBalance, err := strconv.ParseUint(v.EffectiveBalance, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "EffectiveBalance")
	}

	activationEligibilityEpoch, err := strconv.ParseUint(v.ActivationEligibilityEpoch, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "ActivationEligibilityEpoch")
	}

	activationEpoch, err := strconv.ParseUint(v.ActivationEpoch, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "ActivationEpoch")
	}

	exitEpoch, err := strconv.ParseUint(v.ExitEpoch, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "ExitEpoch")
	}

	withdrawableEpoch, err := strconv.ParseUint(v.WithdrawableEpoch, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "WithdrawableEpoch")
	}

	return &eth.ValidatorIzar{
		Version:                    []byte{byte(validatorVersion)},
		PublicKey:                  pubkey,
		VrfRoot:                    vrfRoot,
		ExecutionAddress:           executionAddress,
		MaxEffectiveBalance:        maxEffectiveBalance,
		EffectiveBalance:           effectiveBalance,
		Slashed:                    v.Slashed,
		ActivationEligibilityEpoch: primitives.Epoch(activationEligibilityEpoch),
		ActivationEpoch:            primitives.Epoch(activationEpoch),
		ExitEpoch:                  primitives.Epoch(exitEpoch),
		WithdrawableEpoch:          primitives.Epoch(withdrawableEpoch),
	}, nil
}

func SingleAttIzarFromConsensus(a *eth.SingleAttestationIzar) *SingleAttestation {
	return &SingleAttestation{
		CommitteeIndex: fmt.Sprintf("%d", a.CommitteeId),
		AttesterIndex:  fmt.Sprintf("%d", a.AttesterIndex),
		Data:           AttDataFromConsensus(a.Data),
		Signature:      hexutil.Encode(a.Signature),
	}
}

func (a *SingleAttestation) ToConsensusIzar() (*eth.SingleAttestationIzar, error) {
	if a == nil {
		return nil, errNilValue
	}

	committeeIndex, err := strconv.ParseUint(a.CommitteeIndex, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "CommitteeIndex")
	}

	attesterIndex, err := strconv.ParseUint(a.AttesterIndex, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "AttesterIndex")
	}

	if a.Data == nil {
		return nil, server.NewDecodeError(errNilValue, "Data")
	}

	data, err := a.Data.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Data")
	}

	signature, err := decodeXMSSSignature(a.Signature)
	if err != nil {
		return nil, server.NewDecodeError(err, "Signature")
	}

	return &eth.SingleAttestationIzar{
		CommitteeId:   primitives.CommitteeIndex(committeeIndex),
		AttesterIndex: primitives.ValidatorIndex(attesterIndex),
		Data:          data,
		Signature:     signature,
	}, nil
}

func AttIzarFromConsensus(a *eth.AttestationIzar) *AttestationIzar {
	return &AttestationIzar{
		AggregationBits: hexutil.Encode(a.AggregationBits),
		Data:            AttDataFromConsensus(a.Data),
		CommitteeBits:   hexutil.Encode(a.CommitteeBits),
		Signature:       encodeHexSlice(a.Signatures),
	}
}

func (a *AttestationIzar) ToConsensus() (*eth.AttestationIzar, error) {
	if a == nil {
		return nil, errNilValue
	}

	aggregationBits, err := hexutil.Decode(a.AggregationBits)
	if err != nil {
		return nil, server.NewDecodeError(err, "AggregationBits")
	}

	if a.Data == nil {
		return nil, server.NewDecodeError(errNilValue, "Data")
	}

	data, err := a.Data.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Data")
	}

	committeeBits, err := decodeCommitteeBitsIzar(a.CommitteeBits)
	if err != nil {
		return nil, server.NewDecodeError(err, "CommitteeBits")
	}

	signatures, err := decodeHexSlice(a.Signature, fieldparams.XMSSSignatureLength, "Signature")
	if err != nil {
		return nil, err
	}

	return &eth.AttestationIzar{
		AggregationBits: aggregationBits,
		Data:            data,
		CommitteeBits:   committeeBits,
		Signatures:      signatures,
	}, nil
}

func AttsIzarFromConsensus(src []*eth.AttestationIzar) []*AttestationIzar {
	attestations := make([]*AttestationIzar, len(src))
	for i, attestation := range src {
		attestations[i] = AttIzarFromConsensus(attestation)
	}

	return attestations
}

func AttsIzarToConsensus(src []*AttestationIzar) ([]*eth.AttestationIzar, error) {
	if err := slice.VerifyMaxLength(src, params.BeaconConfig().MaxAttestationsIzar); err != nil {
		return nil, err
	}

	attestations := make([]*eth.AttestationIzar, len(src))
	for i, attestation := range src {
		var err error
		if attestations[i], err = attestation.ToConsensus(); err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("[%d]", i))
		}
	}

	return attestations, nil
}

func IndexedAttIzarFromConsensus(a *eth.IndexedAttestationIzar) *IndexedAttestationIzar {
	indices := make([]string, len(a.AttestingIndices))
	for i, index := range a.AttestingIndices {
		indices[i] = fmt.Sprintf("%d", index)
	}

	return &IndexedAttestationIzar{
		AttestingIndices: indices,
		Data:             AttDataFromConsensus(a.Data),
		Signature:        encodeHexSlice(a.Signatures),
	}
}

func (a *IndexedAttestationIzar) ToConsensus() (*eth.IndexedAttestationIzar, error) {
	if a == nil {
		return nil, errNilValue
	}

	indices := make([]uint64, len(a.AttestingIndices))
	for i, index := range a.AttestingIndices {
		var err error
		if indices[i], err = strconv.ParseUint(index, 10, 64); err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("AttestingIndices[%d]", i))
		}
	}

	if a.Data == nil {
		return nil, server.NewDecodeError(errNilValue, "Data")
	}

	data, err := a.Data.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Data")
	}

	signatures, err := decodeHexSlice(a.Signature, fieldparams.XMSSSignatureLength, "Signature")
	if err != nil {
		return nil, err
	}

	return &eth.IndexedAttestationIzar{
		AttestingIndices: indices,
		Data:             data,
		Signatures:       signatures,
	}, nil
}

func AttesterSlashingIzarFromConsensus(s *eth.AttesterSlashingIzar) *AttesterSlashingIzar {
	return &AttesterSlashingIzar{
		Attestation1: IndexedAttIzarFromConsensus(s.Attestation_1),
		Attestation2: IndexedAttIzarFromConsensus(s.Attestation_2),
	}
}

func (s *AttesterSlashingIzar) ToConsensus() (*eth.AttesterSlashingIzar, error) {
	if s == nil {
		return nil, errNilValue
	}

	attestation1, err := s.Attestation1.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Attestation1")
	}

	attestation2, err := s.Attestation2.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Attestation2")
	}

	return &eth.AttesterSlashingIzar{
		Attestation_1: attestation1,
		Attestation_2: attestation2,
	}, nil
}

func PayloadAttestationMessageIzarFromConsensus(m *eth.PayloadAttestationMessageIzar) *PayloadAttestationMessage {
	return &PayloadAttestationMessage{
		ValidatorIndex: fmt.Sprintf("%d", m.ValidatorIndex),
		Data:           PayloadAttestationDataFromConsensus(m.Data),
		Signature:      hexutil.Encode(m.Signature),
	}
}

func (p *PayloadAttestationMessage) ToConsensusIzar() (*eth.PayloadAttestationMessageIzar, error) {
	if p == nil {
		return nil, errNilValue
	}

	validatorIndex, err := strconv.ParseUint(p.ValidatorIndex, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "ValidatorIndex")
	}

	data, err := p.Data.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Data")
	}

	signature, err := decodeXMSSSignature(p.Signature)
	if err != nil {
		return nil, server.NewDecodeError(err, "Signature")
	}

	return &eth.PayloadAttestationMessageIzar{
		ValidatorIndex: primitives.ValidatorIndex(validatorIndex),
		Data:           data,
		Signature:      signature,
	}, nil
}

func SignedProposerPreferencesIzarFromConsensus(s *eth.SignedProposerPreferencesIzar) *SignedProposerPreferences {
	return &SignedProposerPreferences{
		Message:   ProposerPreferencesFromConsensus(s.Message),
		Signature: hexutil.Encode(s.Signature),
	}
}

func (s *SignedProposerPreferences) ToConsensusIzar() (*eth.SignedProposerPreferencesIzar, error) {
	if s == nil {
		return nil, errNilValue
	}

	if s.Message == nil {
		return nil, server.NewDecodeError(errNilValue, "Message")
	}

	message, err := s.Message.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Message")
	}

	signature, err := decodeXMSSSignature(s.Signature)
	if err != nil {
		return nil, server.NewDecodeError(err, "Signature")
	}

	return &eth.SignedProposerPreferencesIzar{
		Message:   message,
		Signature: signature,
	}, nil
}

func SignedBeaconBlockHeaderIzarFromConsensus(h *eth.SignedBeaconBlockHeaderIzar) *SignedBeaconBlockHeader {
	return &SignedBeaconBlockHeader{
		Message:   BeaconBlockHeaderFromConsensus(h.Header),
		Signature: hexutil.Encode(h.Signature),
	}
}

func (h *SignedBeaconBlockHeader) ToConsensusIzar() (*eth.SignedBeaconBlockHeaderIzar, error) {
	if h == nil {
		return nil, errNilValue
	}

	header, err := h.Message.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Message")
	}

	signature, err := decodeXMSSSignature(h.Signature)
	if err != nil {
		return nil, server.NewDecodeError(err, "Signature")
	}

	return &eth.SignedBeaconBlockHeaderIzar{
		Header:    header,
		Signature: signature,
	}, nil
}

func ProposerSlashingIzarFromConsensus(s *eth.ProposerSlashingIzar) *ProposerSlashing {
	return &ProposerSlashing{
		SignedHeader1: SignedBeaconBlockHeaderIzarFromConsensus(s.Header_1),
		SignedHeader2: SignedBeaconBlockHeaderIzarFromConsensus(s.Header_2),
	}
}

func (s *ProposerSlashing) ToConsensusIzar() (*eth.ProposerSlashingIzar, error) {
	if s == nil {
		return nil, errNilValue
	}

	header1, err := s.SignedHeader1.ToConsensusIzar()
	if err != nil {
		return nil, server.NewDecodeError(err, "SignedHeader1")
	}

	header2, err := s.SignedHeader2.ToConsensusIzar()
	if err != nil {
		return nil, server.NewDecodeError(err, "SignedHeader2")
	}

	return &eth.ProposerSlashingIzar{
		Header_1: header1,
		Header_2: header2,
	}, nil
}

func SignedExecutionPayloadBidIzarFromConsensus(b *eth.SignedExecutionPayloadBidIzar) *SignedExecutionPayloadBid {
	return &SignedExecutionPayloadBid{
		Message:   ExecutionPayloadBidFromConsensus(b.Message),
		Signature: hexutil.Encode(b.Signature),
	}
}

func (b *SignedExecutionPayloadBid) ToConsensusIzar() (*eth.SignedExecutionPayloadBidIzar, error) {
	if b == nil {
		return nil, errNilValue
	}

	message, err := b.Message.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Message")
	}

	signature, err := decodeXMSSSignature(b.Signature)
	if err != nil {
		return nil, server.NewDecodeError(err, "Signature")
	}

	return &eth.SignedExecutionPayloadBidIzar{
		Message:   message,
		Signature: signature,
	}, nil
}

func ExecutionRequestsIzarFromConsensus(r *enginev1.ExecutionRequestsIzar) *ExecutionRequestsIzar {
	heze := ExecutionRequestsHezeFromConsensus(r.Heze())

	validatorDeposits := make([]*ValidatorDepositRequest, len(r.ValidatorDeposits))
	for i, request := range r.ValidatorDeposits {
		validatorDeposits[i] = &ValidatorDepositRequest{
			Pubkey:              hexutil.Encode(request.Pubkey),
			VrfRoot:             hexutil.Encode(request.VrfRoot),
			ExecutionAddress:    hexutil.Encode(request.ExecutionAddress),
			MaxEffectiveBalance: fmt.Sprintf("%d", request.MaxEffectiveBalance),
			Amount:              fmt.Sprintf("%d", request.Amount),
		}
	}

	builderDeposits := make([]*BuilderDepositRequestIzar, len(r.BuilderDeposits))
	for i, request := range r.BuilderDeposits {
		builderDeposits[i] = &BuilderDepositRequestIzar{
			Pubkey:           hexutil.Encode(request.Pubkey),
			ExecutionAddress: hexutil.Encode(request.ExecutionAddress),
			Amount:           fmt.Sprintf("%d", request.Amount),
		}
	}

	return &ExecutionRequestsIzar{
		Deposits:                 heze.Deposits,
		Withdrawals:              heze.Withdrawals,
		Consolidations:           heze.Consolidations,
		LegacyBuilderDeposits:    heze.BuilderDeposits,
		BuilderExits:             heze.BuilderExits,
		ValidatorPQRegistrations: heze.ValidatorPQRegistrations,
		BuilderPQRegistrations:   heze.BuilderPQRegistrations,
		ValidatorDeposits:        validatorDeposits,
		BuilderDeposits:          builderDeposits,
	}
}

func (r *ValidatorDepositRequest) ToConsensus() (*enginev1.ValidatorDepositRequest, error) {
	if r == nil {
		return nil, errNilValue
	}
	pubkey, err := bytesutil.DecodeHexWithLength(r.Pubkey, fieldparams.XMSSPubkeyLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "Pubkey")
	}
	vrfRoot, err := bytesutil.DecodeHexWithLength(r.VrfRoot, fieldparams.VRFNodeLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "VrfRoot")
	}
	address, err := bytesutil.DecodeHexWithLength(r.ExecutionAddress, fieldparams.FeeRecipientLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "ExecutionAddress")
	}
	maxEffectiveBalance, err := strconv.ParseUint(r.MaxEffectiveBalance, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "MaxEffectiveBalance")
	}
	amount, err := strconv.ParseUint(r.Amount, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "Amount")
	}
	return &enginev1.ValidatorDepositRequest{
		Pubkey:              pubkey,
		VrfRoot:             vrfRoot,
		ExecutionAddress:    address,
		MaxEffectiveBalance: maxEffectiveBalance,
		Amount:              amount,
	}, nil
}

func (r *BuilderDepositRequestIzar) ToConsensus() (*enginev1.BuilderDepositRequestIzar, error) {
	if r == nil {
		return nil, errNilValue
	}
	pubkey, err := bytesutil.DecodeHexWithLength(r.Pubkey, fieldparams.XMSSPubkeyLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "Pubkey")
	}
	address, err := bytesutil.DecodeHexWithLength(r.ExecutionAddress, fieldparams.FeeRecipientLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "ExecutionAddress")
	}
	amount, err := strconv.ParseUint(r.Amount, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "Amount")
	}
	return &enginev1.BuilderDepositRequestIzar{Pubkey: pubkey, ExecutionAddress: address, Amount: amount}, nil
}

func (r *ExecutionRequestsIzar) ToConsensus() (*enginev1.ExecutionRequestsIzar, error) {
	if r == nil {
		return nil, server.NewDecodeError(errNilValue, "ExecutionRequestsIzar")
	}

	if err := slice.VerifyMaxLength(r.LegacyBuilderDeposits, params.BeaconConfig().MaxLegacyBuilderDepositRequestsPerPayload); err != nil {
		return nil, err
	}
	heze, err := (&ExecutionRequestsHeze{
		ExecutionRequestsGloas: ExecutionRequestsGloas{
			Deposits:        r.Deposits,
			Withdrawals:     r.Withdrawals,
			Consolidations:  r.Consolidations,
			BuilderDeposits: r.LegacyBuilderDeposits,
			BuilderExits:    r.BuilderExits,
		},
		ValidatorPQRegistrations: r.ValidatorPQRegistrations,
		BuilderPQRegistrations:   r.BuilderPQRegistrations,
	}).ToConsensus()
	if err != nil {
		return nil, err
	}
	requests := enginev1.ExecutionRequestsIzarFromHeze(heze)

	if err := slice.VerifyMaxLength(r.ValidatorDeposits, params.BeaconConfig().MaxValidatorDepositRequestsPerPayload); err != nil {
		return nil, err
	}
	requests.ValidatorDeposits = make([]*enginev1.ValidatorDepositRequest, len(r.ValidatorDeposits))
	for i, request := range r.ValidatorDeposits {
		if requests.ValidatorDeposits[i], err = request.ToConsensus(); err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("ExecutionRequests.ValidatorDeposits[%d]", i))
		}
	}

	if err := slice.VerifyMaxLength(r.BuilderDeposits, params.BeaconConfig().MaxBuilderDepositRequestsPerPayload); err != nil {
		return nil, err
	}
	requests.BuilderDeposits = make([]*enginev1.BuilderDepositRequestIzar, len(r.BuilderDeposits))
	for i, request := range r.BuilderDeposits {
		if requests.BuilderDeposits[i], err = request.ToConsensus(); err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("ExecutionRequests.BuilderDeposits[%d]", i))
		}
	}

	return requests, nil
}

func ExecutionPayloadEnvelopeIzarFromConsensus(e *eth.ExecutionPayloadEnvelopeIzar) (*ExecutionPayloadEnvelopeIzar, error) {
	payload, err := ExecutionPayloadGloasFromConsensus(e.Payload)
	if err != nil {
		return nil, err
	}

	var requests *ExecutionRequestsIzar
	if e.ExecutionRequests != nil {
		requests = ExecutionRequestsIzarFromConsensus(e.ExecutionRequests)
	}

	return &ExecutionPayloadEnvelopeIzar{
		Payload:               payload,
		ExecutionRequests:     requests,
		BuilderIndex:          fmt.Sprintf("%d", e.BuilderIndex),
		BeaconBlockRoot:       hexutil.Encode(e.BeaconBlockRoot),
		ParentBeaconBlockRoot: hexutil.Encode(e.ParentBeaconBlockRoot),
	}, nil
}

func (e *ExecutionPayloadEnvelopeIzar) ToConsensus() (*eth.ExecutionPayloadEnvelopeIzar, error) {
	if e == nil {
		return nil, errNilValue
	}

	if e.Payload == nil {
		return nil, server.NewDecodeError(errNilValue, "Payload")
	}

	payload, err := e.Payload.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Payload")
	}

	var requests *enginev1.ExecutionRequestsIzar
	if e.ExecutionRequests != nil {
		if requests, err = e.ExecutionRequests.ToConsensus(); err != nil {
			return nil, server.NewDecodeError(err, "ExecutionRequests")
		}
	}

	builderIndex, err := strconv.ParseUint(e.BuilderIndex, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "BuilderIndex")
	}

	beaconBlockRoot, err := bytesutil.DecodeHexWithLength(e.BeaconBlockRoot, fieldparams.RootLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "BeaconBlockRoot")
	}

	parentBeaconBlockRoot, err := bytesutil.DecodeHexWithLength(e.ParentBeaconBlockRoot, fieldparams.RootLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "ParentBeaconBlockRoot")
	}

	return &eth.ExecutionPayloadEnvelopeIzar{
		Payload:               payload,
		ExecutionRequests:     requests,
		BuilderIndex:          primitives.BuilderIndex(builderIndex),
		BeaconBlockRoot:       beaconBlockRoot,
		ParentBeaconBlockRoot: parentBeaconBlockRoot,
	}, nil
}

func SignedExecutionPayloadEnvelopeIzarFromConsensus(e *eth.SignedExecutionPayloadEnvelopeIzar) (*SignedExecutionPayloadEnvelopeIzar, error) {
	message, err := ExecutionPayloadEnvelopeIzarFromConsensus(e.Message)
	if err != nil {
		return nil, err
	}

	return &SignedExecutionPayloadEnvelopeIzar{
		Message:   message,
		Signature: hexutil.Encode(e.Signature),
	}, nil
}

func (e *SignedExecutionPayloadEnvelopeIzar) ToConsensus() (*eth.SignedExecutionPayloadEnvelopeIzar, error) {
	if e == nil {
		return nil, errNilValue
	}

	message, err := e.Message.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Message")
	}

	signature, err := decodeXMSSSignature(e.Signature)
	if err != nil {
		return nil, server.NewDecodeError(err, "Signature")
	}

	return &eth.SignedExecutionPayloadEnvelopeIzar{
		Message:   message,
		Signature: signature,
	}, nil
}

func SignedExecutionPayloadEnvelopeContentsIzarFromConsensus(
	signed *eth.SignedExecutionPayloadEnvelopeIzar,
	kzgProofs, blobs [][]byte,
) (*SignedExecutionPayloadEnvelopeContentsIzar, error) {
	envelope, err := SignedExecutionPayloadEnvelopeIzarFromConsensus(signed)
	if err != nil {
		return nil, err
	}

	return &SignedExecutionPayloadEnvelopeContentsIzar{
		SignedExecutionPayloadEnvelope: envelope,
		KzgProofs:                      encodeHexSlice(kzgProofs),
		Blobs:                          encodeHexSlice(blobs),
	}, nil
}

func (c *SignedExecutionPayloadEnvelopeContentsIzar) ToConsensus() (*eth.SignedExecutionPayloadEnvelopeIzar, [][]byte, [][]byte, error) {
	if c == nil {
		return nil, nil, nil, errNilValue
	}

	envelope, err := c.SignedExecutionPayloadEnvelope.ToConsensus()
	if err != nil {
		return nil, nil, nil, server.NewDecodeError(err, "SignedExecutionPayloadEnvelope")
	}

	kzgProofs, err := decodeHexSlice(c.KzgProofs, fieldparams.BLSPubkeyLength, "KzgProofs")
	if err != nil {
		return nil, nil, nil, err
	}

	blobs, err := decodeHexSlice(c.Blobs, fieldparams.BlobSize, "Blobs")
	if err != nil {
		return nil, nil, nil, err
	}

	return envelope, kzgProofs, blobs, nil
}

func BeaconBlockIzarFromConsensus(b *eth.BeaconBlockIzar) *BeaconBlockIzar {
	body := b.Body

	proposerSlashings := make([]*ProposerSlashing, len(body.ProposerSlashings))
	for i, slashing := range body.ProposerSlashings {
		proposerSlashings[i] = ProposerSlashingIzarFromConsensus(slashing)
	}

	attesterSlashings := make([]*AttesterSlashingIzar, len(body.AttesterSlashings))
	for i, slashing := range body.AttesterSlashings {
		attesterSlashings[i] = AttesterSlashingIzarFromConsensus(slashing)
	}

	var parentExecutionRequests *ExecutionRequestsIzar
	if body.ParentExecutionRequests != nil {
		parentExecutionRequests = ExecutionRequestsIzarFromConsensus(body.ParentExecutionRequests)
	}

	var signedBid *SignedExecutionPayloadBid
	if body.SignedExecutionPayloadBid != nil {
		signedBid = SignedExecutionPayloadBidIzarFromConsensus(body.SignedExecutionPayloadBid)
	}

	return &BeaconBlockIzar{
		Slot:          fmt.Sprintf("%d", b.Slot),
		ProposerIndex: fmt.Sprintf("%d", b.ProposerIndex),
		ParentRoot:    hexutil.Encode(b.ParentRoot),
		StateRoot:     hexutil.Encode(b.StateRoot),
		Body: &BeaconBlockBodyIzar{
			RandaoReveal:              encodeHexSlice(body.RandaoReveal),
			Graffiti:                  hexutil.Encode(body.Graffiti),
			ProposerSlashings:         proposerSlashings,
			AttesterSlashings:         attesterSlashings,
			Attestations:              AttsIzarFromConsensus(body.Attestations),
			SignedExecutionPayloadBid: signedBid,
			ParentExecutionRequests:   parentExecutionRequests,
		},
	}
}

func SignedBeaconBlockIzarFromConsensus(b *eth.SignedBeaconBlockIzar) *SignedBeaconBlockIzar {
	return &SignedBeaconBlockIzar{
		Message:   BeaconBlockIzarFromConsensus(b.Block),
		Signature: hexutil.Encode(b.Signature),
	}
}

func (b *BeaconBlockIzar) ToConsensus() (*eth.BeaconBlockIzar, error) {
	if b == nil {
		return nil, errNilValue
	}

	slot, err := strconv.ParseUint(b.Slot, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "Slot")
	}

	proposerIndex, err := strconv.ParseUint(b.ProposerIndex, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "ProposerIndex")
	}

	parentRoot, err := bytesutil.DecodeHexWithLength(b.ParentRoot, fieldparams.RootLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "ParentRoot")
	}

	stateRoot, err := bytesutil.DecodeHexWithLength(b.StateRoot, fieldparams.RootLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "StateRoot")
	}

	body, err := b.Body.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Body")
	}

	return &eth.BeaconBlockIzar{
		Slot:          primitives.Slot(slot),
		ProposerIndex: primitives.ValidatorIndex(proposerIndex),
		ParentRoot:    parentRoot,
		StateRoot:     stateRoot,
		Body:          body,
	}, nil
}

func (b *BeaconBlockBodyIzar) ToConsensus() (*eth.BeaconBlockBodyIzar, error) {
	if b == nil {
		return nil, errNilValue
	}

	if b.SignedExecutionPayloadBid == nil {
		return nil, server.NewDecodeError(errNilValue, "SignedExecutionPayloadBid")
	}

	randaoReveal, err := VRFProofToConsensus(b.RandaoReveal)
	if err != nil {
		return nil, server.NewDecodeError(err, "RandaoReveal")
	}

	graffiti, err := bytesutil.DecodeHexWithLength(b.Graffiti, fieldparams.RootLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "Graffiti")
	}

	if err := slice.VerifyMaxLength(b.ProposerSlashings, params.BeaconConfig().MaxProposerSlashings); err != nil {
		return nil, server.NewDecodeError(err, "ProposerSlashings")
	}

	proposerSlashings := make([]*eth.ProposerSlashingIzar, len(b.ProposerSlashings))
	for i, slashing := range b.ProposerSlashings {
		if proposerSlashings[i], err = slashing.ToConsensusIzar(); err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("ProposerSlashings[%d]", i))
		}
	}

	if err := slice.VerifyMaxLength(b.AttesterSlashings, params.BeaconConfig().MaxAttesterSlashingsElectra); err != nil {
		return nil, server.NewDecodeError(err, "AttesterSlashings")
	}

	attesterSlashings := make([]*eth.AttesterSlashingIzar, len(b.AttesterSlashings))
	for i, slashing := range b.AttesterSlashings {
		if attesterSlashings[i], err = slashing.ToConsensus(); err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("AttesterSlashings[%d]", i))
		}
	}

	attestations, err := AttsIzarToConsensus(b.Attestations)
	if err != nil {
		return nil, server.NewDecodeError(err, "Attestations")
	}

	signedBid, err := b.SignedExecutionPayloadBid.ToConsensusIzar()
	if err != nil {
		return nil, server.NewDecodeError(err, "SignedExecutionPayloadBid")
	}

	var parentExecutionRequests *enginev1.ExecutionRequestsIzar
	if b.ParentExecutionRequests != nil {
		if parentExecutionRequests, err = b.ParentExecutionRequests.ToConsensus(); err != nil {
			return nil, server.NewDecodeError(err, "ParentExecutionRequests")
		}
	}

	return &eth.BeaconBlockBodyIzar{
		RandaoReveal:              randaoReveal,
		Graffiti:                  graffiti,
		ProposerSlashings:         proposerSlashings,
		AttesterSlashings:         attesterSlashings,
		Attestations:              attestations,
		SignedExecutionPayloadBid: signedBid,
		ParentExecutionRequests:   parentExecutionRequests,
	}, nil
}

func (b *SignedBeaconBlockIzar) ToGeneric() (*eth.GenericSignedBeaconBlock, error) {
	signed, err := b.ToConsensus()
	if err != nil {
		return nil, fmt.Errorf("convert block to consensus: %w", err)
	}
	return &eth.GenericSignedBeaconBlock{Block: &eth.GenericSignedBeaconBlock_Izar{Izar: signed}}, nil
}

func (b *BeaconBlockIzar) ToGeneric() (*eth.GenericBeaconBlock, error) {
	block, err := b.ToConsensus()
	if err != nil {
		return nil, fmt.Errorf("convert block to consensus: %w", err)
	}
	return &eth.GenericBeaconBlock{Block: &eth.GenericBeaconBlock_Izar{Izar: block}}, nil
}

func (b *SignedBeaconBlockIzar) ToConsensus() (*eth.SignedBeaconBlockIzar, error) {
	if b == nil {
		return nil, errNilValue
	}

	block, err := b.Message.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Message")
	}

	signature, err := decodeXMSSSignature(b.Signature)
	if err != nil {
		return nil, server.NewDecodeError(err, "Signature")
	}

	return &eth.SignedBeaconBlockIzar{
		Block:     block,
		Signature: signature,
	}, nil
}

func BlockContentsIzarFromConsensus(
	block *eth.BeaconBlockIzar,
	envelope *eth.ExecutionPayloadEnvelopeIzar,
	kzgProofs, blobs [][]byte,
) (*BlockContentsIzar, error) {
	encodedEnvelope, err := ExecutionPayloadEnvelopeIzarFromConsensus(envelope)
	if err != nil {
		return nil, err
	}

	return &BlockContentsIzar{
		Block:                    BeaconBlockIzarFromConsensus(block),
		ExecutionPayloadEnvelope: encodedEnvelope,
		KzgProofs:                encodeHexSlice(kzgProofs),
		Blobs:                    encodeHexSlice(blobs),
	}, nil
}

func (c *BlockContentsIzar) ToConsensus() (*eth.BeaconBlockIzar, *eth.ExecutionPayloadEnvelopeIzar, [][]byte, [][]byte, error) {
	if c == nil {
		return nil, nil, nil, nil, errNilValue
	}

	block, err := c.Block.ToConsensus()
	if err != nil {
		return nil, nil, nil, nil, server.NewDecodeError(err, "Block")
	}

	envelope, err := c.ExecutionPayloadEnvelope.ToConsensus()
	if err != nil {
		return nil, nil, nil, nil, server.NewDecodeError(err, "ExecutionPayloadEnvelope")
	}

	kzgProofs, err := decodeHexSlice(c.KzgProofs, fieldparams.BLSPubkeyLength, "KzgProofs")
	if err != nil {
		return nil, nil, nil, nil, err
	}

	blobs, err := decodeHexSlice(c.Blobs, fieldparams.BlobSize, "Blobs")
	if err != nil {
		return nil, nil, nil, nil, err
	}

	return block, envelope, kzgProofs, blobs, nil
}

func decodeXMSSSignature(s string) ([]byte, error) {
	return bytesutil.DecodeHexWithLength(s, fieldparams.XMSSSignatureLength)
}

func decodeCommitteeBitsIzar(s string) ([]byte, error) {
	bits, err := hexutil.Decode(s)
	if err != nil {
		return nil, err
	}

	if expected := (params.BeaconConfig().MaxCommitteesPerSlot + 7) / 8; uint64(len(bits)) != expected {
		return nil, fmt.Errorf("committee bits of %d bytes, expected %d bytes", len(bits), expected)
	}

	return bits, nil
}
