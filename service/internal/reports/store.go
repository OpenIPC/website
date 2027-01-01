package reports

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/OpenIPC/website/service/internal/boards"
)

// Store is the reports' rows. It is the only code that writes them; the
// migration's triggers refuse any change it does not make through Unguarded.
type Store struct {
	DB *pgxpool.Pool
	// SoC maps a SoC as written to the catalogue's slug, for a board a
	// review adds (boards.CreateModel); nil keeps only the label.
	SoC func(string) string
	// Files, when set, lets Texts read a report's text files for Identify.
	Files *Files
}

// Report is one upload, as stored.
type Report struct {
	ID         string
	ReceivedAt time.Time
	Channel    string
	Tool       string
	Note       string
	NotePublic string
	YAML       string
	YAMLPublic string
	YAMLSHA256 string
	Facts      Facts
	IDHashes   map[string]string
	Consent    string
	ClientHash string
	Files      []File
	// Through the site's send form: the signed-in sender, and the board they
	// said it is. Empty for ipctool's uploads.
	Member string
	Model  string
	// Proposal: a camera the catalogue does not have, as the sender names it.
	Proposal *Proposal
	// Code: a Club code the upload carried (codes.go); Insert makes the
	// report its member's, and Joins the report it was given to go with.
	Code  string
	Joins string
	// Answers: the report waiting for review this one answers -- sent from
	// its receipt, when its sender was asked for something.
	Answers string
	// Claim: the code that makes a report stored without a member a
	// member's later (claims.go), set by Insert and shown once.
	Claim string
}

// Proposal is a camera the catalogue does not have yet, as its sender names
// it (migration 028).
type Proposal struct {
	Maker string `json:"maker"`
	Board string `json:"board"`
	SoC   string `json:"soc,omitempty"`
}

// File is one file a report brought.
type File struct {
	Position     int    `json:"-"`
	Kind         string `json:"kind"`
	Name         string `json:"name"`
	Mime         string `json:"mime"`
	SHA256       string `json:"-"`
	Bytes        int64  `json:"bytes"`
	PublicSHA256 string `json:"sha256,omitempty"`
	PublicBytes  int64  `json:"-"`
	// Own: a photo its sender said is of their own camera, taken by them
	// (migration 038).
	Own bool `json:"own,omitempty"`
	// PublicMime: the public copy's type when it is not the original's.
	PublicMime string `json:"-"`
}

// Key is the database's report key (migration 016).
func (s *Store) Key(ctx context.Context) (string, error) {
	var k string
	err := s.DB.QueryRow(ctx, `SELECT key FROM report_key`).Scan(&k)
	return k, err
}

// NewID is a report's public id: r- and eight characters, unguessable, so a
// receipt shows only its own report.
func NewID() string {
	const alphabet = "abcdefghijkmnpqrstuvwxyz23456789"
	var b [8]byte
	_, _ = rand.Read(b[:])
	out := []byte("r-")
	for _, c := range b {
		out = append(out, alphabet[int(c)%len(alphabet)])
	}
	return string(out)
}

// UploadsSince counts a client's reports in the window, for the daily limit.
func (s *Store) UploadsSince(ctx context.Context, client string, since time.Time) (int, error) {
	var n int
	err := s.DB.QueryRow(ctx, `SELECT count(*) FROM reports WHERE client_hash = $1 AND received_at >= $2`,
		client, since).Scan(&n)
	return n, err
}

// ErrQuota is an address that has sent its day's reports.
var ErrQuota = errors.New("the daily limit is reached")

// Lock keys: one per client address (the daily limit) and one per stored
// file (placing and removing it).
const (
	lockClient = `SELECT pg_advisory_xact_lock(hashtextextended('report-client:' || $1, 0))`
	lockFileSh = `SELECT pg_advisory_xact_lock_shared(hashtextextended('report-file:' || $1, 0))`
	lockFileEx = `SELECT pg_advisory_xact_lock(hashtextextended('report-file:' || $1, 0))`
)

