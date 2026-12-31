package stateutil

import (
	"bytes"
	"encoding/binary"
	"fmt"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
	"github.com/OffchainLabs/prysm/v7/encoding/ssz"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

// CompactValidator is a fixed-size, pointer-free representation of a validator.
// It stores the same data as *ethpb.Validator but in a flat 128-byte struct
// with zero heap pointers.
// (The used size is 121 bytes, but the struct is padded to 128 bytes for alignment.)
type CompactValidator struct {
	PublicKey                  [fieldparams.BLSPubkeyLength]byte // 48 bytes
	WithdrawalCredentials      [32]byte                          // 32 bytes
	EffectiveBalance           uint64                            // 8 bytes
	ActivationEligibilityEpoch primitives.Epoch                  // 8 bytes
	ActivationEpoch            primitives.Epoch                  // 8 bytes
	ExitEpoch                  primitives.Epoch                  // 8 bytes
	WithdrawableEpoch          primitives.Epoch                  // 8 bytes
	VrfRoot                    [fieldparams.VRFNodeLength]byte
	MaxEffectiveBalance        uint64
	Slashed                    bool // 1 byte
	PQ                         bool
	Version                    uint8
}

// CompactValidatorsFromProto converts a slice of protobuf Validators to CompactValidators.
func CompactValidatorsFromProto(validators []*ethpb.Validator) []CompactValidator {
	compactValidators := make([]CompactValidator, len(validators))
	for i, validator := range validators {
		if validator != nil {
			compactValidators[i] = CompactValidatorFromProto(validator)
		}
	}

	return compactValidators
}

// CompactValidatorsToProto converts a slice of CompactValidators to protobuf Validators.
func CompactValidatorsToProto(compactValidators []CompactValidator) []*ethpb.Validator {
	validators := make([]*ethpb.Validator, len(compactValidators))
	for i := range compactValidators {
		validators[i] = compactValidators[i].ToProto()
	}

	return validators
}

// CompactValidatorFromProto converts a protobuf Validator to a CompactValidator.
func CompactValidatorFromProto(v *ethpb.Validator) CompactValidator {
	var publicKey [fieldparams.BLSPubkeyLength]byte
	copy(publicKey[:], v.PublicKey)

	var withdrawalCredentials [32]byte
	copy(withdrawalCredentials[:], v.WithdrawalCredentials)

	return CompactValidator{
		PublicKey:                  publicKey,
		WithdrawalCredentials:      withdrawalCredentials,
		EffectiveBalance:           v.EffectiveBalance,
		ActivationEligibilityEpoch: v.ActivationEligibilityEpoch,
		ActivationEpoch:            v.ActivationEpoch,
		ExitEpoch:                  v.ExitEpoch,
		WithdrawableEpoch:          v.WithdrawableEpoch,
		Slashed:                    v.Slashed,
	}
}

// ToProto converts a CompactValidator back to a protobuf Validator.
func (cv *CompactValidator) ToProto() *ethpb.Validator {
	publicKey := make([]byte, fieldparams.BLSPubkeyLength)
	copy(publicKey, cv.PublicKey[:])

	withdrawalCredentials := make([]byte, 32)
	copy(withdrawalCredentials, cv.WithdrawalCredentials[:])

	return &ethpb.Validator{
		PublicKey:                  publicKey,
		WithdrawalCredentials:      withdrawalCredentials,
		EffectiveBalance:           cv.EffectiveBalance,
		ActivationEligibilityEpoch: cv.ActivationEligibilityEpoch,
		ActivationEpoch:            cv.ActivationEpoch,
		ExitEpoch:                  cv.ExitEpoch,
		WithdrawableEpoch:          cv.WithdrawableEpoch,
		Slashed:                    cv.Slashed,
	}
}

// Root computes the hash tree root of a CompactValidator.
func (cv *CompactValidator) Root() ([32]byte, error) {
	fieldRoots, err := cv.fieldRoots()
	if err != nil {
		return [32]byte{}, fmt.Errorf("fieldRoots: %w", err)
	}

	if cv.PQ {
		return ssz.ContainerRootProgressive(fieldRoots, validatorPQActiveFields)
	}

	return ssz.BitwiseMerkleize(fieldRoots, uint64(len(fieldRoots)), uint64(len(fieldRoots)))
}

// fieldRoots computes the field roots of a CompactValidator
// for hash tree root computation.
func (cv *CompactValidator) fieldRoots() ([][32]byte, error) {
	// Public key root (merkleize 48-byte pubkey).
	pubKeyRoot, err := merkleizePubkey(cv.PublicKey[:])
	if err != nil {
		return nil, err
	}

	// Withdrawal credentials (already 32 bytes).
	withdrawCreds := cv.WithdrawalCredentials

	// Effective balance.
	var effectiveBalanceBuf [32]byte
	binary.LittleEndian.PutUint64(effectiveBalanceBuf[:8], cv.EffectiveBalance)

	// Slashed.
	var slashBuf [32]byte
	if cv.Slashed {
		slashBuf[0] = 1
	}

	// Activation eligibility epoch.
	var activationEligibilityBuf [32]byte
	binary.LittleEndian.PutUint64(activationEligibilityBuf[:8], uint64(cv.ActivationEligibilityEpoch))

	// Activation epoch.
	var activationBuf [32]byte
	binary.LittleEndian.PutUint64(activationBuf[:8], uint64(cv.ActivationEpoch))

	// Exit epoch.
	var exitBuf [32]byte
	binary.LittleEndian.PutUint64(exitBuf[:8], uint64(cv.ExitEpoch))

	// Withdrawable epoch.
	var withdrawalBuf [32]byte
	binary.LittleEndian.PutUint64(withdrawalBuf[:8], uint64(cv.WithdrawableEpoch))

	if cv.PQ {
		var versionBuf, addressBuf, maxEffectiveBalanceBuf [32]byte
		versionBuf[0] = cv.Version
		copy(addressBuf[:], cv.WithdrawalCredentials[executionAddressOffset:])
		binary.LittleEndian.PutUint64(maxEffectiveBalanceBuf[:8], cv.MaxEffectiveBalance)
		return [][32]byte{
			versionBuf, bytes40Root(cv.PublicKey[XMSSPubkeyPrefixLength:]), bytes40Root(cv.VrfRoot[:]), addressBuf,
			maxEffectiveBalanceBuf, effectiveBalanceBuf, slashBuf,
			activationEligibilityBuf, activationBuf, exitBuf, withdrawalBuf,
		}, nil
	}

	return [][32]byte{
		pubKeyRoot, withdrawCreds, effectiveBalanceBuf, slashBuf,
		activationEligibilityBuf, activationBuf, exitBuf, withdrawalBuf,
	}, nil
}

const (
	XMSSPubkeyPrefixLength = fieldparams.BLSPubkeyLength - fieldparams.XMSSPubkeyLength
	executionAddressOffset = 32 - fieldparams.FeeRecipientLength
)

// Spec: validator versions at Izar
const (
	BLSValidatorVersion uint8 = iota
	ETH1ValidatorVersion
	CompoundingValidatorVersion
	PQValidatorVersion
)

var validatorPQActiveFields = []bool{true, true, true, true, true, true, true, true, true, true, true}

// A PQ validator keeps its address as 0x01 credentials so the shared withdrawal and request code reads it unchanged.
func ExecutionAddressCredentials(address []byte) [32]byte {
	var creds [32]byte
	if bytes.Equal(address, make([]byte, fieldparams.FeeRecipientLength)) {
		return creds
	}
	creds[0] = 0x01
	copy(creds[executionAddressOffset:], address)
	return creds
}

func bytes40Root(b []byte) [32]byte {
	var chunks [64]byte
	copy(chunks[:], b)
	return hash.Hash(chunks[:])
}

// A PQ key is held as 8 zero bytes followed by the XMSS public key so 48-byte lookups keep working.
func PadXMSSPubkey(pubkey []byte) [fieldparams.BLSPubkeyLength]byte {
	var padded [fieldparams.BLSPubkeyLength]byte
	copy(padded[XMSSPubkeyPrefixLength:], pubkey)
	return padded
}

func CompactValidatorsFromProtoPQ(validators []*ethpb.ValidatorPQ) []CompactValidator {
	compactValidators := make([]CompactValidator, len(validators))
	for i, v := range validators {
		if v == nil {
			continue
		}
		var vrfRoot [fieldparams.VRFNodeLength]byte
		copy(vrfRoot[:], v.VrfRoot)
		var validatorVersion uint8
		if len(v.Version) == 1 {
			validatorVersion = v.Version[0]
		}
		compactValidators[i] = CompactValidator{
			PublicKey:                  PadXMSSPubkey(v.PublicKey),
			WithdrawalCredentials:      ExecutionAddressCredentials(v.ExecutionAddress),
			Version:                    validatorVersion,
			MaxEffectiveBalance:        v.MaxEffectiveBalance,
			EffectiveBalance:           v.EffectiveBalance,
			Slashed:                    v.Slashed,
			ActivationEligibilityEpoch: v.ActivationEligibilityEpoch,
			ActivationEpoch:            v.ActivationEpoch,
			ExitEpoch:                  v.ExitEpoch,
			WithdrawableEpoch:          v.WithdrawableEpoch,
			PQ:                         true,
			VrfRoot:                    vrfRoot,
		}
	}
	return compactValidators
}

func CompactValidatorsToProtoPQ(compactValidators []CompactValidator) []*ethpb.ValidatorPQ {
	validators := make([]*ethpb.ValidatorPQ, len(compactValidators))
	for i := range compactValidators {
		cv := &compactValidators[i]
		validators[i] = &ethpb.ValidatorPQ{
			Version:                    []byte{cv.Version},
			PublicKey:                  bytes.Clone(cv.PublicKey[XMSSPubkeyPrefixLength:]),
			VrfRoot:                    bytes.Clone(cv.VrfRoot[:]),
			ExecutionAddress:           bytes.Clone(cv.WithdrawalCredentials[executionAddressOffset:]),
			MaxEffectiveBalance:        cv.MaxEffectiveBalance,
			EffectiveBalance:           cv.EffectiveBalance,
			Slashed:                    cv.Slashed,
			ActivationEligibilityEpoch: cv.ActivationEligibilityEpoch,
			ActivationEpoch:            cv.ActivationEpoch,
			ExitEpoch:                  cv.ExitEpoch,
			WithdrawableEpoch:          cv.WithdrawableEpoch,
		}
	}
	return validators
}

func BuildersFromProtoPQ(builders []*ethpb.BuilderPQ) []*ethpb.Builder {
	out := make([]*ethpb.Builder, len(builders))
	for i, b := range builders {
		if b == nil {
			continue
		}
		pubkey := PadXMSSPubkey(b.Pubkey)
		out[i] = &ethpb.Builder{
			Pubkey:            pubkey[:],
			Version:           bytes.Clone(b.Version),
			ExecutionAddress:  bytes.Clone(b.ExecutionAddress),
			Balance:           b.Balance,
			DepositEpoch:      b.DepositEpoch,
			WithdrawableEpoch: b.WithdrawableEpoch,
		}
	}
	return out
}

func BuildersToProtoPQ(builders []*ethpb.Builder) []*ethpb.BuilderPQ {
	out := make([]*ethpb.BuilderPQ, len(builders))
	for i, b := range builders {
		if b == nil {
			continue
		}
		out[i] = &ethpb.BuilderPQ{
			Pubkey:            bytes.Clone(b.Pubkey[XMSSPubkeyPrefixLength:]),
			Version:           bytes.Clone(b.Version),
			ExecutionAddress:  bytes.Clone(b.ExecutionAddress),
			Balance:           b.Balance,
			DepositEpoch:      b.DepositEpoch,
			WithdrawableEpoch: b.WithdrawableEpoch,
		}
	}
	return out
}

func AttestingSetsRoot(sets []*ethpb.AttestingSet) ([32]byte, error) {
	roots := make([][32]byte, len(sets))
	for i, set := range sets {
		if set == nil {
			return [32]byte{}, fmt.Errorf("invalid attesting set at position %d", i)
		}
		r, err := set.HashTreeRoot()
		if err != nil {
			return [32]byte{}, err
		}
		roots[i] = r
	}
	return ssz.MerkleizeVector(roots, uint64(len(roots))), nil
}

func AggregationCommitteeWindowRoot(window []*ethpb.AggregationCommittees) ([32]byte, error) {
	roots := make([][32]byte, len(window))
	for i, committees := range window {
		if committees == nil {
			return [32]byte{}, fmt.Errorf("invalid aggregation committees at position %d", i)
		}
		r, err := committees.HashTreeRoot()
		if err != nil {
			return [32]byte{}, err
		}
		roots[i] = r
	}
	return ssz.MerkleizeVector(roots, uint64(len(roots))), nil
}
