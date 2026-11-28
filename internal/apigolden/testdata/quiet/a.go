// Package quiet is the fixture's exported surface again, written by somebody
// who documents differently.
package quiet

// Name is how a tier is shown to the person at the keyboard: in their own
// language when a translation exists, and in English otherwise. The sentence
// runs over three lines on purpose.
func (t Tier) Name() string {
	return string(t)
}

// Retrieval tiers.
const (
	TierFast Tier = "fast" // one vector pass

	// TierDeep is the slower, more thorough tier.
	TierDeep Tier = "deep"
)

// NewJob.
func NewJob(root string) *Job {
	return &Job{Name: root, private: root}
}

// fallbackTier backs a profile that says nothing about the tier.
func fallbackTier() Tier {
	return TierFast
}
