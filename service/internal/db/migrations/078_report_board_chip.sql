-- The published owner report a board's chip was taken from, where no
-- catalogue names one (boards.RefreshReportChips). It marks the chip as the
-- report's: rejecting, unlinking or correcting the report changes it, and a
-- catalogue that names the board's chip later replaces it. NULL where the
-- chip is a catalogue's or a review's own, which a report never changes.
ALTER TABLE board_models ADD COLUMN chip_from_report text REFERENCES reports ON DELETE RESTRICT;
