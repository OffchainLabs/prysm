package pqkeys

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/ethereum/go-ethereum/common/hexutil"
	leanpq "leanvm.org/go"
)

// The XMSS key of the devnet-0 mnemonic's key 0, as in Lighthouse's xmss_cache tests, and its record in the
// published XMSS tree cache: bytes 0 to 14,695 of the cache Lighthouse's pq-genesis README points to (SHA-256
// 2250ce36f2047783a1227332f87e396b89df6ed0a19b4421caee77303fcf357c).
// Devnet-0 derived its XMSS seed from the BLS secret key `sk` of the validator: `sha256("leanxmss-seed" || sk)`.
const (
	devnetZeroXMSSSeed = "0x6d78e7072bfcbde1a75261f6e16772ea352de90462819cdc53e05f10d4700ad1"
	devnetZeroPubkey   = "0xd7792e263b94cf0b7a9f70d8374c6d34a600b4247057d4079f810caff711c632"
	devnetZeroRecord   = "testdata/devnet0_index0.xmss"
)

// devnetZero returns the account of the devnet-0 key 0, and its record in the published XMSS tree cache.
func devnetZero(t *testing.T) (Account, []byte) {
	account := Account{
		Pubkey:   xmssPubkey(hexutil.MustDecode(devnetZeroPubkey)),
		XMSSSeed: [32]byte(hexutil.MustDecode(devnetZeroXMSSSeed)),
	}

	record, err := os.ReadFile(devnetZeroRecord)
	require.NoError(t, err)
	require.Equal(t, xmssRecordSize, len(record))

	return account, record
}

// writeXMSSCache writes a published tree cache whose record at index 0 is `record`, then `extra` records of zeros.
func writeXMSSCache(t *testing.T, record []byte, extra int) string {
	path := filepath.Join(t.TempDir(), "cache.xmss")
	content := append(append([]byte(nil), record...), make([]byte, extra*xmssRecordSize)...)
	require.NoError(t, os.WriteFile(path, content, 0o600))

	return path
}

// devnetZeroPubkeys lists the XMSS public keys of a validator registry whose validator 0 is the devnet-0 key 0.
func devnetZeroPubkeys(_ context.Context, count int) ([][fieldparams.XMSSPubkeyLength]byte, error) {
	pubkeys := [][fieldparams.XMSSPubkeyLength]byte{[fieldparams.XMSSPubkeyLength]byte(hexutil.MustDecode(devnetZeroPubkey))}
	return pubkeys[:min(count, len(pubkeys))], nil
}

// xmssPubkeyBytes returns the public key of `key`.
func xmssPubkeyBytes(t *testing.T, key *leanpq.XmssSecretKey) []byte {
	pubkey, err := key.PublicKey()
	require.NoError(t, err)

	return pubkey[:]
}

// treeCache returns the tree cache of `key`.
func treeCache(t *testing.T, key *leanpq.XmssSecretKey) []byte {
	trees, err := key.CacheBytes()
	require.NoError(t, err)

	return trees
}

func TestSeedPublicParam(t *testing.T) {
	for _, seed := range [][32]byte{{}, {0x01}, {0xff, 0x42}} {
		key, err := leanpq.XmssSecretKeyFromSeed(seed)
		require.NoError(t, err)

		pubkey, err := key.PublicKey()
		key.Close()
		require.NoError(t, err)
		require.Equal(t, [xmssPublicParamSize]byte(pubkey[xmssPubkeySize-xmssPublicParamSize:]), seedPublicParam(seed))
	}
}

