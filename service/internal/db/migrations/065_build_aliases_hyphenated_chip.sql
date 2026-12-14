-- A chip id may carry a hyphen of its own (chipShape in builds/payload.go):
-- OpenIPC/firmware#3198 made nt98332-a64 an alias of nt98332, and every
-- firmware push since was refused. Widening is additive: the previous image
-- writes only ids that both shapes accept.
ALTER TABLE build_aliases DROP CONSTRAINT build_aliases_chip_check;
ALTER TABLE build_aliases ADD CONSTRAINT build_aliases_chip_check
    CHECK (chip ~ '^[a-z0-9]+(-[a-z0-9]+)*$');
ALTER TABLE build_aliases DROP CONSTRAINT build_aliases_check;
ALTER TABLE build_aliases ADD CONSTRAINT build_aliases_check
    CHECK (model ~ '^[a-z0-9]+(-[a-z0-9]+)*$' AND model <> chip);
