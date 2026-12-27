package boards

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/OpenIPC/website/service/internal/vendorfw"
)

// donor is a snapshot in the shape tools/board-donors writes.
func donor(t *testing.T, id string, models ...map[string]any) fstest.MapFS {
	t.Helper()
	m, err := json.Marshal(map[string]any{
		"source": map[string]string{"id": id, "name": id, "url": "https://" + id + ".example", "note": "test donor", "ref": "snap-1"},
		"models": models,
	})
	if err != nil {
		t.Fatal(err)
	}
	return fstest.MapFS{"manifest.json": {Data: m}, "files/a.jpg": {Data: jpg(400, 300)}, "files/doc.pdf": {Data: []byte("%PDF board manual")}}
}

func model(maker, code string, extra map[string]any) map[string]any {
	m := map[string]any{
		"maker": maker, "code": code, "soc_label": "Hi3516Cv300", "sensor": "IMX291",
		"texts":    map[string]map[string]string{"en": {"name": code + " module", "description": "In English."}, "ru": {"description": "По-русски."}},
		"original": []string{"ru"}, "translated_from": "ru",
		"specs": map[string][][2]string{"en": {{"Sensor", "IMX291"}}},
		"tags":  []string{"discontinued"},
		"files": []map[string]string{{"kind": "photo_other", "name": "front.jpg", "path": "files/a.jpg"}, {"kind": "document", "name": "manual.pdf", "path": "files/doc.pdf"}},
	}
	for k, v := range extra {
		m[k] = v
	}
	return m
}

func count(t *testing.T, pool *pgxpool.Pool, sql string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), sql, args...).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// The catalogue after the OpenHisiIpCam archive, then two donors: one prints
// an existing code with other separators, one names a board only a person
// could match, one brings a new board, and both describe the same new board.
func withDonors(t *testing.T) (*pgxpool.Pool, *Importer, []fstest.MapFS) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported,
		ExtraAliases: []Alias{{Maker: "xiongmai", Code: "IPG-53H20PL-S", Is: "53H20-S"}}}
	ctx := context.Background()
	a := donor(t, "cctvsp",
		model("jvt", "s290h16xf s291h16xf", nil),
		model("xiongmai", "IPG-53H20PL-S", nil),
		model("xiongmai", "IVG-85HF20PYA-S", map[string]any{"links": []map[string]string{
			{"kind": "successor", "label": "IVG-85HF20PY-S", "code": "IVG-85HF20PY-S"},
			{"kind": "stock_firmware", "label": "000559A7.1 IPC_HI3516EV200_50H20AI_S38", "url": "https://github.com/OpenIPC/xmupdates/releases/download/firmware-archive/x.zip"}}}),
		model("xiongmai", "IVG-85HF20PY-S", nil),
	)
	if n, err := im.FromSnapshot(ctx, a); err != nil || n != 2 {
		t.Fatalf("cctvsp: created %d (%v), want 2 new models", n, err)
	}
	b := donor(t, "xiongmai", model("xiongmai", "ivg_85hf20pya_s", map[string]any{"category": "IP Camera Module",
		"texts": map[string]map[string]string{"en": {"name": "Starlight module"}, "zh": {"name": "星光模组"}}, "original": []string{"en", "zh"}}))
	if n, err := im.FromSnapshot(ctx, b); err != nil || n != 0 {
		t.Fatalf("xiongmai: created %d (%v), want 0: its board is cctvsp's", n, err)
	}
	return pool, im, []fstest.MapFS{a, b}
}

func TestACodeInAnotherSpellingIsTheSameModel(t *testing.T) {
	pool, _, _ := withDonors(t)
	if n := count(t, pool, `SELECT count(*) FROM board_models WHERE manufacturer_id = 'jvt' AND model ILIKE 's290h16xf%'`); n != 1 {
		t.Fatalf("%d JVT S290H16XF models", n)
	}
	units := count(t, pool, `SELECT count(*) FROM board_units WHERE model_id = 'jvt-s290h16xf-s291h16xf'`)
	if units != 2 {
		t.Errorf("%d units on the JVT board, want the archive's and cctvsp's", units)
	}
}

