// Package pqseed derives the post-quantum seeds of an Ethereum validator or builder, as ERC-8517 specifies.
//
// A tree of nodes is built from a seed, usually the BIP-39 seed of a mnemonic, with hardened-only HMAC-SHA512
// derivation under its own master key domain. The key of the node at path `m/5326/3600/<chain_id>/<role>/<account>` is
// the account seed of one validator or builder on one network. The leanXMSS seed and the VRF seed are expanded from it
// with HKDF-SHA256.
//
// https://github.com/ethereum/ERCs/blob/master/ERCS/erc-8517.md
package pqseed

import (
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	PQPurpose  = 5326 // Purpose level of an account path.
	CoinType   = 3600 // Coin type level of an account path.
	SeedLength = 32   // Length of an account seed, a leanXMSS seed and a VRF seed.

	RoleValidator Role = 0 // Role of a validator.
	RoleBuilder   Role = 1 // Role of a builder. A builder has no VRF seed.

	minSeedLength  = 16      // Minimum length of the root seed.
	maxSeedLength  = 64      // Maximum length of the root seed.
	hardenedOffset = 1 << 31 // Offset of the hardened child indices, and bound of every index of a path.
	pathPrefix     = "m"     // First element of a path: the master node.

	masterKeyDomain = "Ethereum PQ seed" // HMAC key of the master node.
	xmssSeedInfo    = "leanXMSS key"     // HKDF info of the leanXMSS seed.
	vrfSeedInfo     = "VRF key"          // HKDF info of the VRF seed.
)

var (
	ErrInvalidSeedLength = errors.New("the seed must be 16 to 64 bytes long")        // The root seed is not 16 to 64 bytes long.
	ErrInvalidChainID    = errors.New("the chain ID must be at least 1, below 2^31") // The chain ID is 0 or not below 2^31.
	ErrInvalidRole       = errors.New("unsupported role")                            // The role is neither a validator nor a builder.
	ErrInvalidAccount    = errors.New("the account must be below 2^31")              // The account is not below 2^31.
	ErrInvalidPath       = errors.New("invalid account path")                        // The path is not an account path.
)

type (
	// Role is the role of an account: a validator or a builder.
	Role uint32

	// AccountPath is the path `m/5326/3600/<chain_id>/<role>/<account>` of an account seed.
	AccountPath struct {
		ChainID uint32 // DEPOSIT_CHAIN_ID of the network of the account.
		Role    Role   // Role of the account.
		Account uint32 // Index of the account among those of its network and role.
	}

	// node is a node of the derivation tree.
	node struct {
		key       [SeedLength]byte
		chainCode [SeedLength]byte
	}
)

// AccountSeed returns the account seed at `path` of the tree of `seed`. `seed` is usually the 64-byte BIP-39 seed of a
// mnemonic.
func AccountSeed(seed []byte, path AccountPath) ([SeedLength]byte, error) {
	if err := path.validate(); err != nil {
		return [SeedLength]byte{}, fmt.Errorf("path: %w", err)
	}

	current, err := masterNode(seed)
	if err != nil {
		return [SeedLength]byte{}, fmt.Errorf("master node: %w", err)
	}

	for _, index := range path.indices() {
		current = current.child(index)
	}

	return current.key, nil
}

// XMSSSeed returns the leanXMSS seed expanded from `accountSeed`.
func XMSSSeed(accountSeed [SeedLength]byte) [SeedLength]byte {
	return expand(accountSeed, xmssSeedInfo)
}

// VRFSeed returns the VRF seed expanded from `accountSeed`. Only validators have one.
func VRFSeed(accountSeed [SeedLength]byte) [SeedLength]byte {
	return expand(accountSeed, vrfSeedInfo)
}