func TestIndexPublishedKeys(t *testing.T) {
	account, _ := devnetZero(t)
	param := [xmssPublicParamSize]byte(hexutil.MustDecode(devnetZeroPubkey)[xmssPubkeySize-xmssPublicParamSize:])
	require.Equal(t, param, seedPublicParam(account.XMSSSeed))

	zero := [fieldparams.XMSSPubkeyLength]byte(hexutil.MustDecode(devnetZeroPubkey))
	other := zero
	other[0] ^= 1

	t.Run("indexes by public parameter", func(t *testing.T) {
		keys := indexPublishedKeys([][fieldparams.XMSSPubkeyLength]byte{{}, zero})
		require.Equal(t, 2, len(keys))
		require.Equal(t, uint32(1), keys[param].index)
		require.Equal(t, zero, keys[param].pubkey)
	})

	t.Run("leaves out shared public parameters", func(t *testing.T) {
		keys := indexPublishedKeys([][fieldparams.XMSSPubkeyLength]byte{zero, other, zero})
		require.Equal(t, 0, len(keys))
	})

	t.Run("indexes the validators of a large registry", func(t *testing.T) {
		pubkeys := make([][fieldparams.XMSSPubkeyLength]byte, 65_536)
		for i := range pubkeys {
			// A public parameter of its own: the last bytes of the public key.
			pubkeys[i][xmssPubkeySize-2], pubkeys[i][xmssPubkeySize-1] = byte(i>>8), byte(i)
		}

		pubkeys[len(pubkeys)-1] = zero
		keys := indexPublishedKeys(pubkeys)
		require.Equal(t, len(pubkeys), len(keys))
		require.Equal(t, uint32(len(pubkeys)-1), keys[param].index)
	})

	t.Run("leaves out the validators without a record", func(t *testing.T) {
		pubkeys := make([][fieldparams.XMSSPubkeyLength]byte, maxXMSSCacheRecords+1)
		pubkeys[maxXMSSCacheRecords] = zero
		require.Equal(t, 0, len(indexPublishedKeys(pubkeys)))
	})
}

func TestXMSSCacheSource(t *testing.T) {
	_, record := devnetZero(t)

	t.Run("locations", func(t *testing.T) {
		for location, expectedErr := range map[string]string{
			"":                        "empty",
			"ftp://example.com/cache": "neither http, https nor file",
			"file://":                 "without a path",
			"relative/cache.xmss":     "",
			"https://example.com/c":   "",
		} {
			_, err := NewXMSSCacheSource(location)
			if expectedErr == "" {
				require.NoError(t, err, location)
				continue
			}

			require.ErrorContains(t, expectedErr, err, location)
		}
	})

	t.Run("file", func(t *testing.T) {
		path := writeXMSSCache(t, record, 1)
		for _, location := range []string{path, "file://" + path} {
			source, err := NewXMSSCacheSource(location)
			require.NoError(t, err)

			got, err := source.Record(t.Context(), 0)
			require.NoError(t, err)
			require.DeepEqual(t, record, got)

			got, err = source.Record(t.Context(), 1)
			require.NoError(t, err)
			require.DeepEqual(t, make([]byte, xmssRecordSize), got)

			_, err = source.Record(t.Context(), 2)
			require.ErrorContains(t, "missing record", err)
		}

		truncated := filepath.Join(t.TempDir(), "truncated.xmss")
		require.NoError(t, os.WriteFile(truncated, record[:xmssRecordSize-1], 0o600))
		source, err := NewXMSSCacheSource(truncated)
		require.NoError(t, err)
		_, err = source.Record(t.Context(), 0)
		require.ErrorContains(t, "want a multiple", err)
	})

	t.Run("HTTP range requests", func(t *testing.T) {
		content := append(append([]byte(nil), make([]byte, xmssRecordSize)...), record...)
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			require.Equal(t, "identity", r.Header.Get("Accept-Encoding"))
			http.ServeContent(w, r, "cache.xmss", time.Time{}, bytes.NewReader(content))
		}))
		defer server.Close()

		source, err := NewXMSSCacheSource(server.URL)
		require.NoError(t, err)

		got, err := source.Record(t.Context(), 1)
		require.NoError(t, err)
		require.DeepEqual(t, record, got)

		_, err = source.Record(t.Context(), 2)
		require.ErrorContains(t, "status 416", err)

		// Beyond the end of the tree cache, but below the bound on its size: the server is asked.
		_, err = source.Record(t.Context(), 65_535)
		require.ErrorContains(t, "status 416", err)

		_, err = source.Record(t.Context(), maxXMSSCacheRecords)
		require.ErrorContains(t, "at most", err)
	})

	t.Run("HTTP server ignoring ranges", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, err := w.Write(record)
			require.NoError(t, err)
		}))
		defer server.Close()

		source, err := NewXMSSCacheSource(server.URL)
		require.NoError(t, err)
		_, err = source.Record(t.Context(), 0)
		require.ErrorContains(t, "status 200", err)
	})

	t.Run("HTTP wrong Content-Range", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Range", fmt.Sprintf("bytes 0-%d/%d", xmssRecordSize-1, 2*xmssRecordSize))
			w.WriteHeader(http.StatusPartialContent)
			_, err := w.Write(record)
			require.NoError(t, err)
		}))
		defer server.Close()

		source, err := NewXMSSCacheSource(server.URL)
		require.NoError(t, err)
		_, err = source.Record(t.Context(), 1)
		require.ErrorContains(t, "Content-Range", err)
	})
}