func TestAReviewedDecisionMergesWhatNoRuleWould(t *testing.T) {
	pool, _, _ := withDonors(t)
	// Its own code and the donor's spelling, which the decision made its.
	if n := count(t, pool, `SELECT count(*) FROM board_model_aliases WHERE model_id = 'xiongmai-53h20-s'`); n != 2 {
		t.Errorf("%d aliases of xiongmai-53h20-s, want 53H20-S and IPG-53H20PL-S", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_models WHERE model ILIKE '%53H20PL%'`); n != 0 {
		t.Errorf("IPG-53H20PL-S became a model of its own")
	}
	if n := count(t, pool, `SELECT count(*) FROM board_units WHERE model_id = 'xiongmai-53h20-s' AND source = 'cctvsp'`); n != 1 {
		t.Errorf("cctvsp's photos are not on 53h20-s")
	}
}

func TestTwoDonorsDescribingOneBoardMakeOneModel(t *testing.T) {
	pool, _, _ := withDonors(t)
	if n := count(t, pool, `SELECT count(*) FROM board_models WHERE id LIKE 'xiongmai-ivg-85hf20pya-s%'`); n != 1 {
		t.Fatalf("%d models for IVG-85HF20PYA-S", n)
	}
	id := "xiongmai-ivg-85hf20pya-s"
	if n := count(t, pool, `SELECT count(DISTINCT source) FROM board_model_texts WHERE model_id = $1`, id); n != 2 {
		t.Errorf("texts from %d sources", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_model_aliases WHERE model_id = $1`, id); n != 1 {
		t.Errorf("%d aliases; both spellings normalise to one", n)
	}
	var cat string
	_ = pool.QueryRow(context.Background(), `SELECT coalesce(category, '') FROM board_models WHERE id = $1`, id).Scan(&cat)
	if cat != "IP Camera Module" {
		t.Errorf("category %q: the second source fills what the first left empty", cat)
	}
	var target string
	_ = pool.QueryRow(context.Background(), `SELECT coalesce(target_model_id, '') FROM board_links WHERE model_id = $1 AND kind = 'successor'`, id).Scan(&target)
	if target != "xiongmai-ivg-85hf20py-s" {
		t.Errorf("successor resolves to %q", target)
	}
	var from string
	_ = pool.QueryRow(context.Background(), `SELECT coalesce(translated_from, 'original') FROM board_model_texts WHERE model_id = $1 AND source = 'cctvsp' AND locale = 'en' AND field = 'description'`, id).Scan(&from)
	if from != "ru" {
		t.Errorf("the English description is marked %q, want translated from ru", from)
	}
}

func TestNoTwoModelsShareACodeAndReimportsAddNothing(t *testing.T) {
	pool, im, snaps := withDonors(t)
	before := map[string]int{}
	for _, tbl := range []string{"board_models", "board_units", "board_artifacts", "board_model_texts", "board_model_specs", "board_model_tags", "board_links", "board_model_aliases"} {
		before[tbl] = count(t, pool, `SELECT count(*) FROM `+tbl)
	}
	for _, fsys := range snaps {
		if n, err := im.FromSnapshot(context.Background(), fsys); err != nil || n != 0 {
			t.Fatalf("again: created %d (%v)", n, err)
		}
	}
	for tbl, n := range before {
		if got := count(t, pool, `SELECT count(*) FROM `+tbl); got != n {
			t.Errorf("%s: %d rows, %d before the re-import", tbl, got, n)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM (SELECT maker_id, code_norm FROM board_model_aliases GROUP BY 1, 2 HAVING count(DISTINCT model_id) > 1) x`); n != 0 {
		t.Errorf("%d codes name more than one model", n)
	}
	// And the API draws each model once.
	tree, err := Tree(context.Background(), pool, "en", "")
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, m := range tree["manufacturers"].([]*makerJSON) {
		for _, mo := range m.Models {
			if seen[mo.ID] {
				t.Errorf("model %s appears twice", mo.ID)
			}
			seen[mo.ID] = true
		}
	}
}

func TestACodeAlreadyTakenByAnotherModelIsRefused(t *testing.T) {
	pool, im, _ := withDonors(t)
	// A decision that points a code another model owns at a different model.
	im.ExtraAliases = append(im.ExtraAliases, Alias{Maker: "xiongmai", Code: "IVG-85HF20PY-S", Is: "BLK16CV-S"})
	_, err := im.FromSnapshot(context.Background(), donor(t, "cctvsp", model("xiongmai", "IVG-85HF20PY-S", nil)))
	_ = pool
	if err == nil || !strings.Contains(err.Error(), "already belongs to") {
		t.Errorf("err = %v", err)
	}
}

func TestNormCodeIsTheMigrationsNormalisation(t *testing.T) {
	for in, want := range map[string]string{"ipg-hp203ny-a": "IPG-HP203NY-A", " S290H16XF/S291H16XF ": "S290H16XF-S291H16XF",
		"ivg_85hf20pya_s": "IVG-85HF20PYA-S", "HI3559ADMEB VER C": "HI3559ADMEB-VER-C", "a..b": "A-B"} {
		if got := NormCode(in); got != want {
			t.Errorf("NormCode(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestASensorNoMakerHasIsThePartItsBoardsCarry(t *testing.T) {
	for in, want := range map[string]string{"GC5063": "GC5603", "gc5063 ": "GC5603", "GC5603": "GC5603", "IMX335": "IMX335", "": ""} {
		if got := unitSensor(in); got != want {
			t.Errorf("unitSensor(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTheDetailSpeaksTheReadersLanguageAndFallsBackToEnglish(t *testing.T) {
	pool, _, _ := withDonors(t)
	pick := func(locale, source string) *aboutJSON {
		d, err := ModelDetail(context.Background(), pool, "xiongmai-ivg-85hf20pya-s", locale)
		if err != nil {
			t.Fatal(err)
		}
		if tags := d["tags"].([]string); len(tags) != 1 || tags[0] != "discontinued" || len(d["links"].([]linkJSON)) != 2 {
			t.Errorf("tags %v, %d links", tags, len(d["links"].([]linkJSON)))
		}
		for _, a := range d["about"].([]*aboutJSON) {
			if a.Source == source {
				return a
			}
		}
		t.Fatalf("no %s text for the model in %s", source, locale)
		return nil
	}
	if a := pick("ru", "cctvsp"); a.Locale != "ru" || a.Description == nil || *a.Description != "По-русски." || a.TranslatedFrom != nil {
		t.Errorf("ru, cctvsp: %+v", a)
	}
	if a := pick("zh", "cctvsp"); a.Locale != "en" || a.TranslatedFrom == nil || *a.TranslatedFrom != "ru" {
		t.Errorf("zh, cctvsp: no Chinese text, so English, marked as translated: %+v", a)
	}
	if a := pick("zh", "xiongmai"); a.Locale != "zh" || a.Name == nil || *a.Name != "星光模组" {
		t.Errorf("zh, xiongmai: %+v", a)
	}
	if a := pick("en", "cctvsp"); len(a.Specs) != 1 || a.Specs[0] != [2]string{"Sensor", "IMX291"} {
		t.Errorf("en specs: %v", a.Specs)
	}
	if _, err := ModelDetail(context.Background(), pool, "no-such-board", "en"); err == nil {
		t.Error("an unknown board has a detail")
	}
}

func TestACardCarriesOneNameAndOneLeadNotEverySourcesText(t *testing.T) {
	pool, _, _ := withDonors(t)
	tree, err := Tree(context.Background(), pool, "ru", "")
	if err != nil {
		t.Fatal(err)
	}
	var found *modelJSON
	for _, m := range tree["manufacturers"].([]*makerJSON) {
		for _, mo := range m.Models {
			if len(mo.About) != 0 || len(mo.Links) != 0 {
				t.Fatalf("%s: the tree carries every source's text", mo.ID)
			}
			if mo.ID == "xiongmai-ivg-85hf20pya-s" {
				found = mo
			}
		}
	}
	if found == nil || found.Summary == nil {
		t.Fatal("no summary")
	}
	// the maker's name for the board, the shop's words for what it is
	if *found.Summary.Name != "Starlight module" || *found.Summary.Lead != "По-русски." {
		t.Errorf("summary %q / %q", *found.Summary.Name, *found.Summary.Lead)
	}
	if len(found.Sources) != 2 {
		t.Errorf("sources %v", found.Sources)
	}
}

func TestASoCPageAsksOnlyForItsBoards(t *testing.T) {
	pool, _, _ := withDonors(t)
	tree, err := Tree(context.Background(), pool, "en", "hi3516cv300")
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, m := range tree["manufacturers"].([]*makerJSON) {
		for _, mo := range m.Models {
			n++
			if mo.SoC == nil || *mo.SoC != "hi3516cv300" {
				t.Errorf("%s on the hi3516cv300 page", mo.ID)
			}
		}
	}
	if n == 0 {
		t.Error("no boards for hi3516cv300")
	}
}

func TestASensorPageAsksOnlyForTheBoardsReportingIt(t *testing.T) {
	pool, im, _ := withDonors(t)
	ctx := context.Background()
	// Named with its maker and in lower case, as sources write it: the page asks for IMX307.
	if _, err := im.FromSnapshot(ctx, donor(t, "xiongmai", model("xiongmai", "IVG-S307", map[string]any{"sensor": "Sony imx307"}))); err != nil {
		t.Fatal(err)
	}
	ids := func(sensors ...string) []string {
		tree, err := Tree(ctx, pool, "en", "", sensors...)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, m := range tree["manufacturers"].([]*makerJSON) {
			for _, mo := range m.Models {
				out = append(out, mo.ID)
				if len(mo.Units) == 0 {
					t.Errorf("%s arrived without its units", mo.ID)
				}
			}
		}
		return out
	}
	if got := ids("IMX307", "IMX307LQR"); len(got) != 1 || got[0] != "xiongmai-ivg-s307" {
		t.Errorf("IMX307 asks for %v", got)
	}
	others := ids("IMX291")
	if len(others) == 0 || slices.Contains(others, "xiongmai-ivg-s307") {
		t.Errorf("IMX291 asks for %v", others)
	}
	if all := ids(); len(all) <= len(others) {
		t.Errorf("no filter: %d boards, IMX291 alone %d", len(all), len(others))
	}
}

func TestCodesASourceDeclaresOneBoardAreOneModelOtherListingsJoin(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	// A source declaring one board under three codes.
	xm := donor(t, "xiongmai", model("xiongmai", "IPG-50HV20PES-S", map[string]any{"aliases": []string{"IPG-50HV20PET-S", "IPG-50HV20PET-A"}}))
	if n, err := im.FromSnapshot(ctx, xm); err != nil || n != 1 {
		t.Fatalf("xiongmai: %d, %v", n, err)
	}
	// The shop sells two of the variants as two modules: both are that board.
	shop := donor(t, "cctvsp", model("xiongmai", "IPG-50HV20PES-S", nil), model("xiongmai", "ipg-50hv20pet-s", nil))
	if n, err := im.FromSnapshot(ctx, shop); err != nil || n != 0 {
		t.Fatalf("cctvsp: created %d (%v), want 0", n, err)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_models WHERE model ILIKE 'IPG-50HV20%'`); n != 1 {
		t.Errorf("%d models for one board", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_model_aliases WHERE model_id = 'xiongmai-ipg-50hv20pes-s'`); n != 3 {
		t.Errorf("%d aliases, want the three codes", n)
	}
	// The tree carries the other codes, so the gallery's search finds the
	// card by any of them; the model's own code is not repeated.
	tree, err := Tree(context.Background(), pool, "en", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range tree["manufacturers"].([]*makerJSON) {
		for _, mo := range m.Models {
			if mo.ID == "xiongmai-ipg-50hv20pes-s" {
				if got := strings.Join(mo.Aliases, ","); got != "IPG-50HV20PET-A,IPG-50HV20PET-S" {
					t.Errorf("aliases %q", got)
				}
			} else if mo.Aliases == nil {
				t.Errorf("%s: aliases null, want []", mo.ID)
			}
		}
	}
}

func TestCodesAlreadyOnTwoModelsAreRefusedNotMerged(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	if _, err := im.FromSnapshot(ctx, donor(t, "cctvsp", model("xiongmai", "IPG-50HV20PES-S", nil), model("xiongmai", "IPG-50HV20PET-S", nil))); err != nil {
		t.Fatal(err)
	}
	_, err := im.FromSnapshot(ctx, donor(t, "xiongmai", model("xiongmai", "IPG-50HV20PES-S", map[string]any{"aliases": []string{"IPG-50HV20PET-S"}})))
	if err == nil || !strings.Contains(err.Error(), "name two models") {
		t.Errorf("err = %v", err)
	}
}

func TestAReviewedFamilyLinksBothBoardsWithoutMergingThem(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported,
		ExtraAliases: []Alias{{Maker: "xiongmai", Code: "53H20-S", Related: "IPG-53H20PL-S"}}}
	ctx := context.Background()
	snap := donor(t, "xiongmai", model("xiongmai", "IPG-53H20PL-S", nil))
	for range 2 { // and a re-import does not repeat the links
		if _, err := im.FromSnapshot(ctx, snap); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM board_links WHERE kind = 'related' AND
		((model_id = 'xiongmai-53h20-s' AND target_model_id = 'xiongmai-ipg-53h20pl-s') OR
		 (model_id = 'xiongmai-ipg-53h20pl-s' AND target_model_id = 'xiongmai-53h20-s'))`); n != 2 {
		t.Errorf("%d family links, want one each way", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_models WHERE id IN ('xiongmai-53h20-s', 'xiongmai-ipg-53h20pl-s')`); n != 2 {
		t.Errorf("%d models: related boards stay two", n)
	}
	// Other sources' imports -- one describing the board, one not -- leave
	// the pair to the source that wrote it rather than adding their own copy.
	for _, snap := range []fstest.MapFS{donor(t, "cctvsp", model("xiongmai", "IPG-53H20PL-S", nil)), donor(t, "anjoy", model("anjoy", "MC-A31", nil))} {
		if _, err := im.FromSnapshot(ctx, snap); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM board_links WHERE kind = 'related' AND model_id IN ('xiongmai-53h20-s', 'xiongmai-ipg-53h20pl-s')`); n != 2 {
		t.Errorf("%d family links after two more sources' imports, want one each way", n)
	}
	// A copy stored before that is shown once.
	if _, err := pool.Exec(ctx, `INSERT INTO board_links (model_id, source, position, kind, label, target_model_id)
		VALUES ('xiongmai-53h20-s', 'cctvsp', 20000, 'related', 'IPG-53H20PL-S', 'xiongmai-ipg-53h20pl-s')`); err != nil {
		t.Fatal(err)
	}
	d, err := ModelDetail(ctx, pool, "xiongmai-53h20-s", "en")
	if err != nil {
		t.Fatal(err)
	}
	related := 0
	for _, l := range d["links"].([]linkJSON) {
		if l.Kind == "related" {
			related++
		}
	}
	if related != 1 {
		t.Errorf("the detail links the related board %d times, want once", related)
	}
}

// A source that files one file under two names, or repeats a spec row word
// for word, is shown with each once; rows that share a label with other
// values (a table's sub-rows) all stay.
func TestTheSameFileAndSpecRowAreShownOnce(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	if _, err := im.FromSnapshot(ctx, donor(t, "tehno32", model("xiongmai", "AHB780XR-3520D", map[string]any{
		"specs": map[string][][2]string{"en": {{"Audio", "2 ch"}, {"Interface", "Video input / 16ch BNC"}, {"Audio", "2 ch"}, {"Interface", "User interface / mouse"}}},
		"files": []map[string]string{{"kind": "document", "name": "outline.pdf", "path": "files/doc.pdf"}, {"kind": "document", "name": "outline-2.pdf", "path": "files/doc.pdf"},
			// the same picture as a photo and as the pinout: two roles, both stay
			{"kind": "photo_other", "name": "board.jpg", "path": "files/a.jpg"}, {"kind": "pinout", "name": "board-pinout.jpg", "path": "files/a.jpg"}},
	}))); err != nil {
		t.Fatal(err)
	}
	tree, err := Tree(ctx, pool, "en", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range tree["manufacturers"].([]*makerJSON) {
		for _, mo := range m.Models {
			if mo.ID != "xiongmai-ahb780xr-3520d" {
				continue
			}
			var names []string
			for _, u := range mo.Units {
				for _, f := range u.Files {
					names = append(names, f.Name)
				}
			}
			if strings.Join(names, ",") != "outline.pdf,board.jpg,board-pinout.jpg" {
				t.Errorf("files %v, want the document once by its first name, the picture in both its roles", names)
			}
		}
	}
	d, err := ModelDetail(ctx, pool, "xiongmai-ahb780xr-3520d", "en")
	if err != nil {
		t.Fatal(err)
	}
	var rows []string
	for _, a := range d["about"].([]*aboutJSON) {
		for _, s := range a.Specs {
			rows = append(rows, s[0]+"="+s[1])
		}
	}
	if got := strings.Join(rows, "; "); got != "Audio=2 ch; Interface=Video input / 16ch BNC; Interface=User interface / mouse" {
		t.Errorf("specs %q", got)
	}
}

func TestAFailedSnapshotPublishesNothing(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	before := count(t, pool, `SELECT count(*) FROM board_models`)
	// the second model's code normalises to nothing: the import must fail,
	// and the first model must not be left behind
	_, err := im.FromSnapshot(context.Background(), donor(t, "cctvsp",
		model("xiongmai", "IPG-TEST-OK", nil), model("xiongmai", "!!!", nil)))
	if err == nil {
		t.Fatal("an invalid snapshot imported")
	}
	if n := count(t, pool, `SELECT count(*) FROM board_models`); n != before {
		t.Errorf("%d models after a failed import, %d before", n, before)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_sources WHERE id = 'cctvsp'`); n != 0 {
		t.Error("the failed snapshot's source was recorded")
	}
}

func TestANewerSnapshotReplacesAUnitsChangedFiles(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	if _, err := im.FromSnapshot(ctx, donor(t, "cctvsp", model("xiongmai", "IPG-TEST-1", nil))); err != nil {
		t.Fatal(err)
	}
	unit := "xiongmai-ipg-test-1-cctvsp"
	var oldSum string
	_ = pool.QueryRow(ctx, `SELECT sha256 FROM board_artifacts WHERE unit_id = $1 AND name = 'front.jpg'`, unit).Scan(&oldSum)
	// the same listing, a new photo, and the manual gone
	next := donor(t, "cctvsp", model("xiongmai", "IPG-TEST-1", map[string]any{"files": []map[string]string{
		{"kind": "photo_other", "name": "front.jpg", "path": "files/b.jpg"}}}))
	next["files/b.jpg"] = &fstest.MapFile{Data: jpg(300, 200)}
	if _, err := im.FromSnapshot(ctx, next); err != nil {
		t.Fatal(err)
	}
	var newSum string
	_ = pool.QueryRow(ctx, `SELECT sha256 FROM board_artifacts WHERE unit_id = $1 AND name = 'front.jpg'`, unit).Scan(&newSum)
	if newSum == "" || newSum == oldSum {
		t.Errorf("the photo was not replaced: %s -> %s", oldSum, newSum)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_artifacts WHERE unit_id = $1`, unit); n != 1 {
		t.Errorf("%d files on the unit, want the one the snapshot names", n)
	}
	if _, err := os.Stat(filepath.Join(root, unit, "manual.pdf")); !os.IsNotExist(err) {
		t.Errorf("the dropped manual is still on disk: %v", err)
	}
	// and an unchanged snapshot touches nothing
	if _, err := im.FromSnapshot(ctx, next); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_artifacts WHERE unit_id = $1`, unit); n != 1 {
		t.Errorf("%d files after an unchanged re-import", n)
	}
}

func TestTheEarliestListedYearAnySourceGivesIsKept(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	year := func() *int {
		var y *int
		if err := pool.QueryRow(ctx, `SELECT listed_year FROM board_models WHERE id = 'xiongmai-ivg-g5s'`).Scan(&y); err != nil {
			t.Fatal(err)
		}
		return y
	}
	// cctvsp does not date its modules: the board starts undated.
	if _, err := im.FromSnapshot(ctx, donor(t, "cctvsp", model("xiongmai", "IVG-G5S", nil))); err != nil {
		t.Fatal(err)
	}
	if y := year(); y != nil {
		t.Fatalf("undated board has year %d", *y)
	}
	for _, y := range []int{2022, 2021, 2023} {
		if _, err := im.FromSnapshot(ctx, donor(t, "xiongmai", model("xiongmai", "IVG-G5S", map[string]any{"listed_year": y}))); err != nil {
			t.Fatal(err)
		}
	}
	if y := year(); y == nil || *y != 2021 {
		t.Fatalf("year %v, want the earliest given, 2021", y)
	}
	tree, err := Tree(ctx, pool, "en", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range tree["manufacturers"].([]*makerJSON) {
		for _, mo := range m.Models {
			if mo.ID == "xiongmai-ivg-g5s" && (mo.ListedYear == nil || *mo.ListedYear != 2021) {
				t.Errorf("tree listed_year %v", mo.ListedYear)
			}
		}
	}
}

func TestABoardsOnlySourceCorrectsItsChipAndLineAndASharedBoardKeepsTheFirst(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	chip := func(id string) string {
		var s *string
		if err := pool.QueryRow(ctx, `SELECT soc_label FROM board_models WHERE id = $1`, id).Scan(&s); err != nil {
			t.Fatal(err)
		}
		if s == nil {
			return ""
		}
		return *s
	}
	put := func(src, code string, extra map[string]any) {
		t.Helper()
		if _, err := im.FromSnapshot(ctx, donor(t, src, model("xiongmai", code, extra))); err != nil {
			t.Fatal(err)
		}
	}
	// IVG-N12: JFTech alone, which first read another module's firmware.
	put("jftech", "IVG-N12", map[string]any{"soc_label": "AX620U", "category": "4G Camera Module"})
	put("jftech", "IVG-N12", map[string]any{"soc_label": "NT98560", "category": "IP Camera Module"})
	if c := chip("xiongmai-ivg-n12"); c != "NT98560" {
		t.Errorf("sole source's corrected chip: %q, want NT98560", c)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_models WHERE id = 'xiongmai-ivg-n12' AND category = 'IP Camera Module'`); n != 1 {
		t.Error("sole source's corrected product line was not taken")
	}
	// A chip taken from an owner's report stands in only until a source names one.
	if _, err := pool.Exec(ctx, `INSERT INTO reports (id, channel, yaml, yaml_public, yaml_sha256, backup_consent, client_hash) VALUES ('r-abcd2345', 'web', '', '', repeat('0', 64), 'none', '')`); err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `UPDATE board_models SET soc = NULL, soc_label = 'XM530', chip_from_report = 'r-abcd2345' WHERE id = 'xiongmai-ivg-n12'`); err != nil {
		t.Fatal(err)
	}
	put("cctvsp", "IVG-N12", map[string]any{"soc_label": nil})
	if c := chip("xiongmai-ivg-n12"); c != "XM530" {
		t.Errorf("a source naming no chip changed the report's: %q", c)
	}
	put("cctvsp", "IVG-N12", map[string]any{"soc_label": "NT98560"})
	if n := count(t, pool, `SELECT count(*) FROM board_models WHERE id = 'xiongmai-ivg-n12' AND soc_label = 'NT98560' AND chip_from_report IS NULL`); n != 1 {
		t.Errorf("a source's chip did not replace the report's: %q", chip("xiongmai-ivg-n12"))
	}
	put("jftech", "IVG-N12", map[string]any{"soc_label": nil})
	if c := chip("xiongmai-ivg-n12"); c != "NT98560" {
		t.Errorf("an entry naming no chip cleared it: %q", c)
	}
	// Two sources describe IVG-G5S: neither overrules the chip the first gave.
	put("cctvsp", "IVG-G5S", map[string]any{"soc_label": "GK7205V300"})
	put("xiongmai", "IVG-G5S", map[string]any{"soc_label": "GK7205V200"})
	put("cctvsp", "IVG-G5S", map[string]any{"soc_label": "GK7205V210"})
	if c := chip("xiongmai-ivg-g5s"); c != "GK7205V300" {
		t.Errorf("shared board's chip: %q, want the first given, GK7205V300", c)
	}
}

func TestAReimportCorrectsTheUnitsSensor(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	for _, sensor := range []string{"SC5239S低照度CMOS传感器", "SC5239S"} {
		if _, err := im.FromSnapshot(ctx, donor(t, "xiongmai", model("xiongmai", "IVG-G5A", map[string]any{"sensor": sensor}))); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM board_units WHERE model_id = 'xiongmai-ivg-g5a' AND sensor = 'SC5239S'`); n != 1 {
		t.Errorf("%d units with the corrected sensor", n)
	}
}

func TestAFilelessReimportStillCorrectsTheSensor(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	if _, err := im.FromSnapshot(ctx, donor(t, "xiongmai", model("xiongmai", "IVG-G5A", map[string]any{"sensor": "SC5239S低照度CMOS传感器"}))); err != nil {
		t.Fatal(err)
	}
	if _, err := im.FromSnapshot(ctx, donor(t, "xiongmai", model("xiongmai", "IVG-G5A", map[string]any{"sensor": "SC5239S", "files": []any{}}))); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_units WHERE model_id = 'xiongmai-ivg-g5a' AND sensor = 'SC5239S'`); n != 1 {
		t.Errorf("%d units with the corrected sensor", n)
	}
}

func TestAPCBAndItsModulesLinkBothWays(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	snap := donor(t, "tehno32",
		model("xiongmai", "IVG-80X20PS-S", map[string]any{"links": []map[string]string{{"kind": "pcb", "label": "BLK530WX1-0235P-38X38-S", "code": "BLK530WX1-0235P-38X38-S"}}}),
		model("xiongmai", "BLK530WX1-0235P-38X38-S", map[string]any{"category": "PCB", "links": []map[string]string{{"kind": "on_pcb", "label": "IVG-80X20PS-S", "code": "IVG-80X20PS-S"}}}))
	if _, err := im.FromSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_links WHERE
		(model_id = 'xiongmai-ivg-80x20ps-s' AND kind = 'pcb' AND target_model_id = 'xiongmai-blk530wx1-0235p-38x38-s') OR
		(model_id = 'xiongmai-blk530wx1-0235p-38x38-s' AND kind = 'on_pcb' AND target_model_id = 'xiongmai-ivg-80x20ps-s')`); n != 2 {
		t.Errorf("%d of the two PCB links resolved", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_units WHERE source = 'tehno32'`); n != 2 {
		t.Errorf("%d tehno32 units", n)
	}
}

func TestACouplerImageMakesABoardOpenIPCReadyAndItsWithdrawalUndoesIt(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	snap := donor(t, "tehno32", model("xiongmai", "IPG-50H20PLS-S", map[string]any{
		"device_ids": []map[string]string{{"id": "00002520", "evidence": "https://tehno32.ru/doc/product_xm/50h20pls-s"}}}))
	if _, err := im.FromSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	push := func(source string, items ...vendorfw.Item) {
		t.Helper()
		if _, err := vendorfw.Save(ctx, pool, &vendorfw.Payload{Schema: 1, Source: source, Items: items}, "test"); err != nil {
			t.Fatal(err)
		}
	}
	asset := func(source, name string) string { return vendorfw.Sources[source] + "latest/" + name }
	board := func() *modelJSON {
		t.Helper()
		tree, err := Tree(ctx, pool, "en", "")
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range tree["manufacturers"].([]*makerJSON) {
			for _, mo := range m.Models {
				if mo.ID == "xiongmai-ipg-50h20pls-s" {
					return mo
				}
			}
		}
		t.Fatal("board missing")
		return nil
	}
	push("xmupdates", vendorfw.Item{Key: "1520", DeviceID: "00002520", Version: "00002520.1", Build: "IPC_HI3516C_50H20L", AssetURL: asset("xmupdates", "a.zip")})
	if b := board(); slices.Contains(b.Tags, Ready) || len(b.Devices) != 1 || len(b.Devices[0].Stock) != 1 || b.Devices[0].Coupler != nil {
		t.Fatalf("stock only: tags %v devices %+v", b.Tags, b.Devices)
	}
	push("coupler", vendorfw.Item{Key: "00002520_OpenIPC_50H20L.bin", DeviceID: "00002520", Version: "2026-09-26", Build: "50H20L", AssetURL: asset("coupler", "00002520_OpenIPC_50H20L.bin")})
	if b := board(); !slices.Contains(b.Tags, Ready) || b.Devices[0].Coupler == nil {
		t.Errorf("with a coupler image: tags %v", b.Tags)
	}
	// Withdrawing the last image, said explicitly, withdraws the status.
	if _, err := vendorfw.Save(ctx, pool, &vendorfw.Payload{Schema: 1, Source: "coupler", Empty: true}, "test"); err != nil {
		t.Fatal(err)
	}
	if b := board(); slices.Contains(b.Tags, Ready) {
		t.Errorf("the image withdrawn, the board is still ready: %v", b.Tags)
	}
	// A coupler image named after the board is not evidence the board runs it.
	push("coupler", vendorfw.Item{Key: "00007777_OpenIPC_IPG-50H20PLS-S.bin", DeviceID: "00007777", Version: "2026-09-27", Build: "IPG-50H20PLS-S", AssetURL: asset("coupler", "00007777_OpenIPC_IPG-50H20PLS-S.bin")})
	if b := board(); slices.Contains(b.Tags, Ready) || len(b.Devices) != 1 {
		t.Errorf("a coupler name made the board ready: %v %+v", b.Tags, b.Devices)
	}
	// The vendor named a device's firmware after the board: that links them,
	// for as long as the pushed list says so.
	push("xmupdates", vendorfw.Item{Key: "9", DeviceID: "00000107", Version: "00000107", Build: " ipg--50h20pls s\n", AssetURL: asset("xmupdates", "b.zip")})
	if b := board(); len(b.Devices) != 2 || b.Devices[0].ID != "00000107" || len(b.Devices[0].Stock) != 1 {
		t.Errorf("a firmware named after the board: %+v", b.Devices)
	}
}

func TestALinkOnlyEntryAddsAndADroppedLinkGoes(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	dev := func(id string) []map[string]string { return []map[string]string{{"id": id, "evidence": "e"}} }
	// The board's own listing, then a link-only entry printed differently that
	// resolves to it: the listing's texts and links survive.
	first := donor(t, "tehno32",
		model("xiongmai", "IPG-53H20PL-S", map[string]any{"device_ids": dev("00002532"),
			"links": []map[string]string{{"kind": "source_page", "label": "p", "url": "https://tehno32.ru/x"}}}),
		model("xiongmai", "ipg 53h20pl s", map[string]any{"link_only": true, "device_ids": dev("00001532"), "texts": map[string]any{}}))
	if _, err := im.FromSnapshot(ctx, first); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_model_texts WHERE model_id = 'xiongmai-ipg-53h20pl-s' AND source = 'tehno32'`); n == 0 {
		t.Error("a link-only entry erased the listing's texts")
	}
	if n := count(t, pool, `SELECT count(*) FROM board_links WHERE model_id = 'xiongmai-ipg-53h20pl-s' AND source = 'tehno32' AND kind = 'source_page'`); n != 1 {
		t.Errorf("%d links after a link-only entry, want the listing's 1", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_device_ids WHERE model_id = 'xiongmai-ipg-53h20pl-s'`); n != 2 {
		t.Errorf("%d device links, want both", n)
	}
	// The next snapshot drops the link-only entry: its device link goes.
	if _, err := im.FromSnapshot(ctx, donor(t, "tehno32", model("xiongmai", "IPG-53H20PL-S", map[string]any{"device_ids": dev("00002532")}))); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_device_ids WHERE device_id = '00001532'`); n != 0 {
		t.Error("a device link the snapshot dropped is still there")
	}
}

func TestALinkOnlyEntryNeverCreatesABoard(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	if _, err := im.FromSnapshot(ctx, donor(t, "cctvsp", model("xiongmai", "IPG-53H20PL-S", nil))); err != nil {
		t.Fatal(err)
	}
	before := count(t, pool, `SELECT count(*) FROM board_models`)
	dev := func(id string) []map[string]string {
		return []map[string]string{{"id": id, "evidence": "https://tehno32.ru/doc/product_xm/x"}}
	}
	n, err := im.FromSnapshot(ctx, donor(t, "tehno32",
		model("xiongmai", "IPG-53H20PL-S", map[string]any{"link_only": true, "device_ids": dev("00002532")}),
		model("xiongmai", "IPG-99X99-NOPE", map[string]any{"link_only": true, "device_ids": dev("00009999")})))
	if err != nil {
		t.Fatal(err)
	}
	if after := count(t, pool, `SELECT count(*) FROM board_models`); n != 0 || after != before {
		t.Errorf("link-only entries created %d boards (%d -> %d)", n, before, after)
	}
	if c := count(t, pool, `SELECT count(*) FROM board_device_ids WHERE device_id = '00002532' AND source = 'tehno32'`); c != 1 {
		t.Errorf("%d device links for the known board", c)
	}
	if c := count(t, pool, `SELECT count(*) FROM board_device_ids WHERE device_id = '00009999'`); c != 0 {
		t.Errorf("a device linked to a board the catalogue lacks")
	}
}

func TestAFinishedDeviceKeepsItsKindAndABoardStaysABoard(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	if _, err := im.FromSnapshot(ctx, donor(t, "jftech",
		model("xiongmai", "NVR8016SY-SKL", map[string]any{"kind": "recorder", "category": "Network Video Recorder"}),
		model("xiongmai", "IVG-N12", nil))); err != nil {
		t.Fatal(err)
	}
	kind := func(id string) (k string) {
		_ = pool.QueryRow(ctx, `SELECT kind FROM board_models WHERE id = $1`, id).Scan(&k)
		return
	}
	if k := kind("xiongmai-nvr8016sy-skl"); k != "recorder" {
		t.Errorf("recorder is %q", k)
	}
	if k := kind("xiongmai-ivg-n12"); k != "board" {
		t.Errorf("a module with no kind is %q, want board", k)
	}
	// Another source listing the recorder without a kind does not demote it.
	if _, err := im.FromSnapshot(ctx, donor(t, "cctvsp", model("xiongmai", "NVR8016SY-SKL", nil))); err != nil {
		t.Fatal(err)
	}
	if k := kind("xiongmai-nvr8016sy-skl"); k != "recorder" {
		t.Errorf("after a board-only source, the recorder is %q", k)
	}
	tree, err := Tree(ctx, pool, "en", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range tree["manufacturers"].([]*makerJSON) {
		for _, mo := range m.Models {
			if mo.Kind == "" {
				t.Errorf("%s: no kind in the tree", mo.ID)
			}
		}
	}
}

func TestWhatIsInsideAFinishedDevice(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	page := "https://download.jftech.com/d/MDAwMDE1OTM="
	if _, err := im.FromSnapshot(ctx, donor(t, "jftech",
		model("xiongmai", "IPC-HX8340PGF-IR2R-PAT", map[string]any{"kind": "camera", "category": "Network Camera",
			"contents": []map[string]any{{"code": "IVG-G4F", "basis": "firmware_build", "evidence": page,
				"label": "J91659N7.1IPC_GK7205V200_G4F_S38.Nat.dss.OnvifS.HIK_V5.00.R02"}}}),
		model("xiongmai", "ADVR8004A-NGS-V4", map[string]any{"kind": "recorder", "category": "Coaxial Video Recorder",
			"contents": []map[string]any{{"code": "AHB80N04R-GS-V3", "basis": "firmware_page", "evidence": page}}}),
		model("xiongmai", "IVG-G4F", nil))); err != nil {
		t.Fatal(err)
	}
	inside := func() map[string]contentJSON {
		tree, err := Tree(ctx, pool, "en", "")
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]contentJSON{}
		for _, m := range tree["manufacturers"].([]*makerJSON) {
			for _, mo := range m.Models {
				if mo.Contents == nil {
					t.Fatalf("%s: contents is null, want a list", mo.ID)
				}
				for _, c := range mo.Contents {
					out[mo.ID+" "+c.Status] = c
				}
			}
		}
		return out
	}
	got := inside()
	cam := got["xiongmai-ipc-hx8340pgf-ir2r-pat likely"]
	if cam.Code != "IVG-G4F" || cam.BoardID == nil || *cam.BoardID != "xiongmai-ivg-g4f" || cam.Basis != "firmware_build" || cam.Label == nil {
		t.Errorf("camera: %+v, want likely IVG-G4F linked to its card", cam)
	}
	// A board the catalogue does not list is named, and linked once it is.
	dvr := got["xiongmai-advr8004a-ngs-v4 likely"]
	if dvr.Code != "AHB80N04R-GS-V3" || dvr.BoardID != nil {
		t.Errorf("recorder: %+v, want AHB80N04R-GS-V3 with no card yet", dvr)
	}
	if _, err := im.FromSnapshot(ctx, donor(t, "cctvsp", model("xiongmai", "AHB80N04R-GS-V3", nil))); err != nil {
		t.Fatal(err)
	}
	if dvr := inside()["xiongmai-advr8004a-ngs-v4 likely"]; dvr.BoardID == nil {
		t.Error("the recorder's board did not link once the catalogue listed it")
	}

	// An owner's photo confirms; a line for a device the catalogue lacks waits.
	missing, err := ApplyConfirmations(ctx, pool, []Confirmation{
		{Maker: "xiongmai", Device: "IPC-HX8340PGF-IR2R-PAT", Board: "IVG-G4F", Evidence: "https://github.com/OpenIPC/website/issues/1"},
		{Maker: "xiongmai", Device: "NO-SUCH-CAMERA", Board: "IVG-G4F", Evidence: "https://github.com/OpenIPC/website/issues/2"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(missing) != 1 || missing[0] != "xiongmai NO-SUCH-CAMERA" {
		t.Errorf("missing = %v", missing)
	}
	got = inside()
	if c := got["xiongmai-ipc-hx8340pgf-ir2r-pat confirmed"]; c.Source != Owners || c.Basis != "owner" || c.BoardID == nil {
		t.Errorf("confirmed: %+v", c)
	}
	// Filtering by the owners finds the device they confirmed.
	tree, err := Tree(ctx, pool, "en", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range tree["manufacturers"].([]*makerJSON) {
		for _, mo := range m.Models {
			if mo.ID == "xiongmai-ipc-hx8340pgf-ir2r-pat" && !slices.Contains(mo.Sources, Owners) {
				t.Errorf("the confirmed camera's sources %v leave out the owners", mo.Sources)
			}
		}
	}
	// Re-importing the donor keeps the owner's row; a later contents.yml
	// without the line withdraws it.
	if _, err := im.FromSnapshot(ctx, donor(t, "jftech", model("xiongmai", "IPC-HX8340PGF-IR2R-PAT", map[string]any{"kind": "camera"}))); err != nil {
		t.Fatal(err)
	}
	got = inside()
	if _, ok := got["xiongmai-ipc-hx8340pgf-ir2r-pat confirmed"]; !ok {
		t.Error("a donor re-import dropped the owner's confirmation")
	}
	if _, ok := got["xiongmai-ipc-hx8340pgf-ir2r-pat likely"]; ok {
		t.Error("the donor's likely row survived a snapshot that no longer says it")
	}
	if _, err := ApplyConfirmations(ctx, pool, nil); err != nil {
		t.Fatal(err)
	}
	if _, ok := inside()["xiongmai-ipc-hx8340pgf-ir2r-pat confirmed"]; ok {
		t.Error("a confirmation removed from contents.yml is still shown")
	}

	// A snapshot's contents must be a code and a web page.
	for _, bad := range []map[string]any{
		{"code": "IVG G4F?", "basis": "firmware_build", "evidence": page},
		{"code": "IVG-G4F", "basis": "owner", "evidence": page},
		{"code": "IVG-G4F", "basis": "firmware_page", "evidence": "C638024T"},
	} {
		if _, err := im.FromSnapshot(ctx, donor(t, "jftech", model("xiongmai", "IPC-HX8340PGF-IR2R-PAT",
			map[string]any{"kind": "camera", "contents": []map[string]any{bad}}))); err == nil {
			t.Errorf("imported contents %v", bad)
		}
	}
}

func TestContentsYAMLIsWellFormed(t *testing.T) {
	if _, err := Confirmations(); err != nil {
		t.Fatal(err)
	}
}

func TestTheOwnersSourceIsListedOnlyWhileItConfirmsSomething(t *testing.T) {
	pool, _ := imported(t)
	ctx := context.Background()
	listed := func() bool {
		return count(t, pool, `SELECT count(*) FROM board_sources WHERE id = $1`, Owners) == 1
	}
	if _, err := ApplyConfirmations(ctx, pool, nil); err != nil {
		t.Fatal(err)
	}
	if listed() {
		t.Error("an empty contents.yml lists the owners as a source")
	}
	if _, err := ApplyConfirmations(ctx, pool, []Confirmation{{Maker: "xiongmai", Device: "NO-SUCH", Board: "IVG-G4F", Evidence: "https://example.org/1"}}); err != nil {
		t.Fatal(err)
	}
	if listed() {
		t.Error("a confirmation waiting for its device lists the owners as a source")
	}
}

func TestAnAnjoyModuleImportsUnderItsMakerWithChineseAsTheOriginal(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	if _, err := im.FromSnapshot(ctx, donor(t, "anjoy",
		model("anjoy", "MC-J31H", map[string]any{"category": "IP camera module", "soc_label": "SSC38X", "sensor": "",
			"texts":    map[string]map[string]string{"zh": {"name": "500万 臻全彩模组"}, "en": {"name": "5MP full-colour module"}},
			"original": []string{"zh"}, "translated_from": "zh"}),
		model("anjoy", "MN3236B", map[string]any{"kind": "recorder", "category": "Network video recorder"}))); err != nil {
		t.Fatal(err)
	}
	var maker, name, kind string
	if err := pool.QueryRow(ctx, `SELECT m.manufacturer_id, f.name, m.kind FROM board_models m JOIN board_manufacturers f ON f.id = m.manufacturer_id WHERE m.id = 'anjoy-mc-j31h'`).Scan(&maker, &name, &kind); err != nil {
		t.Fatal(err)
	}
	if maker != "anjoy" || name != "Anjoy Vision" || kind != "board" {
		t.Errorf("MC-J31H: maker %q %q, kind %q", maker, name, kind)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_models WHERE id = 'anjoy-mn3236b' AND kind = 'recorder'`); n != 1 {
		t.Error("the NVR is not a recorder")
	}
	if n := count(t, pool, `SELECT count(*) FROM board_model_texts WHERE model_id = 'anjoy-mc-j31h' AND source = 'anjoy' AND locale = 'en' AND translated_from = 'zh'`); n != 1 {
		t.Error("the English text is not marked as translated from Chinese")
	}
}

