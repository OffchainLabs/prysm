// Package pqkeystore reads the post-quantum keystore of ERC-8519, which encrypts an ERC-8517 account seed under a password.
package pqkeystore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"golang.org/x/crypto/scrypt"
	"golang.org/x/text/unicode/norm"
)

const (
	Version      = 5
	Scheme       = "leanxmss"
	SecretLength = 32

	decryptionKeyLength = 64
	pbkdf2PRF           = "hmac-sha256"
	kdfScrypt           = "scrypt"
	kdfPBKDF2           = "pbkdf2"
	checksumSHA256      = "sha256"
	cipherAES256        = "aes-256-ctr"
)

var (
	ErrInvalidPassword = errors.New("invalid password")
	ErrNotPQKeystore   = errors.New("not a post-quantum keystore")
)

type (
	Keystore struct {
		Crypto      Crypto `json:"crypto"`
		Description string `json:"description"`
		Scheme      string `json:"scheme"`
		Pubkey      string `json:"pubkey"`
		Path        string `json:"path"`
		UUID        string `json:"uuid"`
		Version     uint   `json:"version"`
	}

	Crypto struct {
		KDF      Module `json:"kdf"`
		Checksum Module `json:"checksum"`
		Cipher   Module `json:"cipher"`
	}

	Module struct {
		Function string          `json:"function"`
		Params   json.RawMessage `json:"params"`
		Message  string          `json:"message"`
	}

	kdfParams struct {
		DKLen int    `json:"dklen"`
		Salt  string `json:"salt"`
		N     int    `json:"n,omitempty"`
		R     int    `json:"r,omitempty"`
		P     int    `json:"p,omitempty"`
		C     int    `json:"c,omitempty"`
		PRF   string `json:"prf,omitempty"`
	}

	cipherParams struct {
		IV string `json:"iv"`
	}
)

func Parse(data []byte) (*Keystore, error) {
	keystore := &Keystore{}
	if err := json.Unmarshal(data, keystore); err != nil {
		return nil, fmt.Errorf("decode keystore json: %w", err)
	}
	if keystore.Version != Version {
		return nil, fmt.Errorf("%w: version %d, expected %d", ErrNotPQKeystore, keystore.Version, Version)
	}
	if keystore.Scheme != Scheme {
		return nil, fmt.Errorf("unknown scheme %q, expected %q", keystore.Scheme, Scheme)
	}
	if _, err := keystore.PubkeyBytes(); err != nil {
		return nil, fmt.Errorf("pubkey: %w", err)
	}
	return keystore, nil
}

// The caller must check the public key of the key it builds from the seed against PubkeyBytes, as ERC-8519 requires.
func (k *Keystore) Decrypt(password string) ([SecretLength]byte, error) {
	secret, err := decrypt(k.Crypto, password)
	if err != nil {
		return [SecretLength]byte{}, err
	}
	if len(secret) != SecretLength {
		return [SecretLength]byte{}, fmt.Errorf("the secret is %d bytes, expected %d", len(secret), SecretLength)
	}
	return [SecretLength]byte(secret), nil
}

// ERC-8519 still says 32 bytes, the leanVM 0.24 key is 40.
func (k *Keystore) PubkeyBytes() ([fieldparams.XMSSPubkeyLength]byte, error) {
	pubkey, err := hex.DecodeString(k.Pubkey)
	if err != nil {
		return [fieldparams.XMSSPubkeyLength]byte{}, fmt.Errorf("decode pubkey: %w", err)
	}
	if len(pubkey) != fieldparams.XMSSPubkeyLength {
		return [fieldparams.XMSSPubkeyLength]byte{}, fmt.Errorf("pubkey is %d bytes, expected %d", len(pubkey), fieldparams.XMSSPubkeyLength)
	}
	return [fieldparams.XMSSPubkeyLength]byte(pubkey), nil
}

func decrypt(crypto Crypto, password string) ([]byte, error) {
	if crypto.Checksum.Function != checksumSHA256 {
		return nil, fmt.Errorf("unsupported checksum function %q", crypto.Checksum.Function)
	}
	if crypto.Cipher.Function != cipherAES256 {
		return nil, fmt.Errorf("unsupported cipher function %q", crypto.Cipher.Function)
	}

	cipherMessage, err := hex.DecodeString(crypto.Cipher.Message)
	if err != nil {
		return nil, fmt.Errorf("decode cipher message: %w", err)
	}
	checksumMessage, err := hex.DecodeString(crypto.Checksum.Message)
	if err != nil {
		return nil, fmt.Errorf("decode checksum message: %w", err)
	}

	params := cipherParams{}
	if err := json.Unmarshal(crypto.Cipher.Params, &params); err != nil {
		return nil, fmt.Errorf("decode cipher params: %w", err)
	}
	iv, err := hex.DecodeString(params.IV)
	if err != nil {
		return nil, fmt.Errorf("decode iv: %w", err)
	}
	if len(iv) != aes.BlockSize {
		return nil, fmt.Errorf("iv is %d bytes, expected %d", len(iv), aes.BlockSize)
	}

	key, err := decryptionKey(password, crypto.KDF)
	if err != nil {
		return nil, fmt.Errorf("derive decryption key: %w", err)
	}

	// The checksum covers the second half of the key, the cipher uses the first.
	checksum := sha256.Sum256(append(append([]byte{}, key[decryptionKeyLength/2:]...), cipherMessage...))
	if subtle.ConstantTimeCompare(checksum[:], checksumMessage) != 1 {
		return nil, ErrInvalidPassword
	}

	block, err := aes.NewCipher(key[:decryptionKeyLength/2])
	if err != nil {
		return nil, fmt.Errorf("new cipher: %w", err)
	}
	secret := make([]byte, len(cipherMessage))
	cipher.NewCTR(block, iv).XORKeyStream(secret, cipherMessage)
	return secret, nil
}

func decryptionKey(password string, kdf Module) ([]byte, error) {
	params := kdfParams{}
	if err := json.Unmarshal(kdf.Params, &params); err != nil {
		return nil, fmt.Errorf("decode kdf params: %w", err)
	}
	if params.DKLen != decryptionKeyLength {
		return nil, fmt.Errorf("dklen is %d, expected %d", params.DKLen, decryptionKeyLength)
	}
	salt, err := hex.DecodeString(params.Salt)
	if err != nil {
		return nil, fmt.Errorf("decode salt: %w", err)
	}

	encoded := encodePassword(password)

	switch kdf.Function {
	case kdfScrypt:
		return scrypt.Key(encoded, salt, params.N, params.R, params.P, decryptionKeyLength)
	case kdfPBKDF2:
		if params.PRF != pbkdf2PRF {
			return nil, fmt.Errorf("unsupported prf %q", params.PRF)
		}
		if params.C <= 0 {
			return nil, fmt.Errorf("invalid iteration count %d", params.C)
		}
		return pbkdf2.Key(sha256.New, string(encoded), salt, params.C, decryptionKeyLength)
	default:
		return nil, fmt.Errorf("unsupported kdf function %q", kdf.Function)
	}
}

// ERC-2335 password encoding, NFKD then without the C0, Delete and C1 control codes.
func encodePassword(password string) []byte {
	normalized := norm.NFKD.String(password)
	encoded := make([]byte, 0, len(normalized))
	for _, r := range normalized {
		if r <= 0x1f || (r >= 0x7f && r <= 0x9f) {
			continue
		}
		encoded = utf8.AppendRune(encoded, r)
	}
	return encoded
}
