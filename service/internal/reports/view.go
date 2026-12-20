package reports

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// View is a report as anyone may see it: GET /api/v1/reports/{id}. Until a
// report is published it is a receipt -- what arrived, not what it says.
type View struct {
	Schema     int       `json:"schema"`
	ID         string    `json:"id"`
	ReceivedAt time.Time `json:"received_at"`
	Channel    string    `json:"channel"`
	Status
	Consent string `json:"backup_consent"`
	// The rest only once published.
	Facts *Facts     `json:"facts,omitempty"`
	YAML  string     `json:"yaml,omitempty"`
	Tool  string     `json:"tool,omitempty"`
	Note  string     `json:"note,omitempty"`
	Files []ViewFile `json:"files"`
	// Boards the report was matched to, and how many other published
	// reports come from the same physical board.
	Models    []ViewModel `json:"models"`
	SameBoard int         `json:"same_board"`
	// Guess is, while a report waits for review, the catalogue board it most
	// likely is -- a name from the catalogue, nothing from the report.
	Guess *Match `json:"guess,omitempty"`
	// Question: while the report is asked, what the reviewer asked its
	// sender (Store.Ask). Anyone with the id reads it, as they read the
	// receipt: for a report sent signed out it is the only way to the sender.
	Question string `json:"question,omitempty"`
	// MarkingWanted: while it waits, nothing in it says which board it is
	// (MarkingWanted), and a photo of the board's marking would.
	MarkingWanted bool `json:"marking_wanted,omitempty"`
}

// MarkingWanted is a report that does not say which board it is: ipctool
// read no board code, the sender named no board and proposed none, it goes
// with no other report (with: the report it joins or answers), and no photo
// came with it. The chip and the
// sensor are shared by dozens of boards; a maintainer cannot place it
// without asking for the board's marking.
func MarkingWanted(f Facts, model string, proposal *Proposal, with string, photos int) bool {
	return strings.TrimSpace(f.BoardModel) == "" && model == "" && proposal == nil && with == "" && photos == 0
}

type ViewFile struct {
	// Position is the file's place in the report, which its addresses
	// carry: a maintainer's page links a private one at
	// /api/v1/club/reports/{id}/files/{position}.
	Position int    `json:"position"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Bytes    int64  `json:"bytes"`
	SHA256   string `json:"sha256,omitempty"`
	URL      string `json:"url,omitempty"`
	// Private: stored for OpenIPC's maintainers and never served (a backup
	// its owner did not agree to share).
	Private bool `json:"private,omitempty"`
}

type ViewModel struct {
	ID           string `json:"id"`
	Model        string `json:"model"`
	Manufacturer string `json:"manufacturer"`
	// How sure a published report's link to the board is, and why
	// (migration 036); only a View's models say.
	Certainty string `json:"certainty,omitempty"`
	Evidence  string `json:"evidence,omitempty"`
}

// Public reads the view of one report.
func (s *Store) Public(ctx context.Context, id string) (*View, error) {
	v := &View{Schema: 1, ID: id, Files: []ViewFile{}, Models: []ViewModel{}}
	var f Facts
	var hashes []byte
	err := s.DB.QueryRow(ctx, `
		SELECT received_at, channel, backup_consent, tool, note_public, yaml_public,
		  c.chip_vendor, c.chip_model, sensor, flash_id, flash_size, board_vendor, board_model, main_app, id_hashes
		FROM reports r JOIN report_chip c ON c.report_id = r.id WHERE r.id = $1`, id).Scan(&v.ReceivedAt, &v.Channel, &v.Consent, &v.Tool, &v.Note, &v.YAML,
		&f.ChipVendor, &f.ChipModel, &f.Sensor, &f.FlashID, &f.FlashSize, &f.BoardVendor, &f.BoardModel, &f.MainApp, &hashes)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if v.Status, err = s.status(ctx, s.DB, id); err != nil {
		return nil, err
	}
	published := v.State == "published"
	if !published {
		v.YAML, v.Tool, v.Note = "", "", ""
	} else {
		v.Facts = &f
	}
	facts, key, err := redactBy(ctx, s.DB, id)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(ctx, `
		SELECT position, kind, name, bytes, public_sha256, public_bytes, coalesce(public_mime, '')
		FROM report_files WHERE report_id = $1 ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var pos int
		var file ViewFile
		var pub *string
		var pubBytes *int64
		var pubMime string
		if err := rows.Scan(&pos, &file.Kind, &file.Name, &file.Bytes, &pub, &pubBytes, &pubMime); err != nil {
			return nil, err
		}
		file.Position = pos
		file.Private = pub == nil
		file.Name = publicFileName(file.Name, facts, key)
		if published && pub != nil {
			file.Name = publicName(file.Name, pubMime)
			file.SHA256, file.Bytes = *pub, *pubBytes
			file.URL = "/api/v1/reports/" + id + "/files/" + strconv.Itoa(pos) + "?v=" + VersionOf(*pub)
		}
		v.Files = append(v.Files, file)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if !published {
		if Waiting(v.State) {
			devices, _ := s.DeviceIDs(ctx, id)
			if id, err := IdentifyDevices(ctx, s.DB, f, devices); err == nil && len(id.Matches) > 0 {
				id = id.Public()
				v.Guess = &id.Matches[0]
			}
			if v.MarkingWanted, err = s.markingWanted(ctx, id, f, v.Files); err != nil {
				return nil, err
			}
		}
		if v.State == "asked" {
			if err := s.DB.QueryRow(ctx, `SELECT note FROM report_reviews WHERE report_id = $1 ORDER BY id DESC LIMIT 1`, id).
				Scan(&v.Question); err != nil {
				return nil, err
			}
		}
		return v, nil
	}
	mrows, err := s.DB.Query(ctx, `
		SELECT m.id, coalesce(m.model, ''), mf.name, rm.certainty, rm.evidence FROM report_models rm
		JOIN board_models m ON m.id = rm.model_id JOIN board_manufacturers mf ON mf.id = m.manufacturer_id
		WHERE rm.report_id = $1 ORDER BY m.id`, id)
	if err != nil {
		return nil, err
	}
	if v.Models, err = pgx.CollectRows(mrows, pgx.RowToStructByPos[ViewModel]); err != nil {
		return nil, err
	}
	var ids map[string]string
	_ = json.Unmarshal(hashes, &ids)
	if len(ids) > 0 {
		// Another published report sharing any identifier's keyed hash is
		// the same board, reported again.
		err = s.DB.QueryRow(ctx, `
			SELECT count(*) FROM reports r
			WHERE r.id <> $1
			  AND EXISTS (SELECT 1 FROM jsonb_each_text(r.id_hashes) a JOIN jsonb_each_text($2::jsonb) b USING (key, value))
			  AND (SELECT decision FROM report_reviews rv WHERE rv.report_id = r.id ORDER BY rv.id DESC LIMIT 1) = 'publish'`,
			id, hashes).Scan(&v.SameBoard)
		if err != nil {
			return nil, err
		}
	}
	return v, nil
}

