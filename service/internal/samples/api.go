package samples

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/OpenIPC/website/service/internal/snapshots"
)

// API is what cameras call. The members' addresses are the
// club's (internal/club), under its cookie.
type API struct {
	Store *Store
	Log   *slog.Logger
}

func (a *API) Handlers() map[string]http.Handler {
	return map[string]http.Handler{
		"POST /api/v1/samples/enrol": a.Store.counting("enrol", a.enrol),
		"POST /api/v1/samples":       a.Store.counting("upload", a.upload),
	}
}

var macRe = regexp.MustCompile(`^[0-9a-f]{2}([:-]?[0-9a-f]{2}){5}$`)

// enrol is POST /api/v1/samples/enrol, from the camera: a form with code (a
// member's data-xxxx-xxxx from /club), and optionally mac and name. It
// answers {"camera": "k-...", "token": "..."}: the token is what the camera
// sends samples with, and is never shown again.
func (a *API) enrol(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := r.ParseForm(); err != nil {
		a.refuse(w, http.StatusBadRequest, "send a form with code, and optionally mac and name")
		return
	}
	code := strings.ToLower(strings.TrimSpace(r.PostForm.Get("code")))
	mac := strings.ToLower(strings.TrimSpace(r.PostForm.Get("mac")))
	name := strings.TrimSpace(r.PostForm.Get("name"))
	macKey := ""
	if mac != "" {
		if !macRe.MatchString(mac) {
			a.refuse(w, http.StatusBadRequest, "mac: six pairs of hex digits, aa:bb:cc:dd:ee:ff")
			return
		}
		macKey = snapshots.MACKey(mac)
	}
	if len([]rune(name)) > 100 {
		a.refuse(w, http.StatusBadRequest, "name: at most 100 characters")
		return
	}
	id, token, err := a.Store.Enrol(r.Context(), code, macKey, name)
	switch {
	case errors.Is(err, ErrBadCode):
		a.refuse(w, http.StatusForbidden, err.Error())
		return
	case errors.Is(err, ErrTooManyCams):
		a.refuse(w, http.StatusConflict, err.Error())
		return
	case err != nil:
		a.fail(w, "enrolling", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"camera": id, "token": token})
}

// upload is POST /api/v1/samples with "Authorization: Bearer <token>": a
// multipart body with the part sample (sample.json), frame (frame.jpg) if
// it names one, and a part region per regions/<n>.jpg it names, each with
// that name as its filename.
func (a *API) upload(w http.ResponseWriter, r *http.Request) {
	started := time.Now()
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		a.refuse(w, http.StatusUnauthorized, "send the camera's token: Authorization: Bearer <token>")
		return
	}
	camera, member, err := a.Store.Camera(r.Context(), strings.TrimSpace(token))
	if errors.Is(err, ErrNoCamera) {
		a.refuse(w, http.StatusUnauthorized, err.Error())
		return
	}
	if err != nil {
		a.fail(w, "the camera", err)
		return
	}
	doc, parts, status, err := read(r)
	if err != nil {
		a.refuse(w, status, err.Error())
		return
	}
	names := map[string]bool{}
	for _, p := range parts {
		names[p.Name] = true
	}
	d, err := Parse(doc, names)
	if err != nil {
		a.refuse(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	if len(d.Dropped) > 0 {
		kept := parts[:0]
		for _, p := range parts {
			if !d.Dropped[p.Name] {
				kept = append(kept, p)
			}
		}
		parts = kept
	}
	id, err := a.Store.Insert(r.Context(), camera, member, d, parts, started)
	if errors.Is(err, ErrNoCamera) {
		a.refuse(w, http.StatusUnauthorized, err.Error())
		return
	}
	if errors.Is(err, ErrQuota) {
		w.Header().Set("Retry-After", "3600")
		a.refuse(w, http.StatusTooManyRequests, err.Error())
		return
	}
	if errors.Is(err, ErrFull) {
		w.Header().Set("Retry-After", "3600")
		a.refuse(w, http.StatusServiceUnavailable, err.Error())
		return
	}
	if err != nil {
		a.fail(w, "the sample", err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"id": id})
}

func isJPEG(b []byte) bool { return len(b) > 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF }

func read(r *http.Request) ([]byte, []Part, int, error) {
	r.Body = http.MaxBytesReader(nil, r.Body, MaxSample)
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct != "multipart/form-data" {
		return nil, nil, http.StatusUnsupportedMediaType, errors.New("send multipart/form-data: sample, frame, region")
	}
	mr, err := r.MultipartReader()
	if err != nil {
		return nil, nil, http.StatusBadRequest, err
	}
	var doc []byte
	var parts []Part
	regions := 0
	for {
		p, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				return nil, nil, http.StatusRequestEntityTooLarge, fmt.Errorf("a sample is at most %d bytes", MaxSample)
			}
			return nil, nil, http.StatusBadRequest, err
		}
		var name string
		var max int64
		switch p.FormName() {
		case "sample":
			max = MaxDoc
		case "frame":
			name, max = "frame.jpg", MaxFrame
		case "region":
			name, max = rawFilename(p.Header.Get("Content-Disposition")), MaxRegion
			if !fileRe.MatchString(name) || name == "frame.jpg" {
				return nil, nil, http.StatusBadRequest, errors.New("region: its filename is its name in sample.json, regions/<n>.jpg")
			}
			if regions >= MaxRegions {
				return nil, nil, http.StatusBadRequest, fmt.Errorf("at most %d regions", MaxRegions)
			}
			regions++
		default:
			continue
		}
		b, err := io.ReadAll(io.LimitReader(p, max+1))
		if err != nil {
			var tooBig *http.MaxBytesError
			if errors.As(err, &tooBig) {
				return nil, nil, http.StatusRequestEntityTooLarge, fmt.Errorf("a sample is at most %d bytes", MaxSample)
			}
			return nil, nil, http.StatusBadRequest, err
		}
		if int64(len(b)) > max {
			return nil, nil, http.StatusRequestEntityTooLarge, fmt.Errorf("%s: at most %d bytes", p.FormName(), max)
		}
		if name == "" {
			doc = b
			continue
		}
		if !isJPEG(b) {
			return nil, nil, http.StatusUnsupportedMediaType, fmt.Errorf("%s: a JPEG", name)
		}
		for _, q := range parts {
			if q.Name == name {
				return nil, nil, http.StatusBadRequest, fmt.Errorf("%s sent twice", name)
			}
		}
		parts = append(parts, Part{Name: name, Data: b})
	}
	if len(doc) == 0 {
		return nil, nil, http.StatusBadRequest, errors.New("no sample: send sample.json as the part sample")
	}
	return doc, parts, 0, nil
}

// rawFilename is a part's filename as sent: Part.FileName keeps only its
// last element, and a region's name is regions/<n>.jpg.
func rawFilename(cd string) string {
	_, params, err := mime.ParseMediaType(cd)
	if err != nil {
		return ""
	}
	return params["filename"]
}

func (a *API) refuse(w http.ResponseWriter, status int, reason string) {
	writeJSON(w, status, map[string]string{"error": reason})
}

func (a *API) fail(w http.ResponseWriter, what string, err error) {
	if a.Log != nil {
		a.Log.Error("samples: "+what, "err", err)
	}
	writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "something failed on the site; try again later"})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}
