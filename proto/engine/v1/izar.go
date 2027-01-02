package enginev1

import (
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/pkg/errors"
)

const (
	ValidatorDepositRequestType   = 7
	BuilderDepositRequestIzarType = 8
)

var (
	vdrSize     = (&ValidatorDepositRequest{}).SizeSSZ()
	bdrIzarSize = (&BuilderDepositRequestIzar{}).SizeSSZ()
)

func (ebe *ExecutionBundleIzar) GetDecodedExecutionRequests(limits ExecutionRequestLimits) (*ExecutionRequestsIzar, error) {
	return DecodeExecutionRequestsIzar(ebe.ExecutionRequests, limits)
}

func (ebe *ExecutionBundleIzar) UnmarshalJSON(enc []byte) error {
	g := &ExecutionBundleGloas{}
	if err := g.UnmarshalJSON(enc); err != nil {
		return err
	}
	*ebe = ExecutionBundleIzar{
		Payload:               g.Payload,
		Value:                 g.Value,
		BlobsBundle:           g.BlobsBundle,
		ShouldOverrideBuilder: g.ShouldOverrideBuilder,
		ExecutionRequests:     g.ExecutionRequests,
	}
	return nil
}

// Spec: get_execution_requests
func DecodeExecutionRequestsIzar(raw [][]byte, limits ExecutionRequestLimits) (*ExecutionRequestsIzar, error) {
	n := len(raw)
	for n > 0 && len(raw[n-1]) > 0 && raw[n-1][0] >= ValidatorDepositRequestType {
		n--
	}
	hezeLimits := limits
	hezeLimits.BuilderDeposits = limits.LegacyBuilderDeposits
	h, err := decodeExecutionRequestListHeze(raw[:n], hezeLimits)
	if err != nil {
		return nil, err
	}
	requests := ExecutionRequestsIzarFromHeze(h)
	var prevType uint8
	for _, r := range raw[n:] {
		requestType, data, err := decodeExecutionRequest(r)
		if err != nil {
			return nil, err
		}
		if prevType >= requestType {
			return nil, errors.New("invalid execution request type order or duplicate requests, requests should be in sorted order and unique")
		}
		prevType = requestType
		switch requestType {
		case ValidatorDepositRequestType:
			if err := checkRequestListSize(data, vdrSize, limits.ValidatorDeposits); err != nil {
				return nil, errors.Wrap(err, "validator deposit requests")
			}
			requests.ValidatorDeposits, err = unmarshalItems(data, vdrSize, func() *ValidatorDepositRequest { return &ValidatorDepositRequest{} })
		case BuilderDepositRequestIzarType:
			if err := checkRequestListSize(data, bdrIzarSize, limits.BuilderDeposits); err != nil {
				return nil, errors.Wrap(err, "builder deposit requests")
			}
			requests.BuilderDeposits, err = unmarshalItems(data, bdrIzarSize, func() *BuilderDepositRequestIzar { return &BuilderDepositRequestIzar{} })
		default:
			return nil, errors.Errorf("unsupported request type %d", requestType)
		}
		if err != nil {
			return nil, err
		}
	}
	return requests, nil
}

// Spec: get_execution_requests_list
func EncodeExecutionRequestsIzar(requests *ExecutionRequestsIzar) ([]hexutil.Bytes, error) {
	if requests == nil {
		return nil, errors.New("invalid execution requests")
	}
	requestsData, err := EncodeExecutionRequestsHeze(requests.Heze())
	if err != nil {
		return nil, err
	}
	if len(requests.ValidatorDeposits) > 0 {
		b, err := marshalItems(requests.ValidatorDeposits)
		if err != nil {
			return nil, errors.Wrap(err, "failed to marshal validator deposit requests")
		}
		requestsData = append(requestsData, append([]byte{ValidatorDepositRequestType}, b...))
	}
	if len(requests.BuilderDeposits) > 0 {
		b, err := marshalItems(requests.BuilderDeposits)
		if err != nil {
			return nil, errors.Wrap(err, "failed to marshal builder deposit requests")
		}
		requestsData = append(requestsData, append([]byte{BuilderDepositRequestIzarType}, b...))
	}
	return requestsData, nil
}

func (e *ExecutionRequestsIzar) FlattenRequests() ([]hexutil.Bytes, error) {
	return EncodeExecutionRequestsIzar(e)
}

func (e *ExecutionRequestsIzar) Heze() *ExecutionRequestsHeze {
	if e == nil {
		return nil
	}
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

func ExecutionRequestsIzarFromHeze(e *ExecutionRequestsHeze) *ExecutionRequestsIzar {
	if e == nil {
		return nil
	}
	return &ExecutionRequestsIzar{
		Deposits:                 e.Deposits,
		Withdrawals:              e.Withdrawals,
		Consolidations:           e.Consolidations,
		LegacyBuilderDeposits:    e.BuilderDeposits,
		BuilderExits:             e.BuilderExits,
		ValidatorPqRegistrations: e.ValidatorPqRegistrations,
		BuilderPqRegistrations:   e.BuilderPqRegistrations,
	}
}
