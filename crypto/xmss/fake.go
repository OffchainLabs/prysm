//go:build fake_crypto

package xmss

import "github.com/pkg/errors"

var ErrInvalidSignature = errors.New("invalid XMSS signature")

// Spec tests with stubbed signatures carry XMSS signatures that do not verify, as the fake BLS backend accepts any signature.
func Verify(_ []byte, _ [32]byte, _ []byte) error {
	return nil
}
