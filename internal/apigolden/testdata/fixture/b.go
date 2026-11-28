package fixture

// Tier names the retrieval tiers an index can answer from.
type Tier string

// Job is a unit of indexing work.
type Job struct {
	// Name is the job's display name.
	Name string // shown in listings

	// secret carries data that stays inside the package.
	secret string
}

// Name returns the job's display name.
func (j *Job) Name() string {
	return j.Name
}

// Store is the persistence contract the engine relies on.
type Store interface {
	// Save persists a job.
	Save(job *Job) error

	// Load reads a job by name.
	Load(name string) (*Job, error)

	// flush writes the buffered pages; it stays inside the package.
	flush() error
}

// DefaultTier is the tier used when none is configured.
var DefaultTier = TierDeep
