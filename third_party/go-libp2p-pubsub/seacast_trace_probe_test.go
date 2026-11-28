package pubsub

import (
	"context"
	"strings"
	"testing"
	"time"

	pb "github.com/libp2p/go-libp2p-pubsub/pb"
)

// --- The probe: its answer's exemption, a probe settled at the writer, the promise's clock ---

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
