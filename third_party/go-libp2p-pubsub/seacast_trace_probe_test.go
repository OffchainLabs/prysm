package pubsub

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
	"github.com/libp2p/go-libp2p/core/network"
)

// --- The probe: its answer's exemption, a probe settled at the writer, the promise's clock ---

// TestSeacastTraceProbeExemption: the answerer's side of a probe, on a standalone queue with the
// dispatch-time cancel on. The peer holds the chunk by now (its holding came after its asks), so an
// answer of it is cancelled at the pop, except an answer to the peer's probe, once. In
// "ordinary-first" an ordinary answer of the same chunk is queued before the probe's answer is
// decided (seacastServeProbe's mark); in "probe-alone" only the probe's answer is.
func TestSeacastTraceProbeExemption(t *testing.T) {
	for _, ordinary := range []bool{true, false} {
		name := "probe-exemption-ordinary-first"
		if !ordinary {
			name = "probe-exemption-probe-alone"
		}
		t.Run(name, func(t *testing.T) {
			synctestTest(t, func(t *testing.T) {
				rec := newTraceRec()
				rec.id = seacastTestID
				root := strings.Repeat("e", haveRootLen)
				topic := "t"
				q := newRpcQueue(8)
				q.enableHave(seacastTestIndexOf, true, false)
				q.haveTheirs(root, bitsOf(3).Bytes())
				answer := func() *RPC {
					return &RPC{RPC: pb.RPC{Publish: []*pb.Message{{Data: seacastCell(root, 3), Topic: &topic}}}, solicited: true}
				}
				exemption := func() bool {
					q.queueMu.Lock()
					defer q.queueMu.Unlock()
					b := q.have.probeAnswers[root]
					return b != nil && b.Has(3)
				}
				rec.mark("the case: the peer holds chunk 3; answers of it queued", true)
				if ordinary {
					if err := q.Push(answer(), false); err != nil {
						t.Fatal(err)
					}
					rec.note("an ordinary answer of chunk 3 queued")
				}
				q.queueMu.Lock()
				q.have.probeAnswers = map[string]*haveBits{root: bitsOf(3)}
				q.queueMu.Unlock()
				if err := q.Push(answer(), false); err != nil {
					t.Fatal(err)
				}
				rec.note("the probe's answer of chunk 3 decided (its exemption marked) and queued; exemption %v", exemption())
				for k := 1; ; k++ {
					ctx, cancel := context.WithTimeout(context.Background(), 10*time.Millisecond)
					out, err := q.Pop(ctx)
					cancel()
					if err != nil {
						rec.note("pop %d: nothing more (%v)", k, err)
						break
					}
					rec.add("pop", out, "")
					rec.note("after pop %d: exemption %v", k, exemption())
				}
				rec.check(t, name, "# The probe answer's exemption (seacast_trace_probe_test.go, TestSeacastTraceProbeExemption/"+name+").\n"+
					"# A standalone queue; pop lines are what Pop returns. A cancelled entry is consumed inside Pop.\n")
			})
		})
	}
}

// probeSettledCase is one run of a probe at S's writer: with, the asks besides the probe in the
// same RPC; settle, whether the probe is settled while its RPC waits in the send delay; fail,
// whether the write fails (S's outgoing stream reset during the send delay); lose, whether the
// IWANT class loss takes every ask at the pop (the queue's askLoss).
type probeSettledCase struct {
	name               string
	with               []string
	settle, fail, lose bool
}

