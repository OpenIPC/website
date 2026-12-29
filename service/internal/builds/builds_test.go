package builds

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"

	"github.com/OpenIPC/website/service/internal/db/dbtest"
	"github.com/OpenIPC/website/service/internal/firmware"
)

func readJSON[T any](t testing.TB, path string) *T {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return &v
}

const sum = "ff15cdc12dc05793774aeeb4173fffb200b3ee9bdf62c44690a5657ce78597ab"

// push is a firmware push as the CI builds it: real size reports and kconfig
// documents from the 2026-09-25 nightly.
func push(t testing.TB, id string, builtAt time.Time, boards ...string) *Payload {
	t.Helper()
	p := &Payload{
		Schema: 1, Source: "firmware",
		Build:   Build{ID: id, Release: id, SHA: strings.Repeat("a", 40), BuiltAt: builtAt, PublishedAt: builtAt.Add(time.Hour)},
		Aliases: map[string]string{"gk7205v210": "gk7205v200", "xm550": "xm530", "nt98332-a64": "nt98332"},
	}
	for _, b := range boards {
		p.Assets = append(p.Assets, Asset{Name: "openipc." + b + "-nor-lite.tgz", Size: 7_000_000, SHA256: sum})
		pl := Platform{Name: b + "-lite"}
		if _, err := os.Stat("testdata/sizes." + b + "-lite.json"); err == nil {
			pl.Sizes = readJSON[SizeReport](t, "testdata/sizes."+b+"-lite.json")
		}
		if b == "gk7205v200" {
			pl.KconfigGraph = readJSON[KconfigGraph](t, "testdata/kconfig-graph.gk7205v200-lite.json")
			pl.KconfigHelp = readJSON[KconfigHelp](t, "testdata/kconfig-help.gk7205v200-lite.json")
		}
		p.Platforms = append(p.Platforms, pl)
	}
	return p
}

