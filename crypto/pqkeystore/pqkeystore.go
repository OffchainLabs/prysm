// Package pqkeystore implements the post-quantum keystore of ERC-8519: the ERC-2335 keystore, version 5, that encrypts
// the ERC-8517 account seed of a leanXMSS validator or builder under a password.
//
// https://github.com/ethereum/ERCs/blob/master/ERCS/erc-8519.md
package pqkeystore

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"unicode/utf8"

	"github.com/OffchainLabs/prysm/v7/crypto/pqseed"
	"github.com/google/uuid"
	"golang.org/x/crypto/scrypt"
	"golang.org/x/text/unicode/norm"
	leanpq "leanvm.org/go"
)

const (
	Version      = 5                 // Version of a post-quantum keystore.
	Scheme       = "leanxmss"        // Only scheme of a post-quantum keystore: a leanXMSS key and a VRF tree.
	PubkeyLength = 32                // Length of a leanXMSS public key.
	SecretLength = pqseed.SeedLength // Length of the secret of a keystore: the account seed.

	decryptionKeyLength = 64            // Length of the decryption key derived from the password.
	saltLength          = 32            // Length of the KDF salt of a new keystore.
	ivLength            = aes.BlockSize // Length of the AES-256-CTR iv.

	scryptN = 1 << 18 // Cost of scrypt for a new keystore.
	scryptR = 8       // Block size of scrypt for a new keystore.
	scryptP = 1       // Parallelism of scrypt for a new keystore.

	pbkdf2C   = 1 << 18       // Iterations of PBKDF2 for a new keystore.
	pbkdf2PRF = "hmac-sha256" // Only pseudorandom function of PBKDF2.

	kdfScrypt      = "scrypt"      // Function of the scrypt KDF module.
	kdfPBKDF2      = "pbkdf2"      // Function of the PBKDF2 KDF module.
	checksumSHA256 = "sha256"      // Function of the checksum module.
	cipherAES256   = "aes-256-ctr" // Function of the cipher module.
)

const (
	Scrypt KDF = iota // Derives the decryption key with scrypt.
	PBKDF2            // Derives the decryption key with PBKDF2 and HMAC-SHA256.
)

var (
	ErrInvalidPassword = errors.New("invalid password")                           // The password does not match the keystore checksum.
	ErrNotPQKeystore   = errors.New("not a post-quantum keystore")                // The keystore is not a version 5 keystore.
	ErrPubkeyMismatch  = errors.New("the public key does not match the keystore") // The leanXMSS public key of the seed is not `pubkey`.
)

type (
	KDF int // Key derivation function of a new keystore.

	// Keystore is a post-quantum keystore.
	Keystore struct {
		Crypto      Crypto `json:"crypto"`
		Description string `json:"description"`
		Scheme      string `json:"scheme"`
		Pubkey      string `json:"pubkey"`
		Path        string `json:"path"`
		UUID        string `json:"uuid"`
		Version     uint   `json:"version"`
	}

	// Crypto holds the modules of a keystore.
	Crypto struct {
		KDF      Module `json:"kdf"`
		Checksum Module `json:"checksum"`
		Cipher   Module `json:"cipher"`
	}

	// Module is a module of a keystore. Its parameters depend on its function.
	Module struct {
		Function string          `json:"function"`
		Params   json.RawMessage `json:"params"`
		Message  string          `json:"message"`
	}

	// kdfParams are the parameters of the scrypt and PBKDF2 modules.
	kdfParams struct {
		DKLen int    `json:"dklen"`
		Salt  string `json:"salt"`
		N     int    `json:"n,omitempty"`
		R     int    `json:"r,omitempty"`
		P     int    `json:"p,omitempty"`
		C     int    `json:"c,omitempty"`
		PRF   string `json:"prf,omitempty"`
	}

	// cipherParams are the parameters of the cipher module.
	cipherParams struct {
		IV string `json:"iv"`
	}
)

// Parse parses and validates a post-quantum keystore. It does not decrypt it.
// It returns an error wrapping ErrNotPQKeystore if `data` is not a version 5 keystore.
func Parse(data []byte) (*Keystore, error) {
	keystore := &Keystore{}
	if err := json.Unmarshal(data, keystore); err != nil {
		return nil, fmt.Errorf("decode keystore json: %w", err)
	}

	if err := keystore.validate(); err != nil {
		return nil, fmt.Errorf("invalid keystore: %w", err)
	}

	return keystore, nil
}

