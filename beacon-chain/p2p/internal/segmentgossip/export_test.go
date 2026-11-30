package segmentgossip

// PutOffCount is the number of writes of root's group the type holds put off now; 0 without a
// record. For tests.
func (t *AggregateType) PutOffCount(root string) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	if g, ok := t.groups[root]; ok {
		return len(g.putOff)
	}
	return 0
}

// ClaimOf is the claim root's record holds; nil without a record. For tests.
func (t *AggregateType) ClaimOf(root string) []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	if g, ok := t.groups[root]; ok {
		return g.claim
	}
	return nil
}
