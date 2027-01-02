package stateutil

import (
	"crypto/rand"
	"encoding/binary"
	"testing"
	"unsafe"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/ssz"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func randomValidatorsIzar(t testing.TB, count int) []*ethpb.ValidatorIzar {
	vals := make([]*ethpb.ValidatorIzar, count)
	for i := range vals {
		buf := make([]byte, fieldparams.XMSSPubkeyLength+fieldparams.VRFNodeLength+fieldparams.FeeRecipientLength+48)
		_, err := rand.Read(buf)
		require.NoError(t, err)
		nums := buf[fieldparams.XMSSPubkeyLength+fieldparams.VRFNodeLength+fieldparams.FeeRecipientLength:]
		vals[i] = &ethpb.ValidatorIzar{
			Version:                    []byte{uint8(i % 4)},
			PublicKey:                  buf[:fieldparams.XMSSPubkeyLength],
			VrfRoot:                    buf[fieldparams.XMSSPubkeyLength : fieldparams.XMSSPubkeyLength+fieldparams.VRFNodeLength],
			ExecutionAddress:           buf[fieldparams.XMSSPubkeyLength+fieldparams.VRFNodeLength : len(buf)-48],
			MaxEffectiveBalance:        binary.LittleEndian.Uint64(nums[0:8]),
			EffectiveBalance:           binary.LittleEndian.Uint64(nums[8:16]),
			Slashed:                    i%3 == 0,
			ActivationEligibilityEpoch: primitives.Epoch(binary.LittleEndian.Uint64(nums[16:24])),
			ActivationEpoch:            primitives.Epoch(binary.LittleEndian.Uint64(nums[24:32])),
			ExitEpoch:                  primitives.Epoch(binary.LittleEndian.Uint64(nums[32:40])),
			WithdrawableEpoch:          primitives.Epoch(binary.LittleEndian.Uint64(nums[40:48])),
		}
	}
	return vals
}

func TestCompactValidatorIzar_Size(t *testing.T) {
	require.Equal(t, uintptr(152), unsafe.Sizeof(CompactValidatorIzar{}))
	require.Equal(t, uintptr(128), unsafe.Sizeof(CompactValidator{}))
}

func TestCompactValidatorIzar_RoundTrip(t *testing.T) {
	vals := randomValidatorsIzar(t, 3)
	require.DeepEqual(t, vals, CompactValidatorsToProtoIzar(CompactValidatorsFromProtoIzar(vals)))
}

func TestCompactValidatorIzar_LegacyProto(t *testing.T) {
	cv := CompactValidatorIzar{PublicKey: [fieldparams.XMSSPubkeyLength]byte{1}, EffectiveBalance: 7, Slashed: true, ExitEpoch: 9}
	legacy := cv.ToLegacyProto()
	require.DeepEqual(t, append(make([]byte, XMSSPubkeyPrefixLength), cv.PublicKey[:]...), legacy.PublicKey)
	require.DeepEqual(t, make([]byte, 32), legacy.WithdrawalCredentials)
	require.Equal(t, uint64(7), legacy.EffectiveBalance)
	require.Equal(t, true, legacy.Slashed)
	require.Equal(t, primitives.Epoch(9), legacy.ExitEpoch)

	cv.ExecutionAddress = [fieldparams.FeeRecipientLength]byte{2}
	want := append([]byte{0x01}, make([]byte, 11)...)
	require.DeepEqual(t, append(want, cv.ExecutionAddress[:]...), cv.ToLegacyProto().WithdrawalCredentials)
}

func TestValidatorIzarRoots_MatchGeneratedSSZ(t *testing.T) {
	for _, count := range []int{0, 1, 2, validatorIzarHashBlock - 1, validatorIzarHashBlock, validatorIzarHashBlock + 1, 5*validatorIzarHashBlock + 7} {
		vals := randomValidatorsIzar(t, count)
		compact := CompactValidatorsFromProtoIzar(vals)

		roots := ValidatorIzarRoots(compact)
		require.Equal(t, count, len(roots))
		for i, v := range vals {
			want, err := v.HashTreeRoot()
			require.NoError(t, err)
			require.Equal(t, want, roots[i])
		}
	}
}

func TestBuildersRootIzar_MatchesGeneratedSSZ(t *testing.T) {
	builders := []*ethpb.BuilderIzar{
		{Pubkey: make([]byte, fieldparams.XMSSPubkeyLength), Version: []byte{0}, ExecutionAddress: make([]byte, fieldparams.FeeRecipientLength)},
		{Pubkey: append([]byte{1}, make([]byte, fieldparams.XMSSPubkeyLength-1)...), Version: []byte{2}, ExecutionAddress: append([]byte{3}, make([]byte, fieldparams.FeeRecipientLength-1)...), Balance: 4, DepositEpoch: 5, WithdrawableEpoch: 6},
	}
	for count := range len(builders) + 1 {
		want, err := ssz.SliceRootProgressive(builders[:count])
		require.NoError(t, err)
		got, err := buildersRootIzar(BuildersFromProtoIzar(builders[:count]))
		require.NoError(t, err)
		require.Equal(t, want, got)
	}
}

func BenchmarkValidatorIzarRoots(b *testing.B) {
	compact := CompactValidatorsFromProtoIzar(randomValidatorsIzar(b, 1<<16))
	b.ReportAllocs()
	for b.Loop() {
		ValidatorIzarRoots(compact)
	}
}
