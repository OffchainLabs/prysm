package structs

import (
	"fmt"
	"strconv"

	"github.com/OffchainLabs/prysm/v7/api/server"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/container/slice"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

type ValidatorPQRegistrationRequest struct {
	SourceAddress   string `json:"source_address"`
	ValidatorPubkey string `json:"validator_pubkey"`
	PQData          string `json:"pq_data"`
	SweepThreshold  string `json:"sweep_threshold"`
}

type BuilderPQRegistrationRequest struct {
	SourceAddress string `json:"source_address"`
	BuilderPubkey string `json:"builder_pubkey"`
	PQData        string `json:"pq_data"`
}

type ExecutionRequestsHeze struct {
	ExecutionRequestsGloas
	ValidatorPQRegistrations []*ValidatorPQRegistrationRequest `json:"validator_pq_registrations"`
	BuilderPQRegistrations   []*BuilderPQRegistrationRequest   `json:"builder_pq_registrations"`
}

type ValidatorPQRegistration struct {
	ValidatorIndex string `json:"validator_index"`
	PQData         string `json:"pq_data"`
	TargetIndex    string `json:"target_index"`
	SweepThreshold string `json:"sweep_threshold"`
	Slot           string `json:"slot"`
}

type BuilderPQRegistration struct {
	BuilderPubkey string `json:"builder_pubkey"`
	PQData        string `json:"pq_data"`
	Slot          string `json:"slot"`
}

func ExecutionRequestsHezeFromConsensus(er *enginev1.ExecutionRequestsHeze) *ExecutionRequestsHeze {
	vr := make([]*ValidatorPQRegistrationRequest, len(er.ValidatorPqRegistrations))
	for i, r := range er.ValidatorPqRegistrations {
		vr[i] = &ValidatorPQRegistrationRequest{
			SourceAddress:   hexutil.Encode(r.SourceAddress),
			ValidatorPubkey: hexutil.Encode(r.ValidatorPubkey),
			PQData:          hexutil.Encode(r.PqData),
			SweepThreshold:  strconv.FormatUint(uint64(bytesutil.FromBytes2(r.SweepThreshold)), 10),
		}
	}
	br := make([]*BuilderPQRegistrationRequest, len(er.BuilderPqRegistrations))
	for i, r := range er.BuilderPqRegistrations {
		br[i] = &BuilderPQRegistrationRequest{
			SourceAddress: hexutil.Encode(r.SourceAddress),
			BuilderPubkey: hexutil.Encode(r.BuilderPubkey),
			PQData:        hexutil.Encode(r.PqData),
		}
	}
	return &ExecutionRequestsHeze{
		ExecutionRequestsGloas:   *ExecutionRequestsGloasFromConsensus(er.Gloas()),
		ValidatorPQRegistrations: vr,
		BuilderPQRegistrations:   br,
	}
}

func (e *ExecutionRequestsHeze) ToConsensus() (*enginev1.ExecutionRequestsHeze, error) {
	if e == nil {
		return nil, server.NewDecodeError(errNilValue, "ExecutionRequestsHeze")
	}
	g, err := e.ExecutionRequestsGloas.ToConsensus()
	if err != nil {
		return nil, err
	}
	if err = slice.VerifyMaxLength(e.ValidatorPQRegistrations, params.BeaconConfig().MaxValidatorPQRegistrationRequestsPerPayload); err != nil {
		return nil, err
	}
	if err = slice.VerifyMaxLength(e.BuilderPQRegistrations, params.BeaconConfig().MaxBuilderPQRegistrationRequestsPerPayload); err != nil {
		return nil, err
	}
	vr := make([]*enginev1.ValidatorPQRegistrationRequest, len(e.ValidatorPQRegistrations))
	for i, r := range e.ValidatorPQRegistrations {
		if r == nil {
			return nil, server.NewDecodeError(errNilValue, fmt.Sprintf("ExecutionRequests.ValidatorPQRegistrations[%d]", i))
		}
		vr[i] = &enginev1.ValidatorPQRegistrationRequest{}
		if vr[i].SourceAddress, err = bytesutil.DecodeHexWithLength(r.SourceAddress, common.AddressLength); err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("ExecutionRequests.ValidatorPQRegistrations[%d].SourceAddress", i))
		}
		if vr[i].ValidatorPubkey, err = bytesutil.DecodeHexWithLength(r.ValidatorPubkey, fieldparams.BLSPubkeyLength); err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("ExecutionRequests.ValidatorPQRegistrations[%d].ValidatorPubkey", i))
		}
		if vr[i].PqData, err = bytesutil.DecodeHexWithLength(r.PQData, fieldparams.ValidatorPQDataLength); err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("ExecutionRequests.ValidatorPQRegistrations[%d].PQData", i))
		}
		threshold, err := strconv.ParseUint(r.SweepThreshold, 10, 16)
		if err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("ExecutionRequests.ValidatorPQRegistrations[%d].SweepThreshold", i))
		}
		vr[i].SweepThreshold = bytesutil.Bytes2(threshold)
	}
	br := make([]*enginev1.BuilderPQRegistrationRequest, len(e.BuilderPQRegistrations))
	for i, r := range e.BuilderPQRegistrations {
		if r == nil {
			return nil, server.NewDecodeError(errNilValue, fmt.Sprintf("ExecutionRequests.BuilderPQRegistrations[%d]", i))
		}
		br[i] = &enginev1.BuilderPQRegistrationRequest{}
		if br[i].SourceAddress, err = bytesutil.DecodeHexWithLength(r.SourceAddress, common.AddressLength); err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("ExecutionRequests.BuilderPQRegistrations[%d].SourceAddress", i))
		}
		if br[i].BuilderPubkey, err = bytesutil.DecodeHexWithLength(r.BuilderPubkey, fieldparams.BLSPubkeyLength); err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("ExecutionRequests.BuilderPQRegistrations[%d].BuilderPubkey", i))
		}
		if br[i].PqData, err = bytesutil.DecodeHexWithLength(r.PQData, fieldparams.BuilderPQDataLength); err != nil {
			return nil, server.NewDecodeError(err, fmt.Sprintf("ExecutionRequests.BuilderPQRegistrations[%d].PQData", i))
		}
	}
	h := g.Heze()
	h.ValidatorPqRegistrations = vr
	h.BuilderPqRegistrations = br
	return h, nil
}

func ValidatorPQRegistrationsFromConsensus(regs []*eth.ValidatorPQRegistration) []*ValidatorPQRegistration {
	out := make([]*ValidatorPQRegistration, len(regs))
	for i, r := range regs {
		out[i] = &ValidatorPQRegistration{
			ValidatorIndex: strconv.FormatUint(uint64(r.ValidatorIndex), 10),
			PQData:         hexutil.Encode(r.PqData),
			TargetIndex:    strconv.FormatUint(uint64(r.TargetIndex), 10),
			SweepThreshold: strconv.FormatUint(uint64(bytesutil.FromBytes2(r.SweepThreshold)), 10),
			Slot:           strconv.FormatUint(uint64(r.Slot), 10),
		}
	}
	return out
}

func BuilderPQRegistrationsFromConsensus(regs []*eth.BuilderPQRegistration) []*BuilderPQRegistration {
	out := make([]*BuilderPQRegistration, len(regs))
	for i, r := range regs {
		out[i] = &BuilderPQRegistration{BuilderPubkey: hexutil.Encode(r.BuilderPubkey), PQData: hexutil.Encode(r.PqData), Slot: strconv.FormatUint(uint64(r.Slot), 10)}
	}
	return out
}