func TestValidate(t *testing.T) {
	day := time.Date(2026, 9, 25, 17, 48, 37, 0, time.UTC)
	if err := push(t, "nightly-20260925-230295e", day, "gk7205v200").Validate(); err != nil {
		t.Fatalf("a real push is refused: %v", err)
	}
	for name, spoil := range map[string]func(p *Payload){
		"unknown schema":        func(p *Payload) { p.Schema = 2 },
		"unknown source":        func(p *Payload) { p.Source = "wiki" },
		"id with a slash":       func(p *Payload) { p.Build.ID = "../etc" },
		"short sha":             func(p *Payload) { p.Build.SHA = "230295e" },
		"no assets":             func(p *Payload) { p.Assets = nil },
		"asset path":            func(p *Payload) { p.Assets[0].Name = "a/b.tgz" },
		"upper-case digest":     func(p *Payload) { p.Assets[0].SHA256 = strings.ToUpper(sum) },
		"duplicate asset":       func(p *Payload) { p.Assets = append(p.Assets, p.Assets[0]) },
		"alias to itself":       func(p *Payload) { p.Aliases["x"] = "x" },
		"alias ending in -":     func(p *Payload) { p.Aliases["nt98332-"] = "nt98332" },
		"alias with --":         func(p *Payload) { p.Aliases["nt98332--a64"] = "nt98332" },
		"hyphenated model":      func(p *Payload) { p.Aliases["nt98332"] = "nt98332-a64" },
		"report schema 2":       func(p *Payload) { p.Platforms[0].Sizes.Schema = 2 },
		"duplicate platform":    func(p *Payload) { p.Platforms = append(p.Platforms, p.Platforms[0]) },
		"tarball in uboot push": func(p *Payload) { p.Source = "uboot" },
		"missing built_at":      func(p *Payload) { p.Build.BuiltAt = time.Time{} },
	} {
		p := push(t, "nightly-20260925-230295e", day, "gk7205v200")
		spoil(p)
		if err := p.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestParseAssetName(t *testing.T) {
	for name, want := range map[string][3]string{
		"openipc.gk7205v200-nor-lite.tgz":     {"gk7205v200", "nor", "lite"},
		"openipc.ssc338q-nand-ultimate.tgz":   {"ssc338q", "nand", "ultimate"},
		"openipc.rv1106-emmc-lite.tgz":        {"rv1106", "emmc", "lite"},
		"openipc.t31-sd-neo.tgz":              {"t31", "sd", "neo"},
		"openipc.hi3516cv6xx.v2-nor-lite.tgz": {"hi3516cv6xx.v2", "nor", "lite"},
	} {
		b, s, e, ok := ParseAssetName(name)
		if !ok || [3]string{b, s, e} != want {
			t.Errorf("%s: %v %v", name, [3]string{b, s, e}, ok)
		}
	}
	for _, name := range []string{"u-boot-gk7205v200-nor.bin", "openipc.gk7205v200-spi-lite.tgz", "sizes.gk7205v200-lite.json"} {
		if _, _, _, ok := ParseAssetName(name); ok {
			t.Errorf("%s parsed as a firmware tarball", name)
		}
	}
}

// The index is "the newest retained build that published each name": a board
// that failed tonight keeps yesterday's tarball, as the rolling releases do.
func TestSaveLoadAndTrim(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	d1 := time.Date(2026, 9, 24, 17, 0, 0, 0, time.UTC)
	d2 := d1.Add(24 * time.Hour)

	if _, err := Save(ctx, pool, push(t, "nightly-20260924-a74b007", d1, "gk7205v200", "hi3516cv500"), "test"); err != nil {
		t.Fatal(err)
	}
	c, err := Save(ctx, pool, push(t, "nightly-20260925-230295e", d2, "gk7205v200"), "test")
	if err != nil {
		t.Fatal(err)
	}
	if c.Assets != 1 || c.Platforms != 1 {
		t.Errorf("stored %+v", c)
	}
	// Idempotent: the same build again replaces itself.
	if _, err := Save(ctx, pool, push(t, "nightly-20260925-230295e", d2, "gk7205v200"), "retry"); err != nil {
		t.Fatal(err)
	}
	var n int
	pool.QueryRow(ctx, `SELECT count(*) FROM builds`).Scan(&n)
	if n != 2 {
		t.Errorf("%d builds after a re-push, want 2", n)
	}

	idx, err := LoadIndex(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if idx.Build != "nightly-20260925-230295e" {
		t.Errorf("index is as of %s", idx.Build)
	}
	if a, ok := idx.Asset("openipc.gk7205v200-nor-lite.tgz"); !ok || a.Release != "nightly-20260925-230295e" || a.SHA256() != sum {
		t.Errorf("gk7205v200 lite: %+v %v", a, ok)
	}
	if a, ok := idx.Asset("openipc.hi3516cv500-nor-lite.tgz"); !ok || a.Release != "nightly-20260924-a74b007" {
		t.Errorf("a board missing from the newest build lost its tarball: %+v %v", a, ok)
	}
	if idx.CanonicalBoard("gk7205v210") != "gk7205v200" {
		t.Error("aliases not loaded")
	}
	if idx.CanonicalBoard("nt98332-a64") != "nt98332" {
		t.Error("a chip id with a hyphen of its own lost its alias")
	}
	if f, ok := idx.Fit("hi3516cv500", "lite"); !ok || f.FlashMB != 16 || f.RootfsKB != 7864 {
		t.Errorf("hi3516cv500 lite fit %+v %v", f, ok)
	}
	if f, ok := idx.Fit("gk7205v200", "lite"); !ok || f.FlashMB != 8 {
		t.Errorf("gk7205v200 lite fit %+v %v", f, ok)
	}

	// Rows, not documents: the report's packages, modules and kconfig are there.
	var pkgs, mods, syms, help int
	pool.QueryRow(ctx, `SELECT count(*) FROM report_packages p JOIN platform_reports r ON r.id = p.report_id
		WHERE r.build_id = 'nightly-20260925-230295e'`).Scan(&pkgs)
	pool.QueryRow(ctx, `SELECT count(*) FROM report_modules m JOIN platform_reports r ON r.id = m.report_id
		WHERE r.build_id = 'nightly-20260925-230295e'`).Scan(&mods)
	pool.QueryRow(ctx, `SELECT count(*), count(help) FROM kconfig_symbols`).Scan(&syms, &help)
	if pkgs != 35 || mods != 44 || syms != 47*2 || help == 0 {
		t.Errorf("packages %d (35), modules %d (44), kconfig symbols %d (94), with help %d", pkgs, mods, syms, help)
	}

	removed, err := Trim(ctx, pool, 1)
	if err != nil || removed != 1 {
		t.Fatalf("trim removed %d: %v", removed, err)
	}
	var orphans int
	pool.QueryRow(ctx, `SELECT count(*) FROM report_packages p LEFT JOIN platform_reports r ON r.id = p.report_id WHERE r.id IS NULL`).Scan(&orphans)
	if orphans != 0 {
		t.Errorf("%d report rows outlived their build", orphans)
	}
}

// A stored build reaches a listening process through NOTIFY, not a timer.
func TestSourceFollowsNotifications(t *testing.T) {
	pool := dbtest.New(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	changed := make(chan string, 4)
	src := &Source{Pool: pool, Log: slog.New(slog.DiscardHandler), Changed: func(i *firmware.Index) { changed <- i.Build }}
	go src.Run(ctx)
	if _, err := src.Current(); err == nil {
		t.Error("an empty database gave an index")
	}
	time.Sleep(200 * time.Millisecond) // LISTEN is in place
	if _, err := Save(ctx, pool, push(t, "nightly-20260925-230295e", time.Now(), "gk7205v200"), "test"); err != nil {
		t.Fatal(err)
	}
	select {
	case b := <-changed:
		if b != "nightly-20260925-230295e" {
			t.Errorf("reloaded to %s", b)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the stored build never reached the listener")
	}
	if idx, err := src.Current(); err != nil || idx.Build != "nightly-20260925-230295e" {
		t.Errorf("current %v %v", idx, err)
	}
}

// --- the token ---

type signer struct {
	key *rsa.PrivateKey
	s   jose.Signer
}

func newSigner(t *testing.T) *signer {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	s, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, (&jose.SignerOptions{}).WithType("JWT"))
	if err != nil {
		t.Fatal(err)
	}
	return &signer{key: key, s: s}
}

func (s *signer) token(t *testing.T, edit func(std *jwt.Claims, c map[string]any)) string {
	std := jwt.Claims{Issuer: GitHubIssuer, Audience: jwt.Audience{Audience},
		Expiry: jwt.NewNumericDate(time.Now().Add(5 * time.Minute)), IssuedAt: jwt.NewNumericDate(time.Now())}
	c := map[string]any{
		"repository": "OpenIPC/firmware", "repository_owner_id": OpenIPCOwnerID,
		"job_workflow_ref": "OpenIPC/firmware/.github/workflows/build.yml@refs/heads/master",
		"ref":              "refs/heads/master", "event_name": "workflow_dispatch", "run_id": "42", "run_attempt": "1",
	}
	if edit != nil {
		edit(&std, c)
	}
	raw, err := jwt.Signed(s.s).Claims(std).Claims(c).Serialize()
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestVerifier(t *testing.T) {
	s := newSigner(t)
	v := NewVerifierWithKeys(GitHubIssuer, &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&s.key.PublicKey}})
	ctx := context.Background()

	c, err := v.Verify(ctx, s.token(t, nil))
	if err != nil {
		t.Fatalf("a good token: %v", err)
	}
	if err := c.Allows("firmware"); err != nil {
		t.Errorf("the build workflow may push firmware: %v", err)
	}
	for _, src := range []string{"builder", "uboot"} {
		if c.Allows(src) == nil {
			t.Errorf("the firmware build workflow may push %s", src)
		}
	}

	for name, edit := range map[string]func(*jwt.Claims, map[string]any){
		"other audience": func(s *jwt.Claims, _ map[string]any) { s.Audience = jwt.Audience{"https://example.com"} },
		"other issuer":   func(s *jwt.Claims, _ map[string]any) { s.Issuer = "https://evil.example" },
		"expired": func(s *jwt.Claims, _ map[string]any) {
			s.Expiry = jwt.NewNumericDate(time.Now().Add(-time.Minute))
		},
	} {
		if _, err := v.Verify(ctx, s.token(t, edit)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	for name, edit := range map[string]func(*jwt.Claims, map[string]any){
		"another owner":       func(_ *jwt.Claims, c map[string]any) { c["repository_owner_id"] = "1" },
		"a pull request":      func(_ *jwt.Claims, c map[string]any) { c["event_name"] = "pull_request" },
		"pull_request_target": func(_ *jwt.Claims, c map[string]any) { c["event_name"] = "pull_request_target" },
	} {
		_, err := v.Verify(ctx, s.token(t, edit))
		var f ErrForbidden
		if !errors.As(err, &f) {
			t.Errorf("%s: %v, want forbidden", name, err)
		}
	}
	for name, edit := range map[string]func(*jwt.Claims, map[string]any){
		"a branch": func(_ *jwt.Claims, c map[string]any) {
			c["job_workflow_ref"] = "OpenIPC/firmware/.github/workflows/build.yml@refs/heads/feature"
		},
		"another workflow": func(_ *jwt.Claims, c map[string]any) {
			c["job_workflow_ref"] = "OpenIPC/firmware/.github/workflows/lint.yml@refs/heads/master"
		},
		"a fork's workflow": func(_ *jwt.Claims, c map[string]any) {
			c["repository"] = "OpenIPC/builder"
		},
	} {
		c, err := v.Verify(ctx, s.token(t, edit))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if c.Allows("firmware") == nil {
			t.Errorf("%s may push firmware", name)
		}
	}

	// Each source on its own branch: xmupdates and coupler publish from main,
	// firmware only from master.
	for _, tc := range []struct {
		repo, ref, source string
		ok                bool
	}{
		{"OpenIPC/xmupdates", "OpenIPC/xmupdates/.github/workflows/weekly-update.yml@refs/heads/main", "xmupdates", true},
		{"OpenIPC/xmupdates", "OpenIPC/xmupdates/.github/workflows/weekly-update.yml@refs/heads/master", "xmupdates", false},
		{"OpenIPC/coupler", "OpenIPC/coupler/.github/workflows/xm.yml@refs/heads/main", "coupler", true},
		{"OpenIPC/coupler", "OpenIPC/coupler/.github/workflows/xm.yml@refs/heads/main", "xmupdates", false},
		{"OpenIPC/firmware", "OpenIPC/firmware/.github/workflows/build.yml@refs/heads/main", "firmware", false},
		{"OpenIPC/anjoyupdates", "OpenIPC/anjoyupdates/.github/workflows/weekly-update.yml@refs/heads/main", "anjoyupdates", true},
		{"OpenIPC/anjoyupdates", "OpenIPC/anjoyupdates/.github/workflows/weekly-update.yml@refs/heads/main", "xmupdates", false},
		{"OpenIPC/xmupdates", "OpenIPC/xmupdates/.github/workflows/weekly-update.yml@refs/heads/main", "anjoyupdates", false},
		{"OpenIPC/u-boot-xmedia", "OpenIPC/u-boot-xmedia/.github/workflows/build.yml@refs/heads/master", "uboot", true},
		{"OpenIPC/u-boot-xmedia", "OpenIPC/u-boot-xmedia/.github/workflows/build.yml@refs/heads/master", "firmware", false},
		{"OpenIPC/u-boot-xmedia", "OpenIPC/u-boot-xmedia/.github/workflows/build.yml@refs/heads/feature", "uboot", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-hisilicon.yml@refs/heads/openipc", "uboot", true},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-hisilicon.yml@refs/heads/openipc-hisilicon", "uboot", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-hisilicon.yml@refs/heads/openipc", "firmware", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-xm.yml@refs/heads/openipc", "uboot", true},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-xm.yml@refs/heads/openipc-xm", "uboot", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-xm.yml@refs/heads/openipc", "firmware", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-gk710x.yml@refs/heads/openipc", "uboot", true},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-gk710x.yml@refs/heads/openipc-gk710x", "uboot", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-gk710x.yml@refs/heads/openipc", "firmware", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-allwinner.yml@refs/heads/openipc", "uboot", true},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-anyka.yml@refs/heads/openipc", "uboot", true},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-novatek.yml@refs/heads/openipc", "uboot", true},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-novatek.yml@refs/heads/openipc-novatek", "uboot", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-anyka.yml@refs/heads/openipc", "builder", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-fullhan.yml@refs/heads/openipc", "uboot", true},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-fullhan.yml@refs/heads/openipc-fullhan", "uboot", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-fullhan.yml@refs/heads/openipc", "firmware", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-grainmedia.yml@refs/heads/openipc", "uboot", true},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-grainmedia.yml@refs/heads/openipc-grainmedia", "uboot", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-ingenic.yml@refs/heads/openipc", "uboot", true},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-ingenic.yml@refs/heads/openipc-ingenic", "uboot", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-ingenic.yml@refs/heads/openipc", "firmware", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-sigmastar.yml@refs/heads/openipc", "uboot", true},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-sigmastar.yml@refs/heads/openipc-sigmastar", "uboot", false},
		{"OpenIPC/u-boot", "OpenIPC/u-boot/.github/workflows/build-sigmastar.yml@refs/heads/openipc", "firmware", false},
	} {
		c, err := v.Verify(ctx, s.token(t, func(_ *jwt.Claims, m map[string]any) {
			m["repository"], m["job_workflow_ref"] = tc.repo, tc.ref
		}))
		if err != nil {
			t.Fatalf("%s: %v", tc.ref, err)
		}
		if got := c.Allows(tc.source) == nil; got != tc.ok {
			t.Errorf("%s pushing %s: allowed %v, want %v", tc.ref, tc.source, got, tc.ok)
		}
	}

	other := newSigner(t)
	if _, err := v.Verify(ctx, other.token(t, nil)); err == nil {
		t.Error("a token signed by another key was accepted")
	}
}

