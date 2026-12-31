package kzg

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sync"

	GoKZG "github.com/crate-crypto/go-kzg-4844"
	CKZG "github.com/ethereum/c-kzg-4844/v2/bindings/go"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

var (
	// https://github.com/ethereum/consensus-specs/blob/master/presets/mainnet/trusted_setups/trusted_setup_4096.json
	//go:embed trusted_setup_4096.json
	embeddedTrustedSetup []byte // 1.2Mb

	kzgContext *GoKZG.Context                     // Set by loadTrustedSetup. Must only be read after Start.
	startOnce  = sync.OnceValue(loadTrustedSetup) // Loads the trusted setup once per process, and remembers the error.
)

type TrustedSetup struct {
	G1Monomial [GoKZG.ScalarsPerBlob]GoKZG.G1CompressedHexStr `json:"g1_monomial"`
	G1Lagrange [GoKZG.ScalarsPerBlob]GoKZG.G1CompressedHexStr `json:"g1_lagrange"`
	G2Monomial [65]GoKZG.G2CompressedHexStr                   `json:"g2_monomial"`
}

// Start loads the KZG trusted setup, and blocks until it is loaded.
// Only the first call does the work: concurrent and later calls wait for it, and return the same error.
func Start() error {
	return startOnce()
}

// loadTrustedSetup loads the embedded trusted setup into both the go-kzg and the c-kzg libraries.
// It must run only once per process, because c-kzg panics if a setup is loaded twice.
func loadTrustedSetup() error {
	const precompute uint = 8

	trustedSetup := &TrustedSetup{}
	err := json.Unmarshal(embeddedTrustedSetup, trustedSetup)
	if err != nil {
		return fmt.Errorf("unmarshal trusted setup: %w", err)
	}

	kzgContext, err = GoKZG.NewContext4096(&GoKZG.JSONTrustedSetup{
		SetupG2:         trustedSetup.G2Monomial[:],
		SetupG1Lagrange: trustedSetup.G1Lagrange,
	})
	if err != nil {
		return fmt.Errorf("new go-kzg context: %w", err)
	}

	// Length of a G1 point, converted from hex to binary.
	g1MonomialBytes := make([]byte, len(trustedSetup.G1Monomial)*(len(trustedSetup.G1Monomial[0])-2)/2)
	for i, g1 := range &trustedSetup.G1Monomial {
		copy(g1MonomialBytes[i*(len(g1)-2)/2:], hexutil.MustDecode(g1))
	}

	// Length of a G1 point, converted from hex to binary.
	g1LagrangeBytes := make([]byte, len(trustedSetup.G1Lagrange)*(len(trustedSetup.G1Lagrange[0])-2)/2)
	for i, g1 := range &trustedSetup.G1Lagrange {
		copy(g1LagrangeBytes[i*(len(g1)-2)/2:], hexutil.MustDecode(g1))
	}

	// Length of a G2 point, converted from hex to binary.
	g2MonomialBytes := make([]byte, len(trustedSetup.G2Monomial)*(len(trustedSetup.G2Monomial[0])-2)/2)
	for i, g2 := range &trustedSetup.G2Monomial {
		copy(g2MonomialBytes[i*(len(g2)-2)/2:], hexutil.MustDecode(g2))
	}

	if err := CKZG.LoadTrustedSetup(g1MonomialBytes, g1LagrangeBytes, g2MonomialBytes, precompute); err != nil {
		return fmt.Errorf("load trusted setup: %w", err)
	}

	return nil
}
