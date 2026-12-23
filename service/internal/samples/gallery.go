package samples

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ShowFrom is when samples became something OpenIPC's maintainers look at:
// the camera's dataset setting and the Club's samples page say so for
// everything received since. A sample from before is shown only when its
// camera's owner said so (sample_cameras.shown_all, SetShownAll).
var ShowFrom = time.Date(2026, 12, 24, 0, 0, 0, 0, time.UTC)

var (
	ErrNoSample = errors.New("no such sample")
	ErrNotShown = errors.New("sent before samples were shown to maintainers, and its owner has not said they may be")
)

func (s *Store) showFrom() time.Time {
	if !s.ShowFrom.IsZero() {
		return s.ShowFrom
	}
	return ShowFrom
}

// GalleryFilter narrows the gallery; an empty field is any.
type GalleryFilter struct {
	Model  string // a model's name that ran on the sample
	Why    string // the trigger
	Light  string
	Label  string // a label some result has
	Camera string
	Build  string // device.majestic, exactly
	// Before is the cursor: the next page starts after this sample.
	Before string
}

// GalleryBox is a result drawn on a picture, in that picture's pixels: a
// box (x, y, w, h) or a quad (four corners), its label and score, and
// whether the logic after the model kept it.
type GalleryBox struct {
	Box   []float64 `json:"box,omitempty"`
	Quad  []float64 `json:"quad,omitempty"`
	Label string    `json:"label,omitempty"`
	Score *float64  `json:"score,omitempty"`
	Kept  *bool     `json:"kept,omitempty"`
}

// GalleryItem is one sample's card: its frame and what was found on it.
type GalleryItem struct {
	ID         string       `json:"id"`
	Camera     string       `json:"camera"`
	ReceivedAt time.Time    `json:"received_at"`
	Why        string       `json:"why"`
	Light      string       `json:"light"`
	Build      string       `json:"build,omitempty"`
	FrameW     int          `json:"frame_w"`
	FrameH     int          `json:"frame_h"`
	Frame      bool         `json:"frame"` // frame.jpg was sent
	Boxes      []GalleryBox `json:"boxes"` // on the frame
	Models     []string     `json:"models"`
	Regions    int          `json:"regions"`
	Text       string       `json:"text,omitempty"` // a text model's read, the first
	TextConf   *float64     `json:"text_conf,omitempty"`
}

type GalleryPage struct {
	Items  []GalleryItem `json:"items"`
	Next   string        `json:"next,omitempty"`
	Shown  int64         `json:"shown"`  // matching the filter, in all
	Hidden int64         `json:"hidden"` // matching it but not shown
}

// The parts of a document the gallery reads, tolerant of anything else.
type galleryDoc struct {
	Frame  Frame `json:"frame"`
	Stages []struct {
		ID     string                `json:"id"`
		Parent *Parent               `json:"parent"`
		Model  struct{ Name string } `json:"model"`
		Output string                `json:"output"`
		Input  struct{ File string } `json:"input"`
		Result []json.RawMessage     `json:"result"`
	} `json:"stages"`
}

type galleryResult struct {
	Box   json.RawMessage `json:"box"`
	Quad  json.RawMessage `json:"quad"`
	Label string          `json:"label"`
	Score *float64        `json:"score"`
	Conf  *float64        `json:"conf"`
	Kept  *bool           `json:"kept"`
	Text  string          `json:"text"`
}

// Draw is a result as something to draw, or false when it has nothing to
// draw (a class, a text).
func (r galleryResult) Draw() (GalleryBox, bool) {
	g := GalleryBox{Label: r.Label, Score: r.Score, Kept: r.Kept}
	if g.Score == nil {
		g.Score = r.Conf
	}
	if len(r.Box) > 0 {
		var b []float64
		if json.Unmarshal(r.Box, &b) == nil && len(b) == 4 {
			g.Box = b
			return g, true
		}
	}
	if len(r.Quad) > 0 {
		var flat []float64
		if json.Unmarshal(r.Quad, &flat) == nil && len(flat) == 8 {
			g.Quad = flat
			return g, true
		}
		var pairs [][]float64
		if json.Unmarshal(r.Quad, &pairs) == nil && len(pairs) == 4 {
			for _, p := range pairs {
				if len(p) != 2 {
					return g, false
				}
				g.Quad = append(g.Quad, p...)
			}
			return g, true
		}
	}
	return g, false
}

