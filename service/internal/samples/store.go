package samples

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sync"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Limits.
const (
	CodesPerDay      = 20               // enrolment codes a member gets a day
	CodeTTL          = 24 * time.Hour   // how long a code enrols
	CamerasPerMember = 16               // enrolled, not revoked
	DailyPerCamera   = 2500             // samples a camera sends a day: above what one keeps in a day
	DailyBytes       = 500 << 20        // and their bytes: majestic's dataset.budgetMB maximum, so the owner's budget is the one that binds
	DailyPerMember   = 2 << 30          // all a member's cameras' bytes a day, revoked ones' included
	MinFree          = 10 << 30         // free space left on the samples' disk, which the site shares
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
	ErrFull        = errors.New("the Club takes no samples for now; try later")
	ErrNoCamera    = errors.New("unknown or revoked camera token; enrol the camera again")
)

// Store is the samples' rows and files. Files live in Root/<id>/, outside
// every other root, never served: exported to the training machines.
type Store struct {
	DB   *pgxpool.Pool
	Root string
	// The limits, when not the defaults: DailyPerMember and MinFree.
	MemberBytes int64
	MinFree     uint64

	tally tally // what the cameras' addresses answered (Overview)

	overviewMu    sync.Mutex
	overviewCache *Overview // served again for overviewTTL

	// ShowFrom, when not the default (ShowFrom): samples received since
	// are shown to maintainers.
	ShowFrom time.Time
}

