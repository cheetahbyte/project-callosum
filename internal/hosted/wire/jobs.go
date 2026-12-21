package wire

// CodeUnknownJob (404) means the host workspace has no matching job.
const CodeUnknownJob ErrorCode = "unknown_job"

// StartJobRequest starts one argv in the durable host's checkout. The
// request ID must be reused to resolve an uncertain start without replay.
type StartJobRequest struct {
	RequestID string   `json:"request_id"`
	Command   []string `json:"command"`
	TimeoutMS int64    `json:"timeout_ms,omitempty"`
}

// StartJobResponse reports the new or previously accepted job.
type StartJobResponse struct {
	Job       Job  `json:"job"`
	Duplicate bool `json:"duplicate"`
}

// Job reports only the observable lifecycle, not arguments or host paths.
type Job struct {
	ID               string `json:"id"`
	State            string `json:"state"`
	ExitCode         *int   `json:"exit_code,omitempty"`
	OutputBytes      int64  `json:"output_bytes"`
	OutputIncomplete bool   `json:"output_incomplete,omitempty"`
}

// JobsResponse lists recent jobs in the host's checkout. Truncated means
// older rows exist but are not part of this bounded reply.
type JobsResponse struct {
	Jobs      []Job `json:"jobs"`
	Truncated bool  `json:"truncated"`
}

// JobOutput contains the stored bytes (base64 in JSON) and the position
// to use for a subsequent read. Data includes markers for omitted bytes.
type JobOutput struct {
	Data    []byte `json:"data"`
	Next    int64  `json:"next"`
	Omitted int64  `json:"omitted"`
}
