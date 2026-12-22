package kv

import (
	"fmt"
	"testing"

	"github.com/OffchainLabs/go-bitfield"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/crypto/bls"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func BenchmarkAggregateUnaggregatedAttestations(b *testing.B) {
	const committees = 64
	key, err := bls.RandKey()
	require.NoError(b, err)

	for _, size := range []uint64{
		334, /* mainnet: 680k active validators. */
		512, /* hoodi: 1M active validators. */
	} {
		b.Run(fmt.Sprintf("committee_size_%d", size), func(b *testing.B) {
			sigs := make([][]byte, size)
			for i := range sigs {
				sigs[i] = key.Sign(fmt.Appendf(nil, "%d", i)).Marshal()
			}
			root := make([]byte, 32)
			atts := make([]ethpb.Att, 0, committees*size)
			for ci := range uint64(committees) {
				committeeBits := primitives.NewAttestationCommitteeBits()
				committeeBits.SetBitAt(ci, true)
				for i := range size {
					bits := bitfield.NewBitlist(size)
					bits.SetBitAt(i, true)
					atts = append(atts, &ethpb.AttestationElectra{
						AggregationBits: bits,
						CommitteeBits:   committeeBits,
						Signature:       sigs[i],
						Data: &ethpb.AttestationData{
							Slot:            100,
							BeaconBlockRoot: root,
							Source:          &ethpb.Checkpoint{Root: root},
							Target:          &ethpb.Checkpoint{Root: root},
						},
					})
				}
			}

			for b.Loop() {
				b.StopTimer()
				c := NewAttCaches()
				require.NoError(b, c.SaveUnaggregatedAttestations(atts))
				b.StartTimer()
				require.NoError(b, c.AggregateUnaggregatedAttestations(b.Context()))
			}
		})
	}
}
