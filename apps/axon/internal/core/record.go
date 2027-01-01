package core

// RunRecord reports the gate's check and evidence for the work.
type RunRecord struct {
	Check        RecordCheck  `json:"check"`
	Tree         string       `json:"tree"`
	TreeAfter    *string      `json:"treeAfter,omitempty"`
	Changed      []string     `json:"changed"`
	OpenSteps    []string     `json:"openSteps"`
	Advisory     string       `json:"advisory"`
	Incomplete   bool         `json:"incomplete"`
	StepsOmitted int          `json:"stepsOmitted"`
	Steps        []RecordStep `json:"steps"`
}

// RecordCheck describes the completion check.
type RecordCheck struct {
	Command        string `json:"command"`
	Result         string `json:"result"`
	FailedAttempts int    `json:"failedAttempts"`
}

// RecordStep describes an examined plan step and its evidence.
type RecordStep struct {
	Plan    string         `json:"plan"`
	Task    string         `json:"task"`
	Text    string         `json:"text"`
	Kind    string         `json:"kind"`
	State   string         `json:"state"`
	Command *RecordCommand `json:"command,omitempty"`
	Hint    string         `json:"hint,omitempty"`
	Reason  string         `json:"reason,omitempty"`
}

// RecordCommand is the deciding command for a step.
type RecordCommand struct {
	Text    string   `json:"text"`
	Dir     string   `json:"dir"`
	Outcome *Outcome `json:"outcome,omitempty"`
	Prefix  string   `json:"prefix,omitempty"`
	Origin  string   `json:"origin"`
}
