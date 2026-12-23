package club

import (
	"errors"
	"net/http"

	"github.com/OpenIPC/website/service/internal/samples"
)

// Samples for training the cameras' models (internal/samples): a member
// enrolling cameras, seeing how many they sent, revoking them and deleting
// it all. Nobody else reads them here: they go to the training machines
// (openipc samples export). The cameras' own addresses are the samples
// package's.

func (a *API) sampleHandlers() map[string]http.Handler {
	return map[string]http.Handler{
		"POST /api/v1/club/samples/code":                a.post(a.sampleCode),
		"GET /api/v1/club/samples/mine":                 http.HandlerFunc(a.mySamples),
		"POST /api/v1/club/samples/cameras/{id}/revoke": a.post(a.revokeSampleCamera),
		"POST /api/v1/club/samples/delete":              a.post(a.deleteMySamples),
		"GET /api/v1/club/samples/overview":             http.HandlerFunc(a.sampleOverview),
	}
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
