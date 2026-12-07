-- Tenant schema, forced row-level security, and the narrow auth bootstrap.
-- Requires the mindmesh_api login role, which the migrator ensures first.

-- NOLOGIN owners for the SECURITY DEFINER functions. Roles are cluster-wide, so
-- creation tolerates their existence; the migrator verifies their attributes.
DO $$
DECLARE
    owner_role text;
BEGIN
    FOREACH owner_role IN ARRAY ARRAY['mindmesh_register', 'mindmesh_lookup', 'mindmesh_session'] LOOP
        IF NOT EXISTS (SELECT 1 FROM pg_catalog.pg_roles WHERE rolname = owner_role) THEN
            EXECUTE format('CREATE ROLE %I NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOINHERIT NOREPLICATION NOBYPASSRLS', owner_role);
        END IF;
    END LOOP;
    EXECUTE format('REVOKE ALL ON DATABASE %I FROM PUBLIC', current_database());
    EXECUTE format('GRANT CONNECT ON DATABASE %I TO mindmesh_api', current_database());
END
$$;

REVOKE CREATE ON SCHEMA public FROM PUBLIC;
CREATE SCHEMA auth;
REVOKE ALL ON SCHEMA app, auth FROM PUBLIC;

CREATE TABLE app.tenants (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    slug text NOT NULL CONSTRAINT tenants_slug_key UNIQUE
        CHECK (char_length(slug) BETWEEN 3 AND 63 AND slug ~ '^[a-z0-9]+(-[a-z0-9]+)*$'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE app.users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    tenant_id uuid NOT NULL REFERENCES app.tenants (id) ON DELETE CASCADE,
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 100),
    email text NOT NULL CHECK (octet_length(email) BETWEEN 3 AND 254 AND email = lower(email)),
    password_hash text NOT NULL,
    role text NOT NULL CHECK (role = 'admin'),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT users_tenant_email_key UNIQUE (tenant_id, email),
    CONSTRAINT users_tenant_id_key UNIQUE (tenant_id, id)
);

CREATE TABLE app.sessions (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    tenant_id uuid NOT NULL,
    user_id uuid NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT sessions_user_fkey FOREIGN KEY (tenant_id, user_id)
        REFERENCES app.users (tenant_id, id) ON DELETE CASCADE
);
CREATE INDEX sessions_user_idx ON app.sessions (tenant_id, user_id);

-- Absent or empty context yields NULL, which matches no row. Invalid UUIDs error.
CREATE FUNCTION app.current_tenant_id() RETURNS uuid
    LANGUAGE sql STABLE
    SET search_path = pg_catalog, pg_temp
    AS $$ SELECT NULLIF(current_setting('app.tenant_id', true), '')::uuid $$;
REVOKE ALL ON FUNCTION app.current_tenant_id() FROM PUBLIC;

ALTER TABLE app.tenants ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.tenants FORCE ROW LEVEL SECURITY;
ALTER TABLE app.users ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.users FORCE ROW LEVEL SECURITY;
ALTER TABLE app.sessions ENABLE ROW LEVEL SECURITY;
ALTER TABLE app.sessions FORCE ROW LEVEL SECURITY;

-- Runtime: tenant-scoped policies, and read access to safe metadata columns only.
CREATE POLICY tenants_isolation ON app.tenants TO mindmesh_api
    USING (id = app.current_tenant_id()) WITH CHECK (id = app.current_tenant_id());
CREATE POLICY users_isolation ON app.users TO mindmesh_api
    USING (tenant_id = app.current_tenant_id()) WITH CHECK (tenant_id = app.current_tenant_id());
CREATE POLICY sessions_isolation ON app.sessions TO mindmesh_api
    USING (tenant_id = app.current_tenant_id()) WITH CHECK (tenant_id = app.current_tenant_id());

GRANT USAGE ON SCHEMA app, auth TO mindmesh_api;
GRANT EXECUTE ON FUNCTION app.current_tenant_id() TO mindmesh_api;
GRANT SELECT (id, name, slug) ON app.tenants TO mindmesh_api;
GRANT SELECT (id, tenant_id, name, email, role) ON app.users TO mindmesh_api;
GRANT SELECT ON app.schema_migrations TO mindmesh_api;

-- Registration owner: insert only.
GRANT USAGE ON SCHEMA app TO mindmesh_register, mindmesh_lookup, mindmesh_session;
GRANT INSERT (id, name, slug) ON app.tenants TO mindmesh_register;
GRANT INSERT (id, tenant_id, name, email, password_hash, role) ON app.users TO mindmesh_register;
GRANT INSERT (token_hash, tenant_id, user_id, expires_at) ON app.sessions TO mindmesh_register;
CREATE POLICY tenants_register ON app.tenants FOR INSERT TO mindmesh_register WITH CHECK (true);
CREATE POLICY users_register ON app.users FOR INSERT TO mindmesh_register WITH CHECK (role = 'admin');
CREATE POLICY sessions_register ON app.sessions FOR INSERT TO mindmesh_register WITH CHECK (true);

