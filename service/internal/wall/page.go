package wall

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/OpenIPC/website/service/internal/httpx"
	"github.com/OpenIPC/website/service/internal/snapshots"
)

// Pages answers a camera's own page, /open-wall/camera/{token} (and /ru/,
// /zh/): the bundle's shell with the camera's chip and sensor in its title,
// so a link to it shared in a chat says which camera it is (#681). The page's
// content is the island's, over the JSON and the socket, as it always was.
//
// Camera links only, never a snapshot's: /snapshots/{id} is fetched tens of
// thousands of times a day by a harvester that takes HTML, and its shell
// tells it nothing.
//
// Anything this cannot fill -- a camera with nothing on the wall, one that
// names no hardware, a bundle without the shell -- is a 404 here, and nginx
// answers it, like any failure of this process, with the wall's own static
// shell, which is what every camera's page was.
type Pages struct {
	Store interface {
		ByCameraToken(ctx context.Context, token string) (*snapshots.Snapshot, error)
	}
	Log *slog.Logger
	// StaticRoot is the static bundle being served, read on every request: an
	// install or a rollback flips it without telling this process.
	StaticRoot string
	// SoC is a chip's name as the catalogue writes it; ok is false for one
	// the catalogue does not have.
	SoC func(slug string) (name string, ok bool)
}

// The shell's contract, which frontend/apps/site/src/lib/wall-shell.ts names too.
const (
	shellIDToken       = "openipc-shell-camera-id"
	shellHardwareToken = "__OPENIPC_CAMERA_HARDWARE__"
)

// part is what a chip or a sensor is called. A camera says what it likes in
// these fields and anyone can upload as one, so a preview under this site's
// name repeats only what reads as a part number: no spaces, no dots, no
// address.
var part = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{1,23}$`)

func (p *Pages) Handlers() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /open-wall/camera/{token}":          p.camera,
		"GET /{locale}/open-wall/camera/{token}": p.camera,
	}
}

func (p *Pages) camera(w http.ResponseWriter, r *http.Request) {
	locale, token := r.PathValue("locale"), r.PathValue("token")
	if (locale != "" && locale != "ru" && locale != "zh") || !cameraToken.MatchString(token) {
		http.NotFound(w, r)
		return
	}
	s, err := p.Store.ByCameraToken(r.Context(), token)
	if err != nil {
		p.Log.Error("wall: camera page", "err", err)
		http.Error(w, "try again", http.StatusInternalServerError)
		return
	}
	if s == nil {
		http.NotFound(w, r)
		return
	}
	hardware := p.hardware(s)
	if hardware == "" {
		http.NotFound(w, r)
		return
	}
	shell, err := p.shell(locale)
	if err != nil {
		p.Log.Warn("wall: no camera shell, the wall's own instead", "err", err)
		http.NotFound(w, r)
		return
	}
	body := []byte(strings.NewReplacer(shellIDToken, token, shellHardwareToken, html.EscapeString(hardware)).Replace(shell))
	sum := sha256.Sum256(body)
	etag := `"` + hex.EncodeToString(sum[:12]) + `"`
	h := w.Header()
	h.Set("ETag", etag)
	// As the bundle's pages: kept, but never used without asking.
	h.Set("Cache-Control", "public, max-age=0, must-revalidate")
	if httpx.Revisited(r, etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	h.Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(body)
}

// hardware is "Hi3516EV300 + IMX335", either half alone, or nothing.
func (p *Pages) hardware(s *snapshots.Snapshot) string {
	var parts []string
	if s.SoC != nil && part.MatchString(*s.SoC) {
		name := strings.ToUpper(*s.SoC)
		if p.SoC != nil {
			if n, ok := p.SoC(strings.ToLower(*s.SoC)); ok {
				name = n
			}
		}
		parts = append(parts, name)
	}
	if s.Sensor != nil && part.MatchString(*s.Sensor) {
		parts = append(parts, strings.ToUpper(*s.Sensor))
	}
	return strings.Join(parts, " + ")
}

func (p *Pages) shell(locale string) (string, error) {
	path := filepath.Join(p.StaticRoot, locale, "_shell", "camera", "index.html")
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	s := string(b)
	if !strings.Contains(s, shellIDToken) || !strings.Contains(s, shellHardwareToken) {
		return "", fmt.Errorf("%s: %w", path, errNoTokens)
	}
	return s, nil
}

var errNoTokens = errors.New("does not hold the camera page's tokens")
