package pubsub

import (
	"fmt"
)

// --- The toy's fault for the defences (seacast.md §4.6; the toy's node.py, --fault; part 4) ---
//
// On a node the harness draws as faulty (the toy's scenario_fail_select, the harness's set), the
// claim fault makes a liar: its holding of a coded group it takes part in claims every index
// (claim_all, complete) without a decode, and with the harness's withholding it answers no ask.

const (
	seacastFaultNone = iota
	seacastFaultClaim
)

// WithSeacastFault makes this node the toy's fault ("claim"). Requires WithSeacast first.
func WithSeacastFault(kind string) Option {
	return func(ps *PubSub) error {
		gs, ok := ps.rt.(*GossipSubRouter)
		if !ok || gs.seacast == nil {
			return fmt.Errorf("a fault requires WithSeacast first")
		}
		switch kind {
		case "claim":
			gs.seacast.fault = seacastFaultClaim
		default:
			return fmt.Errorf("unknown fault %q (want claim)", kind)
		}
		return nil
	}
}