func itemOf(id, camera string, at time.Time, why, light, build string, raw []byte) GalleryItem {
	it := GalleryItem{ID: id, Camera: camera, ReceivedAt: at, Why: why, Light: light, Build: build, Boxes: []GalleryBox{}, Models: []string{}}
	var d galleryDoc
	if json.Unmarshal(raw, &d) != nil {
		return it
	}
	it.FrameW, it.FrameH, it.Frame = d.Frame.W, d.Frame.H, d.Frame.File != ""
	seen := map[string]bool{}
	for _, st := range d.Stages {
		if st.Model.Name != "" && !seen[st.Model.Name] {
			seen[st.Model.Name] = true
			it.Models = append(it.Models, st.Model.Name)
		}
		if st.Input.File != "" {
			it.Regions++
		}
		for _, raw := range st.Result {
			var r galleryResult
			if json.Unmarshal(raw, &r) != nil {
				continue
			}
			if st.Output == "text" && it.Text == "" && r.Text != "" {
				it.Text, it.TextConf = r.Text, r.Conf
			}
			// On the frame: a stage on the whole picture, not a region.
			if st.Input.File == "" && st.Parent == nil {
				if g, ok := r.Draw(); ok && len(it.Boxes) < 40 {
					it.Boxes = append(it.Boxes, g)
				}
			}
		}
	}
	return it
}

const galleryWhere = `FROM samples x JOIN sample_cameras c ON c.id = x.camera_id
	WHERE ($1 = '' OR EXISTS (SELECT 1 FROM sample_stages t JOIN sample_models m ON m.key = t.model_key
	                         WHERE t.sample_id = x.id AND m.name = $1))
	  AND ($2 = '' OR x.why = $2)
	  AND ($3 = '' OR x.light = $3)
	  AND ($4 = '' OR jsonb_path_exists(x.doc, '$.stages[*].result[*] ? (@.label == $l)', jsonb_build_object('l', $4::text)))
	  AND ($5 = '' OR x.camera_id = $5)
	  AND ($6 = '' OR coalesce(x.doc->'device'->>'majestic', '') = $6)`

// Gallery is a page of the samples maintainers may see, newest first.
func (s *Store) Gallery(ctx context.Context, f GalleryFilter, limit int) (*GalleryPage, error) {
	if limit <= 0 || limit > 96 {
		limit = 48
	}
	from := s.showFrom()
	args := []any{f.Model, f.Why, f.Light, f.Label, f.Camera, f.Build, from}
	p := &GalleryPage{Items: []GalleryItem{}}
	if err := s.DB.QueryRow(ctx, `SELECT count(*) FILTER (WHERE x.received_at >= $7 OR c.shown_all),
			count(*) FILTER (WHERE NOT (x.received_at >= $7 OR c.shown_all)) `+galleryWhere, args...).Scan(&p.Shown, &p.Hidden); err != nil {
		return nil, err
	}
	q := `SELECT x.id, x.camera_id, x.received_at, x.why, x.light, coalesce(x.doc->'device'->>'majestic', ''), x.doc ` +
		galleryWhere + ` AND (x.received_at >= $7 OR c.shown_all)`
	if f.Before != "" {
		at, id, ok := strings.Cut(f.Before, "_")
		t, err := time.Parse(time.RFC3339Nano, at)
		if !ok || err != nil || !idRe.MatchString(id) {
			return nil, fmt.Errorf("before: a cursor this gallery gave")
		}
		args = append(args, t, id)
		q += ` AND (x.received_at, x.id) < ($8, $9)`
	}
	q += fmt.Sprintf(` ORDER BY x.received_at DESC, x.id DESC LIMIT %d`, limit+1)
	rows, err := s.DB.Query(ctx, q, args...)
	if err := collect(rows, err, func(r pgx.Rows) error {
		var id, camera, why, light, build string
		var at time.Time
		var doc []byte
		if err := r.Scan(&id, &camera, &at, &why, &light, &build, &doc); err != nil {
			return err
		}
		p.Items = append(p.Items, itemOf(id, camera, at, why, light, build, doc))
		return nil
	}); err != nil {
		return nil, err
	}
	if len(p.Items) > limit {
		last := p.Items[limit-1]
		p.Items = p.Items[:limit]
		p.Next = last.ReceivedAt.UTC().Format(time.RFC3339Nano) + "_" + last.ID
	}
	return p, nil
}

