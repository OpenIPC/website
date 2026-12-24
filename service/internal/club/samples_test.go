package club

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/OpenIPC/website/service/internal/samples"
)

// withSamples gives the env's club the samples, and mounts the cameras'
// addresses beside the club's, as main does.
func (e *env) withSamples(t *testing.T) *samples.Store {
	t.Helper()
	st := &samples.Store{DB: e.pool, Root: t.TempDir()}
	e.api.Samples = st
	e.mux = http.NewServeMux()
	for k, h := range e.api.Handlers() {
		e.mux.Handle(k, h)
	}
	for k, h := range (&samples.API{Store: st, Log: quiet()}).Handlers() {
		e.mux.Handle(k, h)
	}
	return st
}

func (b *browser) enrol(t *testing.T, code string) (int, map[string]any) {
	t.Helper()
	form := url.Values{"code": {code}, "mac": {"00:11:22:33:44:55"}, "name": {"gate"}}
	rec := b.do(t, "POST", "/api/v1/samples/enrol", strings.NewReader(form.Encode()), "application/x-www-form-urlencoded")
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

var jpeg = append([]byte{0xFF, 0xD8, 0xFF, 0xE0}, bytes.Repeat([]byte{1}, 100)...)

const sum64 = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

// A sample from two made-up models nobody told the site about: a detector
// of fire (boxes) and, on its box, a classifier of cats and dogs. Nothing
// in the site knows either: it handles their output types.
func sampleDoc() string {
	return `{"schema": 1, "time": "2026-11-30T22:14:05+03:00",
	 "device": {"soc": "ssc378de"}, "scene": {"ir": true},
	 "frame": {"w": 3840, "h": 2160, "file": "frame.jpg"},
	 "stages": [
	  {"id": "s0", "model": {"name": "fire-det", "rev": 3, "files": {"fire.img": "` + sum64 + `"}},
	   "output": "boxes", "labels": ["fire"],
	   "result": [{"box": [10, 20, 30, 40], "label": "fire", "score": 0.41}],
	   "logic": {"name": "detect", "rev": 5, "decision": "below_threshold"}},
	  {"id": "s1", "parent": {"stage": "s0", "item": 0},
	   "model": {"name": "catdog", "rev": 1, "files": {"catdog.img": "` + sum64 + `"}},
	   "output": "classes", "labels": ["cat", "dog"], "input": {"file": "regions/1.jpg"},
	   "result": [{"label": "cat", "score": 0.52}]}
	 ],
	 "trigger": {"stage": "s0", "why": "uncertain"}}`
}

func (e *env) upload(t *testing.T, token, doc string, parts map[string][]byte) (int, map[string]any) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	w, _ := mw.CreateFormFile("sample", "sample.json")
	_, _ = w.Write([]byte(doc))
	for name, data := range parts {
		field := "region"
		if name == "frame.jpg" {
			field = "frame"
		}
		w, _ := mw.CreateFormFile(field, name)
		_, _ = w.Write(data)
	}
	_ = mw.Close()
	b := e.browser("198.51.100.9")
	req := strings.NewReader(body.String())
	rec := b.doWith(t, "POST", "/api/v1/samples", req, mw.FormDataContentType(), "Bearer "+token)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestSamplesFromAnEnrolledCameraGoOnlyToTheTrainingAndTheOwnerDeletesThem(t *testing.T) {
	e := newEnv(t)
	st := e.withSamples(t)
	st.ShowFrom = time.Now().Add(time.Hour) // everything sent here is from before
	owner := e.signedIn(t, 101, "owner", "203.0.113.1")

	code, out := owner.json(t, "POST", "/api/v1/club/samples/code", nil)
	if code != http.StatusOK || !strings.HasPrefix(out["code"].(string), "data-") {
		t.Fatalf("code: %d %v", code, out)
	}
	camera := e.browser("198.51.100.9")
	if c, _ := camera.enrol(t, "data-zzzz-zzzz"); c != http.StatusForbidden {
		t.Fatalf("an unknown code enrols: %d", c)
	}
	c, enrolled := camera.enrol(t, out["code"].(string))
	if c != http.StatusOK || len(enrolled["token"].(string)) != 64 {
		t.Fatalf("enrol: %d %v", c, enrolled)
	}
	if c, _ := camera.enrol(t, out["code"].(string)); c != http.StatusForbidden {
		t.Fatalf("a code enrols twice: %d", c)
	}
	token := enrolled["token"].(string)
	parts := map[string][]byte{"frame.jpg": jpeg, "regions/1.jpg": jpeg}

	if c, _ := e.upload(t, strings.Repeat("0", 64), sampleDoc(), parts); c != http.StatusUnauthorized {
		t.Fatalf("an unknown token sends: %d", c)
	}
	if c, out := e.upload(t, token, sampleDoc(), map[string][]byte{"frame.jpg": jpeg}); c != http.StatusUnprocessableEntity {
		t.Fatalf("a named region not sent is taken: %d %v", c, out)
	}
	if c, _ := e.upload(t, token, sampleDoc(), map[string][]byte{"frame.jpg": []byte("not a jpeg at all"), "regions/1.jpg": jpeg}); c != http.StatusUnsupportedMediaType {
		t.Fatalf("a frame that is no JPEG is taken: %d", c)
	}
	bad := strings.Replace(sampleDoc(), `"output": "classes"`, `"output": "smell"`, 1)
	if c, _ := e.upload(t, token, bad, parts); c != http.StatusUnprocessableEntity {
		t.Fatalf("an unknown output type is taken: %d", c)
	}
	c, sent := e.upload(t, token, sampleDoc(), parts)
	if c != http.StatusCreated {
		t.Fatalf("upload: %d %v", c, sent)
	}
	id := sent["id"].(string)
	if _, err := os.Stat(filepath.Join(st.Root, id, "regions", "1.jpg")); err != nil {
		t.Fatalf("the region is not stored: %v", err)
	}

	// The owner sees counts, never the samples; a sample sent before
	// samples were shown to maintainers (samples.ShowFrom) is served to
	// nobody, maintainers too, until its owner says so (the gallery test).
	_, mine := owner.json(t, "GET", "/api/v1/club/samples/mine", nil)
	cams := mine["cameras"].([]any)
	if len(cams) != 1 || cams[0].(map[string]any)["samples"].(float64) != 1 {
		t.Fatalf("mine: %v", mine)
	}
	maint := e.githubIn(t, "maint", "203.0.113.7")
	for _, path := range []string{"/api/v1/club/samples", "/api/v1/club/samples/" + id,
		"/api/v1/club/samples/" + id + "/files/frame.jpg"} {
		for _, b := range []*browser{owner, maint, e.browser("192.0.2.5")} {
			if c := b.do(t, "GET", path, nil, "").Code; c == http.StatusOK {
				t.Fatalf("%s is served: %d", path, c)
			}
		}
	}
	var exported []string
	if err := st.Export(context.Background(), "catdog", time.Time{}, func(x samples.Exported) error {
		exported = append(exported, x.ID)
		return nil
	}); err != nil || len(exported) != 1 || exported[0] != id {
		t.Fatalf("export for the training, by model: %v %v", exported, err)
	}

	// An upload received while the owner deletes everything is not kept
	// after the delete: one that began before it is refused.
	d, err := samples.Parse([]byte(sampleDoc()), map[string]bool{"frame.jpg": true, "regions/1.jpg": true})
	if err != nil {
		t.Fatal(err)
	}
	camID0 := enrolled["camera"].(string)
	var member string
	if err := e.pool.QueryRow(context.Background(), `SELECT member_id FROM sample_cameras WHERE id = $1`, camID0).Scan(&member); err != nil {
		t.Fatal(err)
	}
	before := time.Now().Add(-time.Second)
	if _, err := st.Takedown(context.Background(), "", camID0, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Insert(context.Background(), camID0, member, d, []samples.Part{{Name: "frame.jpg", Data: jpeg},
		{Name: "regions/1.jpg", Data: jpeg}}, before); !errors.Is(err, samples.ErrNoCamera) {
		t.Fatalf("an upload begun before the delete is kept: %v", err)
	}
	if entries, _ := os.ReadDir(st.Root); len(entries) > 1 {
		t.Fatalf("its pictures stay: %v", entries)
	}
	if c, out := e.upload(t, token, sampleDoc(), parts); c != http.StatusCreated {
		t.Fatalf("an upload after the delete: %d %v", c, out)
	}

	// Two accounts of one person merged: the samples go with the cameras,
	// nothing deleted.
	other := e.signedIn(t, 202, "other", "203.0.113.2")
	_, me2 := other.json(t, "GET", "/api/v1/club/me", nil)
	into := me2["member"].(map[string]any)["id"].(string)
	if err := pgx.BeginFunc(context.Background(), e.pool, func(tx pgx.Tx) error {
		_, _, err := samples.MoveMember(context.Background(), tx, member, into)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_, mine2 := other.json(t, "GET", "/api/v1/club/samples/mine", nil)
	if cams := mine2["cameras"].([]any); len(cams) != 1 || cams[0].(map[string]any)["samples"].(float64) != 1 {
		t.Fatalf("merged: %v", mine2)
	}
	if err := pgx.BeginFunc(context.Background(), e.pool, func(tx pgx.Tx) error {
		_, _, err := samples.MoveMember(context.Background(), tx, into, member)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	// Revoked, the camera's token sends nothing; deleting removes it all.
	camID := enrolled["camera"].(string)
	if c, _ := owner.json(t, "POST", "/api/v1/club/samples/cameras/"+camID+"/revoke", nil); c != http.StatusOK {
		t.Fatalf("revoke: %d", c)
	}
	if c, _ := e.upload(t, token, sampleDoc(), parts); c != http.StatusUnauthorized {
		t.Fatalf("a revoked camera sends: %d", c)
	}
	if c, out := owner.json(t, "POST", "/api/v1/club/samples/delete", nil); c != http.StatusOK || out["deleted"].(float64) != 1 {
		t.Fatalf("delete mine: %d %v", c, out)
	}
	if _, err := os.Stat(filepath.Join(st.Root, id)); !os.IsNotExist(err) {
		t.Fatalf("the pictures outlive the delete: %v", err)
	}
	exported = nil
	st.Export(context.Background(), "", time.Time{}, func(x samples.Exported) error {
		exported = append(exported, x.ID)
		return nil
	})
	if len(exported) != 0 {
		t.Fatalf("a deleted sample is still exported: %v", exported)
	}
}

// doWith is do with an Authorization header, as a camera sends.
func (b *browser) doWith(t *testing.T, method, path string, body *strings.Reader, ct, authz string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, site+path, body)
	req.Header.Set("Content-Type", ct)
	req.Header.Set("Authorization", authz)
	req.RemoteAddr = b.ip + ":4000"
	rec := httptest.NewRecorder()
	b.e.mux.ServeHTTP(rec, req)
	return rec
}

// A member's cameras share one day's allowance, so revoking a camera and
// enrolling another does not start a new one; and with the disk short of
// its floor nobody's sample is taken, and nothing of it is left behind.
func TestAMembersCamerasShareADayAndAFullDiskTakesNothing(t *testing.T) {
	e := newEnv(t)
	st := e.withSamples(t)
	owner := e.signedIn(t, 101, "owner", "203.0.113.1")
	parts := map[string][]byte{"frame.jpg": jpeg, "regions/1.jpg": jpeg}
	enrol := func() (string, string) {
		_, out := owner.json(t, "POST", "/api/v1/club/samples/code", nil)
		c, enrolled := e.browser("198.51.100.9").enrol(t, out["code"].(string))
		if c != http.StatusOK {
			t.Fatalf("enrol: %d %v", c, enrolled)
		}
		return enrolled["token"].(string), enrolled["camera"].(string)
	}

	first, firstID := enrol()
	if c, out := e.upload(t, first, sampleDoc(), parts); c != http.StatusCreated {
		t.Fatalf("upload: %d %v", c, out)
	}
	var size int64
	if err := e.pool.QueryRow(context.Background(), `SELECT bytes FROM samples WHERE camera_id = $1`, firstID).Scan(&size); err != nil {
		t.Fatal(err)
	}
	st.MemberBytes = 2*size - 1
	if c, _ := owner.json(t, "POST", "/api/v1/club/samples/cameras/"+firstID+"/revoke", nil); c != http.StatusOK {
		t.Fatalf("revoke: %d", c)
	}
	second, _ := enrol()
	if c, out := e.upload(t, second, sampleDoc(), parts); c != http.StatusTooManyRequests {
		t.Fatalf("a new camera in place of a revoked one starts a new day: %d %v", c, out)
	}
	st.MemberBytes = 2 * size
	if c, out := e.upload(t, second, sampleDoc(), parts); c != http.StatusCreated {
		t.Fatalf("within the member's day: %d %v", c, out)
	}

	st.MemberBytes = 0
	st.MinFree = 1 << 62
	before, _ := os.ReadDir(st.Root)
	if c, out := e.upload(t, second, sampleDoc(), parts); c != http.StatusServiceUnavailable {
		t.Fatalf("a full disk takes a sample: %d %v", c, out)
	}
	if after, _ := os.ReadDir(st.Root); len(after) != len(before) {
		t.Fatalf("a refused sample leaves files: %v", after)
	}
}

// Migration 063 cuts the broken aim stage (samples.BrokenAim) from samples
// kept before the Club cut it on arrival: from the document, the parent
// link to it, and its sample_stages row, so the detector's export no longer
// picks the sample up. A second run changes nothing.
func TestMigration063CutsTheBrokenAimFromKeptSamples(t *testing.T) {
	e := newEnv(t)
	e.withSamples(t)
	owner := e.signedIn(t, 101, "owner", "203.0.113.1")
	_, code := owner.json(t, "POST", "/api/v1/club/samples/code", nil)
	_, enrolled := e.browser("198.51.100.9").enrol(t, code["code"].(string))
	token := enrolled["token"].(string)
	parts := map[string][]byte{"frame.jpg": jpeg, "regions/1.jpg": jpeg}
	c, sent := e.upload(t, token, sampleDoc(), parts)
	if c != http.StatusCreated {
		t.Fatalf("upload: %d %v", c, sent)
	}
	id := sent["id"].(string)
	ctx := context.Background()
	// The sample as a camera before the fix sent it, kept before the cut:
	// fire-det's stage stands in for the aimed vehicle.
	if _, err := e.pool.Exec(ctx, `UPDATE samples SET doc = jsonb_set(doc, '{stages,0,logic}',
		'{"name": "lpr-aim", "rev": 12, "decision": "vehicle"}') WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE sample_stages SET logic_name = 'lpr-aim' WHERE sample_id = $1 AND stage = 's0'`, id); err != nil {
		t.Fatal(err)
	}
	// Kept by an older release, the export already reads it without the
	// stage: not selected by it, and cut from the document it hands out.
	if exported := exportOf(t, e, "fire-det"); len(exported) != 0 {
		t.Fatalf("selected by the broken aim: %v", exported)
	}
	out := t.TempDir()
	if n, err := e.api.Samples.ExportTo(ctx, out, "catdog", time.Time{}); err != nil || n != 1 {
		t.Fatalf("export: %d %v", n, err)
	}
	for _, f := range []string{filepath.Join(out, id, "sample.json"), filepath.Join(out, "samples.jsonl")} {
		b, err := os.ReadFile(f)
		if err != nil || strings.Contains(string(b), "lpr-aim") || !strings.Contains(string(b), "catdog") {
			t.Fatalf("%s: %v %s", f, err, b)
		}
	}
	// Stage IDs a pattern would confuse: the aim is s_0, and sA0 is another
	// stage whose child must keep its link.
	for _, q := range []string{
		`UPDATE samples SET doc = jsonb_set(jsonb_set(jsonb_set(doc, '{stages,0,id}', '"s_0"'),
			'{stages,1,parent,stage}', '"s_0"'), '{trigger,stage}', '"s_0"'), why_stage = 's_0' WHERE id = $1`,
		`UPDATE sample_stages SET stage = 's_0' WHERE sample_id = $1 AND stage = 's0'`,
		`UPDATE sample_stages SET parent = 's_0:0' WHERE sample_id = $1 AND stage = 's1'`,
		`INSERT INTO sample_stages (sample_id, stage, parent, model_key, output, logic_name)
			SELECT sample_id, 'sA0', '', model_key, output, 'other' FROM sample_stages WHERE sample_id = $1 AND stage = 's1'`,
		`INSERT INTO sample_stages (sample_id, stage, parent, model_key, output, logic_name)
			SELECT sample_id, 'sB', 'sA0:0', model_key, output, 'other' FROM sample_stages WHERE sample_id = $1 AND stage = 's1'`,
	} {
		if _, err := e.pool.Exec(ctx, q, id); err != nil {
			t.Fatal(err)
		}
	}
	sql, err := os.ReadFile("../db/migrations/063_samples_cut_broken_aim.sql")
	if err != nil {
		t.Fatal(err)
	}
	for run := 0; run < 2; run++ {
		if _, err := e.pool.Exec(ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
		var doc, parent, other, why string
		var stages int
		if err := e.pool.QueryRow(ctx, `SELECT doc::text, why_stage, (SELECT count(*) FROM sample_stages WHERE sample_id = $1),
			(SELECT parent FROM sample_stages WHERE sample_id = $1 AND stage = 's1'),
			(SELECT parent FROM sample_stages WHERE sample_id = $1 AND stage = 'sB') FROM samples WHERE id = $1`, id).
			Scan(&doc, &why, &stages, &parent, &other); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(doc, "lpr-aim") || strings.Contains(doc, `"parent"`) || strings.Contains(doc, "s_0") ||
			!strings.Contains(doc, `"catdog"`) || !strings.Contains(doc, `"why": "uncertain"`) ||
			stages != 3 || parent != "" || other != "sA0:0" || why != "" {
			t.Fatalf("run %d: %d stages, parent %q, other %q, why_stage %q, doc %s", run, stages, parent, other, why, doc)
		}
	}
	if exported := exportOf(t, e, "fire-det"); len(exported) != 0 {
		t.Fatalf("still exported for the detector: %v", exported)
	}
	if exported := exportOf(t, e, "catdog"); len(exported) != 1 {
		t.Fatalf("the rest of the sample is gone: %v", exported)
	}
}

// A camera before the fix still sends the broken aim: it is cut on arrival,
// and the rest of the sample kept.
func TestTheBrokenAimIsCutAsASampleArrives(t *testing.T) {
	e := newEnv(t)
	e.withSamples(t)
	owner := e.signedIn(t, 101, "owner", "203.0.113.1")
	_, code := owner.json(t, "POST", "/api/v1/club/samples/code", nil)
	_, enrolled := e.browser("198.51.100.9").enrol(t, code["code"].(string))
	doc := strings.Replace(sampleDoc(), `"logic": {"name": "detect"`, `"logic": {"name": "lpr-aim"`, 1)
	if doc == sampleDoc() {
		t.Fatal("the test sample has no detect logic to turn into the broken aim")
	}
	c, sent := e.upload(t, enrolled["token"].(string), doc, map[string][]byte{"frame.jpg": jpeg, "regions/1.jpg": jpeg})
	if c != http.StatusCreated {
		t.Fatalf("upload: %d %v", c, sent)
	}
	var stored string
	var stages int
	if err := e.pool.QueryRow(context.Background(), `SELECT doc::text, (SELECT count(*) FROM sample_stages WHERE sample_id = $1)
		FROM samples WHERE id = $1`, sent["id"]).Scan(&stored, &stages); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(stored, "lpr-aim") || strings.Contains(stored, "fire-det") || stages != 1 {
		t.Fatalf("%d stages: %s", stages, stored)
	}
	if exported := exportOf(t, e, "fire-det"); len(exported) != 0 {
		t.Fatalf("exported for the detector: %v", exported)
	}
}

func exportOf(t *testing.T, e *env, model string) []string {
	t.Helper()
	st := e.api.Samples
	var ids []string
	if err := st.Export(context.Background(), model, time.Time{}, func(x samples.Exported) error {
		ids = append(ids, x.ID)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return ids
}

// The maintainers' overview: counts and distributions of what the cameras
// sent, what the cameras' addresses answered, and what needs a hand -- for a
// maintainer only, and never a sample: no result, no time a camera saw
// something, no owner.
func TestTheOverviewIsCountsForMaintainersOnly(t *testing.T) {
	e := newEnv(t)
	e.withSamples(t)
	owner := e.signedIn(t, 101, "owner", "203.0.113.1")
	_, code := owner.json(t, "POST", "/api/v1/club/samples/code", nil)
	_, enrolled := e.browser("198.51.100.9").enrol(t, code["code"].(string))
	token := enrolled["token"].(string)
	parts := map[string][]byte{"frame.jpg": jpeg, "regions/1.jpg": jpeg}
	doc := strings.Replace(sampleDoc(), `"device": {"soc": "ssc378de"}`,
		`"device": {"soc": "ssc378de", "sensor": "sc850sl", "majestic": "master+8a1e9bf 2026-12-08 17:43"}`, 1)
	for i := 0; i < 2; i++ {
		if c, out := e.upload(t, token, doc, parts); c != http.StatusCreated {
			t.Fatalf("upload: %d %v", c, out)
		}
	}
	// The same model name with other files and another output type: one
	// model, shown with the output it ran with most.
	other := strings.NewReplacer(`"fire.img": "`+sum64+`"`, `"fire.img": "`+strings.Repeat("c", 64)+`"`,
		`"output": "boxes", "labels": ["fire"],
	   "result": [{"box": [10, 20, 30, 40], "label": "fire", "score": 0.41}]`,
		`"output": "classes", "labels": ["fire"],
	   "result": [{"label": "fire", "score": 0.41}]`).Replace(doc)
	if other == doc {
		t.Fatal("the test sample did not change into a classifier")
	}
	if c, out := e.upload(t, token, other, parts); c != http.StatusCreated {
		t.Fatalf("upload as a classifier: %d %v", c, out)
	}
	bad := strings.Replace(sampleDoc(), `"output": "classes"`, `"output": "smell"`, 1)
	if c, _ := e.upload(t, token, bad, parts); c != http.StatusUnprocessableEntity {
		t.Fatalf("a malformed sample: %d", c)
	}

	if c, _ := owner.json(t, "GET", "/api/v1/club/samples/overview", nil); c != http.StatusForbidden {
		t.Fatalf("a member who is no maintainer reads the overview: %d", c)
	}
	if c := e.browser("192.0.2.5").do(t, "GET", "/api/v1/club/samples/overview", nil, "").Code; c != http.StatusUnauthorized && c != http.StatusForbidden {
		t.Fatalf("a stranger reads the overview: %d", c)
	}
	maint := e.githubIn(t, "maint", "203.0.113.7")
	rec := maint.do(t, "GET", "/api/v1/club/samples/overview", nil, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("overview: %d %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	for _, leak := range []string{`"result"`, "22:14:05", "owner", `"doc"`, `"token"`} {
		if strings.Contains(body, leak) {
			t.Errorf("the overview carries %s: %s", leak, body)
		}
	}
	var o samples.Overview
	if err := json.Unmarshal(rec.Body.Bytes(), &o); err != nil {
		t.Fatal(err)
	}
	if o.Totals.Samples != 3 || o.Totals.Cameras != 1 || o.Totals.Sending24h != 1 || o.Totals.CodesUsed30d != 1 {
		t.Errorf("totals: %+v", o.Totals)
	}
	if len(o.Cameras) != 1 || o.Cameras[0].Samples != 3 || o.Cameras[0].SoC != "ssc378de" || o.Cameras[0].Sensor != "sc850sl" ||
		o.Cameras[0].Share7d != 1 {
		t.Errorf("cameras: %+v", o.Cameras)
	}
	if len(o.Builds) != 1 || o.Builds[0].Defect != "no_input_box" {
		t.Errorf("builds: %+v", o.Builds)
	}
	models := map[string]samples.OverviewModel{}
	for _, m := range o.Models {
		models[m.Name] = m
	}
	if len(o.Models) != 2 {
		t.Errorf("a model is listed more than once: %+v", o.Models)
	}
	fire, pets := models["fire-det"], models["catdog"]
	if fire.Samples != 3 || fire.Output != "boxes" || len(fire.Labels) != 1 || fire.Labels[0] != (samples.Count{Key: "fire", N: 3}) ||
		fire.LabelsAll != 3 || fire.Scores[4] != 3 || len(fire.Decisions) != 1 || fire.Decisions[0].Key != "detect:below_threshold" ||
		fire.DecisionsAll != 3 || fire.Night != 3 || len(fire.Revs) != 1 {
		t.Errorf("fire-det: %+v", fire)
	}
	if len(fire.Sizes) != 5 || fire.Sizes[0] != (samples.Count{Key: "<32", N: 2}) {
		t.Errorf("fire-det sizes: %+v", fire.Sizes)
	}
	if pets.Samples != 3 || len(pets.Labels) != 1 || pets.Labels[0].Key != "cat" {
		t.Errorf("catdog: %+v", pets)
	}
	if len(o.Daily) != 1 || o.Daily[0].Samples != 3 || o.Daily[0].Models["fire-det"] != 3 {
		t.Errorf("daily: %+v", o.Daily)
	}
	if o.Answers.Upload["201"] != 3 || o.Answers.Since.IsZero() || o.Answers.Upload["422"] != 1 || o.Answers.Enrol["200"] != 1 {
		t.Errorf("answers: %+v", o.Answers)
	}
	kinds := map[string]bool{}
	for _, f := range o.Flags {
		kinds[f.Kind] = true
	}
	if !kinds["refused_malformed"] || !kinds["build_defect_no_input_box"] {
		t.Errorf("flags: %+v", o.Flags)
	}
}

// The gallery: a maintainer sees, newest first and filtered, the samples
// received since samples were shown to maintainers, and those of a camera
// whose owner said so -- each with what was found drawn on its frame, and
// its pictures. Nobody else sees any of it.
func TestTheGalleryShowsWhatMaintainersMaySee(t *testing.T) {
	e := newEnv(t)
	st := e.withSamples(t)
	st.ShowFrom = time.Now().Add(time.Hour) // everything sent here is from before
	owner := e.signedIn(t, 101, "owner", "203.0.113.1")
	_, code := owner.json(t, "POST", "/api/v1/club/samples/code", nil)
	_, enrolled := e.browser("198.51.100.9").enrol(t, code["code"].(string))
	token, camera := enrolled["token"].(string), enrolled["camera"].(string)
	parts := map[string][]byte{"frame.jpg": jpeg, "regions/1.jpg": jpeg}
	var ids []string
	for i := 0; i < 3; i++ {
		doc := sampleDoc()
		if i == 2 { // the newest: its box dropped by the logic after the model
			doc = strings.Replace(doc, `"score": 0.41}`, `"score": 0.41, "kept": false}`, 1)
		}
		c, out := e.upload(t, token, doc, parts)
		if c != http.StatusCreated {
			t.Fatalf("upload: %d %v", c, out)
		}
		ids = append(ids, out["id"].(string))
	}
	maint := e.githubIn(t, "maint", "203.0.113.7")
	gallery := func(b *browser, q string) (int, samples.GalleryPage) {
		t.Helper()
		rec := b.do(t, "GET", "/api/v1/club/samples/gallery"+q, nil, "")
		var p samples.GalleryPage
		_ = json.Unmarshal(rec.Body.Bytes(), &p)
		return rec.Code, p
	}

	// Sent before, and the owner has said nothing: counted, not shown.
	if c, p := gallery(maint, ""); c != http.StatusOK || len(p.Items) != 0 || p.Hidden != 3 || p.Shown != 0 {
		t.Fatalf("before the owner's say: %d %+v", c, p)
	}
	if c := maint.do(t, "GET", "/api/v1/club/samples/"+ids[0], nil, "").Code; c != http.StatusForbidden {
		t.Fatalf("a sample not shown is served: %d", c)
	}

	// The owner says yes: all of it, earlier samples too.
	if c, out := owner.json(t, "POST", "/api/v1/club/samples/cameras/"+camera+"/shown", map[string]any{"all": true}); c != http.StatusOK {
		t.Fatalf("shown: %d %v", c, out)
	}
	_, mine := owner.json(t, "GET", "/api/v1/club/samples/mine", nil)
	if mine["cameras"].([]any)[0].(map[string]any)["shown_all"] != true {
		t.Fatalf("mine: %v", mine)
	}
	c, p := gallery(maint, "")
	if c != http.StatusOK || len(p.Items) != 3 || p.Shown != 3 || p.Hidden != 0 || p.Items[0].ID != ids[2] {
		t.Fatalf("gallery: %d %+v", c, p)
	}
	it := p.Items[0]
	if !it.Frame || it.FrameW != 3840 || len(it.Boxes) != 1 || it.Boxes[0].Label != "fire" || len(it.Boxes[0].Box) != 4 ||
		it.Regions != 1 || len(it.Models) != 2 || it.Camera != camera || it.Why != "uncertain" {
		t.Fatalf("card: %+v", it)
	}
	// Filters, and pages.
	for q, want := range map[string]int{"?model=catdog": 3, "?model=nope": 0, "?label=cat": 3, "?label=dog": 0,
		"?why=uncertain": 3, "?why=random": 0, "?light=night": 3, "?camera=" + camera: 3, "?camera=k-zzzzzzzz": 0} {
		if c, p := gallery(maint, q); c != http.StatusOK || len(p.Items) != want {
			t.Errorf("%s: %d, %d items", q, c, len(p.Items))
		}
	}
	// Any of several values; decisions; dropped results; a score range.
	for q, want := range map[string]int{"?label=cat&label=dog": 3, "?label=dog&label=bird": 0,
		"?decision=detect:below_threshold": 3, "?decision=lpr-vote:a_vote": 0, "?dropped=1": 1,
		"?model=fire-det&score_min=0.4&score_max=0.5": 3, "?model=fire-det&score_min=0.5": 0, "?score_min=0.5&score_max=0.6": 3} {
		if c, p := gallery(maint, q); c != http.StatusOK || len(p.Items) != want {
			t.Errorf("%s: %d, %d items", q, c, len(p.Items))
		}
	}
	if c, _ := gallery(maint, "?score_min=2"); c != http.StatusBadRequest {
		t.Errorf("a score of 2: %d", c)
	}
	// Three samples sent within a minute by one camera: one, the newest.
	for _, unit := range []string{"1", "minute", "hour", "day"} {
		if c, p := gallery(maint, "?collapse="+unit); c != http.StatusOK || len(p.Items) != 1 || p.Items[0].ID != ids[2] || p.Collapsed != 2 || p.Shown != 3 {
			t.Errorf("collapse=%s: %d %+v", unit, c, p)
		}
	}
	// Past the window's newest the window is done: an older one of it
	// does not come back on the next page.
	after := p.Items[0].ReceivedAt.UTC().Format(time.RFC3339Nano) + "_" + ids[2]
	if c, p := gallery(maint, "?collapse=minute&before="+url.QueryEscape(after)); c != http.StatusOK || len(p.Items) != 0 {
		t.Errorf("the next page, folded: %d %+v", c, p)
	}
	if c, p := gallery(maint, "?before="+url.QueryEscape(after)); c != http.StatusOK || len(p.Items) != 2 {
		t.Errorf("the next page: %d %+v", c, p)
	}
	if c, _ := gallery(maint, "?before=junk"); c != http.StatusBadRequest {
		t.Errorf("a cursor it did not give: %d", c)
	}
	if c, _ := gallery(maint, "?collapse=week"); c != http.StatusBadRequest {
		t.Errorf("collapse=week: %d", c)
	}
	// What each value would leave, under the other filters.
	rec := maint.do(t, "GET", "/api/v1/club/samples/facets?label=cat", nil, "")
	var fc samples.GalleryFacets
	if err := json.Unmarshal(rec.Body.Bytes(), &fc); rec.Code != http.StatusOK || err != nil {
		t.Fatalf("facets: %d %s", rec.Code, rec.Body.String())
	}
	if fmt.Sprint(fc["label"]) != "[{cat 3} {fire 3}]" || fmt.Sprint(fc["model"]) != "[{catdog 3} {fire-det 3}]" ||
		fmt.Sprint(fc["decision"]) != "[{detect:below_threshold 3}]" || fmt.Sprint(fc["light"]) != "[{night 3}]" {
		t.Errorf("facets: %v", fc)
	}
	if c := owner.do(t, "GET", "/api/v1/club/samples/facets", nil, "").Code; c == http.StatusOK {
		t.Errorf("facets for a non-maintainer")
	}
	if it := p.Items[0]; it.TriggerModel != "fire-det" || it.Decision != "detect:below_threshold" || it.TopScore == nil || *it.TopScore != 0.41 {
		t.Errorf("the card's trigger: %+v", it)
	}
	page, err := st.Gallery(context.Background(), samples.GalleryFilter{}, 2)
	if err != nil || len(page.Items) != 2 || page.Next == "" {
		t.Fatalf("page 1: %+v %v", page, err)
	}
	page2, err := st.Gallery(context.Background(), samples.GalleryFilter{Before: page.Next}, 2)
	if _, err := st.Gallery(context.Background(), samples.GalleryFilter{Collapse: "week"}, 2); err == nil {
		t.Error("a window it does not know is taken")
	}
	if err != nil || len(page2.Items) != 1 || page2.Items[0].ID != ids[0] || page2.Next != "" {
		t.Fatalf("page 2: %+v %v", page2, err)
	}
	if c, _ := gallery(maint, "?before=junk"); c != http.StatusBadRequest {
		t.Errorf("a cursor it never gave: %d", c)
	}

	// One sample whole, and its pictures.
	rec = maint.do(t, "GET", "/api/v1/club/samples/"+ids[0], nil, "")
	var one samples.GallerySample
	if err := json.Unmarshal(rec.Body.Bytes(), &one); rec.Code != http.StatusOK || err != nil || len(one.Doc) == 0 ||
		strings.Join(one.Files, ",") != "frame.jpg,regions/1.jpg" {
		t.Fatalf("sample: %d %s", rec.Code, rec.Body.String())
	}
	for _, f := range []string{"frame.jpg", "regions/1.jpg"} {
		rec := maint.do(t, "GET", "/api/v1/club/samples/"+ids[0]+"/files/"+f, nil, "")
		if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), jpeg) || rec.Header().Get("Content-Type") != "image/jpeg" {
			t.Fatalf("%s: %d %q", f, rec.Code, rec.Header().Get("Content-Type"))
		}
	}
	for _, f := range []string{"sample.json", "../" + ids[1] + "/frame.jpg", "regions/9.jpg"} {
		if c := maint.do(t, "GET", "/api/v1/club/samples/"+ids[0]+"/files/"+f, nil, "").Code; c == http.StatusOK {
			t.Errorf("%s is served", f)
		}
	}
	// Nobody but a maintainer.
	for _, b := range []*browser{owner, e.browser("192.0.2.5")} {
		for _, path := range []string{"/api/v1/club/samples/gallery", "/api/v1/club/samples/" + ids[0],
			"/api/v1/club/samples/" + ids[0] + "/files/frame.jpg"} {
			if c := b.do(t, "GET", path, nil, "").Code; c == http.StatusOK {
				t.Errorf("%s is served to a non-maintainer", path)
			}
		}
	}
	// Another member cannot speak for the camera; the owner can take it back.
	other := e.signedIn(t, 202, "other", "203.0.113.2")
	if c, _ := other.json(t, "POST", "/api/v1/club/samples/cameras/"+camera+"/shown", map[string]any{"all": false}); c != http.StatusNotFound {
		t.Errorf("another member's say: %d", c)
	}
	owner.json(t, "POST", "/api/v1/club/samples/cameras/"+camera+"/shown", map[string]any{"all": false})
	if _, p := gallery(maint, ""); len(p.Items) != 0 {
		t.Errorf("taken back, still shown: %+v", p)
	}
	// Received since: shown whatever the owner said.
	st.ShowFrom = time.Now().Add(-time.Hour)
	if _, p := gallery(maint, ""); len(p.Items) != 3 {
		t.Errorf("received since, not shown: %+v", p)
	}
}
