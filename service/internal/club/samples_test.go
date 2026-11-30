package club

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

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
	 "trigger": {"stage": "s0", "why": "uncertain"},
	 "labels": [{"stage": "s1", "item": 0, "value": {"label": "dog"}}]}`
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

func TestSamplesFromAnEnrolledCameraReachOnlyMaintainersAndTheOwnerDeletesThem(t *testing.T) {
	e := newEnv(t)
	st := e.withSamples(t)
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

	// The owner sees counts, never the list; nobody but a maintainer reads one.
	_, mine := owner.json(t, "GET", "/api/v1/club/samples/mine", nil)
	cams := mine["cameras"].([]any)
	if len(cams) != 1 || cams[0].(map[string]any)["samples"].(float64) != 1 {
		t.Fatalf("mine: %v", mine)
	}
	for _, path := range []string{"/api/v1/club/samples", "/api/v1/club/samples/" + id, "/api/v1/club/samples/" + id + "/files/frame.jpg"} {
		if c := owner.do(t, "GET", path, nil, "").Code; c != http.StatusForbidden {
			t.Fatalf("a member reads %s: %d", path, c)
		}
		if c := e.browser("192.0.2.5").do(t, "GET", path, nil, "").Code; c != http.StatusUnauthorized {
			t.Fatalf("anybody reads %s: %d", path, c)
		}
	}

	maint := e.githubIn(t, "maint", "203.0.113.7")
	_, list := maint.json(t, "GET", "/api/v1/club/samples?model=catdog&output=classes&light=night", nil)
	if l := list["samples"].([]any); len(l) != 1 || l[0].(map[string]any)["id"] != id {
		t.Fatalf("by model, output type and light: %v", list)
	}
	_, none := maint.json(t, "GET", "/api/v1/club/samples?model=yolov8n", nil)
	if len(none["samples"].([]any)) != 0 {
		t.Fatalf("another model's filter finds it: %v", none)
	}
	rec := maint.do(t, "GET", "/api/v1/club/samples/"+id+"/files/regions/1.jpg", nil, "")
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), jpeg) || !strings.Contains(rec.Header().Get("Cache-Control"), "no-store") {
		t.Fatalf("the region to a maintainer: %d %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if c := maint.do(t, "GET", "/api/v1/club/samples/"+id+"/files/../../etc/passwd", nil, "").Code; c == http.StatusOK {
		t.Fatal("a path outside the sample is served")
	}
	if c, out := maint.json(t, "POST", "/api/v1/club/samples/"+id+"/labels", map[string]any{"stage": "s0", "item": -1,
		"value": map[string]any{"box": []int{500, 600, 40, 40}, "label": "fire"}}); c != http.StatusOK {
		t.Fatalf("a missed box labelled: %d %v", c, out)
	}
	if c, _ := maint.json(t, "POST", "/api/v1/club/samples/"+id+"/labels", map[string]any{"stage": "nope", "item": 0, "value": 1}); c != http.StatusBadRequest {
		t.Fatalf("a label on no stage: %d", c)
	}
	if c, _ := maint.json(t, "POST", "/api/v1/club/samples/"+id+"/decision", map[string]any{"state": "accepted"}); c != http.StatusOK {
		t.Fatalf("accept: %d", c)
	}
	_, detail := maint.json(t, "GET", "/api/v1/club/samples/"+id, nil)
	if labels := detail["labels"].([]any); len(labels) != 2 || labels[0].(map[string]any)["source"] != "owner" {
		t.Fatalf("the owner's and the maintainer's labels: %v", detail)
	}
	_, stats := maint.json(t, "GET", "/api/v1/club/samples/stats", nil)
	if len(stats["stages"].([]any)) != 2 {
		t.Fatalf("stats by model: %v", stats)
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
	if c := maint.do(t, "GET", "/api/v1/club/samples/"+id, nil, "").Code; c != http.StatusNotFound {
		t.Fatalf("a deleted sample is still there: %d", c)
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
