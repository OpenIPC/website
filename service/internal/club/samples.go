package club

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/OpenIPC/website/service/internal/samples"
)

// Samples for training the cameras' models (internal/samples): a member
// enrolling cameras, seeing how many they sent, revoking them and deleting
// it all; and the maintainers' look at them. They also go to the training
// machines (samplemirror.go, or openipc samples export). The cameras' own addresses are the samples
// package's.

func (a *API) sampleHandlers() map[string]http.Handler {
	return map[string]http.Handler{
		"POST /api/v1/club/samples/code":                a.post(a.sampleCode),
		"GET /api/v1/club/samples/mine":                 http.HandlerFunc(a.mySamples),
		"POST /api/v1/club/samples/cameras/{id}/revoke": a.post(a.revokeSampleCamera),
		"POST /api/v1/club/samples/delete":              a.post(a.deleteMySamples),
		"GET /api/v1/club/samples/overview":             http.HandlerFunc(a.sampleOverview),
		"GET /api/v1/club/samples/gallery":              http.HandlerFunc(a.sampleGallery),
		"GET /api/v1/club/samples/facets":               http.HandlerFunc(a.sampleFacets),
		"GET /api/v1/club/samples/{id}":                 http.HandlerFunc(a.sampleOne),
		"GET /api/v1/club/samples/{id}/files/{file...}": http.HandlerFunc(a.sampleFile),
		"POST /api/v1/club/samples/cameras/{id}/shown":  a.post(a.showSampleCamera),
		"GET /api/v1/maint/samples":                     http.HandlerFunc(a.maintSamples),
		"POST /api/v1/maint/samples/archive":            http.HandlerFunc(a.maintSampleArchive),
	}
}

// galleryFilter reads a gallery filter from a query: model, label, why,
// light, camera, build and decision each as often as there are values,
// score_min and score_max, dropped=1, collapse=minute|hour|day and before.
func galleryFilter(r *http.Request) (samples.GalleryFilter, error) {
	q := r.URL.Query()
	f := samples.GalleryFilter{Model: q["model"], Label: q["label"], Why: q["why"], Light: q["light"], Camera: q["camera"],
		Build: q["build"], Decision: q["decision"], Dropped: q.Get("dropped") == "1", Collapse: q.Get("collapse"),
		Before: q.Get("before")}
	if f.Collapse == "1" {
		f.Collapse = "minute"
	}
	if f.Collapse != "" && !samples.CollapseUnits[f.Collapse] {
		return f, fmt.Errorf("collapse: minute, hour or day")
	}
	for _, p := range []struct {
		name string
		into **float64
	}{{"score_min", &f.ScoreMin}, {"score_max", &f.ScoreMax}} {
		if v := q.Get(p.name); v != "" {
			x, err := strconv.ParseFloat(v, 64)
			if err != nil || x < 0 || x > 1 {
				return f, fmt.Errorf("%s: a score from 0 to 1", p.name)
			}
			*p.into = &x
		}
	}
	return f, nil
}

// sampleGallery is GET /api/v1/club/samples/gallery (galleryFilter): a
// page of the samples a maintainer may see (samples.ShowFrom), newest
// first.
func (a *API) sampleGallery(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.maintainer(w, r); !ok {
		return
	}
	f, err := galleryFilter(r)
	if err != nil {
		a.refuse(w, http.StatusBadRequest, err.Error())
		return
	}
	p, err := a.Samples.Gallery(r.Context(), f, 48)
	if errors.Is(err, samples.ErrBadCursor) {
		a.refuse(w, http.StatusBadRequest, err.Error())
		return
	}
	if err != nil {
		a.fail(w, "the gallery", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, p)
}

// sampleFacets is GET /api/v1/club/samples/facets (galleryFilter): for
// each filter, how many shown samples each value has under the others.
func (a *API) sampleFacets(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.maintainer(w, r); !ok {
		return
	}
	f, err := galleryFilter(r)
	if err != nil {
		a.refuse(w, http.StatusBadRequest, err.Error())
		return
	}
	fc, err := a.Samples.Facets(r.Context(), f)
	if err != nil {
		a.fail(w, "the facets", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, fc)
}

// sampleOne is GET /api/v1/club/samples/{id}: one sample whole, for a
// maintainer, if it is shown.
func (a *API) sampleOne(w http.ResponseWriter, r *http.Request) {
	m, ok := a.maintainer(w, r)
	if !ok {
		return
	}
	g, err := a.Samples.Sample(r.Context(), r.PathValue("id"))
	if a.sampleRefused(w, err) {
		return
	}
	a.Log.Info("club: sample looked at", "sample", g.ID, "camera", g.Camera, "maintainer", m.ID)
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, g)
}

// sampleFile is GET /api/v1/club/samples/{id}/files/{file...}: a shown
// sample's frame.jpg or regions/<n>.jpg.
func (a *API) sampleFile(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.maintainer(w, r); !ok {
		return
	}
	p, err := a.Samples.SampleFile(r.Context(), r.PathValue("id"), r.PathValue("file"))
	if a.sampleRefused(w, err) {
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeFile(w, r, p)
}

func (a *API) sampleRefused(w http.ResponseWriter, err error) bool {
	switch {
	case err == nil:
		return false
	case errors.Is(err, samples.ErrNoSample):
		a.refuse(w, http.StatusNotFound, err.Error())
	case errors.Is(err, samples.ErrNotShown):
		a.refuse(w, http.StatusForbidden, err.Error())
	default:
		a.fail(w, "the sample", err)
	}
	return true
}

// showSampleCamera is POST /api/v1/club/samples/cameras/{id}/shown
// {"all": true|false}: whether maintainers may see what the member's camera
// sent before samples were shown to them.
func (a *API) showSampleCamera(w http.ResponseWriter, r *http.Request) {
	m, ok := a.signedIn(w, r)
	if !ok {
		return
	}
	var in struct {
		All bool `json:"all"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&in); err != nil {
		a.refuse(w, http.StatusBadRequest, `send {"all": true} or {"all": false}`)
		return
	}
	done, err := a.Samples.SetShownAll(r.Context(), m.ID, r.PathValue("id"), in.All)
	if err != nil {
		a.fail(w, "the camera", err)
		return
	}
	if !done {
		a.refuse(w, http.StatusNotFound, "that camera is not one of yours")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"shown_all": in.All})
}

// sampleOverview is GET /api/v1/club/samples/overview: the maintainers'
// first look at the training data (samples.Overview) -- counts and
// distributions, never a sample.
func (a *API) sampleOverview(w http.ResponseWriter, r *http.Request) {
	if _, ok := a.maintainer(w, r); !ok {
		return
	}
	o, err := a.Samples.Overview(r.Context(), a.now())
	if err != nil {
		a.fail(w, "the overview", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, o)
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
