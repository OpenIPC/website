// Package samples is what cameras send to train their models on: a frame one
// of their models was unsure about, the regions each model saw, and what
// each found -- its stages. A camera sends them only once its owner enrolled
// it with a code from /club, and they are private: no address serves one,
// nobody reviews or labels them -- the training machines take them (openipc
// samples export) and label them with larger models -- and the owner deletes
// theirs when they like.
//
// Nothing here knows what a model is for. A stage is one model's results,
// typed by output -- boxes, quads, text, classes or mask -- and the model is
// named by its manifest (the "model" block of the .json shipped beside it):
// name, revision and its files' sha256. A new model needs nothing here.
package samples

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Outputs are the kinds of result a model gives.
var Outputs = map[string]bool{"boxes": true, "quads": true, "text": true, "classes": true, "mask": true}

// Doc is sample.json. Only what is checked or filtered on is typed; the rest
// is kept as it came (Raw).
type Doc struct {
	Schema  int             `json:"schema"`
	Time    string          `json:"time"`
	Device  json.RawMessage `json:"device"`
	Scene   Scene           `json:"scene"`
	Frame   Frame           `json:"frame"`
	Stages  []Stage         `json:"stages"`
	Trigger Trigger         `json:"trigger"`

	Raw json.RawMessage `json:"-"`
}

type Scene struct {
	Daynight string `json:"daynight"`
	IR       *bool  `json:"ir"`
}

type Frame struct {
	W    int    `json:"w"`
	H    int    `json:"h"`
	File string `json:"file"`
}

type Parent struct {
	Stage string `json:"stage"`
	Item  int    `json:"item"`
}

// Model is a stage's model as its manifest names it.
type Model struct {
	Name  string            `json:"name"`
	Rev   int               `json:"rev"`
	Files map[string]string `json:"files"`
}

type Logic struct {
	Name     string `json:"name"`
	Rev      int    `json:"rev"`
	Decision string `json:"decision"`
}

type Input struct {
	File string `json:"file"`
}

type Stage struct {
	ID     string            `json:"id"`
	Parent *Parent           `json:"parent"`
	Model  Model             `json:"model"`
	Output string            `json:"output"`
	Labels []string          `json:"labels"`
	Input  Input             `json:"input"`
	Result []json.RawMessage `json:"result"`
	Logic  *Logic            `json:"logic"`
}

type Trigger struct {
	Stage string `json:"stage"`
	Why   string `json:"why"`
}

