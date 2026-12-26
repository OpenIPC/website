package boards

import (
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"go.yaml.in/yaml/v3"
)

// What owners sent about their own boards (contributions.yml): a boot log or
// a U-Boot console pasted into an issue, reviewed in the repository and
// published as a unit of the model, source contributor, credited to them.

// applying queues this process's applies in front of the advisory lock.
var applying sync.Mutex

// Contributors is the source of contributed units (migration 003's enum).
const Contributors = "contributor"

// contributedPosition is past any position an import gives a unit.
const contributedPosition = 1_000_000

//go:embed contributions.yml contributions
var contributionsFS embed.FS

// Contribution is one entry of contributions.yml.
type Contribution struct {
	Unit      string            `yaml:"unit"`
	Model     string            `yaml:"model"`
	By        string            `yaml:"by"`
	Evidence  []string          `yaml:"evidence"`
	Sensor    string            `yaml:"sensor"`
	FlashChip string            `yaml:"flash_chip"`
	FlashMB   int               `yaml:"flash_mb"`
	Note      string            `yaml:"note"`
	Files     []ContributedFile `yaml:"files"`
	// PrivateDumps: an owner report's flash dumps that are not public
	// (board_units.private_dumps, migration 044). Zero for contributions.yml.
	PrivateDumps int `yaml:"-"`
	// How sure an owner report's link to Model is, and why (migration
	// 036): a report's unit only. Empty for contributions.yml's, whose
	// board is the reviewer's in the repository.
	LinkCertainty string `yaml:"-"`
	LinkEvidence  string `yaml:"-"`
}

type ContributedFile struct {
	Kind string `yaml:"kind"`
	File string `yaml:"file"`
	// Source is the file's path in the tree it is read from: for
	// contributions.yml, contributions/<unit>/<file>.
	Source string `yaml:"-"`
	// URL, Bytes and SHA256: an owner report's public flash dump, listed
	// at its report's address and never copied (File.URL).
	URL    string `yaml:"-"`
	Bytes  int64  `yaml:"-"`
	SHA256 string `yaml:"-"`
}

// ReceiptMark is in the reference of every unit an owner report made: such
// units are ApplyReportUnits', and contributions.yml never touches them.
const ReceiptMark = "/cameras/report/?id="

// contributedKinds are what an owner's paste can be. A flash dump is not
// one: it is an owner report's backup, never a file in the repository.
var contributedKinds = map[string]bool{
	"uboot_env": true, "boot_log": true, "note": true,
	"photo_front": true, "photo_back": true, "photo_other": true, "pinout": true,
}

// ReportPhotoKind is what an owner report's photo is on its board: the
// pinout when its name says so (the send form has no pinout of its own, and
// the board's ask for one is answered with a photo, #474), as the importers
// read tehno32's file names (imageKind). Only the pinout: a front or back
// guessed from an owner's name ("backup.png") would be wrong as often.
func ReportPhotoKind(name string) string {
	if strings.HasPrefix(strings.ToLower(name), "pinout") {
		return "pinout"
	}
	return "photo_other"
}

