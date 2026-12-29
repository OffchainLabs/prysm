package structs

import (
	"strconv"

	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	eth "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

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
