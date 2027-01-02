package izarkeys

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/binary"
	"fmt"

	"golang.org/x/crypto/sha3"
)

const (
	masterKeyDomain = "Ethereum PQ seed"
	purpose         = 5326
	coinType        = 3600
	validatorRole   = 0
	generation      = 0
	hardenedOffset  = uint64(1) << 31
	xmssSeedInfo    = "leanXMSS key"
	vrfSeedInfo     = "VRF key"
)

type node struct {
	key       [32]byte
	chainCode [32]byte
}

func newNode(key, data []byte) node {
	h := hmac.New(sha512.New, key)
	h.Write(data)
	sum := h.Sum(nil)
	return node{key: [32]byte(sum[:32]), chainCode: [32]byte(sum[32:])}
}

func (n node) child(index uint64) (node, error) {
	if index >= hardenedOffset {
		return node{}, fmt.Errorf("index %d is not below %d", index, hardenedOffset)
	}
	data := make([]byte, 0, 37)
	data = append(data, 0x00)
	data = append(data, n.key[:]...)
	data = binary.BigEndian.AppendUint32(data, uint32(index+hardenedOffset)) // #nosec G115 -- Checked above.
	return newNode(n.chainCode[:], data), nil
}

// ERC-8517 path m/5326/3600/chain_id/role/account/generation, every level hardened.
func accountSeed(seed []byte, chainID, account uint64) ([32]byte, error) {
	if len(seed) < 16 || len(seed) > 64 {
		return [32]byte{}, fmt.Errorf("seed of %d bytes, want 16 to 64", len(seed))
	}
	if chainID == 0 {
		return [32]byte{}, fmt.Errorf("chain id 0")
	}
	n := newNode([]byte(masterKeyDomain), seed)
	for _, index := range []uint64{purpose, coinType, chainID, validatorRole, account, generation} {
		var err error
		if n, err = n.child(index); err != nil {
			return [32]byte{}, err
		}
	}
	return n.key, nil
}

func expandSeed(account [32]byte, info string) ([32]byte, error) {
	out, err := hkdf.Expand(sha256.New, account[:], info, 32)
	if err != nil {
		return [32]byte{}, err
	}
	return [32]byte(out), nil
}

// Spec: ERC-8519 loading step 5, the first 20 bytes of the SHAKE256 output of leanXMSS key generation
func publicParameter(xmssSeed [32]byte, leaves Range) [20]byte {
	input := make([]byte, 0, 74)
	input = append(input, "leanXMSS\x00\x00\x00\x00"...)
	input = binary.BigEndian.AppendUint32(input, leaves.First)
	input = binary.BigEndian.AppendUint32(input, leaves.Last)
	// The compressed address of the key generation call, type 9 and zero elsewhere.
	address := [22]byte{9: 9}
	input = append(input, address[:]...)
	input = append(input, xmssSeed[:]...)
	var out [20]byte
	sha3.ShakeSum256(out[:], input)
	return out
}
