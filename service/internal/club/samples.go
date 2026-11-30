package club

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/OpenIPC/website/service/internal/samples"
)

// Samples for training the cameras' models (internal/samples): a member
// enrolling cameras, seeing what they sent and deleting it; the maintainers
// reading, labelling and accepting them. The cameras' own addresses are the
// samples package's.

func (a *API) sampleHandlers() map[string]http.Handler {
	return map[string]http.Handler{
		"POST /api/v1/club/samples/code":                 a.post(a.sampleCode),
		"GET /api/v1/club/samples/mine":                  http.HandlerFunc(a.mySamples),
		"POST /api/v1/club/samples/cameras/{id}/revoke":  a.post(a.revokeSampleCamera),
		"POST /api/v1/club/samples/delete":               a.post(a.deleteMySamples),
		"GET /api/v1/club/samples":                       http.HandlerFunc(a.sampleQueue),
		"GET /api/v1/club/samples/stats":                 http.HandlerFunc(a.sampleStats),
		"GET /api/v1/club/samples/{id}":                  http.HandlerFunc(a.sampleDetail),
		"GET /api/v1/club/samples/{id}/files/{name...}":  http.HandlerFunc(a.sampleFile),
		"POST /api/v1/club/samples/{id}/decision":        a.post(a.decideSample),
		"POST /api/v1/club/samples/{id}/labels":          a.post(a.labelSample),
	}
}

// sampleCode is POST /api/v1/club/samples/code: a code to enrol a camera,
// typed into its dataset settings. Asking for one is agreeing to what the
// samples page says they are for.
func (a *API) sampleCode(w http.ResponseWriter, r *http.Request) {
	m, ok := a.signedIn(w, r)
	if !ok {
		return
	}
	code, err := a.Samples.NewCode(r.Context(), m.ID)
	if errors.Is(err, samples.ErrTooMany) {
		a.refuse(w, http.StatusTooManyRequests, err.Error())
		return
	}
	if err != nil {
		a.fail(w, "the code", err)
		return
	}
	writeJSON(w, http.StatusOK, code)
}

func (a *API) mySamples(w http.ResponseWriter, r *http.Request) {
	m, ok := a.signedIn(w, r)
	if !ok {
		return
	}
	cams, err := a.Samples.Mine(r.Context(), m.ID)
	if err != nil {
		a.fail(w, "the cameras", err)
		return
	}
	if cams == nil {
		cams = []samples.MyCamera{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"cameras": cams})
}

func (a *API) revokeSampleCamera(w http.ResponseWriter, r *http.Request) {
	m, ok := a.signedIn(w, r)
	if !ok {
		return
	}
	done, err := a.Samples.Revoke(r.Context(), m.ID, r.PathValue("id"))
	if err != nil {
		a.fail(w, "revoking", err)
		return
	}
	if !done {
		a.refuse(w, http.StatusNotFound, "that camera is not one of yours, or is revoked already")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"revoked": true})
}

// deleteMySamples is POST /api/v1/club/samples/delete: every sample the
// member's cameras sent, rows and pictures, gone now.
func (a *API) deleteMySamples(w http.ResponseWriter, r *http.Request) {
	m, ok := a.signedIn(w, r)
	if !ok {
		return
	}
	n, err := a.Samples.Takedown(r.Context(), m.ID, "", "")
	if err != nil {
		a.fail(w, "deleting", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": n})
}

func (a *API) sampleQueue(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.maintainer(w, r); !ok {
		return
	}
	q := r.URL.Query()
	f := samples.Filter{State: q.Get("state"), Model: q.Get("model"), Output: q.Get("output"), Why: q.Get("why"),
		Light: q.Get("light"), Logic: q.Get("logic")}
	if b := q.Get("before"); b != "" {
		t, err := time.Parse(time.RFC3339, b)
		if err != nil {
			a.refuse(w, http.StatusBadRequest, "before: RFC 3339")
			return
		}
		f.Before = t
	}
	if l := q.Get("limit"); l != "" {
		f.Limit, _ = strconv.Atoi(l)
	}
	list, err := a.Samples.List(r.Context(), f)
	if err != nil {
		a.fail(w, "the samples", err)
		return
	}
	if list == nil {
		list = []samples.Item{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"samples": list})
}

func (a *API) sampleStats(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.maintainer(w, r); !ok {
		return
	}
	days, _ := strconv.Atoi(r.URL.Query().Get("days"))
	if days <= 0 || days > 90 {
		days = 7
	}
	st, err := a.Samples.Stats(r.Context(), days)
	if err != nil {
		a.fail(w, "the stats", err)
		return
	}
	if st == nil {
		st = []samples.ModelStat{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"days": days, "stages": st})
}

func (a *API) sampleDetail(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.maintainer(w, r); !ok {
		return
	}
	it, labels, err := a.Samples.Get(r.Context(), r.PathValue("id"))
	if err != nil {
		a.fail(w, "the sample", err)
		return
	}
	if it == nil {
		a.refuse(w, http.StatusNotFound, "no such sample")
		return
	}
	if labels == nil {
		labels = []samples.LabelRow{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"sample": it, "labels": labels})
}

// sampleFile is one of a sample's pictures, or its sample.json, to a
// maintainer, never cached.
func (a *API) sampleFile(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.maintainer(w, r); !ok {
		return
	}
	p := a.Samples.Path(r.PathValue("id"), r.PathValue("name"))
	if p == "" {
		a.refuse(w, http.StatusNotFound, "no such file")
		return
	}
	f, err := os.Open(p)
	if err != nil {
		a.refuse(w, http.StatusNotFound, "no such file")
		return
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		a.fail(w, "the file", err)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, st.Name(), st.ModTime(), f)
}

func (a *API) decideSample(w http.ResponseWriter, r *http.Request) {
	m, ok := a.maintainer(w, r)
	if !ok {
		return
	}
	var in struct {
		State string `json:"state"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in); err != nil {
		a.refuse(w, http.StatusBadRequest, `send {"state": "accepted"}, "rejected" or "new"`)
		return
	}
	done, err := a.Samples.Decide(r.Context(), r.PathValue("id"), in.State, m.ID)
	if err != nil && !done {
		a.refuse(w, http.StatusBadRequest, err.Error())
		return
	}
	if !done {
		a.refuse(w, http.StatusNotFound, "no such sample")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"state": in.State})
}

func (a *API) labelSample(w http.ResponseWriter, r *http.Request) {
	m, ok := a.maintainer(w, r)
	if !ok {
		return
	}
	var in struct {
		Stage string          `json:"stage"`
		Item  int             `json:"item"`
		Value json.RawMessage `json:"value"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in); err != nil {
		a.refuse(w, http.StatusBadRequest, `send {"stage": "s2", "item": 0, "value": {...}}`)
		return
	}
	if err := a.Samples.AddLabel(r.Context(), r.PathValue("id"), in.Stage, in.Item, in.Value, "maintainer", m.ID); err != nil {
		a.refuse(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"labelled": true})
}
