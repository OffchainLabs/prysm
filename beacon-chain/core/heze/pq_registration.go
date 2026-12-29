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
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

const consolidationMarkerLength = fieldparams.ValidatorPQDataLength - fieldparams.BLSPubkeyLength

type (
	pqPubkey      [fieldparams.PQPubkeyLength]byte
	builderPQData [fieldparams.BuilderPQDataLength]byte
)

type validatorPQEntry struct {
	position     uint64
	registration *ethpb.ValidatorPQRegistration
}

type validatorPQRegistry struct {
	count   uint64
	entries map[primitives.ValidatorIndex]validatorPQEntry
	owners  map[pqPubkey]primitives.ValidatorIndex
}

// ProcessValidatorPQRegistrationRequests applies the requests in order, ignoring the invalid
// ones. The registry is read once for the whole batch.
//
// Spec: https://github.com/ethereum/consensus-specs/blob/v1.7.2/specs/heze/beacon-chain.md#new-process_validator_pq_registration_request
func ProcessValidatorPQRegistrationRequests(st state.BeaconState, reqs []*enginev1.ValidatorPQRegistrationRequest) error {
	registrations := make([]*ethpb.ValidatorPQRegistration, 0, len(reqs))
	for _, req := range reqs {
		registration, err := validatorPQRegistrationFromRequest(st, req)
		if err != nil {
			return err
		}
		if registration != nil {
			registrations = append(registrations, registration)
		}
	}
	if len(registrations) == 0 {
		return nil
	}

	registry, err := loadValidatorPQRegistry(st, registrations)
	if err != nil {
		return err
	}
	for _, registration := range registrations {
		if err := registry.apply(st, registration); err != nil {
			return err
		}
	}
	return nil
}

func validatorPQRegistrationFromRequest(st state.ReadOnlyBeaconState, req *enginev1.ValidatorPQRegistrationRequest) (*ethpb.ValidatorPQRegistration, error) {
	if req == nil {
		return nil, errors.New("nil validator pq registration request")
	}
	if len(req.PqData) != fieldparams.ValidatorPQDataLength {
		return nil, fmt.Errorf("invalid validator pq data length %d", len(req.PqData))
	}
	if len(req.SweepThreshold) != fieldparams.SweepThresholdLength {
		return nil, fmt.Errorf("invalid sweep threshold length %d", len(req.SweepThreshold))
	}
	if len(req.ValidatorPubkey) != fieldparams.BLSPubkeyLength {
		return nil, fmt.Errorf("invalid validator pubkey length %d", len(req.ValidatorPubkey))
	}
	if len(req.SourceAddress) != fieldparams.FeeRecipientLength {
		return nil, fmt.Errorf("invalid source address length %d", len(req.SourceAddress))
	}

	idx, ok := st.ValidatorIndexByPubkey(bytesutil.ToBytes48(req.ValidatorPubkey))
	if !ok {
		return nil, nil
	}
	val, err := st.ValidatorAtIndexReadOnly(idx)
	if err != nil {
		return nil, fmt.Errorf("validator at index %d: %w", idx, err)
	}
	if val.ExitEpoch() != params.BeaconConfig().FarFutureEpoch {
		return nil, nil
	}
	if !val.HasExecutionWithdrawalCredentials() {
		return nil, nil
	}
	if !bytes.Equal(val.GetWithdrawalCredentials()[12:], req.SourceAddress) {
		return nil, nil
	}

	registration := &ethpb.ValidatorPQRegistration{
		ValidatorIndex: idx,
		TargetIndex:    idx,
		SweepThreshold: bytesutil.SafeCopyBytes(req.SweepThreshold),
		Slot:           st.Slot(),
	}
	if !bytesutil.ZeroRoot(req.PqData[:consolidationMarkerLength]) {
		registration.PqData = bytesutil.SafeCopyBytes(req.PqData)
		return registration, nil
	}

	targetIdx, ok := st.ValidatorIndexByPubkey(bytesutil.ToBytes48(req.PqData[consolidationMarkerLength:]))
	if !ok || targetIdx == idx {
		return nil, nil
	}
	if bytesutil.FromBytes2(req.SweepThreshold) != 0 {
		return nil, nil
	}
	target, err := st.ValidatorAtIndexReadOnly(targetIdx)
	if err != nil {
		return nil, fmt.Errorf("validator at index %d: %w", targetIdx, err)
	}
	if !helpers.IsActiveValidatorUsingTrie(target, time.CurrentEpoch(st)) {
		return nil, nil
	}
	if target.ExitEpoch() != params.BeaconConfig().FarFutureEpoch {
		return nil, nil
	}
	registration.PqData = make([]byte, fieldparams.ValidatorPQDataLength)
	registration.TargetIndex = targetIdx
	return registration, nil
}

