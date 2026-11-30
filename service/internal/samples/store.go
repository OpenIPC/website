package samples

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Limits.
const (
	CodesPerDay      = 20               // enrolment codes a member gets a day
	CodeTTL          = 24 * time.Hour   // how long a code enrols
	CamerasPerMember = 16               // enrolled, not revoked
	DailyPerCamera   = 500              // samples a camera sends a day
	DailyBytes       = 50 << 20         // and their bytes
	MaxFrame         = 512 << 10        // frame.jpg
	MaxRegion        = 256 << 10        // each regions/<n>.jpg
	MaxRegions       = 16               // regions in one sample
	MaxDoc           = 64 << 10         // sample.json
	MaxSample        = 4 << 20          // all of one sample's parts
	recentWindow     = 24 * time.Hour   // what "a day" is for the quotas
)

var (
	ErrTooMany     = errors.New("too many codes today; try tomorrow")
	ErrBadCode     = errors.New("that code is unknown, used or expired; get a new one at /club")
	ErrTooManyCams = fmt.Errorf("at most %d cameras send samples for one member; revoke one at /club", CamerasPerMember)
	ErrQuota       = errors.New("this camera sent its samples for today")
	ErrNoCamera    = errors.New("unknown or revoked camera token; enrol the camera again")
)

// Store is the samples' rows and files. Files live in Root/<id>/, outside
// every other root, served only to maintainers.
type Store struct {
	DB   *pgxpool.Pool
	Root string
}

func random(alphabet string, n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	for i := range b {
		b[i] = alphabet[int(b[i])%len(alphabet)]
	}
	return string(b)
}

const lower = "0123456789abcdefghijklmnopqrstuvwxyz"

func newCode() string { return "data-" + random(lower, 4) + "-" + random(lower, 4) }

// NewToken is a camera's secret: 43 characters, stored only as its sha256.
func NewToken() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b)
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

var codeRe = regexp.MustCompile(`^data-[0-9a-z]{4}-[0-9a-z]{4}$`)

// Code is an enrolment code.
type Code struct {
	Code      string    `json:"code"`
	ExpiresAt time.Time `json:"expires_at"`
}

// NewCode gives the member a fresh code; their earlier unused ones stop working.
func (s *Store) NewCode(ctx context.Context, member string) (*Code, error) {
	var out *Code
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('sample-code:' || $1, 0))`, member); err != nil {
			return err
		}
		var today int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM sample_codes WHERE member_id = $1 AND created_at > now() - interval '1 day'`,
			member).Scan(&today); err != nil {
			return err
		}
		if today >= CodesPerDay {
			return ErrTooMany
		}
		if _, err := tx.Exec(ctx, `UPDATE sample_codes SET expires_at = now() WHERE member_id = $1 AND used_at IS NULL AND expires_at > now()`,
			member); err != nil {
			return err
		}
		for attempt := 0; ; attempt++ {
			c := &Code{Code: newCode()}
			err := tx.QueryRow(ctx, `INSERT INTO sample_codes (code, member_id, expires_at)
				VALUES ($1, $2, now() + make_interval(secs => $3)) ON CONFLICT (code) DO NOTHING RETURNING expires_at`,
				c.Code, member, CodeTTL.Seconds()).Scan(&c.ExpiresAt)
			if errors.Is(err, pgx.ErrNoRows) && attempt < 3 {
				continue
			}
			out = c
			return err
		}
	})
	return out, err
}