// The maker's archive showed MY-A20 is a board of its own, not another name
// of MY-A20-4G: the next snapshot lists both, and MY-A20 becomes a board
// rather than folding into the one it used to name.
func TestACodeASourceRelistsAsItsOwnBoardLeavesTheOneItNamed(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	if _, err := im.FromSnapshot(ctx, donor(t, "anjoy",
		model("anjoy", "MY-A20-4G", map[string]any{"aliases": []string{"MY-A20"}}))); err != nil {
		t.Fatal(err)
	}
	n, err := im.FromSnapshot(ctx, donor(t, "anjoy",
		model("anjoy", "MY-A20", nil), model("anjoy", "MY-A20-4G", nil)))
	if err != nil || n != 1 {
		t.Fatalf("created %d (%v)", n, err)
	}
	var owner string
	if err := pool.QueryRow(ctx, `SELECT model_id FROM board_model_aliases WHERE maker_id = 'anjoy' AND code_norm = $1`, NormCode("MY-A20")).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if owner != "anjoy-my-a20" {
		t.Errorf("MY-A20 names %s", owner)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_units WHERE model_id = 'anjoy-my-a20-4g'`); n != 1 {
		t.Errorf("MY-A20-4G has %d units", n)
	}
	// Another source's name for a board is not this source's to take back.
	if _, err := im.FromSnapshot(ctx, donor(t, "cctvsp", model("anjoy", "MY-A20-4G", map[string]any{"aliases": []string{"MY-A20-W"}}))); err != nil {
		t.Fatal(err)
	}
	if _, err := im.FromSnapshot(ctx, donor(t, "anjoy",
		model("anjoy", "MY-A20", nil), model("anjoy", "MY-A20-4G", nil), model("anjoy", "MY-A20-W", nil))); err != nil {
		t.Fatal(err)
	}
	if err := pool.QueryRow(ctx, `SELECT model_id FROM board_model_aliases WHERE maker_id = 'anjoy' AND code_norm = $1`, NormCode("MY-A20-W")).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if owner != "anjoy-my-a20-4g" {
		t.Errorf("cctvsp's MY-A20-W was moved to %s", owner)
	}
}

// The board a source's name pointed at may carry another source's code: the
// source finds it by its own names for it.
func TestARelistedCodeLeavesABoardAnotherSourceCreated(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	if _, err := im.FromSnapshot(ctx, donor(t, "cctvsp", model("anjoy", "MY-A20-4GX", nil))); err != nil {
		t.Fatal(err)
	}
	if _, err := im.FromSnapshot(ctx, donor(t, "anjoy",
		model("anjoy", "MY-A20-4G", map[string]any{"aliases": []string{"MY-A20-4GX", "MY-A20"}}))); err != nil {
		t.Fatal(err)
	}
	if n, err := im.FromSnapshot(ctx, donor(t, "anjoy",
		model("anjoy", "MY-A20", nil), model("anjoy", "MY-A20-4G", nil))); err != nil || n != 1 {
		t.Fatalf("created %d (%v)", n, err)
	}
	var owner string
	if err := pool.QueryRow(ctx, `SELECT model_id FROM board_model_aliases WHERE maker_id = 'anjoy' AND code_norm = $1`, NormCode("MY-A20")).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if owner != "anjoy-my-a20" {
		t.Errorf("MY-A20 names %s", owner)
	}
	// And a board's own code stays its own.
	if err := pool.QueryRow(ctx, `SELECT model_id FROM board_model_aliases WHERE maker_id = 'anjoy' AND code_norm = $1`, NormCode("MY-A20-4GX")).Scan(&owner); err != nil {
		t.Fatal(err)
	}
	if owner != "anjoy-my-a20-4gx" {
		t.Errorf("MY-A20-4GX names %s", owner)
	}
}

// Longse's boards come from Herospeed's firmware lists, its cameras from its
// own catalogue: a camera's model name is its housing and its board's code
// (DMSAKL5RC), and that code may be the board's alias (KL5RC of KL5R).
func TestALongseCameraHoldsTheHerospeedBoardItsModelNameEndsIn(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	board := func(code string, aliases ...string) map[string]any {
		return model("longse", code, map[string]any{"aliases": aliases, "category": "IP Camera Module", "soc_label": "NT98566",
			"sensor": "", "files": []map[string]string{}, "original": []string{"en"}, "translated_from": "en"})
	}
	if _, err := im.FromSnapshot(ctx, donor(t, "herospeed", board("KL5R", "KL5RC"), board("KL5AD"))); err != nil {
		t.Fatal(err)
	}
	page := "https://www.longse.com/Products/NetworkProducts/NetworkCameras/Value/5MP/2025/0806/9880.html"
	if _, err := im.FromSnapshot(ctx, donor(t, "longse", model("longse", "DMSAKL5RC", map[string]any{
		"kind": "camera", "category": "Network Camera", "soc_label": "", "sensor": "",
		"contents": []map[string]string{{"code": "KL5RC", "basis": "model_code", "evidence": page, "label": "DMSAKL5RC"}}}))); err != nil {
		t.Fatal(err)
	}
	var name string
	var aliases []string
	if err := pool.QueryRow(ctx, `SELECT f.name, f.aliases FROM board_models m JOIN board_manufacturers f ON f.id = m.manufacturer_id WHERE m.id = 'longse-kl5r'`).Scan(&name, &aliases); err != nil {
		t.Fatal(err)
	}
	if name != "Longse" || len(aliases) != 1 || aliases[0] != "Herospeed" {
		t.Errorf("KL5R's maker: %q, also %v", name, aliases)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_contents c JOIN board_model_aliases a ON a.maker_id = 'longse' AND a.code_norm = c.board_code
		WHERE c.model_id = 'longse-dmsakl5rc' AND a.model_id = 'longse-kl5r' AND c.basis = 'model_code' AND c.status = 'likely'`); n != 1 {
		t.Error("DMSAKL5RC does not hold KL5R through its alias KL5RC")
	}
	if n := count(t, pool, `SELECT count(*) FROM board_models WHERE id = 'longse-dmsakl5rc' AND kind = 'camera'`); n != 1 {
		t.Error("DMSAKL5RC is not a camera")
	}
}

