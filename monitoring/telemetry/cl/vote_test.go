package cltel

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	fieldparams "github.com/OffchainLabs/prysm/v7/config/fieldparams"
	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"github.com/OffchainLabs/prysm/v7/monitoring/telemetry"
	ethpb "github.com/OffchainLabs/prysm/v7/proto/prysm/v1alpha1"
	"github.com/OffchainLabs/prysm/v7/testing/require"
	"github.com/prometheus/client_golang/prometheus"
	"go.opentelemetry.io/otel/exporters/otlp/otlplog/otlploghttp"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	"google.golang.org/protobuf/proto"
)

const (
	testDigest = "01020304"
	testSlot   = 12 * time.Second
	// Set to a directory to keep the OTLP requests for the validators of the measurement spec.
	dumpEnv = "CL_VOTE_TELEMETRY_DUMP"
)

type record struct {
	event     string
	contextID string
	seq       int64
	timestamp uint64
	data      map[string]any
}

type harness struct {
	t      *testing.T
	em     *telemetry.Emitter
	mu     sync.Mutex
	bodies [][]byte
}

func newHarness(t *testing.T, families ...string) *harness {
	t.Setenv("OTEL_RESOURCE_ATTRIBUTES", "eth.node.id=test-node")
	membership.Lock()
	membership.subnets = make(map[string]uint64)
	membership.Unlock()
	h := &harness{t: t}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		body, err := io.ReadAll(req.Body)
		if err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		h.mu.Lock()
		h.bodies = append(h.bodies, body)
		h.mu.Unlock()
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	exporter, err := otlploghttp.New(t.Context(), otlploghttp.WithEndpointURL(server.URL+"/v1/logs"), otlploghttp.WithInsecure())
	require.NoError(t, err)
	h.em, err = telemetry.New(t.Context(), telemetry.Config{Families: families, ServiceName: "prysm-bn", Exporter: exporter})
	require.NoError(t, err)
	t.Cleanup(func() {
		StopVotes(time.Now().Add(time.Minute))
		require.NoError(t, h.em.Shutdown(context.Background()))
		server.Close()
	})
	return h
}

// A genesis 100 slots back puts the node clock at position 4 of the fourth epoch of 32 slots.
func (h *harness) start(slotsPerEpoch uint64, ptcSlots, attestationSlots []uint64) {
	StartVotes(h.em, Context{
		GenesisValidatorsRoot: [32]byte{1},
		GenesisTime:           time.Now().Add(-100 * testSlot),
		SlotDuration:          testSlot,
		ClientCommit:          "test",
	}, slotsPerEpoch, ptcSlots, attestationSlots)
}

func (h *harness) records() []record {
	h.t.Helper()
	for _, r := range []*recorder{ptcVotes.Load(), attestationVotes.Load()} {
		if r != nil {
			done := make(chan struct{})
			r.work <- job{run: func() { close(done) }}
			<-done
		}
	}
	require.NoError(h.t, h.em.Flush(context.Background()))
	h.mu.Lock()
	defer h.mu.Unlock()
	var records []record
	for i, body := range h.bodies {
		if dir := os.Getenv(dumpEnv); dir != "" {
			name := strings.ReplaceAll(h.t.Name(), "/", "_")
			require.NoError(h.t, os.WriteFile(filepath.Join(dir, fmt.Sprintf("%s-%03d.bin", name, i)), body, 0o600))
		}
		request := &collogpb.ExportLogsServiceRequest{}
		require.NoError(h.t, proto.Unmarshal(body, request))
		for _, resource := range request.GetResourceLogs() {
			for _, scope := range resource.GetScopeLogs() {
				for _, log := range scope.GetLogRecords() {
					r := record{event: log.GetEventName(), timestamp: log.GetTimeUnixNano(), data: make(map[string]any)}
					for _, kv := range log.GetAttributes() {
						switch key := kv.GetKey(); {
						case key == "eth.telemetry.context_id":
							r.contextID = kv.GetValue().GetStringValue()
						case key == "eth.telemetry.event_seq":
							r.seq = kv.GetValue().GetIntValue()
						case strings.HasPrefix(key, "eth.cl."):
							r.data[strings.TrimPrefix(key, "eth.cl.")] = plain(kv.GetValue())
						}
					}
					records = append(records, r)
				}
			}
		}
	}
	return records
}