// Enrol spends a code: the camera gets its id and its token, which is
// shown only now.
func (s *Store) Enrol(ctx context.Context, code, macKey, name string) (id, token string, err error) {
	if !codeRe.MatchString(code) {
		return "", "", ErrBadCode
	}
	err = pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		var member string
		err := tx.QueryRow(ctx, `UPDATE sample_codes SET used_at = now()
			WHERE code = $1 AND used_at IS NULL AND expires_at > now() RETURNING member_id`, code).Scan(&member)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrBadCode
		}
		if err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM sample_cameras WHERE member_id = $1 AND revoked_at IS NULL`,
			member).Scan(&n); err != nil {
			return err
		}
		if n >= CamerasPerMember {
			return ErrTooManyCams
		}
		id, token = "k-"+random(lower, 8), NewToken()
		_, err = tx.Exec(ctx, `INSERT INTO sample_cameras (id, member_id, token_sha256, mac_key, name) VALUES ($1, $2, $3, $4, $5)`,
			id, member, sum(token), macKey, name)
		return err
	})
	return id, token, err
}

// Camera is the enrolled camera a token is, or ErrNoCamera.
func (s *Store) Camera(ctx context.Context, token string) (id, member string, err error) {
	if len(token) != 64 {
		return "", "", ErrNoCamera
	}
	err = s.DB.QueryRow(ctx, `SELECT id, member_id FROM sample_cameras WHERE token_sha256 = $1 AND revoked_at IS NULL`,
		sum(token)).Scan(&id, &member)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", "", ErrNoCamera
	}
	return id, member, err
}

// Part is one picture of a sample, by its name in sample.json.
type Part struct {
	Name string
	Data []byte
}

// Insert stores a sample: its files, then its rows. A camera over its day's
// quota gets ErrQuota.
func (s *Store) Insert(ctx context.Context, camera, member string, d *Doc, parts []Part) (string, error) {
	id := "s-" + random(lower, 10)
	size := len(d.Raw)
	for _, p := range parts {
		size += len(p.Data)
	}
	dir := filepath.Join(s.Root, id)
	if err := s.write(id, d.Raw, parts); err != nil {
		return "", err
	}
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('sample-camera:' || $1, 0))`, camera); err != nil {
			return err
		}
		var n, bytes int64
		if err := tx.QueryRow(ctx, `SELECT count(*), coalesce(sum(bytes), 0) FROM samples
			WHERE camera_id = $1 AND received_at > now() - make_interval(secs => $2)`,
			camera, recentWindow.Seconds()).Scan(&n, &bytes); err != nil {
			return err
		}
		if n >= DailyPerCamera || bytes+int64(size) > DailyBytes {
			return ErrQuota
		}
		var seen *time.Time
		if t, err := time.Parse(time.RFC3339, d.Time); err == nil {
			seen = &t
		}
		if _, err := tx.Exec(ctx, `INSERT INTO samples (id, camera_id, member_id, seen_at, why, why_stage, light, doc, bytes)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)`,
			id, camera, member, seen, d.Trigger.Why, d.Trigger.Stage, d.Light(), []byte(d.Raw), size); err != nil {
			return err
		}
		for i := range d.Stages {
			st := &d.Stages[i]
			key := st.Model.Key()
			manifest, _ := json.Marshal(map[string]any{"name": st.Model.Name, "rev": st.Model.Rev,
				"output": st.Output, "labels": st.Labels, "files": st.Model.Files})
			if _, err := tx.Exec(ctx, `INSERT INTO sample_models (key, name, rev, output, manifest) VALUES ($1, $2, $3, $4, $5)
				ON CONFLICT (key) DO NOTHING`, key, st.Model.Name, st.Model.Rev, st.Output, manifest); err != nil {
				return err
			}
			parent := ""
			if st.Parent != nil {
				parent = fmt.Sprintf("%s:%d", st.Parent.Stage, st.Parent.Item)
			}
			logic := Logic{}
			if st.Logic != nil {
				logic = *st.Logic
			}
			top, results := st.Top()
			if _, err := tx.Exec(ctx, `INSERT INTO sample_stages
				(sample_id, stage, parent, model_key, output, logic_name, logic_rev, decision, results, top_score)
				VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)`,
				id, st.ID, parent, key, st.Output, logic.Name, logic.Rev, logic.Decision, results, top); err != nil {
				return err
			}
		}
		for _, l := range d.Labels {
			if _, err := tx.Exec(ctx, `INSERT INTO sample_labels (sample_id, stage, item, label, source, by_member)
				VALUES ($1, $2, $3, $4, 'owner', $5)`, id, l.Stage, l.Item, []byte(l.Value), member); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return id, nil
}

