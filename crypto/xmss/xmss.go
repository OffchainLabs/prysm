//go:build !fake_crypto

package xmss

import (
	"fmt"

	ethxmssvrf "ethereum.github.io/eth-xmss-vrf/go"
	"github.com/pkg/errors"
)

var ErrInvalidSignature = errors.New("invalid XMSS signature")

// Spec: xmss_verify
func Verify(pubkey []byte, signingRoot [32]byte, sig []byte) error {
	if len(pubkey) != ethxmssvrf.XmssPublicKeyLen {
		return fmt.Errorf("%w: public key of %d bytes, want %d", ErrInvalidSignature, len(pubkey), ethxmssvrf.XmssPublicKeyLen)
	}
	if len(sig) != ethxmssvrf.XmssSignatureLen {
		return fmt.Errorf("%w: signature of %d bytes, want %d", ErrInvalidSignature, len(sig), ethxmssvrf.XmssSignatureLen)
	}
	// Spec: compute_signing_root pads the root with zero bytes to the 40 bytes that leanXMSS signs.
	var message ethxmssvrf.XmssMessage
	copy(message[:], signingRoot[:])
	if err := ethxmssvrf.XmssVerify(ethxmssvrf.XmssPublicKey(pubkey), message, ethxmssvrf.XmssSignature(sig)); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSignature, err)
	}
	return nil
}
