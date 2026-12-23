package samples

import (
	"context"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
)

// Overview is the maintainers' first look at the training data: how much
// is coming, from which cameras and builds, what it is made of, and what
// needs a hand. It is counts and distributions only. Owners are told nobody
// at OpenIPC reviews their samples, so nothing here is a sample: no picture,
// no read plate, no time of day a camera saw something, no owner. Cameras
// are their random k- ids.
type Overview struct {
	GeneratedAt time.Time        `json:"generated_at"`
	Storage     OverviewStorage  `json:"storage"`
	Totals      OverviewTotals   `json:"totals"`
	Limits      OverviewLimits   `json:"limits"`
	Daily       []OverviewDay    `json:"daily"`
	Cameras     []OverviewCamera `json:"cameras"`
	Builds      []OverviewBuild  `json:"builds"`
	Models      []OverviewModel  `json:"models"`
	Triggers    []Count          `json:"triggers"`
	Light       []Count          `json:"light"`
	Answers     OverviewAnswers  `json:"answers"`
	Flags       []Flag           `json:"flags"`
}

type OverviewStorage struct {
	// Readable is false when the samples' disk could not be read: free
	// space is then unknown, not zero, and nothing is judged from it.
	Readable     bool   `json:"readable"`
	FreeBytes    uint64 `json:"free_bytes"`
	FloorBytes   uint64 `json:"floor_bytes"`
	SampleBytes  int64  `json:"sample_bytes"`
	DailyBytes7d int64  `json:"daily_bytes_7d"` // the samples' own growth, a day, over the last week
}

type OverviewTotals struct {
	Samples        int64 `json:"samples"`
	Samples24h     int64 `json:"samples_24h"`
	Cameras        int64 `json:"cameras"` // enrolled and not revoked
	Revoked        int64 `json:"revoked"`
	Sending24h     int64 `json:"sending_24h"`
	Members        int64 `json:"members"`
	CodesIssued30d int64 `json:"codes_issued_30d"`
	CodesUsed30d   int64 `json:"codes_used_30d"`
}

type OverviewLimits struct {
	PerCamera      int   `json:"per_camera"`
	BytesPerCamera int64 `json:"bytes_per_camera"`
	BytesPerMember int64 `json:"bytes_per_member"`
}

// OverviewDay is one UTC day: every sample, and how many each model ran on.
type OverviewDay struct {
	Day     string           `json:"day"`
	Samples int64            `json:"samples"`
	Bytes   int64            `json:"bytes"`
	Models  map[string]int64 `json:"models"`
}

type OverviewCamera struct {
	ID         string     `json:"id"`
	EnrolledAt time.Time  `json:"enrolled_at"`
	Revoked    bool       `json:"revoked"`
	Samples    int64      `json:"samples"`
	Bytes      int64      `json:"bytes"`
	LastAt     *time.Time `json:"last_at,omitempty"`
	Samples24h int64      `json:"samples_24h"`
	Bytes24h   int64      `json:"bytes_24h"`
	Share7d    float64    `json:"share_7d"` // of every camera's samples in the last week
	SoC        string     `json:"soc,omitempty"`
	Sensor     string     `json:"sensor,omitempty"`
	Build      string     `json:"build,omitempty"`
}

type OverviewBuild struct {
	Build   string    `json:"build"`
	Samples int64     `json:"samples"`
	Cameras int64     `json:"cameras"`
	First   time.Time `json:"first"`
	Last    time.Time `json:"last"`
	Defect  string    `json:"defect,omitempty"`
}

