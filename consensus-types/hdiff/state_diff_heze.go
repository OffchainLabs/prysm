package hdiff

import (
	"encoding/binary"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/pkg/errors"
)

var (
	validatorPQRegistrationSize = (&ethpb.ValidatorPQRegistration{}).SizeSSZ()
	builderPQRegistrationSize   = (&ethpb.BuilderPQRegistration{}).SizeSSZ()
)

func diffHezeFields(diff *stateDiff, target state.ReadOnlyBeaconState) error {
	var err error
	diff.validatorPQRegistrations, err = target.ValidatorPQRegistrations()
	if err != nil {
		return errors.Wrap(err, "failed to get validator pq registrations")
	}
	diff.builderPQRegistrations, err = target.BuilderPQRegistrations()
	return errors.Wrap(err, "failed to get builder pq registrations")
}

func serializedHezeFieldsSize(s *stateDiff) int {
	return 16 + len(s.validatorPQRegistrations)*validatorPQRegistrationSize + len(s.builderPQRegistrations)*builderPQRegistrationSize
}

func serializeHezeFields(ret []byte, s *stateDiff) []byte {
	var err error
	ret = binary.LittleEndian.AppendUint64(ret, uint64(len(s.validatorPQRegistrations)))
	for _, r := range s.validatorPQRegistrations {
		if ret, err = r.MarshalSSZTo(ret); err != nil {
			log.WithError(err).Error("Failed to marshal validator pq registration")
			return nil
		}
	}
	ret = binary.LittleEndian.AppendUint64(ret, uint64(len(s.builderPQRegistrations)))
	for _, r := range s.builderPQRegistrations {
		if ret, err = r.MarshalSSZTo(ret); err != nil {
			log.WithError(err).Error("Failed to marshal builder pq registration")
			return nil
		}
	}
	return ret
}

func readFixedList[T interface{ UnmarshalSSZ([]byte) error }](data *[]byte, size int, newItem func() T) ([]T, error) {
	if len(*data) < 8 {
		return nil, errors.Wrap(errDataSmall, "list length")
	}
	count := binary.LittleEndian.Uint64((*data)[:8])
	*data = (*data)[8:]
	if count > uint64(len(*data)/size) {
		return nil, errors.Wrap(errDataSmall, "list data")
	}
	items := make([]T, count)
	for i := range items {
		items[i] = newItem()
		if err := items[i].UnmarshalSSZ((*data)[:size]); err != nil {
			return nil, err
		}
		*data = (*data)[size:]
	}
	return items, nil
}

func (ret *stateDiff) readHezeFields(data *[]byte) error {
	var err error
	ret.validatorPQRegistrations, err = readFixedList(data, validatorPQRegistrationSize, func() *ethpb.ValidatorPQRegistration { return &ethpb.ValidatorPQRegistration{} })
	if err != nil {
		return errors.Wrap(err, "validatorPQRegistrations")
	}
	ret.builderPQRegistrations, err = readFixedList(data, builderPQRegistrationSize, func() *ethpb.BuilderPQRegistration { return &ethpb.BuilderPQRegistration{} })
	return errors.Wrap(err, "builderPQRegistrations")
}

func applyHezeFields(source state.BeaconState, diff *stateDiff) error {
	if err := source.SetValidatorPQRegistrations(diff.validatorPQRegistrations); err != nil {
		return errors.Wrap(err, "failed to set validator pq registrations")
	}
	return errors.Wrap(source.SetBuilderPQRegistrations(diff.builderPQRegistrations), "failed to set builder pq registrations")
}
