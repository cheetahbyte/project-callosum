package terminalapi

// MCPStatus reports one snapshot of the servers used by the running session.
// It contains no endpoint paths, credentials, or raw server errors.
type MCPStatus struct {
	Servers   []MCPServer `json:"servers"`
	Connected int         `json:"connected"`
	Enabled   int         `json:"enabled"`
}

// MCPServer describes a configured MCP server and its current status.
type MCPServer struct {
	Name      string              `json:"name"`
	Target    string              `json:"target,omitempty"`
	Status    MCPConnectionStatus `json:"status"`
	ToolCount *int                `json:"tool_count,omitempty"` // nil until listed; zero can be a complete list
	Actions   []MCPAction         `json:"actions,omitempty"`
}

// MCPConnectionStatus describes the state of a configured MCP connection.
type MCPConnectionStatus string

// These statuses describe MCP server availability and authentication.
const (
	MCPOff                MCPConnectionStatus = "off"
	MCPConfiguredDisabled MCPConnectionStatus = "disabled"
	MCPTokenRejected      MCPConnectionStatus = "token_rejected"
	MCPHeaderRejected     MCPConnectionStatus = "header_rejected"
	MCPLoginRequired      MCPConnectionStatus = "login_required"
	MCPTimedOut           MCPConnectionStatus = "timed_out"
	MCPFailed             MCPConnectionStatus = "failed"
	MCPConnected          MCPConnectionStatus = "connected"
	MCPDisconnected       MCPConnectionStatus = "disconnected"
)

// MCPAction identifies a management operation for an MCP server.
type MCPAction string

// These actions manage a configured MCP server's connection or login.
const (
	MCPReconnect MCPAction = "reconnect"
	MCPDisable   MCPAction = "disable"
	MCPEnable    MCPAction = "enable"
	// MCPLogin runs the OAuth login of an HTTP server on the runtime's
	// machine, opening the browser there, then reconnects it. Tokens stay in
	// the runtime's credential store; the reply carries none of them.
	MCPLogin MCPAction = "login"
)