// OverviewModel is one model's last 30 days, by name: its revisions, how
// often it ran, how often it found nothing, how sure it was, the labels it
// gave, and what the code after it decided. A name sent with more than one
// output type is one model, shown with the output it ran with most.
type OverviewModel struct {
	Name         string  `json:"name"`
	Output       string  `json:"output"`
	Revs         []int   `json:"revs"`
	Samples      int64   `json:"samples"`
	Stages       int64   `json:"stages"`
	Results      int64   `json:"results"`
	Empty        int64   `json:"empty"`  // stages with no result
	Scores       []int64 `json:"scores"` // the top score of each stage with one, in tenths
	Labels       []Count `json:"labels"` // the most given, of LabelsAll
	LabelsAll    int64   `json:"labels_all"`
	Sizes        []Count `json:"sizes,omitempty"` // boxes and quads: result widths, input pixels
	Decisions    []Count `json:"decisions"`       // the most made, of DecisionsAll
	DecisionsAll int64   `json:"decisions_all"`
	Day          int64   `json:"day"`
	Night        int64   `json:"night"`
}

type Count struct {
	Key string `json:"key"`
	N   int64  `json:"n"`
}

// OverviewAnswers is what the cameras' addresses answered since this
// process started, by status: refusals are not stored anywhere else.
type OverviewAnswers struct {
	Since  time.Time        `json:"since"`
	Enrol  map[string]int64 `json:"enrol"`
	Upload map[string]int64 `json:"upload"`
}

// Flag is something a maintainer should look at, worst first.
type Flag struct {
	Level   string  `json:"level"` // "critical", "warning" or "info"
	Kind    string  `json:"kind"`
	Subject string  `json:"subject,omitempty"`
	Value   float64 `json:"value,omitempty"`
}

// KnownDefects are builds whose samples are known to be short of something,
// by a part of their device.majestic. What they lack, not how the camera came
// to lack it.
var KnownDefects = map[string]string{
	// Plate looks at a vehicle carry no input.box: where the look was cut
	// from the frame is unknown (OpenIPC/majestic#448). The aimed vehicle
	// they did send, filed under the detector, was cut (BrokenAim).
	"8a1e9bf": "no_input_box",
}

func defectOf(build string) string {
	for k, v := range KnownDefects {
		if strings.Contains(build, k) {
			return v
		}
	}
	return ""
}

const (
	stalledAfter   = 24 * time.Hour
	nearQuota      = 0.8
	dominantShare  = 0.6
	headroomLow    = 5 << 30
	headroomCrit   = 2 << 30
	fewLight       = 0.1 // a model with less than this share of day or of night
	fewLightMin    = 100 // once it has this many samples of known light
	shownLabels    = 10
	shownDecisions = 8
	overviewWindow = "30 days"
	// How long an overview is served again: it is a page a maintainer
	// reloads, and each one scans a month of documents.
	overviewTTL = time.Minute
)

// processStart is when the tally of answers began.
var processStart = time.Now().UTC()

