package structs

import (
	"fmt"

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
			ValidatorIndex: fmt.Sprintf("%d", r.ValidatorIndex),
			PQData:         hexutil.Encode(r.PqData),
			TargetIndex:    fmt.Sprintf("%d", r.TargetIndex),
			SweepThreshold: fmt.Sprintf("%d", bytesutil.FromBytes2(r.SweepThreshold)),
			Slot:           fmt.Sprintf("%d", r.Slot),
		}
	}
	return out
}

func BuilderPQRegistrationsFromConsensus(regs []*eth.BuilderPQRegistration) []*BuilderPQRegistration {
	out := make([]*BuilderPQRegistration, len(regs))
	for i, r := range regs {
		out[i] = &BuilderPQRegistration{BuilderPubkey: hexutil.Encode(r.BuilderPubkey), PQData: hexutil.Encode(r.PqData), Slot: fmt.Sprintf("%d", r.Slot)}
	}
	return out
}