// A board Herospeed listed before its chip was known gets it from the next
// snapshot, on the same page; one built with either of two chips is named with
// both and linked to neither.
func TestAHerospeedBoardGetsItsChipFromALaterSnapshot(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	board := func(code, chip string) map[string]any {
		return model("longse", code, map[string]any{"category": "IP Camera Module", "soc_label": chip,
			"sensor": "", "files": []map[string]string{}, "original": []string{"en"}, "translated_from": "en"})
	}
	for _, chips := range [][2]string{{"", ""}, {"Hi3516CV300", "FH8852V201 / FH8852V310"}} {
		if _, err := im.FromSnapshot(ctx, donor(t, "herospeed", board("GC200", chips[0]), board("FC2R", chips[1]))); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string][2]string{"longse-gc200": {"hi3516cv300", "Hi3516CV300"}, "longse-fc2r": {"", "FH8852V201 / FH8852V310"}} {
		var soc, label string
		if err := pool.QueryRow(ctx, `SELECT coalesce(soc, ''), coalesce(soc_label, '') FROM board_models WHERE id = $1`, id).Scan(&soc, &label); err != nil {
			t.Fatal(err)
		}
		if soc != want[0] || label != want[1] {
			t.Errorf("%s: chip %q (%q), want %q (%q)", id, label, soc, want[1], want[0])
		}
	}
}

