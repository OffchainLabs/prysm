package enginev1

import (
	"fmt"

	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/pkg/errors"
)

const (
	ValidatorDepositRequestType = 7
	BuilderDepositRequestPQType = 8

	maxPQRegistrationRequestsPerPayload   = 1024
	maxValidatorDepositRequestsPerPayload = 64
	validatorPQRegistrationRequestSize    = 150
	builderPQRegistrationRequestSize      = 108
	validatorDepositRequestSize           = 116
	builderDepositRequestPQSize           = 68
)

func (e *ExecutionRequestsPQ) IsEmpty() bool {
	return len(e.Deposits)+len(e.Withdrawals)+len(e.Consolidations)+len(e.LegacyBuilderDeposits)+len(e.BuilderExits)+
		len(e.ValidatorPqRegistrations)+len(e.BuilderPqRegistrations)+len(e.ValidatorDeposits)+len(e.BuilderDeposits) == 0
}

func (e *ExecutionRequestsPQ) FlattenRequests() ([]hexutil.Bytes, error) {
	return EncodeExecutionRequestsPQ(e)
}

// The request types an execution client on Gloas also knows.
func (e *ExecutionRequestsPQ) Gloas() *ExecutionRequestsGloas {
	return &ExecutionRequestsGloas{
		Deposits:        e.Deposits,
		Withdrawals:     e.Withdrawals,
		Consolidations:  e.Consolidations,
		BuilderDeposits: e.LegacyBuilderDeposits,
		BuilderExits:    e.BuilderExits,
	}
}

func (e *ExecutionRequestsPQ) Heze() *ExecutionRequestsHeze {
	return &ExecutionRequestsHeze{
		Deposits:                 e.Deposits,
		Withdrawals:              e.Withdrawals,
		Consolidations:           e.Consolidations,
		BuilderDeposits:          e.LegacyBuilderDeposits,
		BuilderExits:             e.BuilderExits,
		ValidatorPqRegistrations: e.ValidatorPqRegistrations,
		BuilderPqRegistrations:   e.BuilderPqRegistrations,
	}
}

func ExecutionRequestsPQFromHeze(e *ExecutionRequestsHeze) *ExecutionRequestsPQ {
	return &ExecutionRequestsPQ{
		Deposits:                 e.GetDeposits(),
		Withdrawals:              e.GetWithdrawals(),
		Consolidations:           e.GetConsolidations(),
		LegacyBuilderDeposits:    e.GetBuilderDeposits(),
		BuilderExits:             e.GetBuilderExits(),
		ValidatorPqRegistrations: e.GetValidatorPqRegistrations(),
		BuilderPqRegistrations:   e.GetBuilderPqRegistrations(),
	}
}

// Spec: get_execution_requests_list
func EncodeExecutionRequestsPQ(requests *ExecutionRequestsPQ) ([]hexutil.Bytes, error) {
	if requests == nil {
		return nil, errors.New("invalid execution requests")
	}
	out, err := EncodeExecutionRequestsGloas(requests.Gloas())
	if err != nil {
		return nil, err
	}
	out, err = appendRequests(out, ValidatorPQRegistrationRequestType, requests.ValidatorPqRegistrations)
	if err != nil {
		return nil, err
	}
	out, err = appendRequests(out, BuilderPQRegistrationRequestType, requests.BuilderPqRegistrations)
	if err != nil {
		return nil, err
	}
	out, err = appendRequests(out, ValidatorDepositRequestType, requests.ValidatorDeposits)
	if err != nil {
		return nil, err
	}
	return appendRequests(out, BuilderDepositRequestPQType, requests.BuilderDeposits)
}

func appendRequests[T sszMarshaler](out []hexutil.Bytes, requestType byte, items []T) ([]hexutil.Bytes, error) {
	if len(items) == 0 {
		return out, nil
	}
	enc, err := marshalItems(items)
	if err != nil {
		return nil, errors.Wrapf(err, "failed to marshal requests of type %d", requestType)
	}
	return append(out, append([]byte{requestType}, enc...)), nil
}

// Spec: get_execution_requests
func DecodeExecutionRequestsPQ(raw [][]byte, limits ExecutionRequestLimits) (*ExecutionRequestsPQ, error) {
	split := len(raw)
	for i, r := range raw {
		if len(r) > 0 && r[0] >= ValidatorPQRegistrationRequestType {
			split = i
			break
		}
	}
	g, err := decodeExecutionRequestListGloas(raw[:split], limits)
	if err != nil {
		return nil, err
	}
	requests := &ExecutionRequestsPQ{
		Deposits:              g.Deposits,
		Withdrawals:           g.Withdrawals,
		Consolidations:        g.Consolidations,
		LegacyBuilderDeposits: g.BuilderDeposits,
		BuilderExits:          g.BuilderExits,
	}
	var prev uint8
	for _, r := range raw[split:] {
		requestType, data, err := decodeExecutionRequest(r)
		if err != nil {
			return nil, err
		}
		if requestType <= prev {
			return nil, errors.New("invalid execution request type order or duplicate requests, requests should be in sorted order and unique")
		}
		prev = requestType
		switch requestType {
		case ValidatorPQRegistrationRequestType:
			requests.ValidatorPqRegistrations, err = unmarshalRequests(data, validatorPQRegistrationRequestSize, maxPQRegistrationRequestsPerPayload, func() *ValidatorPQRegistrationRequest { return &ValidatorPQRegistrationRequest{} })
		case BuilderPQRegistrationRequestType:
			requests.BuilderPqRegistrations, err = unmarshalRequests(data, builderPQRegistrationRequestSize, maxPQRegistrationRequestsPerPayload, func() *BuilderPQRegistrationRequest { return &BuilderPQRegistrationRequest{} })
		case ValidatorDepositRequestType:
			requests.ValidatorDeposits, err = unmarshalRequests(data, validatorDepositRequestSize, maxValidatorDepositRequestsPerPayload, func() *ValidatorDepositRequest { return &ValidatorDepositRequest{} })
		case BuilderDepositRequestPQType:
			requests.BuilderDeposits, err = unmarshalRequests(data, builderDepositRequestPQSize, limits.BuilderDeposits, func() *BuilderDepositRequestPQ { return &BuilderDepositRequestPQ{} })
		default:
			return nil, fmt.Errorf("unsupported execution request type %d", requestType)
		}
		if err != nil {
			return nil, err
		}
	}
	return requests, nil
}

func unmarshalRequests[T sszUnmarshaler](data []byte, itemSize int, limit uint64, newItem func() T) ([]T, error) {
	if len(data) < itemSize {
		return nil, fmt.Errorf("invalid requests SSZ size, got %d expected at least %d", len(data), itemSize)
	}
	if uint64(len(data)) > uint64(itemSize)*limit {
		return nil, fmt.Errorf("invalid requests SSZ size, got %d max %d", len(data), uint64(itemSize)*limit)
	}
	return unmarshalItems(data, itemSize, newItem)
}

func (ebe *ExecutionBundleGloas) GetDecodedExecutionRequestsPQ(limits ExecutionRequestLimits) (*ExecutionRequestsPQ, error) {
	return DecodeExecutionRequestsPQ(ebe.ExecutionRequests, limits)
}