func loadValidatorPQRegistry(st state.ReadOnlyBeaconState, registrations []*ethpb.ValidatorPQRegistration) (*validatorPQRegistry, error) {
	current, err := st.ValidatorPQRegistrations()
	if err != nil {
		return nil, fmt.Errorf("validator pq registrations: %w", err)
	}
	validators := make(map[primitives.ValidatorIndex]struct{}, 2*len(registrations))
	pubkeys := make(map[pqPubkey]struct{}, len(registrations))
	for _, r := range registrations {
		validators[r.ValidatorIndex] = struct{}{}
		if r.TargetIndex == r.ValidatorIndex {
			pubkeys[pqPubkey(r.PqData)] = struct{}{}
		} else {
			validators[r.TargetIndex] = struct{}{}
		}
	}

	registry := &validatorPQRegistry{
		count:   uint64(len(current)),
		entries: make(map[primitives.ValidatorIndex]validatorPQEntry, len(validators)),
		owners:  make(map[pqPubkey]primitives.ValidatorIndex, len(pubkeys)),
	}
	for position, r := range current {
		if _, ok := validators[r.ValidatorIndex]; ok {
			registry.entries[r.ValidatorIndex] = validatorPQEntry{position: uint64(position), registration: r}
		}
		if r.TargetIndex != r.ValidatorIndex {
			continue
		}
		if _, ok := pubkeys[pqPubkey(r.PqData)]; ok {
			registry.owners[pqPubkey(r.PqData)] = r.ValidatorIndex
		}
	}
	return registry, nil
}

func (r *validatorPQRegistry) apply(st state.BeaconState, registration *ethpb.ValidatorPQRegistration) error {
	idx := registration.ValidatorIndex
	registersPubkey := registration.TargetIndex == idx
	if registersPubkey {
		if owner, ok := r.owners[pqPubkey(registration.PqData)]; ok && owner != idx {
			return nil
		}
	} else if target, ok := r.entries[registration.TargetIndex]; !ok || target.registration.TargetIndex != registration.TargetIndex {
		return nil
	}

	entry, ok := r.entries[idx]
	if ok {
		if entry.registration.TargetIndex == idx {
			delete(r.owners, pqPubkey(entry.registration.PqData))
		}
		if err := st.UpdateValidatorPQRegistrationAtIndex(entry.position, registration); err != nil {
			return fmt.Errorf("update validator pq registration: %w", err)
		}
	} else {
		entry.position = r.count
		r.count++
		if err := st.AppendValidatorPQRegistration(registration); err != nil {
			return fmt.Errorf("append validator pq registration: %w", err)
		}
	}
	entry.registration = registration
	r.entries[idx] = entry
	if registersPubkey {
		r.owners[pqPubkey(registration.PqData)] = idx
	}
	return nil
}

