package reports

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/OpenIPC/website/service/internal/db/dbtest"
)

func quiet() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

type env struct {
	pool *pgxpool.Pool
	api  *API
	mux  *http.ServeMux
}

func newEnv(t *testing.T) *env {
	t.Helper()
	pool := dbtest.New(t)
	api := &API{DB: pool, Files: &Files{Root: t.TempDir()}, AccelPrefix: "/report-files/", Log: quiet()}
	mux := http.NewServeMux()
	for k, h := range api.Handlers() {
		mux.Handle(k, h)
	}
	ctx := context.Background()
	for _, sql := range []string{
		`INSERT INTO board_manufacturers (id, name) VALUES ('xiongmai', 'Xiongmai')`,
		`INSERT INTO board_models (id, manufacturer_id, model, soc, soc_label) VALUES
		   ('xiongmai-50h20l', 'xiongmai', '50H20L', 'hi3516cv300', 'Hi3516CV300'),
		   ('xiongmai-other', 'xiongmai', 'IPG-OTHER', 'hi3516cv300', 'Hi3516CV300')`,
		`INSERT INTO board_units (id, model_id, sensor, flash_chip, source, source_ref) VALUES
		   ('u1', 'xiongmai-other', 'IMX291', 'w25q128', 'contributor', 'test:1')`,
	} {
		if _, err := pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	return &env{pool, api, mux}
}

type upload struct {
	fields map[string]string
	files  map[string][]byte // part name -> bytes; "photo" etc.
}

func (e *env) post(t *testing.T, u upload, ip string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	for k, v := range u.fields {
		_ = mw.WriteField(k, v)
	}
	for k, v := range u.files {
		name := strings.SplitN(k, "#", 2)[0]
		w, _ := mw.CreateFormFile(name, k+".bin")
		w.Write(v)
	}
	mw.Close()
	req := httptest.NewRequest("POST", "/api/v1/reports", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.RemoteAddr = ip + ":1234"
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

func (e *env) get(t *testing.T, path string) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec, out
}

// jpeg is no picture, but a JPEG's segments as StripPhoto walks them: JFIF,
// a scan and its end, with nothing to strip.
var jpeg = append(append([]byte{0xff, 0xd8, 0xff, 0xe0, 0, 0x10, 'J', 'F', 'I', 'F', 0, 1, 1, 0, 0, 1, 0, 1, 0, 0,
	0xff, 0xda, 0, 8, 1, 1, 0, 0, 0x3f, 0}, bytes.Repeat([]byte{7}, 2000)...), 0xff, 0xd9)

// The whole path: ipctool's output with a private backup, a photo and a boot
// log arrives; the receipt shows only what arrived; a maintainer publishes it
// on its board; the public report has no identifier in it anywhere, and the
// private backup cannot be fetched.
func TestAReportIsAReceiptUntilPublishedAndThenNamesNoCamera(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	yaml := fixture(t, "xiongmai-50h20l-readme.yml")
	rec, out := e.post(t, upload{
		fields: map[string]string{"channel": "agent", "tool": "defib onboard 0.9", "note": "bought used; label says MAC 00-12-89-12-88-E1"},
		files: map[string][]byte{
			"backup":   backupOf(yaml, bytes.Repeat([]byte{0xff}, 8<<10)),
			"photo":    jpeg,
			"boot_log": []byte("U-Boot 2010.06\nethaddr=00:12:89:12:88:E1\ncloud 3beae2b40d84f889\n"),
		}}, "203.0.113.5")
	if rec.Code != http.StatusCreated {
		t.Fatalf("upload: %d %s", rec.Code, rec.Body)
	}
	id := out["id"].(string)
	if out["backup_consent"] != "private" || !strings.HasSuffix(out["receipt_url"].(string), "/cameras/report/?id="+id) {
		t.Errorf("answer: %v", out)
	}
	ident := out["identify"].(map[string]any)
	if ident["known"] != true || ident["matches"].([]any)[0].(map[string]any)["model_id"] != "xiongmai-50h20l" {
		t.Errorf("the board code was not matched: %v", ident)
	}

	_, v := e.get(t, "/api/v1/reports/"+id)
	if v["status"] != "pending" || v["yaml"] != nil || v["facts"] != nil {
		t.Errorf("an unreviewed report shows its content: %v", v)
	}
	if g, _ := v["guess"].(map[string]any); g == nil || g["model_id"] != "xiongmai-50h20l" {
		t.Errorf("the receipt does not say which board it looks like: %v", v["guess"])
	}
	if rec, _ := e.get(t, "/api/v1/reports/"+id+"/files/2"); rec.Code != 404 {
		t.Errorf("an unreviewed report's photo: %d", rec.Code)
	}

	st := &Store{DB: e.pool}
	if err := st.Link(ctx, id, "xiongmai-50h20l", "test"); err != nil {
		t.Fatal(err)
	}
	if err := st.Review(ctx, id, "publish", "test", ""); err != nil {
		t.Fatal(err)
	}
	rec, v = e.get(t, "/api/v1/reports/"+id)
	whole := rec.Body.String()
	if v["status"] != "published" || !strings.Contains(whole, "HiSilicon") || !strings.Contains(whole, "xiongmai-50h20l") {
		t.Fatalf("published report: %s", whole)
	}
	if !strings.Contains(whole, "bought used") {
		t.Errorf("the published note is missing: %s", whole)
	}
	for _, secret := range []string{"00:12:89:12:88:e1", "00-12-89-12-88-e1", "3beae2b40d84f889"} {
		if strings.Contains(strings.ToLower(whole), secret) {
			t.Errorf("%s is in the public report", secret)
		}
	}
	// parts arrive in map order; find each by its kind
	byKind := map[string]map[string]any{}
	for _, f := range v["files"].([]any) {
		byKind[f.(map[string]any)["kind"].(string)] = f.(map[string]any)
	}
	backup, photo, log := byKind["backup"], byKind["photo"], byKind["boot_log"]
	if backup["private"] != true || backup["url"] != nil {
		t.Errorf("the private backup is offered: %v", backup)
	}
	if rec, _ := e.get(t, "/api/v1/reports/"+id+"/files/1"); rec.Code != 404 {
		t.Errorf("the private backup was served: %d", rec.Code)
	}
	rec, _ = e.get(t, photo["url"].(string))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/jpeg" ||
		!strings.HasPrefix(rec.Header().Get("X-Accel-Redirect"), "/report-files/sha256/") {
		t.Errorf("photo: %d %v", rec.Code, rec.Header())
	}
	// the boot log is served as its redacted copy, which is on disk
	rec, _ = e.get(t, log["url"].(string))
	served := filepath.Join(e.api.Files.Root, strings.TrimPrefix(rec.Header().Get("X-Accel-Redirect"), "/report-files/"))
	text, err := os.ReadFile(served)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(text)), "12:88:e1") || strings.Contains(string(text), "3beae2b40d84f889") ||
		!strings.Contains(string(text), "U-Boot 2010.06") {
		t.Errorf("served boot log:\n%s", text)
	}
}

