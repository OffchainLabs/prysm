package xmsskeystore

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/require"
)

// Vectors of ERC-8519 at 6604c3ba.
const (
	testPassword = "𝔱𝔢𝔰𝔱𝔭𝔞𝔰𝔰𝔴𝔬𝔯𝔡🔑"

	pbkdf2Keystore = `{
    "crypto": {
        "kdf": {"function": "pbkdf2", "params": {"dklen": 64, "c": 262144, "prf": "hmac-sha256", "salt": "794c69e6325692f74cfa6c9c5ec9c9675e5d6027a02acf6152fffc5924cec4eb"}, "message": ""},
        "checksum": {"function": "sha256", "params": {}, "message": "ad26a4489b8010e3bfe4f102e2686fe16f6a4a9e3efdcbc4a26836723e8cb30f"},
        "cipher": {"function": "aes-256-ctr", "params": {"iv": "9e52c11a7896584fcb7adced787c1b07"}, "message": "1351dd9ec0b3b38451fb2873e62caea09e200ec01c9f2fb8243dd27c6ada90bb"}
    },
    "description": "This is a test keystore that uses PBKDF2 to secure the secret.",
    "scheme": "leanxmss",
    "chain_id": 1,
    "role": 0,
    "pubkey": "a0269a5e0a6e89aa7d01e5b71fa2d2b1796734a007d57ef201f937965ddd48441e9ab761923d6b4f",
    "vrf_root": "52ab4f181f3a989d155dbe786814ad2be2f74e5321ce908cc2ab1c5df996f3f2dc01c333f8dffd3f",
    "path": "m/5326/3600/1/0/0/0",
    "uuid": "3e1f7a92-6c4d-4b8e-b5a1-9d2c0f6e7b34",
    "version": 5
}`

	scryptKeystore = `{
    "crypto": {
        "kdf": {"function": "scrypt", "params": {"dklen": 64, "n": 262144, "p": 1, "r": 8, "salt": "cf891b609508bcbb105fd9147f881d9c9e195e1bbd5817b7185be614015de811"}, "message": ""},
        "checksum": {"function": "sha256", "params": {}, "message": "65b3997a19b966955ccbcbc6ceacb60c8cd0aaddb85d3bc9b19de0d5f4c74bbb"},
        "cipher": {"function": "aes-256-ctr", "params": {"iv": "757fb40f98a9654c92ac2497f32d3e46"}, "message": "1eff6e1449779c95f5d2c99d3eb9d6a9a741fdbb8b0cb5a8cec360a4ebf343e1"}
    },
    "scheme": "leanxmss",
    "chain_id": 1,
    "role": 0,
    "pubkey": "a0269a5e0a6e89aa7d01e5b71fa2d2b1796734a007d57ef201f937965ddd48441e9ab761923d6b4f",
    "vrf_root": "52ab4f181f3a989d155dbe786814ad2be2f74e5321ce908cc2ab1c5df996f3f2dc01c333f8dffd3f",
    "path": "m/5326/3600/1/0/0/0",
    "uuid": "8c5b9f4a-2f0e-4b6d-9a3c-1e7d5f2b8a60",
    "version": 5
}`

	// The pruned validator of the ERC, leaves 0 to 3 and slots 0 to 7.
	prunedKeystore = `{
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
    "pubkey": "e286c0b665d14c236e86e5bb44eecb2d059c40fb31264802dba2ecbe51cb73385e36bc95a8d91b54",
    "vrf_root": "365fafdde7525be731d78ac0bfdafb8cb593515d31a6052319eda46c5613efdb41fd9cb5c8cf4654",
    "path": "",
    "uuid": "3e1f7a92-6c4d-4b8e-b5a1-9d2c0f6e7b34",
    "version": 5
}`
)

func noCheck() error { return nil }

func TestDecrypt(t *testing.T) {
	secret, err := hex.DecodeString("ee1d40066f53bd0d20a88ab57c1280de92664310e9d761cbbdaeca74a4f423ee")
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		keystore string
		secret   []byte
		pruned   bool
	}{
		"pbkdf2": {keystore: pbkdf2Keystore, secret: secret},
		"scrypt": {keystore: scryptKeystore, secret: secret},
		"pruned": {keystore: prunedKeystore, secret: bytes.Repeat([]byte{0x11}, 32), pruned: true},
	} {
		t.Run(name, func(t *testing.T) {
			keystore, err := Parse([]byte(tc.keystore))
			require.NoError(t, err)
			require.Equal(t, tc.pruned, keystore.Pruned())
			got, err := keystore.Decrypt(testPassword, noCheck)
			require.NoError(t, err)
			require.DeepEqual(t, tc.secret, got[:])
		})
	}
}

func TestDecrypt_ChecksumCoversPublicFields(t *testing.T) {
	for name, change := range map[string][2]string{
		"iv":                {"9e52c11a7896584fcb7adced787c1b07", "9e52c11a7896584fcb7adced787c1b06"},
		"vrf root":          {`"vrf_root": "52`, `"vrf_root": "53`},
		"chain id":          {`"chain_id": 1,`, `"chain_id": 2,`},
		"xmss log lifetime": {`"role": 0,`, `"role": 0, "xmss_log_lifetime": 31,`},
		"vrf log lifetime":  {`"role": 0,`, `"role": 0, "vrf_log_lifetime": 31,`},
	} {
		t.Run(name, func(t *testing.T) {
			keystore, err := Parse([]byte(strings.Replace(pbkdf2Keystore, change[0], change[1], 1)))
			require.NoError(t, err)
			_, err = keystore.Decrypt(testPassword, noCheck)
			require.ErrorIs(t, err, ErrInvalidPassword)
		})
	}
}

func TestParse_LogLifetime(t *testing.T) {
	for value, valid := range map[string]bool{
		"32": true, "32.0": true, "3.2e1": true, "0": true, "0e999999999": true, "320000e-4": true,
		"1e999999999": false, "1e-999999999": false, "32e": false,
		"31.9999999999999999": false, "true": false, `"32"`: false, "-1": false, "33": false, "null": false,
	} {
		t.Run(value, func(t *testing.T) {
			keystore, err := Parse([]byte(strings.Replace(pbkdf2Keystore, `"role": 0,`, `"role": 0, "xmss_log_lifetime": `+value+`,`, 1)))
			if !valid {
				require.NotNil(t, err)
				return
			}
			require.NoError(t, err)
			if !strings.HasPrefix(value, "0") {
				_, err = keystore.Decrypt(testPassword, noCheck)
				require.NoError(t, err)
			}
		})
	}
}

func TestParse_RequiredFields(t *testing.T) {
	for name, change := range map[string][2]string{
		"no vrf root":      {`"vrf_root": "52ab4f181f3a989d155dbe786814ad2be2f74e5321ce908cc2ab1c5df996f3f2dc01c333f8dffd3f",`, ""},
		"no chain id":      {`"chain_id": 1,`, ""},
		"no role":          {`"role": 0,`, ""},
		"unknown role":     {`"role": 0,`, `"role": 2,`},
		"builder with vrf": {`"role": 0,`, `"role": 1,`},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(strings.Replace(pbkdf2Keystore, change[0], change[1], 1)))
			require.NotNil(t, err)
		})
	}
}
