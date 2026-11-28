// Package fixture is sample source for the API golden dumper's tests. The
// dumper reads only the package clause of this file; the rest of the comment
// is here to see that none of it survives.
//
// A third paragraph makes this comment longer than the one in quiet.
package fixture

// Name returns the tier's display name.
func (t Tier) Name() string {
	return string(t)
}

// The retrieval tiers, cheapest first.
const (
	// TierFast answers from the index alone.
	TierFast Tier = "fast" // one vector pass

	// TierDeep reranks every hit.
	TierDeep Tier = "deep"
)

// NewJob builds a job for root.
func NewJob(root string) *Job {
	return &Job{Name: root, secret: root}
}

// hiddenTier is the tier used when a profile says nothing. It is not part of
// the API and must not reach the dump.
func hiddenTier() Tier {
	return TierFast
}
