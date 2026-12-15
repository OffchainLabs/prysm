// Package xmsssigner signs the messages of a leanXMSS validator client.
//
// It is the only way to sign with an XMSS key: for each message, it checks the signing protection database,
// records the next unused leaf of the key there, and only then signs at that leaf.
// Signing at an arbitrary leaf is not possible.
package xmsssigner

import (
	"errors"
	"fmt"
	"sync"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/validator/db/signingprotection"
	leanpq "leanvm.org/go"
)

// ErrUnknownPublicKey is returned when signing with a public key the signer has no private key for.
var ErrUnknownPublicKey = errors.New("unknown public key")

type (
	// PrivateKey signs at a given leaf.
	PrivateKey interface {
		PublicKey() ([signingprotection.PubkeyLength]byte, error)
		LeafIndices() (first, last uint32, err error)
		Sign(message [40]byte, leafIndex uint32) (leanpq.XmssSignature, error)
	}

	// Signer signs messages with XMSS keys, under the protection of a signing protection database.
	Signer struct {
		protection *signingprotection.Store

		keys sync.Map // [signingprotection.PubkeyLength]byte -> PrivateKey
	}
)

// New returns a signer of `keys`, protected by `protection`.
func New(protection *signingprotection.Store, keys []PrivateKey) (*Signer, error) {
	if protection == nil {
		return nil, errors.New("nil signing protection store")
	}

	signer := &Signer{protection: protection}

	for _, key := range keys {
		if err := signer.AddKey(key); err != nil {
			return nil, fmt.Errorf("add key: %w", err)
		}
	}

	return signer, nil
}

func (s *Signer) Protection() *signingprotection.Store {
	return s.protection
}

// AddKey makes the signer able to sign with `key`.
func (s *Signer) AddKey(key PrivateKey) error {
	if key == nil {
		return errors.New("nil private key")
	}

	pubkey, err := key.PublicKey()
	if err != nil {
		return fmt.Errorf("public key: %w", err)
	}

	if _, loaded := s.keys.LoadOrStore(pubkey, key); loaded {
		return fmt.Errorf("public key %#x is already known", pubkey)
	}

	return nil
}

// RemoveKey makes the signer unable to sign with the private key of `pubkey`.
func (s *Signer) RemoveKey(pubkey [signingprotection.PubkeyLength]byte) {
	s.keys.Delete(pubkey)
}

// PublicKeys returns the public keys the signer can sign with.
func (s *Signer) PublicKeys() [][signingprotection.PubkeyLength]byte {
	pubkeys := make([][signingprotection.PubkeyLength]byte, 0)
	s.keys.Range(func(pubkey, _ any) bool {
		pubkeys = append(pubkeys, pubkey.([signingprotection.PubkeyLength]byte))
		return true
	})

	return pubkeys
}

// SignAttestation signs `signingRoot`, the signing root of an attestation with `source` and `target` epochs.
func (s *Signer) SignAttestation(
	pubkey [signingprotection.PubkeyLength]byte,
	source, target primitives.Epoch,
	signingRoot [32]byte,
) (leanpq.XmssSignature, error) {
	key, err := s.key(pubkey)
	if err != nil {
		return leanpq.XmssSignature{}, fmt.Errorf("key: %w", err)
	}

	if err := s.protection.CheckAndSaveAttestation(pubkey, source, target); err != nil {
		return leanpq.XmssSignature{}, fmt.Errorf("check and save attestation: %w", err)
	}

	return s.signAtNextLeaf(pubkey, key, signingRoot)
}

// SignSlotMessage signs `signingRoot`, the signing root of a message of type `message` for `slot`.
func (s *Signer) SignSlotMessage(
	pubkey [signingprotection.PubkeyLength]byte,
	message signingprotection.SlotMessage,
	slot primitives.Slot,
	signingRoot [32]byte,
) (leanpq.XmssSignature, error) {
	key, err := s.key(pubkey)
	if err != nil {
		return leanpq.XmssSignature{}, fmt.Errorf("key: %w", err)
	}

	if err := s.protection.CheckAndSaveSlotMessage(pubkey, message, slot); err != nil {
		return leanpq.XmssSignature{}, fmt.Errorf("check and save slot message: %w", err)
	}

	return s.signAtNextLeaf(pubkey, key, signingRoot)
}

// Sign signs `signingRoot`, the signing root of a message with no slashing condition.
func (s *Signer) Sign(pubkey [signingprotection.PubkeyLength]byte, signingRoot [32]byte) (leanpq.XmssSignature, error) {
	key, err := s.key(pubkey)
	if err != nil {
		return leanpq.XmssSignature{}, fmt.Errorf("key: %w", err)
	}

	return s.signAtNextLeaf(pubkey, key, signingRoot)
}

// The leaf is recorded as used before the signature exists, so a crash can waste a leaf but never reuse one.
func (s *Signer) signAtNextLeaf(pubkey [signingprotection.PubkeyLength]byte, key PrivateKey, signingRoot [32]byte) (leanpq.XmssSignature, error) {
	first, last, err := key.LeafIndices()
	if err != nil {
		return leanpq.XmssSignature{}, fmt.Errorf("leaf indices: %w", err)
	}

	leafIndex, err := s.protection.NextLeaf(pubkey, first, last)
	if err != nil {
		return leanpq.XmssSignature{}, fmt.Errorf("next leaf: %w", err)
	}

	signature, err := key.Sign(paddedSigningRoot(signingRoot), leafIndex)
	if err != nil {
		return leanpq.XmssSignature{}, fmt.Errorf("sign at leaf %d: %w", leafIndex, err)
	}

	return signature, nil
}

// paddedSigningRoot returns `signingRoot` followed by eight zero bytes, the 40 bytes leanXMSS signs (`compute_signing_root`).
func paddedSigningRoot(signingRoot [32]byte) [40]byte {
	padded := [40]byte{}
	copy(padded[:], signingRoot[:])

	return padded
}

// key returns the private key of `pubkey`.
func (s *Signer) key(pubkey [signingprotection.PubkeyLength]byte) (PrivateKey, error) {
	key, ok := s.keys.Load(pubkey)
	if !ok {
		return nil, fmt.Errorf("%w: %#x", ErrUnknownPublicKey, pubkey)
	}

	return key.(PrivateKey), nil
}
