package heze

import (
	"bytes"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/pkg/errors"
)

func ProcessValidatorPQRegistrationRequests(st state.BeaconState, reqs []*enginev1.ValidatorPQRegistrationRequest) error {
	for _, req := range reqs {
		if req == nil {
			return errors.New("nil validator pq registration request")
		}
		idx, ok := st.ValidatorIndexByPubkey(bytesutil.ToBytes48(req.ValidatorPubkey))
		if !ok {
			continue
		}
		val, err := st.ValidatorAtIndexReadOnly(idx)
		if err != nil {
			return err
		}
		if val.ExitEpoch() != params.BeaconConfig().FarFutureEpoch {
			continue
		}
		if !val.HasCompoundingWithdrawalCredentials() {
			continue
		}
		if !bytes.Equal(val.GetWithdrawalCredentials()[12:], req.SourceAddress) {
			continue
		}
		if len(req.PqData) != 64 {
			return errors.Errorf("invalid validator pq data length %d", len(req.PqData))
		}
		if _, err := st.SetValidatorPQRegistration(idx, [64]byte(req.PqData)); err != nil {
			return err
		}
	}
	return nil
}

func ProcessBuilderPQRegistrationRequests(st state.BeaconState, reqs []*enginev1.BuilderPQRegistrationRequest) error {
	for _, req := range reqs {
		if req == nil {
			return errors.New("nil builder pq registration request")
		}
		pubkey := bytesutil.ToBytes48(req.BuilderPubkey)
		idx, ok := st.BuilderIndexByPubkey(pubkey)
		if !ok {
			continue
		}
		builder, err := st.Builder(idx)
		if err != nil {
			return err
		}
		if builder.WithdrawableEpoch != params.BeaconConfig().FarFutureEpoch {
			continue
		}
		if !bytes.Equal(builder.ExecutionAddress, req.SourceAddress) {
			continue
		}
		if len(req.PqData) != fieldparams.RootLength {
			return errors.Errorf("invalid builder pq data length %d", len(req.PqData))
		}
		if _, err := st.SetBuilderPQRegistration(pubkey, [32]byte(req.PqData)); err != nil {
			return err
		}
	}
	return nil
}
