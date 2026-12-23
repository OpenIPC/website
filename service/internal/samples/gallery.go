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

// CollapseUnits are the windows Collapse folds over.
var CollapseUnits = map[string]bool{"minute": true, "hour": true, "day": true}

var (
	ErrNoSample = errors.New("no such sample")
	// ErrBadCursor is a before= this gallery did not give.
	ErrBadCursor = errors.New("before: a cursor this gallery gave")
	ErrNotShown  = errors.New("sent before samples were shown to maintainers, and its owner has not said they may be")
)

func (s *Store) showFrom() time.Time {
	if !s.ShowFrom.IsZero() {
		return s.ShowFrom
	}
	return ShowFrom
}

// GalleryFilter narrows the gallery. Each list is any of its values; an
// empty one is any at all.
type GalleryFilter struct {
	Model    []string // a model's name that ran on the sample
	Label    []string // a label some result has
	Why      []string // the trigger
	Light    []string
	Camera   []string
	Build    []string // device.majestic, exactly
	Decision []string // what the logic after a model decided: "lpr-vote:not_a_vote:whole_unsure"
	// A stage's top score in [ScoreMin, ScoreMax] -- of the Model's stages
	// when Model is given.
	ScoreMin, ScoreMax *float64
	Dropped            bool // some result the logic after its model dropped
	// Collapse keeps one sample a camera sent in each minute, hour or day
	// (CollapseUnits; "" keeps them all), the newest: a parked car or a
	// snowy yard with a post a model takes for a person sends the same
	// picture over and over.
	Collapse string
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

// GalleryItem is one sample's card.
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
	// The stage it was kept for: its model, what the logic after it
	// decided, and its best score.
	TriggerModel string   `json:"trigger_model,omitempty"`
	Decision     string   `json:"decision,omitempty"`
	TopScore     *float64 `json:"top_score,omitempty"`
	// A plate's look: the crop a text model read, its read and how sure.
	Crop     string   `json:"crop,omitempty"`
	Text     string   `json:"text,omitempty"`
	TextConf *float64 `json:"text_conf,omitempty"`
}

