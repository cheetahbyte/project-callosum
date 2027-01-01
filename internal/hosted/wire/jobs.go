package wire

import "time"

const CodeUnknownJob ErrorCode = "unknown_job"

type StartJobRequest struct {
	RequestID string   `json:"request_id"`
	Command   []string `json:"command"`
	TimeoutMS int64    `json:"timeout_ms,omitempty"`
}

type StartJobResponse struct {
	Job       Job  `json:"job"`
	Duplicate bool `json:"duplicate"`
}

type Job struct {
	ID               string    `json:"id"`
	State            string    `json:"state"`
	Command          []string  `json:"command,omitempty"`
	RunID            string    `json:"run_id,omitempty"`
	StartedAt        time.Time `json:"started_at,omitzero"`
	EndedAt          time.Time `json:"ended_at,omitzero"`
	ExitCode         *int      `json:"exit_code,omitempty"`
	OutputBytes      int64     `json:"output_bytes"`
	OutputIncomplete bool      `json:"output_incomplete,omitempty"`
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
