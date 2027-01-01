package ssz_static

import (
	"testing"
)

// HTR is the HashTreeRoot function signature.
type HTR func(any) ([32]byte, error)

// SSZRoots is the format used to read spectest test data.
type SSZRoots struct {
	Root        string `json:"root"`
	SigningRoot string `json:"signing_root"`
}

// SSZMeta is the optional per-case metadata of the ssz_limit suite.
type SSZMeta struct {
	// Valid reports whether a decoder must accept the serialized value.
	Valid bool `json:"valid"`
}

// Unmarshaller determines the correct type per ObjectName and then hydrates the object from the
// serializedBytes. This method may call t.Skip if the type is not supported.
type Unmarshaller func(t *testing.T, serializedBytes []byte, objectName string) (any, error)

// CustomHTRAdder adds any custom HTR methods for the given object. This method should return a HTR
// slice with the custom HTR method applied.
type CustomHTRAdder func(t *testing.T, htrs []HTR, object any) []HTR
