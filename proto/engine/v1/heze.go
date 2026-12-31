package enginev1

import (
	"fmt"

	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/pkg/errors"
)

var (
	vpqrSize = (&ValidatorPQRegistrationRequest{}).SizeSSZ()
	bpqrSize = (&BuilderPQRegistrationRequest{}).SizeSSZ()
)

func (ebe *ExecutionBundleHeze) GetDecodedExecutionRequests(limits ExecutionRequestLimits) (*ExecutionRequestsHeze, error) {
	return decodeExecutionRequestListHeze(ebe.ExecutionRequests, limits)
}

func decodeExecutionRequestListHeze(raw [][]byte, limits ExecutionRequestLimits) (*ExecutionRequestsHeze, error) {
	n := len(raw)
	for n > 0 && len(raw[n-1]) > 0 && raw[n-1][0] >= ValidatorPQRegistrationRequestType {
		n--
	}
	g, err := decodeExecutionRequestListGloas(raw[:n], limits)
	if err != nil {
		return nil, err
	}
	requests := g.Heze()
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
		case ValidatorPQRegistrationRequestType:
			if err := checkRequestListSize(data, vpqrSize, limits.ValidatorPQRegistrations); err != nil {
				return nil, errors.Wrap(err, "validator pq registration requests")
			}
			requests.ValidatorPqRegistrations, err = unmarshalItems(data, vpqrSize, func() *ValidatorPQRegistrationRequest { return &ValidatorPQRegistrationRequest{} })
		case BuilderPQRegistrationRequestType:
			if err := checkRequestListSize(data, bpqrSize, limits.BuilderPQRegistrations); err != nil {
				return nil, errors.Wrap(err, "builder pq registration requests")
			}
			requests.BuilderPqRegistrations, err = unmarshalItems(data, bpqrSize, func() *BuilderPQRegistrationRequest { return &BuilderPQRegistrationRequest{} })
		default:
			return nil, errors.Errorf("unsupported request type %d", requestType)
		}
		if err != nil {
			return nil, err
		}
	}
	return requests, nil
}

func checkRequestListSize(data []byte, itemSize int, limit uint64) error {
	if len(data) < itemSize {
		return fmt.Errorf("invalid SSZ size, got %d expected at least %d", len(data), itemSize)
	}
	if uint64(len(data)) > uint64(itemSize)*limit {
		return fmt.Errorf("invalid SSZ size, got %d max %d", len(data), uint64(itemSize)*limit)
	}
	return nil
}

func EncodeExecutionRequestsHeze(requests *ExecutionRequestsHeze) ([]hexutil.Bytes, error) {
	if requests == nil {
		return nil, errors.New("invalid execution requests")
	}
	requestsData, err := EncodeExecutionRequestsGloas(requests.Gloas())
	if err != nil {
		return nil, err
	}
	if len(requests.ValidatorPqRegistrations) > 0 {
		b, err := marshalItems(requests.ValidatorPqRegistrations)
		if err != nil {
			return nil, errors.Wrap(err, "failed to marshal validator pq registration requests")
		}
		requestsData = append(requestsData, append([]byte{ValidatorPQRegistrationRequestType}, b...))
	}
	if len(requests.BuilderPqRegistrations) > 0 {
		b, err := marshalItems(requests.BuilderPqRegistrations)
		if err != nil {
			return nil, errors.Wrap(err, "failed to marshal builder pq registration requests")
		}
		requestsData = append(requestsData, append([]byte{BuilderPQRegistrationRequestType}, b...))
	}
	return requestsData, nil
}

func (e *ExecutionRequestsHeze) FlattenRequests() ([]hexutil.Bytes, error) {
	return EncodeExecutionRequestsHeze(e)
}

func (e *ExecutionRequestsHeze) Gloas() *ExecutionRequestsGloas {
	if e == nil {
		return nil
	}
	return &ExecutionRequestsGloas{
		Deposits:        e.Deposits,
		Withdrawals:     e.Withdrawals,
		Consolidations:  e.Consolidations,
		BuilderDeposits: e.BuilderDeposits,
		BuilderExits:    e.BuilderExits,
	}
}

func (e *ExecutionRequestsGloas) Heze() *ExecutionRequestsHeze {
	if e == nil {
		return nil
	}
	return &ExecutionRequestsHeze{
		Deposits:        e.Deposits,
		Withdrawals:     e.Withdrawals,
		Consolidations:  e.Consolidations,
		BuilderDeposits: e.BuilderDeposits,
		BuilderExits:    e.BuilderExits,
	}
}

func (r *ValidatorPQRegistrationRequest) Copy() *ValidatorPQRegistrationRequest {
	if r == nil {
		return nil
	}
	return &ValidatorPQRegistrationRequest{
		SourceAddress:   bytesutil.SafeCopyBytes(r.SourceAddress),
		ValidatorPubkey: bytesutil.SafeCopyBytes(r.ValidatorPubkey),
		PqData:          bytesutil.SafeCopyBytes(r.PqData),
		SweepThreshold:  bytesutil.SafeCopyBytes(r.SweepThreshold),
	}
}

func (r *BuilderPQRegistrationRequest) Copy() *BuilderPQRegistrationRequest {
	if r == nil {
		return nil
	}
	return &BuilderPQRegistrationRequest{
		SourceAddress: bytesutil.SafeCopyBytes(r.SourceAddress),
		BuilderPubkey: bytesutil.SafeCopyBytes(r.BuilderPubkey),
		PqData:        bytesutil.SafeCopyBytes(r.PqData),
	}
}

func (ebe *ExecutionBundleHeze) UnmarshalJSON(enc []byte) error {
	g := &ExecutionBundleGloas{}
	if err := g.UnmarshalJSON(enc); err != nil {
		return err
	}
	*ebe = ExecutionBundleHeze{
		Payload:               g.Payload,
		Value:                 g.Value,
		BlobsBundle:           g.BlobsBundle,
		ShouldOverrideBuilder: g.ShouldOverrideBuilder,
		ExecutionRequests:     g.ExecutionRequests,
	}
	return nil
}
