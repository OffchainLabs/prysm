package blocks

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"testing"

	enginev1 "github.com/OffchainLabs/prysm/v7/proto/engine/v1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestOmissionClaimsRoot(t *testing.T) {
	for _, tc := range []struct {
		name   string
		claims []*enginev1.OmissionClaim
	}{
		{name: "empty", claims: nil},
		{name: "two claims", claims: []*enginev1.OmissionClaim{
			{TransactionHash: bytes.Repeat([]byte{0x01}, 32), EvaluationIndex: 0},
			{TransactionHash: bytes.Repeat([]byte{0x02}, 32), EvaluationIndex: 7},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			layer := make([][32]byte, 4096)
			for i, c := range tc.claims {
				r, err := c.HashTreeRoot()
				require.NoError(t, err)
				layer[i] = r
			}
			for len(layer) > 1 {
				next := make([][32]byte, len(layer)/2)
				for i := range next {
					next[i] = sha256.Sum256(append(layer[2*i][:], layer[2*i+1][:]...))
				}
				layer = next
			}
			var length [32]byte
			binary.LittleEndian.PutUint64(length[:], uint64(len(tc.claims)))
			want := sha256.Sum256(append(layer[0][:], length[:]...))

			got, err := OmissionClaimsRoot(tc.claims)
			require.NoError(t, err)
			require.Equal(t, want, got)
		})
	}

	t.Run("too many claims", func(t *testing.T) {
		_, err := OmissionClaimsRoot(make([]*enginev1.OmissionClaim, 4097))
		require.NotNil(t, err)
	})
}
