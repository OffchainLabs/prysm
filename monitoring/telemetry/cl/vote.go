package cltel

import (
	"context"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/encoding/bytesutil"
	"github.com/OffchainLabs/prysm/v7/monitoring/telemetry"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"go.opentelemetry.io/otel/attribute"
)

const (
	VoteInstrumentationRevision = "prysm-cl-vote-telemetry/1"
	ptcContextID                = "cl-ptc-ctx-1"
	attestationContextID        = "cl-attestation-ctx-1"

	KindPTC         = "payload_attestation_message"
	KindAttestation = "single_attestation"

	voteWindowSlots             = 4
	ptcObservationLimit         = 4096
	attestationObservationLimit = 16384
	voteQueueSize               = 8192
	maxSubnets                  = 64
)

var ptcVotes, attestationVotes atomic.Pointer[recorder]

func voteRecorder(kind string) *recorder {
	switch kind {
	case KindPTC:
		return ptcVotes.Load()
	case KindAttestation:
		return attestationVotes.Load()
	}
	return nil
}

func VotesEnabled() bool {
	return ptcVotes.Load() != nil || attestationVotes.Load() != nil
}

// A profile runs when its family is selected, its slots are the sorted positions of telemetry.ParseSlotSampling.
func StartVotes(em *telemetry.Emitter, c Context, slotsPerEpoch uint64, ptcSlots, attestationSlots []uint64) {
	if em.Enabled(telemetry.FamilyCLPTC) {
		r := newVoteRecorder(em, c, telemetry.FamilyCLPTC, KindPTC, ptcContextID, ptcObservationLimit, slotsPerEpoch, ptcSlots)
		r.emitVoteContext(c, ptcSlots)
		go r.run()
		ptcVotes.Store(r)
	}
	if em.Enabled(telemetry.FamilyCLAttestation) {
		r := newVoteRecorder(em, c, telemetry.FamilyCLAttestation, KindAttestation, attestationContextID, attestationObservationLimit, slotsPerEpoch, attestationSlots)
		r.streams = make(map[string]int64)
		r.emitVoteContext(c, attestationSlots)
		go r.run()
		r.openStreams()
	}
}

func StopVotes(deadline time.Time) {
	for _, p := range []*atomic.Pointer[recorder]{&ptcVotes, &attestationVotes} {
		if r := p.Swap(nil); r != nil {
			r.admit.Lock()
			r.stopped = true
			r.admit.Unlock()
			r.stopBy.Store(deadline.UnixNano())
			close(r.quit)
			<-r.done
		}
	}
}

func newVoteRecorder(em *telemetry.Emitter, c Context, family, kind, contextID string, limit int, slotsPerEpoch uint64, slots []uint64) *recorder {
	r := newRecorder(em, c, family, contextID, voteWindowSlots, limit)
	r.kind = kind
	r.slotsPerEpoch = slotsPerEpoch
	for _, position := range slots {
		r.positions |= 1 << position
	}
	r.work = make(chan job, voteQueueSize)
	r.quit = make(chan struct{})
	r.done = make(chan struct{})
	return r
}

// Hashing and record building stay off the gossip validator and the broadcast call.
func (r *recorder) run() {
	defer close(r.done)
	epoch := time.NewTimer(r.untilNextEpoch(time.Now()))
	defer epoch.Stop()
	for {
		select {
		case j := <-r.work:
			r.do(j)
		case <-epoch.C:
			r.snapshotStreams()
			epoch.Reset(r.untilNextEpoch(time.Now()))
		case <-r.quit:
			for {
				select {
				case j := <-r.work:
					r.do(j)
				default:
					return
				}
			}
		}
	}
}

func (r *recorder) do(j job) {
	if by := r.stopBy.Load(); by != 0 && time.Now().UnixNano() > by {
		telemetry.CountObservationLoss(j.event, telemetry.LossShutdown)
		return
	}
	j.run()
}

func (r *recorder) untilNextEpoch(now time.Time) time.Duration {
	epoch := time.Duration(r.slotsPerEpoch) * r.slotDuration // lint:ignore uintcast -- at most 64 slots
	if r.streams == nil || epoch <= 0 {
		return time.Duration(1<<63 - 1)
	}
	since := now.Sub(r.genesis)
	if since < 0 {
		return -since
	}
	return epoch - since%epoch
}

func (r *recorder) submit(event string, work func()) {
	if r.work == nil {
		work()
		return
	}
	r.admit.RLock()
	defer r.admit.RUnlock()
	if r.stopped {
		telemetry.CountObservationLoss(event, telemetry.LossShutdown)
		return
	}
	select {
	case r.work <- job{event: event, run: work}:
	default:
		telemetry.CountObservationLoss(event, telemetry.LossCapacity)
	}
}