// collect runs each of a query's rows through scan, and says why it
// stopped: a failure halfway is the query's error, never a short answer.
func collect(rows pgx.Rows, err error, scan func(pgx.Rows) error) error {
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// Overview is the overview as of now, or as of under a minute ago: reloads
// are served the same answer, and one computes it while the others wait.
func (s *Store) Overview(ctx context.Context, now time.Time) (*Overview, error) {
	s.overviewMu.Lock()
	defer s.overviewMu.Unlock()
	if c := s.overviewCache; c != nil && now.Sub(c.GeneratedAt) >= 0 && now.Sub(c.GeneratedAt) < overviewTTL {
		return c, nil
	}
	o, err := s.computeOverview(ctx, now)
	if err != nil {
		return nil, err
	}
	s.overviewCache = o
	return o, nil
}

func (s *Store) computeOverview(ctx context.Context, now time.Time) (*Overview, error) {
	o := &Overview{GeneratedAt: now.UTC(), Daily: []OverviewDay{}, Cameras: []OverviewCamera{}, Builds: []OverviewBuild{},
		Models: []OverviewModel{}, Triggers: []Count{}, Light: []Count{}, Flags: []Flag{}}
	o.Limits = OverviewLimits{PerCamera: DailyPerCamera, BytesPerCamera: DailyBytes, BytesPerMember: s.memberBytes()}
	db := s.DB

	o.Storage.FloorBytes = s.minFree()
	if free, err := s.free(); err == nil {
		o.Storage.Readable, o.Storage.FreeBytes = true, free
	}
	if err := db.QueryRow(ctx, `SELECT count(*), coalesce(sum(bytes), 0),
			count(*) FILTER (WHERE received_at > now() - interval '1 day'),
			coalesce(sum(bytes) FILTER (WHERE received_at > now() - interval '7 days'), 0) / 7
		FROM samples`).Scan(&o.Totals.Samples, &o.Storage.SampleBytes, &o.Totals.Samples24h, &o.Storage.DailyBytes7d); err != nil {
		return nil, err
	}
	if err := db.QueryRow(ctx, `SELECT count(*) FILTER (WHERE revoked_at IS NULL), count(*) FILTER (WHERE revoked_at IS NOT NULL),
			count(DISTINCT member_id) FILTER (WHERE revoked_at IS NULL),
			(SELECT count(DISTINCT camera_id) FROM samples WHERE received_at > now() - interval '1 day'),
			(SELECT count(*) FROM sample_codes WHERE created_at > now() - interval '30 days'),
			(SELECT count(*) FROM sample_codes WHERE created_at > now() - interval '30 days' AND used_at IS NOT NULL)
		FROM sample_cameras`).Scan(&o.Totals.Cameras, &o.Totals.Revoked, &o.Totals.Members, &o.Totals.Sending24h,
		&o.Totals.CodesIssued30d, &o.Totals.CodesUsed30d); err != nil {
		return nil, err
	}

	// The days, and each model's samples a day.
	rows, err := db.Query(ctx, `SELECT to_char(received_at AT TIME ZONE 'UTC', 'YYYY-MM-DD'), count(*), sum(bytes)
		FROM samples WHERE received_at > now() - interval '`+overviewWindow+`' GROUP BY 1 ORDER BY 1`)
	if err := collect(rows, err, func(r pgx.Rows) error {
		d := OverviewDay{Models: map[string]int64{}}
		if err := r.Scan(&d.Day, &d.Samples, &d.Bytes); err != nil {
			return err
		}
		o.Daily = append(o.Daily, d)
		return nil
	}); err != nil {
		return nil, err
	}
	days := map[string]*OverviewDay{}
	for i := range o.Daily {
		days[o.Daily[i].Day] = &o.Daily[i]
	}
	rows, err = db.Query(ctx, `SELECT to_char(x.received_at AT TIME ZONE 'UTC', 'YYYY-MM-DD'), m.name, count(DISTINCT x.id)
		FROM samples x JOIN sample_stages t ON t.sample_id = x.id JOIN sample_models m ON m.key = t.model_key
		WHERE x.received_at > now() - interval '`+overviewWindow+`' GROUP BY 1, 2`)
	if err := collect(rows, err, func(r pgx.Rows) error {
		var day, model string
		var n int64
		if err := r.Scan(&day, &model, &n); err != nil {
			return err
		}
		if d := days[day]; d != nil {
			d.Models[model] = n
		}
		return nil
	}); err != nil {
		return nil, err
	}

	// The cameras: what each sent, lately, and what it last said it was.
	rows, err = db.Query(ctx, `WITH week AS (SELECT count(*)::float8 AS n FROM samples WHERE received_at > now() - interval '7 days')
		SELECT c.id, c.enrolled_at, c.revoked_at IS NOT NULL, count(x.id), coalesce(sum(x.bytes), 0), max(x.received_at),
			count(x.id) FILTER (WHERE x.received_at > now() - interval '1 day'),
			coalesce(sum(x.bytes) FILTER (WHERE x.received_at > now() - interval '1 day'), 0),
			CASE WHEN (SELECT n FROM week) > 0 THEN count(x.id) FILTER (WHERE x.received_at > now() - interval '7 days') / (SELECT n FROM week) ELSE 0 END,
			coalesce(l.soc, ''), coalesce(l.sensor, ''), coalesce(l.build, '')
		FROM sample_cameras c LEFT JOIN samples x ON x.camera_id = c.id
		LEFT JOIN LATERAL (SELECT y.doc->'device'->>'soc' AS soc, y.doc->'device'->>'sensor' AS sensor, y.doc->'device'->>'majestic' AS build
			FROM samples y WHERE y.camera_id = c.id ORDER BY y.received_at DESC LIMIT 1) l ON true
		GROUP BY c.id, l.soc, l.sensor, l.build ORDER BY count(x.id) DESC, c.enrolled_at`)
	if err := collect(rows, err, func(r pgx.Rows) error {
		var c OverviewCamera
		if err := r.Scan(&c.ID, &c.EnrolledAt, &c.Revoked, &c.Samples, &c.Bytes, &c.LastAt, &c.Samples24h, &c.Bytes24h,
			&c.Share7d, &c.SoC, &c.Sensor, &c.Build); err != nil {
			return err
		}
		o.Cameras = append(o.Cameras, c)
		return nil
	}); err != nil {
		return nil, err
	}

	rows, err = db.Query(ctx, `SELECT coalesce(doc->'device'->>'majestic', ''), count(*), count(DISTINCT camera_id), min(received_at), max(received_at)
		FROM samples GROUP BY 1 ORDER BY max(received_at) DESC`)
	if err := collect(rows, err, func(r pgx.Rows) error {
		var b OverviewBuild
		if err := r.Scan(&b.Build, &b.Samples, &b.Cameras, &b.First, &b.Last); err != nil {
			return err
		}
		b.Defect = defectOf(b.Build)
		o.Builds = append(o.Builds, b)
		return nil
	}); err != nil {
		return nil, err
	}

	if err := s.overviewModels(ctx, o); err != nil {
		return nil, err
	}
	if o.Triggers, err = s.counts(ctx, `SELECT why, count(*) FROM samples WHERE received_at > now() - interval '7 days' GROUP BY 1 ORDER BY 2 DESC`); err != nil {
		return nil, err
	}
	if o.Light, err = s.counts(ctx, `SELECT light, count(*) FROM samples WHERE received_at > now() - interval '7 days' GROUP BY 1 ORDER BY 2 DESC`); err != nil {
		return nil, err
	}
	o.Answers = s.tally.read()
	o.Flags = flagsOf(o, now)
	return o, nil
}

// num is a JSON value as a number, or NULL when it is not one: a document
// is kept as it came, and Postgres reads its keys as they are spelled, so
// nothing in it can be relied on to be a number.
func num(expr string) string {
	return `CASE WHEN jsonb_typeof(` + expr + `) = 'number' THEN (` + expr + `)::text::float8 END`
}

func (s *Store) overviewModels(ctx context.Context, o *Overview) error {
	byName := map[string]*OverviewModel{}
	var order []string
	rows, err := s.DB.Query(ctx, `SELECT m.name, mode() WITHIN GROUP (ORDER BY m.output), array_agg(DISTINCT m.rev),
			count(DISTINCT t.sample_id), count(*), sum(t.results), count(*) FILTER (WHERE t.results = 0),
			count(DISTINCT t.sample_id) FILTER (WHERE x.light = 'day'), count(DISTINCT t.sample_id) FILTER (WHERE x.light = 'night')
		FROM sample_stages t JOIN sample_models m ON m.key = t.model_key JOIN samples x ON x.id = t.sample_id
		WHERE x.received_at > now() - interval '`+overviewWindow+`' GROUP BY m.name ORDER BY count(*) DESC, m.name`)
	if err := collect(rows, err, func(r pgx.Rows) error {
		m := &OverviewModel{Revs: []int{}, Scores: make([]int64, 10), Labels: []Count{}, Decisions: []Count{}}
		var revs []int32
		if err := r.Scan(&m.Name, &m.Output, &revs, &m.Samples, &m.Stages, &m.Results, &m.Empty, &m.Day, &m.Night); err != nil {
			return err
		}
		for _, v := range revs {
			m.Revs = append(m.Revs, int(v))
		}
		sort.Ints(m.Revs)
		byName[m.Name] = m
		order = append(order, m.Name)
		return nil
	}); err != nil {
		return err
	}

	// How sure: each stage's top score, in tenths.
	rows, err = s.DB.Query(ctx, `SELECT m.name, least(greatest(floor(t.top_score * 10), 0), 9)::int, count(*)
		FROM sample_stages t JOIN sample_models m ON m.key = t.model_key JOIN samples x ON x.id = t.sample_id
		WHERE x.received_at > now() - interval '`+overviewWindow+`' AND t.top_score IS NOT NULL GROUP BY 1, 2`)
	if err := collect(rows, err, func(r pgx.Rows) error {
		var name string
		var bin int
		var n int64
		if err := r.Scan(&name, &bin, &n); err != nil {
			return err
		}
		if m := byName[name]; m != nil {
			m.Scores[bin] += n
		}
		return nil
	}); err != nil {
		return err
	}

	rows, err = s.DB.Query(ctx, `SELECT m.name, t.logic_name || ':' || t.decision, count(*)
		FROM sample_stages t JOIN sample_models m ON m.key = t.model_key JOIN samples x ON x.id = t.sample_id
		WHERE x.received_at > now() - interval '`+overviewWindow+`' AND t.logic_name <> '' GROUP BY 1, 2 ORDER BY 3 DESC, 2`)
	if err := collect(rows, err, func(r pgx.Rows) error {
		var name, key string
		var n int64
		if err := r.Scan(&name, &key, &n); err != nil {
			return err
		}
		if m := byName[name]; m != nil {
			m.DecisionsAll += n
			if len(m.Decisions) < shownDecisions {
				m.Decisions = append(m.Decisions, Count{key, n})
			}
		}
		return nil
	}); err != nil {
		return err
	}

	// Labels and result widths, counted in the database from the documents:
	// never a text model's reads, and only counts come back.
	width := `CASE WHEN st->>'output' = 'boxes' THEN ` + num(`r->'box'->2`) + `
		WHEN st->>'output' = 'quads' AND jsonb_typeof(r->'quad'->0) = 'number' THEN
			sqrt(power(` + num(`r->'quad'->2`) + ` - ` + num(`r->'quad'->0`) + `, 2) + power(` + num(`r->'quad'->3`) + ` - ` + num(`r->'quad'->1`) + `, 2))
		WHEN st->>'output' = 'quads' AND jsonb_typeof(r->'quad'->0) = 'array' THEN
			sqrt(power(` + num(`r->'quad'->1->0`) + ` - ` + num(`r->'quad'->0->0`) + `, 2) + power(` + num(`r->'quad'->1->1`) + ` - ` + num(`r->'quad'->0->1`) + `, 2))
		END`
	rows, err = s.DB.Query(ctx, `WITH res AS (
			SELECT st->'model'->>'name' AS name, coalesce(nullif(r->>'label', ''), '(none)') AS label, `+width+` AS w
			FROM samples x, jsonb_array_elements(CASE WHEN jsonb_typeof(x.doc->'stages') = 'array' THEN x.doc->'stages' ELSE '[]' END) st,
				jsonb_array_elements(CASE WHEN jsonb_typeof(st->'result') = 'array' THEN st->'result' ELSE '[]' END) r
			WHERE x.received_at > now() - interval '`+overviewWindow+`' AND st->>'output' IN ('boxes', 'quads', 'classes')
				AND jsonb_typeof(r) = 'object')
		SELECT name, 'label', label, count(*) FROM res GROUP BY 1, 3
		UNION ALL
		SELECT name, 'size', CASE WHEN w < 32 THEN '<32' WHEN w < 64 THEN '32-63' WHEN w < 128 THEN '64-127'
			WHEN w < 256 THEN '128-255' ELSE '256+' END, count(*) FROM res WHERE w IS NOT NULL GROUP BY 1, 3`)
	labels := map[string]map[string]int64{}
	sizes := map[string]map[string]int64{}
	if err := collect(rows, err, func(r pgx.Rows) error {
		var name, kind, key string
		var n int64
		if err := r.Scan(&name, &kind, &key, &n); err != nil {
			return err
		}
		into := labels
		if kind == "size" {
			into = sizes
		}
		if into[name] == nil {
			into[name] = map[string]int64{}
		}
		into[name][key] += n
		return nil
	}); err != nil {
		return err
	}
	for name, m := range byName {
		m.Labels, m.LabelsAll = top(labels[name], shownLabels)
		if sz := sizes[name]; sz != nil {
			for _, b := range sizeBuckets {
				m.Sizes = append(m.Sizes, Count{b, sz[b]})
			}
		}
	}
	for _, name := range order {
		o.Models = append(o.Models, *byName[name])
	}
	return nil
}

var sizeBuckets = []string{"<32", "32-63", "64-127", "128-255", "256+"}

// top is the n biggest counts, and the sum of all of them.
func top(m map[string]int64, n int) ([]Count, int64) {
	out := []Count{}
	var all int64
	for k, v := range m {
		out = append(out, Count{k, v})
		all += v
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].N != out[j].N {
			return out[i].N > out[j].N
		}
		return out[i].Key < out[j].Key
	})
	if len(out) > n {
		out = out[:n]
	}
	return out, all
}