var (
	unitShape = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,159}$`)
	fileShape = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

// Contributions are the entries of contributions.yml, checked for shape,
// with every file they name present.
func Contributions() ([]Contribution, error) {
	return parseContributions(contributionsFS)
}

func parseContributions(fsys fs.FS) ([]Contribution, error) {
	b, err := fs.ReadFile(fsys, "contributions.yml")
	if err != nil {
		return nil, err
	}
	var list []Contribution
	if err := yaml.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("contributions.yml: %w", err)
	}
	units, refs := map[string]bool{}, map[string]bool{}
	for i, c := range list {
		where := fmt.Sprintf("contributions.yml entry %d (%s)", i+1, c.Unit)
		if !unitShape.MatchString(c.Unit) || c.Model == "" || c.By == "" || len(c.Evidence) == 0 || len(c.Files) == 0 {
			return nil, fmt.Errorf("%s: needs unit, model, by, evidence and files", where)
		}
		if units[c.Unit] || refs[c.Evidence[0]] {
			return nil, fmt.Errorf("%s: the unit or its first evidence is listed twice", where)
		}
		units[c.Unit], refs[c.Evidence[0]] = true, true
		for _, e := range c.Evidence {
			if !httpURL(e) {
				return nil, fmt.Errorf("%s: evidence %q is not a web page", where, e)
			}
		}
		if c.FlashMB < 0 {
			return nil, fmt.Errorf("%s: flash_mb %d", where, c.FlashMB)
		}
		names := map[string]bool{}
		for _, f := range c.Files {
			if !contributedKinds[f.Kind] {
				return nil, fmt.Errorf("%s: kind %q cannot be contributed", where, f.Kind)
			}
			if !fileShape.MatchString(f.File) || names[f.File] {
				return nil, fmt.Errorf("%s: file name %q", where, f.File)
			}
			names[f.File] = true
			if _, err := fs.Stat(fsys, "contributions/"+c.Unit+"/"+f.File); err != nil {
				return nil, fmt.Errorf("%s: %w", where, err)
			}
		}
	}
	return list, nil
}

// ApplyContributions makes the contributed units exactly what list says.
// An unchanged unit is left alone, a changed one is replaced, and one no
// longer listed is removed with its files. A model the catalogue does not
// have is reported and its entry waits.
func (im *Importer) ApplyContributions(ctx context.Context, list []Contribution) (missing []string, err error) {
	return im.applyContributions(ctx, contributionsFS, list)
}

// ApplyReportUnits does the same for the published owner reports' text and
// photos (reports.PublishedTexts), read from fsys -- the reports' store --
// at each file's Source. Its units are those whose reference is a receipt.
func (im *Importer) ApplyReportUnits(ctx context.Context, fsys fs.FS, list []Contribution) (missing []string, err error) {
	return im.apply(ctx, fsys, func(context.Context) ([]Contribution, error) { return list, nil }, true)
}

// RefreshReportUnits is ApplyReportUnits with the list read by load once
// the apply's lock is held: a refresh started earlier -- the web role's at
// start -- cannot apply a list older than one a later review's refresh
// already applied, and put a report rejected meanwhile back on its board.
func (im *Importer) RefreshReportUnits(ctx context.Context, fsys fs.FS, load func(context.Context) ([]Contribution, error)) (missing []string, err error) {
	return im.apply(ctx, fsys, load, true)
}

func (im *Importer) applyContributions(ctx context.Context, fsys fs.FS, list []Contribution) (missing []string, err error) {
	return im.apply(ctx, fsys, func(context.Context) ([]Contribution, error) { return list, nil }, false)
}

func (im *Importer) apply(ctx context.Context, fsys fs.FS, load func(context.Context) ([]Contribution, error), fromReports bool) (missing []string, err error) {
	// One apply at a time, across processes: the web role at start, after
	// each review, and `openipc reports publish` in the same container all
	// write these units and their directories. Within a process a mutex
	// queues them first, so the waiters do not each hold a pool connection
	// on the advisory lock and leave none for the apply that has it.
	applying.Lock()
	defer applying.Unlock()
	conn, err := im.Pool.Acquire(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Release()
	if _, err := conn.Exec(ctx, `SELECT pg_advisory_lock(hashtextextended('board-contributions', 0))`); err != nil {
		return nil, err
	}
	defer func() {
		_, _ = conn.Exec(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(hashtextextended('board-contributions', 0))`)
	}()
	list, err := load(ctx)
	if err != nil {
		return nil, err
	}
	var keep []string
	for i, c := range list {
		var exists bool
		if err := im.Pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM board_models WHERE id = $1)`, c.Model).Scan(&exists); err != nil {
			return nil, err
		}
		if !exists {
			missing = append(missing, c.Model)
			continue
		}
		keep = append(keep, c.Unit)
		// After every catalogue's own units of the model, as the API lists
		// them; a board shows an owner's first (ownersFirst).
		u := &Unit{ID: c.Unit, Sensor: c.Sensor, FlashChip: c.FlashChip, FlashSizeMB: c.FlashMB,
			SourceRef: c.Evidence[0], Position: contributedPosition + i, Source: Contributors, ContributedBy: c.By}
		for _, f := range c.Files {
			src := f.Source
			if src == "" {
				src = "contributions/" + c.Unit + "/" + f.File
			}
			u.Files = append(u.Files, File{Kind: f.Kind, Name: f.File, Source: src, URL: f.URL, Bytes: f.Bytes, SHA256: f.SHA256})
		}
		if err := im.applyOne(ctx, fsys, c, u); err != nil {
			if !fromReports {
				return nil, err
			}
			// One report's unusable file (a photo nothing can decode) costs
			// that report its unit, not every report after it. What it had
			// is kept as it was.
			im.Log.Error("boards: a published report's unit not listed", "unit", c.Unit, "err", err)
		}
	}
	return missing, im.prune(ctx, keep, fromReports)
}

// applyOne makes one unit what its entry says.
func (im *Importer) applyOne(ctx context.Context, fsys fs.FS, c Contribution, u *Unit) error {
	same, link, placed, err := im.unchanged(ctx, fsys, c, u)
	if err != nil {
		return fmt.Errorf("%s: %w", c.Unit, err)
	}
	if same {
		if link && placed {
			return nil
		}
		// Only how sure the report's link is, or where the unit stands
		// among the others, changed: the row says so, and the unit's
		// directory -- the board's copy of what the owner sent -- is left
		// alone. A unit's position is its report's place in the list, so
		// a review of an older report moves every unit after it; rewriting
		// them all decoded every photo they hold, and the web role ran out
		// of memory doing it (2026-11-12).
		_, err := im.Pool.Exec(ctx, `UPDATE board_units SET link_certainty = $2, link_evidence = $3, position = $5 WHERE id = $1 AND source = $4`,
			c.Unit, null(c.LinkCertainty), c.LinkEvidence, Contributors, u.Position)
		if err == nil && !link {
			im.Log.Info("boards: contribution's link certainty updated", "unit", c.Unit, "certainty", c.LinkCertainty)
		}
		return err
	}
	// Every file must read before anything of the unit's is touched: a
	// unit that cannot be written stays as it was. Each picture is decoded
	// once, by filesIn into the staging directory, which a failure removes
	// before the served one is touched: a second decode here held the
	// memory of the first twice over (MaxDecodeBytes).
	for _, f := range u.Files {
		if f.URL != "" {
			continue
		}
		if _, err := fs.Stat(fsys, f.Source); err != nil {
			return fmt.Errorf("%s: %w", c.Unit, err)
		}
	}
	// Checked before the directory is touched: it may be another source's
	// unit.
	var other string
	err = im.Pool.QueryRow(ctx, `SELECT source::text FROM board_units WHERE id = $1`, c.Unit).Scan(&other)
	if err == nil && other != Contributors {
		return fmt.Errorf("%s: the unit id is already taken by %s", c.Unit, other)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return err
	}
	// The new files are staged beside the served ones and swapped in only
	// once the rows naming them are committed: the board pages, served while
	// a refresh runs, never link a file not yet there, and a rewrite cut
	// short leaves the unit as it was. In Root because a rename does not
	// cross filesystems; what is staged is the published copy, nothing more.
	dir := filepath.Join(im.Root, c.Unit)
	stage := filepath.Join(im.Root, stagingDir, c.Unit)
	if err := os.RemoveAll(stage); err != nil {
		return err
	}
	arts, err := im.filesIn(fsys, u, stage)
	if err != nil {
		_ = os.RemoveAll(stage)
		return fmt.Errorf("%s: %w", c.Unit, err)
	}
	if err := pgx.BeginFunc(ctx, im.Pool, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM board_units WHERE source = $1 AND (id = $2 OR source_ref = $3)`,
			Contributors, c.Unit, u.SourceRef); err != nil {
			return err
		}
		var flash *int
		if c.FlashMB > 0 {
			flash = &c.FlashMB
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO board_units (id, model_id, sensor, flash_chip, flash_size_mb, source, source_ref, contributed_by, notes, position,
			  link_certainty, link_evidence, private_dumps)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`,
			u.ID, c.Model, null(c.Sensor), null(c.FlashChip), flash, Contributors, u.SourceRef, c.By, null(c.Note), u.Position,
			null(c.LinkCertainty), c.LinkEvidence, c.PrivateDumps); err != nil {
			return err
		}
		return insertArtifacts(ctx, tx, u.ID, arts)
	}); err != nil {
		_ = os.RemoveAll(stage)
		return fmt.Errorf("%s: %w", c.Unit, err)
	}
	if err := swapIn(stage, dir); err != nil {
		// The rows name the new files and the old ones are served: the next
		// refresh finds files missing (unchanged) and writes the unit again.
		return fmt.Errorf("%s: %w", c.Unit, err)
	}
	im.Log.Info("boards: contribution applied", "unit", c.Unit, "files", len(arts))
	return nil
}

// stagingDir, under Root, is where a unit's rewrite stages its files.
const stagingDir = ".staging"

// swapIn puts the staged directory where dir is, with no moment between the
// two renames longer than the renames themselves.
func swapIn(stage, dir string) error {
	old := stage + ".old"
	if err := os.RemoveAll(old); err != nil {
		return err
	}
	if err := os.Rename(dir, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err := os.Rename(stage, dir); err != nil {
		_ = os.Rename(old, dir)
		return err
	}
	return os.RemoveAll(old)
}

// prune removes the units of this list (contributions.yml's, or the
// reports') that keep does not name, with their files, and lists the
// contributor source only while it has a unit.
func (im *Importer) prune(ctx context.Context, keep []string, fromReports bool) error {
	if keep == nil {
		keep = []string{}
	}
	return pgx.BeginFunc(ctx, im.Pool, func(tx pgx.Tx) error {
		rows, err := tx.Query(ctx, `
			DELETE FROM board_units WHERE source = $1 AND NOT id = ANY($2) AND (strpos(source_ref, $3) > 0) = $4
			RETURNING id`, Contributors, keep, ReceiptMark, fromReports)
		if err != nil {
			return err
		}
		gone, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return err
		}
		for _, id := range gone {
			if err := os.RemoveAll(filepath.Join(im.Root, id)); err != nil {
				return err
			}
			im.Log.Info("boards: contribution removed", "unit", id)
		}
		var any bool
		if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM board_units WHERE source = $1)`, Contributors).Scan(&any); err != nil {
			return err
		}
		if !any {
			// Unless it says something of a board still (migrations 056, 073).
			_, err = tx.Exec(ctx, `DELETE FROM board_sources WHERE id = $1
				AND NOT EXISTS (SELECT 1 FROM board_model_texts WHERE source = $1)
				AND NOT EXISTS (SELECT 1 FROM board_links WHERE source = $1)`, Contributors)
			return err
		}
		_, err = tx.Exec(ctx, `
			INSERT INTO board_sources (id, name, url, note, ref, position)
			VALUES ($1, 'Board owners', 'https://github.com/OpenIPC/website/issues',
			        'What owners sent about their own boards: boot logs and U-Boot consoles, each reviewed and credited to them.', '',
			        (SELECT coalesce(max(position), 0) + 1 FROM board_sources))
			ON CONFLICT (id) DO NOTHING`, Contributors)
		return err
	})
}