type fakeVerifier struct {
	c   *Claims
	err error
}

func (f fakeVerifier) Verify(context.Context, string) (*Claims, error) { return f.c, f.err }

func TestHandler(t *testing.T) {
	pool := dbtest.New(t)
	good := &Claims{Repository: "OpenIPC/firmware", RepositoryOwner: OpenIPCOwnerID,
		JobWorkflowRef: "OpenIPC/firmware/.github/workflows/build.yml@refs/heads/master", RunID: "1", RunAttempt: "1"}
	body, _ := json.Marshal(push(t, "nightly-20260925-230295e", time.Now(), "gk7205v200"))
	var gz bytes.Buffer
	w := gzip.NewWriter(&gz)
	w.Write(body)
	w.Close()

	post := func(v fakeVerifier, auth string, payload []byte, gzipped bool) *httptest.ResponseRecorder {
		h := &Handler{Verifier: v, DB: pool, Log: slog.New(slog.DiscardHandler)}
		r := httptest.NewRequest("POST", "/api/v1/builds", bytes.NewReader(payload))
		if auth != "" {
			r.Header.Set("Authorization", auth)
		}
		if gzipped {
			r.Header.Set("Content-Encoding", "gzip")
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	if rec := post(fakeVerifier{c: good}, "", body, false); rec.Code != http.StatusUnauthorized {
		t.Errorf("no token: %d", rec.Code)
	}
	if rec := post(fakeVerifier{err: errors.New("bad signature")}, "Bearer x", body, false); rec.Code != http.StatusUnauthorized {
		t.Errorf("bad token: %d", rec.Code)
	}
	if rec := post(fakeVerifier{err: ErrForbidden{"a pull request build cannot push"}}, "Bearer x", body, false); rec.Code != http.StatusForbidden {
		t.Errorf("pull request: %d", rec.Code)
	}
	builder := *good
	builder.Repository, builder.JobWorkflowRef = "OpenIPC/builder", "OpenIPC/builder/.github/workflows/master.yml@refs/heads/master"
	if rec := post(fakeVerifier{c: &builder}, "Bearer x", body, false); rec.Code != http.StatusForbidden {
		t.Errorf("builder pushing firmware: %d", rec.Code)
	}
	if rec := post(fakeVerifier{err: ErrUnavailable{errors.New("no route to GitHub")}}, "Bearer x", body, false); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("keys unreachable: %d, want 503 so the CI retries", rec.Code)
	}
	if rec := post(fakeVerifier{c: good}, "Bearer x", []byte(`{"schema":1}`), false); rec.Code != http.StatusBadRequest {
		t.Errorf("bad body: %d", rec.Code)
	}
	if rec := post(fakeVerifier{c: good}, "Bearer x", body, true); rec.Code != http.StatusBadRequest {
		t.Errorf("plain body labelled gzip: %d", rec.Code)
	}
	rec := post(fakeVerifier{c: good}, "Bearer x", gz.Bytes(), true)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"platforms":1`) {
		t.Fatalf("a good gzip push: %d %s", rec.Code, rec.Body)
	}
	var by string
	pool.QueryRow(context.Background(), `SELECT pushed_by FROM builds`).Scan(&by)
	if by != "OpenIPC/firmware run 1/1" {
		t.Errorf("pushed_by %q", by)
	}
}

// What the explorer reads back is what the CI measured: the size report,
// reassembled from rows, equals the document that was pushed.
func TestExplorerRoundTrip(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	p := push(t, "nightly-20260925-230295e", time.Date(2026, 9, 25, 17, 48, 37, 0, time.UTC), "gk7205v200", "hi3516cv500")
	if _, err := Save(ctx, pool, p, "test"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Explorer{DB: pool, Log: slog.New(slog.DiscardHandler)}).Routes(mux)
	get := func(path string) (int, map[string]any, string) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", path, nil))
		var v map[string]any
		json.Unmarshal(rec.Body.Bytes(), &v)
		return rec.Code, v, rec.Header().Get("ETag")
	}

	code, list, etag := get("/api/v1/explorer/firmware/builds")
	if code != 200 || len(list["builds"].([]any)) != 1 || etag == "" {
		t.Fatalf("builds: %d %v", code, list)
	}
	if kc := list["kconfig_available_for"].([]any); len(kc) != 1 || kc[0] != "gk7205v200-lite" {
		t.Errorf("kconfig_available_for %v", kc)
	}

	code, got, _ := get("/api/v1/explorer/firmware/builds/nightly-20260925-230295e/platforms/gk7205v200-lite")
	if code != 200 {
		t.Fatalf("report: %d", code)
	}
	var want map[string]any
	raw, _ := os.ReadFile("testdata/sizes.gk7205v200-lite.json")
	json.Unmarshal(raw, &want)
	for _, k := range []string{"board", "variant", "flash_mb", "kernel_version", "headroom"} {
		if a, b := jsonOf(got[k]), jsonOf(want[k]); a != b {
			t.Errorf("%s: %s, pushed %s", k, a, b)
		}
	}
	if len(got["packages"].([]any)) != len(want["packages"].([]any)) {
		t.Errorf("%d packages, pushed %d", len(got["packages"].([]any)), len(want["packages"].([]any)))
	}
	sumOf := func(doc map[string]any, key string) float64 {
		var s float64
		for _, p := range doc["packages"].([]any) {
			s += p.(map[string]any)[key].(float64)
		}
		return s
	}
	if sumOf(got, "uncompressed_bytes") != sumOf(want, "uncompressed_bytes") {
		t.Error("package bytes differ from what was pushed")
	}
	lc, wlc := got["linux_components"].(map[string]any), want["linux_components"].(map[string]any)
	for _, k := range []string{"modules", "built_in", "autoload_list"} {
		if len(lc[k].([]any)) != len(wlc[k].([]any)) {
			t.Errorf("%s: %d, pushed %d", k, len(lc[k].([]any)), len(wlc[k].([]any)))
		}
	}
	if len(got["removed_by_finalize"].([]any)) != len(want["removed_by_finalize"].([]any)) {
		t.Error("removed_by_finalize differs from what was pushed")
	}
	if nor := jsonOf(got["nor"]); nor != jsonOf(map[string]any{"firmware_offset_kb": 320, "overlay_min_kb": 320, "kernel_read_kb": nil}) {
		t.Errorf("nor %s", nor)
	}
	// The board's own tarball, not the other board's, at its dated release.
	if dl := jsonOf(got["downloads"]); dl != jsonOf([]map[string]any{{
		"name": "openipc.gk7205v200-nor-lite.tgz", "size": 7_000_000, "sha256": sum, "storage": "nor",
		"url": "https://github.com/OpenIPC/firmware/releases/download/nightly-20260925-230295e/openipc.gk7205v200-nor-lite.tgz",
	}}) {
		t.Errorf("downloads %s", dl)
	}

	code, tr, _ := get("/api/v1/explorer/firmware/platforms/gk7205v200-lite/trends")
	if code != 200 || len(tr["headroom_rootfs"].([]any)) != 1 || len(tr["packages"].(map[string]any)) != 35 {
		t.Errorf("trends: %d %v", code, tr["headroom_rootfs"])
	}
	code, kc, _ := get("/api/v1/explorer/firmware/platforms/gk7205v200-lite/kconfig")
	if code != 200 || kc["graph"].(map[string]any)["symbol_count"] != float64(47) || len(kc["help"].(map[string]any)["help"].(map[string]any)) == 0 {
		t.Errorf("kconfig: %d", code)
	}
	for _, path := range []string{
		"/api/v1/explorer/wiki/builds",
		"/api/v1/explorer/firmware/builds/nightly-19990101-0000000/platforms/gk7205v200-lite",
		"/api/v1/explorer/firmware/platforms/no-such-lite/trends",
		"/api/v1/explorer/firmware/platforms/hi3516cv500-lite/kconfig",
	} {
		if code, _, _ := get(path); code != 404 {
			t.Errorf("%s: %d, want 404", path, code)
		}
	}
	rec := httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/v1/explorer/firmware/builds", nil)
	r.Header.Set("If-None-Match", etag)
	mux.ServeHTTP(rec, r)
	if rec.Code != http.StatusNotModified {
		t.Errorf("a matching ETag got %d", rec.Code)
	}
}

func jsonOf(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// One source's CI must not replace another's build by naming its id.
func TestOtherSourceCannotReplace(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	fw := push(t, "nightly-20260925-230295e", time.Now(), "gk7205v200")
	if _, err := Save(ctx, pool, fw, "firmware"); err != nil {
		t.Fatal(err)
	}
	bl := push(t, "nightly-20260925-230295e", time.Now(), "gk7205v200")
	bl.Source = "builder"
	_, err := Save(ctx, pool, bl, "builder")
	var other ErrOtherSource
	if !errors.As(err, &other) || other.Source != "firmware" {
		t.Fatalf("builder replaced firmware's build: %v", err)
	}
	var n int
	pool.QueryRow(ctx, `SELECT count(*) FROM build_assets WHERE build_id = 'nightly-20260925-230295e'`).Scan(&n)
	if n != 1 {
		t.Errorf("firmware's build lost its assets (%d)", n)
	}
}

// The explorer's validator moves on a re-push of the same id and on a trim,
// not only when a newer id arrives.
func TestExplorerETagFollowsEveryChange(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	mux := http.NewServeMux()
	(&Explorer{DB: pool, Log: slog.New(slog.DiscardHandler)}).Routes(mux)
	etag := func() string {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/explorer/firmware/builds", nil))
		return rec.Header().Get("ETag")
	}
	d := time.Date(2026, 9, 25, 17, 0, 0, 0, time.UTC)
	Save(ctx, pool, push(t, "nightly-20260924-a74b007", d.Add(-24*time.Hour), "gk7205v200"), "t")
	Save(ctx, pool, push(t, "nightly-20260925-230295e", d, "gk7205v200"), "t")
	first := etag()
	time.Sleep(10 * time.Millisecond)
	Save(ctx, pool, push(t, "nightly-20260925-230295e", d, "gk7205v200", "hi3516cv500"), "re-push")
	second := etag()
	if second == first {
		t.Error("a re-push of the same id kept the ETag")
	}
	Trim(ctx, pool, 1)
	if etag() == second {
		t.Error("a retention trim kept the ETag")
	}
}

// Eviction follows the bytes: a re-pushed build with the same id and the
// same number of files is a different index when a digest moved.
func TestFingerprintFollowsDigests(t *testing.T) {
	a := firmware.NewIndex("b", []firmware.Asset{{Name: "x.tgz", Size: 1, Digest: "sha256:" + sum, Release: "b"}}, nil, nil)
	b := firmware.NewIndex("b", []firmware.Asset{{Name: "x.tgz", Size: 1, Digest: "sha256:" + strings.Repeat("0", 64), Release: "b"}}, nil, nil)
	if a.Fingerprint() == b.Fingerprint() {
		t.Error("a changed digest left the fingerprint alone")
	}
}

// Builder's device tarballs are <device>-<storage>.tgz; a device whose name
// is a prefix of another's is not offered the other's.
func TestExplorerBuilderDownloads(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	day := time.Date(2026, 10, 2, 18, 54, 32, 0, time.UTC)
	p := &Payload{
		Schema: 1, Source: "builder",
		Build: Build{ID: "nightly-20261002-31bbf17", Release: "nightly-20261002-31bbf17", SHA: strings.Repeat("b", 40), BuiltAt: day, PublishedAt: day},
		Assets: []Asset{
			{Name: "gk7205v200_lite_vixand-ipc-1-nor.tgz", Size: 8_000_000, SHA256: sum},
			{Name: "gk7205v200_lite_vixand-ipc-1-w-nor.tgz", Size: 8_000_000, SHA256: sum},
		},
		Platforms: []Platform{{Name: "gk7205v200_lite_vixand-ipc-1", Sizes: readJSON[SizeReport](t, "testdata/sizes.gk7205v200-lite.json")}},
	}
	if _, err := Save(ctx, pool, p, "test"); err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	(&Explorer{DB: pool, Log: slog.New(slog.DiscardHandler)}).Routes(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/explorer/builder/builds/nightly-20261002-31bbf17/platforms/gk7205v200_lite_vixand-ipc-1", nil))
	var got map[string]any
	json.Unmarshal(rec.Body.Bytes(), &got)
	if rec.Code != 200 {
		t.Fatalf("report: %d %s", rec.Code, rec.Body)
	}
	if dl := jsonOf(got["downloads"]); dl != jsonOf([]map[string]any{{
		"name": "gk7205v200_lite_vixand-ipc-1-nor.tgz", "size": 8_000_000, "sha256": sum, "storage": "nor",
		"url": "https://github.com/OpenIPC/builder/releases/download/nightly-20261002-31bbf17/gk7205v200_lite_vixand-ipc-1-nor.tgz",
	}}) {
		t.Errorf("downloads %s", dl)
	}
}

// Several repositories upload u-boot binaries to `latest`, each pushing only
// its own. A trim keeps a uboot build while it is the newest to name one of
// its files, so one repository's pushes cannot age another's binaries out of
// the index.
func TestTrimKeepsUBootBuildsStillNamingAFile(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	t0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	if _, err := Save(ctx, pool, push(t, "nightly-20261001-a74b007", t0, "gk7205v200"), "test"); err != nil {
		t.Fatal(err)
	}
	uboot := func(id string, at time.Time, size int64, names ...string) {
		t.Helper()
		p := &Payload{Schema: 1, Source: "uboot",
			Build: Build{ID: id, Release: "latest", SHA: strings.Repeat("b", 40), BuiltAt: at, PublishedAt: at}}
		for _, n := range names {
			p.Assets = append(p.Assets, Asset{Name: n, Size: size, SHA256: sum})
		}
		if err := p.Validate(); err != nil {
			t.Fatal(err)
		}
		if _, err := Save(ctx, pool, p, "test"); err != nil {
			t.Fatal(err)
		}
	}
	uboot("uboot-import-20261001T120000Z", t0, 100, "u-boot-v851s-nor.bin", "u-boot-gk7205v510-nand.bin")
	uboot("uboot-20261002T120000Z-1111111", t0.Add(24*time.Hour), 200, "u-boot-gk7205v510-nand.bin")
	uboot("uboot-20261003T120000Z-2222222", t0.Add(48*time.Hour), 300, "u-boot-gk7205v510-nand.bin")

	removed, err := Trim(ctx, pool, 1)
	if err != nil {
		t.Fatal(err)
	}
	if removed != 1 {
		t.Errorf("trim removed %d builds, want 1 (the superseded push)", removed)
	}
	idx, err := LoadIndex(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if a, ok := idx.Asset("u-boot-v851s-nor.bin"); !ok || a.Size != 100 {
		t.Errorf("another repository's binary aged out: %+v %v", a, ok)
	}
	if a, ok := idx.Asset("u-boot-gk7205v510-nand.bin"); !ok || a.Size != 300 {
		t.Errorf("the newest push is not the index's: %+v %v", a, ok)
	}
}

// import-uboot is a snapshot of `latest` as it is now: it wins over an
// earlier push of the same file, and a file the release no longer holds
// leaves the index.
func TestImportUBootSnapshotsLatest(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	t0 := time.Date(2026, 10, 1, 12, 0, 0, 0, time.UTC)
	if _, err := Save(ctx, pool, push(t, "nightly-20261001-a74b007", t0, "gk7205v200"), "test"); err != nil {
		t.Fatal(err)
	}
	other := strings.Repeat("c", 64)
	for _, b := range []struct {
		id    string
		at    time.Time
		files map[string]int64
	}{
		{"uboot-import-20261001T120000Z", t0, map[string]int64{"u-boot-v851s-nor.bin": 100, "u-boot-gone-nor.bin": 50}},
		{"uboot-20261003T120000Z-2222222", t0.Add(48 * time.Hour), map[string]int64{"u-boot-gk7205v510-nand.bin": 200}},
	} {
		p := &Payload{Schema: 1, Source: "uboot",
			Build: Build{ID: b.id, Release: "latest", SHA: strings.Repeat("b", 40), BuiltAt: b.at, PublishedAt: b.at}}
		for n, size := range b.files {
			p.Assets = append(p.Assets, Asset{Name: n, Size: size, SHA256: sum})
		}
		if _, err := Save(ctx, pool, p, "test"); err != nil {
			t.Fatal(err)
		}
	}

	// `latest`, published long before either build: the gk7205v510 binary
	// replaced on it without a push, the "gone" one deleted.
	gh := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/OpenIPC/firmware/releases/tags/latest":
			w.Write([]byte(`{"id": 7, "tag_name": "latest", "published_at": "2025-01-01T00:00:00Z"}`))
		case "/repos/OpenIPC/firmware/releases/7/assets":
			if r.URL.Query().Get("page") != "1" {
				w.Write([]byte(`[]`))
				return
			}
			w.Write([]byte(`[
				{"name": "u-boot-gk7205v510-nand.bin", "size": 300, "digest": "sha256:` + other + `"},
				{"name": "u-boot-v851s-nor.bin", "size": 100, "digest": "sha256:` + sum + `"},
				{"name": "openipc.gk7205v200-nor-lite.tgz", "size": 1, "digest": "sha256:` + sum + `"}]`))
		case "/repos/OpenIPC/firmware/commits/latest":
			w.Write([]byte(`{"sha": "` + strings.Repeat("d", 40) + `"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer gh.Close()
	h := &History{Pool: pool, Log: slog.New(slog.DiscardHandler), API: gh.URL, HTTP: gh.Client(),
		Now: func() time.Time { return t0.Add(72 * time.Hour) }}
	if err := h.ImportUBoot(ctx, "OpenIPC/firmware"); err != nil {
		t.Fatal(err)
	}

	idx, err := LoadIndex(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if a, ok := idx.Asset("u-boot-gk7205v510-nand.bin"); !ok || a.Size != 300 || a.SHA256() != other {
		t.Errorf("the replaced binary is still the pushed one: %+v %v", a, ok)
	}
	if a, ok := idx.Asset("u-boot-v851s-nor.bin"); !ok || a.Size != 100 {
		t.Errorf("an unchanged binary went missing: %+v %v", a, ok)
	}
	if a, ok := idx.Asset("u-boot-gone-nor.bin"); ok {
		t.Errorf("a binary deleted from latest is still offered: %+v", a)
	}
}

// Builder's generic builds of the FPV stacks enter the index as editions
// (#390): devices/common's openipc.<soc>-<storage>-<edition>.tgz as it is, a
// <soc>_<variant>_generic device under the edition's name with its own file
// remembered, each with the fit its size report gives. Device builds and
// builder's non-FPV variants stay out, and a name firmware publishes is
// firmware's.
func TestLoadIndexBuilderEditions(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	d1 := time.Date(2026, 10, 6, 21, 0, 0, 0, time.UTC)
	if _, err := Save(ctx, pool, push(t, "nightly-20261006-a74b007", d1, "ssc338q"), "test"); err != nil {
		t.Fatal(err)
	}
	sixteen, kernel, rootfs := 16, 1991, 7856
	report := func(board, variant string) *SizeReport {
		s := &SizeReport{Schema: 1, Board: board, Variant: variant, FlashMB: &sixteen}
		s.Headroom.Kernel.UsedKB, s.Headroom.Rootfs.UsedKB = &kernel, &rootfs
		return s
	}
	b := &Payload{Schema: 1, Source: "builder",
		Build: Build{ID: "nightly-20261006-31bbf17", Release: "nightly-20261006-31bbf17", SHA: strings.Repeat("b", 40),
			BuiltAt: d1.Add(time.Hour), PublishedAt: d1.Add(2 * time.Hour)}}
	for _, name := range []string{"openipc.ssc338q-nor-fpv.tgz", "ssc338q_rubyfpv_generic-nor.tgz",
		"ssc338q_fpv_caddx-fly-nor.tgz", "openipc.ssc338q-nor-lite.tgz", "openipc.gk7205v200-nor-lte.tgz"} {
		b.Assets = append(b.Assets, Asset{Name: name, Size: 10_000_000, SHA256: sum})
	}
	b.Platforms = []Platform{
		{Name: "ssc338q-fpv", Sizes: report("ssc338q", "fpv")},
		{Name: "ssc338q_rubyfpv_generic", Sizes: report("ssc338q", "rubyfpv")},
		{Name: "ssc338q_fpv_caddx-fly", Sizes: report("ssc338q", "fpv")},
	}
	if _, err := Save(ctx, pool, b, "test"); err != nil {
		t.Fatal(err)
	}

	idx, err := LoadIndex(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if idx.Build != "nightly-20261006-a74b007" {
		t.Errorf("the index is as of %s, a builder build", idx.Build)
	}
	if a, ok := idx.Asset("openipc.ssc338q-nor-fpv.tgz"); !ok || a.Repo != firmware.RepoBuilder || a.Upstream() != "openipc.ssc338q-nor-fpv.tgz" {
		t.Errorf("fpv: %+v %v", a, ok)
	}
	if a, ok := idx.Asset("openipc.ssc338q-nor-rubyfpv.tgz"); !ok || a.Repo != firmware.RepoBuilder ||
		a.Upstream() != "ssc338q_rubyfpv_generic-nor.tgz" || a.Release != "nightly-20261006-31bbf17" {
		t.Errorf("rubyfpv: %+v %v", a, ok)
	}
	if a, _ := idx.Asset("openipc.ssc338q-nor-lite.tgz"); a.Repo != "" || a.Release != "nightly-20261006-a74b007" {
		t.Errorf("firmware's lite lost to builder's: %+v", a)
	}
	for _, name := range []string{"ssc338q_fpv_caddx-fly-nor.tgz", "openipc.gk7205v200-nor-lte.tgz"} {
		if _, ok := idx.Asset(name); ok {
			t.Errorf("%s is in the index", name)
		}
	}
	if got := idx.Releases("ssc338q", "nor"); !slices.Equal(got, []string{"fpv", "lite", "rubyfpv"}) {
		t.Errorf("ssc338q editions %v", got)
	}
	for _, ed := range []string{"fpv", "rubyfpv"} {
		if f, ok := idx.Fit("ssc338q", ed); !ok || f.FlashMB != 16 || f.RootfsKB != 7856 {
			t.Errorf("%s fit %+v %v", ed, f, ok)
		}
	}
}

// A camera model's split package enters the index under its own name, with the
// flash its size report names; its plain package does not.
func TestLoadIndexBuilderDevices(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	d1 := time.Date(2026, 12, 26, 21, 0, 0, 0, time.UTC)
	if _, err := Save(ctx, pool, push(t, "nightly-20261226-a74b007", d1, "ak3918ev330"), "test"); err != nil {
		t.Fatal(err)
	}
	eight, kernel, rootfs := 8, 1740, 5024
	sizes := &SizeReport{Schema: 1, Board: "ak3918ev330", Variant: "lite", FlashMB: &eight}
	sizes.Headroom.Kernel.UsedKB, sizes.Headroom.Rootfs.UsedKB = &kernel, &rootfs
	b := &Payload{Schema: 1, Source: "builder",
		Build: Build{ID: "nightly-20261226-31bbf17", Release: "nightly-20261226-31bbf17", SHA: strings.Repeat("b", 40),
			BuiltAt: d1.Add(time.Hour), PublishedAt: d1.Add(2 * time.Hour)},
		Platforms: []Platform{{Name: "ak3918ev330_lite_rollei-ipc88", Sizes: sizes}}}
	for _, name := range []string{"ak3918ev330_lite_rollei-ipc88-nor.tgz", "ak3918ev330_lite_rollei-ipc88-nor-split.tgz"} {
		b.Assets = append(b.Assets, Asset{Name: name, Size: 7_000_000, SHA256: sum})
	}
	if _, err := Save(ctx, pool, b, "test"); err != nil {
		t.Fatal(err)
	}
	idx, err := LoadIndex(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	a, ok := idx.Asset("ak3918ev330_lite_rollei-ipc88-nor-split.tgz")
	if !ok || a.Repo != firmware.RepoBuilder || a.Release != "nightly-20261226-31bbf17" {
		t.Errorf("split package: %+v %v", a, ok)
	}
	if _, ok := idx.Asset("ak3918ev330_lite_rollei-ipc88-nor.tgz"); ok {
		t.Error("the plain package is in the index")
	}
	if f, ok := idx.DeviceFit("ak3918ev330_lite_rollei-ipc88"); !ok || f.FlashMB != 8 || f.RootfsKB != 5024 || f.Board != "ak3918ev330" {
		t.Errorf("fit %+v %v", f, ok)
	}
}

// A board that goes split-only stops publishing its plain NOR package; the
// index must stop offering the last one it kept. A board publishing both, an
// edition with no split package and a board whose build failed keep theirs.
func TestLoadIndexDropsPlainSupersededBySplit(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	d1 := time.Date(2026, 10, 21, 18, 0, 0, 0, time.UTC)
	build := func(id string, at time.Time, names ...string) *Payload {
		p := &Payload{Schema: 1, Source: "firmware",
			Build: Build{ID: id, Release: id, SHA: strings.Repeat("a", 40), BuiltAt: at, PublishedAt: at.Add(time.Hour)}}
		for _, n := range names {
			p.Assets = append(p.Assets, Asset{Name: n, Size: 7_000_000, SHA256: sum})
		}
		return p
	}
	old := build("nightly-20261021-57ae948", d1,
		"openipc.hi3516ev300-nor-lite.tgz", "openipc.hi3516ev300-nor-ultimate.tgz",
		"openipc.hi3516ev300-nor-neo.tgz", "openipc.gk7205v200-nor-lite.tgz",
		"openipc.hi3516cv300-nor-lite.tgz")
	cur := build("nightly-20261022-020f895", d1.Add(24*time.Hour),
		"openipc.hi3516ev300-nor-lite-split.tgz", "openipc.hi3516ev300-nor-ultimate-split.tgz",
		"openipc.hi3516ev300-nor-neo.tgz",
		"openipc.gk7205v200-nor-lite.tgz", "openipc.gk7205v200-nor-lite-split.tgz")
	for _, p := range []*Payload{old, cur} {
		if _, err := Save(ctx, pool, p, "test"); err != nil {
			t.Fatal(err)
		}
	}
	idx, err := LoadIndex(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"openipc.hi3516ev300-nor-lite.tgz", "openipc.hi3516ev300-nor-ultimate.tgz"} {
		if a, ok := idx.Asset(name); ok {
			t.Errorf("%s is still offered, from %s", name, a.Release)
		}
	}
	for name, release := range map[string]string{
		"openipc.hi3516ev300-nor-lite-split.tgz": "nightly-20261022-020f895",
		"openipc.hi3516ev300-nor-neo.tgz":        "nightly-20261022-020f895",
		"openipc.gk7205v200-nor-lite.tgz":        "nightly-20261022-020f895",
		"openipc.gk7205v200-nor-lite-split.tgz":  "nightly-20261022-020f895",
		// its build failed on the 22nd: the last good package stays
		"openipc.hi3516cv300-nor-lite.tgz": "nightly-20261021-57ae948",
	} {
		if a, ok := idx.Asset(name); !ok || a.Release != release {
			t.Errorf("%s: %+v %v, want it from %s", name, a, ok, release)
		}
	}
}

// A board that stops publishing an edition -- the glibc boards went
// ultimate-only -- loses it from the index once retiredAfter newer builds
// published the board without it, plain and split alike. Counted in builds,
// not time: a build four quiet days later that misses an edition once does
// not retire it, and neither does a board whose whole build failed.
func TestLoadIndexDropsRetiredEdition(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	d1 := time.Date(2026, 12, 1, 18, 0, 0, 0, time.UTC)
	build := func(id string, at time.Time, names ...string) *Payload {
		p := &Payload{Schema: 1, Source: "firmware",
			Build: Build{ID: id, Release: id, SHA: strings.Repeat("a", 40), BuiltAt: at, PublishedAt: at.Add(time.Hour)}}
		for _, n := range names {
			p.Assets = append(p.Assets, Asset{Name: n, Size: 7_000_000, SHA256: sum})
		}
		return p
	}
	save := func(p *Payload) *firmware.Index {
		t.Helper()
		if _, err := Save(ctx, pool, p, "test"); err != nil {
			t.Fatal(err)
		}
		idx, err := LoadIndex(ctx, pool)
		if err != nil {
			t.Fatal(err)
		}
		return idx
	}
	ultimateOnly := []string{
		"openipc.ssc338q-nor-ultimate-split.tgz", "openipc.ssc338q-nand-ultimate.tgz",
		"openipc.ssr621q-nor-ultimate-split.tgz",
	}
	save(build("nightly-20261201-aaaaaaa", d1,
		"openipc.ssc338q-nor-lite-split.tgz", "openipc.ssc338q-nand-lite.tgz",
		"openipc.ssc338q-nor-ultimate-split.tgz", "openipc.ssc338q-nand-ultimate.tgz",
		"openipc.ssr621q-nor-lite-split.tgz",
		"openipc.gk7205v200-nor-lite.tgz", "openipc.gk7205v200-nor-ultimate.tgz",
		"openipc.hi3516cv300-nor-lite.tgz", "openipc.hi3516cv300-nor-ultimate.tgz"))
	// Four quiet days later: lite is gone for good on ssc338q and ssr621q,
	// gk7205v200's lite fails this once, hi3516cv300 fails whole from here.
	idx := save(build("nightly-20261205-bbbbbbb", d1.Add(4*24*time.Hour),
		append(ultimateOnly, "openipc.gk7205v200-nor-ultimate.tgz")...))
	for _, name := range []string{"openipc.ssc338q-nor-lite-split.tgz", "openipc.ssr621q-nor-lite-split.tgz",
		"openipc.gk7205v200-nor-lite.tgz"} {
		if _, ok := idx.Asset(name); !ok {
			t.Errorf("%s dropped after one build without it", name)
		}
	}
	both := append(ultimateOnly, "openipc.gk7205v200-nor-lite.tgz", "openipc.gk7205v200-nor-ultimate.tgz")
	save(build("nightly-20261206-ccccccc", d1.Add(5*24*time.Hour), both...))
	idx = save(build("nightly-20261207-ddddddd", d1.Add(6*24*time.Hour), both...))
	for _, name := range []string{"openipc.ssc338q-nor-lite-split.tgz", "openipc.ssc338q-nand-lite.tgz",
		"openipc.ssr621q-nor-lite-split.tgz"} {
		if a, ok := idx.Asset(name); ok {
			t.Errorf("%s is still offered, from %s", name, a.Release)
		}
	}
	for name, release := range map[string]string{
		"openipc.ssc338q-nor-ultimate-split.tgz": "nightly-20261207-ddddddd",
		"openipc.ssr621q-nor-ultimate-split.tgz": "nightly-20261207-ddddddd",
		"openipc.gk7205v200-nor-lite.tgz":        "nightly-20261207-ddddddd",
		// failed whole since the 1st: every edition stays as it was
		"openipc.hi3516cv300-nor-lite.tgz":     "nightly-20261201-aaaaaaa",
		"openipc.hi3516cv300-nor-ultimate.tgz": "nightly-20261201-aaaaaaa",
	} {
		if a, ok := idx.Asset(name); !ok || a.Release != release {
			t.Errorf("%s: %+v %v, want it from %s", name, a, ok, release)
		}
	}
}

// Two builds with one timestamp rank by id, in LoadIndex's query and in the
// split check alike: the later id's split package replaces the earlier's
// plain one.
func TestLoadIndexSplitSupersedesOnTiedTimestamp(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	at := time.Date(2026, 10, 22, 18, 0, 0, 0, time.UTC)
	for id, name := range map[string]string{
		"nightly-20261022-aaaaaaa": "openipc.hi3518ev300-nor-lite.tgz",
		"nightly-20261022-bbbbbbb": "openipc.hi3518ev300-nor-lite-split.tgz",
	} {
		p := &Payload{Schema: 1, Source: "firmware",
			Build:  Build{ID: id, Release: id, SHA: strings.Repeat("a", 40), BuiltAt: at, PublishedAt: at.Add(time.Hour)},
			Assets: []Asset{{Name: name, Size: 7_000_000, SHA256: sum}}}
		if _, err := Save(ctx, pool, p, "test"); err != nil {
			t.Fatal(err)
		}
	}
	idx, err := LoadIndex(ctx, pool)
	if err != nil {
		t.Fatal(err)
	}
	if a, ok := idx.Asset("openipc.hi3518ev300-nor-lite.tgz"); ok {
		t.Errorf("plain lite still offered, from %s", a.Release)
	}
	if _, ok := idx.Asset("openipc.hi3518ev300-nor-lite-split.tgz"); !ok {
		t.Errorf("split lite missing")
	}
}

// A split package is offered like any other: firmware's, whose name the asset
// columns do not hold, and builder's.
func TestExplorerSplitDownloads(t *testing.T) {
	pool := dbtest.New(t)
	ctx := context.Background()
	day := time.Date(2026, 12, 26, 17, 39, 40, 0, time.UTC)
	sizes := func() *SizeReport { return readJSON[SizeReport](t, "testdata/sizes.gk7205v200-lite.json") }
	mux := http.NewServeMux()
	(&Explorer{DB: pool, Log: slog.New(slog.DiscardHandler),
		NORLimits: func(string) firmware.NORLimits { return firmware.NORLimits{FirmwareOffset: 0xC0000, KernelRead: 0x600000} }}).Routes(mux)
	for _, tc := range []struct{ source, id, platform, want, other string }{
		{"firmware", "nightly-20261226-69a0349", "gk7205v200-lite", "openipc.gk7205v200-nor-lite-split.tgz", "openipc.gk7205v200-nor-ultimate-split.tgz"},
		{"builder", "nightly-20261226-4ad23a3", "gk7205v200_lite_cam", "gk7205v200_lite_cam-nor-split.tgz", "gk7205v200_lite_cam-w-nor-split.tgz"},
	} {
		sum := strings.Repeat("a", 64)
		p := &Payload{Schema: 1, Source: tc.source,
			Build:     Build{ID: tc.id, Release: tc.id, SHA: strings.Repeat("b", 40), BuiltAt: day, PublishedAt: day},
			Assets:    []Asset{{Name: tc.want, Size: 7, SHA256: sum}, {Name: tc.other, Size: 8, SHA256: sum}},
			Platforms: []Platform{{Name: tc.platform, Sizes: sizes()}}}
		if _, err := Save(ctx, pool, p, "test"); err != nil {
			t.Fatal(err)
		}
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/explorer/"+tc.source+"/builds/"+tc.id+"/platforms/"+tc.platform, nil))
		var got struct {
			Downloads []download
			NOR       struct {
				Offset     int `json:"firmware_offset_kb"`
				KernelRead int `json:"kernel_read_kb"`
			}
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
			t.Fatalf("%s: %d %s", tc.source, rec.Code, rec.Body)
		}
		if len(got.Downloads) != 1 || got.Downloads[0].Name != tc.want || got.Downloads[0].Storage == nil || *got.Downloads[0].Storage != "nor" {
			t.Errorf("%s: downloads %+v", tc.source, got.Downloads)
		}
		if got.NOR.Offset != 768 || got.NOR.KernelRead != 6144 {
			t.Errorf("%s: NOR limits %+v", tc.source, got.NOR)
		}
	}
}