// Haixin Weishi's modules come from its own catalogue: a new maker, filed
// under its name with the names it also goes by, and a chip the catalogue
// knows (GK7205V200) linked to its SoC.
func TestAHaixinModuleIsFiledUnderItsMaker(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	if _, err := im.FromSnapshot(ctx, donor(t, "haixin", model("haixin", "HX3001S-1080K34-38-B", map[string]any{
		"category": "IP Camera Module", "soc_label": "GK7205V200", "sensor": "",
		"original": []string{"en"}, "translated_from": ""}))); err != nil {
		t.Fatal(err)
	}
	var name string
	var aliases []string
	if err := pool.QueryRow(ctx, `SELECT f.name, f.aliases FROM board_models m JOIN board_manufacturers f ON f.id = m.manufacturer_id WHERE m.id = 'haixin-hx3001s-1080k34-38-b'`).Scan(&name, &aliases); err != nil {
		t.Fatal(err)
	}
	if name != "Haixin Weishi" || len(aliases) != 2 || aliases[0] != "海芯威视" || aliases[1] != "CamHi" {
		t.Errorf("HX3001S-1080K34-38-B's maker: %q, also %v", name, aliases)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_units WHERE model_id = 'haixin-hx3001s-1080k34-38-b' AND source = 'haixin'`); n != 1 {
		t.Error("no haixin unit on HX3001S-1080K34-38-B")
	}
}

// Ruision's boards come from its own catalogues: a new maker, filed under its
// name with the names it also goes by, a board the archive names a chip for
// linked to its SoC, and a current one that names none.
func TestARuisionBoardIsFiledUnderItsMaker(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	if _, err := im.FromSnapshot(ctx, donor(t, "ruision",
		model("ruision", "RS-H647JAI-A0", map[string]any{
			"category": "IP Camera Module", "soc_label": "Hi3516CV300", "sensor": "IMX291",
			"original": []string{"en"}, "translated_from": "", "tags": []string{"discontinued"}}),
		model("ruision", "H2", map[string]any{
			"category": "IP Camera Module", "soc_label": "", "sensor": "",
			"original": []string{"en"}, "translated_from": ""}))); err != nil {
		t.Fatal(err)
	}
	var name, soc string
	var aliases []string
	if err := pool.QueryRow(ctx, `SELECT f.name, f.aliases, coalesce(m.soc, '') FROM board_models m JOIN board_manufacturers f ON f.id = m.manufacturer_id WHERE m.id = 'ruision-rs-h647jai-a0'`).Scan(&name, &aliases, &soc); err != nil {
		t.Fatal(err)
	}
	if name != "Ruision" || len(aliases) != 3 || aliases[0] != "睿视科技" || aliases[1] != "芯睿视" || aliases[2] != "Corevision" {
		t.Errorf("RS-H647JAI-A0's maker: %q, also %v", name, aliases)
	}
	if soc != "hi3516cv300" {
		t.Errorf("RS-H647JAI-A0's SoC: %q", soc)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_units WHERE model_id IN ('ruision-rs-h647jai-a0', 'ruision-h2') AND source = 'ruision'`); n != 2 {
		t.Errorf("%d ruision units, want one on each board", n)
	}
}