// unchanged says whether the unit is stored exactly as the entry describes
// it: the same fields, and the same files in the same order, byte for byte.
//
// link says whether its link's certainty and evidence are the entry's too.
// They are apart because a change there alone is an UPDATE of the row,
// never a rewrite of the unit; and a unit stored before migration 036 has
// none (NULL), which is a confirmed link, so the first refresh after it
// rebuilds nothing. placed says whether its position is the entry's: a
// unit moved, and nothing else, is an UPDATE as well.
func (im *Importer) unchanged(ctx context.Context, fsys fs.FS, c Contribution, u *Unit) (same, link, placed bool, err error) {
	var model, ref, by, evidence string
	var sensor, chip, note, certainty *string
	var flash *int
	var position, private int
	err = im.Pool.QueryRow(ctx, `
		SELECT model_id, source_ref, coalesce(contributed_by, ''), sensor, flash_chip, flash_size_mb, notes, position,
		  link_certainty, link_evidence, private_dumps
		FROM board_units WHERE id = $1 AND source = $2`, c.Unit, Contributors).
		Scan(&model, &ref, &by, &sensor, &chip, &flash, &note, &position, &certainty, &evidence, &private)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, false, nil
	}
	if err != nil {
		return false, false, false, err
	}
	if model != c.Model || ref != u.SourceRef || by != c.By || deref(sensor) != c.Sensor ||
		deref(chip) != c.FlashChip || deref(note) != c.Note || derefInt(flash) != c.FlashMB ||
		private != c.PrivateDumps {
		return false, false, false, nil
	}
	link = sureAs(deref(certainty)) == sureAs(c.LinkCertainty) && evidence == c.LinkEvidence
	rows, err := im.Pool.Query(ctx, `SELECT kind::text || ' ' || name || ' ' || sha256 || coalesce(' ' || width || 'x' || height, '')
		FROM board_artifacts WHERE unit_id = $1 ORDER BY position`, c.Unit)
	if err != nil {
		return false, false, false, err
	}
	stored, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return false, false, false, err
	}
	var want []string
	for _, f := range u.Files {
		if f.URL != "" {
			want = append(want, f.Kind+" "+f.Name+" "+f.SHA256)
			continue
		}
		b, err := fs.ReadFile(fsys, f.Source)
		if err != nil {
			return false, false, false, err
		}
		w := f.Kind + " " + f.Name + " " + sha256Hex(b)
		// A photo's size is the one it is shown at: one stored before
		// Thumbnail turned photos by their EXIF orientation is rebuilt.
		if isPhoto(f.Kind) {
			if sw, sh, err := ShownSize(b); err == nil {
				w += fmt.Sprintf(" %dx%d", sw, sh)
			}
		}
		want = append(want, w)
	}
	if !slices.Equal(stored, want) {
		return false, false, false, nil
	}
	// The rows are right; the files must be there too (a restored database
	// on an empty BOARDS_ROOT).
	for _, f := range u.Files {
		if f.URL != "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(im.Root, c.Unit, f.Name)); err != nil {
			return false, false, false, nil
		}
	}
	return true, link, position == u.Position, nil
}

// sureAs is a link certainty as compared: none is confirmed.
func sureAs(certainty string) string {
	if certainty == "" {
		return "confirmed"
	}
	return certainty
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func derefInt(n *int) int {
	if n == nil {
		return 0
	}
	return *n
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