func (s *Store) counts(ctx context.Context, q string) ([]Count, error) {
	out := []Count{}
	rows, err := s.DB.Query(ctx, q)
	err = collect(rows, err, func(r pgx.Rows) error {
		var c Count
		if err := r.Scan(&c.Key, &c.N); err != nil {
			return err
		}
		out = append(out, c)
		return nil
	})
	return out, err
}

// flagsOf is what needs a hand, worst first.
func flagsOf(o *Overview, now time.Time) []Flag {
	var fl []Flag
	if !o.Storage.Readable {
		fl = append(fl, Flag{Level: "critical", Kind: "disk_unreadable"})
	} else {
		headroom := int64(o.Storage.FreeBytes) - int64(o.Storage.FloorBytes)
		switch {
		case headroom < headroomCrit:
			fl = append(fl, Flag{Level: "critical", Kind: "headroom", Value: float64(headroom)})
		case headroom < headroomLow:
			fl = append(fl, Flag{Level: "warning", Kind: "headroom", Value: float64(headroom)})
		}
	}
	if n := o.Answers.Upload["503"]; n > 0 {
		fl = append(fl, Flag{Level: "critical", Kind: "refused_full", Value: float64(n)})
	}
	if n := o.Answers.Upload["429"]; n > 0 {
		fl = append(fl, Flag{Level: "warning", Kind: "refused_quota", Value: float64(n)})
	}
	if n := o.Answers.Upload["422"] + o.Answers.Upload["413"] + o.Answers.Upload["415"]; n > 0 {
		fl = append(fl, Flag{Level: "warning", Kind: "refused_malformed", Value: float64(n)})
	}
	if n := o.Answers.Enrol["403"]; n > 0 {
		fl = append(fl, Flag{Level: "info", Kind: "enrol_refused", Value: float64(n)})
	}
	for _, c := range o.Cameras {
		if c.Revoked {
			continue
		}
		if c.LastAt != nil && now.Sub(*c.LastAt) > stalledAfter {
			fl = append(fl, Flag{Level: "warning", Kind: "camera_stalled", Subject: c.ID, Value: now.Sub(*c.LastAt).Hours()})
		}
		if c.LastAt == nil && now.Sub(c.EnrolledAt) > stalledAfter {
			fl = append(fl, Flag{Level: "info", Kind: "camera_never_sent", Subject: c.ID})
		}
		q := max(float64(c.Samples24h)/float64(o.Limits.PerCamera), float64(c.Bytes24h)/float64(o.Limits.BytesPerCamera))
		if q >= nearQuota {
			fl = append(fl, Flag{Level: "warning", Kind: "camera_near_quota", Subject: c.ID, Value: q})
		}
	}
	for _, c := range o.Cameras {
		if c.Share7d >= dominantShare && len(o.Cameras) > 1 {
			fl = append(fl, Flag{Level: "warning", Kind: "camera_dominates", Subject: c.ID, Value: c.Share7d})
		}
	}
	for _, b := range o.Builds {
		if b.Defect != "" {
			fl = append(fl, Flag{Level: "info", Kind: "build_defect_" + b.Defect, Subject: b.Build, Value: float64(b.Samples)})
		}
	}
	for _, m := range o.Models {
		if m.Stages > 0 && float64(m.Empty)/float64(m.Stages) > 0.5 && m.Output != "text" {
			fl = append(fl, Flag{Level: "info", Kind: "model_mostly_empty", Subject: m.Name, Value: float64(m.Empty) / float64(m.Stages)})
		}
		// The scarce side, by name: a model with no night is not one with
		// no day.
		if total := m.Day + m.Night; total >= fewLightMin {
			if night := float64(m.Night) / float64(total); night < fewLight {
				fl = append(fl, Flag{Level: "info", Kind: "model_few_night", Subject: m.Name, Value: night})
			} else if day := float64(m.Day) / float64(total); day < fewLight {
				fl = append(fl, Flag{Level: "info", Kind: "model_few_day", Subject: m.Name, Value: day})
			}
		}
	}
	rank := map[string]int{"critical": 0, "warning": 1, "info": 2}
	sort.SliceStable(fl, func(i, j int) bool { return rank[fl[i].Level] < rank[fl[j].Level] })
	if fl == nil {
		fl = []Flag{}
	}
	return fl
}

