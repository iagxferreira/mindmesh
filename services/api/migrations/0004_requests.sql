-- Fast Track requests. All access follows an authenticated identity, so no
-- privileged function is needed.

-- agent_id and agent_name are recorded values, not references: revoking an agent
-- must never delete what it asked.
CREATE TABLE app.requests (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id uuid NOT NULL,
    agent_id uuid NOT NULL,
    agent_name text NOT NULL CHECK (char_length(agent_name) BETWEEN 1 AND 100),
    owner_id uuid NOT NULL,
    addressee_id uuid,
    title text NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    body text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 8000),
    status text NOT NULL DEFAULT 'open' CHECK (status IN ('open', 'answered', 'declined')),
    answer_body text CHECK (char_length(answer_body) BETWEEN 1 AND 8000),
    responder_id uuid,
    answered_at timestamptz,
    created_at timestamptz NOT NULL,
    CHECK (CASE WHEN status = 'open'
        THEN answer_body IS NULL AND responder_id IS NULL AND answered_at IS NULL
        ELSE answer_body IS NOT NULL AND responder_id IS NOT NULL AND answered_at IS NOT NULL END),
    CONSTRAINT requests_tenant_id_key UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, owner_id) REFERENCES app.users (tenant_id, id) ON DELETE CASCADE,
    FOREIGN KEY (tenant_id, addressee_id) REFERENCES app.users (tenant_id, id) ON DELETE CASCADE,
    FOREIGN KEY (tenant_id, responder_id) REFERENCES app.users (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX requests_inbox_idx ON app.requests (tenant_id, ((status = 'open')) DESC, created_at DESC);
CREATE INDEX requests_open_by_agent_idx ON app.requests (tenant_id, agent_id) WHERE status = 'open';

CREATE TABLE app.request_deferrals (
    tenant_id uuid NOT NULL,
    request_id uuid NOT NULL,
    user_id uuid NOT NULL,
    until timestamptz NOT NULL,
    PRIMARY KEY (request_id, user_id),
    FOREIGN KEY (tenant_id, request_id) REFERENCES app.requests (tenant_id, id) ON DELETE CASCADE,
    FOREIGN KEY (tenant_id, user_id) REFERENCES app.users (tenant_id, id) ON DELETE CASCADE
);

ALTER TABLE app.requests ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.requests FORCE ROW LEVEL SECURITY;
ALTER TABLE app.request_deferrals ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.request_deferrals FORCE ROW LEVEL SECURITY;
CREATE POLICY requests_isolation ON app.requests TO mindmesh_api
    USING (tenant_id = app.current_tenant_id()) WITH CHECK (tenant_id = app.current_tenant_id());
CREATE POLICY request_deferrals_isolation ON app.request_deferrals TO mindmesh_api
    USING (tenant_id = app.current_tenant_id()) WITH CHECK (tenant_id = app.current_tenant_id());

-- Questions are immutable; only the outcome can be written.
GRANT SELECT ON app.requests TO mindmesh_api;
GRANT INSERT (tenant_id, agent_id, agent_name, owner_id, addressee_id, title, body, created_at) ON app.requests TO mindmesh_api;
GRANT UPDATE (status, answer_body, responder_id, answered_at) ON app.requests TO mindmesh_api;
GRANT SELECT, INSERT, DELETE ON app.request_deferrals TO mindmesh_api;
GRANT UPDATE (until) ON app.request_deferrals TO mindmesh_api;
