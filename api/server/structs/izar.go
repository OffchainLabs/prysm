package structs

import "encoding/json"

type ValidatorIzar struct {
	Version                    string `json:"version"`
	Pubkey                     string `json:"pubkey"`
	VrfRoot                    string `json:"vrf_root"`
	ExecutionAddress           string `json:"execution_address"`
	MaxEffectiveBalance        string `json:"max_effective_balance"`
	EffectiveBalance           string `json:"effective_balance"`
	Slashed                    bool   `json:"slashed"`
	ActivationEligibilityEpoch string `json:"activation_eligibility_epoch"`
	ActivationEpoch            string `json:"activation_epoch"`
	ExitEpoch                  string `json:"exit_epoch"`
	WithdrawableEpoch          string `json:"withdrawable_epoch"`
}

type ValidatorContainerIzar struct {
	Index     string         `json:"index"`
	Balance   string         `json:"balance"`
	Status    string         `json:"status"`
	Validator *ValidatorIzar `json:"validator"`
}

type GetValidatorsResponseIzar struct {
	ExecutionOptimistic bool                      `json:"execution_optimistic"`
	Finalized           bool                      `json:"finalized"`
	Data                []*ValidatorContainerIzar `json:"data"`
}

type GetValidatorResponseIzar struct {
	ExecutionOptimistic bool                    `json:"execution_optimistic"`
	Finalized           bool                    `json:"finalized"`
	Data                *ValidatorContainerIzar `json:"data"`
}

type AttestationIzar struct {
	AggregationBits string           `json:"aggregation_bits"`
	Data            *AttestationData `json:"data"`
	Signature       []string         `json:"signature"`
	CommitteeBits   string           `json:"committee_bits"`
}

type IndexedAttestationIzar struct {
	AttestingIndices []string         `json:"attesting_indices"`
	Data             *AttestationData `json:"data"`
	Signature        []string         `json:"signature"`
}

type AttesterSlashingIzar struct {
	Attestation1 *IndexedAttestationIzar `json:"attestation_1"`
	Attestation2 *IndexedAttestationIzar `json:"attestation_2"`
}

type ExecutionRequestsIzar struct {
	Deposits                 []*DepositRequest                 `json:"deposits"`
	Withdrawals              []*WithdrawalRequest              `json:"withdrawals"`
	Consolidations           []*ConsolidationRequest           `json:"consolidations"`
	LegacyBuilderDeposits    []*BuilderDepositRequest          `json:"legacy_builder_deposits"`
	BuilderExits             []*BuilderExitRequest             `json:"builder_exits"`
	ValidatorPQRegistrations []*ValidatorPQRegistrationRequest `json:"validator_pq_registrations"`
	BuilderPQRegistrations   []*BuilderPQRegistrationRequest   `json:"builder_pq_registrations"`
	ValidatorDeposits        []*ValidatorDepositRequest        `json:"validator_deposits"`
	BuilderDeposits          []*BuilderDepositRequestIzar      `json:"builder_deposits"`
}

type ValidatorDepositRequest struct {
	Pubkey              string `json:"pubkey"`
	VrfRoot             string `json:"vrf_root"`
	ExecutionAddress    string `json:"execution_address"`
	MaxEffectiveBalance string `json:"max_effective_balance"`
	Amount              string `json:"amount"`
}

type BuilderDepositRequestIzar struct {
	Pubkey           string `json:"pubkey"`
	ExecutionAddress string `json:"execution_address"`
	Amount           string `json:"amount"`
}

type ExecutionPayloadEnvelopeIzar struct {
	Payload               *ExecutionPayloadGloas `json:"payload"`
	ExecutionRequests     *ExecutionRequestsIzar `json:"execution_requests"`
	BuilderIndex          string                 `json:"builder_index"`
	BeaconBlockRoot       string                 `json:"beacon_block_root"`
	ParentBeaconBlockRoot string                 `json:"parent_beacon_block_root"`
}

type SignedExecutionPayloadEnvelopeIzar struct {
	Message   *ExecutionPayloadEnvelopeIzar `json:"message"`
	Signature string                        `json:"signature"`
}

type BeaconBlockBodyIzar struct {
	RandaoReveal              []string                   `json:"randao_reveal"`
	Graffiti                  string                     `json:"graffiti"`
	ProposerSlashings         []*ProposerSlashing        `json:"proposer_slashings"`
	AttesterSlashings         []*AttesterSlashingIzar    `json:"attester_slashings"`
	Attestations              []*AttestationIzar         `json:"attestations"`
	SignedExecutionPayloadBid *SignedExecutionPayloadBid `json:"signed_execution_payload_bid"`
	ParentExecutionRequests   *ExecutionRequestsIzar     `json:"parent_execution_requests"`
}

type BeaconBlockIzar struct {
	Slot          string               `json:"slot"`
	ProposerIndex string               `json:"proposer_index"`
	ParentRoot    string               `json:"parent_root"`
	StateRoot     string               `json:"state_root"`
	Body          *BeaconBlockBodyIzar `json:"body"`
}

type SignedBeaconBlockIzar struct {
	Message   *BeaconBlockIzar `json:"message"`
	Signature string           `json:"signature"`
}

type BlockContentsIzar struct {
	Block                    *BeaconBlockIzar              `json:"block"`
	ExecutionPayloadEnvelope *ExecutionPayloadEnvelopeIzar `json:"execution_payload_envelope"`
	KzgProofs                []string                      `json:"kzg_proofs"`
	Blobs                    []string                      `json:"blobs"`
}

type SignedExecutionPayloadEnvelopeContentsIzar struct {
	SignedExecutionPayloadEnvelope *SignedExecutionPayloadEnvelopeIzar `json:"signed_execution_payload_envelope"`
	KzgProofs                      []string                            `json:"kzg_proofs"`
	Blobs                          []string                            `json:"blobs"`
}

func (s *SignedBeaconBlockIzar) MessageRawJson() ([]byte, error) {
	return json.Marshal(s.Message)
}

func (s *SignedBeaconBlockIzar) SigString() string {
	return s.Signature
}
