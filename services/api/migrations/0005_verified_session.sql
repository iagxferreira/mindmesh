-- Login issues sessions only while the verified credential is still current.
--
-- The share lock on the user row conflicts with the update in
-- auth.change_password, serializing the two. If the change commits first, the
-- hash no longer matches; if issuance does, the change waits and then revokes
-- the new session. Both rely on READ COMMITTED, the server default.
--
-- The password owner already reads and updates these user columns, which row
-- locking requires; it gains only session insertion.
--
-- auth.issue_session remains for compatibility; the API no longer calls it.

GRANT INSERT (token_hash, tenant_id, user_id, expires_at) ON app.sessions TO mindmesh_password;
CREATE POLICY sessions_password_issue ON app.sessions FOR INSERT TO mindmesh_password WITH CHECK (true);

CREATE FUNCTION auth.issue_verified_session(
    p_tenant_id uuid, p_user_id uuid, p_verified_hash text, p_token_hash bytea, p_expires_at timestamptz
) RETURNS boolean
    LANGUAGE plpgsql SECURITY DEFINER
    SET search_path = pg_catalog, pg_temp
AS $$
BEGIN
    IF p_expires_at IS NULL OR p_expires_at <= statement_timestamp() THEN
        RAISE EXCEPTION 'session expiry must be in the future' USING ERRCODE = '22023';
    END IF;
    PERFORM 1 FROM app.users AS u
    WHERE u.tenant_id = p_tenant_id AND u.id = p_user_id AND u.password_hash = p_verified_hash
    FOR SHARE;
    IF NOT FOUND THEN
        RETURN false;
    END IF;
    INSERT INTO app.sessions (token_hash, tenant_id, user_id, expires_at)
        VALUES (p_token_hash, p_tenant_id, p_user_id, p_expires_at);
    RETURN true;
END
$$;

REVOKE ALL ON FUNCTION auth.issue_verified_session(uuid, uuid, text, bytea, timestamptz) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION auth.issue_verified_session(uuid, uuid, text, bytea, timestamptz) TO mindmesh_api;

GRANT CREATE ON SCHEMA auth TO mindmesh_password;
ALTER FUNCTION auth.issue_verified_session(uuid, uuid, text, bytea, timestamptz) OWNER TO mindmesh_password;
REVOKE CREATE ON SCHEMA auth FROM mindmesh_password;
