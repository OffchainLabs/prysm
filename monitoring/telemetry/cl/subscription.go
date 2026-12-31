package cltel

import (
	"math/bits"
	"slices"
	"sync"
	"time"

	"go.opentelemetry.io/otel/attribute"
)

// Kept whether or not a recorder runs, so one that starts later opens with the real membership.
var membership = subnetMembership{subnets: make(map[string]uint64)}

type subnetMembership struct {
	sync.Mutex
	// A bit per subnet, by fork digest.
	subnets map[string]uint64
}

// Called where a gossipsub subscription was added or cancelled, a call that changes nothing is dropped.
func SubnetMembership(topic string, member bool) {
	digest, subnet, ok := routeOf(topic)
	if !ok {
		return
	}
	membership.Lock()
	defer membership.Unlock()
	bit := uint64(1) << subnet
	if (membership.subnets[digest]&bit != 0) == member {
		return
	}
	membership.subnets[digest] ^= bit
	r := attestationVotes.Load()
	if r == nil {
		return
	}
	// Read under the lock, so the sequence and the clock agree on the order.
	now := time.Now()
	if _, open := r.streams[digest]; !open {
		r.subscription(digest, "snapshot", membership.subnets[digest], now)
		return
	}
	operation := "unsubscribe"
	if member {
		operation = "subscribe"
	}
	r.subscription(digest, operation, bit, now)
}

// Stored under the lock, no change falls between the opening snapshots and the first reported one.
func (r *recorder) openStreams() {
	membership.Lock()
	defer membership.Unlock()
	now := time.Now()
	for _, digest := range membership.digests() {
		if membership.subnets[digest] != 0 {
			r.subscription(digest, "snapshot", membership.subnets[digest], now)
		}
	}
	attestationVotes.Store(r)
}

func (r *recorder) snapshotStreams() {
	membership.Lock()
	defer membership.Unlock()
	now := time.Now()
	for _, digest := range membership.digests() {
		if _, open := r.streams[digest]; open {
			r.subscription(digest, "snapshot", membership.subnets[digest], now)
		}
	}
}

func (m *subnetMembership) digests() []string {
	digests := make([]string, 0, len(m.subnets))
	for digest := range m.subnets {
		digests = append(digests, digest)
	}
	slices.Sort(digests)
	return digests
}

func (r *recorder) subscription(digest, operation string, subnets uint64, now time.Time) {
	seq := r.streams[digest]
	r.streams[digest] = seq + 1
	ids := make([]attribute.Value, 0, bits.OnesCount64(subnets))
	for subnet := range maxSubnets {
		if subnets&(1<<subnet) != 0 {
			ids = append(ids, attribute.IntValue(subnet))
		}
	}
	r.emit("eth.cl.attestation_subscription", now, "",
		attribute.String("eth.cl.fork_digest", digest),
		attribute.Int64("eth.cl.subscription_seq", seq),
		attribute.String("eth.cl.operation", operation),
		attribute.Slice("eth.cl.subnets", ids...),
		r.point("eth.cl.observed", now),
	)
}
