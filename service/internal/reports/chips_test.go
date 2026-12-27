package reports

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/OpenIPC/website/service/internal/boards"
)

func TestPartNumber(t *testing.T) {
	for _, c := range []struct{ vendor, model, want string }{
		{"HiSilicon", "3518EV200", "Hi3518EV200"}, {"HiSilicon", "Hi3516CV610-10B", "Hi3516CV610-10B"},
		{"Goke", "7205V300", "GK7205V300"}, {"SigmaStar", "SSC377", "SSC377"}, {"Ingenic", "T31X", "T31X"},
		{"Anyka", "AK3918AV100X", "AK3918AV100X"},
		{"SigmaStar", "SSC33X", ""}, {"HiSilicon", "unknown", ""}, {"", "", ""}, {"", "3518", ""},
	} {
		if got := partNumber(c.vendor, c.model); got != c.want {
			t.Errorf("%s %s: %q, want %q", c.vendor, c.model, got, c.want)
		}
	}
}

// A board no catalogue names a chip for shows the one its published,
// confirmed reports agree on, and stops when they no longer do; a chip a
// catalogue gave is never touched.
func TestABoardsChipFromItsReports(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	st := &Store{DB: e.pool}
	const bare, known = "xiongmai-50h20l", "xiongmai-chip-known"
	if _, err := e.pool.Exec(ctx, `UPDATE board_models SET soc = NULL, soc_label = NULL WHERE id = $1`, bare); err != nil {
		t.Fatal(err)
	}
	if _, err := e.pool.Exec(ctx, `INSERT INTO board_models (id, manufacturer_id, model, soc_label) VALUES ($1, 'xiongmai', 'CHIP-KNOWN', 'XM530')`, known); err != nil {
		t.Fatal(err)
	}
	send := func(ip string) string {
		t.Helper()
		rec, out := e.post(t, upload{fields: map[string]string{"channel": "agent", "tool": "test", "model": bare},
			files: map[string][]byte{"boot_log": []byte("U-Boot 2010.06 " + ip + "\n")}}, ip)
		if rec.Code != 201 {
			t.Fatal(rec.Body)
		}
		return out["id"].(string)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	im := &boards.Importer{Pool: e.pool, Log: slog.New(slog.NewTextHandler(io.Discard, nil)), Resolve: func(l string) string {
		if l == "hi3518ev200" {
			return l
		}
		return ""
	}}
	expect := func(when, soc, label, report string) {
		t.Helper()
		must(im.RefreshReportChips(ctx, st.PublishedChips))
		var s, l, r string
		must(e.pool.QueryRow(ctx, `SELECT coalesce(soc, ''), coalesce(soc_label, ''), coalesce(chip_from_report, '') FROM board_models WHERE id = $1`, bare).Scan(&s, &l, &r))
		if s != soc || l != label || r != report {
			t.Errorf("%s: %q %q from %q, want %q %q from %q", when, s, l, r, soc, label, report)
		}
		must(e.pool.QueryRow(ctx, `SELECT coalesce(soc_label, '') FROM board_models WHERE id = $1`, known).Scan(&l))
		if l != "XM530" {
			t.Errorf("%s: a catalogue's chip became %q", when, l)
		}
	}
	one, two := send("203.0.113.51"), send("203.0.113.52")
	must(st.SetChip(ctx, one, "HiSilicon", "3518EV200", "boot log", "test"))
	expect("before review", "", "", "")

	_, err := st.Decide(ctx, one, "publish", "test", "", []string{bare, known}, Basis{Certainty: Probable, Evidence: "looks like it"}, nil, nil, nil)
	must(err)
	expect("a probable link", "", "", "")
	must(st.SetCertainty(ctx, one, bare, Basis{Certainty: Confirmed}))
	must(st.SetCertainty(ctx, one, known, Basis{Certainty: Confirmed}))
	expect("confirmed", "hi3518ev200", "Hi3518EV200", one)

	version := func() (v string) {
		must(e.pool.QueryRow(ctx, `SELECT xmin::text FROM board_models WHERE id = $1`, bare).Scan(&v))
		return
	}
	before := version()
	expect("again", "hi3518ev200", "Hi3518EV200", one)
	if version() != before {
		t.Error("a refresh that changes nothing wrote the board")
	}

	must(st.SetChip(ctx, one, "Goke", "7205V200", "boot log, read again", "test"))
	expect("corrected", "", "GK7205V200", one)

	_, err = st.Decide(ctx, two, "publish", "test", "", []string{bare}, Basis{Certainty: Confirmed}, nil, nil, nil)
	must(err)
	expect("a second report without a chip", "", "GK7205V200", one)
	must(st.SetChip(ctx, two, "SigmaStar", "SSC377", "boot log", "test"))
	expect("two that disagree", "", "", "")
	_, err = st.Decide(ctx, one, "reject", "test", "", nil, Basis{}, nil, nil, nil)
	must(err)
	expect("the first rejected", "", "SSC377", two)
	_, err = st.Decide(ctx, two, "reject", "test", "", nil, Basis{}, nil, nil, nil)
	must(err)
	expect("both rejected", "", "", "")
}
