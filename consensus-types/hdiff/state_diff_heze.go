package hdiff

import (
	"bytes"
	"encoding/binary"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/state"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/runtime/version"
	"github.com/pkg/errors"
)

var (
	validatorPQRegistrationSize = (&ethpb.ValidatorPQRegistration{}).SizeSSZ()
	builderPQRegistrationSize   = (&ethpb.BuilderPQRegistration{}).SizeSSZ()
)

type indexedDiff[T any] struct {
	index uint32
	item  T
}

func diffHezeFields(diff *stateDiff, source, target state.ReadOnlyBeaconState) error {
	targetValidators, err := target.ValidatorPQRegistrations()
	if err != nil {
		return errors.Wrap(err, "failed to get target validator pq registrations")
	}
	targetBuilders, err := target.BuilderPQRegistrations()
	if err != nil {
		return errors.Wrap(err, "failed to get target builder pq registrations")
	}
	var sourceValidators []*ethpb.ValidatorPQRegistration
	var sourceBuilders []*ethpb.BuilderPQRegistration
	if source.Version() >= version.Heze {
		if sourceValidators, err = source.ValidatorPQRegistrations(); err != nil {
			return errors.Wrap(err, "failed to get source validator pq registrations")
		}
		if sourceBuilders, err = source.BuilderPQRegistrations(); err != nil {
			return errors.Wrap(err, "failed to get source builder pq registrations")
		}
	}
	if diff.validatorPQRegistrationDiffs, err = diffIndexed(sourceValidators, targetValidators, validatorPQRegistrationsEqual); err != nil {
		return errors.Wrap(err, "validator pq registrations")
	}
	diff.builderPQRegistrationDiffs, err = diffIndexed(sourceBuilders, targetBuilders, builderPQRegistrationsEqual)
	return errors.Wrap(err, "builder pq registrations")
}

func validatorPQRegistrationsEqual(a, b *ethpb.ValidatorPQRegistration) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ValidatorIndex == b.ValidatorIndex && a.TargetIndex == b.TargetIndex && a.Slot == b.Slot &&
		bytes.Equal(a.PqData, b.PqData) && bytes.Equal(a.SweepThreshold, b.SweepThreshold)
}

func builderPQRegistrationsEqual(a, b *ethpb.BuilderPQRegistration) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Slot == b.Slot && bytes.Equal(a.BuilderPubkey, b.BuilderPubkey) && bytes.Equal(a.PqData, b.PqData)
}

func diffIndexed[T comparable](source, target []T, equal func(a, b T) bool) ([]indexedDiff[T], error) {
	if len(target) < len(source) {
		return nil, errors.Errorf("target has %d entries, fewer than the %d of the source", len(target), len(source))
	}
	var diffs []indexedDiff[T]
	for i, t := range target {
		if i < len(source) && (source[i] == t || equal(source[i], t)) {
			continue
		}
		diffs = append(diffs, indexedDiff[T]{index: uint32(i), item: t}) // #nosec G115 -- bounded by the registry length
	}
	return diffs, nil
}

func serializedHezeFieldsSize(s *stateDiff) int {
	return 16 +
		len(s.validatorPQRegistrationDiffs)*(4+validatorPQRegistrationSize) +
		len(s.builderPQRegistrationDiffs)*(4+builderPQRegistrationSize)
}

func serializeHezeFields(ret []byte, s *stateDiff) []byte {
	ret, err := appendIndexed(ret, s.validatorPQRegistrationDiffs)
	if err != nil {
		log.WithError(err).Error("Failed to marshal validator pq registration")
		return nil
	}
	ret, err = appendIndexed(ret, s.builderPQRegistrationDiffs)
	if err != nil {
		log.WithError(err).Error("Failed to marshal builder pq registration")
		return nil
	}
	return ret
}

