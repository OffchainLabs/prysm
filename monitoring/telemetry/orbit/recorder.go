// Package orbittel emits the orbit event family of the eth.telemetry contract from the beacon node.
package orbittel

import (
	"encoding/hex"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/OffchainLabs/prysm/v7/monitoring/telemetry"
	"go.opentelemetry.io/otel/attribute"
)

const (
	InstrumentationRevision = "prysm-orbit-telemetry/1"
	contextID               = "orbit-ctx-1"

	dutyTimeoutSlots = 2
	dutyLimit        = 64

	reasonNone    = "none"
	notReached    = "not_reached"
	notExposed    = "not_exposed"
	notApplicable = "not_applicable"

	maxWireInteger = 1<<53 - 1

	dutyHook         = "The beacon node has no proposer scheduler, a duty becomes known when the first block request for a slot reaches the PQ block builder, beacon-chain/rpc/prysm/v1alpha1/validator buildBlockPQ, after the parent state was advanced to the slot. The validator RPC and the beacon API share that path. known is read there, late requests included. scheduled_publish_unix_ns is the slot start. No revision is ever issued, revision is always 0. The duty closes at the return of the p2p Broadcast call of the signed block in broadcastBlock, published on a nil return and failed with reason publication otherwise. published_at is the reading taken immediately before pubsub Topic.Publish in beacon-chain/p2p PublishToTopic, with the cl profile on it is the invoked point of the linked eth.cl.object_publication. A nil return proves no transmission, the cl network_result hook has the details. A duty with no submitted block two slots after the later of the slot start and known closes as unknown with cause expired, a shutdown closes open duties as unknown with cause interrupted. Signing happens in the validator client and is not observed, so a signing failure and a block that is never submitted both end as unknown. proposal_attempt is the attempt whose candidate root equals the submitted block root, not_exposed when none matches. A block submitted for a slot this node built nothing for opens no duty. The last 64 duties are tracked"
	packingHook      = "beacon-chain/operations/attestations/pqpool Pack called from buildBlockPQ, synchronous on the request goroutine. selection_cut is read when the pool returns its copy of every pooled single vote, started is the same reading because Pack is called next, finished is the return of Pack. The interval covers the inclusion delay, target epoch and participation flag filters, grouping by attestation data, ordering, the budget loop and the committee layout check of each group. It excludes the parent state preparation, the execution payload, the state root and signing. A vote is eligible when it passed those filters, sits in a committee of its slot and reaches the orbit lookup of a group that passes the layout check. It is counted at that lookup, before the orbit cap and after the total budget, with the role read from the attesting set of the target epoch in the proposal state. scope is snapshot when no budget or group cap stopped the loop and examined otherwise, votes behind a cap are not counted. A failed call reports no eligibility counts. selected is the packed signature count by role. ordinary_limit is MAX_ATTESTATION_SIGNATURES_PER_BLOCK. The PQ builder packs no attester slashings and reserves nothing for them, reserved is not_applicable and selected is 0. candidate_root is the block root the builder computes for the payload envelope. An attempt closes when buildBlockPQ returns, one per block request"
	verificationHook = "beacon-chain/core/pq VerifyBlockAttestationSignatures, reached through the state transition of beacon-chain/blockchain ReceiveBlock for gossip, pending store, by root and locally proposed blocks, and per block in the initial sync batch import. The attempt opens before the pre state is fetched, a block that fails before the signature phase is reported as not_reached with reason early_gate. started is read before the first cache lookup, finished at the return. Verification is serial and inline. A cache hit is a position found in the LRU of verified attestation signatures keyed by SHA256 of public key, signing message and signature, which gossip validation and slashing checks also fill. A fresh verification is a position whose XMSS check ran. The loop stops at the first invalid position, later positions are not counted. input_signatures is the sum of the aggregation bit counts and is known on a valid result only. A block without attestations reports zero counters and not_applicable timing. cl_processing is the cl attempt that carried the block into the import, not_applicable for a locally proposed block, the batch import and when the cl profile is off, not_exposed when the block came through a path the cl profile does not track. The proposer's own state root pass and the beacon API broadcast validation run the same check and are not reported"
)

type Context struct {
	GenesisValidatorsRoot [32]byte
	GenesisTime           time.Time
	SlotDuration          time.Duration
	ClientCommit          string
	ForkDigest            [4]byte
	TotalSignatures       uint64
	OrbitSignatures       uint64
	SlashingSignatures    uint64
	SignatureBytes        int
}

type recorder struct {
	em           *telemetry.Emitter
	genesis      time.Time
	slotDuration time.Duration
	limit        uint64

	mu     sync.Mutex
	duties map[dutyKey]*duty
	order  []dutyKey
}

