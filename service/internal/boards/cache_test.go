package boards

import (
	"compress/gzip"
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// cached serves the API as the web role does: from a Cache that follows the
// catalogue's notifications, once it is listening.
func cached(t *testing.T, pool *pgxpool.Pool) (*httptest.Server, *API) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	api := &API{DB: pool, Log: quiet(), Cache: &Cache{Pool: pool, Log: quiet()}}
	api.Cache.Warm = api.Warm
	go api.Cache.Run(ctx)
	for deadline := time.Now().Add(10 * time.Second); ; {
		if _, live := api.Cache.snapshot(); live {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the cache never listened")
		}
		time.Sleep(10 * time.Millisecond)
	}
	mux := http.NewServeMux()
	api.Routes(mux)
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s, api
}

func TestTheSearchInMemoryAnswersAsTheDatabaseDoes(t *testing.T) {
	pool, _ := imported(t)
	ctx := context.Background()
	files, err := loadText(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		q     string
		kinds []string
		soc   string
	}{
		{"MTDPARTS", []string{"uboot_env"}, ""},
		{"192.168.1.88", []string{"note"}, ""},
		{"192.168.1.88", []string{"uboot_env"}, ""},
		{"0x82000000", SearchKinds, ""},
		{"mtdparts", SearchKinds, "hi3518ev200"},
		{"boot", SearchKinds, ""},
		{"=", SearchKinds, ""},
		{"no such text", SearchKinds, ""},
	} {
		want, wantTrunc, err := Search(ctx, pool, c.q, c.kinds, c.soc)
		if err != nil {
			t.Fatal(err)
		}
		got, gotTrunc := searchText(files, c.q, c.kinds, c.soc)
		if !reflect.DeepEqual(got, want) || gotTrunc != wantTrunc {
			t.Errorf("%q %v %q: memory %d hits (%v), database %d (%v)", c.q, c.kinds, c.soc, len(got), gotTrunc, len(want), wantTrunc)
		}
	}
}

func TestAChangeToTheCatalogueReachesTheCache(t *testing.T) {
	pool, _ := imported(t)
	s, _ := cached(t, pool)
	ctx := context.Background()
	etag := func() string {
		resp, err := http.Get(s.URL + "/api/v1/boards?locale=en")
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.Header.Get("ETag")
	}
	var hits searchAnswer
	getJSON(t, s.URL+"/api/v1/boards/search?q=a-line-added-later", &hits)
	before := etag()
	if len(hits.Hits) != 0 || before == "" {
		t.Fatalf("%q %+v", before, hits)
	}
	if _, err := pool.Exec(ctx, `UPDATE board_artifacts SET content = content || E'\na-line-added-later'
		WHERE id = (SELECT min(id) FROM board_artifacts WHERE kind = 'note')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE board_models SET listed_year = coalesce(listed_year, 2000) + 1
		WHERE id = (SELECT min(id) FROM board_models)`); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); ; {
		getJSON(t, s.URL+"/api/v1/boards/search?q=a-line-added-later", &hits)
		if len(hits.Hits) == 1 && etag() != before {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("still %d hits, ETag %s", len(hits.Hits), etag())
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestAKeptAnswerIsSentGzippedToWhoeverTakesIt(t *testing.T) {
	pool, _ := imported(t)
	s, _ := cached(t, pool)
	get := func(enc string) *http.Response {
		req, _ := http.NewRequest(http.MethodGet, s.URL+"/api/v1/boards?locale=ru", nil)
		if enc != "" {
			req.Header.Set("Accept-Encoding", enc)
		}
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		return resp
	}
	plain := get("")
	body, _ := io.ReadAll(plain.Body)
	if plain.Header.Get("Content-Encoding") != "" || plain.Header.Get("Vary") != "Accept-Encoding" || len(body) == 0 {
		t.Fatalf("%v", plain.Header)
	}
	if r := get("gzip;q=0"); r.Header.Get("Content-Encoding") != "" {
		t.Errorf("gzip refused, yet %v", r.Header)
	}
	gz := get("br, gzip")
	if gz.Header.Get("Content-Encoding") != "gzip" || gz.Header.Get("ETag") != plain.Header.Get("ETag") {
		t.Fatalf("%v", gz.Header)
	}
	zr, err := gzip.NewReader(gz.Body)
	if err != nil {
		t.Fatal(err)
	}
	unzipped, _ := io.ReadAll(zr)
	if string(unzipped) != string(body) {
		t.Error("the gzipped answer is not the plain one")
	}
}

func TestGzipIsSentOnlyWhereItIsAccepted(t *testing.T) {
	for enc, want := range map[string]bool{
		"":                   false,
		"gzip":               true,
		"br, GZIP":           true,
		"gzip;q=0.5":         true,
		"gzip; Q=0":          false,
		"gzip;q=0;foo=bar":   false,
		"gzip;foo=bar;q=0.0": false,
		"gzip;q=nonsense":    false,
		"deflate, br":        false,
	} {
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		if enc != "" {
			r.Header.Set("Accept-Encoding", enc)
		}
		if got := acceptsGzip(r); got != want {
			t.Errorf("%q: %v", enc, got)
		}
	}
}
