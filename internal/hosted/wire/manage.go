package wire

import "encoding/json"

// # Managing assistants
//
// A durable host lets its clients, on the socket and paired, manage its
// runtime's assistants, their projects and its MCP integrations:
//
//	POST /v1/assistants/manage ManageRequest -> the view the action names, or {}
//
// Every action is a runtime operation of the owning host, in that host's
// workspace; none names a client path, and an unknown or missing field is
// CodeInvalidRequest. Only ManageTestIntegration starts a server, and no
// response carries a definition. A disconnect does not tell whether a change
// was made: read it again before repeating it.

// ManageAction names one management operation.
type ManageAction string

// The actions, each with the fields it takes and what it returns.
const (
	ManageDetail     ManageAction = "detail" // ID -> runtime.AssistantDetailView
	ManageCreate     ManageAction = "create" // Name -> runtime.AssistantDetailView
	ManageRemove     ManageAction = "remove" // ID
	ManageSetMemory  ManageAction = "set-memory"
	ManageRemember   ManageAction = "remember"    // ID, Text
	ManageAvatar     ManageAction = "avatar"      // ID, Avatar
	ManageProfile    ManageAction = "profile"     // ID -> runtime.AssistantProfileView
	ManageSetProfile ManageAction = "set-profile" // ID, Instructions, Skills, Revision -> runtime.AssistantProfileView

	ManageProjects      ManageAction = "projects"       // -> runtime.ProjectsView
	ManageAddProject    ManageAction = "add-project"    // ID, ProjectID
	ManageRemoveProject ManageAction = "remove-project" // ID, ProjectID

	ManageAssign ManageAction = "assign" // ID, Objective
	ManageEnd    ManageAction = "end"    // ID, ResponsibilityID

	// The integration actions return runtime.IntegrationsView.
	ManageIntegrations        ManageAction = "integrations"
	ManageAddIntegration      ManageAction = "add-integration"      // Definition
	ManageTestIntegration     ManageAction = "test-integration"     // Server
	ManageRemoveIntegration   ManageAction = "remove-integration"   // Server
	ManageAssignIntegration   ManageAction = "assign-integration"   // ID, Server
	ManageUnassignIntegration ManageAction = "unassign-integration" // ID, Server
)

// Changes reports whether the action changes saved state.
func (a ManageAction) Changes() bool {
	switch a {
	case ManageDetail, ManageProfile, ManageProjects, ManageIntegrations, ManageTestIntegration:
		return false
	default:
		return true
	}
}

// ManageRequest is one action with exactly the fields it takes.
type ManageRequest struct {
	Action ManageAction `json:"action"`
	// ID is the stable ID of an active assistant.
	ID     string  `json:"id,omitempty"`
	Name   string  `json:"name,omitempty"`
	Text   string  `json:"text,omitempty"`
	Memory *string `json:"memory,omitempty"`
	// Avatar is a preset or custom look, as `callosum assistant avatar` takes it.
	Avatar json.RawMessage `json:"avatar,omitempty"`
	// Instructions and Skills replace the profile loaded as Revision; an
	// empty value clears one, and a changed profile is CodeProfileChanged.
	Instructions *string  `json:"instructions,omitempty"`
	Skills       []string `json:"skills,omitzero"`
	Revision     string   `json:"revision,omitempty"`

	ProjectID        string `json:"project_id,omitempty"`
	Objective        string `json:"objective,omitempty"`
	ResponsibilityID string `json:"responsibility_id,omitempty"`

	Server string `json:"server,omitempty"`
	// Definition is an MCP server definition, which may hold secrets. The
	// host keeps a private copy until the integration is removed.
	Definition json.RawMessage `json:"definition,omitempty"`
}

const (
	// CodeMemoryChanged is a conflict with newer notes.
	CodeMemoryChanged ErrorCode = "memory_changed"
	// CodeProfileChanged is 409: the profile is no longer the one loaded.
	CodeProfileChanged ErrorCode = "profile_changed"
	// CodeManageRefused is 409: the saved state does not allow the change.
	CodeManageRefused ErrorCode = "manage_refused"
)
