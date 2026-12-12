-- GalaxyCore makes no GC5063: Anjoy Vision's module table and price list
-- write it for the GC5603 (sensorSlips). The import corrects it from now
-- on; this corrects the units stored before.
UPDATE board_units SET sensor = 'GC5603' WHERE upper(trim(sensor)) = 'GC5063';
