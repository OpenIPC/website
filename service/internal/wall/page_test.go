package wall_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OpenIPC/website/service/internal/db/dbtest"
	"github.com/OpenIPC/website/service/internal/snapshots"
	"github.com/OpenIPC/website/service/internal/wall"
)

// cameraShell is the bundle's camera shell cut down to the contract;
// wall-shell.build.test.ts holds the built one to the same strings.
const cameraShell = `<html lang="LANG"><title>__OPENIPC_CAMERA_HARDWARE__ · Open Wall - OpenIPC</title>
<meta property="og:title" content="__OPENIPC_CAMERA_HARDWARE__ · Open Wall - OpenIPC">
<meta property="og:url" content="https://openipc.org/open-wall/camera/openipc-shell-camera-id">
<a hreflang="ru" href="/ru/open-wall/camera/openipc-shell-camera-id">`

func bundle(t *testing.T, shell string) string {
	root := t.TempDir()
	for _, l := range []string{"", "ru", "zh"} {
		dir := filepath.Join(root, l, "_shell", "camera")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(strings.Replace(shell, "LANG", l, 1)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestACamerasPageNamesItsHardware(t *testing.T) {
	store := &snapshots.Store{DB: dbtest.New(t), TokenKey: "secret"}
	camera := func(mac, soc, sensor string) string {
		id := seed(t, store, mac, 60, &soc)
		if _, err := store.DB.Exec(context.Background(), `UPDATE snapshots SET sensor = $2 WHERE public_id = $1`, id, sensor); err != nil {
			t.Fatal(err)
		}
		return "/open-wall/camera/" + store.CameraToken(mac)
	}
	serve := func(root string) *http.ServeMux {
		mux := http.NewServeMux()
		for k, h := range (&wall.Pages{Store: store, StaticRoot: root, Log: slog.New(slog.NewTextHandler(io.Discard, nil)),
			SoC: func(slug string) (string, bool) { return "Hi3516EV300", slug == "hi3516ev300" }}).Handlers() {
			mux.HandleFunc(k, h)
		}
		return mux
	}
	mux := serve(bundle(t, cameraShell))

	path := camera("aa:bb:cc:00:00:01", "hi3516ev300", "imx335")
	rec := get(t, mux, path)
	body := rec.Body.String()
	if rec.Code != 200 || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	for _, want := range []string{
		`<title>Hi3516EV300 + IMX335 · Open Wall - OpenIPC</title>`,
		`<meta property="og:title" content="Hi3516EV300 + IMX335 · Open Wall - OpenIPC">`,
		`content="https://openipc.org` + path + `"`, `href="/ru` + path + `"`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("no %s in\n%s", want, body)
		}
	}
	if strings.Contains(body, "openipc-shell-camera-id") || strings.Contains(body, "__OPENIPC") {
		t.Errorf("a token is left in the page:\n%s", body)
	}
	if rec.Header().Get("Set-Cookie") != "" || rec.Header().Get("Cache-Control") != "public, max-age=0, must-revalidate" {
		t.Errorf("headers %v", rec.Header())
	}
	if ru := get(t, mux, "/ru"+path); ru.Code != 200 || !strings.Contains(ru.Body.String(), `lang="ru"`) {
		t.Errorf("ru: %d %s", ru.Code, ru.Body)
	}
	again := httptest.NewRequest("GET", path, nil)
	again.Header.Set("If-None-Match", rec.Header().Get("ETag"))
	revisit := httptest.NewRecorder()
	mux.ServeHTTP(revisit, again)
	if revisit.Code != http.StatusNotModified {
		t.Errorf("revisit: %d", revisit.Code)
	}

	// A chip the catalogue lacks is written as the page itself writes it.
	if b := get(t, mux, camera("aa:bb:cc:00:00:02", "xm530", "jxf37")).Body.String(); !strings.Contains(b, "<title>XM530 + JXF37 ·") {
		t.Errorf("an unlisted chip: %s", b)
	}
	// Anyone can upload as a camera, and these fields are whatever it says:
	// a preview under this site's name repeats a part number and nothing else.
	if b := get(t, mux, camera("aa:bb:cc:00:00:03", "Buy now at evil.example", "imx307")).Body.String(); !strings.Contains(b, "<title>IMX307 ·") || strings.Contains(strings.ToLower(b), "evil") {
		t.Errorf("a made-up chip: %s", b)
	}

	// What cannot be filled is a 404, which nginx turns into the wall's shell.
	nameless := camera("aa:bb:cc:00:00:04", `"><script>`, "")
	for name, p := range map[string]string{
		"a camera naming no hardware": nameless, "no such camera": "/open-wall/camera/0123456789abcdef",
		"a malformed token":           "/open-wall/camera/xyz",
		"the retired per-camera JPEG": path + ".jpg", "a language the site has not": "/de" + path,
	} {
		if rec := get(t, mux, p); rec.Code != 404 {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	if rec := get(t, serve(t.TempDir()), path); rec.Code != 404 {
		t.Errorf("a bundle without the shell: %d", rec.Code)
	}
	if rec := get(t, serve(bundle(t, "<html>no tokens")), path); rec.Code != 404 {
		t.Errorf("a shell without the tokens: %d", rec.Code)
	}
}