// New encrypts `accountSeed` under `password` in a new keystore, whose KDF is `kdf`.
// `path` is the ERC-8517 path of the seed, or the empty string if it is unknown.
// It generates the leanXMSS public key of the seed: about a CPU second, spread over all CPUs.
func New(accountSeed [SecretLength]byte, password, path string, kdf KDF) (*Keystore, error) {
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return nil, fmt.Errorf("generate salt: %w", err)
	}

	iv := make([]byte, ivLength)
	if _, err := rand.Read(iv); err != nil {
		return nil, fmt.Errorf("generate iv: %w", err)
	}

	id, err := uuid.NewRandom()
	if err != nil {
		return nil, fmt.Errorf("generate uuid: %w", err)
	}

	crypto, err := encrypt(accountSeed[:], password, kdf, salt, iv)
	if err != nil {
		return nil, fmt.Errorf("encrypt: %w", err)
	}

	pubkey, err := PublicKey(accountSeed)
	if err != nil {
		return nil, fmt.Errorf("public key: %w", err)
	}

	keystore := &Keystore{
		Crypto:  crypto,
		Scheme:  Scheme,
		Pubkey:  hex.EncodeToString(pubkey[:]),
		Path:    path,
		UUID:    id.String(),
		Version: Version,
	}

	if err := keystore.validate(); err != nil {
		return nil, fmt.Errorf("invalid keystore: %w", err)
	}

	return keystore, nil
}

// Decrypt returns the account seed of the keystore, after checking the password.
//
// ERC-8519 requires the leanXMSS public key generated from the seed to be checked against `pubkey` before the seed is
// used. Decrypt does not: generating the key takes about a CPU second. The caller generates it anyway, and checks its
// public key with CheckPubkey.
func (k *Keystore) Decrypt(password string) ([SecretLength]byte, error) {
	if err := k.validate(); err != nil {
		return [SecretLength]byte{}, fmt.Errorf("invalid keystore: %w", err)
	}

	secret, err := Decrypt(k.Crypto, password)
	if err != nil {
		return [SecretLength]byte{}, fmt.Errorf("decrypt: %w", err)
	}

	if len(secret) != SecretLength {
		return [SecretLength]byte{}, fmt.Errorf("the secret is %d bytes, expected %d", len(secret), SecretLength)
	}

	return [SecretLength]byte(secret), nil
}

// CheckPubkey returns an error wrapping ErrPubkeyMismatch if `pubkey`, the leanXMSS public key generated from the
// decrypted account seed, is not the `pubkey` of the keystore.
func (k *Keystore) CheckPubkey(pubkey [PubkeyLength]byte) error {
	expected, err := k.PubkeyBytes()
	if err != nil {
		return fmt.Errorf("pubkey: %w", err)
	}

	if pubkey != expected {
		return fmt.Errorf("%w: got %#x, expected %#x", ErrPubkeyMismatch, pubkey, expected)
	}

	return nil
}

// PubkeyBytes returns the leanXMSS public key of the keystore, as stored in clear. It is not checked against the
// secret: see CheckPubkey.
func (k *Keystore) PubkeyBytes() ([PubkeyLength]byte, error) {
	pubkey, err := hex.DecodeString(k.Pubkey)
	if err != nil {
		return [PubkeyLength]byte{}, fmt.Errorf("decode pubkey: %w", err)
	}

	if len(pubkey) != PubkeyLength {
		return [PubkeyLength]byte{}, fmt.Errorf("pubkey is %d bytes, expected %d", len(pubkey), PubkeyLength)
	}

	return [PubkeyLength]byte(pubkey), nil
}

// PublicKey returns the leanXMSS public key generated from the leanXMSS seed of `accountSeed`.
// It builds the top tree of the key: about a CPU second, spread over all CPUs.
func PublicKey(accountSeed [SecretLength]byte) ([PubkeyLength]byte, error) {
	key, err := leanpq.XmssSecretKeyFromSeed(pqseed.XMSSSeed(accountSeed))
	if err != nil {
		return [PubkeyLength]byte{}, fmt.Errorf("build the leanXMSS key: %w", err)
	}

	defer key.Close()

	pubkey, err := key.PublicKey()
	if err != nil {
		return [PubkeyLength]byte{}, fmt.Errorf("leanXMSS public key: %w", err)
	}

	return pubkey, nil
}

// Encrypt encrypts `secret`, of any length, under `password` with the modules of a post-quantum keystore: a 64-byte
// decryption key derived with `kdf`, AES-256-CTR and a SHA-256 checksum.
func Encrypt(secret []byte, password string, kdf KDF) (Crypto, error) {
	salt := make([]byte, saltLength)
	if _, err := rand.Read(salt); err != nil {
		return Crypto{}, fmt.Errorf("generate salt: %w", err)
	}

	iv := make([]byte, ivLength)
	if _, err := rand.Read(iv); err != nil {
		return Crypto{}, fmt.Errorf("generate iv: %w", err)
	}

	return encrypt(secret, password, kdf, salt, iv)
}

// Decrypt returns the secret that `crypto` encrypts under `password`. It returns an error wrapping
// ErrInvalidPassword if the password does not match the checksum.
func Decrypt(crypto Crypto, password string) ([]byte, error) {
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

	if len(iv) != ivLength {
		return nil, fmt.Errorf("iv is %d bytes, expected %d", len(iv), ivLength)
	}

	decryptionKey, err := deriveDecryptionKey(password, crypto.KDF)
	if err != nil {
		return nil, fmt.Errorf("derive decryption key: %w", err)
	}

	checksum := computeChecksum(decryptionKey, cipherMessage)
	if subtle.ConstantTimeCompare(checksum[:], checksumMessage) != 1 {
		return nil, ErrInvalidPassword
	}

	return applyCipher(decryptionKey, iv, cipherMessage)
}

