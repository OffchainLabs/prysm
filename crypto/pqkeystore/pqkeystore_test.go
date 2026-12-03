package pqkeystore

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/OffchainLabs/prysm/v7/crypto/pqseed"
	"github.com/OffchainLabs/prysm/v7/testing/require"
)

const (
	testPassword        = "𝔱𝔢𝔰𝔱𝔭𝔞𝔰𝔰𝔴𝔬𝔯𝔡🔑"                                                    // Password of the ERC-8519 test vectors.
	testEncodedPassword = "7465737470617373776f7264f09f9491"                                 // Encoded password of the ERC-8519 test vectors.
	testSecret          = "78897286a417216b2c8fed7023496767bff03e25ce194c3c8123ab1a93feaed1" // Account seed of ERC-8517 test case 0.
	testXMSSSeed        = "aa81fb7ad2abaadad451a643181480e0c96b3edbfd71a09aea5fe5032072227e" // leanXMSS seed of ERC-8517 test case 0.
	testPubkey          = "9023e9124c4c6a0af5f47af8c4d042dcb93c2341654d727c3d8ec48199d05b04" // leanXMSS public key of the test vectors.
	testPath            = "m/5326/3600/1/0/0"                                                // Path of ERC-8517 test case 0.
)

// testVectors are the files of the test vectors of ERC-8519.
var testVectors = []string{"scrypt.json", "pbkdf2.json"}

func TestParse(t *testing.T) {
	for _, name := range testVectors {
		t.Run(name, func(t *testing.T) {
			keystore, err := Parse(readTestVector(t, name))
			require.NoError(t, err)
			require.Equal(t, testPubkey, keystore.Pubkey)
			require.Equal(t, testPath, keystore.Path)
			require.Equal(t, Scheme, keystore.Scheme)
		})
	}

	t.Run("unknown path", func(t *testing.T) {
		keystore, err := Parse(modifyTestVector(t, "path", ""))
		require.NoError(t, err)
		require.Equal(t, "", keystore.Path)
	})

	t.Run("older ERC-8517 draft path", func(t *testing.T) {
		_, err := Parse(modifyTestVector(t, "path", "m/5326/3600/0"))
		require.ErrorIs(t, err, pqseed.ErrInvalidPath)
	})

	t.Run("ERC-2334 path", func(t *testing.T) {
		_, err := Parse(modifyTestVector(t, "path", "m/12381/3600/0/0/0"))
		require.ErrorIs(t, err, pqseed.ErrInvalidPath)
	})

	t.Run("version 4", func(t *testing.T) {
		_, err := Parse(modifyTestVector(t, "version", 4))
		require.ErrorIs(t, err, ErrNotPQKeystore)
	})

	t.Run("unknown scheme", func(t *testing.T) {
		_, err := Parse(modifyTestVector(t, "scheme", "other"))
		require.ErrorContains(t, "unknown scheme", err)
	})

	t.Run("BLS pubkey", func(t *testing.T) {
		_, err := Parse(modifyTestVector(t, "pubkey", hex.EncodeToString(make([]byte, 48))))
		require.ErrorContains(t, "pubkey is 48 bytes", err)
	})

	t.Run("missing uuid", func(t *testing.T) {
		_, err := Parse(modifyTestVector(t, "uuid", ""))
		require.ErrorContains(t, "missing uuid", err)
	})

	t.Run("not json", func(t *testing.T) {
		_, err := Parse([]byte("not json"))
		require.ErrorContains(t, "decode keystore json", err)
	})
}

func TestNew(t *testing.T) {
	accountSeed := [SecretLength]byte(decodeHex(t, testSecret))

	for _, kdf := range []KDF{Scrypt, PBKDF2} {
		t.Run(map[KDF]string{Scrypt: "scrypt", PBKDF2: "pbkdf2"}[kdf], func(t *testing.T) {
			keystore, err := New(accountSeed, testPassword, testPath, kdf)
			require.NoError(t, err)
			require.Equal(t, testPubkey, keystore.Pubkey)
			require.Equal(t, testPath, keystore.Path)

			encoded, err := json.Marshal(keystore)
			require.NoError(t, err)

			parsed, err := Parse(encoded)
			require.NoError(t, err)

			decrypted, err := parsed.Decrypt(testPassword)
			require.NoError(t, err)
			require.Equal(t, accountSeed, decrypted)
		})
	}

	t.Run("invalid path", func(t *testing.T) {
		_, err := New(accountSeed, testPassword, "m/5326/3600/0", PBKDF2)
		require.ErrorIs(t, err, pqseed.ErrInvalidPath)
	})
}