func plain(v *commonpb.AnyValue) any {
	switch value := v.GetValue().(type) {
	case *commonpb.AnyValue_StringValue:
		return value.StringValue
	case *commonpb.AnyValue_BoolValue:
		return value.BoolValue
	case *commonpb.AnyValue_IntValue:
		return value.IntValue
	case *commonpb.AnyValue_ArrayValue:
		items := make([]any, 0, len(value.ArrayValue.GetValues()))
		for _, item := range value.ArrayValue.GetValues() {
			items = append(items, plain(item))
		}
		return items
	case *commonpb.AnyValue_KvlistValue:
		fields := make(map[string]any)
		for _, kv := range value.KvlistValue.GetValues() {
			fields[kv.GetKey()] = plain(kv.GetValue())
		}
		return fields
	}
	return nil
}

func of(records []record, event, kind string) []record {
	var matched []record
	for _, r := range records {
		if r.event == event && (kind == "" || r.data["object_kind"] == kind) {
			matched = append(matched, r)
		}
	}
	return matched
}

func field(t *testing.T, value any, path ...string) any {
	t.Helper()
	for _, key := range path {
		fields, ok := value.(map[string]any)
		require.Equal(t, true, ok, "no map at %s of %v", key, path)
		value = fields[key]
	}
	return value
}

func ptcMessage(slot primitives.Slot, validator primitives.ValidatorIndex) *ethpb.PayloadAttestationMessagePQ {
	return &ethpb.PayloadAttestationMessagePQ{
		ValidatorIndex: validator,
		Data:           &ethpb.PayloadAttestationData{BeaconBlockRoot: make([]byte, 32), Slot: slot, PayloadPresent: true},
		Signature:      make([]byte, fieldparams.XMSSSignatureLength),
	}
}

func attestation(slot primitives.Slot, attester primitives.ValidatorIndex) *ethpb.SingleAttestationPQ {
	return &ethpb.SingleAttestationPQ{
		CommitteeId:   3,
		AttesterIndex: attester,
		Data: &ethpb.AttestationData{
			Slot:            slot,
			BeaconBlockRoot: make([]byte, 32),
			Source:          &ethpb.Checkpoint{Root: make([]byte, 32)},
			Target:          &ethpb.Checkpoint{Root: make([]byte, 32)},
		},
		Signature: make([]byte, fieldparams.XMSSSignatureLength),
	}
}

const ptcTopic = "/eth2/" + testDigest + "/payload_attestation_message/ssz_snappy"

func subnetTopic(subnet uint64) string {
	return fmt.Sprintf("/eth2/%s/beacon_attestation_%d/ssz_snappy", testDigest, subnet)
}

func deliver(topic, gossipID string, v func() Vote) {
	VoteReceived(Delivered(context.Background(), VoteKindOfTopic(topic), topic, gossipID), v())
}

// The broadcaster's calls around one publish, the validator callback runs inside it.
func publish(ctx context.Context, topic string, data []byte, gossipID string, err error) {
	p := Claim(ctx, strings.TrimSuffix(topic, "/ssz_snappy"))
	p.Encoded(topic)
	published := PublicationFrom(ctx)
	published.Before(topic, data)
	if gossipID != "" {
		PublishValidated(data, gossipID)
	}
	published.After()
	p.Done(ctx, err)
}

