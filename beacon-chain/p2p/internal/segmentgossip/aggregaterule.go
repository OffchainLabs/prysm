package segmentgossip

import (
	"bytes"
	"fmt"
)

// The aggregates' rule decides which groups the node forwards: of the aggregates of a slot and
// committee, the one with the most votes, as pq-silver f06eaec1c2 decides it
// (crates/gossip/src/handler/seacast/store.rs:447-535, mod.rs:820-837). A group the rule holds is
// still collected and decoded, and delivered once it passes, but none of its chunks is written to a
// peer and it is not offered: its writes are put off until the rule lets it go, and dropped if it
// settles held. The rule runs over the type's records, under the type's lock.
//
// "Passed" is the group's level 2, the type's Decode: the missing chunks rebuilt and the cut checked
// to be the group's. It does not compare the body with the claim, as Silver's does not.

// AggregateRule names a rule, as --seacast-aggregate-rule takes it.
type AggregateRule string

const (
	// AggregateRuleSilver is Silver's rule, the default.
	AggregateRuleSilver AggregateRule = "silver"
	// AggregateRuleForwardAll holds no group: every group is forwarded as the payload's are, as the
	// 2026-11-25 aggregate segments were. It is a control.
	AggregateRuleForwardAll AggregateRule = "forward-all"
)

// AggregateRules is the rules' names, the default first.
var AggregateRules = []AggregateRule{AggregateRuleSilver, AggregateRuleForwardAll}

// ParseAggregateRule returns the rule a name gives; the empty name gives the default.
func ParseAggregateRule(name string) (AggregateRule, error) {
	if name == "" {
		return AggregateRuleSilver, nil
	}
	for _, r := range AggregateRules {
		if string(r) == name {
			return r, nil
		}
	}
	return "", fmt.Errorf("unknown aggregate rule %q (want one of %v)", name, AggregateRules)
}

// aggregateRule is a rule over the type's records, called under the type's lock. It sets the groups'
// held state; settle also marks the group settled.
type aggregateRule interface {
	// rank places g, just opened from a peer's chunk.
	rank(groups map[string]*aggregateGroup, g *aggregateGroup)
	// settle is g's level 2, passed or failed.
	settle(groups map[string]*aggregateGroup, g *aggregateGroup, passed bool)
	// promote lets a held group go in g's place, where g failed.
	promote(groups map[string]*aggregateGroup, g *aggregateGroup)
	// covered says whether a group that passed has every vote of the claim of rank key rank.
	covered(groups map[string]*aggregateGroup, rank []byte) bool
}

func newAggregateRule(r AggregateRule) aggregateRule {
	if r == AggregateRuleForwardAll {
		return forwardAllRule{}
	}
	return silverRule{}
}

// silverRule is Silver's rule. A group ranks with the groups of its slot and committee that have a
// vote; of those, one group, the primary, is forwarded before its level 2.
type silverRule struct{}

// ranksWith says whether o ranks with a claim of rank key rank: o has the slot and committee, and a
// vote (store.rs:219-221).
func ranksWith(o *aggregateGroup, rank []byte) bool {
	at := aggregateVotesAt()
	return bytes.Equal(o.rank[:at], rank[:at]) && o.votes > 0
}

// primary is the one group of its slot and committee forwarded before its level 2.
func (g *aggregateGroup) primary() bool { return !g.held && !g.settled }

// passed is a group that passed its level 2 and is forwarded.
func (g *aggregateGroup) passed() bool { return g.settled && !g.held }

// rank (store.rs:447-467): g is forwarded if its votes are a strict superset of the primary's, which
// is then held, or if there is no primary and no group that passed has its votes. Otherwise it is
// held. A group without a vote is not ranked, and goes out.
func (silverRule) rank(groups map[string]*aggregateGroup, g *aggregateGroup) {
	if !ranksWith(g, g.rank) {
		return
	}
	var primary *aggregateGroup
	covered := false
	for _, o := range groups {
		if o == g || !ranksWith(o, g.rank) {
			continue
		}
		if o.primary() {
			primary = o
		}
		covered = covered || (o.passed() && AggregateCovers(o.rank, g.rank))
	}
	switch {
	case primary != nil && AggregateCovers(g.rank, primary.rank) && !bytes.Equal(g.rank, primary.rank):
		primary.held, g.held = true, false
	case primary != nil:
		g.held = true
	default:
		g.held = covered
	}
}

// settle (store.rs:478-495): passed, g is forwarded unless a group that passed before has its votes.
// Failed, it is held.
func (silverRule) settle(groups map[string]*aggregateGroup, g *aggregateGroup, passed bool) {
	held := !passed
	for _, o := range groups {
		if held {
			break
		}
		held = o != g && ranksWith(o, g.rank) && o.passed() && AggregateCovers(o.rank, g.rank)
	}
	g.settled, g.held = true, held
}

// promote (store.rs:508-523): where no group of g's slot and committee is forwarded before its level
// 2, the held one with the most votes is, unless a group that passed has its votes. Among equals, the
// one opened last goes, as Silver's max_by_key takes the last of its slots, which are in the order
// opened while none was freed.
func (r silverRule) promote(groups map[string]*aggregateGroup, g *aggregateGroup) {
	var next *aggregateGroup
	for _, o := range groups {
		if !ranksWith(o, g.rank) {
			continue
		}
		if o.primary() {
			return
		}
		if !o.held || o.settled || r.covered(groups, o.rank) {
			continue
		}
		if next == nil || o.votes > next.votes || (o.votes == next.votes && o.seq > next.seq) {
			next = o
		}
	}
	if next != nil {
		next.held = false
	}
}

// covered (store.rs:469-472): a group that passed has every vote of the claim.
func (silverRule) covered(groups map[string]*aggregateGroup, rank []byte) bool {
	for _, o := range groups {
		if ranksWith(o, rank) && o.passed() && AggregateCovers(o.rank, rank) {
			return true
		}
	}
	return false
}

// forwardAllRule holds no group, and covers no claim.
type forwardAllRule struct{}

func (forwardAllRule) rank(map[string]*aggregateGroup, *aggregateGroup) {}

func (forwardAllRule) settle(_ map[string]*aggregateGroup, g *aggregateGroup, _ bool) {
	g.settled, g.held = true, false
}

func (forwardAllRule) promote(map[string]*aggregateGroup, *aggregateGroup) {}

func (forwardAllRule) covered(map[string]*aggregateGroup, []byte) bool { return false }