// GallerySample is one sample whole, for a maintainer: its document as it
// came, and the pictures it has.
type GallerySample struct {
	GalleryItem
	Doc   json.RawMessage `json:"doc"`
	Files []string        `json:"files"`
}

// shown is a sample's row if a maintainer may see it.
func (s *Store) shown(ctx context.Context, id string) (GalleryItem, []byte, error) {
	var camera, why, light, build string
	var at time.Time
	var doc []byte
	var all bool
	err := s.DB.QueryRow(ctx, `SELECT x.camera_id, x.received_at, x.why, x.light, coalesce(x.doc->'device'->>'majestic', ''), x.doc, c.shown_all
		FROM samples x JOIN sample_cameras c ON c.id = x.camera_id WHERE x.id = $1`, id).
		Scan(&camera, &at, &why, &light, &build, &doc, &all)
	if errors.Is(err, pgx.ErrNoRows) {
		return GalleryItem{}, nil, ErrNoSample
	}
	if err != nil {
		return GalleryItem{}, nil, err
	}
	if at.Before(s.showFrom()) && !all {
		return GalleryItem{}, nil, ErrNotShown
	}
	return itemOf(id, camera, at, why, light, build, doc), doc, nil
}

// Sample is one sample whole, if a maintainer may see it.
func (s *Store) Sample(ctx context.Context, id string) (*GallerySample, error) {
	it, doc, err := s.shown(ctx, id)
	if err != nil {
		return nil, err
	}
	g := &GallerySample{GalleryItem: it, Doc: doc, Files: []string{}}
	dir := filepath.Join(s.Root, id)
	_ = filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		if rel = filepath.ToSlash(rel); fileRe.MatchString(rel) {
			g.Files = append(g.Files, rel)
		}
		return nil
	})
	sort.Strings(g.Files)
	return g, nil
}

// SampleFile is a sample's picture, frame.jpg or regions/<n>.jpg, if a
// maintainer may see it: its path on disk.
func (s *Store) SampleFile(ctx context.Context, id, name string) (string, error) {
	if !fileRe.MatchString(name) {
		return "", ErrNoSample
	}
	if _, _, err := s.shown(ctx, id); err != nil {
		return "", err
	}
	p := filepath.Join(s.Root, id, filepath.FromSlash(name))
	if st, err := os.Stat(p); err != nil || !st.Mode().IsRegular() {
		return "", ErrNoSample
	}
	return p, nil
}

// SetShownAll is an owner's say over one of their cameras: whether
// maintainers may see what it sent before ShowFrom too. False if the
// camera is not the member's.
func (s *Store) SetShownAll(ctx context.Context, member, camera string, all bool) (bool, error) {
	t, err := s.DB.Exec(ctx, `UPDATE sample_cameras SET shown_all = $3 WHERE id = $1 AND member_id = $2`, camera, member, all)
	return t.RowsAffected() == 1, err
}
