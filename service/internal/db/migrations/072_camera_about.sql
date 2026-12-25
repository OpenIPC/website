-- What a member says about a camera they linked, on its Open Wall page
-- (#704): a text, and the board it is in the catalogue. Both go with the
-- link. The board is a name, not a reference: a board that leaves the
-- catalogue is not held in it by this, and is not shown.
ALTER TABLE camera_links ADD COLUMN about text NOT NULL DEFAULT '' CHECK (length(about) <= 1000);
ALTER TABLE camera_links ADD COLUMN about_board text;

-- A camera whose text a maintainer took off its page
-- (`openipc club wall-about`), however it is linked after.
CREATE TABLE wall_about_hidden (
    mac_key text PRIMARY KEY,
    at      timestamptz NOT NULL DEFAULT now(),
    reason  text NOT NULL
);
