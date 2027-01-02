package izarkeys

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/OffchainLabs/prysm/v7/testing/require"
)

func TestRegistry_DiskCache(t *testing.T) {
	cfg := writeKeystore(t, false)
	cfg.CacheDir = t.TempDir()
	path := filepath.Join(cfg.CacheDir, "0x"+prunedPubkey+".cache")

	load := func(t *testing.T) {
		registry := NewRegistry(cfg)
		require.NoError(t, registry.Load(t.Context()))
		keys, ok := registry.Keys(registry.Pubkeys()[0])
		require.Equal(t, true, ok)
		pubkey, err := keys.XMSS.PublicKey()
		require.NoError(t, err)
		require.DeepEqual(t, unhex(t, prunedPubkey), pubkey[:])
		require.DeepEqual(t, unhex(t, prunedVRFRoot), keys.VRFRoot[:])
	}

	load(t)
	written, err := os.ReadFile(path)
	require.NoError(t, err)

	for name, content := range map[string][]byte{
		"valid":          written,
		"modified":       append(append([]byte{}, written[:len(written)-1]...), written[len(written)-1]^1),
		"unknown format": []byte("not a cache"),
	} {
		t.Run(name, func(t *testing.T) {
			require.NoError(t, os.WriteFile(path, content, 0o600))
			load(t)
			got, err := os.ReadFile(path)
			require.NoError(t, err)
			require.DeepEqual(t, written, got)
		})
	}
}

func TestPublishedCache(t *testing.T) {
	record := unhex(t, prunedXMSSCache)
	published := append(make([]byte, len(record)), record...)
	path := filepath.Join(t.TempDir(), "caches")
	require.NoError(t, os.WriteFile(path, published, 0o600))
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "caches", time.Time{}, bytes.NewReader(published))
	}))
	defer server.Close()

	seed, err := expandSeed([32]byte(bytes.Repeat([]byte{0x11}, 32)), xmssSeedInfo)
	require.NoError(t, err)
	pubkey := xmssPubkey(unhex(t, prunedPubkey))
	src := func(account uint32) source {
		return source{name: "keystore", pubkey: &pubkey, account: &account, leaves: lifetimeRange(2)}
	}

	for name, location := range map[string]string{"path": path, "file URI": "file://" + path, "http": server.URL} {
		t.Run(name, func(t *testing.T) {
			cache, err := NewPublishedCache(location)
			require.NoError(t, err)

			key := cache.xmss(t.Context(), src(1), seed)
			require.NotNil(t, key)
			got, err := key.PublicKey()
			require.NoError(t, err)
			require.DeepEqual(t, pubkey[:], got[:])
			require.NoError(t, key.Close())
			require.Equal(t, uint64(1), cache.hits.Load())

			// The record of account 0 is not a cache of this key, and the file has no account 2.
			require.Equal(t, true, cache.xmss(t.Context(), src(0), seed) == nil)
			require.Equal(t, true, cache.xmss(t.Context(), src(2), seed) == nil)
			require.Equal(t, false, cache.down.Load())
		})
	}

	t.Run("unreachable", func(t *testing.T) {
		for _, location := range []string{filepath.Join(t.TempDir(), "missing"), "http://127.0.0.1:1"} {
			cache, err := NewPublishedCache(location)
			require.NoError(t, err)
			require.Equal(t, true, cache.xmss(t.Context(), src(1), seed) == nil)
			require.Equal(t, true, cache.down.Load())
		}
	})

	t.Run("unknown scheme", func(t *testing.T) {
		_, err := NewPublishedCache("ftp://host/caches")
		require.NotNil(t, err)
	})
}
