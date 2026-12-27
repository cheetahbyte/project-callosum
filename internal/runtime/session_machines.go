package runtime

import (
	"context"
	"fmt"
	"slices"

	"github.com/cheetahbyte/project-callosum/internal/computer"
)

// SessionMachine is one place outside the runtime's own computer where a
// chat's tools can execute. ID/Workspace is its exact machine selector.
// Workspace is empty when the Computer currently advertises none it can use.
type SessionMachine struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Workspace string `json:"workspace,omitempty"`
	Connected bool   `json:"connected"`
}

// SessionMachines lists the paired Computers and the workspaces a chat can
// select now. It starts nothing. Without a serving Computer owner it is empty.
func (rt *Runtime) SessionMachines(ctx context.Context) ([]SessionMachine, error) {
	machines := []SessionMachine{}
	paired := rt.pairedComputers(false)
	if paired == nil {
		return machines, nil
	}
	list, err := paired.client.Computers(ctx)
	if err != nil {
		return nil, fmt.Errorf("list paired Computers: %w", err)
	}
	for _, c := range list {
		m := SessionMachine{ID: c.ID, Name: c.Name, Connected: c.Connected}
		var workspaces []string
		for _, capability := range c.Capabilities {
			if c.Connected && sessionCapability(capability) && !slices.Contains(workspaces, capability.Workspace) && ValidExactMachine(c.ID+"/"+capability.Workspace) {
				workspaces = append(workspaces, capability.Workspace)
			}
		}
		if len(workspaces) == 0 {
			machines = append(machines, m)
		}
		for _, m.Workspace = range workspaces {
			machines = append(machines, m)
		}
	}
	return machines, nil
}

// ValidExactMachine reports whether selector is local or COMPUTER/WORKSPACE,
// rather than a role that a runtime preference resolves.
func ValidExactMachine(selector string) bool { return validMachineTarget(selector) }

func sessionCapability(c computer.Capability) bool {
	switch c.Name {
	case computer.CapList, computer.CapRead, computer.CapEdit, computer.CapShell:
		return true
	}
	return false
}
