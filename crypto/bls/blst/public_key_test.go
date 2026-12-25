//go:build ((linux && amd64) || (linux && arm64) || (darwin && amd64) || (darwin && arm64) || (windows && amd64)) && !blst_disabled

package blst_test

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand"
	"sync"
	"testing"

	"github.com/OffchainLabs/prysm/v7/crypto/bls/blst"
	"github.com/OffchainLabs/prysm/v7/crypto/bls/common"
	"github.com/OffchainLabs/prysm/v7/testing/assert"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestPublicKeyFromBytes(t *testing.T) {
	tests := []struct {
		name  string
		input []byte
		err   error
	}{
		{
			name: "Nil",
			err:  errors.New("public key must be 48 bytes"),
		},
		{
			name:  "Empty",
			input: []byte{},
			err:   errors.New("public key must be 48 bytes"),
		},
		{
			name:  "Short",
			input: []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
			err:   errors.New("public key must be 48 bytes"),
		},
		{
			name:  "Long",
			input: []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
			err:   errors.New("public key must be 48 bytes"),
		},
		{
			name:  "Bad",
			input: []byte{0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00},
			err:   errors.New("could not unmarshal bytes into public key"),
		},
		{
			name:  "Good",
			input: []byte{0xa9, 0x9a, 0x76, 0xed, 0x77, 0x96, 0xf7, 0xbe, 0x22, 0xd5, 0xb7, 0xe8, 0x5d, 0xee, 0xb7, 0xc5, 0x67, 0x7e, 0x88, 0xe5, 0x11, 0xe0, 0xb3, 0x37, 0x61, 0x8f, 0x8c, 0x4e, 0xb6, 0x13, 0x49, 0xb4, 0xbf, 0x2d, 0x15, 0x3f, 0x64, 0x9f, 0x7b, 0x53, 0x35, 0x9f, 0xe8, 0xb9, 0x4a, 0x38, 0xe4, 0x4c},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			res, err := blst.PublicKeyFromBytes(test.input)
			if test.err != nil {
				assert.NotEqual(t, nil, err, "No error returned")
				assert.ErrorContains(t, test.err.Error(), err, "Unexpected error returned")
			} else {
				assert.NoError(t, err)
				assert.DeepEqual(t, 0, bytes.Compare(res.Marshal(), test.input))
			}
		})
	}
}

func TestPublicKey_Copy(t *testing.T) {
	priv, err := blst.RandKey()
	require.NoError(t, err)
	pubkeyA := priv.PublicKey()
	pubkeyBytes := pubkeyA.Marshal()

	pubkeyB := pubkeyA.Copy()
	priv2, err := blst.RandKey()
	require.NoError(t, err)
	pubkeyB.Aggregate(priv2.PublicKey())

	require.DeepEqual(t, pubkeyA.Marshal(), pubkeyBytes, "Pubkey was mutated after copy")
}

func TestPublicKey_Aggregate(t *testing.T) {
	priv, err := blst.RandKey()
	require.NoError(t, err)
	pubkeyA := priv.PublicKey()

	pubkeyB := pubkeyA.Copy()
	priv2, err := blst.RandKey()
	require.NoError(t, err)
	resKey := pubkeyB.Aggregate(priv2.PublicKey())

	aggKey := blst.AggregateMultiplePubkeys([]common.PublicKey{priv.PublicKey(), priv2.PublicKey()})

	require.DeepEqual(t, resKey.Marshal(), aggKey.Marshal(), "Pubkey does not match up")
}

func TestSubtractPublicKey(t *testing.T) {
	keys := make([]common.PublicKey, 64)
	for i := range keys {
		priv, err := blst.RandKey()
		require.NoError(t, err)
		keys[i] = priv.PublicKey()
	}
	all := blst.AggregateMultiplePubkeys(keys)

	// check splits keys by the absent flags.
	// asserts agg(all) - agg(absent) == agg(present).
	check := func(t *testing.T, absent []bool) {
		var present, missing []common.PublicKey
		for i, k := range keys {
			if absent[i] {
				missing = append(missing, k)
			} else {
				present = append(present, k)
			}
		}
		got := blst.SubtractPublicKey(all, blst.AggregateMultiplePubkeys(missing))
		require.Equal(t, true, got.Equals(blst.AggregateMultiplePubkeys(present)))
		require.Equal(t, len(present) == 0, got.IsInfinite())
	}

	t.Run("random", func(t *testing.T) {
		r := rand.New(rand.NewSource(1))
		for range 20 {
			absent := make([]bool, len(keys))
			for i := range absent {
				absent[i] = r.Intn(2) == 0
			}
			check(t, absent)
		}
	})
	t.Run("absent empty", func(t *testing.T) {
		check(t, make([]bool, len(keys)))
	})
	t.Run("absent all but one", func(t *testing.T) {
		absent := make([]bool, len(keys))
		for i := 1; i < len(absent); i++ {
			absent[i] = true
		}
		check(t, absent)
	})
	t.Run("absent all", func(t *testing.T) {
		absent := make([]bool, len(keys))
		for i := range absent {
			absent[i] = true
		}
		check(t, absent)
	})
	t.Run("does not mutate inputs", func(t *testing.T) {
		before := all.Marshal()
		sub := keys[0].Marshal()
		blst.SubtractPublicKey(all, keys[0])
		require.DeepEqual(t, before, all.Marshal())
		require.DeepEqual(t, sub, keys[0].Marshal())
	})
}