func appendIndexed[T interface {
	MarshalSSZTo([]byte) ([]byte, error)
}](ret []byte, diffs []indexedDiff[T]) ([]byte, error) {
	var err error
	ret = binary.LittleEndian.AppendUint64(ret, uint64(len(diffs)))
	for _, d := range diffs {
		ret = binary.LittleEndian.AppendUint32(ret, d.index)
		if ret, err = d.item.MarshalSSZTo(ret); err != nil {
			return nil, err
		}
	}
	return ret, nil
}

func readIndexed[T interface{ UnmarshalSSZ([]byte) error }](data *[]byte, size int, newItem func() T) ([]indexedDiff[T], error) {
	if len(*data) < 8 {
		return nil, errors.Wrap(errDataSmall, "count")
	}
	count := binary.LittleEndian.Uint64((*data)[:8])
	*data = (*data)[8:]
	entrySize := 4 + size
	if count > uint64(len(*data)/entrySize) {
		return nil, errors.Wrap(errDataSmall, "entries")
	}
	diffs := make([]indexedDiff[T], count)
	for i := range diffs {
		diffs[i].index = binary.LittleEndian.Uint32((*data)[:4])
		diffs[i].item = newItem()
		if err := diffs[i].item.UnmarshalSSZ((*data)[4:entrySize]); err != nil {
			return nil, err
		}
		*data = (*data)[entrySize:]
	}
	return diffs, nil
}

func (ret *stateDiff) readHezeFields(data *[]byte) error {
	var err error
	ret.validatorPQRegistrationDiffs, err = readIndexed(data, validatorPQRegistrationSize, func() *ethpb.ValidatorPQRegistration { return &ethpb.ValidatorPQRegistration{} })
	if err != nil {
		return errors.Wrap(err, "validatorPQRegistrationDiffs")
	}
	ret.builderPQRegistrationDiffs, err = readIndexed(data, builderPQRegistrationSize, func() *ethpb.BuilderPQRegistration { return &ethpb.BuilderPQRegistration{} })
	return errors.Wrap(err, "builderPQRegistrationDiffs")
}

func applyHezeFields(source state.BeaconState, diff *stateDiff) error {
	if err := applyValidatorPQRegistrationDiffs(source, diff.validatorPQRegistrationDiffs); err != nil {
		return err
	}
	return applyBuilderPQRegistrationDiffs(source, diff.builderPQRegistrationDiffs)
}

func applyValidatorPQRegistrationDiffs(source state.BeaconState, diffs []indexedDiff[*ethpb.ValidatorPQRegistration]) error {
	if len(diffs) == 0 {
		return nil
	}
	validators, err := source.ValidatorPQRegistrations()
	if err != nil {
		return errors.Wrap(err, "failed to get validator pq registrations")
	}
	count := uint64(len(validators))
	for _, d := range diffs {
		switch idx := uint64(d.index); {
		case idx < count:
			err = source.UpdateValidatorPQRegistrationAtIndex(idx, d.item)
		case idx == count:
			err = source.AppendValidatorPQRegistration(d.item)
			count++
		default:
			err = errors.Errorf("diff index %d is beyond the %d entries", idx, count)
		}
		if err != nil {
			return errors.Wrap(err, "validator pq registrations")
		}
	}
	return nil
}

func applyBuilderPQRegistrationDiffs(source state.BeaconState, diffs []indexedDiff[*ethpb.BuilderPQRegistration]) error {
	if len(diffs) == 0 {
		return nil
	}
	builders, err := source.BuilderPQRegistrations()
	if err != nil {
		return errors.Wrap(err, "failed to get builder pq registrations")
	}
	for _, d := range diffs {
		switch idx := int(d.index); {
		case idx < len(builders):
			builders[idx] = d.item
		case idx == len(builders):
			builders = append(builders, d.item)
		default:
			return errors.Errorf("builder pq registrations: diff index %d is beyond the %d entries", idx, len(builders))
		}
	}
	return errors.Wrap(source.SetBuilderPQRegistrations(builders), "failed to set builder pq registrations")
}
