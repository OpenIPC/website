package club

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

// A member takes back a report no maintainer has accepted (#732): its files
// are deleted, a reviewer who still has it open cannot decide it, and the
// same files can be sent again. A published report, even one edited and
// waiting again, is a maintainer's to take down.
func TestAMemberWithdrawsAReportNeverPublished(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	ivan := e.signedIn(t, 777, "ivan_k", "198.51.100.1")
	petr := e.signedIn(t, 888, "petr", "198.51.100.2")
	maint := e.maintainer(t)
	files := map[string][]byte{"backup": bytes.Repeat([]byte{0x5a}, 1<<20), "note": []byte("# the camera\n"), "photo": photo}
	send := func() string {
		t.Helper()
		code, out := ivan.send(t, map[string]string{"channel": "web", "model": "anjoy-ms-j10", "note": "wrong dump"}, files)
		if code != 201 {
			t.Fatalf("send: %d %v", code, out)
		}
		return out["id"].(string)
	}
	withdraw := func(b *browser, id string) (int, map[string]any) {
		t.Helper()
		return b.json(t, "POST", "/api/v1/club/reports/"+id+"/withdraw", nil)
	}

	id := send()
	if r := e.status(t, ivan, id); r["withdrawable"] != true {
		t.Fatalf("not offered: %v", r)
	}
	var sums []string
	if err := e.pool.QueryRow(ctx, `SELECT array_agg(sha256) FROM report_files WHERE report_id = $1`, id).Scan(&sums); err != nil || len(sums) != 3 {
		t.Fatalf("files: %v %v", sums, err)
	}
	if code, _ := withdraw(petr, id); code != 404 {
		t.Errorf("another member's withdrawal: %d", code)
	}
	if code, _ := withdraw(e.browser("198.51.100.9"), id); code != 401 {
		t.Errorf("signed out: %d", code)
	}
	if code, d := withdraw(ivan, id); code != 200 || d["status"] != "withdrawn" {
		t.Fatalf("withdraw: %d %v", code, d)
	}
	r := e.status(t, ivan, id)
	if r["status"] != "withdrawn" || len(r["files"].([]any)) != 0 || r["note"] != nil || r["withdrawable"] != nil {
		t.Errorf("after: %v", r)
	}
	for _, sum := range sums {
		if ok, _ := e.api.Reports.Files.Has(sum); ok {
			t.Errorf("%s is still stored", sum)
		}
	}
	if code, _ := withdraw(ivan, id); code != 409 {
		t.Errorf("withdrawn twice: %d", code)
	}
	for _, decision := range []string{"publish", "reject"} {
		if code, d := maint.json(t, "POST", "/api/v1/club/review/"+id, map[string]any{"decision": decision}); code != 409 || !strings.Contains(d["error"].(string), "withdrawn") {
			t.Errorf("%s of a withdrawn report: %d %v", decision, code, d)
		}
	}

	// Sent again, asked about, and withdrawn instead of answered.
	id = send()
	if code, d := maint.json(t, "POST", "/api/v1/club/review/"+id, map[string]any{"decision": "ask", "note": "which board?"}); code != 200 {
		t.Fatalf("ask: %d %v", code, d)
	}
	if code, _ := withdraw(ivan, id); code != 200 {
		t.Errorf("withdrawing an asked report: %d", code)
	}

	// Published once: not its member's to withdraw, nor after an edit.
	id = send()
	if code, d := maint.json(t, "POST", "/api/v1/club/review/"+id, map[string]any{"decision": "publish"}); code != 200 {
		t.Fatalf("publish: %d %v", code, d)
	}
	if code, _ := withdraw(ivan, id); code != 409 {
		t.Errorf("a published report: %d", code)
	}
	if code, d := ivan.edit(t, id, map[string]string{"note": "edited"}, nil); code != 200 || d["status"] != "pending" {
		t.Fatalf("edit: %d %v", code, d)
	}
	if code, _ := withdraw(ivan, id); code != 409 {
		t.Errorf("published, edited and waiting again: %d", code)
	}
	if r := e.status(t, ivan, id); r["withdrawable"] != nil || len(r["files"].([]any)) != 3 {
		t.Errorf("a refused withdrawal changed it: %v", r)
	}
}
