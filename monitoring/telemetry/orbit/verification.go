package orbittel

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"github.com/OffchainLabs/prysm/v7/consensus-types/primitives"
	"go.opentelemetry.io/otel/attribute"
)

type Verification struct {
	r         *recorder
	id        string
	slot      uint64
	root      [32]byte
	clAttempt string
	clMissing string
	closed    atomic.Bool
}

type verificationKey struct{}

func Verifying(ctx context.Context, slot primitives.Slot, blockRoot [32]byte, clAttempt, clMissing string) (context.Context, *Verification) {
	r := active.Load()
	if r == nil {
		return ctx, nil
	}
	v := &Verification{r: r, id: r.nextID("verify"), slot: uint64(slot), root: blockRoot, clAttempt: clAttempt, clMissing: clMissing}
	return context.WithValue(ctx, verificationKey{}, v), v
}

func VerificationFrom(ctx context.Context) *Verification {
	v, _ := ctx.Value(verificationKey{}).(*Verification)
	return v
}

func (v *Verification) Valid(started time.Time, attestations int, signatures, fresh, hits uint64) {
	if v == nil || !v.closed.CompareAndSwap(false, true) {
		return
	}
	now := time.Now()
	start, finish := v.r.point("eth.orbit.started", started), v.r.point("eth.orbit.finished", now)
	if attestations == 0 {
		start, finish = gap("eth.orbit.started", notApplicable), gap("eth.orbit.finished", notApplicable)
	}
	v.emit(now, "valid", reasonNone, start, finish, "complete",
		count("eth.orbit.input_signatures", signatures),
		count("eth.orbit.fresh_verifications", fresh),
		count("eth.orbit.cache_hits", hits),
	)
}

func (v *Verification) Failed(started time.Time, fresh, hits uint64, invalid bool) {
	if v == nil || !v.closed.CompareAndSwap(false, true) {
		return
	}
	now := time.Now()
	outcome, reason := "failed", "other"
	if invalid {
		outcome, reason = "invalid", "invalid_signature"
	}
	v.emit(now, outcome, reason, v.r.point("eth.orbit.started", started), v.r.point("eth.orbit.finished", now), "complete",
		gap("eth.orbit.input_signatures", notExposed),
		count("eth.orbit.fresh_verifications", fresh),
		count("eth.orbit.cache_hits", hits),
	)
}

func (v *Verification) Done(err error) {
	if v == nil || !v.closed.CompareAndSwap(false, true) {
		return
	}
	reason := "early_gate"
	if errors.Is(err, context.Canceled) {
		reason = "cancelled"
	}
	v.emit(time.Now(), notReached, reason, gap("eth.orbit.started", notReached), gap("eth.orbit.finished", notReached), notReached,
		gap("eth.orbit.input_signatures", notExposed),
		gap("eth.orbit.fresh_verifications", notReached),
		gap("eth.orbit.cache_hits", notReached),
	)
}

func (v *Verification) emit(now time.Time, outcome, reason string, started, finished attribute.KeyValue, coverage string, counts ...attribute.KeyValue) {
	r := v.r
	r.emit("eth.orbit.block_verification", now, errorType(outcome == "invalid" || outcome == "failed", outcome, reason), append([]attribute.KeyValue{
		r.ref("eth.orbit.attempt", v.id),
		count("eth.orbit.slot", v.slot),
		root("eth.orbit.block_root", v.root),
		r.refOr("eth.orbit.cl_processing", v.clAttempt, v.clMissing),
		r.closed(now, "resolved"),
		attribute.String("eth.orbit.outcome", outcome),
		attribute.String("eth.orbit.reason", reason),
		started,
		finished,
		attribute.String("eth.orbit.counts_coverage", coverage),
	}, counts...)...)
}
