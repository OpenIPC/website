package samples

import (
	"archive/tar"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

// What a maintainer's mirror on the training machines reads
// (tools/sample-mirror): the list of every sample a maintainer may see, by
// which it fetches what it lacks and deletes what an owner deleted, and the
// samples themselves, many to an archive.

const (
	// ListPage is how many samples a page of the list has.
	ListPage = 5000
	// ArchiveMax is how many samples one archive has at most.
	ArchiveMax = 200
	// ArchiveEnd is an archive's last entry: {"ids": [...]}, the samples
	// in it. One without it was cut short.
	ArchiveEnd = "end.json"
)

// Listed is a sample as the list has it.
type Listed struct {
	ID         string    `json:"id"`
	Camera     string    `json:"camera"`
	ReceivedAt time.Time `json:"received_at"`
	Bytes      int       `json:"bytes"`
	Light      string    `json:"light"`
	Why        string    `json:"why"`
	Models     []string  `json:"models"` // their keys
}

// SampleID is what a sample's id looks like.
var SampleID = regexp.MustCompile(`^s-[0-9a-z]{10}$`)

// List is a page of the samples a maintainer may see, by id, after one.
// By id and not by time: an upload that commits late has an earlier time
// than some already listed, and nothing already there is ever skipped.
func (s *Store) List(ctx context.Context, after string, limit int) ([]Listed, error) {
	rows, err := s.DB.Query(ctx, `SELECT x.id, x.camera_id, x.received_at, x.bytes, x.light, x.why,
			ARRAY(SELECT DISTINCT t.model_key FROM sample_stages t WHERE t.sample_id = x.id AND t.logic_name <> $4 ORDER BY 1)
		FROM samples x JOIN sample_cameras c ON c.id = x.camera_id
		WHERE (x.received_at >= $1 OR c.shown_all) AND x.id COLLATE "C" > $2 ORDER BY x.id COLLATE "C" LIMIT $3`,
		s.showFrom(), after, limit, BrokenAim)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Listed, error) {
		var l Listed
		err := r.Scan(&l.ID, &l.Camera, &l.ReceivedAt, &l.Bytes, &l.Light, &l.Why, &l.Models)
		return l, err
	})
}

// Archived is a sample to go into an archive.
type Archived struct {
	ID  string
	doc []byte
}

// ToArchive is those of ids a maintainer may see, by id. The others --
// deleted since they were listed, or not shown -- are left out.
func (s *Store) ToArchive(ctx context.Context, ids []string) ([]Archived, error) {
	rows, err := s.DB.Query(ctx, `SELECT x.id, x.doc FROM samples x JOIN sample_cameras c ON c.id = x.camera_id
		WHERE x.id = ANY($2) AND (x.received_at >= $1 OR c.shown_all) ORDER BY x.id`, s.showFrom(), ids)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (Archived, error) {
		var a Archived
		err := r.Scan(&a.ID, &a.doc)
		return a, err
	})
}

// Archive writes samples to w as a tar: <id>/sample.json, cleaned as the
// export's is, <id>/frame.jpg and <id>/regions/<n>.jpg, then ArchiveEnd. A
// sample whose files went since ToArchive (its owner deleted it) is left
// out, whole. After an error the archive has no ArchiveEnd.
func (s *Store) Archive(w io.Writer, list []Archived) error {
	tw := tar.NewWriter(w)
	put := func(name string, b []byte) error {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o600, Size: int64(len(b)), Typeflag: tar.TypeReg}); err != nil {
			return err
		}
		_, err := tw.Write(b)
		return err
	}
	sent := []string{}
	for _, a := range list {
		pictures, err := s.pictures(a.ID)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return fmt.Errorf("%s: %w", a.ID, err)
		}
		if err := put(a.ID+"/sample.json", Clean(a.doc)); err != nil {
			return err
		}
		for _, p := range pictures {
			if err := put(a.ID+"/"+p.Name, p.Data); err != nil {
				return err
			}
		}
		sent = append(sent, a.ID)
	}
	end, err := json.Marshal(map[string]any{"ids": sent})
	if err != nil {
		return err
	}
	if err := put(ArchiveEnd, end); err != nil {
		return err
	}
	return tw.Close()
}

// pictures reads a sample's pictures: at most MaxSample.
func (s *Store) pictures(id string) ([]Part, error) {
	dir := filepath.Join(s.Root, id)
	var out []Part
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil || !e.Type().IsRegular() || !fileRe.MatchString(filepath.ToSlash(rel)) {
			return err
		}
		b, err := os.ReadFile(p)
		out = append(out, Part{Name: filepath.ToSlash(rel), Data: b})
		return err
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}