// Insert stores a report and its files' rows in one transaction. Under the
// client's lock it counts the client's reports again, so uploads racing each
// other cannot pass the limit together. Under a shared lock on each file it
// calls place, which puts the files in the store, then inserts the rows that
// name them: a takedown removing the same bytes holds the exclusive lock, so
// it either finishes first (and place writes the file back) or waits and
// finds the new row.
func (s *Store) Insert(ctx context.Context, r *Report, limit int, place func() error) error {
	hashes, err := json.Marshal(r.IDHashes)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockClient, r.ClientHash); err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM reports WHERE client_hash = $1 AND received_at >= now() - interval '24 hours'`,
			r.ClientHash).Scan(&n); err != nil {
			return err
		}
		if n >= limit {
			return ErrQuota
		}
		if r.Code != "" {
			if err := useCode(ctx, tx, r); err != nil {
				return err
			}
		}
		for _, f := range r.Files {
			for _, sum := range []string{f.SHA256, f.PublicSHA256} {
				if sum == "" {
					continue
				}
				if _, err := tx.Exec(ctx, lockFileSh, sum); err != nil {
					return err
				}
			}
		}
		if err := place(); err != nil {
			return err
		}
		// A fresh id; the space is 32^8, a clash is checked, not caught.
		for {
			r.ID = NewID()
			var taken bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM reports WHERE id = $1)`, r.ID).Scan(&taken); err != nil {
				return err
			}
			if !taken {
				break
			}
		}
		f := r.Facts
		if err := tx.QueryRow(ctx, `
			INSERT INTO reports (id, channel, tool, note, note_public, yaml, yaml_public, yaml_sha256,
			  chip_vendor, chip_model, sensor, flash_id, flash_size, board_vendor, board_model, main_app,
			  id_hashes, backup_consent, client_hash)
			VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18,$19)
			RETURNING received_at`,
			r.ID, r.Channel, r.Tool, r.Note, r.NotePublic, r.YAML, r.YAMLPublic, r.YAMLSHA256,
			f.ChipVendor, f.ChipModel, f.Sensor, f.FlashID, f.FlashSize, f.BoardVendor, f.BoardModel, f.MainApp,
			hashes, r.Consent, r.ClientHash).Scan(&r.ReceivedAt); err != nil {
			return err
		}
		for i, file := range r.Files {
			var pub *string
			var pubBytes *int64
			if file.PublicSHA256 != "" {
				pub, pubBytes = &r.Files[i].PublicSHA256, &r.Files[i].PublicBytes
			}
			if _, err := tx.Exec(ctx, `
				INSERT INTO report_files (report_id, position, kind, name, mime, sha256, bytes, public_sha256, public_bytes, own_photo)
				VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`,
				r.ID, i+1, file.Kind, file.Name, file.Mime, file.SHA256, file.Bytes, pub, pubBytes, ownPhoto(file)); err != nil {
				return err
			}
			r.Files[i].Position = i + 1
		}
		if r.Member != "" || r.Model != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO report_submissions (report_id, member_id, model_id) VALUES ($1, $2, $3)`,
				r.ID, nullable(r.Member), nullable(r.Model)); err != nil {
				return err
			}
		}
		if r.Code != "" {
			if err := markUsed(ctx, tx, r); err != nil {
				return err
			}
		}
		if r.Member == "" {
			r.Claim = newClaimCode()
			if _, err := tx.Exec(ctx, `INSERT INTO report_claims (report_id, code_sha256) VALUES ($1, $2)`, r.ID, claimSum(r.Claim)); err != nil {
				return err
			}
		}
		if r.Answers != "" {
			if _, err := tx.Exec(ctx, `INSERT INTO report_answers (report_id, answers) VALUES ($1, $2)`, r.ID, r.Answers); err != nil {
				return err
			}
		}
		if p := r.Proposal; p != nil {
			if _, err := tx.Exec(ctx, `INSERT INTO report_proposals (report_id, maker, board, soc) VALUES ($1, $2, $3, $4)`,
				r.ID, p.Maker, p.Board, p.SoC); err != nil {
				return err
			}
		}
		return nil
	})
}

// ProposalOf is the camera a report proposes, nil when it names none.
func (s *Store) ProposalOf(ctx context.Context, id string) (*Proposal, error) {
	p := &Proposal{}
	err := s.DB.QueryRow(ctx, `SELECT maker, board, soc FROM report_proposals WHERE report_id = $1`, id).Scan(&p.Maker, &p.Board, &p.SoC)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return p, err
}

// ModelExists says whether the catalogue has the board a sender named.
func (s *Store) ModelExists(ctx context.Context, model string) (bool, error) {
	var ok bool
	err := s.DB.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM board_models WHERE id = $1)`, model).Scan(&ok)
	return ok, err
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// RemoveUnreferenced deletes a stored file if, under its exclusive lock, no
// row names it any more. Takedown's candidates go through here one by one.
func (s *Store) RemoveUnreferenced(ctx context.Context, files *Files, sum string) (bool, error) {
	removed := false
	err := pgx.BeginFunc(ctx, s.DB, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, lockFileEx, sum); err != nil {
			return err
		}
		var used bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM report_files WHERE sha256 = $1 OR public_sha256 = $1)
			OR EXISTS (SELECT 1 FROM report_dump_redactions WHERE redacted_sha256 = $1)`,
			sum).Scan(&used); err != nil {
			return err
		}
		if used {
			return nil
		}
		if err := files.Remove(sum); err != nil {
			return err
		}
		removed = true
		return nil
	})
	return removed, err
}

// Status is a report's newest review: pending, asked, published, rejected
// or withdrawn.
type Status struct {
	State string     `json:"status"`
	At    *time.Time `json:"reviewed_at,omitempty"`
}

// An 'edit' row is the member changing a decided or asked report
// (Store.Edit): it is pending again until a maintainer decides once more.
// An 'ask' row is a question to the sender (Store.Ask). A decision this
// image does not know -- one a newer image wrote -- is pending: waiting,
// never published.
var states = map[string]string{"publish": "published", "reject": "rejected", "withdraw": "withdrawn", "edit": "pending", "ask": "asked"}

// Waiting: a report no maintainer has decided, whether or not one asked.
func Waiting(state string) bool { return state == "pending" || state == "asked" }

func (s *Store) status(ctx context.Context, q querier, id string) (Status, error) {
	var decision string
	var at time.Time
	err := q.QueryRow(ctx, `SELECT decision, at FROM report_reviews WHERE report_id = $1 ORDER BY id DESC LIMIT 1`,
		id).Scan(&decision, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return Status{State: "pending"}, nil
	}
	if err != nil {
		return Status{}, err
	}
	state, ok := states[decision]
	if !ok {
		state = "pending"
	}
	return Status{State: state, At: &at}, nil
}

// Status is a report's state, or ErrNotFound.
func (s *Store) Status(ctx context.Context, id string) (Status, error) {
	if err := s.exists(ctx, id); err != nil {
		return Status{}, err
	}
	return s.status(ctx, s.DB, id)
}

// AnswersOf is the report a report was sent to answer, or "".
func (s *Store) AnswersOf(ctx context.Context, id string) (string, error) {
	var answers string
	err := s.DB.QueryRow(ctx, `SELECT answers FROM report_answers WHERE report_id = $1`, id).Scan(&answers)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return answers, err
}

// AnsweredBy is every report sent to answer this one, oldest first.
func (s *Store) AnsweredBy(ctx context.Context, id string) ([]string, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT a.report_id FROM report_answers a JOIN reports r ON r.id = a.report_id
		WHERE a.answers = $1 ORDER BY r.received_at, r.id`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