func TestVotes_PTCProfile(t *testing.T) {
	h := newHarness(t, telemetry.FamilyCLPTC)
	h.start(32, []uint64{6, 10, 18, 26}, nil)
	require.Equal(t, true, VotesEnabled())
	require.Equal(t, (*recorder)(nil), attestationVotes.Load())

	before := time.Now()
	deliver(ptcTopic, "id-sampled", func() Vote { return PTCVote(ptcMessage(6, 11)) })
	after := time.Now()
	deliver(ptcTopic, "id-unsampled", func() Vote { return PTCVote(ptcMessage(7, 12)) })
	// A vote of a measured slot that arrives two epochs late keeps its place in the sample.
	deliver(ptcTopic, "id-late", func() Vote { return PTCVote(ptcMessage(32+10, 13)) })
	// The same delivery again is not a second first receipt.
	deliver(ptcTopic, "id-sampled", func() Vote { return PTCVote(ptcMessage(6, 11)) })
	// The other profile is off, its votes are not built and its topic is not captured.
	require.Equal(t, Vote{}, AttestationVote(attestation(6, 1)))
	deliver(subnetTopic(1), "id-att", func() Vote { return AttestationVote(attestation(6, 1)) })

	msg := ptcMessage(26, 14)
	publish(VoteHandoff(context.Background(), PTCVote(msg), false), ptcTopic, []byte{1, 2, 3}, "id-pub", nil)
	unsampled := VoteHandoff(context.Background(), PTCVote(ptcMessage(27, 15)), false)
	require.Equal(t, (*Publication)(nil), Unclaimed(unsampled))

	records := h.records()
	contexts := of(records, "eth.cl.context", "")
	require.Equal(t, 1, len(contexts))
	require.Equal(t, ptcContextID, contexts[0].contextID)
	require.DeepEqual(t, map[string]any{"slots_per_epoch": int64(32), "slot_positions": []any{int64(6), int64(10), int64(18), int64(26)}}, contexts[0].data["ptc_sampling"])
	require.DeepEqual(t, map[string]any{"dedup_slots": int64(4), "max_tracked_receipts": int64(4096), "summary_timeout_slots": int64(2)}, contexts[0].data["limits"])
	_, hasAttestationSampling := contexts[0].data["attestation_sampling"]
	require.Equal(t, false, hasAttestationSampling)
	coverage := contexts[0].data["coverage"].([]any)
	require.Equal(t, 1, len(coverage))
	require.Equal(t, KindPTC, field(t, coverage[0], "object_kind"))
	require.Equal(t, "gossip_id", field(t, coverage[0], "receipt_identity"))
	require.Equal(t, "not_applicable", field(t, coverage[0], "hooks", "import", "status"))
	require.DeepEqual(t, []any{"api_submission", "republication"}, field(t, coverage[0], "publication_roles"))

	receipts := of(records, "eth.cl.object_received", "")
	require.Equal(t, 2, len(receipts))
	first := receipts[0]
	require.Equal(t, ptcContextID, first.contextID)
	require.Equal(t, KindPTC, first.data["object_kind"])
	require.Equal(t, "gossip", first.data["source"])
	require.Equal(t, ptcTopic, field(t, first.data, "message", "topic"))
	require.Equal(t, "0x69642d73616d706c6564", field(t, first.data, "message", "gossip_id"))
	require.Equal(t, int64(6), field(t, first.data, "object", "slot"))
	require.Equal(t, "0x"+testDigest, field(t, first.data, "object", "fork_digest"))
	require.Equal(t, "11", field(t, first.data, "object", "validator_index"))
	require.Equal(t, true, field(t, first.data, "object", "payload_present"))
	require.Equal(t, false, field(t, first.data, "object", "blob_data_available"))
	root, err := ptcMessage(6, 11).HashTreeRoot()
	require.NoError(t, err)
	require.Equal(t, hexBytes(root[:]), field(t, first.data, "object", "signed_vote_root"))
	_, hasSubnet := first.data["attestation_subnet"]
	require.Equal(t, false, hasSubnet)
	// The record carries the time of the delivery hook, not of the worker that built it.
	require.Equal(t, fmt.Sprint(first.timestamp), field(t, first.data, "received", "unix_ns"))
	require.Equal(t, true, first.timestamp >= uint64(before.UnixNano()) && first.timestamp <= uint64(after.UnixNano()))
	require.Equal(t, int64(42), field(t, receipts[1].data, "object", "slot"))

	publications := of(records, "eth.cl.object_publication", "")
	require.Equal(t, 1, len(publications))
	pub := publications[0].data
	require.Equal(t, "api_submission", pub["role"])
	require.Equal(t, "unknown", field(t, pub, "origin", "basis"))
	require.Equal(t, "accepted", field(t, pub, "result", "outcome"))
	require.Equal(t, "network", field(t, pub, "result", "stage"))
	require.Equal(t, "resolved", field(t, pub, "closed", "cause"))
	require.Equal(t, "0x69642d707562", field(t, pub, "message", "gossip_id"))
	require.Equal(t, int64(26), field(t, pub, "object", "slot"))
	require.Equal(t, 0, len(of(records, "eth.cl.attestation_subscription", "")))
}

