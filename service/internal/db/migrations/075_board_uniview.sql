-- Uniview (宇视科技): its network cameras from its site
-- (tools/board-donors/uniview_snapshot.py). Its source row is written by the
-- import, as every donor's is.

ALTER TYPE board_source ADD VALUE IF NOT EXISTS 'uniview';

-- The maker is here already, from owners' reports, under one of its names.
UPDATE board_manufacturers SET aliases = ARRAY['UNV', '宇视'], position = 13
WHERE id = 'uniview' AND aliases = '{}';