func TestABackupSharedPubliclyIsServedAndItsYAMLIsTheReport(t *testing.T) {
	e := newEnv(t)
	yaml := fixture(t, "hi3516cv300-imx291.txt")
	rec, out := e.post(t, upload{fields: map[string]string{"consent": "public"},
		files: map[string][]byte{"backup": backupOf(yaml, []byte("flash"))}}, "203.0.113.6")
	if rec.Code != 201 || out["facts"].(map[string]any)["chip_model"] != "3516CV300" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	id := out["id"].(string)
	_ = (&Store{DB: e.pool}).Review(context.Background(), id, "publish", "test", "")
	if rec, _ := e.get(t, "/api/v1/reports/"+id+"/files/1"); rec.Code != 200 ||
		!strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("the shared backup: %d %v", rec.Code, rec.Header())
	}
}

func TestPlainIpctoolOutputIsAReport(t *testing.T) {
	e := newEnv(t)
	req := httptest.NewRequest("POST", "/api/v1/reports?channel=ipctool", strings.NewReader(fixture(t, "t31-sc2332.txt")))
	req.RemoteAddr = "203.0.113.7:1"
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	if rec.Code != 201 || !strings.Contains(rec.Body.String(), `"backup_consent": "none"`) {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestWhatIsNotAReportIsRefusedAndNothingIsKept(t *testing.T) {
	e := newEnv(t)
	yaml := fixture(t, "hi3516cv300-imx291.txt")
	other := fixture(t, "t31-sc2332.txt")
	for name, u := range map[string]upload{
		"no yaml":         {files: map[string][]byte{"photo": jpeg}},
		"not ipctool":     {fields: map[string]string{"yaml": "hello"}},
		"foreign backup":  {fields: map[string]string{"yaml": yaml}, files: map[string][]byte{"backup": backupOf(other, []byte("x"))}},
		"broken backup":   {files: map[string][]byte{"backup": []byte("chip:\n")}},
		"photo not image": {fields: map[string]string{"yaml": yaml}, files: map[string][]byte{"photo": []byte("<html>")}},
		"photo cut short": {fields: map[string]string{"yaml": yaml}, files: map[string][]byte{"photo": jpeg[:len(jpeg)-2]}},
		"unknown part":    {fields: map[string]string{"yaml": yaml, "password": "x"}},
		"bad consent":     {fields: map[string]string{"consent": "maybe"}, files: map[string][]byte{"backup": backupOf(yaml, []byte("x"))}},
		"bad channel":     {fields: map[string]string{"yaml": yaml, "channel": "email"}},
	} {
		rec, _ := e.post(t, u, "203.0.113.8")
		if rec.Code < 400 || rec.Code >= 500 {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM reports`).Scan(&n)
	entries, _ := os.ReadDir(filepath.Join(e.api.Files.Root, "sha256"))
	left, _ := os.ReadDir(filepath.Join(e.api.Files.Root, ".incoming"))
	if n != 0 || len(entries) != 0 || len(left) != 0 {
		t.Errorf("refused uploads left %d rows, %d stored and %d incoming files", n, len(entries), len(left))
	}
}

func TestOneAddressSendsTenReportsADay(t *testing.T) {
	e := newEnv(t)
	yaml := fixture(t, "hi3516cv300-imx291.txt")
	for i := 0; i < DailyPerClient; i++ {
		if rec, _ := e.post(t, upload{fields: map[string]string{"yaml": yaml}}, "198.51.100.1"); rec.Code != 201 {
			t.Fatalf("report %d: %d", i+1, rec.Code)
		}
	}
	if rec, _ := e.post(t, upload{fields: map[string]string{"yaml": yaml}}, "198.51.100.1"); rec.Code != 429 {
		t.Errorf("the eleventh: %d", rec.Code)
	}
	if rec, _ := e.post(t, upload{fields: map[string]string{"yaml": yaml}}, "198.51.100.2"); rec.Code != 201 {
		t.Errorf("another address: %d", rec.Code)
	}
}

func TestIdentifyStoresNothing(t *testing.T) {
	e := newEnv(t)
	req := httptest.NewRequest("POST", "/api/v1/boards/identify", strings.NewReader(fixture(t, "hi3516cv300-imx291.txt")))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	var out struct {
		Identify Identification `json:"identify"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 200 || out.Identify.SoC != "hi3516cv300" || out.Identify.Known ||
		len(out.Identify.Matches) != 1 || out.Identify.Matches[0].ModelID != "xiongmai-other" {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	var n int
	_ = e.pool.QueryRow(context.Background(), `SELECT count(*) FROM reports`).Scan(&n)
	if n != 0 {
		t.Errorf("identify stored %d reports", n)
	}
}

// A board the catalogue knows only by its SoC and parts has no model code
// (the importers' "unidentified" boards). It is still a match, not an error
// that leaves every report on its SoC without one.
func TestIdentifyMatchesABoardWithoutAModelCode(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	for _, sql := range []string{
		`INSERT INTO board_models (id, manufacturer_id, model, soc, soc_label) VALUES
		   ('xiongmai-unidentified-1', 'xiongmai', NULL, 'hi3516cv300', 'Hi3516CV300')`,
		`INSERT INTO board_units (id, model_id, sensor, flash_chip, source, source_ref) VALUES
		   ('u2', 'xiongmai-unidentified-1', 'IMX291', '', 'contributor', 'test:2')`,
	} {
		if _, err := e.pool.Exec(ctx, sql); err != nil {
			t.Fatal(err)
		}
	}
	req := httptest.NewRequest("POST", "/api/v1/boards/identify", strings.NewReader(fixture(t, "hi3516cv300-imx291.txt")))
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	var out struct {
		Identify Identification `json:"identify"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	ids := map[string]bool{}
	for _, m := range out.Identify.Matches {
		ids[m.ModelID] = true
	}
	if rec.Code != 200 || !ids["xiongmai-other"] || !ids["xiongmai-unidentified-1"] {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}

	// Published on it, as the suggestion offers, the report still reads.
	up, sent := e.post(t, upload{fields: map[string]string{"yaml": fixture(t, "hi3516cv300-imx291.txt")}}, "203.0.113.7")
	if up.Code != http.StatusCreated {
		t.Fatal(up.Body)
	}
	id := sent["id"].(string)
	st := &Store{DB: e.pool}
	if err := st.Link(ctx, id, "xiongmai-unidentified-1", "test"); err != nil {
		t.Fatal(err)
	}
	if err := st.Review(ctx, id, "publish", "test", ""); err != nil {
		t.Fatal(err)
	}
	if rec, v := e.get(t, "/api/v1/reports/"+id); rec.Code != 200 || v["status"] != "published" {
		t.Errorf("the published report: %d %s", rec.Code, rec.Body)
	}
	if rec, _ := e.get(t, "/api/v1/reports?model=xiongmai-unidentified-1"); rec.Code != 200 || !strings.Contains(rec.Body.String(), id) {
		t.Errorf("the board's reports: %d %s", rec.Code, rec.Body)
	}
}

// The database itself refuses to lose a report: no UPDATE, DELETE or
// TRUNCATE outside Unguarded, and a board model with a report cannot be
// deleted -- not directly, not by a cascade.
func TestTheDatabaseRefusesToLoseAReport(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	rec, out := e.post(t, upload{fields: map[string]string{"yaml": fixture(t, "xiongmai-50h20l-readme.yml")},
		files: map[string][]byte{"photo": jpeg}}, "203.0.113.9")
	if rec.Code != 201 {
		t.Fatal(rec.Body)
	}
	id := out["id"].(string)
	st := &Store{DB: e.pool}
	_ = st.Link(ctx, id, "xiongmai-50h20l", "test")
	_ = st.Review(ctx, id, "publish", "test", "")
	for _, sql := range []string{
		`DELETE FROM reports`,
		`UPDATE reports SET yaml = ''`,
		`TRUNCATE reports CASCADE`,
		`DELETE FROM report_files`,
		`UPDATE report_files SET public_sha256 = NULL`,
		`TRUNCATE report_files`,
		`DELETE FROM report_reviews`,
		`UPDATE report_reviews SET decision = 'reject'`,
		`DELETE FROM report_models`,
		`UPDATE report_key SET key = 'x'`,
		`DELETE FROM board_models WHERE id = 'xiongmai-50h20l'`,
		`DELETE FROM board_manufacturers WHERE id = 'xiongmai'`,
		`TRUNCATE board_models CASCADE`,
		`UPDATE board_models SET id = 'renamed' WHERE id = 'xiongmai-50h20l'`,
	} {
		if _, err := e.pool.Exec(ctx, sql); err == nil {
			t.Errorf("%s: allowed", sql)
		}
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT (SELECT count(*) FROM reports) + (SELECT count(*) FROM report_files) +
		(SELECT count(*) FROM report_reviews) + (SELECT count(*) FROM report_models)`).Scan(&n)
	if n != 4 {
		t.Errorf("%d rows left of 4", n)
	}
	// an unrelated model still goes as before
	if _, err := e.pool.Exec(ctx, `DELETE FROM board_models WHERE id = 'xiongmai-other'`); err != nil {
		t.Errorf("a model without reports: %v", err)
	}
}

func TestTakedownBlanksTheReportAndDeletesFilesNoOtherReportHolds(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	yaml := fixture(t, "xiongmai-50h20l-readme.yml")
	_, a := e.post(t, upload{fields: map[string]string{"yaml": yaml}, files: map[string][]byte{"photo": jpeg, "note": []byte("mine only")}}, "203.0.113.10")
	_, b := e.post(t, upload{fields: map[string]string{"yaml": yaml}, files: map[string][]byte{"photo": jpeg}}, "203.0.113.10")
	st := &Store{DB: e.pool}
	orphans, err := st.Takedown(ctx, a["id"].(string), "test", "owner asked")
	if err != nil {
		t.Fatal(err)
	}
	// the note and its redacted copy go (one file: nothing to redact); the photo b also has stays
	if len(orphans) != 1 {
		t.Errorf("orphans %v", orphans)
	}
	_, v := e.get(t, "/api/v1/reports/"+a["id"].(string))
	if v["status"] != "withdrawn" || len(v["files"].([]any)) != 0 {
		t.Errorf("withdrawn report: %v", v)
	}
	r, _ := st.Private(ctx, a["id"].(string))
	if r.YAML != "" || len(r.IDHashes) != 0 {
		t.Errorf("the withdrawn report kept its content")
	}
	if br, _ := st.Private(ctx, b["id"].(string)); br.YAML == "" || len(br.Files) != 1 {
		t.Errorf("the other report changed")
	}
	checked, bad, err := Verify(ctx, st, e.api.Files)
	if err != nil || checked != 1 || len(bad) != 0 {
		t.Errorf("verify: %d %v %v", checked, bad, err)
	}
}

func TestVerifyFindsAChangedFile(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	_, out := e.post(t, upload{fields: map[string]string{"yaml": fixture(t, "t31-sc2332.txt")}, files: map[string][]byte{"photo": jpeg}}, "203.0.113.11")
	if out["id"] == nil {
		t.Fatal(out)
	}
	sum := out["files"].([]any)[0].(map[string]any)["sha256"].(string)
	p := filepath.Join(e.api.Files.Root, Rel(sum))
	_ = os.Chmod(p, 0o644)
	if err := os.WriteFile(p, []byte("changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, bad, _ := Verify(ctx, &Store{DB: e.pool}, e.api.Files); len(bad) != 1 {
		t.Errorf("verify missed the change: %v", bad)
	}
}

// ipctool sends --note as a field; a note file is a part with a filename.
// The two share a name, and the field must not become a file.
func TestANoteFieldIsTheReportsNoteAndANoteFileIsAFile(t *testing.T) {
	e := newEnv(t)
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	_ = mw.WriteField("yaml", fixture(t, "t31-sc2332.txt"))
	_ = mw.WriteField("note", "bought at a market in Shenzhen")
	w, _ := mw.CreateFormFile("note", "findings.txt")
	w.Write([]byte("UART pads next to the flash\n"))
	mw.Close()
	req := httptest.NewRequest("POST", "/api/v1/reports", &body)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	req.RemoteAddr = "203.0.113.12:1"
	rec := httptest.NewRecorder()
	e.mux.ServeHTTP(rec, req)
	var out struct {
		ID    string `json:"id"`
		Files []struct{ Kind, Name string }
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if rec.Code != 201 || len(out.Files) != 1 || out.Files[0].Name != "findings.txt" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	r, _ := (&Store{DB: e.pool}).Private(context.Background(), out.ID)
	if r.Note != "bought at a market in Shenzhen" {
		t.Errorf("note %q", r.Note)
	}
}

func TestABoardListsOnlyItsPublishedReports(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	st := &Store{DB: e.pool}
	yaml := fixture(t, "xiongmai-50h20l-readme.yml")
	var ids []string
	for i := 0; i < 3; i++ {
		_, out := e.post(t, upload{fields: map[string]string{"yaml": yaml}}, "203.0.113.20")
		ids = append(ids, out["id"].(string))
		_ = st.Link(ctx, ids[i], "xiongmai-50h20l", "test")
	}
	_ = st.Review(ctx, ids[0], "publish", "test", "")
	_ = st.Review(ctx, ids[1], "reject", "test", "")
	rec, out := e.get(t, "/api/v1/reports?model=xiongmai-50h20l")
	reports := out["reports"].([]any)
	if rec.Code != 200 || len(reports) != 1 || reports[0].(map[string]any)["id"] != ids[0] {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if strings.Contains(rec.Body.String(), "3beae2b40d84f889") {
		t.Error("the cloud ID is in the board's list")
	}
	if rec, _ := e.get(t, "/api/v1/reports?model="); rec.Code != 400 {
		t.Errorf("no model: %d", rec.Code)
	}
}

// Uploads racing each other from one address stop at the limit together:
// the count is taken again under the address's lock as each report goes in.
func TestParallelUploadsFromOneAddressStopAtTheLimit(t *testing.T) {
	e := newEnv(t)
	yaml := fixture(t, "hi3516cv300-imx291.txt")
	codes := make(chan int, 2*DailyPerClient)
	var wg sync.WaitGroup
	for i := 0; i < 2*DailyPerClient; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec, _ := e.post(t, upload{fields: map[string]string{"yaml": yaml}}, "198.51.100.9")
			codes <- rec.Code
		}()
	}
	wg.Wait()
	close(codes)
	created := 0
	for c := range codes {
		if c == 201 {
			created++
		} else if c != 429 {
			t.Errorf("answered %d", c)
		}
	}
	if created != DailyPerClient {
		t.Errorf("%d reports went in from one address, the limit is %d", created, DailyPerClient)
	}
}

// A takedown's file is deleted only if, under its lock, nothing names it: a
// report that arrived with the same bytes since keeps it.
func TestTakedownLeavesAFileANewReportNames(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	st := &Store{DB: e.pool}
	yaml := fixture(t, "t31-sc2332.txt")
	_, a := e.post(t, upload{fields: map[string]string{"yaml": yaml}, files: map[string][]byte{"photo": jpeg}}, "203.0.113.30")
	orphans, err := st.Takedown(ctx, a["id"].(string), "test", "owner asked")
	if err != nil || len(orphans) != 1 {
		t.Fatalf("orphans %v, %v", orphans, err)
	}
	// the same photo arrives before the takedown gets to the file
	rec, _ := e.post(t, upload{fields: map[string]string{"yaml": yaml}, files: map[string][]byte{"photo": jpeg}}, "203.0.113.31")
	if rec.Code != 201 {
		t.Fatal(rec.Body)
	}
	removed, err := st.RemoveUnreferenced(ctx, e.api.Files, orphans[0])
	if err != nil || removed {
		t.Fatalf("removed %v (%v): the new report's photo is gone", removed, err)
	}
	if ok, _ := e.api.Files.Has(orphans[0]); !ok {
		t.Error("the file the new report names is not on disk")
	}
}

// A camera the catalogue does not have: the send form proposes it by its
// maker and marking, with a photo of it, and needs no ipctool output. The
// proposal is kept as sent; the send form and an agent may make one,
// ipctool's own channel not.
func TestANewCameraIsProposedWithAPhotoAndNoIpctool(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	newCam := map[string]string{"channel": "web", "maker": "Jooan", "board": "Q9 v2", "soc": "SSC335", "note": "flashed in December"}
	rec, out := e.post(t, upload{fields: newCam, files: map[string][]byte{"photo": jpeg, "photo#2": jpeg, "boot_log": []byte("U-Boot 2015.01\n")}}, "203.0.113.20")
	if rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	id := out["id"].(string)
	p, err := e.api.Store().ProposalOf(ctx, id)
	if err != nil || p == nil || *p != (Proposal{Maker: "Jooan", Board: "Q9 v2", SoC: "SSC335"}) {
		t.Fatalf("proposal %+v (%v)", p, err)
	}
	if _, err := e.pool.Exec(ctx, `UPDATE report_proposals SET board = 'other'`); err == nil {
		t.Error("a proposal was changed")
	}

	with := func(over map[string]string) map[string]string {
		m := map[string]string{}
		for k, v := range newCam {
			m[k] = v
		}
		for k, v := range over {
			if v == "" {
				delete(m, k)
			} else {
				m[k] = v
			}
		}
		return m
	}
	photo := map[string][]byte{"photo": jpeg}
	for name, u := range map[string]upload{
		"no photo":          {fields: newCam, files: map[string][]byte{"boot_log": []byte("U-Boot\n")}},
		"no maker":          {fields: with(map[string]string{"maker": ""}), files: photo},
		"no board":          {fields: with(map[string]string{"board": ""}), files: photo},
		"a catalogue one":   {fields: with(map[string]string{"model": "xiongmai-50h20l"}), files: photo},
		"not the form":      {fields: with(map[string]string{"channel": "ipctool"}), files: photo},
		"a long name":       {fields: with(map[string]string{"board": strings.Repeat("Q", 81)}), files: photo},
		"a long soc":        {fields: with(map[string]string{"soc": strings.Repeat("s", 41)}), files: photo},
		"not a chip's size": {fields: newCam, files: map[string][]byte{"photo": jpeg, "backup": bytes.Repeat([]byte{1}, 3<<20)}},
		"a dump, no photo":  {fields: newCam, files: map[string][]byte{"backup": bytes.Repeat([]byte{1}, 1<<20)}},
	} {
		if rec, _ := e.post(t, u, "203.0.113.21"); rec.Code != 400 {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
	var n int
	_ = e.pool.QueryRow(ctx, `SELECT count(*) FROM reports`).Scan(&n)
	if n != 1 {
		t.Errorf("%d reports, want only the first", n)
	}

	// A whole chip read with a programmer -- ipctool could not run -- comes
	// with the photos, private unless the sender says otherwise.
	rec, out = e.post(t, upload{fields: newCam, files: map[string][]byte{"photo": jpeg, "backup": bytes.Repeat([]byte{1}, 1<<20)}}, "203.0.113.23")
	if rec.Code != 201 || out["backup_consent"] != "private" {
		t.Fatalf("a programmer's dump: %d %v", rec.Code, out)
	}
	files := out["files"].([]any)
	if f := files[0].(map[string]any); f["kind"] != "backup" || f["name"] != "flash.bin" || f["private"] != true {
		t.Errorf("the dump: %v", files)
	}

	// With ipctool's output too, the output is read as always.
	rec, out = e.post(t, upload{fields: with(map[string]string{"yaml": fixture(t, "hi3516cv300-imx291.txt")}), files: photo}, "203.0.113.22")
	if rec.Code != 201 || out["facts"].(map[string]any)["chip_model"] == nil {
		t.Errorf("with yaml: %d %v", rec.Code, out)
	}
}

// An agent helping an owner whose camera has no shell (agents.md) names the
// board as the send form does, and sends the chip as read: a report with no
// ipctool output. Without a board the refusal says how to send it, and
// ipctool's own channel still cannot name one.
func TestAnAgentNamesTheBoardOfAFlashImage(t *testing.T) {
	e := newEnv(t)
	image := bytes.Repeat([]byte{7}, 1<<20)
	agent := map[string]string{"channel": "agent", "tool": "claude-code 2.x", "model": "xiongmai-50h20l"}

	rec, out := e.post(t, upload{fields: agent, files: map[string][]byte{"backup": image, "boot_log": []byte("U-Boot 2010.06\n")}}, "203.0.113.40")
	if rec.Code != 201 || out["backup_consent"] != "private" {
		t.Fatalf("an agent's flash image: %d %v", rec.Code, out)
	}
	if f := out["files"].([]any)[0].(map[string]any); f["kind"] != "backup" || f["name"] != "flash.bin" || f["private"] != true {
		t.Errorf("the image: %v", out["files"])
	}

	proposed := map[string]string{"channel": "agent", "maker": "Jooan", "board": "Q9 v2"}
	if rec, out := e.post(t, upload{fields: proposed, files: map[string][]byte{"backup": image, "photo": jpeg}}, "203.0.113.41"); rec.Code != 201 {
		t.Errorf("an agent proposing a camera: %d %v", rec.Code, out)
	}

	rec, out = e.post(t, upload{fields: map[string]string{"channel": "agent"}, files: map[string][]byte{"backup": image}}, "203.0.113.42")
	if msg, _ := out["error"].(string); rec.Code != 400 || !strings.Contains(msg, "model=") {
		t.Errorf("an image with no board: %d %v", rec.Code, out)
	}

	ipctool := map[string]string{"channel": "ipctool", "model": "xiongmai-50h20l"}
	if rec, _ := e.post(t, upload{fields: ipctool, files: map[string][]byte{"backup": image}}, "203.0.113.43"); rec.Code != 400 {
		t.Errorf("ipctool naming a board: %d %s", rec.Code, rec.Body)
	}
}

// A programmer saves a SPI NAND with its spare area unless told not to, and
// that read is the exact copy (OpenIPC/firmware#3005: a W25N01GV read on a
// T48 is 138,412,032 bytes). It is a whole chip as much as the data alone.
func TestANANDReadWithItsSpareAreaIsAWholeChip(t *testing.T) {
	for n, want := range map[int64]bool{
		1 << 20:                 true, // 1 MB NOR
		128 << 20:               true, // 1 Gbit NAND, data only
		138412032:               true, // 1 Gbit, 2048+64 per page (W25N01GV)
		(128 << 20) / 16 * 17:   true, // 1 Gbit, 2048+128 per page (GD5F1GM7)
		(64 << 20) / 32 * 33:    true, // 512 Mbit, 2048+64
		(256 << 20) / 32 * 33:   true, // 2 Gbit, 2048+64 per page
		(256 << 20) / 16 * 17:   true, // 2 Gbit, 2048+128 per page (GD5F2GM7, OpenIPC/firmware#3176)
		256 << 20:               true,
		512 << 20:               false, // 4 Gbit: over MaxBackup
		(1 << 20) / 32 * 33:     true,
		(1 << 20) / 32 * 33 / 2: false, // 512 KB of data under its spare area
		138412032 + 2112:        false, // a page too many
		(128 << 20) / 8 * 9:     false, // not a spare-area ratio
		3 << 20:                 false,
		(96 << 20) / 32 * 33:    false, // 33/32 of no chip
	} {
		if got := flashImage(n); got != want {
			t.Errorf("flashImage(%d) = %v, want %v", n, got, want)
		}
	}

	e := newEnv(t)
	agent := map[string]string{"channel": "agent", "tool": "claude-code 2.x", "model": "xiongmai-50h20l"}
	read := bytes.Repeat([]byte{7}, (1<<20)/32*33)
	rec, out := e.post(t, upload{fields: agent, files: map[string][]byte{"backup": read}}, "203.0.113.44")
	if rec.Code != 201 {
		t.Fatalf("a NAND read with its spare area: %d %v", rec.Code, out)
	}
	if f := out["files"].([]any)[0].(map[string]any); f["name"] != "flash.bin" || f["private"] != true {
		t.Errorf("the read: %v", out["files"])
	}
	if rec, _ := e.post(t, upload{fields: agent, files: map[string][]byte{"backup": read[:len(read)-1]}}, "203.0.113.45"); rec.Code != 400 {
		t.Errorf("a read a byte short: %d %s", rec.Code, rec.Body)
	}
}

// A flash dump shared publicly is served for nothing to keep (no-store),
// versioned address or not: a reviewer may still make it private when it
// identifies the camera (r-kebw28ys), and then every address answers 404.
func TestASharedDumpIsNeverCachedAndCanBeMadePrivate(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	rec, out := e.post(t, upload{fields: map[string]string{"consent": "public"},
		files: map[string][]byte{"backup": backupOf(fixture(t, "hi3516cv300-imx291.txt"), []byte("flash"))}}, "203.0.113.8")
	if rec.Code != 201 {
		t.Fatal(rec.Body)
	}
	id := out["id"].(string)
	if err := (&Store{DB: e.pool}).Review(ctx, id, "publish", "test", ""); err != nil {
		t.Fatal(err)
	}
	_, v := e.get(t, "/api/v1/reports/"+id)
	versioned := v["files"].([]any)[0].(map[string]any)["url"].(string)
	plain := strings.SplitN(versioned, "?", 2)[0]
	if !strings.Contains(versioned, "?v=") {
		t.Fatalf("the dump's address carries no version: %s", versioned)
	}
	for _, u := range []string{versioned, plain} {
		if rec, _ := e.get(t, u); rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d, Cache-Control %q", u, rec.Code, rec.Header().Get("Cache-Control"))
		}
	}
	if err := e.api.DecidePhoto(ctx, id, 1, PhotoPrivate, nil, "test"); err != nil {
		t.Fatal(err)
	}
	for _, u := range []string{versioned, plain} {
		if rec, _ := e.get(t, u); rec.Code != 404 {
			t.Errorf("%s answered %d after the dump was made private", u, rec.Code)
		}
	}
}

// A boot log published before Redact knew a vendor's cloud ID is redacted
// again (openipc reports redact); a reviewer can keep a text file off the
// board, and publish it again, redacted, never as sent.
func TestATextFileIsRedactedAgainAndCanBeKeptPrivate(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const serial = "0f1e2d3c4b5a6978qrst"
	sent := "U-Boot 2019.04\nCCloudAgentManager::Start uuid[" + serial + "]\n"
	rec, out := e.post(t, upload{fields: map[string]string{"channel": "web", "model": "xiongmai-50h20l"},
		files: map[string][]byte{"photo": jpeg, "boot_log": []byte(sent)}}, "203.0.113.30")
	if rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	id := out["id"].(string)
	st := e.api.Store()
	if err := st.Link(ctx, id, "xiongmai-50h20l", "test"); err != nil {
		t.Fatal(err)
	}
	if err := st.Review(ctx, id, "publish", "test", ""); err != nil {
		t.Fatal(err)
	}
	boardName := func() string {
		t.Helper()
		texts, err := st.PublishedTexts(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, bt := range texts {
			for _, f := range bt.Files {
				if bt.Report == id && f.Kind == "boot_log" {
					return f.BoardName()
				}
			}
		}
		t.Fatal("the boot log is not on the board")
		return ""
	}
	var pos int
	if err := e.pool.QueryRow(ctx, `SELECT position FROM report_files WHERE report_id = $1 AND kind = 'boot_log'`, id).Scan(&pos); err != nil {
		t.Fatal(err)
	}
	served := func() (int, string) {
		t.Helper()
		_, v := e.get(t, "/api/v1/reports/"+id)
		for _, f := range v["files"].([]any) {
			f := f.(map[string]any)
			if f["kind"] != "boot_log" {
				continue
			}
			u, _ := f["url"].(string)
			if u == "" {
				return 404, ""
			}
			rec, _ := e.get(t, u)
			b, _ := os.ReadFile(filepath.Join(e.api.Files.Root, strings.TrimPrefix(rec.Header().Get("X-Accel-Redirect"), "/report-files/")))
			return rec.Code, string(b)
		}
		return 404, ""
	}
	if _, text := served(); strings.Contains(text, "0f1e2d3c") || !strings.Contains(text, "U-Boot 2019.04") {
		t.Fatalf("published boot log:\n%s", text)
	}

	// As an older Redact published it: the serial in the public copy.
	old, err := e.api.Files.Put([]byte(sent))
	if err != nil {
		t.Fatal(err)
	}
	if err := Unguarded(ctx, e.pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `UPDATE report_files SET public_sha256 = $3, public_bytes = $4 WHERE report_id = $1 AND position = $2`,
			id, pos, old, len(sent))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if done, _, err := st.Redo(ctx, id, "test", true); err != nil || len(done.Files) != 1 || done.Files[0] != pos {
		t.Fatalf("dry run: %+v %v", done, err)
	}
	if _, text := served(); !strings.Contains(text, "0f1e2d3c") {
		t.Fatal("a dry run changed the public copy")
	}
	before := boardName()
	done, orphans, err := st.Redo(ctx, id, "test", false)
	if err != nil || len(done.Files) != 1 {
		t.Fatalf("redo: %+v %v", done, err)
	}
	if _, text := served(); strings.Contains(text, "0f1e2d3c") || !strings.Contains(text, "<cloud_id:") {
		t.Errorf("redone boot log:\n%s", text)
	}
	// The board's copy is cached for a month: the redone one has a name of
	// its own.
	if after := boardName(); after == before {
		t.Errorf("the board copy kept its name %s", after)
	}
	if len(orphans) != 0 {
		// The old copy is the original's bytes, which the row still names.
		t.Errorf("orphans %v", orphans)
	}
	if again, _, err := st.Redo(ctx, id, "test", false); err != nil || again.Changed() {
		t.Errorf("a second redo changed %+v (%v)", again, err)
	}

	if err := e.api.DecidePhoto(ctx, id, pos, PhotoBlur, []Region{{X: 0, Y: 0, W: 0.5, H: 0.5}}, "test"); !errors.Is(err, ErrNotPhoto) {
		t.Errorf("a boot log was blurred: %v", err)
	}
	if err := e.api.DecidePhoto(ctx, id, pos, PhotoPrivate, nil, "test"); err != nil {
		t.Fatal(err)
	}
	if code, _ := served(); code != 404 {
		t.Errorf("a private boot log answered %d", code)
	}
	if done, _, err := st.Redo(ctx, id, "test", false); err != nil || done.Changed() {
		t.Errorf("redo touched a private file: %+v %v", done, err)
	}
	if err := e.api.DecidePhoto(ctx, id, pos, PhotoAsSent, nil, "test"); err != nil {
		t.Fatal(err)
	}
	if code, text := served(); code != 200 || strings.Contains(text, "0f1e2d3c") || !strings.Contains(text, "U-Boot 2019.04") {
		t.Errorf("published again: %d\n%s", code, text)
	}
}

// A published report's dump goes to its board as a link to the report's
// own address when its sender shared it, and as a count when not.
func TestAPublishedReportsDumpIsLinkedOrCounted(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	st := e.api.Store()
	send := func(consent, ip string) string {
		t.Helper()
		rec, out := e.post(t, upload{fields: map[string]string{"consent": consent},
			files: map[string][]byte{"backup": backupOf(fixture(t, "hi3516cv300-imx291.txt"), []byte("flash "+consent))}}, ip)
		if rec.Code != 201 {
			t.Fatal(rec.Body)
		}
		id := out["id"].(string)
		if err := st.Link(ctx, id, "xiongmai-50h20l", "test"); err != nil {
			t.Fatal(err)
		}
		if err := st.Review(ctx, id, "publish", "test", ""); err != nil {
			t.Fatal(err)
		}
		return id
	}
	public, private := send("public", "203.0.113.50"), send("private", "203.0.113.51")
	texts, err := st.PublishedTexts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	by := map[string]BoardText{}
	for _, bt := range texts {
		by[bt.Report] = bt
	}
	p := by[public]
	if len(p.Files) != 1 || p.Files[0].Kind != "backup" || p.PrivateDumps != 0 ||
		!strings.HasPrefix(p.Files[0].URL, "/api/v1/reports/"+public+"/files/1?v=") || p.Files[0].SHA256 == "" || p.Files[0].Bytes == 0 {
		t.Errorf("public dump: %+v", p)
	}
	if q, ok := by[private]; !ok || len(q.Files) != 0 || q.PrivateDumps != 1 {
		t.Errorf("private dump: %+v (listed %v)", q, ok)
	}
	// The view still says where the private one is, for a maintainer's link.
	if v, err := st.Public(ctx, private); err != nil || len(v.Files) != 1 || !v.Files[0].Private || v.Files[0].URL != "" || v.Files[0].Position != 1 {
		t.Errorf("private dump's view: %+v, %v", v, err)
	}
	// Made private by a reviewer: counted, no longer listed.
	if err := e.api.DecidePhoto(ctx, public, 1, PhotoPrivate, nil, "test"); err != nil {
		t.Fatal(err)
	}
	texts, _ = st.PublishedTexts(ctx)
	for _, bt := range texts {
		if bt.Report == public && (len(bt.Files) != 0 || bt.PrivateDumps != 1) {
			t.Errorf("after it was made private: %+v", bt)
		}
	}
}

// A vendor's stock firmware as downloaded (#600) -- an update archive, or
// the images it unpacks to -- is served as sent once the report is
// published, and to nobody before. A reviewer may keep it private.
// A picture sent as firmware was picked in the wrong place.
func TestStockFirmwareIsServedOncePublished(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	zip := append([]byte("PK\x03\x04"), bytes.Repeat([]byte{0}, 600)...)
	rec, out := e.post(t, upload{
		fields: map[string]string{"channel": "web", "model": "xiongmai-50h20l", "consent": "public"},
		files:  map[string][]byte{"firmware": zip, "firmware#2": bytes.Repeat([]byte{0x27, 0x05, 0x19, 0x56}, 200)},
	}, "203.0.113.60")
	if rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	files := out["files"].([]any)
	if len(files) != 2 {
		t.Fatalf("files: %v", files)
	}
	for _, f := range files {
		if f := f.(map[string]any); f["kind"] != "firmware" || f["private"] == true {
			t.Errorf("a firmware file: %v", f)
		}
	}
	id := out["id"].(string)
	var mimes []string
	rows, _ := e.pool.Query(ctx, `SELECT mime FROM report_files WHERE report_id = $1 ORDER BY mime`, id)
	for rows.Next() {
		var m string
		_ = rows.Scan(&m)
		mimes = append(mimes, m)
	}
	if strings.Join(mimes, ",") != "application/octet-stream,application/zip" {
		t.Errorf("mimes: %v", mimes)
	}
	if rec, _ := e.get(t, "/api/v1/reports/"+id+"/files/1"); rec.Code != 404 {
		t.Errorf("unpublished firmware answered %d", rec.Code)
	}
	if err := (&Store{DB: e.pool}).Review(ctx, id, "publish", "test", ""); err != nil {
		t.Fatal(err)
	}
	for _, pos := range []string{"1", "2"} {
		rec, _ := e.get(t, "/api/v1/reports/"+id+"/files/"+pos)
		if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Disposition"), "attachment;") {
			t.Errorf("published firmware %s answered %d %v", pos, rec.Code, rec.Header())
		}
	}
	for _, d := range []struct {
		action string
		code   int
	}{{PhotoPrivate, 404}, {PhotoAsSent, 200}} {
		if err := e.api.DecidePhoto(ctx, id, 1, d.action, nil, "test"); err != nil {
			t.Fatalf("%s: %v", d.action, err)
		}
		if rec, _ := e.get(t, "/api/v1/reports/"+id+"/files/1"); rec.Code != d.code {
			t.Errorf("firmware made %s answered %d", d.action, rec.Code)
		}
	}
	if err := e.api.DecidePhoto(ctx, id, 1, PhotoBlur, []Region{{X: 0, Y: 0, W: 0.5, H: 0.5}}, "test"); !errors.Is(err, ErrNotPhoto) {
		t.Errorf("blurring firmware: %v", err)
	}

	if rec, out := e.post(t, upload{fields: map[string]string{"channel": "web", "model": "xiongmai-50h20l"},
		files: map[string][]byte{"firmware": jpeg}}, "203.0.113.61"); rec.Code != 415 {
		t.Errorf("a photo as firmware: %d %v", rec.Code, out)
	}
}

// A whole dump of the sender's camera sent as firmware (r-8dms3edt) is read as
// a backup is: publishing keeps one with the owner's secrets private, and a
// reviewer publishes it only over what the check found.
func TestFirmwareWithSecretsIsKeptPrivate(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	// Made up, as every secret in a test.
	dump := append(bytes.Repeat([]byte{0xff}, 4096), "bootdelay=1\x00wlanssid=TestNet\x00wlanpass=not-a-real-passphrase\x00"...)
	rec, out := e.post(t, upload{
		fields: map[string]string{"channel": "web", "model": "xiongmai-50h20l"},
		files:  map[string][]byte{"firmware": dump},
	}, "203.0.113.62")
	if rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	id := out["id"].(string)
	d, err := e.api.store().Decide(ctx, id, "publish", "test", "", nil, Basis{}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Backups) != 1 || !d.Backups[0].MadePrivate {
		t.Errorf("the check on publishing: %+v", d.Backups)
	}
	answers := func(want int) {
		t.Helper()
		if rec, _ := e.get(t, "/api/v1/reports/"+id+"/files/1"); rec.Code != want {
			t.Errorf("the dump answered %d, want %d", rec.Code, want)
		}
	}
	answers(404)
	if err := e.api.DecidePhoto(ctx, id, 1, PhotoAsSent, nil, "test"); !errors.As(err, new(ErrBackupSecrets)) {
		t.Errorf("published as sent without the override: %v", err)
	}
	answers(404)
	if err := e.api.DecidePhotoOver(ctx, id, 1, PhotoAsSent, nil, "test", true); err != nil {
		t.Fatal(err)
	}
	answers(200)
}

// A file's name can carry the camera's MAC (r-8dms3edt sent its stock dump
// as backup-msc313e-nor8m-<the MAC ipctool read>.bin): anyone is shown it
// redacted, on the receipt, the report's page, its download and the board;
// the sender keeps the name as sent.
func TestAFileNameIsRedactedForAnyone(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	const bare, other = "0012315ee0d2", "02:11:22:33:44:55"
	rec, out := e.post(t, upload{fields: map[string]string{"yaml": fixture(t, "hi3516cv300-imx291.txt")},
		files: map[string][]byte{"photo#cam-" + other: jpeg, "boot_log#log-" + bare: []byte("U-Boot\n")}}, "203.0.113.50")
	if rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	id := out["id"].(string)
	leaks := func(where, name string) {
		t.Helper()
		// The name is stored with its colons made underscores (fileName).
		if strings.Contains(strings.ToLower(name), bare) || strings.Contains(name, strings.ReplaceAll(other, ":", "_")) {
			t.Errorf("%s shows %q", where, name)
		}
		if strings.ContainsAny(name, "<>:/\"") {
			t.Errorf("%s: %q is no file name", where, name)
		}
	}
	_, receipt := e.get(t, "/api/v1/reports/"+id)
	for _, f := range receipt["files"].([]any) {
		leaks("the receipt", f.(map[string]any)["name"].(string))
	}
	st := e.api.Store()
	if err := st.Link(ctx, id, "xiongmai-50h20l", "test"); err != nil {
		t.Fatal(err)
	}
	if err := st.Review(ctx, id, "publish", "test", ""); err != nil {
		t.Fatal(err)
	}
	_, v := e.get(t, "/api/v1/reports/"+id)
	for _, f := range v["files"].([]any) {
		f := f.(map[string]any)
		leaks("the page", f["name"].(string))
		rec, _ := e.get(t, f["url"].(string))
		cd := rec.Header().Get("Content-Disposition")
		leaks("the download", strings.TrimSuffix(cd[strings.Index(cd, `"`)+1:], `"`))
	}
	texts, err := st.PublishedTexts(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, bt := range texts {
		for _, f := range bt.Files {
			if bt.Report == id {
				leaks("the board", f.BoardName())
			}
		}
	}
	// The sender (and a maintainer) are given the names as sent; the
	// upload's parts come in no fixed order, so either may be at either
	// position.
	for pos := 1; pos <= 2; pos++ {
		_, name, _, _, err := st.StoredFile(ctx, id, pos)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(name, bare) && !strings.Contains(name, strings.ReplaceAll(other, ":", "_")) {
			t.Errorf("the stored name lost what was sent: %q", name)
		}
	}
}

// A name redacted is still a name: a mark fit for a file, and no longer than
// fileName stores one, however many identifiers it held.
func TestAPublicFileNameIsAFileName(t *testing.T) {
	f := Facts{}
	for _, c := range []struct{ name, gone string }{
		{"cam-02_11_22_33_44_55.jpg", "02_11_22_33_44_55"},
		{"02_11_22_33_44_55", "02_11_22_33_44_55"},
		{"log-02-11-22-33-44-55.txt", "02-11-22-33-44-55"},
	} {
		got := publicFileName(c.name, f, "k")
		if strings.Contains(got, c.gone) || strings.ContainsAny(got, "<>:/\"") {
			t.Errorf("%s became %q", c.name, got)
		}
	}
	// Fewer than six hex pairs, or a date and time, are no MAC; a name
	// without one is left as it was.
	for _, name := range []string{"IMG_2403.jpeg", "IMG_20250905_151639.jpg", "a_0b_0c_0d_0e.bin", "boot_log.txt"} {
		if got := publicFileName(name, f, "k"); got != name {
			t.Errorf("%s became %q", name, got)
		}
	}
	long := strings.Repeat("02-11-22-33-44-55_", 6) + "x.bin"
	if got := publicFileName(long, f, "k"); len(got) > maxFileName || !strings.HasSuffix(got, "x.bin") || strings.Contains(got, "02-11-22") {
		t.Errorf("%d bytes: %q", len(got), got)
	}
}