func TestVotes_AttestationProfile(t *testing.T) {
	h := newHarness(t, telemetry.FamilyCLAttestation)
	// Subscribed before the recorder runs, the opening snapshot has to hold them.
	SubnetMembership(subnetTopic(0), true)
	SubnetMembership(subnetTopic(1), true)
	SubnetMembership("/eth2/"+testDigest+"/beacon_block/ssz_snappy", true)
	h.start(32, nil, []uint64{8, 24})
	require.Equal(t, (*recorder)(nil), ptcVotes.Load())
	require.Equal(t, Vote{}, PTCVote(ptcMessage(8, 1)))

	// The node clock is at position 4, which is not measured, the history still runs.
	SubnetMembership(subnetTopic(2), true)
	SubnetMembership(subnetTopic(2), true)
	SubnetMembership(subnetTopic(5), false)
	SubnetMembership(subnetTopic(2), false)
	SubnetMembership("/eth2/0a0b0c0d/beacon_attestation_7/ssz_snappy", true)
	attestationVotes.Load().snapshotStreams()

	deliver(subnetTopic(1), "id-a", func() Vote { return AttestationVote(attestation(8, 21)) })
	// The same vote on another subnet is a receipt of its own.
	deliver(subnetTopic(0), "id-a", func() Vote { return AttestationVote(attestation(8, 21)) })
	deliver(subnetTopic(1), "id-b", func() Vote { return AttestationVote(attestation(9, 22)) })
	deliver(subnetTopic(1), "id-late", func() Vote { return AttestationVote(attestation(24, 23)) })
	bls := &ethpb.SingleAttestation{CommitteeId: 1, AttesterIndex: 24, Data: attestation(8, 0).Data, Signature: make([]byte, 96)}
	deliver(subnetTopic(1), "id-bls", func() Vote { return AttestationVote(bls) })
	deliver(subnetTopic(1), "id-phase0", func() Vote { return AttestationVote(&ethpb.Attestation{Data: attestation(8, 0).Data}) })

	submitted := attestation(8, 30)
	publish(VoteHandoff(context.Background(), AttestationVote(submitted), false), subnetTopic(1), []byte{4, 5, 6}, "id-pub", nil)
	// Gossipsub skipped validation, the accepted return is kept and no message ID is made up.
	publish(VoteHandoff(context.Background(), AttestationVote(attestation(24, 31)), true), subnetTopic(1), []byte{7, 8, 9}, "", nil)
	// Too old by the time a subnet peer was found, the carried handoff is closed as a local failure.
	stale := VoteHandoff(context.Background(), AttestationVote(attestation(8, 32)), false)
	carried := WithPublication(context.Background(), Unclaimed(stale))
	Unclaimed(carried).Refused()
	ctx, cancel := context.WithCancel(VoteHandoff(context.Background(), AttestationVote(attestation(8, 33)), false))
	cancel()
	cancelled := Claim(ctx, strings.TrimSuffix(subnetTopic(1), "/ssz_snappy"))
	cancelled.Encoded(subnetTopic(1))
	cancelled.Done(ctx, context.Canceled)

	records := h.records()
	contexts := of(records, "eth.cl.context", "")
	require.Equal(t, 1, len(contexts))
	require.Equal(t, attestationContextID, contexts[0].contextID)
	require.DeepEqual(t, map[string]any{"slots_per_epoch": int64(32), "slot_positions": []any{int64(8), int64(24)}}, contexts[0].data["attestation_sampling"])
	require.Equal(t, "available", field(t, contexts[0].data, "attestation_subscriptions", "status"))
	require.DeepEqual(t, map[string]any{"dedup_slots": int64(4), "max_tracked_receipts": int64(16384), "summary_timeout_slots": int64(2)}, contexts[0].data["limits"])
	_, hasPTCSampling := contexts[0].data["ptc_sampling"]
	require.Equal(t, false, hasPTCSampling)

	receipts := of(records, "eth.cl.object_received", "")
	require.Equal(t, 4, len(receipts))
	require.Equal(t, int64(1), receipts[0].data["attestation_subnet"])
	require.Equal(t, int64(0), receipts[1].data["attestation_subnet"])
	require.Equal(t, field(t, receipts[0].data, "object", "signed_vote_root"), field(t, receipts[1].data, "object", "signed_vote_root"))
	require.Equal(t, "3", field(t, receipts[0].data, "object", "committee_index"))
	require.Equal(t, "21", field(t, receipts[0].data, "object", "attester_index"))
	require.Equal(t, int64(24), field(t, receipts[2].data, "object", "slot"))
	require.Equal(t, "24", field(t, receipts[3].data, "object", "attester_index"))

	publications := of(records, "eth.cl.object_publication", "")
	require.Equal(t, 4, len(publications))
	require.Equal(t, "api_submission", publications[0].data["role"])
	require.Equal(t, int64(1), publications[0].data["attestation_subnet"])
	require.Equal(t, "accepted", field(t, publications[0].data, "result", "outcome"))
	require.Equal(t, "republication", publications[1].data["role"])
	require.Equal(t, "accepted", field(t, publications[1].data, "result", "outcome"))
	require.Equal(t, "not_exposed", field(t, publications[1].data, "message", "missing"))
	require.Equal(t, "failed", field(t, publications[2].data, "result", "outcome"))
	require.Equal(t, "local", field(t, publications[2].data, "result", "stage"))
	require.Equal(t, "other", field(t, publications[2].data, "result", "reason"))
	require.Equal(t, "not_reached", field(t, publications[2].data, "invoked", "missing"))
	require.Equal(t, "not_exposed", field(t, publications[2].data, "attestation_subnet", "missing"))
	require.Equal(t, "not_exposed", field(t, publications[2].data, "object", "fork_digest", "missing"))
	require.Equal(t, "cancelled", field(t, publications[3].data, "result", "outcome"))

	history := of(records, "eth.cl.attestation_subscription", "")
	type change struct {
		digest    string
		seq       int64
		operation string
		subnets   []any
	}
	var got []change
	for _, r := range history {
		require.Equal(t, fmt.Sprint(r.timestamp), field(t, r.data, "observed", "unix_ns"))
		got = append(got, change{r.data["fork_digest"].(string), r.data["subscription_seq"].(int64), r.data["operation"].(string), r.data["subnets"].([]any)})
	}
	require.DeepEqual(t, []change{
		{"0x" + testDigest, 0, "snapshot", []any{int64(0), int64(1)}},
		{"0x" + testDigest, 1, "subscribe", []any{int64(2)}},
		{"0x" + testDigest, 2, "unsubscribe", []any{int64(2)}},
		{"0x0a0b0c0d", 0, "snapshot", []any{int64(7)}},
		{"0x" + testDigest, 3, "snapshot", []any{int64(0), int64(1)}},
		{"0x0a0b0c0d", 1, "snapshot", []any{int64(7)}},
	}, got)
}

