-- A vendor's stock firmware as it is distributed is served as sent once its
-- report is published, like any file but a backup: the firmware a report
-- already holds takes its own bytes as its public copy.
SELECT set_config('openipc.reports_guard', 'off', true);
UPDATE report_files SET public_sha256 = sha256, public_bytes = bytes
WHERE kind = 'firmware' AND public_sha256 IS NULL;