func TestKeystore_Decrypt(t *testing.T) {
	for _, name := range testVectors {
		t.Run(name, func(t *testing.T) {
			keystore, err := Parse(readTestVector(t, name))
			require.NoError(t, err)

			accountSeed, err := keystore.Decrypt(testPassword)
			require.NoError(t, err)
			require.Equal(t, testSecret, hex.EncodeToString(accountSeed[:]))
		})
	}

	t.Run("wrong password", func(t *testing.T) {
		keystore, err := Parse(readTestVector(t, "pbkdf2.json"))
		require.NoError(t, err)

		_, err = keystore.Decrypt(testPassword + "x")
		require.ErrorIs(t, err, ErrInvalidPassword)
	})

	t.Run("modified ciphertext", func(t *testing.T) {
		keystore, err := Parse(readTestVector(t, "pbkdf2.json"))
		require.NoError(t, err)

		message := decodeHex(t, keystore.Crypto.Cipher.Message)
		message[0] ^= 1
		keystore.Crypto.Cipher.Message = hex.EncodeToString(message)

		_, err = keystore.Decrypt(testPassword)
		require.ErrorIs(t, err, ErrInvalidPassword)
	})

	t.Run("AES-128", func(t *testing.T) {
		keystore, err := Parse(readTestVector(t, "pbkdf2.json"))
		require.NoError(t, err)

		keystore.Crypto.Cipher.Function = "aes-128-ctr"
		_, err = keystore.Decrypt(testPassword)
		require.ErrorContains(t, "unsupported cipher function", err)
	})
}

func TestKeystore_CheckPubkey(t *testing.T) {
	keystore, err := Parse(readTestVector(t, "pbkdf2.json"))
	require.NoError(t, err)

	t.Run("public key of the decrypted seed", func(t *testing.T) {
		accountSeed, err := keystore.Decrypt(testPassword)
		require.NoError(t, err)

		pubkey, err := PublicKey(accountSeed)
		require.NoError(t, err)
		require.NoError(t, keystore.CheckPubkey(pubkey))
	})

	t.Run("other public key", func(t *testing.T) {
		require.ErrorIs(t, keystore.CheckPubkey([PubkeyLength]byte{}), ErrPubkeyMismatch)
	})
}

func TestKeystore_PubkeyBytes(t *testing.T) {
	t.Run("valid", func(t *testing.T) {
		keystore := &Keystore{Pubkey: testPubkey}
		pubkey, err := keystore.PubkeyBytes()
		require.NoError(t, err)
		require.Equal(t, testPubkey, hex.EncodeToString(pubkey[:]))
	})

	t.Run("not hex", func(t *testing.T) {
		keystore := &Keystore{Pubkey: "zz"}
		_, err := keystore.PubkeyBytes()
		require.ErrorContains(t, "decode pubkey", err)
	})
}

func TestPublicKey(t *testing.T) {
	accountSeed := [SecretLength]byte(decodeHex(t, testSecret))

	xmssSeed := pqseed.XMSSSeed(accountSeed)
	require.Equal(t, testXMSSSeed, hex.EncodeToString(xmssSeed[:]))

	pubkey, err := PublicKey(accountSeed)
	require.NoError(t, err)
	require.Equal(t, testPubkey, hex.EncodeToString(pubkey[:]))
}

func TestEncrypt(t *testing.T) {
	t.Run("round trip of a long secret", func(t *testing.T) {
		secret := []byte("a secret longer than one AES block, and than 32 bytes")

		crypto, err := Encrypt(secret, testPassword, PBKDF2)
		require.NoError(t, err)

		decrypted, err := Decrypt(crypto, testPassword)
		require.NoError(t, err)
		require.DeepEqual(t, secret, decrypted)
	})

	t.Run("unknown KDF", func(t *testing.T) {
		_, err := Encrypt([]byte{1}, testPassword, KDF(42))
		require.ErrorContains(t, "unknown KDF", err)
	})
}

