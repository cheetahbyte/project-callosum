CREATE TABLE mcp_integrations (
    name TEXT PRIMARY KEY NOT NULL,
    definition_path TEXT NOT NULL,
    definition_sha256 TEXT NOT NULL
);

CREATE TABLE mcp_integration_assignments (
    server_name TEXT NOT NULL REFERENCES mcp_integrations(name) ON DELETE CASCADE,
    assistant_id TEXT NOT NULL REFERENCES assistants(id),
    PRIMARY KEY (server_name, assistant_id)
);

CREATE INDEX mcp_integrations_by_assistant ON mcp_integration_assignments(assistant_id);
