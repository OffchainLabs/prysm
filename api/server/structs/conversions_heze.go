package structs

import (
	"fmt"
	"strconv"

	"github.com/OffchainLabs/prysm/v7/api/server"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// ToConsensus converts the JSON inclusion list to the consensus type.
func (il *InclusionList) ToConsensus() (*eth.InclusionList, error) {
	if il == nil {
		return nil, server.NewDecodeError(errNilValue, "InclusionList")
	}
	slot, err := strconv.ParseUint(il.Slot, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "Slot")
	}
	validatorIndex, err := strconv.ParseUint(il.ValidatorIndex, 10, 64)
	if err != nil {
		return nil, server.NewDecodeError(err, "ValidatorIndex")
	}
	dependentRoot, err := bytesutil.DecodeHexWithLength(il.DependentRoot, fieldparams.RootLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "DependentRoot")
	}
	txs := make([][]byte, len(il.Transactions))
	for i, tx := range il.Transactions {
		txs[i], err = bytesutil.DecodeHexWithMaxLength(tx, fieldparams.MaxBytesPerTxLength)
		if err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("Transactions[%d]", i))
		}
	}
	txList, err := enginev1.NewProgressiveTransactionList(txs)
	if err != nil {
		return nil, server.NewDecodeError(err, "Transactions")
	}
	return &eth.InclusionList{
		Slot:           primitives.Slot(slot),
		ValidatorIndex: primitives.ValidatorIndex(validatorIndex),
		DependentRoot:  dependentRoot,
		Transactions:   txList,
	}, nil
}

// ToConsensus converts the JSON signed inclusion list to the consensus type.
func (s *SignedInclusionList) ToConsensus() (*eth.SignedInclusionList, error) {
	if s == nil {
		return nil, server.NewDecodeError(errNilValue, "SignedInclusionList")
	}
	msg, err := s.Message.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Message")
	}
	sig, err := bytesutil.DecodeHexWithLength(s.Signature, fieldparams.BLSSignatureLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "Signature")
	}
	return &eth.SignedInclusionList{Message: msg, Signature: sig}, nil
}

// InclusionListFromConsensus converts the consensus inclusion list to the JSON type.
func InclusionListFromConsensus(il *eth.InclusionList) *InclusionList {
	if il == nil {
		return nil
	}
	return &InclusionList{
		Slot:           fmt.Sprintf("%d", il.Slot),
		ValidatorIndex: fmt.Sprintf("%d", il.ValidatorIndex),
		DependentRoot:  hexutil.Encode(il.DependentRoot),
		Transactions:   TransactionsFromConsensus(il.Transactions.Slice()),
	}
}

// SignedInclusionListFromConsensus converts the consensus signed inclusion list to the JSON type.
func SignedInclusionListFromConsensus(s *eth.SignedInclusionList) *SignedInclusionList {
	if s == nil {
		return nil
	}
	return &SignedInclusionList{
		Message:   InclusionListFromConsensus(s.Message),
		Signature: hexutil.Encode(s.Signature),
	}
}

// TransactionsFromConsensus hex encodes the transactions. It returns an empty list, not nil, for no transactions.
func TransactionsFromConsensus(txs [][]byte) []string {
	out := make([]string, len(txs))
	for i, tx := range txs {
		out[i] = hexutil.Encode(tx)
	}
	return out
}

// OmissionClaimsFromConsensus converts proto omission claims to the API form.
func OmissionClaimsFromConsensus(claims []*enginev1.OmissionClaim) []*OmissionClaim {
	out := make([]*OmissionClaim, len(claims))
	for i, c := range claims {
		out[i] = &OmissionClaim{
			TransactionHash: hexutil.Encode(c.TransactionHash),
			EvaluationIndex: fmt.Sprintf("%d", c.EvaluationIndex),
		}
	}
	return out
}

