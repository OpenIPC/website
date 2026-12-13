package reports

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// textCopy is the public copy of a report's text file sum: the original,
// redacted by the report's own facts (Redact), and its place, which puts it
// in the store. It is what prepare made when the file arrived, made again
// by today's Redact.
func (s *Store) textCopy(ctx context.Context, tx pgx.Tx, id, sum string) (*PublicCopy, func() error, error) {
	if s.Files == nil {
		return nil, nil, errors.New("reports: no file store to read the original from")
	}
	facts, key, err := redactBy(ctx, tx, id)
	if err != nil {
		return nil, nil, err
	}
	src, err := s.Files.Read(sum)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	pub := []byte(Redact(string(src), facts, key))
	h := sha256.Sum256(pub)
	pc := &PublicCopy{SHA256: hex.EncodeToString(h[:]), Bytes: int64(len(pub))}
	return pc, func() error { _, err := s.Files.Put(pub); return err }, nil
}

// photoCopy is the public copy of a photo sent as sum: the original
// without its metadata (StripPhoto), and its place, which puts it in the
// store. It is the original itself when there was nothing to drop.
func (s *Store) photoCopy(sum string) (*PublicCopy, func() error, error) {
	if s.Files == nil {
		return nil, nil, errors.New("reports: no file store to read the original from")
	}
	src, err := s.Files.Read(sum)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	pub, err := StripPhoto(src)
	if err != nil {
		return nil, nil, err
	}
	h := sha256.Sum256(pub)
	pc := &PublicCopy{SHA256: hex.EncodeToString(h[:]), Bytes: int64(len(pub))}
	if pc.SHA256 == sum {
		return pc, func() error { return nil }, nil
	}
	return pc, func() error { _, err := s.Files.Put(pub); return err }, nil
}

// redactBy is what a report's text is redacted by: the facts of its YAML and
// the database's key.
func redactBy(ctx context.Context, q querier, id string) (Facts, string, error) {
	var yaml, key string
	err := q.QueryRow(ctx, `SELECT r.yaml, k.key FROM reports r CROSS JOIN report_key k WHERE r.id = $1`, id).Scan(&yaml, &key)
	if errors.Is(err, pgx.ErrNoRows) {
		return Facts{}, "", ErrNotFound
	}
	if err != nil {
		return Facts{}, "", err
	}
	var facts Facts
	if yaml != "" {
		_, facts, _ = Parse(yaml)
	}
	return facts, key, nil
}

