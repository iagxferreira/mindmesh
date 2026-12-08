-- Acceptance takes the same tenant/email advisory lock as invitation and member
-- creation (see lockEmail in internal/postgres; the keys must stay identical).
-- The lock comes before any invitation row is touched, so the order matches
-- theirs. Replacing the function keeps its owner and grants.
CREATE OR REPLACE FUNCTION auth.accept_invitation(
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
    SELECT i.tenant_id, i.email INTO joined_tenant, joined_email
    FROM app.invitations AS i
    JOIN app.tenants AS t ON t.id = i.tenant_id
    WHERE t.slug = p_tenant_slug AND i.code_hash = p_code_hash;
    IF NOT FOUND THEN
        RETURN;
    END IF;
    PERFORM pg_advisory_xact_lock(hashtextextended('email:' || joined_tenant::text || ':' || joined_email, 0));
    -- Re-read under the lock: the invitation may have been replaced or used.
    DELETE FROM app.invitations AS i
    WHERE i.tenant_id = joined_tenant AND i.code_hash = p_code_hash AND i.expires_at > statement_timestamp();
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