func TestVotes_BothProfilesOverlap(t *testing.T) {
	h := newHarness(t, telemetry.FamilyCLPTC, telemetry.FamilyCLAttestation)
	h.start(8, []uint64{0, 1, 2, 3, 4, 5, 6, 7}, []uint64{2, 6})
	deliver(ptcTopic, "id-p1", func() Vote { return PTCVote(ptcMessage(5, 1)) })
	deliver(ptcTopic, "id-p2", func() Vote { return PTCVote(ptcMessage(6, 2)) })
	deliver(subnetTopic(4), "id-a1", func() Vote { return AttestationVote(attestation(5, 3)) })
	deliver(subnetTopic(4), "id-a2", func() Vote { return AttestationVote(attestation(6, 4)) })
	// A vote on the other profile's topic is not taken for one of this profile.
	deliver(ptcTopic, "id-cross", func() Vote { return AttestationVote(attestation(6, 5)) })

	records := h.records()
	contexts := of(records, "eth.cl.context", "")
	require.Equal(t, 2, len(contexts))
	require.Equal(t, ptcContextID, contexts[0].contextID)
	// A profile without its flag measures every slot and says so.
	require.DeepEqual(t, []any{int64(0), int64(1), int64(2), int64(3), int64(4), int64(5), int64(6), int64(7)}, field(t, contexts[0].data, "ptc_sampling", "slot_positions"))
	require.DeepEqual(t, []any{int64(2), int64(6)}, field(t, contexts[1].data, "attestation_sampling", "slot_positions"))
	ptc, att := of(records, "eth.cl.object_received", KindPTC), of(records, "eth.cl.object_received", KindAttestation)
	require.Equal(t, 2, len(ptc))
	require.Equal(t, 1, len(att))
	require.Equal(t, ptcContextID, ptc[0].contextID)
	require.Equal(t, attestationContextID, att[0].contextID)
	require.Equal(t, int64(6), field(t, att[0].data, "object", "slot"))
	seen, receipts := make(map[int64]bool), make(map[any]bool)
	for _, r := range records {
		require.Equal(t, false, seen[r.seq])
		seen[r.seq] = true
		if r.event == "eth.cl.object_received" {
			// The profiles share the process ID, so their references must not collide.
			id := field(t, r.data, "receipt", "id")
			require.Equal(t, false, receipts[id])
			receipts[id] = true
		}
	}
}

