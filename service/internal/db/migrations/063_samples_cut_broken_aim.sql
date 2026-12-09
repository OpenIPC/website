-- Cut the stage cameras sent in error from the samples already kept: the
-- vehicle a plate look aimed at, filed under the object detector as if it
-- had found it (logic "lpr-aim"; samples.BrokenAim says why). New samples
-- have it cut as they arrive, and the export cuts it from whatever it hands
-- out (samples.Clean), so a sample an older release keeps during a deploy or
-- after a rollback is never read with it; this cleans the rows themselves.
--
-- Which stages go is read from sample_stages, which holds each stage's logic
-- as the site decoded it. From the document go those stages, the parent
-- links and the trigger that name them; from sample_stages their rows, and
-- the parent links to them, compared as stage IDs and not as patterns.
-- Idempotent: a second run finds nothing.

UPDATE samples x SET
  why_stage = CASE WHEN x.why_stage IN (
                SELECT a.stage FROM sample_stages a WHERE a.sample_id = x.id AND a.logic_name = 'lpr-aim')
              THEN '' ELSE x.why_stage END,
  doc = (
    WITH cut AS (SELECT a.stage FROM sample_stages a WHERE a.sample_id = x.id AND a.logic_name = 'lpr-aim')
    SELECT CASE WHEN x.doc->'trigger'->>'stage' IN (SELECT stage FROM cut)
                THEN d #- '{trigger,stage}' ELSE d END
    FROM (SELECT jsonb_set(x.doc, '{stages}', coalesce((
            SELECT jsonb_agg(CASE WHEN st->'parent'->>'stage' IN (SELECT stage FROM cut)
                                  THEN st - 'parent' ELSE st END ORDER BY n)
            FROM jsonb_array_elements(x.doc->'stages') WITH ORDINALITY e(st, n)
            WHERE coalesce(st->>'id', '') NOT IN (SELECT stage FROM cut)), '[]'::jsonb)) AS d) s)
WHERE EXISTS (SELECT 1 FROM sample_stages a WHERE a.sample_id = x.id AND a.logic_name = 'lpr-aim');

UPDATE sample_stages t SET parent = ''
FROM sample_stages a
WHERE a.sample_id = t.sample_id AND a.logic_name = 'lpr-aim'
  AND split_part(t.parent, ':', 1) = a.stage;

DELETE FROM sample_stages WHERE logic_name = 'lpr-aim';
