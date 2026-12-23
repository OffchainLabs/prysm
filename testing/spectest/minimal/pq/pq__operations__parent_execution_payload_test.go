package pq

import (
	"testing"

	"github.com/OffchainLabs/prysm/v7/testing/spectest/shared/pq/operations"
)

func TestMinimal_PQ_Operations_ParentExecutionPayload(t *testing.T) {
	operations.RunParentExecutionPayloadTest(t, "minimal")
}
