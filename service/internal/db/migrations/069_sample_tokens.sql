-- A maintainer's token may read the training samples (internal/samples)
-- instead of the flash dumps: what the training machines' mirror is given
-- (tools/sample-mirror), so a machine that needs one never holds the other.
-- A release from before this one does not check a token's scope at the
-- dumps: rolled back that far, revoke the samples tokens.
ALTER TABLE club_tokens DROP CONSTRAINT club_tokens_scope_check;
ALTER TABLE club_tokens ADD CONSTRAINT club_tokens_scope_check
    CHECK (scope IN ('dumps:read', 'dumps:read reports:correct', 'samples:read'));

-- Every request made with a token for samples: a page of the list, or an
-- archive and the samples that were in it. Append-only, as dump_access is.
CREATE TABLE sample_access (
    id        bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at        timestamptz NOT NULL DEFAULT now(),
    token_id  bigint NOT NULL,
    member_id text NOT NULL,
    ip        inet,
    outcome   text NOT NULL CHECK (outcome IN ('listed', 'served', 'failed')),
    -- how many were listed, or sent
    count     integer NOT NULL DEFAULT 0 CHECK (count >= 0),
    -- the samples sent; empty for the list
    samples   text[] NOT NULL DEFAULT '{}'
);
CREATE INDEX sample_access_by_time ON sample_access (at);
CREATE FUNCTION sample_access_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'sample_access is append-only (% refused)', TG_OP
        USING ERRCODE = 'insufficient_privilege';
END $$;
CREATE TRIGGER sample_access_guard BEFORE UPDATE OR DELETE ON sample_access
    FOR EACH ROW EXECUTE FUNCTION sample_access_guard();
CREATE TRIGGER sample_access_no_truncate BEFORE TRUNCATE ON sample_access
    FOR EACH STATEMENT EXECUTE FUNCTION sample_access_guard();