type job struct {
	event string
	run   func()
}

// The vote slot decides, never the slot of arrival, so a late vote of a measured slot is kept.
func (r *recorder) sampled(slot uint64) bool {
	return slot <= maxWireInteger && r.positions&(1<<(slot%r.slotsPerEpoch)) != 0
}

type Vote struct {
	kind      string
	slot      uint64
	index     uint64
	committee uint64
	root      [32]byte
	present   bool
	blobs     bool
	signed    interface{ HashTreeRoot() ([32]byte, error) }
}

// The zero vote of a profile that is off is ignored by every hook.
func PTCVote(msg any) Vote {
	if ptcVotes.Load() == nil {
		return Vote{}
	}
	switch m := msg.(type) {
	case *ethpb.PayloadAttestationMessagePQ:
		return ptcVote(m, m.GetValidatorIndex(), m.GetData())
	case *ethpb.PayloadAttestationMessage:
		return ptcVote(m, m.GetValidatorIndex(), m.GetData())
	}
	return Vote{}
}

func ptcVote(signed interface{ HashTreeRoot() ([32]byte, error) }, index primitives.ValidatorIndex, data *ethpb.PayloadAttestationData) Vote {
	if data == nil {
		return Vote{}
	}
	return Vote{kind: KindPTC, slot: uint64(data.Slot), index: uint64(index), root: bytesutil.ToBytes32(data.BeaconBlockRoot), present: data.PayloadPresent, blobs: data.BlobDataAvailable, signed: signed}
}

// A pre-Electra attestation with one aggregation bit is a different signed type and is not covered.
func AttestationVote(msg any) Vote {
	if attestationVotes.Load() == nil {
		return Vote{}
	}
	switch m := msg.(type) {
	case *ethpb.SingleAttestationPQ:
		return attestationVote(m, m.GetAttesterIndex(), m.GetCommitteeId(), m.GetData())
	case *ethpb.SingleAttestation:
		return attestationVote(m, m.GetAttesterIndex(), m.GetCommitteeId(), m.GetData())
	}
	return Vote{}
}

func attestationVote(signed interface{ HashTreeRoot() ([32]byte, error) }, index primitives.ValidatorIndex, committee primitives.CommitteeIndex, data *ethpb.AttestationData) Vote {
	if data == nil {
		return Vote{}
	}
	return Vote{kind: KindAttestation, slot: uint64(data.Slot), index: uint64(index), committee: uint64(committee), root: bytesutil.ToBytes32(data.BeaconBlockRoot), signed: signed}
}

func (v Vote) value(topic string) attribute.Value {
	digest := missing("not_exposed")
	if d, ok := digestOf(topic); ok {
		digest = attribute.StringValue(d)
	}
	signed := missing("not_exposed")
	if root, err := v.signed.HashTreeRoot(); err == nil {
		signed = attribute.StringValue(hexBytes(root[:]))
	}
	slot := attribute.Int64("slot", int64(v.slot)) // lint:ignore uintcast -- sampled votes are within 2^53
	if v.kind == KindPTC {
		return attribute.MapValue(
			attribute.String("kind", KindPTC),
			attribute.KeyValue{Key: "fork_digest", Value: digest},
			slot,
			attribute.String("validator_index", strconv.FormatUint(v.index, 10)),
			attribute.String("beacon_block_root", hexBytes(v.root[:])),
			attribute.Bool("payload_present", v.present),
			attribute.Bool("blob_data_available", v.blobs),
			attribute.KeyValue{Key: "signed_vote_root", Value: signed},
		)
	}
	return attribute.MapValue(
		attribute.String("kind", KindAttestation),
		attribute.KeyValue{Key: "fork_digest", Value: digest},
		slot,
		attribute.String("committee_index", strconv.FormatUint(v.committee, 10)),
		attribute.String("attester_index", strconv.FormatUint(v.index, 10)),
		attribute.String("beacon_block_root", hexBytes(v.root[:])),
		attribute.KeyValue{Key: "signed_vote_root", Value: signed},
	)
}

func VoteKindOfTopic(topic string) string {
	switch {
	case strings.Contains(topic, "/payload_attestation_message/"):
		return KindPTC
	case strings.Contains(topic, "/beacon_attestation_"):
		return KindAttestation
	}
	return ""
}

func digestOf(topic string) (string, bool) {
	parts := strings.Split(topic, "/")
	if len(parts) < 4 || parts[1] != "eth2" || len(parts[2]) != 8 || strings.Trim(parts[2], "0123456789abcdef") != "" {
		return "", false
	}
	return "0x" + parts[2], true
}

