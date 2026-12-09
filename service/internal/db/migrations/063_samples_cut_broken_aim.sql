-- Cut the stage cameras sent in error from the samples already kept: the
-- vehicle a plate look aimed at, filed under the object detector as if it
-- had found it (logic "lpr-aim"; samples.BrokenAim says why). New samples
-- have it cut as they arrive; this does the same to those before.
--
-- The stage goes from the document, any stage's parent link to it goes with
-- it, and its row in sample_stages is deleted, so an export by the detector
-- no longer picks the sample up for it. No camera ever triggered on it.
-- Idempotent: a second run finds nothing.

UPDATE sample_stages t SET parent = ''
FROM sample_stages a
WHERE a.sample_id = t.sample_id AND a.logic_name = 'lpr-aim'
  AND t.parent LIKE a.stage || ':%';

DELETE FROM sample_stages WHERE logic_name = 'lpr-aim';

UPDATE samples x SET doc = jsonb_set(x.doc, '{stages}', (
    SELECT coalesce(jsonb_agg(
             CASE WHEN st->'parent'->>'stage' IN (
                    SELECT a->>'id' FROM jsonb_array_elements(x.doc->'stages') a
                    WHERE a->'logic'->>'name' = 'lpr-aim')
                  THEN st - 'parent' ELSE st END
             ORDER BY n), '[]'::jsonb)
    FROM jsonb_array_elements(x.doc->'stages') WITH ORDINALITY e(st, n)
    WHERE coalesce(st->'logic'->>'name', '') <> 'lpr-aim'))
WHERE EXISTS (SELECT 1 FROM jsonb_array_elements(x.doc->'stages') a
              WHERE a->'logic'->>'name' = 'lpr-aim');