var (
	idRe    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,16}$`)
	nameRe  = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	whyRe   = regexp.MustCompile(`^[a-z_]{1,32}$`)
	fileRe  = regexp.MustCompile(`^(frame|regions/[0-9]{1,2})\.jpg$`)
	sumRe   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	labelRe = regexp.MustCompile(`^.{1,64}$`)
)

const (
	maxStages  = 16
	maxResults = 200
	maxText    = 64
)

// Parse reads and checks sample.json. files are the pictures sent with it,
// by name: every file the document names must be among them, and every one
// sent must be named.
func Parse(b []byte, files map[string]bool) (*Doc, error) {
	b, err := stripAimed(b)
	if err != nil {
		return nil, fmt.Errorf("sample: %v", err)
	}
	d := &Doc{}
	if err := json.Unmarshal(b, d); err != nil {
		return nil, fmt.Errorf("sample: %v", err)
	}
	d.Raw = json.RawMessage(b)
	if d.Schema != 1 {
		return nil, fmt.Errorf("sample: schema %d; this site reads 1", d.Schema)
	}
	if d.Time != "" {
		if _, err := time.Parse(time.RFC3339, d.Time); err != nil {
			return nil, fmt.Errorf("sample: time: RFC 3339, like 2026-11-30T22:14:05+03:00")
		}
	}
	named := map[string]bool{}
	if d.Frame.File != "" {
		if !fileRe.MatchString(d.Frame.File) {
			return nil, fmt.Errorf("frame.file: frame.jpg")
		}
		named[d.Frame.File] = true
	}
	if len(d.Stages) == 0 || len(d.Stages) > maxStages {
		return nil, fmt.Errorf("stages: 1 to %d", maxStages)
	}
	seen := map[string]*Stage{}
	for i := range d.Stages {
		s := &d.Stages[i]
		where := fmt.Sprintf("stages[%d]", i)
		if !idRe.MatchString(s.ID) || seen[s.ID] != nil {
			return nil, fmt.Errorf("%s.id: a short name of letters, digits, _ and -, each stage its own", where)
		}
		if s.Parent != nil {
			p := seen[s.Parent.Stage]
			if p == nil {
				return nil, fmt.Errorf("%s.parent: a stage before it", where)
			}
			if s.Parent.Item < 0 || s.Parent.Item >= len(p.Result) {
				return nil, fmt.Errorf("%s.parent.item: one of %s's results", where, p.ID)
			}
		}
		if err := s.Model.check(); err != nil {
			return nil, fmt.Errorf("%s.model: %v", where, err)
		}
		if !Outputs[s.Output] {
			return nil, fmt.Errorf("%s.output: one of boxes, quads, text, classes, mask", where)
		}
		for _, l := range s.Labels {
			if !labelRe.MatchString(l) {
				return nil, fmt.Errorf("%s.labels: 1 to 64 characters each", where)
			}
		}
		if len(s.Result) > maxResults {
			return nil, fmt.Errorf("%s.result: at most %d", where, maxResults)
		}
		for j, r := range s.Result {
			if err := checkResult(s.Output, r); err != nil {
				return nil, fmt.Errorf("%s.result[%d]: %v", where, j, err)
			}
		}
		if s.Logic != nil && (len(s.Logic.Name) > 32 || len(s.Logic.Decision) > 64 || s.Logic.Rev < 0) {
			return nil, fmt.Errorf("%s.logic: a name of at most 32 characters, a decision of at most 64", where)
		}
		if s.Input.File != "" {
			if !fileRe.MatchString(s.Input.File) || s.Input.File == "frame.jpg" {
				return nil, fmt.Errorf("%s.input.file: regions/<n>.jpg", where)
			}
			named[s.Input.File] = true
		}
		seen[s.ID] = s
	}
	if !whyRe.MatchString(d.Trigger.Why) {
		return nil, fmt.Errorf("trigger.why: a word, like uncertain or random")
	}
	if d.Trigger.Stage != "" && seen[d.Trigger.Stage] == nil {
		return nil, fmt.Errorf("trigger.stage: one of the stages")
	}
	for f := range named {
		if !files[f] {
			return nil, fmt.Errorf("%s is named but was not sent", f)
		}
	}
	for f := range files {
		if !named[f] {
			return nil, fmt.Errorf("%s was sent but sample.json does not name it", f)
		}
	}
	return d, nil
}

// BrokenAim is the logic name of a stage cameras sent in error in plate
// samples: one box filed under the object detector, with no label, at score
// 1, and as the frame's only box -- the vehicle the plate reader looked at,
// not something the detector found. Trained on, every other vehicle in the
// frame would be background (OpenIPC/majestic#448). Cameras not yet updated
// still send it, and nothing else ever has, so it is cut from every sample
// as it arrives, whatever its version, and migration 063 cut it from those
// already kept. It is safe to cut: no sample was ever triggered by it, and
// the stages after it are good without it.
const BrokenAim = "lpr-aim"

// stripAimed cuts BrokenAim stages from sample.json, and the parent links
// to them. Everything else is left as it came.
func stripAimed(b []byte) ([]byte, error) {
	if !strings.Contains(string(b), `"`+BrokenAim+`"`) {
		return b, nil
	}
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	var stages []map[string]json.RawMessage
	if err := json.Unmarshal(doc["stages"], &stages); err != nil {
		return b, nil // Parse says what is wrong with it
	}
	cut := map[string]bool{}
	kept := stages[:0]
	for _, s := range stages {
		var head struct {
			ID    string `json:"id"`
			Logic *Logic `json:"logic"`
		}
		_ = json.Unmarshal(mustJSON(s), &head)
		if head.Logic != nil && head.Logic.Name == BrokenAim {
			cut[head.ID] = true
			continue
		}
		kept = append(kept, s)
	}
	if len(cut) == 0 {
		return b, nil
	}
	for _, s := range kept {
		var p Parent
		if raw, ok := s["parent"]; ok && json.Unmarshal(raw, &p) == nil && cut[p.Stage] {
			delete(s, "parent")
		}
	}
	var trig map[string]json.RawMessage
	if json.Unmarshal(doc["trigger"], &trig) == nil {
		var stage string
		if json.Unmarshal(trig["stage"], &stage) == nil && cut[stage] {
			delete(trig, "stage")
			doc["trigger"] = mustJSON(trig)
		}
	}
	doc["stages"] = mustJSON(kept)
	return json.Marshal(doc)
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func (m *Model) check() error {
	if !nameRe.MatchString(m.Name) {
		return fmt.Errorf("name: letters, digits, _ . and -, at most 64")
	}
	if m.Rev < 0 {
		return fmt.Errorf("rev: not negative")
	}
	if len(m.Files) == 0 || len(m.Files) > 8 {
		return fmt.Errorf("files: 1 to 8, each with its sha256")
	}
	for f, sum := range m.Files {
		if f == "" || len(f) > 64 || strings.ContainsAny(f, "/\\") || !sumRe.MatchString(sum) {
			return fmt.Errorf("files: a file name and its sha256 (64 hex digits)")
		}
	}
	return nil
}

// Key is the model's name and a hash of its files: the exact bytes that ran.
func (m *Model) Key() string {
	names := make([]string, 0, len(m.Files))
	for f := range m.Files {
		names = append(names, f)
	}
	sort.Strings(names)
	h := sha256.New()
	for _, f := range names {
		fmt.Fprintf(h, "%s %s\n", f, m.Files[f])
	}
	return m.Name + "@" + hex.EncodeToString(h.Sum(nil))[:16]
}

func score(v *float64, name string) error {
	if v == nil {
		return nil
	}
	if math.IsNaN(*v) || *v < 0 || *v > 1 {
		return fmt.Errorf("%s: 0 to 1", name)
	}
	return nil
}

// checkResult is one result of a stage, by its output type.
func checkResult(output string, raw json.RawMessage) error {
	var r struct {
		Box       []float64       `json:"box"`
		Quad      json.RawMessage `json:"quad"`
		Label     *string         `json:"label"`
		Score     *float64        `json:"score"`
		Text      *string         `json:"text"`
		Conf      *float64        `json:"conf"`
		GlyphConf []float64       `json:"glyph_conf"`
		Mask      *string         `json:"mask"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return err
	}
	if err := score(r.Score, "score"); err != nil {
		return err
	}
	if err := score(r.Conf, "conf"); err != nil {
		return err
	}
	for _, g := range r.GlyphConf {
		if err := score(&g, "glyph_conf"); err != nil {
			return err
		}
	}
	if r.Label != nil && !labelRe.MatchString(*r.Label) {
		return fmt.Errorf("label: 1 to 64 characters")
	}
	switch output {
	case "boxes":
		if len(r.Box) != 4 || r.Box[2] < 0 || r.Box[3] < 0 {
			return fmt.Errorf("box: [x, y, w, h]")
		}
	case "quads":
		var flat []float64
		var pairs [][]float64
		if json.Unmarshal(r.Quad, &flat) == nil && len(flat) == 8 {
			break
		}
		if json.Unmarshal(r.Quad, &pairs) != nil || len(pairs) != 4 {
			return fmt.Errorf("quad: four corners, [[x, y], ...] or [x0, y0, ..., x3, y3]")
		}
		for _, p := range pairs {
			if len(p) != 2 {
				return fmt.Errorf("quad: four corners, [[x, y], ...]")
			}
		}
	case "text":
		if r.Text == nil || len([]rune(*r.Text)) > maxText {
			return fmt.Errorf("text: at most %d characters", maxText)
		}
	case "classes":
		if r.Label == nil {
			return fmt.Errorf("label: what the picture is")
		}
	case "mask":
		if r.Mask == nil || len(*r.Mask) > 65536 {
			return fmt.Errorf("mask: at most 64 KiB")
		}
	}
	return nil
}

// Top is a stage's best score or confidence, and how many results it had.
func (s *Stage) Top() (*float64, int) {
	var top *float64
	for _, raw := range s.Result {
		var r struct {
			Score *float64 `json:"score"`
			Conf  *float64 `json:"conf"`
		}
		if json.Unmarshal(raw, &r) != nil {
			continue
		}
		v := r.Score
		if v == nil {
			v = r.Conf
		}
		if v != nil && (top == nil || *v > *top) {
			x := *v
			top = &x
		}
	}
	return top, len(s.Result)
}

// Light is the scene's light, as filtered on.
func (d *Doc) Light() string {
	switch {
	case d.Scene.Daynight == "day" || d.Scene.Daynight == "night":
		return d.Scene.Daynight
	case d.Scene.IR != nil && *d.Scene.IR:
		return "night"
	}
	return "unknown"
}
