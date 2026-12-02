package blockchain

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/beacon-chain/verification"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/pkg/errors"
)

func TestIsInvalidBlock(t *testing.T) {
	require.Equal(t, true, IsInvalidBlock(ErrInvalidPayload)) // Already wrapped.
	err := invalidBlock{error: ErrInvalidPayload}
	require.Equal(t, true, IsInvalidBlock(err))

	newErr := errors.Wrap(err, "wrap me")
	require.Equal(t, true, IsInvalidBlock(newErr))
	require.DeepEqual(t, [][32]byte(nil), InvalidAncestorRoots(err))
}

func TestInvalidBlockRoot(t *testing.T) {
	require.Equal(t, [32]byte{}, InvalidBlockRoot(ErrUndefinedExecutionEngineError))
	require.Equal(t, [32]byte{}, InvalidBlockRoot(ErrInvalidPayload))

	err := invalidBlock{error: ErrInvalidPayload, root: [32]byte{'a'}}
	require.Equal(t, [32]byte{'a'}, InvalidBlockRoot(err))
	require.DeepEqual(t, [][32]byte(nil), InvalidAncestorRoots(err))

	newErr := errors.Wrap(err, "wrap me")
	require.Equal(t, [32]byte{'a'}, InvalidBlockRoot(newErr))
}

func TestInvalidRoots(t *testing.T) {
	roots := [][32]byte{{'d'}, {'b'}, {'c'}}
	err := invalidBlock{error: ErrInvalidPayload, root: [32]byte{'a'}, invalidAncestorRoots: roots}

	require.Equal(t, true, IsInvalidBlock(err))
	require.Equal(t, [32]byte{'a'}, InvalidBlockRoot(err))
	require.DeepEqual(t, roots, InvalidAncestorRoots(err))

	newErr := errors.Wrap(err, "wrap me")
	require.Equal(t, true, IsInvalidBlock(err))
	require.Equal(t, [32]byte{'a'}, InvalidBlockRoot(newErr))
	require.DeepEqual(t, roots, InvalidAncestorRoots(newErr))
}

func TestInvalidRecognition(t *testing.T) {
	err := invalidBlock{error: errors.New("test"), root: [32]byte{}}
	require.Equal(t, true, errors.Is(err, verification.ErrInvalid))
}

func TestIsInvalidPayload(t *testing.T) {
	require.Equal(t, true, IsInvalidPayload(ErrInvalidPayload))
	err := invalidBlock{error: ErrInvalidPayload, root: [32]byte{'a'}}
	require.Equal(t, true, IsInvalidPayload(err))
	require.Equal(t, true, IsInvalidPayload(errors.Wrap(err, "wrap me")))

	require.Equal(t, false, IsInvalidPayload(nil))
	require.Equal(t, false, IsInvalidPayload(invalidBlock{error: errors.New("test")}))
	require.Equal(t, false, IsInvalidPayload(invalidBlock{error: ErrNotDescendantOfFinalized}))
	require.Equal(t, false, IsInvalidPayload(ErrUndefinedExecutionEngineError))
}