type querier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// ErrNotFound is an id no report has.
var ErrNotFound = errors.New("no such report")

// Review records a decision. Publishing and rejecting are rows added, never
// a row changed: the history is the state.
func (s *Store) Review(ctx context.Context, id, decision, by, note string) error {
	if _, ok := states[decision]; !ok || decision == "withdraw" || decision == "edit" || decision == "ask" {
		return fmt.Errorf("a review publishes or rejects; withdrawing is takedown")
	}
	if err := s.exists(ctx, id); err != nil {
		return err
	}
	_, err := s.DB.Exec(ctx, `INSERT INTO report_reviews (report_id, decision, by, note) VALUES ($1,$2,$3,$4)`,
		id, decision, by, note)
	return err
}

func (s *Store) exists(ctx context.Context, id string) error {
	var one int
	err := s.DB.QueryRow(ctx, `SELECT 1 FROM reports WHERE id = $1`, id).Scan(&one)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// Link says which catalogue board a report is from, as fact: LinkAs a
// confirmed link.
func (s *Store) Link(ctx context.Context, id, model, by string) error {
	return s.LinkAs(ctx, id, model, by, Basis{})
}

// LinkAs says which catalogue board a report is from, and how sure that is.
// A report may be linked to several (a module sold on more than one board)
// and relinked. A link already made is left as it is, its certainty too:
// that changes through SetCertainty.
func (s *Store) LinkAs(ctx context.Context, id, model, by string, b Basis) error {
	b, err := b.Checked()
	if err != nil {
		return err
	}
	if b, err = b.public(ctx, s.DB, id); err != nil {
		return err
	}
	if err := s.exists(ctx, id); err != nil {
		return err
	}
	// A link already made is left as it is, and said so: relinking with
	// another certainty is SetCertainty's, not a silent no-op.
	tag, err := s.DB.Exec(ctx, `INSERT INTO report_models (report_id, model_id, by, certainty, evidence) VALUES ($1,$2,$3,$4,$5)
		ON CONFLICT DO NOTHING`, id, model, by, b.Certainty, b.Evidence)
	if err != nil || tag.RowsAffected() > 0 {
		return err
	}
	var was Basis
	if err := s.DB.QueryRow(ctx, `SELECT certainty, evidence FROM report_models WHERE report_id = $1 AND model_id = $2`,
		id, model).Scan(&was.Certainty, &was.Evidence); err != nil {
		return err
	}
	if was != b {
		return fmt.Errorf("%w: it is %s (%q)", ErrLinked, was.Certainty, was.Evidence)
	}
	return nil
}

// ErrLinked is LinkAs's answer for a link already made as sure as another
// basis says: a link is re-graded with SetCertainty (`openipc reports
// certainty`), never by linking again.
var ErrLinked = errors.New("the report is already linked to that board with another certainty")

// Unlink removes a link made in error.
func (s *Store) Unlink(ctx context.Context, id, model string) error {
	return Unguarded(ctx, s.DB, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM report_models WHERE report_id = $1 AND model_id = $2`, id, model)
		return err
	})
}

// SetCertainty is a maintainer saying how sure a link is now: a photo of
// the PCB confirmed it, or it turned out a guess. With SetSensor it is the
// only UPDATE of report_models the guard lets through, of these two columns.
func (s *Store) SetCertainty(ctx context.Context, id, model string, b Basis) error {
	b, err := b.Checked()
	if err != nil {
		return err
	}
	if b, err = b.public(ctx, s.DB, id); err != nil {
		return err
	}
	return Unguarded(ctx, s.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE report_models SET certainty = $3, evidence = $4 WHERE report_id = $1 AND model_id = $2`,
			id, model, b.Certainty, b.Evidence)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNoLink
		}
		return err
	})
}

