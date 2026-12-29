//go:build ((linux && amd64) || (linux && arm64) || (darwin && amd64) || (darwin && arm64) || (windows && amd64)) && !blst_disabled

package blst_test

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/crypto/bls/blst"
	"github.com/OffchainLabs/prysm/v7/crypto/bls/common"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func BenchmarkSignature_Verify(b *testing.B) {
	sk, err := blst.RandKey()
	require.NoError(b, err)

	msg := []byte("Some msg")
	sig := sk.Sign(msg)

	for b.Loop() {
		if !sig.Verify(sk.PublicKey(), msg) {
			b.Fatal("could not verify sig")
		}
	}
}

func BenchmarkSignature_AggregateVerify(b *testing.B) {
	sigN := 128 // MAX_ATTESTATIONS per block.

	var pks []common.PublicKey
	var sigs []common.Signature
	var msgs [][32]byte
	for i := range sigN {
		msg := [32]byte{'s', 'i', 'g', 'n', 'e', 'd', byte(i)}
		sk, err := blst.RandKey()
		require.NoError(b, err)
		sig := sk.Sign(msg[:])
		pks = append(pks, sk.PublicKey())
		sigs = append(sigs, sig)
		msgs = append(msgs, msg)
	}
	aggregated := blst.AggregateSignatures(sigs)

	b.ReportAllocs()
	for b.Loop() {
		if !aggregated.AggregateVerify(pks, msgs) {
			b.Fatal("could not verify aggregate sig")
		}
	}
}

func BenchmarkSecretKey_Marshal(b *testing.B) {
	key, err := blst.RandKey()
	require.NoError(b, err)
	d := key.Marshal()

	for b.Loop() {
		_, err := blst.SecretKeyFromBytes(d)
		_ = err
	}
}

// BenchmarkAggregatePublicKeys_Uncached measures the aggregation of one committee of keys missing from the cache.
func BenchmarkAggregatePublicKeys_Uncached(b *testing.B) {
	const keyCount = 512

	raw := make([][]byte, keyCount)
	for b.Loop() {
		// Fresh keys are needed at each iteration, because the aggregation caches them.
		b.StopTimer()
		for i := range raw {
			sk, err := blst.RandKey()
			require.NoError(b, err)
			raw[i] = sk.PublicKey().Marshal()
		}
		b.StartTimer()

		_, err := blst.AggregatePublicKeys(raw)
		require.NoError(b, err)
	}
}
