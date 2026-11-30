-- Samples for training the cameras' models (internal/samples): a frame a
-- camera's models were unsure about, with what each model in its pipeline
-- found -- its stages -- sent by a camera its owner enrolled. Private: no
-- address serves one to anybody but OpenIPC's maintainers, and the owner
-- deletes theirs whenever they like.
--
-- Nothing here knows what a model is for. A stage is one model's results on
-- one region, typed by output (boxes, quads, text, classes, mask); the
-- model is its manifest's name, revision and files' sha256 (sample_models).

-- A code a member gets to enrol a camera (POST /api/v1/club/samples/code),
-- spent once: enrolling gives the camera its own token.
CREATE TABLE sample_codes (
    code       text PRIMARY KEY CHECK (code ~ '^data-[0-9a-z]{4}-[0-9a-z]{4}$'),
    member_id  text NOT NULL REFERENCES club_members ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    used_at    timestamptz
);
CREATE INDEX sample_codes_by_member ON sample_codes (member_id, created_at);

-- An enrolled camera. Its token is stored as its sha256 only; revoking
-- stops it, and the member's deleting removes its samples.
CREATE TABLE sample_cameras (
    id           text PRIMARY KEY CHECK (id ~ '^k-[0-9a-z]{8}$'),
    member_id    text NOT NULL REFERENCES club_members ON DELETE CASCADE,
    token_sha256 text NOT NULL UNIQUE CHECK (token_sha256 ~ '^[0-9a-f]{64}$'),
    -- the camera's own word, as it enrolled: for the owner's list
    mac_key      text NOT NULL DEFAULT '' CHECK (length(mac_key) <= 12),
    name         text NOT NULL DEFAULT '' CHECK (length(name) <= 100),
    enrolled_at  timestamptz NOT NULL DEFAULT now(),
    revoked_at   timestamptz
);
CREATE INDEX sample_cameras_by_member ON sample_cameras (member_id);

-- The models samples name: a manifest's "model" block as first seen.
-- Its key is the name and its files' sha256, so a model is the exact bytes
-- that ran.
CREATE TABLE sample_models (
    key        text PRIMARY KEY CHECK (key ~ '^[A-Za-z0-9_.-]{1,64}@[0-9a-f]{16}$'),
    name       text NOT NULL,
    rev        integer NOT NULL CHECK (rev >= 0),
    output     text NOT NULL CHECK (output IN ('boxes', 'quads', 'text', 'classes', 'mask')),
    manifest   jsonb NOT NULL,
    first_seen timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE samples (
    id          text PRIMARY KEY CHECK (id ~ '^s-[0-9a-z]{10}$'),
    camera_id   text NOT NULL REFERENCES sample_cameras ON DELETE CASCADE,
    member_id   text NOT NULL REFERENCES club_members ON DELETE CASCADE,
    received_at timestamptz NOT NULL DEFAULT now(),
    -- when the camera saw it, as it says
    seen_at     timestamptz,
    -- the trigger: which stage, and why (uncertain, disagree, flicker, ...)
    why         text NOT NULL CHECK (why ~ '^[a-z_]{1,32}$'),
    why_stage   text NOT NULL DEFAULT '' CHECK (length(why_stage) <= 16),
    -- the scene, for filtering: day, night (IR) or unknown
    light       text NOT NULL DEFAULT 'unknown' CHECK (light IN ('day', 'night', 'unknown')),
    doc         jsonb NOT NULL,
    bytes       integer NOT NULL CHECK (bytes > 0),
    state       text NOT NULL DEFAULT 'new' CHECK (state IN ('new', 'accepted', 'rejected')),
    decided_by  text,
    decided_at  timestamptz
);
CREATE INDEX samples_by_camera ON samples (camera_id, received_at);
CREATE INDEX samples_by_member ON samples (member_id);
CREATE INDEX samples_by_state ON samples (state, received_at);

-- Each model that ran: what the filters and the dashboard group by.
CREATE TABLE sample_stages (
    sample_id    text NOT NULL REFERENCES samples ON DELETE CASCADE,
    stage        text NOT NULL CHECK (stage ~ '^[A-Za-z0-9_-]{1,16}$'),
    parent       text NOT NULL DEFAULT '',
    model_key    text NOT NULL REFERENCES sample_models,
    output       text NOT NULL CHECK (output IN ('boxes', 'quads', 'text', 'classes', 'mask')),
    logic_name   text NOT NULL DEFAULT '' CHECK (length(logic_name) <= 32),
    logic_rev    integer NOT NULL DEFAULT 0,
    decision     text NOT NULL DEFAULT '' CHECK (length(decision) <= 64),
    results      integer NOT NULL DEFAULT 0,
    top_score    real,
    PRIMARY KEY (sample_id, stage)
);
CREATE INDEX sample_stages_by_model ON sample_stages (model_key, sample_id);

-- What a result should have been: the owner's word or a maintainer's,
-- each on one stage's item (or a missing one: item -1).
CREATE TABLE sample_labels (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    sample_id  text NOT NULL REFERENCES samples ON DELETE CASCADE,
    stage      text NOT NULL,
    item       integer NOT NULL CHECK (item >= -1),
    label      jsonb NOT NULL,
    source     text NOT NULL CHECK (source IN ('owner', 'maintainer')),
    by_member  text NOT NULL,
    at         timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sample_labels_by_sample ON sample_labels (sample_id);
