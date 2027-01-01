package stateutil

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"sync"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/container/trie"
	"github.com/OffchainLabs/prysm/v7/crypto/hash/htr"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
)

const (
	XMSSPubkeyPrefixLength = fieldparams.BLSPubkeyLength - fieldparams.XMSSPubkeyLength
	executionAddressOffset = 32 - fieldparams.FeeRecipientLength
)

// Spec: validator versions at Izar
const (
	BLSValidatorVersion uint8 = iota
	ETH1ValidatorVersion
	CompoundingValidatorVersion
	IzarValidatorVersion
)

// Kept apart from CompactValidator so the record before Izar stays at 128 bytes.
type CompactValidatorIzar struct {
	PublicKey                  [fieldparams.XMSSPubkeyLength]byte
	VrfRoot                    [fieldparams.VRFNodeLength]byte
	ExecutionAddress           [fieldparams.FeeRecipientLength]byte
	Version                    uint8
	Slashed                    bool
	MaxEffectiveBalance        uint64
	EffectiveBalance           uint64
	ActivationEligibilityEpoch primitives.Epoch
	ActivationEpoch            primitives.Epoch
	ExitEpoch                  primitives.Epoch
	WithdrawableEpoch          primitives.Epoch
}

func CompactValidatorIzarFromProto(v *ethpb.ValidatorIzar) CompactValidatorIzar {
	cv := CompactValidatorIzar{
		MaxEffectiveBalance:        v.MaxEffectiveBalance,
		EffectiveBalance:           v.EffectiveBalance,
		Slashed:                    v.Slashed,
		ActivationEligibilityEpoch: v.ActivationEligibilityEpoch,
		ActivationEpoch:            v.ActivationEpoch,
		ExitEpoch:                  v.ExitEpoch,
		WithdrawableEpoch:          v.WithdrawableEpoch,
	}
	copy(cv.PublicKey[:], v.PublicKey)
	copy(cv.VrfRoot[:], v.VrfRoot)
	copy(cv.ExecutionAddress[:], v.ExecutionAddress)
	if len(v.Version) == 1 {
		cv.Version = v.Version[0]
	}
	return cv
}

func CompactValidatorsFromProtoIzar(validators []*ethpb.ValidatorIzar) []CompactValidatorIzar {
	compactValidators := make([]CompactValidatorIzar, len(validators))
	for i, v := range validators {
		if v != nil {
			compactValidators[i] = CompactValidatorIzarFromProto(v)
		}
	}
	return compactValidators
}

func (cv *CompactValidatorIzar) ToProto() *ethpb.ValidatorIzar {
	return &ethpb.ValidatorIzar{
		Version:                    []byte{cv.Version},
		PublicKey:                  bytes.Clone(cv.PublicKey[:]),
		VrfRoot:                    bytes.Clone(cv.VrfRoot[:]),
		ExecutionAddress:           bytes.Clone(cv.ExecutionAddress[:]),
		MaxEffectiveBalance:        cv.MaxEffectiveBalance,
		EffectiveBalance:           cv.EffectiveBalance,
		Slashed:                    cv.Slashed,
		ActivationEligibilityEpoch: cv.ActivationEligibilityEpoch,
		ActivationEpoch:            cv.ActivationEpoch,
		ExitEpoch:                  cv.ExitEpoch,
		WithdrawableEpoch:          cv.WithdrawableEpoch,
	}
}

func CompactValidatorsToProtoIzar(compactValidators []CompactValidatorIzar) []*ethpb.ValidatorIzar {
	validators := make([]*ethpb.ValidatorIzar, len(compactValidators))
	for i := range compactValidators {
		validators[i] = compactValidators[i].ToProto()
	}
	return validators
}

// The shared code reads validators in the pre-Izar shape, so the key is padded and the address becomes 0x01 credentials.
func (cv *CompactValidatorIzar) ToLegacyProto() *ethpb.Validator {
	pubkey := PadXMSSPubkey(cv.PublicKey[:])
	credentials := ExecutionAddressCredentials(cv.ExecutionAddress[:])
	return &ethpb.Validator{
		PublicKey:                  pubkey[:],
		WithdrawalCredentials:      credentials[:],
		EffectiveBalance:           cv.EffectiveBalance,
		Slashed:                    cv.Slashed,
		ActivationEligibilityEpoch: cv.ActivationEligibilityEpoch,
		ActivationEpoch:            cv.ActivationEpoch,
		ExitEpoch:                  cv.ExitEpoch,
		WithdrawableEpoch:          cv.WithdrawableEpoch,
	}
}

// Spec: the Bytes48 request keys carry an XMSS public key behind an 8 byte prefix.
func PadXMSSPubkey(pubkey []byte) [fieldparams.BLSPubkeyLength]byte {
	var padded [fieldparams.BLSPubkeyLength]byte
	copy(padded[XMSSPubkeyPrefixLength:], pubkey)
	return padded
}

// A zero address maps to zero credentials so the shared code sees no execution address.
func ExecutionAddressCredentials(address []byte) [32]byte {
	var creds [32]byte
	if bytes.Equal(address, make([]byte, fieldparams.FeeRecipientLength)) {
		return creds
	}
	creds[0] = 0x01
	copy(creds[executionAddressOffset:], address)
	return creds
}