// markingWanted is MarkingWanted for a stored report; one that was
// answered from its receipt has had what it wanted sent.
func (s *Store) markingWanted(ctx context.Context, id string, f Facts, files []ViewFile) (bool, error) {
	photos := 0
	for _, file := range files {
		if file.Kind == "photo" {
			photos++
		}
	}
	var model string
	err := s.DB.QueryRow(ctx, `SELECT coalesce(model_id, '') FROM report_submissions WHERE report_id = $1`, id).Scan(&model)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return false, err
	}
	p, err := s.ProposalOf(ctx, id)
	if err != nil {
		return false, err
	}
	joins, err := s.JoinsOf(ctx, id)
	if err != nil {
		return false, err
	}
	answers, err := s.AnswersOf(ctx, id)
	if err != nil {
		return false, err
	}
	by, err := s.AnsweredBy(ctx, id)
	if err != nil {
		return false, err
	}
	return len(by) == 0 && MarkingWanted(f, model, p, joins+answers, photos), nil
}

// ForModel is every published report linked to one board, newest first:
// what the board's panel lists.
func (s *Store) ForModel(ctx context.Context, model string) ([]*View, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT r.id FROM reports r JOIN report_models rm ON rm.report_id = r.id
		WHERE rm.model_id = $1
		  AND (SELECT decision FROM report_reviews rv WHERE rv.report_id = r.id ORDER BY rv.id DESC LIMIT 1) = 'publish'
		ORDER BY r.received_at DESC LIMIT 50`, model)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	out := []*View{}
	for _, id := range ids {
		v, err := s.Public(ctx, id)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, nil
}

// Served is a published report's file, for the download handler: the stored
// copy that may be served, or ErrNotFound.
func (s *Store) Served(ctx context.Context, id string, position int) (sum, name, mime, kind string, err error) {
	st, err := s.status(ctx, s.DB, id)
	if err != nil {
		return
	}
	if st.State != "published" {
		err = ErrNotFound
		return
	}
	var pub *string
	var pubMime string
	err = s.DB.QueryRow(ctx, `SELECT public_sha256, name, mime, coalesce(public_mime, ''), kind FROM report_files WHERE report_id = $1 AND position = $2`,
		id, position).Scan(&pub, &name, &mime, &pubMime, &kind)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && pub == nil) {
		err = ErrNotFound
		return
	}
	if err != nil {
		return
	}
	sum = *pub
	facts, key, err := redactBy(ctx, s.DB, id)
	if err != nil {
		return
	}
	name = publicFileName(name, facts, key)
	// A photo's blurred copy may be another type than the original: it is
	// served as what it is.
	if pubMime != "" {
		mime, name = pubMime, publicName(name, pubMime)
	}
	return
}

// Listed is one line of `openipc reports list`.
type Listed struct {
	ID         string    `json:"id"`
	ReceivedAt time.Time `json:"received_at"`
	Channel    string    `json:"channel"`
	Status     string    `json:"status"`
	Chip       string    `json:"chip"`
	Sensor     string    `json:"sensor"`
	Board      string    `json:"board"`
	Files      int       `json:"files"`
	Consent    string    `json:"backup_consent"`
	Models     []string  `json:"models"`
}

// List is the review queue: every report, newest first, or those in one
// state.
func (s *Store) List(ctx context.Context, state string) ([]Listed, error) {
	rows, err := s.DB.Query(ctx, `
		SELECT r.id, r.received_at, r.channel,
		  coalesce((SELECT CASE decision WHEN 'publish' THEN 'published' WHEN 'reject' THEN 'rejected' WHEN 'withdraw' THEN 'withdrawn' WHEN 'ask' THEN 'asked' ELSE 'pending' END
		            FROM report_reviews rv WHERE rv.report_id = r.id ORDER BY rv.id DESC LIMIT 1), 'pending'),
		  (SELECT trim(c.chip_vendor || ' ' || c.chip_model) FROM report_chip c WHERE c.report_id = r.id),
		  r.sensor, trim(r.board_vendor || ' ' || r.board_model),
		  (SELECT count(*) FROM report_files f WHERE f.report_id = r.id)::int, r.backup_consent,
		  coalesce((SELECT array_agg(model_id ORDER BY model_id) FROM report_models rm WHERE rm.report_id = r.id), '{}')
		FROM reports r ORDER BY r.received_at DESC`)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[Listed])
	if err != nil || state == "" {
		return all, err
	}
	var out []Listed
	for _, l := range all {
		if l.Status == state {
			out = append(out, l)
		}
	}
	return out, nil
}

// Private reads a report whole -- the YAML as sent, every file -- for the
// reviewer's `openipc reports show`. Never served.
func (s *Store) Private(ctx context.Context, id string) (*Report, error) {
	r := &Report{ID: id}
	var hashes []byte
	err := s.DB.QueryRow(ctx, `
		SELECT received_at, channel, tool, note, yaml, yaml_public, backup_consent, id_hashes
		FROM reports WHERE id = $1`, id).Scan(&r.ReceivedAt, &r.Channel, &r.Tool, &r.Note, &r.YAML, &r.YAMLPublic,
		&r.Consent, &hashes)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal(hashes, &r.IDHashes)
	rows, err := s.DB.Query(ctx, `
		SELECT position, kind, name, mime, sha256, bytes, coalesce(public_sha256, ''), coalesce(public_bytes, 0),
		  coalesce(own_photo, false), coalesce(public_mime, '')
		FROM report_files WHERE report_id = $1 ORDER BY position`, id)
	if err != nil {
		return nil, err
	}
	r.Files, err = pgx.CollectRows(rows, pgx.RowToStructByPos[File])
	return r, err
}

// publicFileName is a file's name as anyone is shown it, on the receipt, the
// report's page and its download: redacted as the report's text is, so a
// name that carries the camera's MAC or serial does not show it
// ("backup-msc313e-nor8m-008801136757.bin", r-8dms3edt, the MAC ipctool
// read). A stored name has only letters, digits, '.', '_' and '-'
// (fileName), so a MAC sent as 02:11:... is kept as 02_11_...: it is read
// as the MAC it was (nameMAC). A mark is made fit for a file name ("<mac:1a2b...>" is
// "mac-1a2b...") and the name kept to fileName's length, its two ends as
// fileName keeps them. The sender and the maintainers are given the name
// as sent.
func publicFileName(name string, f Facts, key string) string {
	// Two MACs one character apart share it as their boundary, and a
	// match takes it with the first: each pass finds what the last left.
	r := name
	for range 4 {
		next := nameMAC.ReplaceAllStringFunc(r, func(m string) string {
			g := nameMAC.FindStringSubmatchIndex(m)
			mac := strings.ToLower(strings.NewReplacer("_", ":", "-", ":").Replace(m[g[2]:g[3]]))
			if zeroish(mac) {
				return m
			}
			return m[:g[2]] + "mac-" + Keyed(key, "mac", mac) + m[g[3]:]
		})
		if next == r {
			break
		}
		r = next
	}
	r = Redact(r, f, key)
	if r == name {
		return name
	}
	r = strings.NewReplacer("<", "", ">", "", ":", "-", "/", "-", `"`, "").Replace(r)
	if len(r) > maxFileName {
		r = r[:maxFileName/2] + r[len(r)-maxFileName/2:]
	}
	return r
}

// nameMAC is a MAC as a stored name spells it -- its colons made
// underscores, or hyphens -- between characters that are not hex digits:
// Redact's \b takes an underscore for part of a word, and a name joins its
// words with them.
var nameMAC = regexp.MustCompile(`(?i)(?:^|[^0-9a-f])((?:[0-9a-f]{2}_){5}[0-9a-f]{2}|(?:[0-9a-f]{2}-){5}[0-9a-f]{2})(?:$|[^0-9a-f])`)
