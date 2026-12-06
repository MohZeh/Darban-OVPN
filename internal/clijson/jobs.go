package clijson

import "io"

// JobDoc is darban job get --json: one job, as api/v1 says it (jobs.get). The job is given as a value of api/v1's
// Job; this package cannot name that type, since api/v1's own tests read this package.
type JobDoc struct {
	Version int    `json:"version"`
	Kind    string `json:"kind"` // "job"
	Job     any    `json:"job"`
}

// JobsDoc is darban job list --json: the jobs, the latest first, as api/v1 says them (jobs.list).
type JobsDoc struct {
	Version   int    `json:"version"`
	Kind      string `json:"kind"` // "jobs"
	Generated int64  `json:"generated"`
	Jobs      []any  `json:"jobs"`
}

// WriteJob writes the document of one job.
func WriteJob(w io.Writer, job any) error {
	return Write(w, JobDoc{Version: Version, Kind: "job", Job: job})
}

// WriteJobs writes the document of the jobs, which is never null.
func WriteJobs(w io.Writer, now int64, jobs []any) error {
	if jobs == nil {
		jobs = []any{}
	}
	return Write(w, JobsDoc{Version: Version, Kind: "jobs", Generated: now, Jobs: jobs})
}
