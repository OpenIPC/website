package club

import (
	"context"
	"encoding/json"
	"net"
	"net/http"

	"github.com/OpenIPC/website/service/internal/httpx"
	"github.com/OpenIPC/website/service/internal/samples"
)

// The training machines' mirror of the samples (tools/sample-mirror),
// with a maintainer's token made for samples (samples:read). It is told of
// every sample there is each time, so what an owner deleted here goes there
// too: the privacy page promises it within a day.

// sampleReader is the maintainer whose token may read samples.
func (a *API) sampleReader(w http.ResponseWriter, r *http.Request) (*Member, *bearerToken, bool) {
	m, token, ok := a.bearer(w, r)
	if !ok {
		return nil, nil, false
	}
	if !token.may(scopeSamples) {
		a.refuse(w, http.StatusForbidden, "this token does not read samples; make one in /club that does")
		return nil, nil, false
	}
	return m, token, true
}

// auditSamples writes down one request for samples made with a token
// (sample_access). One that cannot be written down is not answered.
func (a *API) auditSamples(r *http.Request, m *Member, token *bearerToken, outcome string, count int, ids []string) error {
	var ip *string
	if s := httpx.ClientIP(r); net.ParseIP(s) != nil {
		ip = &s
	}
	if ids == nil {
		ids = []string{}
	}
	_, err := a.DB.Exec(context.WithoutCancel(r.Context()), `
		INSERT INTO sample_access (token_id, member_id, ip, outcome, count, samples, at) VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		token.id, m.ID, ip, outcome, count, ids, a.now())
	return err
}

// maintSamples is GET /api/v1/maint/samples?after=s-...: a page of the
// samples a maintainer may see, by id. The last page says "complete": true;
// only a list read to there says what is gone.
func (a *API) maintSamples(w http.ResponseWriter, r *http.Request) {
	m, token, ok := a.sampleReader(w, r)
	if !ok {
		return
	}
	after := r.URL.Query().Get("after")
	if after != "" && !samples.SampleID.MatchString(after) {
		a.refuse(w, http.StatusBadRequest, "after: the last id of the page before")
		return
	}
	// One more than a page, to know whether it is the last.
	list, err := a.Samples.List(r.Context(), after, samples.ListPage+1)
	outcome := "listed"
	if err != nil {
		outcome = "failed"
	}
	complete := len(list) <= samples.ListPage
	if !complete {
		list = list[:samples.ListPage]
	}
	if aerr := a.auditSamples(r, m, token, outcome, len(list), nil); aerr != nil {
		a.fail(w, "the request's record", aerr)
		return
	}
	if err != nil {
		a.fail(w, "the samples", err)
		return
	}
	if list == nil {
		list = []samples.Listed{}
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{"samples": list, "complete": complete})
}

// maintSampleArchive is POST /api/v1/maint/samples/archive {"ids": [...]}:
// those samples as a tar (samples.Store.Archive), written down first.
func (a *API) maintSampleArchive(w http.ResponseWriter, r *http.Request) {
	m, token, ok := a.sampleReader(w, r)
	if !ok {
		return
	}
	var in struct {
		IDs []string `json:"ids"`
	}
	bad := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&in) != nil ||
		len(in.IDs) == 0 || len(in.IDs) > samples.ArchiveMax
	for _, id := range in.IDs {
		bad = bad || !samples.SampleID.MatchString(id)
	}
	if bad {
		a.refuse(w, http.StatusBadRequest, `send {"ids": ["s-..."]}, 1 to 200 of them`)
		return
	}
	list, err := a.Samples.ToArchive(r.Context(), in.IDs)
	outcome, ids := "served", make([]string, 0, len(list))
	for _, x := range list {
		ids = append(ids, x.ID)
	}
	if err != nil {
		outcome = "failed"
	}
	if aerr := a.auditSamples(r, m, token, outcome, len(ids), ids); aerr != nil {
		a.fail(w, "the request's record", aerr)
		return
	}
	if err != nil {
		a.fail(w, "the samples", err)
		return
	}
	w.Header().Set("Content-Type", "application/x-tar")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Accel-Buffering", "no") // nginx keeps no copy of it
	if err := a.Samples.Archive(w, list); err != nil {
		// The answer has begun: cut it, so it is never taken for whole.
		a.Log.Error("club: a samples archive cut short", "token", token.id, "err", err)
		panic(http.ErrAbortHandler)
	}
}