func routeOf(topic string) (string, uint64, bool) {
	digest, ok := digestOf(topic)
	if !ok {
		return "", 0, false
	}
	name, found := strings.CutPrefix(strings.Split(topic, "/")[3], "beacon_attestation_")
	subnet, err := strconv.ParseUint(name, 10, 64)
	if !found || err != nil || subnet >= maxSubnets {
		return "", 0, false
	}
	return digest, subnet, true
}

func subnetOf(topic string) attribute.KeyValue {
	if _, subnet, ok := routeOf(topic); ok {
		return attribute.Int64("eth.cl.attestation_subnet", int64(subnet)) // lint:ignore uintcast -- below 64
	}
	return attribute.KeyValue{Key: "eth.cl.attestation_subnet", Value: missing("not_exposed")}
}

type delivery struct {
	r        *recorder
	at       time.Time
	topic    string
	gossipID string
}

type deliveryKey struct{}

// The timestamp of the delivery, taken before the vote is decoded and carried to where its slot is known.
func Delivered(ctx context.Context, kind, topic, gossipID string) context.Context {
	r := voteRecorder(kind)
	if r == nil || gossipID == "" {
		return ctx
	}
	return context.WithValue(ctx, deliveryKey{}, &delivery{r: r, at: time.Now(), topic: topic, gossipID: gossipID})
}

func VoteReceived(ctx context.Context, v Vote) {
	if v.kind == "" {
		return
	}
	d, _ := ctx.Value(deliveryKey{}).(*delivery)
	if d == nil || d.r.kind != v.kind || !d.r.sampled(v.slot) {
		return
	}
	r := d.r
	// The attestation topic names the subnet, so a copy on another route is its own first receipt.
	receipt, first := r.observe(d.topic+d.gossipID, d.at)
	if !first {
		return
	}
	r.submit("eth.cl.object_received", func() {
		attrs := []attribute.KeyValue{
			r.ref("eth.cl.receipt", receipt),
			attribute.String("eth.cl.object_kind", v.kind),
			message(d.topic, d.gossipID),
			attribute.String("eth.cl.source", "gossip"),
			r.point("eth.cl.received", d.at),
			{Key: "eth.cl.object", Value: v.value(d.topic)},
		}
		if v.kind == KindAttestation {
			attrs = append(attrs, subnetOf(d.topic))
		}
		r.emit("eth.cl.object_received", d.at, "", attrs...)
	})
}

// The handoff of one signed vote to the broadcaster, republished marks a vote this node first got from a peer.
func VoteHandoff(ctx context.Context, v Vote, republished bool) context.Context {
	r := voteRecorder(v.kind)
	if r == nil || !r.sampled(v.slot) {
		return ctx
	}
	p := &Publication{r: r, vote: v, role: roleSubmission, handoff: time.Now()}
	if republished {
		p.role = roleRepublication
	}
	p.mu.Lock()
	p.timer = time.AfterFunc(summaryTimeoutSlots*r.slotDuration, p.expire)
	p.mu.Unlock()
	return context.WithValue(ctx, publicationKey{}, p)
}

const (
	voteStageless    = "Not applicable, an individual vote has no such operation"
	voteValidation   = "Not exposed, validation follows the receipt in the same gossipsub validator callback and is outside this profile"
	voteReceiptRules = " The timestamp is taken at the top of the callback, before the chain start and fork digest gates and before decoding, and is carried to the point after decodePubsubMessage where the vote fields are read. The record is built and hashed on a worker afterwards and keeps that timestamp. A delivery this node does not decode gets no receipt, which is every delivery during initial sync, before chain start and on a topic of another fork digest. Gossipsub has already decompressed the payload once to compute the message ID, dropped copies it has seen and passed the message through its own validation queue. gossip_id is the 20 byte message-id of consensus-specs v1.7.0-beta.4 specs/altair/p2p-interface.md computed by beacon-chain/p2p MsgID and written as 0x hex. signed_vote_root is the hash tree root of the decoded signed container, computed only for a vote of a measured slot. Only gossip deliveries from other peers are covered. A vote submitted over the validator RPC or the beacon API is not a receipt"
	voteResultRules  = " A vote publication still open two slots after its handoff is closed as pending with cause expired, the broadcast goes on and its result is not reported"
)