// SMTSEC's modules: a new maker with the name its Chinese one reads as, a
// module's chip linked to its SoC, its code answering without the SIP- prefix
// , and a chip the catalogue does not list
// (SSD3403) kept as the page gives it.
func TestASMTSECModuleIsFiledUnderItsMaker(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	if _, err := im.FromSnapshot(ctx, donor(t, "smtsec",
		model("smtsec", "SIP-K662C6S", map[string]any{
			"aliases": []string{"K662C6S"}, "category": "Economy Module",
			"soc_label": "Hi3516CV610", "sensor": "IMX662",
			"original": []string{"zh"}, "translated_from": "zh"}),
		model("smtsec", "SIP-K585U", map[string]any{
			"aliases": []string{"K585U"}, "category": "Functional Module",
			"soc_label": "SSD3403", "sensor": "IMX585",
			"original": []string{"zh"}, "translated_from": "zh"}),
		// An earlier site's page, one column per variant, as the snapshot has it.
		model("smtsec", "SIP-E178A/D", map[string]any{
			"aliases":  []string{"E178A/D", "SIP-E178A", "SIP-E178D", "E178A", "E178D"},
			"category": "H.265 IPC Board / H.265 IPC Module", "soc_label": "", "sensor": "IMX178",
			"original": []string{"en"}, "translated_from": "", "tags": []string{"discontinued"},
			"listed_year": 2019}))); err != nil {
		t.Fatal(err)
	}
	var name, soc string
	var aliases []string
	if err := pool.QueryRow(ctx, `SELECT f.name, f.aliases, coalesce(m.soc, '') FROM board_models m JOIN board_manufacturers f ON f.id = m.manufacturer_id WHERE m.id = 'smtsec-sip-k662c6s'`).Scan(&name, &aliases, &soc); err != nil {
		t.Fatal(err)
	}
	if name != "SMTSEC" || len(aliases) != 2 || aliases[0] != "视迈特" || aliases[1] != "Shimaite" {
		t.Errorf("SIP-K662C6S's maker: %q, also %v", name, aliases)
	}
	if soc != "hi3516cv610" {
		t.Errorf("SIP-K662C6S's SoC: %q", soc)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_model_aliases WHERE model_id = 'smtsec-sip-k662c6s' AND code_norm = '`+NormCode("K662C6S")+`'`); n != 1 {
		t.Errorf("K662C6S answers to %d boards, want SIP-K662C6S", n)
	}
	var label string
	if err := pool.QueryRow(ctx, `SELECT coalesce(soc_label, '') FROM board_models WHERE id = 'smtsec-sip-k585u'`).Scan(&label); err != nil {
		t.Fatal(err)
	}
	if label != "SSD3403" {
		t.Errorf("SIP-K585U's chip: %q", label)
	}
	// The A and D variants have different chips, so the board is filed with
	// none, and an owner's marking of either lands on it.
	var year int
	if err := pool.QueryRow(ctx, `SELECT coalesce(soc, ''), listed_year FROM board_models WHERE id = 'smtsec-sip-e178a-d'`).Scan(&soc, &year); err != nil {
		t.Fatal(err)
	}
	if soc != "" || year != 2019 {
		t.Errorf("SIP-E178A/D: SoC %q, listed %d", soc, year)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_model_aliases WHERE model_id = 'smtsec-sip-e178a-d' AND code_norm = '`+NormCode("SIP-E178D")+`'`); n != 1 {
		t.Errorf("SIP-E178D answers to %d boards, want SIP-E178A/D", n)
	}
}

// Vatilon's boards join those Huishi's owners sent: by the code (H41 is
// PS03H's other name), by the marking it carries as an alias (T41Y is MF51G03Y-V1), and PA2, only
// probably MF5XG53N-V1, is a board of its own that the two link.
func TestAVatilonBoardJoinsTheOneAnOwnerSent(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO board_manufacturers (id, name) VALUES ('huishi', 'Huishi')`,
		`INSERT INTO board_models (id, manufacturer_id, model) VALUES
			('huishi-ps03h', 'huishi', 'PS03H'), ('huishi-mf51g03y-v1', 'huishi', 'MF51G03Y-V1'), ('mf5xgs3n-v1', 'huishi', 'MF5XG53N-V1')`,
		`INSERT INTO board_model_aliases (maker_id, code_norm, code_as_printed, model_id, source) VALUES
			('huishi', 'PS03H', 'PS03H', 'huishi-ps03h', 'contributor'), ('huishi', 'H41', 'H41', 'huishi-ps03h', 'contributor'),
			('huishi', 'MF51G03Y-V1', 'MF51G03Y-V1', 'huishi-mf51g03y-v1', 'contributor'),
			('huishi', 'MF5XG53N-V1', 'MF5XG53N-V1', 'mf5xgs3n-v1', 'contributor')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	created, err := im.FromSnapshot(ctx, donor(t, "vatilon",
		model("huishi", "H41", nil), model("huishi", "T41Y", map[string]any{"aliases": []string{"MF51G03Y-V1"}}), model("huishi", "PA2", nil),
		model("huishi", "H54", map[string]any{"soc_label": "Hi3516CV610", "sensor": ""})))
	if err != nil {
		t.Fatal(err)
	}
	if created != 2 {
		t.Errorf("%d boards created, want PA2 and H54", created)
	}
	for code, want := range map[string]string{"H41": "huishi-ps03h", "T41Y": "huishi-mf51g03y-v1", "PA2": "huishi-pa2", "H54": "huishi-h54"} {
		if n := count(t, pool, `SELECT count(*) FROM board_units WHERE source = 'vatilon' AND model_id = $1`, want); n != 1 {
			t.Errorf("%s: %d units on %s, want 1", code, n, want)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM board_links WHERE kind = 'related' AND
		(model_id, target_model_id) IN (('huishi-pa2', 'mf5xgs3n-v1'), ('mf5xgs3n-v1', 'huishi-pa2'))`); n != 2 {
		t.Errorf("PA2 and MF5XG53N-V1: %d links, want one each way", n)
	}
}

// A Hikvision page covers several sub-models, and the catalogue has to answer
// to each: an owner of a DS-2CD2423G0-IW sends that marking and lands on the
// page's camera, not on a twin. The pages name no chip, so a
// camera is filed with none.
func TestAHikvisionCameraAnswersToItsSubModels(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	if _, err := im.FromSnapshot(ctx, donor(t, "hikvision",
		model("hikvision", "DS-2CD2423G0-I", map[string]any{
			"category": "Pro Series (EasyIP)", "soc_label": "", "sensor": "", "kind": "camera",
			"aliases":  []string{"DS-2CD2423G0-IW", "DS-2CD2423G0-I-W"},
			"original": []string{"en"}, "translated_from": "", "tags": []string{"discontinued"}}))); err != nil {
		t.Fatal(err)
	}
	var name, kind, soc string
	var aliases []string
	if err := pool.QueryRow(ctx, `SELECT f.name, f.aliases, m.kind, coalesce(m.soc, '') FROM board_models m JOIN board_manufacturers f ON f.id = m.manufacturer_id WHERE m.id = 'hikvision-ds-2cd2423g0-i'`).Scan(&name, &aliases, &kind, &soc); err != nil {
		t.Fatal(err)
	}
	if name != "Hikvision" || len(aliases) != 2 || aliases[0] != "海康威视" || aliases[1] != "HiLook" {
		t.Errorf("the camera's maker: %q, also %v", name, aliases)
	}
	if kind != "camera" || soc != "" {
		t.Errorf("the camera is a %q on %q, want a camera on no SoC", kind, soc)
	}
	for _, marking := range []string{"DS-2CD2423G0-I", "DS-2CD2423G0-IW", "ds-2cd2423g0-i w"} {
		s, err := Suggest(ctx, pool, "HiLook", marking, "")
		if err != nil {
			t.Fatal(err)
		}
		if s.MakerID != "hikvision" || s.Existing != "hikvision-ds-2cd2423g0-i" {
			t.Errorf("%s suggests maker %q, board %q", marking, s.MakerID, s.Existing)
		}
	}
}

// VStarcam's Wi-Fi and 4G models of one camera can have different chips, so each
// is a camera of its own; a chip named only by its family resolves to none, and
// the one an owner's camera gave stands.
func TestAVStarcamCameraKeepsItsOwnChip(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO board_manufacturers (id, name, aliases) VALUES ('vstarcam', 'Vstarcam', '{}')`,
		`INSERT INTO board_models (id, manufacturer_id, model, soc, soc_label, kind) VALUES ('vstarcam-c662', 'vstarcam', 'C662', 't23n', 'T23N', 'camera')`,
		`INSERT INTO board_model_aliases (maker_id, code_norm, code_as_printed, model_id, source) VALUES ('vstarcam', 'C662', 'C662', 'vstarcam-c662', 'club')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	camera := func(code, soc string) map[string]any {
		return model("vstarcam", code, map[string]any{"category": "Wi-Fi Camera", "soc_label": soc, "sensor": "", "kind": "camera",
			"original": []string{"zh"}, "translated_from": "zh"})
	}
	for range 2 {
		if _, err := im.FromSnapshot(ctx, donor(t, "vstarcam", camera("C662", ""), camera("CG622", "Hi3516CV610"), camera("CB65", "T23"))); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]string{"vstarcam-c662": "t23n T23N", "vstarcam-cg622": "hi3516cv610 Hi3516CV610", "vstarcam-cb65": " T23"} {
		var got string
		if err := pool.QueryRow(ctx, `SELECT coalesce(soc, '') || ' ' || coalesce(soc_label, '') FROM board_models WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s is on %q, want %q", id, got, want)
		}
	}
}

