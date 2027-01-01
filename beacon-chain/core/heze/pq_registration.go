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
	builderPubkey [fieldparams.BLSPubkeyLength]byte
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

type builderPQRegistry struct {
	registrations []*ethpb.BuilderPQRegistration
	positions     map[builderPubkey]int
	keysInUse     map[builderPQData]struct{}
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
	if len(req.PqData) != fieldparams.ValidatorPQDataLength || len(req.SweepThreshold) != fieldparams.SweepThresholdLength ||
		len(req.ValidatorPubkey) != fieldparams.BLSPubkeyLength || len(req.SourceAddress) != fieldparams.FeeRecipientLength {
		return nil, nil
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
	count, err := st.NumValidatorPQRegistrations()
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
		count:   count,
		entries: make(map[primitives.ValidatorIndex]validatorPQEntry, len(validators)),
		owners:  make(map[pqPubkey]primitives.ValidatorIndex, len(pubkeys)),
	}
	for position, r := range st.ValidatorPQRegistrationsSeq() {
		if _, ok := validators[r.ValidatorIndex]; ok {
			registry.entries[r.ValidatorIndex] = validatorPQEntry{position: position, registration: r}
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

	registry, err := loadBuilderPQRegistry(st, registrations)
	if err != nil {
		return err
	}
	changed := false
	for _, registration := range registrations {
		changed = registry.apply(registration) || changed
	}
	if !changed {
		return nil
	}
	if err := st.SetBuilderPQRegistrations(registry.registrations); err != nil {
		return fmt.Errorf("set builder pq registrations: %w", err)
	}
	return nil
}

func loadBuilderPQRegistry(st state.ReadOnlyBeaconState, registrations []*ethpb.BuilderPQRegistration) (*builderPQRegistry, error) {
	current, err := st.BuilderPQRegistrations()
	if err != nil {
		return nil, fmt.Errorf("builder pq registrations: %w", err)
	}
	builders := make(map[builderPubkey]struct{}, len(registrations))
	keys := make(map[builderPQData]struct{}, len(registrations))
	for _, r := range registrations {
		builders[builderPubkey(r.BuilderPubkey)] = struct{}{}
		keys[builderPQData(r.PqData)] = struct{}{}
	}

	registry := &builderPQRegistry{
		registrations: current,
		positions:     make(map[builderPubkey]int, len(builders)),
		keysInUse:     make(map[builderPQData]struct{}, len(keys)),
	}
	for position, r := range current {
		if _, ok := builders[builderPubkey(r.BuilderPubkey)]; ok {
			registry.positions[builderPubkey(r.BuilderPubkey)] = position
		}
		if _, ok := keys[builderPQData(r.PqData)]; ok {
			registry.keysInUse[builderPQData(r.PqData)] = struct{}{}
		}
	}
	return registry, nil
}

func (r *builderPQRegistry) apply(registration *ethpb.BuilderPQRegistration) bool {
	key := builderPQData(registration.PqData)
	if _, ok := r.keysInUse[key]; ok {
		return false
	}
	builder := builderPubkey(registration.BuilderPubkey)
	if position, ok := r.positions[builder]; ok {
		delete(r.keysInUse, builderPQData(r.registrations[position].PqData))
		r.registrations[position] = registration
	} else {
		r.positions[builder] = len(r.registrations)
		r.registrations = append(r.registrations, registration)
	}
	r.keysInUse[key] = struct{}{}
	return true
}

func builderPQRegistrationFromRequest(st state.ReadOnlyBeaconState, req *enginev1.BuilderPQRegistrationRequest) (*ethpb.BuilderPQRegistration, error) {
	if req == nil {
		return nil, errors.New("nil builder pq registration request")
	}
	if len(req.PqData) != fieldparams.BuilderPQDataLength || len(req.BuilderPubkey) != fieldparams.BLSPubkeyLength ||
		len(req.SourceAddress) != fieldparams.FeeRecipientLength {
		return nil, nil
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
