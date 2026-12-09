-- Agent-to-agent requests with approvals (docs/contracts/fast-track-v2.md).
-- Existing rows become kind 'person' and behave as before.

ALTER TABLE app.agents DROP CONSTRAINT agents_scopes_check;
ALTER TABLE app.agents ADD CONSTRAINT agents_scopes_check CHECK (
    cardinality(scopes) BETWEEN 1 AND 5
    AND array_position(scopes, NULL) IS NULL
    AND scopes <@ ARRAY['knowledge:propose', 'knowledge:read', 'requests:create', 'requests:read', 'requests:respond']);

-- reply_agent_id records which of the addressee's agents drafted the reply. Like
-- agent_id it is a recorded value, so revoking that agent deletes nothing.
ALTER TABLE app.requests
    ADD COLUMN kind text NOT NULL DEFAULT 'person' CHECK (kind IN ('person', 'agent')),
    ADD COLUMN reply_agent_id uuid;

ALTER TABLE app.requests DROP CONSTRAINT requests_status_check, DROP CONSTRAINT requests_check;
ALTER TABLE app.requests
    ADD CONSTRAINT requests_status_check CHECK (CASE kind
        WHEN 'person' THEN status IN ('open', 'answered', 'declined')
        ELSE status IN ('awaiting_send', 'awaiting_receipt', 'open', 'awaiting_reply',
            'awaiting_acceptance', 'answered', 'declined') END),
    ADD CONSTRAINT requests_check CHECK (CASE WHEN status IN ('awaiting_send', 'awaiting_receipt', 'open')
        THEN answer_body IS NULL AND responder_id IS NULL AND answered_at IS NULL
        ELSE answer_body IS NOT NULL AND responder_id IS NOT NULL AND answered_at IS NOT NULL END),
    ADD CONSTRAINT requests_agent_addressee_check CHECK (
        kind = 'person' OR (addressee_id IS NOT NULL AND addressee_id <> owner_id)),
    ADD CONSTRAINT requests_reply_agent_check CHECK (kind = 'agent' OR reply_agent_id IS NULL);

-- Unfinished requests are listed first and count toward an agent's limit.
DROP INDEX app.requests_inbox_idx;
DROP INDEX app.requests_open_by_agent_idx;
CREATE INDEX requests_inbox_idx ON app.requests
    (tenant_id, ((status NOT IN ('answered', 'declined'))) DESC, created_at DESC);
CREATE INDEX requests_open_by_agent_idx ON app.requests (tenant_id, agent_id)
    WHERE status NOT IN ('answered', 'declined');

-- Append-only record of who approved which step. Visibility depends on these
-- rows, so a viewer never sees what nobody approved.
CREATE TABLE app.request_approvals (
    tenant_id uuid NOT NULL,
    request_id uuid NOT NULL,
    step text NOT NULL CHECK (step IN ('awaiting_send', 'awaiting_receipt', 'awaiting_reply', 'awaiting_acceptance')),
    user_id uuid NOT NULL,
    created_at timestamptz NOT NULL,
    PRIMARY KEY (request_id, step),
    FOREIGN KEY (tenant_id, request_id) REFERENCES app.requests (tenant_id, id) ON DELETE CASCADE,
    FOREIGN KEY (tenant_id, user_id) REFERENCES app.users (tenant_id, id) ON DELETE CASCADE
);
ALTER TABLE app.request_approvals ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.request_approvals FORCE ROW LEVEL SECURITY;
CREATE POLICY request_approvals_isolation ON app.request_approvals TO mindmesh_api
    USING (tenant_id = app.current_tenant_id()) WITH CHECK (tenant_id = app.current_tenant_id());
GRANT SELECT, INSERT ON app.request_approvals TO mindmesh_api;

-- A request can only be created at the start of its flow: an agent request
-- cannot be inserted already approved.
GRANT INSERT (kind, status) ON app.requests TO mindmesh_api;
GRANT UPDATE (reply_agent_id) ON app.requests TO mindmesh_api;
CREATE POLICY requests_start ON app.requests AS RESTRICTIVE FOR INSERT TO mindmesh_api
    WITH CHECK (status = CASE kind WHEN 'agent' THEN 'awaiting_send' ELSE 'open' END);
