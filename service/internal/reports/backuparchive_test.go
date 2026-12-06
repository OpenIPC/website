package reports

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"net/http"
	"strings"
	"testing"
)

// partitionDump is a camera's flash as its owner keeps it when the camera's
// flash is eMMC: ipctool's backup cannot read eMMC (src/backup.c walks MTD),
// so the partitions are read one by one, from U-Boot or a programmer, and
// kept as a tarball of images. MBK-IP4510A's sender sent exactly this as the
// backup of a new-camera proposal and the report was refused with the parse
// error alone, which says nothing a sender can act on.
func partitionDump(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, p := range []struct {
		name string
		body []byte
	}{
		{"gpt.img", bytes.Repeat([]byte{0x11}, 16<<10)},
		{"boot_a.img", bytes.Repeat([]byte{0x22}, 64<<10)},
		{"system_a.img", bytes.Repeat([]byte{0x33}, 256<<10)},
	} {
		if err := tw.WriteHeader(&tar.Header{Name: p.name, Mode: 0o644, Size: int64(len(p.body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(p.body); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// A new camera proposed with photos and an eMMC partition dump: the dump is
// neither ipctool's backup nor a whole chip, and the refusal says where such
// a dump goes (firmware files) rather than how the parse failed.
func TestAProposalWithAPartitionDumpSaysWhereItGoes(t *testing.T) {
	e := newEnv(t)
	rec, out := e.post(t, upload{
		fields: map[string]string{"channel": "web", "maker": "MBK", "board": "IP4510A", "own_photos": "yes"},
		files: map[string][]byte{
			"photo":    jpeg,
			"boot_log": []byte("U-Boot 2017.09 (2020-10-17)\nDRAM: 509.7 MiB\n"),
			"backup":   partitionDump(t),
		}}, "203.0.113.9")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a partition dump with a proposal: %d %s", rec.Code, rec.Body)
	}
	msg := out["error"].(string)
	if !strings.Contains(msg, "firmware") || !strings.Contains(msg, "partition") {
		t.Errorf("the refusal does not say what to do with partition images: %s", msg)
	}
}

// A partition dump sent for a report that names no board either: the same
// refusal, not the whole-chip message that asks for a board the dump cannot
// name by itself.
func TestAPartitionDumpAloneIsRefusedWithWhereItGoes(t *testing.T) {
	e := newEnv(t)
	rec, out := e.post(t, upload{
		fields: map[string]string{"channel": "web"},
		files:  map[string][]byte{"backup": partitionDump(t)},
	}, "203.0.113.9")
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("a partition dump alone: %d %s", rec.Code, rec.Body)
	}
	msg := out["error"].(string)
	if !strings.Contains(msg, "firmware") || !strings.Contains(msg, "partition") {
		t.Errorf("the refusal does not say what to do with partition images: %s", msg)
	}
}

func TestArchiveDump(t *testing.T) {
	yaml := "chip:\n  vendor: Rockchip\n  model: rv1109\n"
	// What a partition dump arrives as, and what a firmware archive ships as.
	for name, b := range map[string][]byte{
		"gzip": partitionDump(t),
		"zip":  {0x50, 0x4b, 0x03, 0x04, 0x1e, 0x00},
		"xz":   {0xfd, '7', 'z', 'X', 'Z', 0x00, 0x01},
		"zstd": {0x28, 0xb5, 0x2f, 0xfd, 0x20, 0x00},
		"tar": func() []byte {
			var buf bytes.Buffer
			tw := tar.NewWriter(&buf)
			_ = tw.WriteHeader(&tar.Header{Name: "boot.img", Mode: 0o644, Size: 8})
			_, _ = tw.Write(bytes.Repeat([]byte{9}, 8))
			tw.Flush()
			return buf.Bytes()
		}(),
	} {
		if !archiveBytes(b) {
			t.Errorf("%s: not seen as an archive", name)
		}
	}
	// What is not an archive: ipctool's backup as it is sent, a whole chip
	// as a programmer reads it, ipctool's output.
	for name, b := range map[string][]byte{
		"ipctool backup": backupOf(yaml, bytes.Repeat([]byte{1}, 4096)),
		"whole chip":     bytes.Repeat([]byte{0xff}, 64<<10),
		"ipctool output": []byte(yaml),
		"empty":          nil,
	} {
		if archiveBytes(b) {
			t.Errorf("%s: seen as an archive", name)
		}
	}
}