// sensorName is a part number as a data sheet or a boot log prints it.
var sensorName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._/+-]{0,99}$`)

// SetSensor is a maintainer naming the sensor of the unit a report is on a
// board, read from what the report shows; empty takes it back. The report's
// own sensor, ipctool's, is not touched.
func (s *Store) SetSensor(ctx context.Context, id, model, sensor string) error {
	if sensor != "" && !sensorName.MatchString(sensor) {
		return fmt.Errorf("sensor %q is not a part number", sensor)
	}
	return Unguarded(ctx, s.DB, func(tx pgx.Tx) error {
		tag, err := tx.Exec(ctx, `UPDATE report_models SET sensor = $3 WHERE report_id = $1 AND model_id = $2`, id, model, sensor)
		if err == nil && tag.RowsAffected() == 0 {
			return ErrNoLink
		}
		return err
	})
}

var chipName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._/+-]{0,99}$`)

// SetChip is a maintainer naming a report's chip from what the report shows
// -- a flash dump's device tree or boot header, a photo of the marking --
// over the one it was sent with, which is not touched (migration 051). An
// empty model takes the correction back. Evidence is required either way,
// and every call is kept, with by.
func (s *Store) SetChip(ctx context.Context, id, vendor, model, evidence, by string) error {
	evidence = strings.Join(strings.Fields(evidence), " ")
	switch {
	case model == "" && vendor != "":
		return fmt.Errorf("%w: a chip vendor without a model", ErrBadChip)
	case model != "" && (!chipName.MatchString(model) || (vendor != "" && !chipName.MatchString(vendor))):
		return fmt.Errorf("%w: chip %q %q is not a part number", ErrBadChip, vendor, model)
	case evidence == "":
		return fmt.Errorf("%w: evidence: what shows the chip, e.g. \"device tree: anyka,ak3918av130\"", ErrBadChip)
	case utf8.RuneCountInString(evidence) > 200:
		return fmt.Errorf("%w: evidence: at most 200 characters", ErrBadChip)
	case strings.TrimSpace(by) == "":
		return fmt.Errorf("%w: by: who says so", ErrBadChip)
	}
	tag, err := s.DB.Exec(ctx, `
		INSERT INTO report_chips (report_id, chip_vendor, chip_model, evidence, by_who)
		SELECT id, $2, $3, $4, $5 FROM reports WHERE id = $1`, id, vendor, model, evidence, strings.TrimSpace(by))
	if err == nil && tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return err
}