func (s *Store) memberBytes() int64 {
	if s.MemberBytes != 0 {
		return s.MemberBytes
	}
	return DailyPerMember
}

func (s *Store) minFree() uint64 {
	if s.MinFree != 0 {
		return s.MinFree
	}
	return MinFree
}

// tally counts what the cameras' addresses answered, by route and status,
// since the process started.
type tally struct {
	mu sync.Mutex
	n  map[string]map[string]int64
}

func (t *tally) add(route string, status int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.n == nil {
		t.n = map[string]map[string]int64{}
	}
	if t.n[route] == nil {
		t.n[route] = map[string]int64{}
	}
	t.n[route][strconv.Itoa(status)]++
}

func (t *tally) read() OverviewAnswers {
	t.mu.Lock()
	defer t.mu.Unlock()
	a := OverviewAnswers{Since: processStart, Enrol: map[string]int64{}, Upload: map[string]int64{}}
	for k, v := range t.n["enrol"] {
		a.Enrol[k] = v
	}
	for k, v := range t.n["upload"] {
		a.Upload[k] = v
	}
	return a
}

// counted records the status a handler answered in the store's tally.
type counted struct {
	http.ResponseWriter
	status int
}

func (c *counted) WriteHeader(code int) {
	if c.status == 0 {
		c.status = code
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *counted) Write(b []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	return c.ResponseWriter.Write(b)
}

func (s *Store) counting(route string, h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cw := &counted{ResponseWriter: w}
		h(cw, r)
		if cw.status == 0 {
			cw.status = http.StatusOK
		}
		s.tally.add(route, cw.status)
	})
}
