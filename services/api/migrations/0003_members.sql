-- Members and invitations.

DO $$
DECLARE
    owner_role text;
BEGIN
    FOREACH owner_role IN ARRAY ARRAY['mindmesh_join', 'mindmesh_password'] LOOP
        IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = owner_role) THEN
            EXECUTE format('CREATE ROLE %I NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS', owner_role);
        END IF;
    END LOOP;
END
$$;

ALTER TABLE app.users DROP CONSTRAINT users_role_check;
ALTER TABLE app.users ADD CONSTRAINT users_role_check CHECK (role IN ('admin', 'member'));
ALTER TABLE app.users ADD COLUMN must_change_password boolean NOT NULL DEFAULT false;

-- Only pending invitations are stored: accepting or revoking deletes the row.
CREATE TABLE app.invitations (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id uuid NOT NULL REFERENCES app.tenants (id) ON DELETE CASCADE,
    email text NOT NULL CHECK (octet_length(email) BETWEEN 3 AND 254 AND email = lower(email)),
    code_hash bytea NOT NULL CONSTRAINT invitations_code_hash_key UNIQUE CHECK (octet_length(code_hash) = 32),
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL,
    CHECK (expires_at > created_at),
    CONSTRAINT invitations_tenant_email_key UNIQUE (tenant_id, email)
);
ALTER TABLE app.invitations ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.invitations FORCE ROW LEVEL SECURITY;
CREATE POLICY invitations_isolation ON app.invitations TO mindmesh_api
    USING (tenant_id = app.current_tenant_id()) WITH CHECK (tenant_id = app.current_tenant_id());
GRANT SELECT (id, tenant_id, email, created_at, expires_at) ON app.invitations TO mindmesh_api;
GRANT INSERT (tenant_id, email, code_hash, created_at, expires_at) ON app.invitations TO mindmesh_api;
GRANT DELETE ON app.invitations TO mindmesh_api;

-- Admins add accounts through the runtime: only members who must change the
-- temporary password, never admins.
GRANT SELECT (created_at, must_change_password) ON app.users TO mindmesh_api;
GRANT INSERT (tenant_id, name, email, password_hash, role, must_change_password) ON app.users TO mindmesh_api;
CREATE POLICY users_runtime_adds_members ON app.users AS RESTRICTIVE FOR INSERT TO mindmesh_api
    WITH CHECK (role = 'member' AND must_change_password);

-- Joining precedes any session.
GRANT USAGE ON SCHEMA app TO mindmesh_join, mindmesh_password;
GRANT SELECT (id, slug) ON app.tenants TO mindmesh_join;
GRANT SELECT (tenant_id, email, code_hash, expires_at) ON app.invitations TO mindmesh_join;
GRANT DELETE ON app.invitations TO mindmesh_join;
GRANT INSERT (id, tenant_id, name, email, password_hash, role) ON app.users TO mindmesh_join;
GRANT INSERT (token_hash, tenant_id, user_id, expires_at) ON app.sessions TO mindmesh_join;
CREATE POLICY tenants_join ON app.tenants FOR SELECT TO mindmesh_join USING (true);
CREATE POLICY invitations_join_read ON app.invitations FOR SELECT TO mindmesh_join USING (true);
CREATE POLICY invitations_join_use ON app.invitations FOR DELETE TO mindmesh_join USING (true);
CREATE POLICY users_join ON app.users FOR INSERT TO mindmesh_join WITH CHECK (role = 'member');
CREATE POLICY sessions_join ON app.sessions FOR INSERT TO mindmesh_join WITH CHECK (true);

-- Password verifiers stay unreadable to the runtime. Both functions act only on
-- the user of a live session whose token digest the caller holds.
GRANT SELECT (token_hash, tenant_id, user_id, expires_at) ON app.sessions TO mindmesh_password;
GRANT DELETE ON app.sessions TO mindmesh_password;
GRANT SELECT (id, tenant_id, password_hash) ON app.users TO mindmesh_password;
GRANT UPDATE (password_hash, must_change_password, updated_at) ON app.users TO mindmesh_password;
CREATE POLICY sessions_password_read ON app.sessions FOR SELECT TO mindmesh_password USING (true);
CREATE POLICY sessions_password_revoke ON app.sessions FOR DELETE TO mindmesh_password USING (true);
CREATE POLICY users_password_read ON app.users FOR SELECT TO mindmesh_password USING (true);
CREATE POLICY users_password_write ON app.users FOR UPDATE TO mindmesh_password USING (true) WITH CHECK (true);