// write puts a sample's files in place whole: into a hidden directory, then
// renamed, so a sample's directory is either complete or absent.
func (s *Store) write(id string, doc []byte, parts []Part) error {
	tmp := filepath.Join(s.Root, ".incoming", id)
	if err := os.MkdirAll(filepath.Join(tmp, "regions"), 0o755); err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(tmp)
		}
	}()
	if err := os.WriteFile(filepath.Join(tmp, "sample.json"), doc, 0o444); err != nil {
		return err
	}
	for _, p := range parts {
		if !fileRe.MatchString(p.Name) {
			return fmt.Errorf("%s: not a sample's picture", p.Name)
		}
		if err := os.WriteFile(filepath.Join(tmp, p.Name), p.Data, 0o444); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, filepath.Join(s.Root, id)); err != nil {
		return err
	}
	ok = true
	return nil
}

// Path is a sample's file, for a maintainer: "" when the name is not one.
func (s *Store) Path(id, name string) string {
	if !sampleIDRe.MatchString(id) || (name != "sample.json" && !fileRe.MatchString(name)) {
		return ""
	}
	return filepath.Join(s.Root, id, name)
}

var sampleIDRe = regexp.MustCompile(`^s-[0-9a-z]{10}$`)

// MyCamera is an enrolled camera, for its owner.
type MyCamera struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	EnrolledAt time.Time  `json:"enrolled_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	Samples    int        `json:"samples"`
	Today      int        `json:"today"`
	Accepted   int        `json:"accepted"`
}

// Mine is the member's cameras and what each sent.
func (s *Store) Mine(ctx context.Context, member string) ([]MyCamera, error) {
	rows, err := s.DB.Query(ctx, `SELECT c.id, c.name, c.enrolled_at, c.revoked_at,
			count(x.id), count(x.id) FILTER (WHERE x.received_at > now() - interval '1 day'),
			count(x.id) FILTER (WHERE x.state = 'accepted')
		FROM sample_cameras c LEFT JOIN samples x ON x.camera_id = c.id
		WHERE c.member_id = $1 GROUP BY c.id ORDER BY c.enrolled_at`, member)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (MyCamera, error) {
		var c MyCamera
		err := r.Scan(&c.ID, &c.Name, &c.EnrolledAt, &c.RevokedAt, &c.Samples, &c.Today, &c.Accepted)
		return c, err
	})
}

// Revoke stops a camera of the member's sending; its samples stay until
// deleted.
func (s *Store) Revoke(ctx context.Context, member, camera string) (bool, error) {
	t, err := s.DB.Exec(ctx, `UPDATE sample_cameras SET revoked_at = now() WHERE id = $1 AND member_id = $2 AND revoked_at IS NULL`,
		camera, member)
	return t.RowsAffected() == 1, err
}

// Takedown removes samples -- rows and files -- by member, camera or id
// (exactly one of them), and says how many.
func (s *Store) Takedown(ctx context.Context, member, camera, id string) (int, error) {
	var where string
	var arg string
	switch {
	case member != "" && camera == "" && id == "":
		where, arg = "member_id = $1", member
	case camera != "" && member == "" && id == "":
		where, arg = "camera_id = $1", camera
	case id != "" && member == "" && camera == "":
		where, arg = "id = $1", id
	default:
		return 0, errors.New("takedown: one of member, camera or id")
	}
	rows, err := s.DB.Query(ctx, `DELETE FROM samples WHERE `+where+` RETURNING id`, arg)
	if err != nil {
		return 0, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return 0, err
	}
	for _, x := range ids {
		if err := os.RemoveAll(filepath.Join(s.Root, x)); err != nil {
			return len(ids), err
		}
	}
	return len(ids), nil
}

// Item is a sample in a maintainer's list.
type Item struct {
	ID         string          `json:"id"`
	Camera     string          `json:"camera"`
	ReceivedAt time.Time       `json:"received_at"`
	Why        string          `json:"why"`
	WhyStage   string          `json:"why_stage"`
	Light      string          `json:"light"`
	State      string          `json:"state"`
	Models     []string        `json:"models"`
	Labels     int             `json:"labels"`
	Doc        json.RawMessage `json:"doc,omitempty"`
}

// Filter picks samples for a maintainer; empty fields match all.
type Filter struct {
	State, Model, Output, Why, Light, Logic string
	Before                                  time.Time
	Limit                                   int
}

// List is the samples a filter picks, newest first.
func (s *Store) List(ctx context.Context, f Filter) ([]Item, error) {
	if f.Limit <= 0 || f.Limit > 200 {
		f.Limit = 50
	}
	if f.Before.IsZero() {
		f.Before = time.Now().Add(time.Hour)
	}
	rows, err := s.DB.Query(ctx, `SELECT x.id, x.camera_id, x.received_at, x.why, x.why_stage, x.light, x.state,
			array(SELECT DISTINCT model_key FROM sample_stages WHERE sample_id = x.id ORDER BY 1),
			(SELECT count(*) FROM sample_labels WHERE sample_id = x.id)
		FROM samples x
		WHERE ($1 = '' OR x.state = $1) AND ($2 = '' OR x.why = $2) AND ($3 = '' OR x.light = $3)
		  AND ($4 = '' OR EXISTS (SELECT 1 FROM sample_stages t JOIN sample_models m ON m.key = t.model_key
		                          WHERE t.sample_id = x.id AND (m.name = $4 OR m.key = $4)))
		  AND ($5 = '' OR EXISTS (SELECT 1 FROM sample_stages t WHERE t.sample_id = x.id AND t.output = $5))
		  AND ($6 = '' OR EXISTS (SELECT 1 FROM sample_stages t WHERE t.sample_id = x.id AND t.logic_name || '@' || t.logic_rev = $6))
		  AND x.received_at < $7
		ORDER BY x.received_at DESC LIMIT $8`,
		f.State, f.Why, f.Light, f.Model, f.Output, f.Logic, f.Before, f.Limit)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Item, error) {
		var it Item
		err := r.Scan(&it.ID, &it.Camera, &it.ReceivedAt, &it.Why, &it.WhyStage, &it.Light, &it.State, &it.Models, &it.Labels)
		return it, err
	})
}

// Get is one sample with its document and labels.
func (s *Store) Get(ctx context.Context, id string) (*Item, []LabelRow, error) {
	it := &Item{}
	var doc []byte
	err := s.DB.QueryRow(ctx, `SELECT id, camera_id, received_at, why, why_stage, light, state, doc,
			array(SELECT DISTINCT model_key FROM sample_stages WHERE sample_id = $1 ORDER BY 1)
		FROM samples WHERE id = $1`, id).Scan(&it.ID, &it.Camera, &it.ReceivedAt, &it.Why, &it.WhyStage, &it.Light,
		&it.State, &doc, &it.Models)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	it.Doc = doc
	rows, err := s.DB.Query(ctx, `SELECT stage, item, label, source, by_member, at FROM sample_labels WHERE sample_id = $1 ORDER BY id`, id)
	if err != nil {
		return nil, nil, err
	}
	labels, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (LabelRow, error) {
		var l LabelRow
		err := r.Scan(&l.Stage, &l.Item, &l.Value, &l.Source, &l.By, &l.At)
		return l, err
	})
	it.Labels = len(labels)
	return it, labels, err
}

// LabelRow is a label as stored.
type LabelRow struct {
	Stage  string          `json:"stage"`
	Item   int             `json:"item"`
	Value  json.RawMessage `json:"value"`
	Source string          `json:"source"`
	By     string          `json:"by"`
	At     time.Time       `json:"at"`
}

// Decide accepts or rejects a sample for training.
func (s *Store) Decide(ctx context.Context, id, state, by string) (bool, error) {
	if state != "accepted" && state != "rejected" && state != "new" {
		return false, errors.New("state: accepted, rejected or new")
	}
	t, err := s.DB.Exec(ctx, `UPDATE samples SET state = $2, decided_by = $3, decided_at = now() WHERE id = $1`, id, state, by)
	return t.RowsAffected() == 1, err
}

// AddLabel records what a stage's item should have been.
func (s *Store) AddLabel(ctx context.Context, id, stage string, item int, value json.RawMessage, source, by string) error {
	if item < -1 || len(value) == 0 || len(value) > 4096 || !json.Valid(value) {
		return errors.New("label: a stage's item (-1 for one it missed) and a JSON value of at most 4 KiB")
	}
	t, err := s.DB.Exec(ctx, `INSERT INTO sample_labels (sample_id, stage, item, label, source, by_member)
		SELECT $1, $2, $3, $4, $5, $6 WHERE EXISTS (SELECT 1 FROM sample_stages WHERE sample_id = $1 AND stage = $2)`,
		id, stage, item, []byte(value), source, by)
	if err == nil && t.RowsAffected() == 0 {
		return errors.New("no such sample or stage")
	}
	return err
}

// ModelStat is one model's samples by decision, for the dashboard.
type ModelStat struct {
	Model    string  `json:"model"`
	Output   string  `json:"output"`
	Logic    string  `json:"logic"`
	Decision string  `json:"decision"`
	Light    string  `json:"light"`
	Samples  int     `json:"samples"`
	AvgTop   float64 `json:"avg_top"`
}

// Stats is the last days' stages by model, logic revision, decision and light.
func (s *Store) Stats(ctx context.Context, days int) ([]ModelStat, error) {
	rows, err := s.DB.Query(ctx, `SELECT t.model_key, t.output, t.logic_name || '@' || t.logic_rev, t.decision, x.light,
			count(*), coalesce(avg(t.top_score), 0)
		FROM sample_stages t JOIN samples x ON x.id = t.sample_id
		WHERE x.received_at > now() - make_interval(days => $1)
		GROUP BY 1, 2, 3, 4, 5 ORDER BY 1, 3, 6 DESC`, days)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (ModelStat, error) {
		var m ModelStat
		err := r.Scan(&m.Model, &m.Output, &m.Logic, &m.Decision, &m.Light, &m.Samples, &m.AvgTop)
		return m, err
	})
}

// Exported is one sample as training reads it: its document, its labels,
// and where its files are.
type Exported struct {
	ID     string          `json:"id"`
	Camera string          `json:"camera"`
	State  string          `json:"state"`
	Light  string          `json:"light"`
	Doc    json.RawMessage `json:"sample"`
	Labels []LabelRow      `json:"labels"`
	Dir    string          `json:"dir"`
}

// Export calls fn for each sample a model (by name or key, "" every one)
// ran on since a time, in the given state ("" every one), oldest first.
func (s *Store) Export(ctx context.Context, model, state string, since time.Time, fn func(Exported) error) error {
	rows, err := s.DB.Query(ctx, `SELECT x.id, x.camera_id, x.state, x.light, x.doc,
			coalesce((SELECT jsonb_agg(jsonb_build_object('stage', l.stage, 'item', l.item, 'value', l.label,
				'source', l.source, 'by', l.by_member, 'at', l.at) ORDER BY l.id) FROM sample_labels l WHERE l.sample_id = x.id), '[]')
		FROM samples x
		WHERE x.received_at >= $1 AND ($2 = '' OR x.state = $2)
		  AND ($3 = '' OR EXISTS (SELECT 1 FROM sample_stages t JOIN sample_models m ON m.key = t.model_key
		                          WHERE t.sample_id = x.id AND (m.name = $3 OR m.key = $3)))
		ORDER BY x.received_at`, since, state, model)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var e Exported
		var doc, labels []byte
		if err := rows.Scan(&e.ID, &e.Camera, &e.State, &e.Light, &doc, &labels); err != nil {
			return err
		}
		e.Doc = doc
		if err := json.Unmarshal(labels, &e.Labels); err != nil {
			return err
		}
		e.Dir = e.ID
		if err := fn(e); err != nil {
			return err
		}
	}
	return rows.Err()
}