func TestVotes_Disabled(t *testing.T) {
	h := newHarness(t, telemetry.FamilyCL)
	h.start(32, nil, nil)
	require.Equal(t, false, VotesEnabled())
	require.Equal(t, Vote{}, PTCVote(ptcMessage(6, 1)))
	require.Equal(t, Vote{}, AttestationVote(attestation(6, 1)))
	ctx := context.Background()
	require.Equal(t, ctx, Delivered(ctx, KindPTC, ptcTopic, "id"))
	require.Equal(t, ctx, VoteHandoff(ctx, PTCVote(ptcMessage(6, 1)), false))
	VoteReceived(ctx, AttestationVote(attestation(6, 1)))
	SubnetMembership(subnetTopic(3), true)
	require.Equal(t, 0, len(h.records()))
}

func TestVotes_BoundedReceipts(t *testing.T) {
	h := newHarness(t, telemetry.FamilyCLPTC)
	h.start(32, []uint64{6}, nil)
	r := ptcVotes.Load()
	r.limit = 2
	for i := range 4 {
		deliver(ptcTopic, fmt.Sprintf("id-%d", i), func() Vote { return PTCVote(ptcMessage(6, primitives.ValidatorIndex(i))) })
	}
	r.mu.Lock()
	slot, until, tracked := r.lastSlot, r.incompleteUntil, len(r.observations)
	r.mu.Unlock()
	require.Equal(t, 2, tracked)
	// The keys that did not fit could have been firsts until their window ends, receipts are withheld until then.
	require.Equal(t, slot+voteWindowSlots, until)

	// Every key expires with the window, a copy inside the loss horizon is tracked without a receipt.
	r.mu.Lock()
	r.genesis = r.genesis.Add(-voteWindowSlots * testSlot)
	r.incompleteUntil = slot + voteWindowSlots + 1
	r.mu.Unlock()
	deliver(ptcTopic, "id-withheld", func() Vote { return PTCVote(ptcMessage(6, 9)) })
	r.mu.Lock()
	withheld := r.observations[ptcTopic+"id-withheld"]
	tracked = len(r.observations)
	r.mu.Unlock()
	require.Equal(t, 1, tracked)
	require.Equal(t, "", withheld.receipt)

	// Past the horizon and the window a real delivery of an old key is a new first receipt.
	r.mu.Lock()
	r.genesis = r.genesis.Add(-voteWindowSlots * testSlot)
	r.mu.Unlock()
	deliver(ptcTopic, "id-0", func() Vote { return PTCVote(ptcMessage(6, 0)) })

	receipts := of(h.records(), "eth.cl.object_received", "")
	require.Equal(t, 3, len(receipts))
	require.Equal(t, "0", field(t, receipts[2].data, "object", "validator_index"))
}

func TestVotes_PublicationExpiry(t *testing.T) {
	h := newHarness(t, telemetry.FamilyCLAttestation)
	StartVotes(h.em, Context{GenesisTime: time.Now().Add(-100 * testSlot), SlotDuration: 20 * time.Millisecond, ClientCommit: "test"}, 32, nil, []uint64{8})
	// The broadcaster is still looking for a subnet peer two slots after the handoff.
	ctx := VoteHandoff(context.Background(), AttestationVote(attestation(8, 1)), false)
	pending := Unclaimed(ctx)
	require.Eventually(t, func() bool {
		pending.mu.Lock()
		defer pending.mu.Unlock()
		return pending.closed
	}, 5*time.Second, 5*time.Millisecond)
	// The publish that follows is not reported a second time.
	publish(ctx, subnetTopic(1), []byte{1}, "id-pub", nil)

	publications := of(h.records(), "eth.cl.object_publication", "")
	require.Equal(t, 1, len(publications))
	require.DeepEqual(t, map[string]any{"outcome": "pending"}, publications[0].data["result"])
	require.Equal(t, "expired", field(t, publications[0].data, "closed", "cause"))
	require.Equal(t, "not_reached", field(t, publications[0].data, "invoked", "missing"))
	require.Equal(t, "not_exposed", field(t, publications[0].data, "attestation_subnet", "missing"))
}