// EffectiveChip is report id's chip as a maintainer named it (SetChip), and
// whether one did: what a reader parsing the YAML afresh puts over the
// chip ipctool sent.
func (s *Store) EffectiveChip(ctx context.Context, id string) (vendor, model string, corrected bool, err error) {
	err = s.DB.QueryRow(ctx, `SELECT chip_vendor, chip_model, corrected FROM report_chip WHERE report_id = $1`, id).
		Scan(&vendor, &model, &corrected)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

// WithChip is f with report id's named chip over the one parsed, if a
// maintainer named one: board guesses follow the correction.
func (s *Store) WithChip(ctx context.Context, id string, f Facts) (Facts, error) {
	vendor, model, corrected, err := s.EffectiveChip(ctx, id)
	if err != nil || !corrected {
		return f, err
	}
	f.ChipVendor, f.ChipModel = vendor, model
	return f, nil
}

// ErrBadChip is SetChip's answer for a correction it refuses: no evidence,
// a vendor without a model, a name that is no part number.
var ErrBadChip = errors.New("bad chip correction")

// ErrNoLink is SetCertainty's and SetSensor's answer for a report not linked
// to the board.
var ErrNoLink = errors.New("the report is not linked to that board")

// How sure a link is (migration 036): the board itself says so, a good
// inference, or the best there is until someone looks.
const (
	Confirmed = "confirmed"
	Probable  = "probable"
	Guess     = "guess"
)

// Basis is how sure a link is and why: probable, "same platform as
// r-3yi3z6jw". The zero Basis is a confirmed link with nothing to add.
type Basis struct {
	Certainty string `json:"certainty"`
	Evidence  string `json:"evidence,omitempty"`
}

// Checked is b with its certainty defaulted to confirmed, or an error for a
// certainty that is none of the three, evidence too long to show beside a
// link, or a link not confirmed that does not say why.
func (b Basis) Checked() (Basis, error) {
	b.Evidence = strings.Join(strings.Fields(b.Evidence), " ")
	switch b.Certainty {
	case "":
		b.Certainty = Confirmed
	case Confirmed, Probable, Guess:
	default:
		return b, fmt.Errorf("certainty %q: confirmed, probable or guess", b.Certainty)
	}
	if utf8.RuneCountInString(b.Evidence) > 200 {
		return b, errors.New("evidence: at most 200 characters")
	}
	if b.Certainty != Confirmed && b.Evidence == "" {
		return b, fmt.Errorf("a %s link says why: give its evidence", b.Certainty)
	}
	return b, nil
}

// public is b with its evidence as anyone may read it: the report's own
// identifiers and any MAC replaced by their keyed hashes, as its published
// note is (Redact). Only this form is stored: the evidence is shown beside
// the link, and nothing needs it in clear.
func (b Basis) public(ctx context.Context, q querier, id string) (Basis, error) {
	if b.Evidence == "" {
		return b, nil
	}
	var yaml, key string
	err := q.QueryRow(ctx, `SELECT r.yaml, k.key FROM reports r CROSS JOIN report_key k WHERE r.id = $1`, id).Scan(&yaml, &key)
	if errors.Is(err, pgx.ErrNoRows) {
		return b, ErrNotFound
	}
	if err != nil {
		return b, err
	}
	var facts Facts
	if yaml != "" {
		_, facts, _ = Parse(yaml)
	}
	b.Evidence = Redact(b.Evidence, facts, key)
	return b, nil
}

// Unguarded runs fn with the reports' triggers stood down, for this
// transaction only (SET LOCAL). Takedown, Unlink and SetCertainty are its
// only callers; Decide stands it down for one statement when a reject
// unlinks the board its publish added.
func Unguarded(ctx context.Context, db *pgxpool.Pool, fn func(pgx.Tx) error) error {
	return pgx.BeginFunc(ctx, db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SET LOCAL openipc.reports_guard = 'off'`); err != nil {
			return err
		}
		return fn(tx)
	})
}

// Takedown withdraws a report for good -- its owner asked, or the law does.
// The row stays, so its receipt says it was withdrawn; the YAML and the
// board's identifiers are blanked, its files' rows go, and the returned
// sums are the files no other report holds, for the caller to delete.
// The stars it was paid stand, and with them the keyed hashes and classes
// written when they were paid (report_star_cameras, report_star_parts): the
// camera stays paid for, so a later report of it is not paid again.
func (s *Store) Takedown(ctx context.Context, id, by, note string) ([]string, error) {
	return s.takedown(ctx, id, by, note, nil)
}

// takedown is Takedown once allowed, when not nil, has agreed to it under
// the report's lock.
func (s *Store) takedown(ctx context.Context, id, by, note string, allowed func(pgx.Tx) error) ([]string, error) {
	if err := s.exists(ctx, id); err != nil {
		return nil, err
	}
	var orphans []string
	err := Unguarded(ctx, s.DB, func(tx pgx.Tx) error {
		// The report's lock, as an edit and a review hold it: an edit cannot
		// write into a report this takes down.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('report-stars:' || $1, 0))`, id); err != nil {
			return err
		}
		if allowed != nil {
			if err := allowed(tx); err != nil {
				return err
			}
		}
		rows, err := tx.Query(ctx, `
			DELETE FROM report_files WHERE report_id = $1 RETURNING sha256, public_sha256`, id)
		if err != nil {
			return err
		}
		var sums []string
		for rows.Next() {
			var sum string
			var pub *string
			if err := rows.Scan(&sum, &pub); err != nil {
				return err
			}
			sums = append(sums, sum)
			if pub != nil && *pub != sum {
				sums = append(sums, *pub)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		// A redacted copy of a dump (redact_dump.go) is the owner's too:
		// it goes with the dump, unless another report sent the same bytes.
		reds, err := dropRedactions(ctx, tx, sums)
		if err != nil {
			return err
		}
		sums = append(sums, reds...)
		if _, err := tx.Exec(ctx, `
			UPDATE reports SET yaml = '', yaml_public = '', yaml_sha256 = repeat('0', 64), note = '', note_public = '', id_hashes = '{}',
			  chip_vendor = '', chip_model = '', sensor = '', flash_id = '', flash_size = '',
			  board_vendor = '', board_model = '', main_app = ''
			WHERE id = $1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM report_models WHERE report_id = $1`, id); err != nil {
			return err
		}
		if err := boards.DropMarkings(ctx, tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `INSERT INTO report_reviews (report_id, decision, by, note) VALUES ($1,'withdraw',$2,$3)`,
			id, by, note); err != nil {
			return err
		}
		for _, sum := range sums {
			var used bool
			if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM report_files WHERE sha256 = $1 OR public_sha256 = $1)`,
				sum).Scan(&used); err != nil {
				return err
			}
			if !used {
				orphans = append(orphans, sum)
			}
		}
		return nil
	})
	return orphans, err
}

// Stored is every file sum the rows name, for Verify.
func (s *Store) Stored(ctx context.Context) ([]string, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT sha256 FROM report_files UNION SELECT public_sha256 FROM report_files WHERE public_sha256 IS NOT NULL
		ORDER BY 1`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// Verify re-reads every file the rows name and returns the ones missing or
// changed. The nightly job fails on any.
func Verify(ctx context.Context, s *Store, files *Files) (checked int, bad []string, err error) {
	sums, err := s.Stored(ctx)
	if err != nil {
		return 0, nil, err
	}
	for _, sum := range sums {
		ok, err := files.Has(sum)
		if err != nil {
			return checked, bad, err
		}
		checked++
		if !ok {
			bad = append(bad, sum)
		}
	}
	return checked, bad, nil
}