-- Credential lookup owner: minimal reads only.
GRANT SELECT (id, slug) ON app.tenants TO mindmesh_lookup;
GRANT SELECT (id, tenant_id, email, password_hash) ON app.users TO mindmesh_lookup;
CREATE POLICY tenants_lookup ON app.tenants FOR SELECT TO mindmesh_lookup USING (true);
CREATE POLICY users_lookup ON app.users FOR SELECT TO mindmesh_lookup USING (true);

-- Session owner: sessions only. The composite foreign key rejects mismatched identities.
GRANT SELECT (token_hash, tenant_id, user_id, expires_at) ON app.sessions TO mindmesh_session;
GRANT INSERT (token_hash, tenant_id, user_id, expires_at) ON app.sessions TO mindmesh_session;
GRANT DELETE ON app.sessions TO mindmesh_session;
CREATE POLICY sessions_resolve ON app.sessions FOR SELECT TO mindmesh_session USING (true);
CREATE POLICY sessions_issue ON app.sessions FOR INSERT TO mindmesh_session WITH CHECK (true);
CREATE POLICY sessions_revoke ON app.sessions FOR DELETE TO mindmesh_session USING (true);

CREATE FUNCTION auth.register_tenant(
    p_tenant_name text, p_tenant_slug text, p_user_name text, p_email text,
    p_password_hash text, p_token_hash bytea, p_expires_at timestamptz
) RETURNS TABLE (tenant_id uuid, user_id uuid)
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
DECLARE
    new_tenant uuid := gen_random_uuid();
    new_user uuid := gen_random_uuid();
BEGIN
    IF p_expires_at IS NULL OR p_expires_at <= statement_timestamp() THEN
        RAISE EXCEPTION 'session expiry must be in the future' USING ERRCODE = '22023';
    END IF;
    INSERT INTO app.tenants (id, name, slug) VALUES (new_tenant, p_tenant_name, p_tenant_slug);
    INSERT INTO app.users (id, tenant_id, name, email, password_hash, role)
        VALUES (new_user, new_tenant, p_user_name, p_email, p_password_hash, 'admin');
    INSERT INTO app.sessions (token_hash, tenant_id, user_id, expires_at)
        VALUES (p_token_hash, new_tenant, new_user, p_expires_at);
    RETURN QUERY SELECT new_tenant, new_user;
END
$$;

CREATE FUNCTION auth.lookup_credentials(p_tenant_slug text, p_email text)
    RETURNS TABLE (tenant_id uuid, user_id uuid, password_hash text)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
    SELECT u.tenant_id, u.id, u.password_hash
    FROM app.tenants AS t
    JOIN app.users AS u ON u.tenant_id = t.id
    WHERE t.slug = p_tenant_slug AND u.email = p_email
$$;

CREATE FUNCTION auth.issue_session(
    p_tenant_id uuid, p_user_id uuid, p_token_hash bytea, p_expires_at timestamptz
) RETURNS void
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF p_expires_at IS NULL OR p_expires_at <= statement_timestamp() THEN
        RAISE EXCEPTION 'session expiry must be in the future' USING ERRCODE = '22023';
    END IF;
    INSERT INTO app.sessions (token_hash, tenant_id, user_id, expires_at)
        VALUES (p_token_hash, p_tenant_id, p_user_id, p_expires_at);
END
$$;

CREATE FUNCTION auth.resolve_session(p_token_hash bytea)
    RETURNS TABLE (tenant_id uuid, user_id uuid, expires_at timestamptz)
    LANGUAGE sql STABLE SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
    SELECT s.tenant_id, s.user_id, s.expires_at
    FROM app.sessions AS s
    WHERE s.token_hash = p_token_hash AND s.expires_at > statement_timestamp()
$$;

CREATE FUNCTION auth.revoke_session(p_token_hash bytea) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    DELETE FROM app.sessions AS s
    WHERE s.token_hash = p_token_hash AND s.expires_at > statement_timestamp();
    RETURN FOUND;
END
$$;

REVOKE ALL ON ALL FUNCTIONS IN SCHEMA auth FROM PUBLIC;
GRANT EXECUTE ON FUNCTION
    auth.register_tenant(text, text, text, text, text, bytea, timestamptz),
    auth.lookup_credentials(text, text),
    auth.issue_session(uuid, uuid, bytea, timestamptz),
    auth.resolve_session(bytea),
    auth.revoke_session(bytea)
TO mindmesh_api;

-- Ownership transfer needs CREATE on the schema only for its duration.
GRANT CREATE ON SCHEMA auth TO mindmesh_register, mindmesh_lookup, mindmesh_session;
ALTER FUNCTION auth.register_tenant(text, text, text, text, text, bytea, timestamptz) OWNER TO mindmesh_register;
ALTER FUNCTION auth.lookup_credentials(text, text) OWNER TO mindmesh_lookup;
ALTER FUNCTION auth.issue_session(uuid, uuid, bytea, timestamptz) OWNER TO mindmesh_session;
ALTER FUNCTION auth.resolve_session(bytea) OWNER TO mindmesh_session;
ALTER FUNCTION auth.revoke_session(bytea) OWNER TO mindmesh_session;
REVOKE CREATE ON SCHEMA auth FROM mindmesh_register, mindmesh_lookup, mindmesh_session;
