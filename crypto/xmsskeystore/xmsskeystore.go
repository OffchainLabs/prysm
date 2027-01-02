// Package xmsskeystore reads the ERC-8519 keystore, which encrypts an ERC-8517 account seed under a password.
package xmsskeystore

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strconv"
	"strings"
	"unicode/utf8"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"golang.org/x/crypto/scrypt"
	"golang.org/x/text/unicode/norm"
)

const (
	Version         = 5
	Scheme          = "leanxmss"
	SecretLength    = 32
	RoleValidator   = 0
	RoleBuilder     = 1
	FullLogLifetime = 32

	decryptionKeyLength    = 64
	maxLogLifetimeExponent = 64
	pbkdf2PRF              = "hmac-sha256"
	kdfScrypt              = "scrypt"
	kdfPBKDF2              = "pbkdf2"
	checksumSHA256         = "sha256"
	cipherAES256           = "aes-256-ctr"
)

var (
	ErrInvalidPassword = errors.New("wrong password or modified keystore")
	ErrNotXMSSKeystore = errors.New("not an ERC-8519 keystore")
)

type (
	Keystore struct {
		Crypto      Crypto `json:"crypto"`
		Description string `json:"description"`
		Scheme      string `json:"scheme"`
		ChainID     uint64 `json:"chain_id"`
		Role        *uint  `json:"role"`
		Pubkey      string `json:"pubkey"`
		VRFRoot     string `json:"vrf_root"`
		Path        string `json:"path"`
		UUID        string `json:"uuid"`
		Version     uint   `json:"version"`

		RawXMSSLogLifetime json.RawMessage `json:"xmss_log_lifetime"`
		RawVRFLogLifetime  json.RawMessage `json:"vrf_log_lifetime"`

		XMSSLogLifetime uint32 `json:"-"`
		VRFLogLifetime  uint32 `json:"-"`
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
		return nil, fmt.Errorf("%w: version %d, expected %d", ErrNotXMSSKeystore, keystore.Version, Version)
	}
	if keystore.Scheme != Scheme {
		return nil, fmt.Errorf("unknown scheme %q, expected %q", keystore.Scheme, Scheme)
	}
	if _, err := keystore.PubkeyBytes(); err != nil {
		return nil, fmt.Errorf("pubkey: %w", err)
	}
	if keystore.ChainID == 0 || keystore.ChainID >= 1<<31 {
		return nil, fmt.Errorf("chain_id %d is not from 1 to 2^31-1", keystore.ChainID)
	}
	if keystore.Role == nil || *keystore.Role > RoleBuilder {
		return nil, errors.New("role is neither 0 nor 1")
	}
	var err error
	if keystore.XMSSLogLifetime, err = logLifetime(keystore.RawXMSSLogLifetime); err != nil {
		return nil, fmt.Errorf("xmss_log_lifetime: %w", err)
	}
	if *keystore.Role == RoleBuilder {
		if keystore.VRFRoot != "" || keystore.RawVRFLogLifetime != nil {
			return nil, errors.New("a builder keystore has no vrf_root and no vrf_log_lifetime")
		}
		return keystore, nil
	}
	if keystore.VRFLogLifetime, err = logLifetime(keystore.RawVRFLogLifetime); err != nil {
		return nil, fmt.Errorf("vrf_log_lifetime: %w", err)
	}
	if _, err := keystore.VRFRootBytes(); err != nil {
		return nil, fmt.Errorf("vrf_root: %w", err)
	}
	return keystore, nil
}