func TestPublicKey_Aggregation_NoCorruption(t *testing.T) {
	var pubkeys []common.PublicKey
	for range 100 {
		priv, err := blst.RandKey()
		require.NoError(t, err)
		pubkey := priv.PublicKey()
		pubkeys = append(pubkeys, pubkey)
	}

	var compressedKeys [][]byte
	// Fill up the cache
	for _, pkey := range pubkeys {
		_, err := blst.PublicKeyFromBytes(pkey.Marshal())
		require.NoError(t, err)
		compressedKeys = append(compressedKeys, pkey.Marshal())
	}

	wg := new(sync.WaitGroup)

	// Aggregate different sets of keys.
	wg.Go(func() {
		_, err := blst.AggregatePublicKeys(compressedKeys)
		require.NoError(t, err)
	})

	wg.Go(func() {
		_, err := blst.AggregatePublicKeys(compressedKeys[:10])
		require.NoError(t, err)
	})

	wg.Go(func() {
		_, err := blst.AggregatePublicKeys(compressedKeys[:40])
		require.NoError(t, err)
	})

	wg.Go(func() {
		_, err := blst.AggregatePublicKeys(compressedKeys[20:60])
		require.NoError(t, err)
	})

	wg.Go(func() {
		_, err := blst.AggregatePublicKeys(compressedKeys[80:])
		require.NoError(t, err)
	})

	wg.Go(func() {
		_, err := blst.AggregatePublicKeys(compressedKeys[60:90])
		require.NoError(t, err)
	})

	wg.Go(func() {
		_, err := blst.AggregatePublicKeys(compressedKeys[40:99])
		require.NoError(t, err)
	})

	wg.Wait()

	for _, pkey := range pubkeys {
		cachedPubkey, err := blst.PublicKeyFromBytes(pkey.Marshal())
		require.NoError(t, err)
		assert.Equal(t, true, cachedPubkey.Equals(pkey))
	}
}

func TestAggregatePublicKeys(t *testing.T) {
	// newKeys returns fresh keys, which are not in the cache, with their compressed form.
	newKeys := func(t *testing.T, n int) ([]common.PublicKey, [][]byte) {
		keys, raw := make([]common.PublicKey, n), make([][]byte, n)
		for i := range n {
			priv, err := blst.RandKey()
			require.NoError(t, err)
			keys[i] = priv.PublicKey()
			raw[i] = keys[i].Marshal()
		}
		return keys, raw
	}

	// 1 and 31 uncached keys use the serial path. 32 and 500 use the parallel path.
	for _, n := range []int{1, 31, 32, 500} {
		t.Run(fmt.Sprintf("%d uncached keys", n), func(t *testing.T) {
			keys, raw := newKeys(t, n)
			want := blst.AggregateMultiplePubkeys(keys)

			cold, err := blst.AggregatePublicKeys(raw)
			require.NoError(t, err)
			require.Equal(t, true, cold.Equals(want))

			warm, err := blst.AggregatePublicKeys(raw)
			require.NoError(t, err)
			require.Equal(t, true, warm.Equals(want))
		})
	}

	t.Run("partially cached keys", func(t *testing.T) {
		keys, raw := newKeys(t, 200)
		for i := 0; i < len(raw); i += 3 {
			_, err := blst.PublicKeyFromBytes(raw[i])
			require.NoError(t, err)
		}
		got, err := blst.AggregatePublicKeys(raw)
		require.NoError(t, err)
		require.Equal(t, true, got.Equals(blst.AggregateMultiplePubkeys(keys)))
	})

	t.Run("duplicate uncached keys", func(t *testing.T) {
		keys, raw := newKeys(t, 50)
		got, err := blst.AggregatePublicKeys(append(raw, raw...))
		require.NoError(t, err)
		require.Equal(t, true, got.Equals(blst.AggregateMultiplePubkeys(append(keys, keys...))))
	})

	infinite := make([]byte, 48)
	infinite[0] = 0xc0
	for _, tc := range []struct {
		name string
		bad  []byte
		err  string
	}{
		{name: "wrong length", bad: []byte{1}, err: "public key must be 48 bytes"},
		{name: "malformed", bad: make([]byte, 48), err: "could not unmarshal bytes into public key"},
		{name: "infinite", bad: infinite, err: common.ErrInfinitePubKey.Error()},
	} {
		for _, n := range []int{2, 200} {
			t.Run(fmt.Sprintf("%s key among %d", tc.name, n), func(t *testing.T) {
				_, raw := newKeys(t, n)
				raw[n/2] = tc.bad
				_, err := blst.AggregatePublicKeys(raw)
				require.ErrorContains(t, tc.err, err)
			})
		}
	}
}

func TestPublicKeysEmpty(t *testing.T) {
	var pubs [][]byte
	_, err := blst.AggregatePublicKeys(pubs)
	require.ErrorContains(t, "nil or empty public keys", err)
}
