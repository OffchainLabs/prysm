package pqkeys

import (
	"github.com/OffchainLabs/prysm/v7/crypto/hash"
)

const (
	xmssAddressSize     = 16 // Address of a leanXMSS hash call: [lo:4 | hi:3 | type + 32*step:1 | zero:8].
	xmssParameterTweak  = 5  // Type of the address the public parameter is derived under.
	xmssAddressTypeByte = 7  // Byte of the address holding its type.
)

// xmssSchemeSeedTag is hashed before the seed of a leanXMSS key, to derive the seed of all its secrets.
var xmssSchemeSeedTag = []byte("leanXMSS")

// seedPublicParam returns the public parameter of the leanXMSS key of `seed`: the last `xmssPublicParamSize` bytes of
// its public key. It costs two hashes, where the whole public key needs the top tree, and tells which public key a
// seed may have out of known ones. leanVM does not expose it: this follows the reference implementation, where
// the scheme seed is `Keccak256("leanXMSS" || seed)` and the public parameter is the first bytes of
// `Keccak256(zero parameter || parameter address || scheme seed)`.
func seedPublicParam(seed [32]byte) [xmssPublicParamSize]byte {
	tagged := make([]byte, 0, len(xmssSchemeSeedTag)+len(seed))
	tagged = append(tagged, xmssSchemeSeedTag...)
	tagged = append(tagged, seed[:]...)
	schemeSeed := hash.Keccak256(tagged)

	var address [xmssAddressSize]byte
	address[xmssAddressTypeByte] = xmssParameterTweak

	input := make([]byte, 0, xmssPublicParamSize+xmssAddressSize+len(schemeSeed))
	input = append(input, make([]byte, xmssPublicParamSize)...)
	input = append(input, address[:]...)
	input = append(input, schemeSeed[:]...)
	digest := hash.Keccak256(input)

	return [xmssPublicParamSize]byte(digest[:xmssPublicParamSize])
}
