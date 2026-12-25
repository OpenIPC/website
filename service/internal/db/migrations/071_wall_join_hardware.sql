-- The hardware a camera's join was paid for (#701): the join is paid once
-- per member for each chip and sensor, and the snapshots that name them go
-- after two days. One row per camera, as its join is; whose it was is the
-- ledger's to say (wall_stars).
CREATE TABLE wall_join_hardware (
    mac_key text PRIMARY KEY,
    soc     text NOT NULL,
    sensor  text NOT NULL
);

-- The joins paid before, where the camera still sends.
INSERT INTO wall_join_hardware (mac_key, soc, sensor)
SELECT DISTINCT ON (s.mac_key) s.mac_key, lower(s.soc), lower(coalesce(s.sensor, ''))
FROM snapshots s JOIN wall_stars w ON w.mac_key = s.mac_key AND w.kind = 'award' AND w.reason = 'join'
WHERE s.width IS NOT NULL AND s.soc <> ''
ORDER BY s.mac_key, s.created_at DESC, s.id DESC;