// ParsePath parses `path`, written as `m/5326/3600/<chain_id>/<role>/<account>` in decimal. It refuses any other
// path, a chain ID, role or account out of range, and a path not written in its canonical form, for example with
// leading zeros.
func ParsePath(path string) (AccountPath, error) {
	elements := strings.Split(path, "/")
	if len(elements) != 6 || elements[0] != pathPrefix {
		return AccountPath{}, fmt.Errorf("%w: %q is not m/%d/%d/<chain_id>/<role>/<account>", ErrInvalidPath, path, PQPurpose, CoinType)
	}

	indices := make([]uint32, 0, len(elements)-1)
	for _, element := range elements[1:] {
		index, err := strconv.ParseUint(element, 10, 32)
		if err != nil {
			return AccountPath{}, fmt.Errorf("%w: %q: %w", ErrInvalidPath, path, err)
		}

		indices = append(indices, uint32(index))
	}

	if indices[0] != PQPurpose || indices[1] != CoinType {
		return AccountPath{}, fmt.Errorf("%w: %q is not m/%d/%d/<chain_id>/<role>/<account>", ErrInvalidPath, path, PQPurpose, CoinType)
	}

	parsed := AccountPath{ChainID: indices[2], Role: Role(indices[3]), Account: indices[4]}
	if err := parsed.validate(); err != nil {
		return AccountPath{}, fmt.Errorf("%w: %q: %w", ErrInvalidPath, path, err)
	}

	if parsed.String() != path {
		return AccountPath{}, fmt.Errorf("%w: %q is not written as %q", ErrInvalidPath, path, parsed.String())
	}

	return parsed, nil
}

// String returns the path, for example `m/5326/3600/1/0/0` for the validator of account 0 on mainnet.
func (p AccountPath) String() string {
	return fmt.Sprintf("%s/%d/%d/%d/%d/%d", pathPrefix, PQPurpose, CoinType, p.ChainID, p.Role, p.Account)
}

// validate checks that the chain ID, the role and the account of the path are in range.
func (p AccountPath) validate() error {
	if p.ChainID == 0 || p.ChainID >= hardenedOffset {
		return fmt.Errorf("%w: got %d", ErrInvalidChainID, p.ChainID)
	}

	if p.Role != RoleValidator && p.Role != RoleBuilder {
		return fmt.Errorf("%w: got %d", ErrInvalidRole, p.Role)
	}

	if p.Account >= hardenedOffset {
		return fmt.Errorf("%w: got %d", ErrInvalidAccount, p.Account)
	}

	return nil
}

// indices returns the child indices of the path, from the master node down.
func (p AccountPath) indices() []uint32 {
	return []uint32{PQPurpose, CoinType, p.ChainID, uint32(p.Role), p.Account}
}

// masterNode returns the master node of the tree of `seed`.
func masterNode(seed []byte) (node, error) {
	if len(seed) < minSeedLength || len(seed) > maxSeedLength {
		return node{}, fmt.Errorf("%w: got %d bytes", ErrInvalidSeedLength, len(seed))
	}

	return newNode([]byte(masterKeyDomain), seed), nil
}

// child returns the hardened child of index `index` of the node. `index` is below 2^31.
func (n node) child(index uint32) node {
	data := make([]byte, 0, 1+SeedLength+4)
	data = append(data, 0)
	data = append(data, n.key[:]...)
	data = binary.BigEndian.AppendUint32(data, index+hardenedOffset)

	return newNode(n.chainCode[:], data)
}

// newNode returns the node whose key and chain code are the two halves of HMAC-SHA512(`key`, `data`).
func newNode(key, data []byte) node {
	mac := hmac.New(sha512.New, key)
	mac.Write(data)
	digest := mac.Sum(nil)

	return node{
		key:       [SeedLength]byte(digest[:SeedLength]),
		chainCode: [SeedLength]byte(digest[SeedLength:]),
	}
}

// expand returns the 32 bytes of HKDF-Expand with SHA-256 of `accountSeed` and `info`.
// 32 bytes are one SHA-256 block: HKDF-Expand is then T(1) = HMAC-SHA256(`accountSeed`, `info` || 0x01).
func expand(accountSeed [SeedLength]byte, info string) [SeedLength]byte {
	mac := hmac.New(sha256.New, accountSeed[:])
	mac.Write([]byte(info))
	mac.Write([]byte{1})

	return [SeedLength]byte(mac.Sum(nil))
}
