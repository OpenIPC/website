-- Tiandy (天地伟业): its cameras from its partner shop's list
-- (tools/board-donors/tiandy_snapshot.py). Its source row is written by the
-- import, as every donor's is.

ALTER TYPE board_source ADD VALUE IF NOT EXISTS 'tiandy';

-- The maker is here already, from owners' reports.
UPDATE board_manufacturers SET aliases = ARRAY['天地伟业'], position = 15
WHERE id = 'tiandy' AND aliases = '{}';