func TestVotes_PublicationRefusals(t *testing.T) {
	h := newHarness(t, telemetry.FamilyCLPTC, telemetry.FamilyCLAttestation)
	h.start(32, []uint64{8}, []uint64{8})
	// The broadcaster picked the route, then found the attestation too old to publish.
	stale := Unclaimed(VoteHandoff(context.Background(), AttestationVote(attestation(8, 1)), false))
	stale.Routed(strings.TrimSuffix(subnetTopic(5), "/ssz_snappy"))
	stale.Refused()
	// A fork digest error ends the broadcast of a queued vote before any route is known.
	Unclaimed(VoteHandoff(context.Background(), PTCVote(ptcMessage(8, 2)), true)).Refused()

	records := h.records()
	att := of(records, "eth.cl.object_publication", KindAttestation)
	require.Equal(t, 1, len(att))
	require.Equal(t, int64(5), att[0].data["attestation_subnet"])
	require.Equal(t, "0x"+testDigest, field(t, att[0].data, "object", "fork_digest"))
	require.Equal(t, "not_exposed", field(t, att[0].data, "message", "missing"))
	require.Equal(t, "not_reached", field(t, att[0].data, "invoked", "missing"))
	require.Equal(t, "failed", field(t, att[0].data, "result", "outcome"))
	require.Equal(t, "local", field(t, att[0].data, "result", "stage"))
	ptc := of(records, "eth.cl.object_publication", KindPTC)
	require.Equal(t, 1, len(ptc))
	require.Equal(t, "republication", ptc[0].data["role"])
	require.Equal(t, "not_exposed", field(t, ptc[0].data, "object", "fork_digest", "missing"))
	require.Equal(t, "other", field(t, ptc[0].data, "result", "reason"))
	require.Equal(t, "resolved", field(t, ptc[0].data, "closed", "cause"))
}

func TestVotes_QueueLoss(t *testing.T) {
	const event = "eth.cl.object_received"
	h := newHarness(t, telemetry.FamilyCLPTC)
	h.start(32, []uint64{6}, nil)
	r := ptcVotes.Load()
	capacity, shutdown := losses(t, event, telemetry.LossCapacity), losses(t, event, telemetry.LossShutdown)
	started, release := make(chan struct{}), make(chan struct{})
	r.work <- job{run: func() {
		close(started)
		<-release
	}}
	<-started
	for range voteQueueSize {
		r.submit(event, func() {})
	}
	ran := false
	r.submit(event, func() { ran = true })
	close(release)
	drained := make(chan struct{})
	r.work <- job{run: func() { close(drained) }}
	<-drained
	deliver(ptcTopic, "id-after", func() Vote { return PTCVote(ptcMessage(6, 11)) })

	records := h.records()
	require.Equal(t, false, ran)
	require.Equal(t, capacity+1, losses(t, event, telemetry.LossCapacity))
	receipts := of(records, event, "")
	require.Equal(t, 1, len(receipts))
	// No record was built for the lost observation, so it took no sequence number.
	require.Equal(t, int64(1), receipts[0].seq)

	// Work still queued at the deadline is counted, and nothing is queued behind the worker's last drain.
	busy, stopped := make(chan struct{}), make(chan struct{})
	r.work <- job{run: func() { <-busy }}
	r.submit(event, func() { ran = true })
	go func() {
		StopVotes(time.Now().Add(-time.Second))
		close(stopped)
	}()
	require.Eventually(t, func() bool { return r.stopBy.Load() != 0 }, 5*time.Second, time.Millisecond)
	close(busy)
	<-stopped
	r.submit(event, func() { ran = true })
	require.Equal(t, false, ran)
	require.Equal(t, 0, len(r.work))
	require.Equal(t, shutdown+2, losses(t, event, telemetry.LossShutdown))
}

func losses(t *testing.T, event, reason string) float64 {
	t.Helper()
	families, err := prometheus.DefaultGatherer.Gather()
	require.NoError(t, err)
	for _, family := range families {
		if family.GetName() != "telemetry_observation_losses_total" {
			continue
		}
		for _, metric := range family.GetMetric() {
			labels := make(map[string]string)
			for _, label := range metric.GetLabel() {
				labels[label.GetName()] = label.GetValue()
			}
			if labels["event"] == event && labels["reason"] == reason {
				return metric.GetCounter().GetValue()
			}
		}
	}
	return 0
}
