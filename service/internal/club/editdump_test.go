package club

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"strings"
	"testing"
)

// partitionDump is a camera's flash as its owner keeps it when the flash is
// eMMC: ipctool's backup cannot read eMMC, so the partitions are read one by
// one from U-Boot or a programmer and kept as a tarball of images.
func partitionDump(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gw)
	for _, name := range []string{"gpt.img", "boot_a.img", "system_a.img"} {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: 16 << 10}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(bytes.Repeat([]byte{0x42}, 16<<10)); err != nil {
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

// A report sent without its dump takes one later (#456) -- but an archive of
// partition images is refused with where such a dump goes, not with how it
// fails to parse as ipctool's backup format.
func TestAnEditAddingAPartitionDumpSaysWhereItGoes(t *testing.T) {
	e := newEnv(t)
	ivan := e.signedIn(t, 777, "ivan_k", "198.51.100.1")
	_, out := ivan.send(t, map[string]string{"channel": "web", "maker": "MBK", "board": "IP4510A"},
		map[string][]byte{"photo": photo, "photo#2": photoN(2)})
	id := out["id"].(string)

	code, d := ivan.edit(t, id, map[string]string{"consent": "private"}, map[string][]byte{"backup": partitionDump(t)})
	if code != 400 {
		t.Fatalf("a partition dump as an edit: %d %v", code, d)
	}
	if msg := d["error"].(string); !strings.Contains(msg, "firmware") || !strings.Contains(msg, "partition") {
		t.Errorf("the refusal does not say what to do with partition images: %s", msg)
	}
}
