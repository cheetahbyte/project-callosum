// Package desktop provides application and window operations on a Computer.
package desktop

import "context"

// Limits keep screenshot results inside a single authenticated frame.
const (
	Workspace     = "desktop"
	MaxScreenshot = 512 << 10
)

// Tool is the name of the agent tool that performs Actions.
const Tool = "computer_desktop"

// Actions are the actions an agent may ask for. The runtime alone releases a
// desktop. Work history saves these names, so none may carry an argument.
var Actions = []string{"apps", "launch", "windows", "inspect", "click", "type", "screenshot"}

// Request targets an application or window. Run is set by the owning runtime.
type Request struct {
	Action  string `json:"action"` // apps, launch, windows, inspect, click, type, screenshot, release
	Run     string `json:"run"`
	App     string `json:"app,omitempty"` // name, bundle ID or absolute path
	PID     int    `json:"pid,omitempty"`
	Window  int    `json:"window,omitempty"`
	Element string `json:"element,omitempty"`
	Text    string `json:"text,omitempty"`
}

// Response carries a bounded observation, not an instruction.
type Response struct {
	Text string `json:"text,omitempty"`
	PNG  []byte `json:"png,omitempty"`
}

// Driver serves one run at a time; Release forgets its UI state.
type Driver interface {
	Act(context.Context, Request) (Response, error)
	Release(context.Context) error
}
