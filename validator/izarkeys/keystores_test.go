package izarkeys

import (
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// Vectors of ERC-8517 at 7bfb4399 and ERC-8519 at 6604c3ba.
const (
	prunedPubkey     = "e286c0b665d14c236e86e5bb44eecb2d059c40fb31264802dba2ecbe51cb73385e36bc95a8d91b54"
	prunedVRFRoot    = "365fafdde7525be731d78ac0bfdafb8cb593515d31a6052319eda46c5613efdb41fd9cb5c8cf4654"
	prunedXMSSCache  = "010d0000000003000000de475bc0e98c313618e30e17cb34f32e5701ae3e"
	prunedVRFCache   = "010200000000070000001260209ae35a612583aae5a9c8e70c6b928980ccab93c138cc6250df03b00d54f36f5e877f89ddc69c022e58f5ea471f40b8419894546f44f43ff52a889a27db4ed738c88643c3ff125b3fbd5aa4bab5"
	prunedChainID    = 12345
	keystorePassword = "𝔱𝔢𝔰𝔱𝔭𝔞𝔰𝔰𝔴𝔬𝔯𝔡🔑"
	prunedKeystore   = `{
    "crypto": {
        "kdf": {"function": "pbkdf2", "params": {"dklen": 64, "c": 262144, "prf": "hmac-sha256", "salt": "1212121212121212121212121212121212121212121212121212121212121212"}, "message": ""},
        "checksum": {"function": "sha256", "params": {}, "message": "68769b65992a311387fa0bc46feba4349910523be351662223691c6e280974b1"},
        "cipher": {"function": "aes-256-ctr", "params": {"iv": "13131313131313131313131313131313"}, "message": "07bd9f1d5e28ee0b3bc1ec6865b5ef2e6320361067cfdeab6e332c20cdf03ff2"}
    },
    "scheme": "leanxmss",
    "chain_id": 12345,
    "role": 0,
    "xmss_log_lifetime": 2,
    "vrf_log_lifetime": 3,
    "pubkey": "` + prunedPubkey + `",
    "vrf_root": "` + prunedVRFRoot + `",
    "path": "",
    "uuid": "3e1f7a92-6c4d-4b8e-b5a1-9d2c0f6e7b34",
    "version": 5
}`
)

func unhex(t *testing.T, s string) []byte {
	b, err := hex.DecodeString(s)
	require.NoError(t, err)
	return b
}

func TestAccountSeed(t *testing.T) {
	seed := unhex(t, "c55257c360c07c72029aebc1b53c05ed0362ada38ead3e3e9efa3708e53495531f09a6987599d18264c1e1c92f2cf141630c7a3c4ab7c81b2f001698e7463b04")
	account, err := accountSeed(seed, 1, 0)
	require.NoError(t, err)
	require.Equal(t, "ee1d40066f53bd0d20a88ab57c1280de92664310e9d761cbbdaeca74a4f423ee", hex.EncodeToString(account[:]))

	xmssSeed, err := expandSeed(account, xmssSeedInfo)
	require.NoError(t, err)
	require.Equal(t, "ba3b36677abd2e43ea745ce0e5edb213f30ed7d9e57d12af13108bfca66f4143", hex.EncodeToString(xmssSeed[:]))
	vrfSeed, err := expandSeed(account, vrfSeedInfo)
	require.NoError(t, err)
	require.Equal(t, "e1519a65ee50baa9d450c011348cc35676a172de941b5f38b627e104001ede12", hex.EncodeToString(vrfSeed[:]))

	p := publicParameter(xmssSeed, FullRange)
	require.Equal(t, "a0269a5e0a6e89aa7d01e5b71fa2d2b1796734a0", hex.EncodeToString(p[:]))
}

func TestKeystoreAccount(t *testing.T) {
	account, err := keystoreAccount("m/5326/3600/1/0/7/0", 1)
	require.NoError(t, err)
	require.Equal(t, uint32(7), *account)

	account, err = keystoreAccount("", 1)
	require.NoError(t, err)
	require.Equal(t, true, account == nil)

	for _, path := range []string{"m/5326/3600/1/0/0", "m/5326/3600/2/0/0/0", "m/5326/3600/1/1/0/0"} {
		_, err := keystoreAccount(path, 1)
		require.NotNil(t, err)
	}
}

func TestCacheFileBody(t *testing.T) {
	leaves := lifetimeRange(2)
	content := unhex(t, prunedXMSSCache)
	body, err := cacheFileBody(content, xmssNodeLength, xmssCacheLevel, leaves)
	require.NoError(t, err)
	require.DeepEqual(t, content[2:], body)

	for name, change := range map[string]func(c []byte) []byte{
		"version":   func(c []byte) []byte { c[0] = 2; return c },
		"level":     func(c []byte) []byte { c[1] = 10; return c },
		"first":     func(c []byte) []byte { c[2] = 1; return c },
		"last":      func(c []byte) []byte { c[6] = 7; return c },
		"truncated": func(c []byte) []byte { return c[:len(c)-1] },
	} {
		t.Run(name, func(t *testing.T) {
			_, err := cacheFileBody(change(append([]byte{}, content...)), xmssNodeLength, xmssCacheLevel, leaves)
			require.NotNil(t, err)
		})
	}
	require.Equal(t, int64(10485770), cacheFileSize(xmssNodeLength, xmssCacheLevel, 32))
	require.Equal(t, int64(2621450), cacheFileSize(vrfNodeLength, vrfCacheLevel(32), 32))
}

func writeKeystore(t *testing.T, caches bool) Config {
	keysDir, secretsDir := t.TempDir(), t.TempDir()
	name := "0x" + prunedPubkey
	require.NoError(t, os.WriteFile(filepath.Join(keysDir, name+".json"), []byte(prunedKeystore), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(secretsDir, name+".txt"), []byte(keystorePassword+"\n"), 0o600))
	if caches {
		require.NoError(t, os.WriteFile(filepath.Join(keysDir, name+xmssCacheExtension), unhex(t, prunedXMSSCache), 0o600))
		require.NoError(t, os.WriteFile(filepath.Join(keysDir, name+vrfCacheExtension), unhex(t, prunedVRFCache), 0o600))
	}
	return Config{KeysDir: keysDir, SecretsDir: secretsDir, ChainID: prunedChainID, AllowPruned: true}
}

func TestRegistry_PrunedKeystore(t *testing.T) {
	for name, caches := range map[string]bool{"from seed": false, "from cache files": true} {
		t.Run(name, func(t *testing.T) {
			registry := NewRegistry(writeKeystore(t, caches))
			require.NoError(t, registry.Load(t.Context()))
			require.Equal(t, 1, len(registry.Pubkeys()))

			keys, ok := registry.Keys(registry.Pubkeys()[0])
			require.Equal(t, true, ok)
			pubkey, err := keys.XMSS.PublicKey()
			require.NoError(t, err)
			require.Equal(t, prunedPubkey, hex.EncodeToString(pubkey[:]))
			require.Equal(t, prunedVRFRoot, hex.EncodeToString(keys.VRFRoot[:]))
			first, last, err := keys.XMSS.LeafIndices()
			require.NoError(t, err)
			require.Equal(t, uint32(0), first)
			require.Equal(t, uint32(3), last)
			_, err = keys.VRF.Prove(7)
			require.NoError(t, err)
			_, err = keys.VRF.Prove(8)
			require.NotNil(t, err)
		})
	}
}

func TestRegistry_KeystoreRefused(t *testing.T) {
	for name, change := range map[string]func(c *Config){
		"pruned without the flag": func(c *Config) { c.AllowPruned = false },
		"other chain":             func(c *Config) { c.ChainID = 1 },
	} {
		t.Run(name, func(t *testing.T) {
			cfg := writeKeystore(t, false)
			change(&cfg)
			require.NotNil(t, NewRegistry(cfg).Load(t.Context()))
		})
	}
}
