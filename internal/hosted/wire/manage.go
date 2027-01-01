package wire

import "encoding/json"

type ManageAction string

const (
	ManageDetail     ManageAction = "detail"
	ManageCreate     ManageAction = "create"
	ManageRemove     ManageAction = "remove"
	ManageSetMemory  ManageAction = "set-memory"
	ManageRemember   ManageAction = "remember"
	ManageAvatar     ManageAction = "avatar"
	ManageProfile    ManageAction = "profile"
	ManageSetProfile ManageAction = "set-profile"

	ManageProjects      ManageAction = "projects"
	ManageAddProject    ManageAction = "add-project"
	ManageRemoveProject ManageAction = "remove-project"

	ManageAssign ManageAction = "assign"
	ManageEnd    ManageAction = "end"

	ManageIntegrations        ManageAction = "integrations"
	ManageAddIntegration      ManageAction = "add-integration"
	ManageTestIntegration     ManageAction = "test-integration"
	ManageRemoveIntegration   ManageAction = "remove-integration"
	ManageAssignIntegration   ManageAction = "assign-integration"
	ManageUnassignIntegration ManageAction = "unassign-integration"
)

func (a ManageAction) Changes() bool {
	switch a {
	case ManageDetail, ManageProfile, ManageProjects, ManageIntegrations, ManageTestIntegration:
		return false
	default:
		return true
	}
}

type ManageRequest struct {
	Action ManageAction    `json:"action"`
	ID     string          `json:"id,omitempty"`
	Name   string          `json:"name,omitempty"`
	Text   string          `json:"text,omitempty"`
	Memory *string         `json:"memory,omitempty"`
	Avatar json.RawMessage `json:"avatar,omitempty"`
	// Instructions replace the profile loaded as Revision; a changed profile
	// is CodeProfileChanged. Skills must be present and empty.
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
	CodeMemoryChanged  ErrorCode = "memory_changed"
	CodeProfileChanged ErrorCode = "profile_changed"
	CodeManageRefused  ErrorCode = "manage_refused"
)
