package runtime

import "errors"

var ErrSubagentNotRunning = errors.New("no such subagent is running in this host")

func (rt *Runtime) StopSubagent(runID string) error {
	v, _ := rt.running.Load(runID)
	n, ok := v.(*node)
	if !ok || n.parent == nil {
		return ErrSubagentNotRunning
	}
	n.cancel()
	return nil
}