// redactByAll is redactBy for many reports at once: each one's facts, and
// the key.
func redactByAll(ctx context.Context, db *pgxpool.Pool, ids []string) (map[string]Facts, string, error) {
	out := map[string]Facts{}
	var key string
	if err := db.QueryRow(ctx, `SELECT key FROM report_key`).Scan(&key); err != nil {
		return nil, "", err
	}
	if len(ids) == 0 {
		return out, key, nil
	}
	rows, err := db.Query(ctx, `SELECT id, yaml FROM reports WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, "", err
	}
	defer rows.Close()
	for rows.Next() {
		var id, yaml string
		if err := rows.Scan(&id, &yaml); err != nil {
			return nil, "", err
		}
		var f Facts
		if yaml != "" {
			_, f, _ = Parse(yaml)
		}
		out[id] = f
	}
	return out, key, rows.Err()
}

// Redone is what Redo changed, or would change, in one report.
type Redone struct {
	Report string `json:"report"`
	// YAML and Note: the public YAML or note changed.
	YAML bool `json:"yaml,omitempty"`
	Note bool `json:"note,omitempty"`
	// Files: the positions of the text files and photos given a new public copy.
	Files []int `json:"files,omitempty"`
	// Unreadable: the positions of photos published as sent whose
	// structure StripPhoto cannot walk, left as they are for a reviewer
	// (`reports photo <id> <pos> blur|private`).
	Unreadable []int `json:"unreadable,omitempty"`
}

// Changed is whether anything public changed, or a photo could not be.
func (r Redone) Changed() bool { return r.YAML || r.Note || len(r.Files) > 0 || len(r.Unreadable) > 0 }

// Redo redacts report id's public text again with today's Redact: its YAML,
// its note and each text file that is published (a file kept private stays
// so), and makes each photo published as sent over without its metadata
// (StripPhoto). When Redact learns a new identifier (a vendor's cloud ID),
// what was published before it is made over. dry says what would change
// and changes nothing. Each file made over is logged in report_photo_reviews
// (as_sent, by), which gives its board copy a new name (PublishedTexts): a
// board file is cached for a month. The returned sums are public copies no row names any
// more, for the caller to delete (RemoveUnreferenced).
func (s *Store) Redo(ctx context.Context, id, by string, dry bool) (Redone, []string, error) {
	done := Redone{Report: id}
	var orphans []string
	var placed []string
	err := Unguarded(ctx, s.DB, func(tx pgx.Tx) error {
		// The report's lock, as an edit, a review and a photo decision hold it.
		if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended('report-stars:' || $1, 0))`, id); err != nil {
			return err
		}
		facts, key, err := redactBy(ctx, tx, id)
		if err != nil {
			return err
		}
		var yaml, yamlPub, note, notePub string
		if err := tx.QueryRow(ctx, `SELECT yaml, yaml_public, note, note_public FROM reports WHERE id = $1`, id).
			Scan(&yaml, &yamlPub, &note, &notePub); err != nil {
			return err
		}
		if y := Redact(yaml, facts, key); y != yamlPub {
			done.YAML = true
			yamlPub = y
		}
		if n := Redact(note, facts, key); n != notePub {
			done.Note = true
			notePub = n
		}
		if (done.YAML || done.Note) && !dry {
			if _, err := tx.Exec(ctx, `UPDATE reports SET yaml_public = $2, note_public = $3 WHERE id = $1`, id, yamlPub, notePub); err != nil {
				return err
			}
		}
		// A photo a reviewer blurred is a copy made without metadata
		// already, and keeps its regions; the rest are as sent.
		rows, err := tx.Query(ctx, `SELECT position, kind, sha256, public_sha256 FROM report_files f
			WHERE report_id = $1 AND public_sha256 IS NOT NULL
			  AND coalesce((SELECT action FROM report_photo_reviews pr WHERE pr.report_id = f.report_id AND pr.position = f.position
			    ORDER BY pr.id DESC LIMIT 1), '') <> 'blur'
			ORDER BY position`, id)
		if err != nil {
			return err
		}
		type file struct {
			pos            int
			kind, sum, pub string
		}
		var files []file
		for rows.Next() {
			var f file
			if err := rows.Scan(&f.pos, &f.kind, &f.sum, &f.pub); err != nil {
				return err
			}
			if textKinds[f.kind] || f.kind == "photo" {
				files = append(files, f)
			}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, f := range files {
			if _, err := tx.Exec(ctx, lockFileSh, f.sum); err != nil {
				return err
			}
			copyOf := func() (*PublicCopy, func() error, error) { return s.textCopy(ctx, tx, id, f.sum) }
			if f.kind == "photo" {
				copyOf = func() (*PublicCopy, func() error, error) { return s.photoCopy(f.sum) }
			}
			pc, place, err := copyOf()
			if errors.Is(err, ErrUnreadablePhoto) {
				done.Unreadable = append(done.Unreadable, f.pos)
				continue
			}
			if err != nil {
				return err
			}
			if pc.SHA256 == f.pub {
				continue
			}
			done.Files = append(done.Files, f.pos)
			if dry {
				continue
			}
			if _, err := tx.Exec(ctx, lockFileSh, pc.SHA256); err != nil {
				return err
			}
			if err := place(); err != nil {
				return err
			}
			placed = append(placed, pc.SHA256)
			if _, err := tx.Exec(ctx, `UPDATE report_files SET public_sha256 = $3, public_bytes = $4 WHERE report_id = $1 AND position = $2`,
				id, f.pos, pc.SHA256, pc.Bytes); err != nil {
				return err
			}
			if _, err := tx.Exec(ctx, `INSERT INTO report_photo_reviews (report_id, position, action, public_sha256, by)
				VALUES ($1, $2, 'as_sent', $3, $4)`, id, f.pos, pc.SHA256, by); err != nil {
				return err
			}
			if f.pub != f.sum {
				var used bool
				if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM report_files WHERE sha256 = $1 OR public_sha256 = $1)`, f.pub).Scan(&used); err != nil {
					return err
				}
				if !used {
					orphans = append(orphans, f.pub)
				}
			}
		}
		return nil
	})
	if err != nil {
		// What was placed before it failed belongs to no row.
		for _, sum := range placed {
			_, _ = s.RemoveUnreferenced(ctx, s.Files, sum)
		}
		return done, nil, err
	}
	return done, orphans, nil
}

// IDs is every report's id, oldest first: what `openipc reports redact`
// goes over when it is named none.
func (s *Store) IDs(ctx context.Context) ([]string, error) {
	rows, err := s.DB.Query(ctx, `SELECT id FROM reports ORDER BY received_at, id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}