// validate checks the fields of the keystore that do not need the password.
func (k *Keystore) validate() error {
	if k.Version != Version {
		return fmt.Errorf("%w: version %d, expected %d", ErrNotPQKeystore, k.Version, Version)
	}

	if k.Scheme != Scheme {
		return fmt.Errorf("unknown scheme %q, expected %q", k.Scheme, Scheme)
	}

	if _, err := k.PubkeyBytes(); err != nil {
		return fmt.Errorf("pubkey: %w", err)
	}

	if k.Path != "" {
		if _, err := pqseed.ParsePath(k.Path); err != nil {
			return fmt.Errorf("path: %w", err)
		}
	}

	if k.UUID == "" {
		return errors.New("missing uuid")
	}

	return nil
}

// encrypt encrypts `secret` under `password`, with the KDF `kdf`, the salt `salt` and the iv `iv`.
func encrypt(secret []byte, password string, kdf KDF, salt, iv []byte) (Crypto, error) {
	params := kdfParams{DKLen: decryptionKeyLength, Salt: hex.EncodeToString(salt)}
	function := ""

	switch kdf {
	case Scrypt:
		function = kdfScrypt
		params.N, params.R, params.P = scryptN, scryptR, scryptP
	case PBKDF2:
		function = kdfPBKDF2
		params.C, params.PRF = pbkdf2C, pbkdf2PRF
	default:
		return Crypto{}, fmt.Errorf("unknown KDF %d", kdf)
	}

	encodedKDFParams, err := json.Marshal(params)
	if err != nil {
		return Crypto{}, fmt.Errorf("encode kdf params: %w", err)
	}

	encodedCipherParams, err := json.Marshal(cipherParams{IV: hex.EncodeToString(iv)})
	if err != nil {
		return Crypto{}, fmt.Errorf("encode cipher params: %w", err)
	}

	kdfModule := Module{Function: function, Params: encodedKDFParams}

	decryptionKey, err := deriveDecryptionKey(password, kdfModule)
	if err != nil {
		return Crypto{}, fmt.Errorf("derive decryption key: %w", err)
	}

	cipherMessage, err := applyCipher(decryptionKey, iv, secret)
	if err != nil {
		return Crypto{}, fmt.Errorf("cipher: %w", err)
	}

	checksum := computeChecksum(decryptionKey, cipherMessage)

	return Crypto{
		KDF:      kdfModule,
		Checksum: Module{Function: checksumSHA256, Params: json.RawMessage("{}"), Message: hex.EncodeToString(checksum[:])},
		Cipher:   Module{Function: cipherAES256, Params: encodedCipherParams, Message: hex.EncodeToString(cipherMessage)},
	}, nil
}

// deriveDecryptionKey derives the 64-byte decryption key of `password` with the KDF module `kdf`.
func deriveDecryptionKey(password string, kdf Module) ([]byte, error) {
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

	encodedPassword := encodePassword(password)

	switch kdf.Function {
	case kdfScrypt:
		key, err := scrypt.Key(encodedPassword, salt, params.N, params.R, params.P, decryptionKeyLength)
		if err != nil {
			return nil, fmt.Errorf("scrypt: %w", err)
		}

		return key, nil
	case kdfPBKDF2:
		if params.PRF != pbkdf2PRF {
			return nil, fmt.Errorf("unsupported prf %q", params.PRF)
		}

		if params.C <= 0 {
			return nil, fmt.Errorf("invalid iteration count %d", params.C)
		}

		key, err := pbkdf2.Key(sha256.New, string(encodedPassword), salt, params.C, decryptionKeyLength)
		if err != nil {
			return nil, fmt.Errorf("pbkdf2: %w", err)
		}

		return key, nil
	default:
		return nil, fmt.Errorf("unsupported kdf function %q", kdf.Function)
	}
}

// computeChecksum returns the checksum of `cipherMessage`: SHA-256 of the second half of the decryption key, then
// the cipher message.
func computeChecksum(decryptionKey, cipherMessage []byte) [sha256.Size]byte {
	preImage := make([]byte, 0, decryptionKeyLength/2+len(cipherMessage))
	preImage = append(preImage, decryptionKey[decryptionKeyLength/2:]...)
	preImage = append(preImage, cipherMessage...)

	return sha256.Sum256(preImage)
}

// applyCipher encrypts or decrypts `message` with AES-256-CTR, whose key is the first half of the decryption key.
func applyCipher(decryptionKey, iv, message []byte) ([]byte, error) {
	block, err := aes.NewCipher(decryptionKey[:decryptionKeyLength/2])
	if err != nil {
		return nil, fmt.Errorf("new cipher: %w", err)
	}

	output := make([]byte, len(message))
	cipher.NewCTR(block, iv).XORKeyStream(output, message)

	return output, nil
}

// encodePassword encodes `password` as ERC-2335 specifies: NFKD normalization, then without the C0, Delete and C1
// control codes, in UTF-8.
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
