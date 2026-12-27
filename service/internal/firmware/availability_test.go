package firmware

import (
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// The feed's socs map for the whole catalogue, byte for byte, against the
// fixture index (testdata/availability.json, the reference answer).
func TestAvailabilityMatchesReference(t *testing.T) {
	cat := loadCatalogue(t)
	raw, err := os.ReadFile("testdata/release-index.json")
	if err != nil {
		t.Fatal(err)
	}
	idx, err := ParseIndex(raw)
	if err != nil {
		t.Fatal(err)
	}
	golden, err := os.ReadFile("testdata/availability.json")
	if err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 9, 26, 10, 32, 5, 0, time.UTC)
	got := string(availabilityJSON(AvailabilityMap(cat, idx), FPVMap(cat, idx), at))
	want := `{"generated_at":"2026-09-26T10:32:05Z","socs":` + strings.TrimSpace(string(golden)) + `,"fpv":{}}`
	if got != want {
		t.Fatalf("availability differs from the reference:\n got %.300s\nwant %.300s", got, want)
	}
}

func TestAvailabilityAddress(t *testing.T) {
	raw, _ := os.ReadFile("testdata/release-index.json")
	idx, err := ParseIndex(raw)
	if err != nil {
		t.Fatal(err)
	}
	h := &AvailabilityHandler{Catalogue: loadCatalogue(t), Index: Fixed{Index: idx},
		Now: func() time.Time { return time.Unix(1790000000, 0) }}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", "/api/v1/hardware/availability.json", nil))
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "application/json; charset=utf-8" ||
		rec.Header().Get("Set-Cookie") != "" || rec.Header().Get("Cache-Control") == "" {
		t.Fatalf("%d %v", rec.Code, rec.Header())
	}
	if !strings.HasPrefix(rec.Body.String(), `{"generated_at":"2026-09-21T14:13:20Z","socs":{"ak3910":"firmware_only",`) {
		t.Errorf("body %.120s", rec.Body.String())
	}
}

// Without an index, nothing is wizard: the wizard answers 503 without the
// same index, so the feed may offer firmware it assumes published, never a
// guide. A bootloader the catalogue names changes nothing here.
func TestAvailabilityWithoutIndex(t *testing.T) {
	cat := loadCatalogue(t)
	for urlname, want := range map[string]string{
		"v831":        "firmware_only", // a firmware file, no bootloader
		"ak3918av100": "firmware_only",
		"hi3516ev300": "firmware_only", // both
		"ak3918ev200": "firmware_only",
		"ssc323":      "none", // neither
	} {
		soc := cat.SoC(urlname)
		if soc == nil {
			t.Fatalf("%s: not in the catalogue", urlname)
		}
		if got := Availability(soc, nil); got != want {
			t.Errorf("%s: %q without an index, want %q", urlname, got, want)
		}
	}
}
