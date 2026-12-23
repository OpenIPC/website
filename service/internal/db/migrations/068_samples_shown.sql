-- An owner's say over whether OpenIPC's maintainers may look at what one
-- camera sent before samples were shown to them (samples.ShowFrom): shown_all
-- shows all of it, earlier samples included. Samples received since ShowFrom
-- are shown whatever this says, as the camera and the Club then say.
ALTER TABLE sample_cameras ADD COLUMN shown_all boolean NOT NULL DEFAULT false;