// Tiandy's list names no chip: a camera an owner sent keeps the chip and the
// board marking it came with, and gets its versions; a new one has none.
func TestATiandyCameraJoinsTheOneAnOwnerSent(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO board_manufacturers (id, name, aliases) VALUES ('tiandy', 'Tiandy', '{}')`,
		`INSERT INTO board_models (id, manufacturer_id, model, soc, soc_label, kind) VALUES ('tiandy-tc-c320n', 'tiandy', 'TC-C320N', 'gk7205v210', 'gk7205v210', 'camera')`,
		`INSERT INTO board_model_aliases (maker_id, code_norm, code_as_printed, model_id, source) VALUES ('tiandy', 'TC-C320N', 'TC-C320N', 'tiandy-tc-c320n', 'club'), ('tiandy', 'C2212610V1-0', 'C2212610V1.0', 'tiandy-tc-c320n', 'club')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	camera := func(code string) map[string]any {
		return model("tiandy", code, map[string]any{"category": "IP Camera", "soc_label": "", "sensor": "", "kind": "camera",
			"original": []string{"en"}, "translated_from": "en"})
	}
	for range 2 {
		if _, err := im.FromSnapshot(ctx, donor(t, "tiandy", camera("TC-C320N"), camera("TC-C32XN"))); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]string{"tiandy-tc-c320n": "gk7205v210 1 1", "tiandy-tc-c32xn": " 1 0"} {
		var got string
		if err := pool.QueryRow(ctx, `SELECT concat(coalesce(m.soc, ''), ' ',
			(SELECT count(*) FROM board_units u WHERE u.model_id = m.id AND u.source = 'tiandy'), ' ',
			(SELECT count(*) FROM board_model_aliases a WHERE a.model_id = m.id AND a.code_norm = 'C2212610V1-0'))
			FROM board_models m WHERE id = $1`, id).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("%s: chip, units, marking %q, want %q", id, got, want)
		}
	}
}

// A Uniview page covers a camera's lens variants, and the one an owner sent may
// be any of them: the page's camera is that board, chip and all, and its maker
// answers to the UNV on the housing.
func TestAUniviewCameraJoinsTheOneAnOwnerSent(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	for _, q := range []string{
		`INSERT INTO board_manufacturers (id, name, aliases) VALUES ('uniview', 'Uniview', ARRAY['UNV', '宇视'])`,
		`INSERT INTO board_models (id, manufacturer_id, model, soc, kind) VALUES ('uniview-ipc2122lb-af40k-dl', 'uniview', 'IPC2122LB-AF40K-DL', 'ssc335', 'camera')`,
		`INSERT INTO board_model_aliases (maker_id, code_norm, code_as_printed, model_id, source) VALUES
			('uniview', 'IPC2122LB-AF40K-DL', 'IPC2122LB-AF40K-DL', 'uniview-ipc2122lb-af40k-dl', 'club')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	page := func(code string, aliases ...string) map[string]any {
		return model("uniview", code, map[string]any{"category": "EasyBasic Series", "soc_label": "", "sensor": "", "kind": "camera",
			"aliases": aliases, "original": []string{"en"}, "translated_from": ""})
	}
	for range 2 {
		if _, err := im.FromSnapshot(ctx, donor(t, "uniview", page("IPC2122LB-AF28K-DL", "IPC2122LB-AF40K-DL"), page("IPC3628LE-ADF28K-WP"))); err != nil {
			t.Fatal(err)
		}
	}
	if n := count(t, pool, `SELECT count(*) FROM board_models WHERE manufacturer_id = 'uniview'`); n != 2 {
		t.Errorf("%d Uniview cameras, want 2", n)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_units u JOIN board_models m ON m.id = u.model_id
		WHERE u.source = 'uniview' AND m.id = 'uniview-ipc2122lb-af40k-dl' AND m.soc = 'ssc335'`); n != 1 {
		t.Errorf("the page has %d units on the owner's camera, want 1", n)
	}
	s, err := Suggest(ctx, pool, "UNV", "IPC2122LB-AF28K-DL", "")
	if err != nil {
		t.Fatal(err)
	}
	if s.MakerID != "uniview" || s.Existing != "uniview-ipc2122lb-af40k-dl" {
		t.Errorf("the page's code suggests maker %q, board %q", s.MakerID, s.Existing)
	}
}

// The lab's camera reached the catalogue through a report before the snapshot
// did: importing it fills that board in, under the same id, and adds no twin.
func TestAHikvisionCameraFromAReportIsFoundByTheImport(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	tx, err := pool.Begin(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback(ctx)
	id, err := CreateModel(ctx, tx, NewModel{MakerID: "hikvision", MakerName: "Hikvision", ModelID: "hikvision-ds-2cd2423g0-i",
		Model: "DS-2CD2423G0-I", Kind: "camera", SoC: "Hi3516CV300", Aliases: []string{"2A067"}}, func(string) string { return "hi3516cv300" })
	if err != nil {
		t.Fatal(err)
	}
	if err := tx.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := im.FromSnapshot(ctx, donor(t, "hikvision",
		model("hikvision", "DS-2CD2423G0-I", map[string]any{
			"category": "Pro Series (EasyIP)", "soc_label": "", "sensor": "", "kind": "camera",
			"aliases":  []string{"DS-2CD2423G0-IW"},
			"original": []string{"en"}, "translated_from": ""}))); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_models WHERE manufacturer_id = 'hikvision'`); n != 1 {
		t.Errorf("%d Hikvision models, want the one", n)
	}
	var soc, kind string
	if err := pool.QueryRow(ctx, `SELECT coalesce(soc, ''), kind FROM board_models WHERE id = $1`, id).Scan(&soc, &kind); err != nil {
		t.Fatal(err)
	}
	// The snapshot names no chip; the owner's report did, and it stands.
	if soc != "hi3516cv300" || kind != "camera" {
		t.Errorf("after the import the camera is a %q on %q", kind, soc)
	}
	s, err := Suggest(ctx, pool, "Hikvision", "DS-2CD2423G0-IW", "")
	if err != nil {
		t.Fatal(err)
	}
	if s.Existing != id {
		t.Errorf("DS-2CD2423G0-IW finds %q, want %q", s.Existing, id)
	}
	s, err = Suggest(ctx, pool, "Hikvision", "2A067", "")
	if err != nil {
		t.Fatal(err)
	}
	if s.Existing != id {
		t.Errorf("the PCB marking finds %q, want %q", s.Existing, id)
	}
}

// Migration 056 makes the IPC8232SWC-WE a camera, moves the markings of
// C1L-2WN-G to the board it is, and says on each whose camera it is (#618).
func TestMigration056PutsTheRostelecomCamerasInOrder(t *testing.T) {
	pool, _ := imported(t)
	ctx := context.Background()
	sql, err := os.ReadFile("../db/migrations/056_board_uniview_rostelecom.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO board_manufacturers (id, name) VALUES ('uniview', 'Uniview')`,
		`INSERT INTO board_sources (id, name, url, note, ref, position) VALUES ('contributor', 'Board owners', 'https://x', '', '', 90) ON CONFLICT DO NOTHING`,
		`INSERT INTO board_models (id, manufacturer_id, model) VALUES ('uniview-ipc8232swc-we', 'uniview', 'IPC8232SWC-WE'),
			('uniview-ipc8232swc-we-b', 'uniview', 'IPC8232SWC-WE-B'), ('uniview-c1l-2wn-g', 'uniview', 'C1L-2WN-G')`,
		`INSERT INTO board_model_aliases (maker_id, code_norm, model_id, source, code_as_printed) VALUES
			('uniview', 'C1L-2WN-G', 'uniview-c1l-2wn-g', 'club', 'C1L-2WN-G'),
			('uniview', 'C1L-2WN-G-RU', 'uniview-ipc8232swc-we', 'club', 'C1L-2WN-G-RU'),
			('uniview', 'C1L-2WN', 'uniview-ipc8232swc-we', 'club', 'C1L-2WN')`,
		string(sql), string(sql),
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	for q, want := range map[string]string{
		`SELECT kind FROM board_models WHERE id = 'uniview-ipc8232swc-we'`:                                                                "camera",
		`SELECT string_agg(code_norm, ',' ORDER BY code_norm) FROM board_model_aliases WHERE model_id = 'uniview-ipc8232swc-we-b'`:        "C1L-2WN-G,C1L-2WN-G-RU",
		`SELECT string_agg(code_norm, ',' ORDER BY code_norm) FROM board_model_aliases WHERE model_id = 'uniview-ipc8232swc-we'`:          "C1L-2WN",
		`SELECT string_agg(model_id || ' ' || locale, ',' ORDER BY model_id, locale) FROM board_model_texts WHERE source = 'contributor'`: "uniview-ipc8232swc-we en,uniview-ipc8232swc-we ru,uniview-ipc8232swc-we zh,uniview-ipc8232swc-we-b en,uniview-ipc8232swc-we-b ru,uniview-ipc8232swc-we-b zh",
		`SELECT count(*)::text FROM board_model_texts WHERE source = 'contributor' AND text NOT LIKE '%' || chr(10) || '%'`:               "0",
	} {
		var got string
		if err := pool.QueryRow(ctx, q).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %q (%v), want %q", q, got, err, want)
		}
	}
	// The last contributed unit goes, and the source stays while it says this.
	im := &Importer{Pool: pool, Log: quiet(), Root: t.TempDir(), Resolve: supported}
	if err := im.prune(ctx, nil, true); err != nil {
		t.Fatal(err)
	}
	var kept bool
	if err := pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM board_sources WHERE id = 'contributor')`).Scan(&kept); err != nil || !kept {
		t.Errorf("the source is gone (%v), and its texts with no name to show", err)
	}
}

// Migration 070 parts the two Huishi cameras marked MF5XG53N-V1 (#699): the
// FH8852V201 one gets a board that never answers for the FH8852V200's SoC.
func TestMigration070PartsTheHuishiBoards(t *testing.T) {
	pool, _ := imported(t)
	ctx := context.Background()
	sql, err := os.ReadFile("../db/migrations/070_board_huishi_mf5xg53n.sql")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		string(sql), // a catalogue without the board: nothing to do
		`INSERT INTO board_manufacturers (id, name) VALUES ('fullhan', 'Fullhan'), ('huishi', 'Huishi')`,
		`INSERT INTO board_sources (id, name, url, note, ref, position) VALUES ('contributor', 'Board owners', 'https://x', '', '', 90) ON CONFLICT DO NOTHING`,
		`INSERT INTO board_models (id, manufacturer_id, model, soc, soc_label) VALUES
			('mf5xgs3n-v1', 'huishi', 'MF5XGS3N-V1', 'fh8852v200', 'Fullhan FH8852V200')`,
		`INSERT INTO board_model_aliases (maker_id, code_norm, model_id, source, code_as_printed) VALUES
			('fullhan', 'MF5XGS3N-V1', 'mf5xgs3n-v1', 'club', 'MF5XGS3N-V1'),
			('fullhan', 'PS03H', 'mf5xgs3n-v1', 'club', 'PS03H'),
			('fullhan', 'H41', 'mf5xgs3n-v1', 'club', 'H41')`,
		string(sql), string(sql),
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	for q, want := range map[string]string{
		`SELECT string_agg(concat_ws(' ', id, model, coalesce(soc, '-'), soc_label), ',' ORDER BY id) FROM board_models WHERE manufacturer_id = 'huishi'`: "huishi-ps03h PS03H - FH8852V201,mf5xgs3n-v1 MF5XG53N-V1 fh8852v200 Fullhan FH8852V200",
		`SELECT string_agg(concat_ws(' ', maker_id, code_norm, model_id), ',' ORDER BY code_norm) FROM board_model_aliases
			WHERE model_id IN ('mf5xgs3n-v1', 'huishi-ps03h')`: "huishi H41 huishi-ps03h,huishi MF5XG53N-V1 mf5xgs3n-v1,huishi PS03H huishi-ps03h",
		`SELECT string_agg(model_id || ' ' || locale, ',' ORDER BY model_id, locale) FROM board_model_texts WHERE source = 'contributor'`: "huishi-ps03h en,huishi-ps03h ru,huishi-ps03h zh,mf5xgs3n-v1 en,mf5xgs3n-v1 ru,mf5xgs3n-v1 zh",
	} {
		var got string
		if err := pool.QueryRow(ctx, q).Scan(&got); err != nil || got != want {
			t.Errorf("%s: %q (%v), want %q", q, got, err, want)
		}
	}
}

// Migration 073 has the IPG-X6M-WEQ2 and the PCB it is built on name each
// other, once, and does nothing where the catalogue lacks either.
func TestMigration073LinksTheModuleToItsPCB(t *testing.T) {
	pool, root := imported(t)
	ctx := context.Background()
	sql, err := os.ReadFile("../db/migrations/073_board_x6m_weq2_pcb.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, `INSERT INTO board_sources (id, name, url, note, ref, position) VALUES ('contributor', 'Board owners', 'https://x', '', '', 90) ON CONFLICT DO NOTHING`); err != nil {
		t.Fatal(err)
	}
	links := func() string {
		t.Helper()
		if _, err := pool.Exec(ctx, string(sql)); err != nil {
			t.Fatal(err)
		}
		rows, err := pool.Query(ctx, `SELECT model_id || ' ' || kind || ' ' || label || ' ' || target_model_id FROM board_links WHERE source = 'contributor' ORDER BY 1`)
		if err != nil {
			t.Fatal(err)
		}
		got, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			t.Fatal(err)
		}
		return strings.Join(got, ",")
	}
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	if _, err := im.FromSnapshot(ctx, donor(t, "xiongmai", model("xiongmai", "IPG-X6M-WEQ2", nil))); err != nil {
		t.Fatal(err)
	}
	if got := links(); got != "" {
		t.Errorf("without the PCB: links %s, want none", got)
	}
	if _, err := im.FromSnapshot(ctx, donor(t, "cctvsp", model("xiongmai", "IPC-RM1-BLK650V200-3MD2A-WIFI-BLE", nil))); err != nil {
		t.Fatal(err)
	}
	links()
	if got, want := links(), "xiongmai-ipc-rm1-blk650v200-3md2a-wifi-ble on_pcb IPG-X6M-WEQ2 xiongmai-ipg-x6m-weq2,"+
		"xiongmai-ipg-x6m-weq2 pcb IPC-RM1-BLK650V200-3MD2A-WIFI-BLE xiongmai-ipc-rm1-blk650v200-3md2a-wifi-ble"; got != want {
		t.Errorf("links %s, want %s", got, want)
	}
	// The source stays while it has the links, with no unit or text left.
	if err := im.prune(ctx, nil, true); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_sources WHERE id = 'contributor'`); n != 1 {
		t.Errorf("%d contributor sources after the prune, want 1", n)
	}
}

