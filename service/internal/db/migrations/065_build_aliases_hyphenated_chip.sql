-- The chip a camera reports may carry a hyphen of its own (aliasShape in
-- builds/payload.go): OpenIPC/firmware#3198 made nt98332-a64 an alias of
-- nt98332, and every firmware push since was refused. The model stays
-- unhyphenated: it names the board in a tarball, where a hyphen splits the
-- name. Widening is additive: the previous image writes only ids this accepts.
ALTER TABLE build_aliases DROP CONSTRAINT build_aliases_chip_check;
ALTER TABLE build_aliases ADD CONSTRAINT build_aliases_chip_check
    CHECK (chip ~ '^[a-z0-9]+(-[a-z0-9]+)*$');
