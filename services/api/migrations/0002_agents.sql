-- Agents: tenant-owned credentials for MCP clients, and their one narrow lookup.

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = 'mindmesh_agent') THEN
        CREATE ROLE mindmesh_agent NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS;
    END IF;
END
$$;

CREATE TABLE app.agents (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id uuid NOT NULL,
    owner_id uuid NOT NULL,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    scopes text[] NOT NULL CHECK (
        cardinality(scopes) BETWEEN 1 AND 4
        AND array_position(scopes, NULL) IS NULL
        AND scopes <@ ARRAY['knowledge:propose', 'knowledge:read', 'requests:create', 'requests:read']),
    token_hash bytea NOT NULL CONSTRAINT agents_token_hash_key UNIQUE CHECK (octet_length(token_hash) = 32),
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    last_used_at timestamptz,
    CHECK (expires_at > created_at),
    CONSTRAINT agents_owner_fkey FOREIGN KEY (tenant_id, owner_id)
        REFERENCES app.users (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX agents_owner_idx ON app.agents (tenant_id, owner_id, created_at DESC);

ALTER TABLE app.agents ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.agents FORCE ROW LEVEL SECURITY;
CREATE POLICY agents_isolation ON app.agents TO mindmesh_api
    USING (tenant_id = app.current_tenant_id()) WITH CHECK (tenant_id = app.current_tenant_id());

-- The runtime can write token digests but never read them back.
GRANT SELECT (id, tenant_id, owner_id, name, scopes, created_at, expires_at, last_used_at) ON app.agents TO mindmesh_api;
GRANT INSERT (tenant_id, owner_id, name, scopes, token_hash, created_at, expires_at) ON app.agents TO mindmesh_api;
GRANT UPDATE (token_hash, expires_at, last_used_at) ON app.agents TO mindmesh_api;
GRANT DELETE ON app.agents TO mindmesh_api;

-- Token resolution precedes tenant context. Its owner can only read.
GRANT USAGE ON SCHEMA app TO mindmesh_agent;
GRANT SELECT (id, tenant_id, owner_id, scopes, token_hash, expires_at) ON app.agents TO mindmesh_agent;
CREATE POLICY agents_resolve ON app.agents FOR SELECT TO mindmesh_agent USING (true);

-- Revocation deletes the row and rotation replaces the digest, so an old token
-- matches nothing.
CREATE FUNCTION auth.resolve_agent_token(p_token_hash bytea)
    RETURNS TABLE (tenant_id uuid, agent_id uuid, owner_id uuid, scopes text[], expires_at timestamptz)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
    SELECT a.tenant_id, a.id, a.owner_id, a.scopes, a.expires_at
    FROM app.agents AS a
    WHERE a.token_hash = p_token_hash AND a.expires_at > statement_timestamp()
$$;

REVOKE ALL ON FUNCTION auth.resolve_agent_token(bytea) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION auth.resolve_agent_token(bytea) TO mindmesh_api;

GRANT CREATE ON SCHEMA auth TO mindmesh_agent;
ALTER FUNCTION auth.resolve_agent_token(bytea) OWNER TO mindmesh_agent;
REVOKE CREATE ON SCHEMA auth FROM mindmesh_agent;
