package structs

import (
	"encoding/binary"
	"fmt"
	"strconv"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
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
			SweepThreshold: sweepThresholdToString(r.SweepThreshold),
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

// sweepThresholdToString renders a 2-byte little-endian SSZ Uint16 sweep threshold as a decimal string.
func sweepThresholdToString(b []byte) string {
	if len(b) != fieldparams.SweepThresholdLength {
		return "0"
	}

	return strconv.FormatUint(uint64(binary.LittleEndian.Uint16(b)), 10)
}
