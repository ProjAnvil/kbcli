package quiet

// Tier is a retrieval tier.
type Tier string

// Job: one indexing job.
type Job struct {
	Name string // shown in listings

	// private is the field the fixture calls secret.
	private string
}

// Name of the job.
func (j *Job) Name() string {
	return j.Name
}

// Store stores jobs.
type Store interface {
	Save(job *Job) error
	// Load a job.
	Load(name string) (*Job, error)
	// flush.
	flush() error
}

var DefaultTier = TierDeep
