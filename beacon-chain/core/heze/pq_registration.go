package heze

import (
	"bytes"
	"errors"
	"fmt"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/helpers"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/core/time"
	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/config/params"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

// consolidationMarkerLength is the length of the zero prefix of the PQ data that marks
// a validator PQ registration request as a consolidation. The rest of the PQ data is
// then the BLS public key of the consolidation target.
const consolidationMarkerLength = fieldparams.ValidatorPQDataLength - fieldparams.BLSPubkeyLength

// ProcessValidatorPQRegistrationRequests applies validator PQ registration requests, following
// process_validator_pq_registration_request. Invalid requests are ignored.
//
// Spec: https://github.com/ethereum/consensus-specs/blob/v1.7.2/specs/heze/beacon-chain.md#new-process_validator_pq_registration_request
func ProcessValidatorPQRegistrationRequests(st state.BeaconState, reqs []*enginev1.ValidatorPQRegistrationRequest) error {
	for _, req := range reqs {
		if err := processValidatorPQRegistrationRequest(st, req); err != nil {
			return err
		}
	}
	return nil
}

// processValidatorPQRegistrationRequest applies a single validator PQ registration request.
// The uniqueness of the PQ public key and the self-registration of a consolidation target
// are checked by the state setter.
func processValidatorPQRegistrationRequest(st state.BeaconState, req *enginev1.ValidatorPQRegistrationRequest) error {
	if req == nil {
		return errors.New("nil validator pq registration request")
	}

	if len(req.PqData) != fieldparams.ValidatorPQDataLength {
		return fmt.Errorf("invalid validator pq data length %d", len(req.PqData))
	}

	if len(req.SweepThreshold) != fieldparams.SweepThresholdLength {
		return fmt.Errorf("invalid sweep threshold length %d", len(req.SweepThreshold))
	}

	idx, ok := st.ValidatorIndexByPubkey(bytesutil.ToBytes48(req.ValidatorPubkey))
	if !ok {
		return nil
	}

	val, err := st.ValidatorAtIndexReadOnly(idx)
	if err != nil {
		return fmt.Errorf("validator at index %d: %w", idx, err)
	}

	if val.ExitEpoch() != params.BeaconConfig().FarFutureEpoch {
		return nil
	}

	if !val.HasExecutionWithdrawalCredentials() {
		return nil
	}

	if !bytes.Equal(val.GetWithdrawalCredentials()[12:], req.SourceAddress) {
		return nil
	}

	reg := &ethpb.ValidatorPQRegistration{
		ValidatorIndex: idx,
		PqData:         req.PqData,
		TargetIndex:    idx,
		SweepThreshold: req.SweepThreshold,
		Slot:           st.Slot(),
	}

	if isZero(req.PqData[:consolidationMarkerLength]) {
		targetIdx, ok := st.ValidatorIndexByPubkey(bytesutil.ToBytes48(req.PqData[consolidationMarkerLength:]))
		if !ok {
			return nil
		}

		if targetIdx == idx {
			return nil
		}

		if !isZero(req.SweepThreshold) {
			return nil
		}

		target, err := st.ValidatorAtIndexReadOnly(targetIdx)
		if err != nil {
			return fmt.Errorf("validator at index %d: %w", targetIdx, err)
		}

		if !helpers.IsActiveValidatorUsingTrie(target, time.CurrentEpoch(st)) {
			return nil
		}
		if target.ExitEpoch() != params.BeaconConfig().FarFutureEpoch {
			return nil
		}

		reg.PqData = make([]byte, fieldparams.ValidatorPQDataLength)
		reg.TargetIndex = targetIdx
	}

	if _, err := st.SetValidatorPQRegistration(reg); err != nil {
		return fmt.Errorf("set validator pq registration: %w", err)
	}

	return nil
}

// ProcessBuilderPQRegistrationRequests applies builder PQ registration requests, following
// process_builder_pq_registration_request. Invalid requests are ignored.
//
// Spec: https://github.com/ethereum/consensus-specs/blob/v1.7.2/specs/heze/beacon-chain.md#new-process_builder_pq_registration_request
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
			return fmt.Errorf("builder at index %d: %w", idx, err)
		}

		if builder.WithdrawableEpoch != params.BeaconConfig().FarFutureEpoch {
			continue
		}

		if !bytes.Equal(builder.ExecutionAddress, req.SourceAddress) {
			continue
		}

		if len(req.PqData) != fieldparams.BuilderPQDataLength {
			return fmt.Errorf("invalid builder pq data length %d", len(req.PqData))
		}

		if _, err := st.SetBuilderPQRegistration(pubkey, [fieldparams.BuilderPQDataLength]byte(req.PqData), st.Slot()); err != nil {
			return fmt.Errorf("set builder pq registration: %w", err)
		}
	}

	return nil
}

// isZero reports whether every byte of b is zero.
func isZero(b []byte) bool {
	for _, c := range b {
		if c != 0 {
			return false
		}
	}

	return true
}