func (r *recorder) emitVoteContext(c Context, slots []uint64) {
	positions := make([]attribute.Value, len(slots))
	for i, position := range slots {
		positions[i] = attribute.Int64Value(int64(position)) // lint:ignore uintcast -- below 64
	}
	sampling := []attribute.KeyValue{
		attribute.Int64("slots_per_epoch", int64(r.slotsPerEpoch)), // lint:ignore uintcast -- at most 64
		attribute.Slice("slot_positions", positions...),
	}
	roles := []attribute.Value{attribute.StringValue(roleSubmission), attribute.StringValue(roleRepublication)}
	hooks := []attribute.KeyValue{
		hook("handoff", "available", "The handoff of one signed PayloadAttestationMessage to beacon-chain/p2p Broadcast by the validator RPC and the beacon API, before SSZ and snappy encoding. Each message of a batch is its own handoff. These are api_submission, this node holds no proof that the caller is its own validator client. The pending payload attestation queue hands off a vote it got from a peer before its block as republication. The slot of the signed message decides whether the vote is measured"),
		hook("network_result", "available", resultHook+voteResultRules),
		hook("receipt", "available", "beacon-chain/sync wrapAndReportValidation, the gossipsub topic validator callback of the payload_attestation_message topic."+voteReceiptRules),
		hook("decode", "available", "beacon-chain/sync validatePayloadAttestation decodePubsubMessage, snappy and SSZ together, inline in the gossipsub validator callback after the receipt timestamp and before the receipt record. Its duration is not reported"),
		hook("validation", "not_exposed", voteValidation),
		hook("import", "not_applicable", voteStageless),
		hook("payload_available", "not_applicable", voteStageless),
		hook("execution_validation", "not_applicable", voteStageless),
	}
	attrs := r.contextBase(c, VoteInstrumentationRevision)
	if r.kind == KindAttestation {
		hooks[0] = hook("handoff", "available", "The handoff of one signed SingleAttestation to beacon-chain/p2p BroadcastAttestation, before the subnet peer search and SSZ and snappy encoding. The fork digest and the subnet are the ones the broadcaster picked at that point. The validator RPC and the beacon API hand off as api_submission, this node holds no proof that the caller is its own validator client. The pending attestation queue hands off a vote it got from a peer before its block as republication. The slot of the signed attestation decides whether the vote is measured. A pre-Electra Attestation with one aggregation bit is not covered")
		hooks[1] = hook("network_result", "available", resultHook+voteResultRules+". The attestation broadcast runs on its own goroutine for up to one epoch and searches for a subnet peer before it encodes. An attestation that is too old by then is not published, which is a local failed result with reason other")
		hooks[2] = hook("receipt", "available", "beacon-chain/sync wrapAndReportValidation, the gossipsub topic validator callback of a beacon_attestation subnet topic."+voteReceiptRules+". attestation_subnet is the subnet of the topic the delivery came on. There is no aggregator only filter before the receipt")
		hooks[3] = hook("decode", "available", "beacon-chain/sync validateCommitteeIndexBeaconAttestation decodePubsubMessage, snappy and SSZ together, inline in the gossipsub validator callback after the receipt timestamp and before the receipt record. Its duration is not reported")
		attrs = append(attrs,
			attribute.Map("eth.cl.attestation_sampling", sampling...),
			hook("eth.cl.attestation_subscriptions", "available", "beacon-chain/sync subscribeWithBase after pubsub Topic.Subscribe returns, and unSubscribeFromTopic after Subscription.Cancel, for beacon_attestation subnet topics. Subscribe returns once the gossipsub event loop has added the subscription, Cancel hands the removal to that loop, so an unsubscribe is observed when it is requested. Membership is tracked from process start, a snapshot opens the stream of each fork digest and is repeated at every epoch start. A request that changes nothing is not reported. A record the export queue drops leaves a gap in subscription_seq until the next snapshot"),
		)
	} else {
		attrs = append(attrs, attribute.Map("eth.cl.ptc_sampling", sampling...))
	}
	attrs = append(attrs,
		attribute.Slice("eth.cl.coverage", attribute.MapValue(
			attribute.String("object_kind", r.kind),
			attribute.Map("hooks", hooks...),
			attribute.String("receipt_after_decompression", "yes"),
			attribute.String("receipt_after_deduplication", "yes"),
			attribute.String("receipt_after_validation_queue", "yes"),
			attribute.Slice("receive_sources", attribute.StringValue("gossip")),
			attribute.Slice("publication_roles", roles...),
			attribute.String("receipt_identity", "gossip_id"),
		)),
		attribute.Map("eth.cl.limits",
			attribute.Int("dedup_slots", voteWindowSlots),
			attribute.Int("max_tracked_receipts", r.limit),
			attribute.Int("summary_timeout_slots", summaryTimeoutSlots),
		),
	)
	r.emit("eth.cl.context", time.Now(), "", attrs...)
}