type GalleryPage struct {
	Items     []GalleryItem `json:"items"`
	Next      string        `json:"next,omitempty"`
	Shown     int64         `json:"shown"`     // matching the filter, in all
	Hidden    int64         `json:"hidden"`    // matching it but not shown
	Collapsed int64         `json:"collapsed"` // of Shown, folded into a newer one (Collapse)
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
		Logic  *Logic                `json:"logic"`
	} `json:"stages"`
	Trigger Trigger `json:"trigger"`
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
		trigger := st.ID != "" && st.ID == d.Trigger.Stage
		if trigger {
			it.TriggerModel = st.Model.Name
			if st.Logic != nil {
				it.Decision = st.Logic.Name + ":" + st.Logic.Decision
			}
		}
		for _, raw := range st.Result {
			var r galleryResult
			if json.Unmarshal(raw, &r) != nil {
				continue
			}
			score := r.Score
			if score == nil {
				score = r.Conf
			}
			if trigger && score != nil && (it.TopScore == nil || *score > *it.TopScore) {
				v := *score
				it.TopScore = &v
			}
			if st.Output == "text" && it.Text == "" && r.Text != "" {
				it.Text, it.TextConf, it.Crop = r.Text, r.Conf, st.Input.File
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

// galleryQuery is the conditions of a filter as SQL over samples x joined
// to sample_cameras c, and their arguments, numbered from base. skip
// leaves one facet out, for that facet's own counts.
func galleryQuery(f GalleryFilter, from time.Time, skip string) (string, []any) {
	conds := []string{"(x.received_at >= $1 OR c.shown_all)"}
	args := []any{from}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if len(f.Model) > 0 && skip != "model" {
		conds = append(conds, `EXISTS (SELECT 1 FROM sample_stages t JOIN sample_models m ON m.key = t.model_key
			WHERE t.sample_id = x.id AND m.name = ANY(`+arg(f.Model)+`::text[]))`)
	}
	if len(f.Label) > 0 && skip != "label" {
		conds = append(conds, `jsonb_path_exists(x.doc, '$.stages[*].result[*].label ? (@ == $l[*])', jsonb_build_object('l', to_jsonb(`+arg(f.Label)+`::text[])))`)
	}
	for _, c := range []struct {
		name, col string
		vals      []string
	}{{"why", "x.why", f.Why}, {"light", "x.light", f.Light}, {"camera", "x.camera_id", f.Camera},
		{"build", "coalesce(x.doc->'device'->>'majestic', '')", f.Build}} {
		if len(c.vals) > 0 && skip != c.name {
			conds = append(conds, c.col+" = ANY("+arg(c.vals)+"::text[])")
		}
	}
	if len(f.Decision) > 0 && skip != "decision" {
		conds = append(conds, `EXISTS (SELECT 1 FROM sample_stages t WHERE t.sample_id = x.id
			AND t.logic_name || ':' || t.decision = ANY(`+arg(f.Decision)+`::text[]))`)
	}
	if (f.ScoreMin != nil || f.ScoreMax != nil) && skip != "score" {
		q := `EXISTS (SELECT 1 FROM sample_stages t JOIN sample_models m ON m.key = t.model_key
			WHERE t.sample_id = x.id AND t.top_score IS NOT NULL`
		if len(f.Model) > 0 {
			q += ` AND m.name = ANY(` + arg(f.Model) + `::text[])`
		}
		if f.ScoreMin != nil {
			q += ` AND t.top_score >= ` + arg(*f.ScoreMin)
		}
		if f.ScoreMax != nil {
			q += ` AND t.top_score <= ` + arg(*f.ScoreMax)
		}
		conds = append(conds, q+`)`)
	}
	if f.Dropped && skip != "dropped" {
		conds = append(conds, `jsonb_path_exists(x.doc, '$.stages[*].result[*] ? (@.kept == false)')`)
	}
	return "FROM samples x JOIN sample_cameras c ON c.id = x.camera_id WHERE " + strings.Join(conds, " AND "), args
}

// Gallery is a page of the samples maintainers may see, newest first.
func (s *Store) Gallery(ctx context.Context, f GalleryFilter, limit int) (*GalleryPage, error) {
	if limit <= 0 || limit > 96 {
		limit = 48
	}
	from := s.showFrom()
	p := &GalleryPage{Items: []GalleryItem{}}

	// Hidden: what the filter matches among the samples not shown.
	unit := f.Collapse
	if unit != "" && !CollapseUnits[unit] {
		return nil, fmt.Errorf("collapse: minute, hour or day")
	}
	where, args := galleryQuery(f, from, "")
	hidden := strings.Replace(where, "(x.received_at >= $1 OR c.shown_all)", "NOT (x.received_at >= $1 OR c.shown_all)", 1)
	window := "x.received_at"
	if unit != "" {
		window = "date_trunc('" + unit + "', x.received_at)"
	}
	if err := s.DB.QueryRow(ctx, `SELECT count(*), count(DISTINCT (x.camera_id, `+window+`)) `+where, args...).
		Scan(&p.Shown, &p.Collapsed); err != nil {
		return nil, err
	}
	if unit != "" {
		p.Collapsed = p.Shown - p.Collapsed
	} else {
		p.Collapsed = 0
	}
	if err := s.DB.QueryRow(ctx, `SELECT count(*) `+hidden, args...).Scan(&p.Hidden); err != nil {
		return nil, err
	}

	cond := ""
	if f.Before != "" {
		at, id, ok := strings.Cut(f.Before, "_")
		t, err := time.Parse(time.RFC3339Nano, at)
		if !ok || err != nil || !idRe.MatchString(id) {
			return nil, ErrBadCursor
		}
		args = append(args, t, id)
		cond = fmt.Sprintf(" AND (x.received_at, x.id) < ($%d, $%d)", len(args)-1, len(args))
		if unit != "" {
			// Folded, the cursor applies to the kept ones: inside DISTINCT ON
			// it would fold again what is left of a window cut by a page, and
			// an older sample of a window already shown would come back.
			cond = strings.Replace(cond, "x.", "", 2)
		}
	}
	cols := `x.id, x.camera_id, x.received_at, x.why, x.light, coalesce(x.doc->'device'->>'majestic', '') AS build, x.doc`
	q := `SELECT ` + cols + ` ` + where + cond + fmt.Sprintf(` ORDER BY x.received_at DESC, x.id DESC LIMIT %d`, limit+1)
	if unit != "" {
		q = `SELECT id, camera_id, received_at, why, light, build, doc FROM (
			SELECT DISTINCT ON (x.camera_id, ` + window + `) ` + cols + ` ` + where + `
			ORDER BY x.camera_id, ` + window + `, x.received_at DESC, x.id DESC) one
			WHERE true` + cond + `
			ORDER BY received_at DESC, id DESC` + fmt.Sprintf(` LIMIT %d`, limit+1)
	}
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

// GalleryFacets is, for each filter, how many shown samples each of its
// values has under the other filters: what picking it would leave.
type GalleryFacets map[string][]Count

// galleryFacets are the facets and how each one's values are read: a
// column, or a join that gives a sample one row per value.
var galleryFacets = []struct {
	name, join, value string
	// all: every value, not the commonest; a camera or a build past the
	// fortieth must still be pickable.
	all bool
}{
	{"model", `JOIN sample_stages t ON t.sample_id = x.id JOIN sample_models m ON m.key = t.model_key`, `m.name`, false},
	{"label", `CROSS JOIN LATERAL (SELECT DISTINCT r->>'label' AS v
		FROM jsonb_array_elements(CASE WHEN jsonb_typeof(x.doc->'stages') = 'array' THEN x.doc->'stages' ELSE '[]' END) st,
			jsonb_array_elements(CASE WHEN jsonb_typeof(st->'result') = 'array' THEN st->'result' ELSE '[]' END) r
		WHERE jsonb_typeof(r) = 'object' AND st->>'output' <> 'text' AND coalesce(r->>'label', '') <> '') l`, `l.v`, false},
	{"decision", `JOIN sample_stages t ON t.sample_id = x.id AND t.logic_name <> ''`, `t.logic_name || ':' || t.decision`, false},
	{"why", ``, `x.why`, false},
	{"light", ``, `x.light`, false},
	{"camera", ``, `x.camera_id`, true},
	{"build", ``, `coalesce(x.doc->'device'->>'majestic', '')`, true},
}

func limitOf(all bool) string {
	if all {
		return ""
	}
	return " LIMIT 40"
}

// Facets counts each filter's values under the others.
func (s *Store) Facets(ctx context.Context, f GalleryFilter) (GalleryFacets, error) {
	out := GalleryFacets{}
	from := s.showFrom()
	for _, fc := range galleryFacets {
		where, args := galleryQuery(f, from, fc.name)
		// The join goes between FROM's tables and WHERE.
		q := strings.Replace(where, " WHERE ", " "+fc.join+" WHERE ", 1)
		rows, err := s.DB.Query(ctx, `SELECT `+fc.value+`, count(DISTINCT x.id) `+q+` GROUP BY 1 ORDER BY 2 DESC, 1`+limitOf(fc.all), args...)
		list := []Count{}
		if err := collect(rows, err, func(r pgx.Rows) error {
			var c Count
			var v *string
			if err := r.Scan(&v, &c.N); err != nil {
				return err
			}
			if v != nil {
				c.Key = *v
				list = append(list, c)
			}
			return nil
		}); err != nil {
			return nil, err
		}
		out[fc.name] = list
	}
	return out, nil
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
