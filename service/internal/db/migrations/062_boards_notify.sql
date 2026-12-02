-- The board catalogue's answers are kept in the web role's memory between
-- changes (internal/boards/cache.go). Every write to a table they are made
-- from notifies `boards`; PostgreSQL sends it once per transaction, at
-- commit, however many statements wrote.
CREATE FUNCTION boards_notify() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM pg_notify('boards', '');
    RETURN NULL;
END $$;

DO $$
DECLARE t text;
BEGIN
    FOREACH t IN ARRAY ARRAY['board_manufacturers', 'board_models', 'board_model_aliases', 'board_model_texts',
                             'board_model_specs', 'board_model_tags', 'board_links', 'board_sources', 'board_units',
                             'board_artifacts', 'board_uboot_vars', 'board_device_ids', 'board_contents',
                             'vendor_firmware'] LOOP
        EXECUTE format('CREATE TRIGGER %I AFTER INSERT OR UPDATE OR DELETE OR TRUNCATE ON %I
                        FOR EACH STATEMENT EXECUTE FUNCTION boards_notify()', t || '_notify', t);
    END LOOP;
END $$;