func NewValMapHandlerIzar(vals []CompactValidatorIzar) *ValidatorMapHandler {
	valIdxMap := make(map[[fieldparams.BLSPubkeyLength]byte]primitives.ValidatorIndex, len(vals))
	for i := range vals {
		valIdxMap[PadXMSSPubkey(vals[i].PublicKey[:])] = primitives.ValidatorIndex(i)
	}
	return &ValidatorMapHandler{valIdxMap: valIdxMap, RWMutex: new(sync.RWMutex)}
}

const (
	validatorIzarHashBlock   = 1024
	validatorIzarLeafChunks  = 12
	validatorIzarLeafDigests = validatorIzarLeafChunks / 2
)

// Spec: ACTIVE_FIELDS of the Izar Validator, all 11 fields active.
var validatorIzarActiveFields = [32]byte{0xff, 0x07}

func ValidatorIzarRoots(vals []CompactValidatorIzar) [][32]byte {
	roots := make([][32]byte, len(vals))
	if len(vals) == 0 {
		return roots
	}
	blocks := (len(vals) + validatorIzarHashBlock - 1) / validatorIzarHashBlock
	workers := min(runtime.GOMAXPROCS(0), blocks)
	groupSize := (blocks + workers - 1) / workers * validatorIzarHashBlock
	var wg sync.WaitGroup
	for start := 0; start < len(vals); start += groupSize {
		end := min(start+groupSize, len(vals))
		wg.Go(func() {
			hashValidatorsIzar(vals[start:end], roots[start:end])
		})
	}
	wg.Wait()
	return roots
}

func hashValidatorsIzar(vals []CompactValidatorIzar, roots [][32]byte) {
	size := min(len(vals), validatorIzarHashBlock)
	in := make([][32]byte, size*validatorIzarLeafChunks)
	out := make([][32]byte, size*validatorIzarLeafDigests)
	carry := make([][32]byte, size)
	for start := 0; start < len(vals); start += size {
		end := min(start+size, len(vals))
		hashValidatorIzarBlock(vals[start:end], roots[start:end], in, out, carry)
	}
}

// Every level of the progressive tree is hashed for the whole block in one vectorized call.
func hashValidatorIzarBlock(vals []CompactValidatorIzar, roots, in, out, carry [][32]byte) {
	n := len(vals)
	clear(in[:n*validatorIzarLeafChunks])
	for i := range vals {
		v, c := &vals[i], in[i*validatorIzarLeafChunks:]
		copy(c[0][:], v.PublicKey[:32])
		copy(c[1][:], v.PublicKey[32:])
		copy(c[2][:], v.VrfRoot[:32])
		copy(c[3][:], v.VrfRoot[32:])
		copy(c[4][:], v.ExecutionAddress[:])
		binary.LittleEndian.PutUint64(c[5][:8], v.MaxEffectiveBalance)
		binary.LittleEndian.PutUint64(c[6][:8], v.EffectiveBalance)
		if v.Slashed {
			c[7][0] = 1
		}
		binary.LittleEndian.PutUint64(c[8][:8], uint64(v.ActivationEligibilityEpoch))
		binary.LittleEndian.PutUint64(c[9][:8], uint64(v.ActivationEpoch))
		binary.LittleEndian.PutUint64(c[10][:8], uint64(v.ExitEpoch))
		binary.LittleEndian.PutUint64(c[11][:8], uint64(v.WithdrawableEpoch))
	}
	htr.HashChunks(out[:n*6], in[:n*12])

	// out holds the key root, the VRF root, H(address, max balance) and the three pairs of the 16 leaf subtree.
	for i := range n {
		o, c := out[i*6:], in[i*6:]
		c[0], c[1], c[2], c[3], c[4], c[5] = o[0], o[1], o[3], o[4], o[5], trie.ZeroHashes[1]
		carry[i] = o[2]
	}
	htr.HashChunks(out[:n*3], in[:n*6])

	for i := range n {
		o, c := out[i*3:], in[i*4:]
		c[0], c[1], c[2], c[3] = o[0], carry[i], o[1], o[2]
	}
	htr.HashChunks(out[:n*2], in[:n*4])

	// carry now holds the root of the 4 leaf subtree.
	for i := range n {
		carry[i] = out[i*2]
		in[i*2], in[i*2+1] = out[i*2+1], trie.ZeroHashes[3]
	}
	htr.HashChunks(out[:n], in[:n*2])

	// The subtree roots are folded from the deepest one, which is paired with a zero successor.
	for i := range n {
		in[i*2], in[i*2+1] = out[i], [32]byte{}
	}
	htr.HashChunks(out[:n], in[:n*2])

	for i := range n {
		in[i*2], in[i*2+1] = carry[i], out[i]
	}
	htr.HashChunks(out[:n], in[:n*2])

	for i := range n {
		in[i*2], in[i*2+1] = [32]byte{vals[i].Version}, out[i]
	}
	htr.HashChunks(out[:n], in[:n*2])

	for i := range n {
		in[i*2], in[i*2+1] = out[i], validatorIzarActiveFields
	}
	htr.HashChunks(roots[:n], in[:n*2])
}
