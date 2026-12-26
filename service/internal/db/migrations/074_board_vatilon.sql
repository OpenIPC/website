-- Vatilon (Huishi, 深圳市华天龙): its IP camera boards and cloud modules from
-- its site (tools/board-donors/vatilon_snapshot.py). Its source row is written
-- by the import, as every donor's is.

ALTER TYPE board_source ADD VALUE IF NOT EXISTS 'vatilon';

-- The maker is here already, from owners' reports, under one of its names.
UPDATE board_manufacturers SET aliases = ARRAY['Vatilon', '华天龙'], position = 12
WHERE id = 'huishi' AND aliases = '{}';