// ProcessBuilderPQRegistrationRequests applies the requests in order, ignoring the invalid
// ones. The registry is read once for the whole batch.
//
// Spec: https://github.com/ethereum/consensus-specs/blob/v1.7.2/specs/heze/beacon-chain.md#new-process_builder_pq_registration_request
func ProcessBuilderPQRegistrationRequests(st state.BeaconState, reqs []*enginev1.BuilderPQRegistrationRequest) error {
	registrations := make([]*ethpb.BuilderPQRegistration, 0, len(reqs))
	for _, req := range reqs {
		registration, err := builderPQRegistrationFromRequest(st, req)
		if err != nil {
			return err
		}
		if registration != nil {
			registrations = append(registrations, registration)
		}
	}
	if len(registrations) == 0 {
		return nil
	}

	current, err := st.BuilderPQRegistrations()
	if err != nil {
		return fmt.Errorf("builder pq registrations: %w", err)
	}
	positions := make(map[[fieldparams.BLSPubkeyLength]byte]int, len(registrations))
	registered := make(map[builderPQData]bool, len(registrations))
	for _, r := range registrations {
		positions[[fieldparams.BLSPubkeyLength]byte(r.BuilderPubkey)] = -1
		registered[builderPQData(r.PqData)] = false
	}
	for position, r := range current {
		if _, ok := positions[[fieldparams.BLSPubkeyLength]byte(r.BuilderPubkey)]; ok {
			positions[[fieldparams.BLSPubkeyLength]byte(r.BuilderPubkey)] = position
		}
		if _, ok := registered[builderPQData(r.PqData)]; ok {
			registered[builderPQData(r.PqData)] = true
		}
	}

	changed := false
	for _, r := range registrations {
		if registered[builderPQData(r.PqData)] {
			continue
		}
		pubkey := [fieldparams.BLSPubkeyLength]byte(r.BuilderPubkey)
		if position := positions[pubkey]; position >= 0 {
			registered[builderPQData(current[position].PqData)] = false
			current[position] = r
		} else {
			positions[pubkey] = len(current)
			current = append(current, r)
		}
		registered[builderPQData(r.PqData)] = true
		changed = true
	}
	if !changed {
		return nil
	}
	if err := st.SetBuilderPQRegistrations(current); err != nil {
		return fmt.Errorf("set builder pq registrations: %w", err)
	}
	return nil
}

func builderPQRegistrationFromRequest(st state.ReadOnlyBeaconState, req *enginev1.BuilderPQRegistrationRequest) (*ethpb.BuilderPQRegistration, error) {
	if req == nil {
		return nil, errors.New("nil builder pq registration request")
	}
	if len(req.PqData) != fieldparams.BuilderPQDataLength {
		return nil, fmt.Errorf("invalid builder pq data length %d", len(req.PqData))
	}
	if len(req.BuilderPubkey) != fieldparams.BLSPubkeyLength {
		return nil, fmt.Errorf("invalid builder pubkey length %d", len(req.BuilderPubkey))
	}
	if len(req.SourceAddress) != fieldparams.FeeRecipientLength {
		return nil, fmt.Errorf("invalid source address length %d", len(req.SourceAddress))
	}

	idx, ok := st.BuilderIndexByPubkey(bytesutil.ToBytes48(req.BuilderPubkey))
	if !ok {
		return nil, nil
	}
	builder, err := st.Builder(idx)
	if err != nil {
		return nil, fmt.Errorf("builder at index %d: %w", idx, err)
	}
	if builder == nil {
		return nil, fmt.Errorf("builder at index %d is nil", idx)
	}
	if builder.WithdrawableEpoch != params.BeaconConfig().FarFutureEpoch {
		return nil, nil
	}
	if !bytes.Equal(builder.ExecutionAddress, req.SourceAddress) {
		return nil, nil
	}
	return &ethpb.BuilderPQRegistration{
		BuilderPubkey: bytesutil.SafeCopyBytes(req.BuilderPubkey),
		PqData:        bytesutil.SafeCopyBytes(req.PqData),
		Slot:          st.Slot(),
	}, nil
}