func TestDecrypt(t *testing.T) {
	keystore, err := Parse(readTestVector(t, "pbkdf2.json"))
	require.NoError(t, err)

	t.Run("valid", func(t *testing.T) {
		secret, err := Decrypt(keystore.Crypto, testPassword)
		require.NoError(t, err)
		require.Equal(t, testSecret, hex.EncodeToString(secret))
	})

	t.Run("dklen 32", func(t *testing.T) {
		crypto := keystore.Crypto
		crypto.KDF.Params = json.RawMessage(`{"dklen":32,"c":262144,"prf":"hmac-sha256","salt":"00"}`)

		_, err := Decrypt(crypto, testPassword)
		require.ErrorContains(t, "dklen is 32", err)
	})

	t.Run("unknown kdf", func(t *testing.T) {
		crypto := keystore.Crypto
		crypto.KDF.Function = "argon2"

		_, err := Decrypt(crypto, testPassword)
		require.ErrorContains(t, "unsupported kdf function", err)
	})
}

func TestEncryptWithSaltAndIV(t *testing.T) {
	for _, name := range testVectors {
		t.Run(name, func(t *testing.T) {
			expected, err := Parse(readTestVector(t, name))
			require.NoError(t, err)

			params := kdfParams{}
			require.NoError(t, json.Unmarshal(expected.Crypto.KDF.Params, &params))

			ivParams := cipherParams{}
			require.NoError(t, json.Unmarshal(expected.Crypto.Cipher.Params, &ivParams))

			kdf := map[string]KDF{kdfScrypt: Scrypt, kdfPBKDF2: PBKDF2}[expected.Crypto.KDF.Function]
			crypto, err := encrypt(decodeHex(t, testSecret), testPassword, kdf, decodeHex(t, params.Salt), decodeHex(t, ivParams.IV))
			require.NoError(t, err)

			require.Equal(t, expected.Crypto.Cipher.Message, crypto.Cipher.Message)
			require.Equal(t, expected.Crypto.Checksum.Message, crypto.Checksum.Message)
			requireJSONEqual(t, expected.Crypto.KDF.Params, crypto.KDF.Params)
			requireJSONEqual(t, expected.Crypto.Cipher.Params, crypto.Cipher.Params)
		})
	}
}

func TestEncodePassword(t *testing.T) {
	t.Run("ERC test password", func(t *testing.T) {
		require.Equal(t, testEncodedPassword, hex.EncodeToString(encodePassword(testPassword)))
	})

	t.Run("control codes", func(t *testing.T) {
		require.Equal(t, "ab", string(encodePassword("a\x00\n\x7f\u0085b")))
	})
}

// readTestVector returns the content of the test vector file `name`.
func readTestVector(t *testing.T, name string) []byte {
	data, err := os.ReadFile(filepath.Join("testdata", name)) // #nosec G304 -- Test data.
	require.NoError(t, err)

	return data
}

// modifyTestVector returns the scrypt test vector with the field `field` set to `value`.
func modifyTestVector(t *testing.T, field string, value any) []byte {
	keystore := make(map[string]any)
	require.NoError(t, json.Unmarshal(readTestVector(t, "scrypt.json"), &keystore))

	keystore[field] = value

	data, err := json.Marshal(keystore)
	require.NoError(t, err)

	return data
}

// requireJSONEqual checks that the JSON documents `expected` and `actual` hold the same values.
func requireJSONEqual(t *testing.T, expected, actual json.RawMessage) {
	var expectedValue, actualValue any
	require.NoError(t, json.Unmarshal(expected, &expectedValue))
	require.NoError(t, json.Unmarshal(actual, &actualValue))
	require.DeepEqual(t, expectedValue, actualValue)
}

// decodeHex decodes the hexadecimal string `s`.
func decodeHex(t *testing.T, s string) []byte {
	decoded, err := hex.DecodeString(s)
	require.NoError(t, err)

	return decoded
}
