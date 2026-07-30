package api

const (
	KeymanagerApiPrefix = "/eth/v1"
	AuthTokenFileName   = "auth-token"
)

// Reasons returned by the gRPC GetHealth endpoint when the beacon node is not ready.
const (
	HealthSyncingReason    = "node is syncing"
	HealthOptimisticReason = "node is optimistic"
)