var active atomic.Pointer[recorder]

var ids atomic.Uint64

func Enabled() bool {
	return active.Load() != nil
}

func Start(em *telemetry.Emitter, c Context) {
	if !em.Enabled(telemetry.FamilyOrbit) {
		return
	}
	r := &recorder{
		em:           em,
		genesis:      c.GenesisTime,
		slotDuration: c.SlotDuration,
		limit:        c.TotalSignatures,
		duties:       make(map[dutyKey]*duty),
	}
	r.emit("eth.orbit.context", time.Now(), "",
		attribute.Map("eth.orbit.chain",
			attribute.String("genesis_validators_root", hexBytes(c.GenesisValidatorsRoot[:])),
			attribute.Int64("genesis_time_unix_seconds", c.GenesisTime.Unix()),
			attribute.String("slot_duration_ns", strconv.FormatInt(c.SlotDuration.Nanoseconds(), 10)),
		),
		attribute.String("eth.orbit.fork_digest", hexBytes(c.ForkDigest[:])),
		attribute.String("eth.orbit.client_revision", "prysm@"+c.ClientCommit),
		attribute.String("eth.orbit.instrumentation_revision", InstrumentationRevision),
		attribute.String("eth.orbit.deployment_ref", "deployment/"+em.NodeID()),
		attribute.Map("eth.orbit.clock",
			attribute.String("source_process_id", em.ProcessID()),
			attribute.String("wall_resolution_ns", "1"),
			attribute.String("monotonic_resolution_ns", "1"),
			attribute.String("monotonic_origin", "process-start"),
		),
		attribute.Map("eth.orbit.hooks",
			hook("duty", dutyHook),
			hook("packing", packingHook),
			hook("verification", verificationHook),
		),
		attribute.Map("eth.orbit.signature_limits",
			count("total", c.TotalSignatures),
			count("orbit", c.OrbitSignatures),
			count("attester_slashing", c.SlashingSignatures),
			attribute.Int("xmss_signature_bytes", c.SignatureBytes),
		),
	)
	active.Store(r)
}

func Stop() {
	r := active.Swap(nil)
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	for _, d := range r.duties {
		r.expire(d, now, "interrupted")
	}
}

func (r *recorder) nextID(prefix string) string {
	return "orbit-" + prefix + "-" + strconv.FormatUint(ids.Add(1), 10)
}

func (r *recorder) emit(event string, at time.Time, errorType string, attrs ...attribute.KeyValue) {
	r.em.Emit(event, at, contextID, errorType, attrs...)
}

func (r *recorder) point(name string, t time.Time) attribute.KeyValue {
	return attribute.KeyValue{Key: attribute.Key(name), Value: r.em.Point(t)}
}

func (r *recorder) pointOr(name string, t time.Time, reason string) attribute.KeyValue {
	if t.IsZero() {
		return gap(name, reason)
	}
	return r.point(name, t)
}

func (r *recorder) ref(name, id string) attribute.KeyValue {
	return attribute.KeyValue{Key: attribute.Key(name), Value: r.em.Ref(id)}
}

func (r *recorder) refOr(name, id, reason string) attribute.KeyValue {
	if id == "" {
		return gap(name, reason)
	}
	return r.ref(name, id)
}

func (r *recorder) closed(at time.Time, cause string) attribute.KeyValue {
	return attribute.Map("eth.orbit.closed", attribute.KeyValue{Key: "at", Value: r.em.Point(at)}, attribute.String("cause", cause))
}

func gap(name, reason string) attribute.KeyValue {
	return attribute.Map(name, attribute.String("missing", reason))
}

func count(name string, n uint64) attribute.KeyValue {
	return attribute.Int64(name, int64(min(n, maxWireInteger))) // lint:ignore uintcast -- capped at 2^53-1
}

func countOr(name string, n uint64, known bool, reason string) attribute.KeyValue {
	if !known {
		return gap(name, reason)
	}
	return count(name, n)
}

func root(name string, b [32]byte) attribute.KeyValue {
	return attribute.String(name, hexBytes(b[:]))
}

func hexBytes(b []byte) string {
	return "0x" + hex.EncodeToString(b)
}

func hook(name, description string) attribute.KeyValue {
	return attribute.Map(name, attribute.String("status", "available"), attribute.String("description", description))
}

// Mirrors the error.type derivation of the contract's reference mapper.
func errorType(failed bool, outcome, reason string) string {
	if !failed {
		return ""
	}
	if reason != reasonNone {
		return reason
	}
	return outcome
}
