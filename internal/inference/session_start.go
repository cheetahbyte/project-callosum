package inference

// SessionStart is the assistant's requested assignment, not an accepted run.
type SessionStart struct {
	Project      string `json:"project"`
	Instructions string `json:"instructions"`
	Name         string `json:"name"`
	Upstream     string `json:"upstream"`
	Model        string `json:"model"`
	Effort       string `json:"effort"`
	Worktree     bool   `json:"worktree"`
	Revision     string `json:"revision"`
	Branch       string `json:"branch"`
	Machine      string `json:"machine"`
}

const sessionTargetMaxBytes = 256

func sessionFields(fields ...field) []field {
	return append(fields,
		field{name: "name", maxBytes: 64, desc: "Optional session title."},
		field{name: "upstream", maxBytes: sessionTargetMaxBytes, desc: "Explicit provider/upstream for this assignment only."},
		field{name: "model", maxBytes: sessionTargetMaxBytes, desc: "Explicit model for this assignment only."},
		field{name: "effort", maxBytes: 32, desc: "Explicit reasoning effort for this assignment only."},
		field{name: "worktree", boolean: true, desc: "Provision a separate local Git worktree. Set true for parallel assignments in the same project."},
		field{name: "revision", maxBytes: 256, desc: "Base revision of the new worktree (default HEAD)."},
		field{name: "branch", maxBytes: 256, desc: "Create this new branch in the worktree."},
		field{name: "machine", maxBytes: 385, desc: "Explicit local, development, testing, or paired COMPUTER/WORKSPACE. Do not select one unless the user requested it."},
	)
}

// SessionControl addresses one previously linked coding conversation.
type SessionControl struct {
	Action       string `json:"action"`
	Conversation string `json:"conversation_id"`
	Run          string `json:"run_id"`
	Message      string `json:"message"`
}