// free is the space left on Root's disk to an unprivileged writer.
func (s *Store) free() (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(s.Root, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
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
// quota, or whose member is over theirs, gets ErrQuota; with the disk short
// of MinFree everyone gets ErrFull; one revoked, or whose samples were
// deleted, since the upload `started` gets ErrNoCamera, and nothing is kept.
func (s *Store) Insert(ctx context.Context, camera, member string, d *Doc, parts []Part, started time.Time) (string, error) {
	id := "s-" + random(lower, 10)
	size := len(d.Raw)
	for _, p := range parts {
		size += len(p.Data)
	}
	dir := filepath.Join(s.Root, id)
	minFree, memberBytes := s.MinFree, s.MemberBytes
	if minFree == 0 {
		minFree = MinFree
	}
	if memberBytes == 0 {
		memberBytes = DailyPerMember
	}
	if free, err := s.free(); err != nil {
		return "", err
	} else if free < minFree+uint64(size) {
		return "", ErrFull
	}
	if err := s.write(id, d.Raw, parts); err != nil {
		return "", err
	}
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// By member: their cameras' quotas are counted together.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('sample-member:' || $1, 0))`, member); err != nil {
			return err
		}
		// Takedown holds this row while it deletes: an upload that began
		// before that is not kept after it.
		var revoked, purged *time.Time
		var owner string
		err := tx.QueryRow(ctx, `SELECT revoked_at, purged_at, member_id FROM sample_cameras WHERE id = $1 FOR SHARE`,
			camera).Scan(&revoked, &purged, &owner)
		if errors.Is(err, pgx.ErrNoRows) || err == nil && (revoked != nil || owner != member ||
			purged != nil && !purged.Before(started)) {
			return ErrNoCamera
		}
		if err != nil {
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
		var mine int64
		if err := tx.QueryRow(ctx, `SELECT coalesce(sum(bytes), 0) FROM samples
			WHERE member_id = $1 AND received_at > now() - make_interval(secs => $2)`,
			member, recentWindow.Seconds()).Scan(&mine); err != nil {
			return err
		}
		if mine+int64(size) > memberBytes {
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
	if err := os.MkdirAll(filepath.Join(tmp, "regions"), 0o700); err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(tmp)
		}
	}()
	if err := os.WriteFile(filepath.Join(tmp, "sample.json"), doc, 0o400); err != nil {
		return err
	}
	for _, p := range parts {
		if !fileRe.MatchString(p.Name) {
			return fmt.Errorf("%s: not a sample's picture", p.Name)
		}
		if err := os.WriteFile(filepath.Join(tmp, p.Name), p.Data, 0o400); err != nil {
			return err
		}
	}
	if err := os.Rename(tmp, filepath.Join(s.Root, id)); err != nil {
		return err
	}
	ok = true
	return nil
}

// MyCamera is an enrolled camera, for its owner.
type MyCamera struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	EnrolledAt time.Time  `json:"enrolled_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	Samples    int        `json:"samples"`
	Today      int        `json:"today"`
	// ShownAll: the owner lets maintainers see what it sent before
	// ShowFrom too.
	ShownAll bool `json:"shown_all"`
}

// Mine is the member's cameras and what each sent.
func (s *Store) Mine(ctx context.Context, member string) ([]MyCamera, error) {
	rows, err := s.DB.Query(ctx, `SELECT c.id, c.name, c.enrolled_at, c.revoked_at,
			count(x.id), count(x.id) FILTER (WHERE x.received_at > now() - interval '1 day'), c.shown_all
		FROM sample_cameras c LEFT JOIN samples x ON x.camera_id = c.id
		WHERE c.member_id = $1 GROUP BY c.id ORDER BY c.enrolled_at`, member)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (MyCamera, error) {
		var c MyCamera
		err := r.Scan(&c.ID, &c.Name, &c.EnrolledAt, &c.RevokedAt, &c.Samples, &c.Today, &c.ShownAll)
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
	var ids []string
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		// The cameras' purge time, under their rows' locks, which Insert
		// takes too: what was being received now is not kept after.
		switch {
		case member != "":
			if _, err := tx.Exec(ctx, `UPDATE sample_cameras SET purged_at = now() WHERE member_id = $1`, member); err != nil {
				return err
			}
		case camera != "":
			if _, err := tx.Exec(ctx, `UPDATE sample_cameras SET purged_at = now() WHERE id = $1`, camera); err != nil {
				return err
			}
		}
		rows, err := tx.Query(ctx, `DELETE FROM samples WHERE `+where+` RETURNING id`, arg)
		if err != nil {
			return err
		}
		ids, err = pgx.CollectRows(rows, pgx.RowTo[string])
		return err
	})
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

// Exported is one sample as training reads it: its document and where its
// files are.
type Exported struct {
	ID     string          `json:"id"`
	Camera string          `json:"camera"`
	Light  string          `json:"light"`
	Doc    json.RawMessage `json:"sample"`
	Dir    string          `json:"dir"`
}

// Export calls fn for each sample a model (by name or key, "" every one)
// ran on since a time, oldest first: what the training machines take. A
// BrokenAim stage is never what selects a sample, and is cut from the
// document handed out -- whichever process kept it, and whenever, so a
// sample kept by an older release during a deploy or after a rollback is
// read as one kept now.
func (s *Store) Export(ctx context.Context, model string, since time.Time, fn func(Exported) error) error {
	rows, err := s.DB.Query(ctx, `SELECT x.id, x.camera_id, x.light, x.doc
		FROM samples x
		WHERE x.received_at >= $1
		  AND ($2 = '' OR EXISTS (SELECT 1 FROM sample_stages t JOIN sample_models m ON m.key = t.model_key
		                          WHERE t.sample_id = x.id AND (m.name = $2 OR m.key = $2) AND t.logic_name <> $3))
		ORDER BY x.received_at`, since, model, BrokenAim)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var e Exported
		var doc []byte
		if err := rows.Scan(&e.ID, &e.Camera, &e.Light, &doc); err != nil {
			return err
		}
		e.Doc = Clean(doc)
		e.Dir = e.ID
		if err := fn(e); err != nil {
			return err
		}
	}
	return rows.Err()
}

// MoveMember makes one member's samples, cameras and codes another's, for a
// merge of two accounts of one person (club.API.Merge): nothing is deleted,
// as deleting the member would (ON DELETE CASCADE). Samples earn no stars.
func MoveMember(ctx context.Context, tx pgx.Tx, from, into string) (map[string]int, int, error) {
	moved := map[string]int{}
	for _, table := range []string{"sample_codes", "sample_cameras", "samples"} {
		tag, err := tx.Exec(ctx, `UPDATE `+table+` SET member_id = $2 WHERE member_id = $1`, from, into)
		if err != nil {
			return nil, 0, err
		}
		moved[table] = int(tag.RowsAffected())
	}
	return moved, 0, nil
}

// ExportTo writes what the training machines take into dir: samples.jsonl,
// one Exported a line, and each sample's directory -- its pictures, and as
// sample.json the document the line carries, so the two never disagree.
// Returns how many it wrote.
func (s *Store) ExportTo(ctx context.Context, dir, model string, since time.Time) (int, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return 0, err
	}
	f, err := os.Create(filepath.Join(dir, "samples.jsonl"))
	if err != nil {
		return 0, err
	}
	defer f.Close()
	w := json.NewEncoder(f)
	n := 0
	err = s.Export(ctx, model, since, func(e Exported) error {
		to := filepath.Join(dir, e.ID)
		if err := copyDir(filepath.Join(s.Root, e.ID), to); err != nil {
			return err
		}
		// The kept sample.json is the document as it arrived; the one read
		// is the database's, cleaned (Clean).
		if err := os.WriteFile(filepath.Join(to, "sample.json"), e.Doc, 0o644); err != nil {
			return err
		}
		n++
		return w.Encode(e)
	})
	if err != nil {
		return n, err
	}
	return n, f.Close()
}

// copyDir copies a sample's directory (sample.json, frame.jpg, regions/).
func copyDir(src, dst string) error {
	return filepath.Walk(src, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		to := filepath.Join(dst, rel)
		if info.IsDir() {
			return os.MkdirAll(to, 0o755)
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		o, err := os.Create(to)
		if err != nil {
			return err
		}
		if _, err := io.Copy(o, in); err != nil {
			o.Close()
			return err
		}
		return o.Close()
	})
}