// OmissionClaimsToConsensus converts API omission claims to protos.
func OmissionClaimsToConsensus(claims []*OmissionClaim) ([]*enginev1.OmissionClaim, error) {
	if len(claims) > fieldparams.MaxOmissionClaims {
		return nil, fmt.Errorf("got %d omission claims, more than the limit of %d", len(claims), fieldparams.MaxOmissionClaims)
	}
	out := make([]*enginev1.OmissionClaim, len(claims))
	for i, c := range claims {
		if c == nil {
			return nil, server.NewDecodeError(errNilValue, fmt.Sprintf("OmissionClaims[%d]", i))
		}
		hash, err := bytesutil.DecodeHexWithLength(c.TransactionHash, fieldparams.RootLength)
		if err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("OmissionClaims[%d].TransactionHash", i))
		}
		idx, err := strconv.ParseUint(c.EvaluationIndex, 10, 64)
		if err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("OmissionClaims[%d].EvaluationIndex", i))
		}
		out[i] = &enginev1.OmissionClaim{TransactionHash: hash, EvaluationIndex: idx}
	}
	return out, nil
}

// ExecutionPayloadEnvelopeHezeFromConsensus converts a proto Heze envelope to the API struct.
func ExecutionPayloadEnvelopeHezeFromConsensus(e *eth.ExecutionPayloadEnvelopeHeze) (*ExecutionPayloadEnvelopeHeze, error) {
	base, err := ExecutionPayloadEnvelopeFromConsensus(&eth.ExecutionPayloadEnvelope{
		Payload:               e.Payload,
		ExecutionRequests:     e.ExecutionRequests,
		BuilderIndex:          e.BuilderIndex,
		BeaconBlockRoot:       e.BeaconBlockRoot,
		ParentBeaconBlockRoot: e.ParentBeaconBlockRoot,
	})
	if err != nil {
		return nil, err
	}
	return &ExecutionPayloadEnvelopeHeze{ExecutionPayloadEnvelope: *base, OmissionClaims: OmissionClaimsFromConsensus(e.OmissionClaims)}, nil
}

// SignedExecutionPayloadEnvelopeHezeFromConsensus converts a signed proto Heze envelope to the API struct.
func SignedExecutionPayloadEnvelopeHezeFromConsensus(e *eth.SignedExecutionPayloadEnvelopeHeze) (*SignedExecutionPayloadEnvelopeHeze, error) {
	msg, err := ExecutionPayloadEnvelopeHezeFromConsensus(e.Message)
	if err != nil {
		return nil, err
	}
	return &SignedExecutionPayloadEnvelopeHeze{Message: msg, Signature: hexutil.Encode(e.Signature)}, nil
}

// ToConsensus converts the API struct to a proto Heze envelope.
func (e *ExecutionPayloadEnvelopeHeze) ToConsensus() (*eth.ExecutionPayloadEnvelopeHeze, error) {
	if e == nil {
		return nil, server.NewDecodeError(errNilValue, "ExecutionPayloadEnvelopeHeze")
	}
	base, err := e.ExecutionPayloadEnvelope.ToConsensus()
	if err != nil {
		return nil, err
	}
	claims, err := OmissionClaimsToConsensus(e.OmissionClaims)
	if err != nil {
		return nil, err
	}
	return &eth.ExecutionPayloadEnvelopeHeze{
		Payload:               base.Payload,
		ExecutionRequests:     base.ExecutionRequests,
		BuilderIndex:          base.BuilderIndex,
		BeaconBlockRoot:       base.BeaconBlockRoot,
		ParentBeaconBlockRoot: base.ParentBeaconBlockRoot,
		OmissionClaims:        claims,
	}, nil
}

// ToConsensus converts the API struct to a signed proto Heze envelope.
func (e *SignedExecutionPayloadEnvelopeHeze) ToConsensus() (*eth.SignedExecutionPayloadEnvelopeHeze, error) {
	if e == nil {
		return nil, server.NewDecodeError(errNilValue, "SignedExecutionPayloadEnvelopeHeze")
	}
	msg, err := e.Message.ToConsensus()
	if err != nil {
		return nil, server.NewDecodeError(err, "Message")
	}
	sig, err := bytesutil.DecodeHexWithLength(e.Signature, fieldparams.BLSSignatureLength)
	if err != nil {
		return nil, server.NewDecodeError(err, "Signature")
	}
	return &eth.SignedExecutionPayloadEnvelopeHeze{Message: msg, Signature: sig}, nil
}
