package club

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/OpenIPC/website/service/internal/samples"
)

// archive asks for samples as the mirror does, and reads the tar.
func (e *env) archive(t *testing.T, token string, ids ...string) (int, map[string][]byte) {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"ids": ids})
	req := httptest.NewRequest("POST", site+"/api/v1/maint/samples/archive", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+token)
	req.RemoteAddr = "203.0.113.9:4000"
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	files := map[string][]byte{}
	if rec.Code == http.StatusOK {
		tr := tar.NewReader(rec.Body)
		for {
			h, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			files[h.Name], _ = io.ReadAll(tr)
		}
	}
	return rec.Code, files
}

func (e *env) sampleList(t *testing.T, token string) (int, []samples.Listed) {
	t.Helper()
	rec := e.withToken(t, token, "203.0.113.9", "/api/v1/maint/samples")
	var out struct {
		Samples  []samples.Listed `json:"samples"`
		Complete bool             `json:"complete"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code == http.StatusOK && !out.Complete {
		t.Errorf("a list on one page is not complete: %s", rec.Body)
	}
	return rec.Code, out.Samples
}

// A maintainer's token made for samples lists every sample a maintainer may
// see and fetches them whole; it reads no dumps, and a token for the dumps
// reads no samples. What an owner deletes is no longer listed nor sent, and
// each request is written down for good.
func TestAMirrorsTokenReadsTheSamplesAndNothingElse(t *testing.T) {
	e := newEnv(t)
	st := e.withSamples(t)
	st.ShowFrom = time.Now().Add(-time.Hour)
	owner := e.signedIn(t, 101, "owner", "203.0.113.1")
	_, out := owner.json(t, "POST", "/api/v1/club/samples/code", nil)
	_, enrolled := e.browser("198.51.100.9").enrol(t, out["code"].(string))
	camera := enrolled["token"].(string)
	parts := map[string][]byte{"frame.jpg": jpeg, "regions/1.jpg": jpeg}
	for range 2 {
		if c, out := e.upload(t, camera, sampleDoc(), parts); c >= 300 {
			t.Fatalf("upload: %d %v", c, out)
		}
	}

	maint := e.maintainer(t)
	mint := func(in map[string]any) string {
		t.Helper()
		code, out := maint.mint(t, in)
		if code != http.StatusCreated {
			t.Fatalf("mint: %d %v", code, out)
		}
		return out["token"].(string)
	}
	if code, _ := maint.mint(t, map[string]any{"name": "both", "samples": true, "correct": true}); code != http.StatusBadRequest {
		t.Errorf("a token for the samples and the dumps: %d", code)
	}
	mirror, dumps := mint(map[string]any{"name": "mirror", "samples": true}), mint(map[string]any{"name": "dumps"})

	for _, p := range []string{"/api/v1/maint/dumps", "/api/v1/maint/dumps/" + strings.Repeat("0", 64)} {
		if rec := e.withToken(t, mirror, "203.0.113.9", p); rec.Code != http.StatusForbidden {
			t.Errorf("a samples token at %s: %d", p, rec.Code)
		}
	}
	if rec := e.withToken(t, dumps, "203.0.113.9", "/api/v1/maint/dumps"); rec.Code != http.StatusOK {
		t.Errorf("a dumps token at the dumps: %d", rec.Code)
	}
	if c, _ := e.sampleList(t, dumps); c != http.StatusForbidden {
		t.Errorf("a dumps token lists samples: %d", c)
	}
	if c, _ := e.sampleList(t, tokenPrefix+"made-up"); c != http.StatusUnauthorized {
		t.Errorf("a made-up token lists samples: %d", c)
	}

	c, list := e.sampleList(t, mirror)
	if c != http.StatusOK || len(list) != 2 || len(list[0].Models) != 2 || list[0].ID >= list[1].ID {
		t.Fatalf("the list: %d %+v", c, list)
	}
	a, b := list[0].ID, list[1].ID
	if c, _ := e.archive(t, dumps, a); c != http.StatusForbidden {
		t.Errorf("a dumps token fetches samples: %d", c)
	}
	for _, bad := range [][]string{{}, {"../etc"}, make([]string, samples.ArchiveMax+1)} {
		if c, _ := e.archive(t, mirror, bad...); c != http.StatusBadRequest {
			t.Errorf("an archive of %d odd ids: %d", len(bad), c)
		}
	}
	c, files := e.archive(t, mirror, b, a, "s-0000000000")
	if c != http.StatusOK || len(files) != 7 || !bytes.Equal(files[a+"/frame.jpg"], jpeg) || !bytes.Equal(files[b+"/regions/1.jpg"], jpeg) ||
		!json.Valid(files[a+"/sample.json"]) || string(files[samples.ArchiveEnd]) != `{"ids":["`+a+`","`+b+`"]}` {
		t.Fatalf("the archive: %d %d files, end %s", c, len(files), files[samples.ArchiveEnd])
	}

	// A sample whose files are gone while its row is still read is left out.
	if err := os.Rename(filepath.Join(st.Root, a), filepath.Join(st.Root, "away")); err != nil {
		t.Fatal(err)
	}
	if _, files := e.archive(t, mirror, a, b); string(files[samples.ArchiveEnd]) != `{"ids":["`+b+`"]}` {
		t.Errorf("a sample without files: %s", files[samples.ArchiveEnd])
	}
	if err := os.Rename(filepath.Join(st.Root, "away"), filepath.Join(st.Root, a)); err != nil {
		t.Fatal(err)
	}

	// Sent before samples were shown: neither listed nor sent, until the
	// owner says so.
	st.ShowFrom = time.Now().Add(time.Hour)
	if _, list := e.sampleList(t, mirror); len(list) != 0 {
		t.Errorf("samples not shown are listed: %+v", list)
	}
	if _, files := e.archive(t, mirror, a); len(files) != 1 {
		t.Errorf("a sample not shown is sent: %d files", len(files))
	}
	cam := list[0].Camera
	if c, _ := owner.json(t, "POST", "/api/v1/club/samples/cameras/"+cam+"/shown", map[string]any{"all": true}); c != http.StatusOK {
		t.Fatalf("shown: %d", c)
	}
	if _, list := e.sampleList(t, mirror); len(list) != 2 {
		t.Errorf("the owner's samples are not listed: %+v", list)
	}

	// Pages: after the first there is only the second.
	if rec := e.withToken(t, mirror, "203.0.113.9", "/api/v1/maint/samples?after="+a); !strings.Contains(rec.Body.String(), b) ||
		strings.Contains(rec.Body.String(), a) {
		t.Errorf("after the first: %s", rec.Body)
	}
	if rec := e.withToken(t, mirror, "203.0.113.9", "/api/v1/maint/samples?after=x'"); rec.Code != http.StatusBadRequest {
		t.Errorf("an odd cursor: %d", rec.Code)
	}

	// The owner deletes everything: gone from the list and the archive.
	if c, _ := owner.json(t, "POST", "/api/v1/club/samples/delete", nil); c != http.StatusOK {
		t.Fatalf("delete: %d", c)
	}
	if c, list := e.sampleList(t, mirror); c != http.StatusOK || len(list) != 0 {
		t.Errorf("deleted samples are listed: %d %+v", c, list)
	}

	var listed, served, sent int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FILTER (WHERE outcome = 'listed'), count(*) FILTER (WHERE outcome = 'served'),
		coalesce(sum(cardinality(samples)), 0) FROM sample_access WHERE ip = '203.0.113.9'`).Scan(&listed, &served, &sent); err != nil ||
		listed != 5 || served != 3 || sent != 4 {
		t.Errorf("sample_access: %d listed, %d archives, %d samples, %v", listed, served, sent, err)
	}
	for _, sql := range []string{`UPDATE sample_access SET count = 0`, `DELETE FROM sample_access`, `TRUNCATE sample_access`} {
		if _, err := e.pool.Exec(t.Context(), sql); err == nil {
			t.Errorf("%s went through", sql)
		}
	}

	// Revoked, it reads nothing.
	if _, err := e.pool.Exec(t.Context(), `UPDATE club_tokens SET revoked_at = now() WHERE name = 'mirror'`); err != nil {
		t.Fatal(err)
	}
	if c, _ := e.sampleList(t, mirror); c != http.StatusUnauthorized {
		t.Errorf("a revoked token lists samples: %d", c)
	}
}
