package bytesutil

import (
	"fmt"
	"regexp"

	"github.com/OffchainLabs/prysm/v7/container/slice"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/pkg/errors"
)

const shortRootLength = 6 // Number of leading bytes kept by ShortRoot.

var hexRegex = regexp.MustCompile("^0x[0-9a-fA-F]+$")

// rootBytes is a root or hash, as a byte slice or a 32-byte array.
type rootBytes interface {
	[]byte | [32]byte
}

// IsHex checks whether the byte array is a hex number prefixed with '0x'.
func IsHex(b []byte) bool {
	if b == nil {
		return false
	}
	return hexRegex.Match(b)
}

// DecodeHexWithLength takes a string and a length in bytes,
// and validates whether the string is a hex and has the correct length.
func DecodeHexWithLength(s string, length int) ([]byte, error) {
	if len(s) > 2*length+2 {
		return nil, fmt.Errorf("%s is greather than length %d bytes", s, length)
	}
	bytes, err := hexutil.Decode(s)
	if err != nil {
		return nil, errors.Wrap(err, fmt.Sprintf("%s is not a valid hex", s))
	}
	if len(bytes) != length {
		return nil, fmt.Errorf("length of %s is not %d bytes", s, length)
	}
	return bytes, nil
}

// DecodeHex32 takes a string and validates whether the string is a hex and has the correct length of 32 bytes.
func DecodeHex32(s string) ([32]byte, error) {
	b, err := DecodeHexWithLength(s, 32)
	if err != nil {
		return [32]byte{}, fmt.Errorf("decode hex with length: %w", err)
	}

	return ToBytes32(b), nil
}

// DecodeHexWithMaxLength takes a string and a length in bytes,
// and validates whether the string is a hex and has the correct length.
func DecodeHexWithMaxLength(s string, maxLength uint64) ([]byte, error) {
	bytes, err := hexutil.Decode(s)
	if err != nil {
		return nil, errors.Wrap(err, fmt.Sprintf("%s is not a valid hex", s))
	}
	err = slice.VerifyMaxLength(bytes, maxLength)
	if err != nil {
		return nil, errors.Wrap(err, fmt.Sprintf("length of %s exceeds max of %d bytes", s, maxLength))
	}
	return bytes, nil
}

// DecodeHex48 takes a string and validates whether the string is a hex and has the correct length of 48 bytes.
func DecodeHex48(s string) ([48]byte, error) {
	b, err := DecodeHexWithLength(s, 48)
	if err != nil {
		return [48]byte{}, fmt.Errorf("decode hex with length: %w", err)
	}

	return ToBytes48(b), nil
}

// ShortRoot returns the 0x-prefixed hex of the first 6 bytes of a root or hash, followed by "...".
// A value of 6 bytes or fewer is returned whole, without "...". An empty value gives an empty string.
func ShortRoot[T rootBytes](r T) string {
	b := rootSlice(r)
	if len(b) <= shortRootLength {
		return fmt.Sprintf("%#x", b)
	}

	return fmt.Sprintf("%#x...", b[:shortRootLength])
}

// FullRoot returns the 0x-prefixed hex of a whole root or hash. An empty value gives an empty string.
func FullRoot[T rootBytes](r T) string {
	return fmt.Sprintf("%#x", rootSlice(r))
}

// rootSlice returns r as a byte slice.
func rootSlice[T rootBytes](r T) []byte {
	switch v := any(r).(type) {
	case [32]byte:
		return v[:]
	case []byte:
		return v
	}

	return nil
}
