-- VStarcam (威视达康): its cameras from its site
-- (tools/board-donors/vstarcam_snapshot.py). Its source row is written by the
-- import, as every donor's is.

ALTER TYPE board_source ADD VALUE IF NOT EXISTS 'vstarcam';

-- The maker is here already, from owners' reports, as Vstarcam.
UPDATE board_manufacturers SET name = 'VStarcam', aliases = ARRAY['威视达康'], position = 14
WHERE id = 'vstarcam' AND aliases = '{}';