// ERC-8519 takes any JSON number whose exact value is an integer from 0 to 32, so 3.2e1 passes and "32" does not.
func logLifetime(raw json.RawMessage) (uint32, error) {
	if raw == nil {
		return FullLogLifetime, nil
	}
	text := string(bytes.TrimSpace(raw))
	if text == "" || (text[0] != '-' && (text[0] < '0' || text[0] > '9')) {
		return 0, fmt.Errorf("%s is not a number", text)
	}
	// big.Rat expands the exponent in full, so a keystore could ask for gigabytes.
	if mantissa, exponent, ok := strings.Cut(strings.ToLower(text), "e"); ok {
		if e, err := strconv.Atoi(exponent); err != nil || e < -maxLogLifetimeExponent || e > maxLogLifetimeExponent {
			if strings.Trim(mantissa, "-0.") != "" {
				return 0, fmt.Errorf("%s is not an integer from 0 to %d", text, FullLogLifetime)
			}
			return 0, nil
		}
	}
	value, ok := new(big.Rat).SetString(text) // #nosec G113 -- The exponent is bounded above.
	if !ok || !value.IsInt() || value.Sign() < 0 || value.Num().Cmp(big.NewInt(FullLogLifetime)) > 0 {
		return 0, fmt.Errorf("%s is not an integer from 0 to %d", text, FullLogLifetime)
	}
	return uint32(value.Num().Uint64()), nil // #nosec G115 -- Checked above.
}

func (k *Keystore) Pruned() bool {
	return k.XMSSLogLifetime != FullLogLifetime || (*k.Role == RoleValidator && k.VRFLogLifetime != FullLogLifetime)
}

func (k *Keystore) VRFRootBytes() ([fieldparams.VRFNodeLength]byte, error) {
	root, err := hex.DecodeString(k.VRFRoot)
	if err != nil {
		return [fieldparams.VRFNodeLength]byte{}, fmt.Errorf("decode vrf_root: %w", err)
	}
	if len(root) != fieldparams.VRFNodeLength {
		return [fieldparams.VRFNodeLength]byte{}, fmt.Errorf("vrf_root is %d bytes, expected %d", len(root), fieldparams.VRFNodeLength)
	}
	return [fieldparams.VRFNodeLength]byte(root), nil
}

// Spec: ERC-8519 password verification, the public fields after the cipher message
func (k *Keystore) checksumContext() ([]byte, error) {
	context, err := hex.DecodeString(k.Pubkey)
	if err != nil {
		return nil, err
	}
	if *k.Role == RoleValidator {
		root, err := hex.DecodeString(k.VRFRoot)
		if err != nil {
			return nil, err
		}
		context = append(context, root...)
	}
	context = binary.BigEndian.AppendUint32(context, uint32(k.ChainID)) // #nosec G115 -- Parse bounds the chain id.
	context = binary.BigEndian.AppendUint32(context, uint32(*k.Role))   // #nosec G115 -- Parse bounds the role.
	context = binary.BigEndian.AppendUint32(context, k.XMSSLogLifetime)
	if *k.Role == RoleValidator {
		context = binary.BigEndian.AppendUint32(context, k.VRFLogLifetime)
	}
	return context, nil
}

// ERC-8519 loading runs `check` after the password verifies and before the seed is decrypted.
func (k *Keystore) Decrypt(password string, check func() error) ([SecretLength]byte, error) {
	context, err := k.checksumContext()
	if err != nil {
		return [SecretLength]byte{}, err
	}
	secret, err := decrypt(k.Crypto, password, context, check)
	if err != nil {
		return [SecretLength]byte{}, err
	}
	if len(secret) != SecretLength {
		return [SecretLength]byte{}, fmt.Errorf("the secret is %d bytes, expected %d", len(secret), SecretLength)
	}
	return [SecretLength]byte(secret), nil
}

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

func decrypt(crypto Crypto, password string, context []byte, check func() error) ([]byte, error) {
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
	checksum := sha256.Sum256(bytes.Join([][]byte{key[decryptionKeyLength/2:], iv, cipherMessage, context}, nil))
	if subtle.ConstantTimeCompare(checksum[:], checksumMessage) != 1 {
		return nil, ErrInvalidPassword
	}
	if err := check(); err != nil {
		return nil, err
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
