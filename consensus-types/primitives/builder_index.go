package primitives

import (
	"fmt"

	"github.com/OffchainLabs/methodical-ssz/ssz"
)

var _ ssz.HashRoot = (BuilderIndex)(0)
var _ ssz.Marshaler = (*BuilderIndex)(nil)
var _ ssz.Unmarshaler = (*BuilderIndex)(nil)

// BuilderIndex is an index into the builder registry.
type BuilderIndex uint64

// Spec: BUILDER_INDEX_DEPOSIT_REFUND
const BuilderIndexDepositRefund = BuilderIndex(BuilderIndexFlag - 1)

// ToValidatorIndex sets the builder flag on a builder index.
//
// Spec v1.6.1 (pseudocode):
// def convert_builder_index_to_validator_index(builder_index: BuilderIndex) -> ValidatorIndex:
//
//	return ValidatorIndex(builder_index | BUILDER_INDEX_FLAG)
func (b BuilderIndex) ToValidatorIndex() ValidatorIndex {
	return ValidatorIndex(uint64(b) | BuilderIndexFlag)
}

// HashTreeRoot returns the SSZ hash tree root of the index.
func (b BuilderIndex) HashTreeRoot() ([32]byte, error) {
	return ssz.HashWithDefaultHasher(b)
}

// HashTreeRootWith appends the SSZ uint64 representation of the index to the given hasher.
func (b BuilderIndex) HashTreeRootWith(hh *ssz.Hasher) error {
	hh.PutUint64(uint64(b))
	return nil
}

// UnmarshalSSZ decodes the SSZ-encoded uint64 index from buf.
func (b *BuilderIndex) UnmarshalSSZ(buf []byte) error {
	if len(buf) != b.SizeSSZ() {
		return fmt.Errorf("expected buffer of length %d received %d", b.SizeSSZ(), len(buf))
	}
	*b = BuilderIndex(UnmarshalUint64(buf))
	return nil
}

// MarshalSSZTo appends the SSZ-encoded index to dst and returns the extended buffer.
func (b *BuilderIndex) MarshalSSZTo(dst []byte) ([]byte, error) {
	marshalled, err := b.MarshalSSZ()
	if err != nil {
		return nil, err
	}
	return append(dst, marshalled...), nil
}

// MarshalSSZ encodes the index as an SSZ uint64.
func (b *BuilderIndex) MarshalSSZ() ([]byte, error) {
	marshalled := MarshalUint64([]byte{}, uint64(*b))
	return marshalled, nil
}

// SizeSSZ returns the size of the SSZ-encoded index in bytes.
func (b *BuilderIndex) SizeSSZ() int {
	return 8
}