-- Deleting the invitation first makes it single use under concurrency; any later
-- failure rolls the deletion back.
CREATE FUNCTION auth.accept_invitation(
    p_tenant_slug text, p_code_hash bytea, p_user_name text, p_password_hash text,
    p_token_hash bytea, p_expires_at timestamptz
) RETURNS TABLE (tenant_id uuid, user_id uuid)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    joined_tenant uuid;
    joined_email text;
    new_user uuid := gen_random_uuid();
BEGIN
    IF p_expires_at IS NULL OR p_expires_at <= statement_timestamp() THEN
        RAISE EXCEPTION 'session expiry must be in the future' USING ERRCODE = '22023';
    END IF;
    DELETE FROM app.invitations AS i USING app.tenants AS t
    WHERE t.slug = p_tenant_slug AND i.tenant_id = t.id
        AND i.code_hash = p_code_hash AND i.expires_at > statement_timestamp()
    RETURNING i.tenant_id, i.email INTO joined_tenant, joined_email;
    IF NOT FOUND THEN
        RETURN;
    END IF;
    INSERT INTO app.users (id, tenant_id, name, email, password_hash, role)
        VALUES (new_user, joined_tenant, p_user_name, joined_email, p_password_hash, 'member');
    INSERT INTO app.sessions (token_hash, tenant_id, user_id, expires_at)
        VALUES (p_token_hash, joined_tenant, new_user, p_expires_at);
    RETURN QUERY SELECT joined_tenant, new_user;
END
$$;

CREATE FUNCTION auth.session_password(p_token_hash bytea) RETURNS text
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
    SELECT u.password_hash
    FROM app.sessions AS s
    JOIN app.users AS u ON u.tenant_id = s.tenant_id AND u.id = s.user_id
    WHERE s.token_hash = p_token_hash AND s.expires_at > statement_timestamp()
$$;

-- Compare-and-swap on the verified hash, then revoke the user's other sessions.
CREATE FUNCTION auth.change_password(p_token_hash bytea, p_current_hash text, p_new_hash text) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    session_tenant uuid;
    session_user_id uuid;
BEGIN
    SELECT s.tenant_id, s.user_id INTO session_tenant, session_user_id
    FROM app.sessions AS s
    WHERE s.token_hash = p_token_hash AND s.expires_at > statement_timestamp();
    IF NOT FOUND THEN
        RETURN false;
    END IF;
    UPDATE app.users AS u
    SET password_hash = p_new_hash, must_change_password = false, updated_at = statement_timestamp()
    WHERE u.tenant_id = session_tenant AND u.id = session_user_id AND u.password_hash = p_current_hash;
    IF NOT FOUND THEN
        RETURN false;
    END IF;
    DELETE FROM app.sessions AS s
    WHERE s.tenant_id = session_tenant AND s.user_id = session_user_id AND s.token_hash <> p_token_hash;
    RETURN true;
END
$$;

REVOKE ALL ON FUNCTION
    auth.accept_invitation(text, bytea, text, text, bytea, timestamptz),
    auth.session_password(bytea),
    auth.change_password(bytea, text, text)
FROM PUBLIC;
GRANT EXECUTE ON FUNCTION
    auth.accept_invitation(text, bytea, text, text, bytea, timestamptz),
    auth.session_password(bytea),
    auth.change_password(bytea, text, text)
TO mindmesh_api;

GRANT CREATE ON SCHEMA auth TO mindmesh_join, mindmesh_password;
ALTER FUNCTION auth.accept_invitation(text, bytea, text, text, bytea, timestamptz) OWNER TO mindmesh_join;
ALTER FUNCTION auth.session_password(bytea) OWNER TO mindmesh_password;
ALTER FUNCTION auth.change_password(bytea, text, text) OWNER TO mindmesh_password;
REVOKE CREATE ON SCHEMA auth FROM mindmesh_join, mindmesh_password;
