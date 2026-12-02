package heze

import (
	"fmt"

	"github.com/OffchainLabs/prysm/v7/consensus-types/blocks"
	"github.com/OffchainLabs/prysm/v7/consensus-types/interfaces"
)

// VerifyOmissionClaimsRoot checks that hash_tree_root(envelope.omission_claims) == bid.omission_claims_root.
func VerifyOmissionClaimsRoot(envelope interfaces.ROBlindedExecutionPayloadEnvelope, bid interfaces.ROExecutionPayloadBid) error {
	root, err := blocks.OmissionClaimsRoot(envelope.OmissionClaims())
	if err != nil {
		return fmt.Errorf("could not compute omission claims root: %w", err)
	}
	if bidRoot := bid.OmissionClaimsRoot(); root != bidRoot {
		return fmt.Errorf("omission claims root mismatch: envelope=%#x, bid=%#x", root, bidRoot)
	}
	return nil
}
