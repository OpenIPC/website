package wallstars_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/OpenIPC/website/service/internal/snapshots"
	"github.com/OpenIPC/website/service/internal/wallstars"
)

// A member's text and board are on their camera's page until they unlink it,
// and off it while a maintainer hides them, however it is linked again.
func TestAbout(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.member("m-alice00000", "Alice")
	r.member("m-bob0000000", "Bob")
	key := r.camera(macN("20", 1), 10, 10, "gk7205v300", "imx335", "Roof")
	r.link(macN("20", 1), "m-alice00000", 0)
	r.exec(`INSERT INTO board_manufacturers (id, name) VALUES ('acme', 'Acme')`)
	r.exec(`INSERT INTO board_models (id, manufacturer_id, model) VALUES ('acme-b1', 'acme', 'B1')`)
	token := r.snaps.CameraToken(macN("20", 1))
	page := func() *wallstars.About {
		t.Helper()
		a, err := r.store.AboutOf(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}

	if a := page(); a != nil {
		t.Errorf("nothing was said, and the page has %+v", a)
	}
	if ok, err := r.store.SetAbout(ctx, "m-bob0000000", token, "mine", ""); ok || err != nil {
		t.Errorf("another member described it: %v %v", ok, err)
	}
	if ok, err := r.store.SetAbout(ctx, "m-alice00000", token, "  PTZ, 4 mm\r\n\r\n\r\n\r\nsee https://openipc.org/cameras.\u202e\x07 ", "acme-b1"); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if a := page(); a == nil || a.Text != "PTZ, 4 mm\n\nsee https://openipc.org/cameras." || a.Board == nil || *a.Board != (wallstars.Board{ID: "acme-b1", Name: "Acme B1"}) {
		t.Errorf("the page has %+v", a)
	}
	if cams, _ := r.store.Cameras(ctx, "m-alice00000", r.now); cams[0].About.Text == "" || cams[0].About.Board == nil || cams[0].AboutHidden != "" {
		t.Errorf("/club has %+v", cams[0])
	}
	on := func() []string {
		t.Helper()
		tokens, err := r.store.OnBoard(ctx, "acme-b1", 24)
		if err != nil {
			t.Fatal(err)
		}
		return tokens
	}
	if got := on(); len(got) != 1 || got[0] != token {
		t.Errorf("the board's cameras: %v", got)
	}
	r.exec(`UPDATE board_models SET model = 'XM-EN-243' WHERE id = 'acme-b1'`)
	if a := page(); a.Board.Name != "Acme" {
		t.Errorf("a made-up code is shown as %q", a.Board.Name)
	}
	r.store.HideAbout(ctx, token, "x")
	if got := on(); len(got) != 0 {
		t.Errorf("a hidden camera is on its board's page: %v", got)
	}
	r.store.HideAbout(ctx, token, "")
	if _, err := r.store.SetAbout(ctx, "m-alice00000", token, "x", "no-such"); !errors.Is(err, wallstars.ErrAboutBoard) {
		t.Errorf("a board nobody has: %v", err)
	}
	if _, err := r.store.SetAbout(ctx, "m-alice00000", token, strings.Repeat("ж", 1001), ""); !errors.Is(err, wallstars.ErrAboutTooLong) {
		t.Errorf("1001 characters: %v", err)
	}
	if ok, err := r.store.SetAbout(ctx, "m-alice00000", token, strings.Repeat("ж", 1000), "acme-b1"); !ok || err != nil {
		t.Errorf("1000 characters: %v %v", ok, err)
	}

	// The board leaves the catalogue; the text stays.
	r.exec(`DELETE FROM board_models WHERE id = 'acme-b1'`)
	if got := on(); len(got) != 0 {
		t.Errorf("a removed board has cameras: %v", got)
	}
	if a := page(); a == nil || a.Board != nil {
		t.Errorf("without its board: %+v", a)
	}

	if err := r.store.HideAbout(ctx, token, "an address"); err != nil {
		t.Fatal(err)
	}
	if page() != nil {
		t.Error("a hidden text is on the page")
	}
	if cams, _ := r.store.Cameras(ctx, "m-alice00000", r.now); cams[0].AboutHidden != "an address" {
		t.Errorf("its owner is not told: %+v", cams[0])
	}
	r.store.Unlink(ctx, "m-alice00000", token)
	r.link(macN("20", 1), "m-alice00000", 0)
	if cams, _ := r.store.Cameras(ctx, "m-alice00000", r.now); cams[0].About.Text != "" {
		t.Error("the text outlived the link")
	}
	r.store.SetAbout(ctx, "m-alice00000", token, "again", "")
	if page() != nil {
		t.Error("linking it again put a hidden text back")
	}
	r.store.HideAbout(ctx, token, "")
	if page() == nil {
		t.Error("a text shown again is not on the page")
	}
	r.exec(`INSERT INTO wall_revoked (mac_key, reason) VALUES ($1, 'faked')`, snapshots.MACKey(macN("20", 1)))
	if page() != nil {
		t.Error("a faked camera still has its text")
	}
}