func TestXMSSLoader(t *testing.T) {
	account, record := devnetZero(t)
	dir := t.TempDir()
	cachePath := filepath.Join(dir, fmt.Sprintf("%#x.cache", account.Pubkey))

	derive := func(t *testing.T, loader *XMSSLoader) *Keys {
		keys, err := loader.DeriveAll(t.Context(), []Account{account, account})
		require.NoError(t, err)
		require.Equal(t, 1, len(keys))
		require.DeepEqual(t, hexutil.MustDecode(devnetZeroPubkey), xmssPubkeyBytes(t, keys[account.Pubkey].XMSS))

		return keys[account.Pubkey]
	}

	source, err := NewXMSSCacheSource(writeXMSSCache(t, record, 0))
	require.NoError(t, err)

	// From the published tree cache, which holds bottom trees 0 and 24,576: no tree to build.
	keys := derive(t, NewXMSSLoader(dir, source, devnetZeroPubkeys))
	require.DeepEqual(t, record, treeCache(t, keys.XMSS))
	require.NoError(t, keys.PersistXMSS())

	content, err := os.ReadFile(cachePath)
	require.NoError(t, err)
	require.Equal(t, len(xmssCacheMagic)+xmssPubkeySize+xmssRecordSize+xmssCacheTagSize, len(content))

	// Unchanged trees are not written again.
	require.NoError(t, os.Remove(cachePath))
	require.NoError(t, keys.PersistXMSS())
	_, err = os.Stat(cachePath)
	require.ErrorIs(t, err, os.ErrNotExist)
	require.NoError(t, os.WriteFile(cachePath, content, 0o600))

	// From disk, without the published tree cache.
	keys = derive(t, NewXMSSLoader(dir, nil, nil))
	require.DeepEqual(t, record, treeCache(t, keys.XMSS))

	// Another seed cannot authenticate the tree cache on disk.
	other := NewXMSSLoader(dir, nil, nil).newDiskCache(account.Pubkey, [32]byte{1})
	_, err = other.read([32]byte{1})
	require.ErrorContains(t, "authentication failed", err)

	// A tampered tree cache on disk falls back to the published one.
	tampered := append([]byte(nil), content...)
	tampered[len(xmssCacheMagic)+xmssPubkeySize+10] ^= 1
	require.NoError(t, os.WriteFile(cachePath, tampered, 0o600))
	keys = derive(t, NewXMSSLoader(dir, source, devnetZeroPubkeys))
	require.DeepEqual(t, record, treeCache(t, keys.XMSS))

	// A published record that does not match the key falls back to building it, without bottom trees.
	require.NoError(t, os.Remove(cachePath))
	wrong := append([]byte(nil), record...)
	wrong[0] ^= 1
	wrongSource, err := NewXMSSCacheSource(writeXMSSCache(t, wrong, 0))
	require.NoError(t, err)
	keys = derive(t, NewXMSSLoader(dir, wrongSource, devnetZeroPubkeys))
	require.DeepEqual(t, record[:treeCacheTopSize], treeCache(t, keys.XMSS))

	// A registry that cannot be listed falls back to building the key, and is listed again on the next load.
	calls := 0
	failing := func(context.Context, int) ([][fieldparams.XMSSPubkeyLength]byte, error) {
		calls++
		return nil, errors.New("beacon node unreachable")
	}

	loader := NewXMSSLoader(dir, source, failing)
	keys = derive(t, loader)
	require.DeepEqual(t, record[:treeCacheTopSize], treeCache(t, keys.XMSS))

	derive(t, loader)
	require.Equal(t, 2, calls)

	// A registry is listed once, and not at all when every key is on disk.
	calls = 0
	counting := func(ctx context.Context, count int) ([][fieldparams.XMSSPubkeyLength]byte, error) {
		calls++
		return devnetZeroPubkeys(ctx, count)
	}

	loader = NewXMSSLoader(dir, source, counting)
	keys = derive(t, loader)
	require.DeepEqual(t, record, treeCache(t, keys.XMSS))
	require.NoError(t, keys.PersistXMSS())

	derive(t, loader)
	derive(t, NewXMSSLoader(dir, source, counting))
	require.Equal(t, 1, calls)
}