// TestSeacastTraceProbeSettled: S's probe of B, popped and held in the send delay (100ms). Settled
// there, it is taken out at the write: alone, nothing is written; beside another ask, the RPC goes
// without it. The trace records what is written and its size, the asks the write reports, and the
// probes it notifies as written. In "probe-write-fails" the write fails instead: nothing is reported.
// In "probe-lost" and "probe-settled-lost" the class loss takes the probe at the pop: a marker with
// no control carries the asks to the write, where they are reported and nothing is written.
func TestSeacastTraceProbeSettled(t *testing.T) {
	other := strings.Repeat("o", 32)
	cases := []probeSettledCase{
		{name: "probe-unsettled"},
		{name: "probe-settled-alone", settle: true},
		{name: "probe-unsettled-beside-ask", with: []string{encodeWant(other, 1)}},
		{name: "probe-settled-beside-ask", settle: true, with: []string{encodeWant(other, 1)}},
		{name: "probe-write-fails", fail: true},
		{name: "probe-lost", lose: true},
		{name: "probe-settled-lost", settle: true, lose: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			synctestTest(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				root := strings.Repeat("s", 32)
				s := newV05Scene(t, ctx, SpecV05All, "", 0, nil)
				s.rec.set(func(r *traceRec) { r.detail, r.sizes = true, true })
				q := s.queueOf()
				probe := encodeWantV2Probe(root, 5)
				traceOn(s.gs, func() {
					q.queueMu.Lock()
					asks, written := q.onAsks, q.onProbeWritten
					q.onAsks = func(mids []string, popped uint64, at time.Time) {
						s.rec.mu.Lock()
						ids := s.rec.ids(mids)
						s.rec.mu.Unlock()
						s.rec.note("the write reports asks [%s]", ids)
						if asks != nil {
							asks(mids, popped, at)
						}
					}
					q.onProbeWritten = func(mids []string) {
						s.rec.mu.Lock()
						ids := s.rec.ids(mids)
						s.rec.mu.Unlock()
						s.rec.note("probes notified written [%s]", ids)
						if written != nil {
							written(mids)
						}
					}
					if q.have.probeWaits == nil {
						q.have.probeWaits = map[string]struct{}{}
					}
					q.have.probeWaits[probe] = struct{}{}
					if c.lose {
						q.askLoss = func(ids []string) (kept, lost []string) { return nil, ids }
					}
					q.queueMu.Unlock()
				})
				s.psubs[0].sendDelay.Store(int64(100 * time.Millisecond))
				s.rec.mark("the case: S's probe of B popped and held in the send delay", true)
				traceOn(s.gs, func() {
					s.gs.sendRPC(s.B, rpcWithControl(nil, nil, []*pb.ControlIWant{{MessageIDs: append([]string{probe}, c.with...)}}, nil, nil, nil), false)
				})
				time.Sleep(10 * time.Millisecond)
				switch {
				case c.settle:
					q.queueMu.Lock()
					if q.have.probeSettled == nil {
						q.have.probeSettled = map[string]struct{}{}
					}
					q.have.probeSettled[probe] = struct{}{}
					q.queueMu.Unlock()
					s.rec.note("the probe settled during the send delay")
				case c.fail:
					traceStream(t, s.hosts[0], s.B, network.DirOutbound).Reset()
					s.rec.note("S's outgoing stream to B reset during the send delay")
				}
				time.Sleep(150 * time.Millisecond)
				s.psubs[0].sendDelay.Store(int64(traceWriteHold))
				s.rec.note("the send delay is over")
				s.rec.check(t, c.name, "# A probe at the writer (seacast_trace_probe_test.go, TestSeacastTraceProbeSettled/"+c.name+").\n")
			})
		})
	}
}

// TestSeacastTracePromiseClock: S asks B for an offered chunk that B never sends. The write report
// reaches the loop at once in "pickup-prompt", and 150ms late in "pickup-late" (the test holds it;
// under the 200ms after which the ask discipline asks again while no promise is open). The promise
// (400ms in v05Base) runs from the write either way: late, it falls due 250ms after the report is
// taken. Its break shows as B parked for the group (the core's park, k = 1).
func TestSeacastTracePromiseClock(t *testing.T) {
	for _, late := range []bool{false, true} {
		name := "promise-clock-pickup-prompt"
		if late {
			name = "promise-clock-pickup-late"
		}
		t.Run(name, func(t *testing.T) {
			synctestTest(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				other := strings.Repeat("c", 32)
				s := newV05Scene(t, ctx, SpecV05All, "", 0, nil)
				q := s.queueOf()
				type report struct {
					mids   []string
					popped uint64
					at     time.Time
				}
				held := make(chan report, 1)
				var deliver func([]string, uint64, time.Time)
				first := true
				traceOn(s.gs, func() {
					q.queueMu.Lock()
					deliver = q.onAsks
					q.onAsks = func(mids []string, popped uint64, at time.Time) {
						if first {
							first = false
							held <- report{mids, popped, at}
							return
						}
						deliver(mids, popped, at)
					}
					q.queueMu.Unlock()
				})
				s.rec.mark("the case: B offers chunk 0, S asks, B never sends it", true)
				topic := "t"
				traceOn(s.gs, func() {
					s.gs.HandleRPC(&RPC{RPC: pb.RPC{Control: &pb.ControlMessage{
						Ihave: []*pb.ControlIHave{{TopicID: &topic, MessageIDs: []string{encodeHave(other, bitsOf(0))}}},
					}}, from: s.B})
				})
				r := <-held
				written := r.at
				if late {
					time.Sleep(150 * time.Millisecond)
				}
				deliver(r.mids, r.popped, r.at)
				time.Sleep(time.Millisecond)
				taken := time.Now()
				s.rec.note("the report taken %v after the write", taken.Sub(written).Round(time.Millisecond))
				mid := r.mids[0]
				parked := func() (o bool) {
					traceOn(s.gs, func() { o = s.gs.peerParkedFor(s.B, mid) })
					return o
				}
				if parked() {
					t.Fatal("the scene: B parked before its promise fell due")
				}
				for !parked() {
					time.Sleep(time.Millisecond)
					if time.Since(written) > 2*time.Second {
						t.Fatal("B not parked within 2s of the write")
					}
				}
				s.rec.note("the promise broken (B parked for the group) %v after the write, %v after the report was taken",
					time.Since(written).Round(10*time.Millisecond), time.Since(taken).Round(10*time.Millisecond))
				s.rec.check(t, name, "# The promise's clock (seacast_trace_probe_test.go, TestSeacastTracePromiseClock/"+name+").\n")
			})
		})
	}
}