// Migration 014 drops the family links relate() wrote once per source, and
// only those: a related link a source brings itself stays, and outranks a
// generated copy of it.
func TestMigration014DropsOnlyGeneratedCopies(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported,
		ExtraAliases: []Alias{{Maker: "xiongmai", Code: "53H20-S", Related: "IPG-53H20PL-S"}}}
	ctx := context.Background()
	for _, snap := range []fstest.MapFS{donor(t, "xiongmai", model("xiongmai", "IPG-53H20PL-S", nil)), donor(t, "cctvsp", model("xiongmai", "IPG-TEST-1", nil))} {
		if _, err := im.FromSnapshot(ctx, snap); err != nil {
			t.Fatal(err)
		}
	}
	// What the imports before relate() learned to leave a pair alone stored:
	// cctvsp's generated copies, both ways, and a related link cctvsp brings.
	for _, q := range []string{
		`INSERT INTO board_links (model_id, source, position, kind, label, target_model_id) VALUES ('xiongmai-53h20-s', 'cctvsp', 10000, 'related', 'IPG-53H20PL-S', 'xiongmai-ipg-53h20pl-s')`,
		`INSERT INTO board_links (model_id, source, position, kind, label, target_model_id) VALUES ('xiongmai-ipg-53h20pl-s', 'cctvsp', 10001, 'related', '53H20-S', 'xiongmai-53h20-s')`,
		`INSERT INTO board_links (model_id, source, position, kind, label, target_model_id) VALUES ('xiongmai-53h20-s', 'cctvsp', 1, 'related', 'the PL-S board', 'xiongmai-ipg-53h20pl-s')`,
	} {
		if _, err := pool.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	sql, err := os.ReadFile("../db/migrations/014_board_links_once.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pool.Exec(ctx, string(sql)); err != nil {
		t.Fatal(err)
	}
	rows, err := pool.Query(ctx, `SELECT model_id || ' ' || source || CASE WHEN position >= 10000 THEN ' generated' ELSE ' own' END FROM board_links WHERE kind = 'related' ORDER BY 1`)
	if err != nil {
		t.Fatal(err)
	}
	got, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatal(err)
	}
	if want := "xiongmai-53h20-s cctvsp own,xiongmai-ipg-53h20pl-s xiongmai generated"; strings.Join(got, ",") != want {
		t.Errorf("related links %v, want %s", got, want)
	}
	// And a re-import adds no generated copy beside the source's own link.
	if _, err := im.FromSnapshot(ctx, donor(t, "xiongmai", model("xiongmai", "IPG-53H20PL-S", nil))); err != nil {
		t.Fatal(err)
	}
	if n := count(t, pool, `SELECT count(*) FROM board_links WHERE kind = 'related' AND model_id = 'xiongmai-53h20-s'`); n != 1 {
		t.Errorf("%d related links on 53H20-S after a re-import, want the source's own", n)
	}
}

// A photo a source shows for several boards says how many, and a board's
// detail names the others; a picture only one board has, and a pinout with
// the same bytes as a shared photo, are not marked.
func TestASharedPhotoSaysSo(t *testing.T) {
	pool, root := imported(t)
	im := &Importer{Pool: pool, Log: quiet(), Root: root, Resolve: supported}
	ctx := context.Background()
	own := map[string]any{"files": []map[string]string{{"kind": "photo_front", "name": "own.jpg", "path": "files/b.jpg"}}}
	pin := map[string]any{"files": []map[string]string{{"kind": "pinout", "name": "pinout.jpg", "path": "files/a.jpg"}}}
	snap := donor(t, "xiongmai",
		model("xiongmai", "IPG-H100T-S-80", nil), model("xiongmai", "IPG-H131S-S-36", nil),
		model("xiongmai", "IPG-OWN-1", own), model("xiongmai", "IPG-PIN-1", pin))
	snap["files/b.jpg"] = &fstest.MapFile{Data: jpg(320, 240)}
	if _, err := im.FromSnapshot(ctx, snap); err != nil {
		t.Fatal(err)
	}
	// Another source carrying the same bytes for another board is its own
	// say: it does not add to what Xiongmai's catalogue shows.
	if _, err := im.FromSnapshot(ctx, donor(t, "cctvsp", model("xiongmai", "IPG-OTHER-9", nil))); err != nil {
		t.Fatal(err)
	}
	tree, err := Tree(ctx, pool, "en", "")
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, m := range tree["manufacturers"].([]*makerJSON) {
		for _, mo := range m.Models {
			for _, u := range mo.Units {
				for _, f := range u.Files {
					got[mo.ID+" "+f.Kind] = fmt.Sprint(f.Shared)
				}
			}
		}
	}
	for k, want := range map[string]string{
		"xiongmai-ipg-h100t-s-80 photo_other": "2", "xiongmai-ipg-h131s-s-36 photo_other": "2",
		"xiongmai-ipg-own-1 photo_front": "0", "xiongmai-ipg-pin-1 pinout": "0", "xiongmai-ipg-h131s-s-36 document": "0",
		"xiongmai-ipg-other-9 photo_other": "0",
	} {
		if got[k] != want {
			t.Errorf("%s: shared %q, want %s", k, got[k], want)
		}
	}
	d, err := ModelDetail(ctx, pool, "xiongmai-ipg-h131s-s-36", "en")
	if err != nil {
		t.Fatal(err)
	}
	bySource := d["shared_photos"].(map[string]map[string][]sharedBoard)
	shared := bySource["xiongmai"]
	if len(bySource) != 1 || len(shared) != 1 {
		t.Fatalf("shared photos %v, want Xiongmai's one", bySource)
	}
	for _, others := range shared {
		if len(others) != 1 || others[0].ID != "xiongmai-ipg-h100t-s-80" {
			t.Errorf("the others %v, want IPG-H100T-S-80 only (not the pinout's board, not cctvsp's)", others)
		}
	}
	if d, err := ModelDetail(ctx, pool, "xiongmai-ipg-own-1", "en"); err != nil || len(d["shared_photos"].(map[string]map[string][]sharedBoard)) != 0 {
		t.Errorf("a board's own photo is listed as shared: %v %v", d["shared_photos"], err)
	}
}
