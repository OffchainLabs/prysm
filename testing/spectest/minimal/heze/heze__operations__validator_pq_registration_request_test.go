package heze

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/heze/operations"
)

const hezeVectorsSkip = "needs a consensus-specs release with EIP-8483"

func TestMinimal_Heze_Operations_ValidatorPQRegistrationRequest(t *testing.T) {
	t.Skip(hezeVectorsSkip)
	operations.RunValidatorPQRegistrationRequestTest(t, "minimal")
}
