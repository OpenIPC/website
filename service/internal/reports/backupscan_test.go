package reports

import (
	"archive/zip"
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"github.com/ulikunitz/xz"
	"github.com/ulikunitz/xz/lzma"
)

// Nothing here is anyone's: the passphrases, keys and tokens are made up,
// and spelled to say so.
const (
	fakePassphrase = "not-a-real-passphrase"
	// Long enough, and repetitive enough, that deflate compresses it.
	wpaConf = "ctrl_interface=/var/run/wpa_supplicant\nctrl_interface_group=0\nupdate_config=1\n\nnetwork={\n\tssid=\"TestNet\"\n\tpsk=\"" + fakePassphrase + "\"\n\tkey_mgmt=WPA-PSK\n\tproto=RSN\n\tpairwise=CCMP\n\tgroup=CCMP\n}\nnetwork={\n\tssid=\"TestNet\"\n\tkey_mgmt=NONE\n}\n"
)

// inodeNode is a JFFS2 inode node, as the kernel writes it in byte order e:
// data stored with compr (6 zlib, 2 rtime, 0 none) at offset 0 of inode
// ino, its CRCs right, padded to four bytes.
func inodeNode(e binary.ByteOrder, ino uint32, data []byte, compr byte) []byte {
	return fragmentNode(e, ino, 1, 0, data, compr)
}

// fragmentNode is inodeNode for the data at offset at of the file, written
// as version.
func fragmentNode(e binary.ByteOrder, ino, version, at uint32, data []byte, compr byte) []byte {
	var payload []byte
	switch compr {
	case jffs2Zlib:
		var b bytes.Buffer
		zw := zlib.NewWriter(&b)
		zw.Write(data)
		zw.Close()
		payload = b.Bytes()
	case jffs2Rtime:
		// rtime's simplest stream: each byte, repeated none.
		for _, c := range data {
			payload = append(payload, c, 0)
		}
	default:
		payload = data
	}
	h := make([]byte, 68)
	e.PutUint16(h[0:], 0x1985)
	e.PutUint16(h[2:], jffs2Inode|jffs2Accur)
	e.PutUint32(h[4:], uint32(68+len(payload)))
	e.PutUint32(h[8:], jffs2CRC(h[:8]))
	e.PutUint32(h[12:], ino)
	e.PutUint32(h[16:], version)
	e.PutUint32(h[20:], 0o100644) // mode
	e.PutUint32(h[28:], at+uint32(len(data)))
	e.PutUint32(h[44:], at)
	e.PutUint32(h[48:], uint32(len(payload)))
	e.PutUint32(h[52:], uint32(len(data)))
	h[56] = compr
	e.PutUint32(h[60:], jffs2CRC(payload))
	e.PutUint32(h[64:], jffs2CRC(h[:60]))
	n := append(h, payload...)
	for len(n)%4 != 0 {
		n = append(n, 0xff)
	}
	return n
}

// direntNode names inode ino in directory 1.
func direntNode(e binary.ByteOrder, ino uint32, name string) []byte {
	h := make([]byte, 40)
	e.PutUint16(h[0:], 0x1985)
	e.PutUint16(h[2:], jffs2Dirent|jffs2Accur)
	e.PutUint32(h[4:], uint32(40+len(name)))
	e.PutUint32(h[8:], jffs2CRC(h[:8]))
	e.PutUint32(h[12:], 1)
	e.PutUint32(h[16:], 1)
	e.PutUint32(h[20:], ino)
	h[28] = byte(len(name))
	h[29] = 8 // DT_REG
	e.PutUint32(h[32:], jffs2CRC(h[:32]))
	e.PutUint32(h[36:], jffs2CRC([]byte(name)))
	n := append(h, name...)
	for len(n)%4 != 0 {
		n = append(n, 0xff)
	}
	return n
}

// noise is what a compressed squashfs looks like to a scan: bytes with no
// text in them.
func noise(n int, seed int64) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

func scan(t *testing.T, dump []byte) []Finding {
	t.Helper()
	fs, err := ScanBackup(bytes.NewReader(dump), int64(len(dump)))
	if err != nil {
		t.Fatal(err)
	}
	return fs
}

// The Wi-Fi password a camera keeps in a JFFS2 partition is compressed
// there: a raw read of the dump does not see it, the backup check does,
// in either byte order, and says where without saying what.
func TestTheBackupCheckReadsInsideJFFS2(t *testing.T) {
	for _, e := range []binary.ByteOrder{binary.LittleEndian, binary.BigEndian} {
		node := inodeNode(e, 7, []byte(wpaConf), jffs2Zlib)
		part := append(append(noise(4096, 1), direntNode(e, 7, "wpa_supplicant.conf")...), node...)
		at := 4096 + len(direntNode(e, 7, "wpa_supplicant.conf"))
		part = append(part, bytes.Repeat([]byte{0xff}, 8192)...)
		dump := backupOf(fixture(t, "hi3516cv300-imx291.txt"), noise(65536, 2), part)
		if bytes.Contains(dump, []byte("psk=")) {
			t.Fatal("the node is not compressed")
		}
		fs := scan(t, dump)
		want := int64(len(dump) - len(part) + at)
		if len(fs) != 1 || fs[0] != (Finding{Kind: "wifi_psk", Offset: want, In: "jffs2 zlib"}) {
			t.Errorf("%v: %+v, want wifi_psk at %d", e, fs, want)
		}
		if j, _ := json.Marshal(fs); bytes.Contains(j, []byte(fakePassphrase)) {
			t.Errorf("the finding carries the value: %s", j)
		}
	}
}

// A SPI NAND read with its spare area has spare bytes between its pages, so
// a compressed node that crosses a page boundary is cut in the file. The
// check reads such a read as its data area, for both page sizes its size
// allows, and says where the node is in the file. A redaction, whose spans
// would be in the data area, does not try it.
func TestTheBackupCheckReadsANANDReadWithItsSpareArea(t *testing.T) {
	e := binary.LittleEndian
	node := append(direntNode(e, 7, "wpa_supplicant.conf"), inodeNode(e, 7, []byte(wpaConf), jffs2Zlib)...)
	at := len(direntNode(e, 7, "wpa_supplicant.conf"))
	for _, l := range [][2]int{{2048, 64}, {4096, 128}, {2048, 128}} {
		start := 10*l[0] - at - 40 // the compressed node runs over the end of page 9
		data := noise(1<<20, 3)
		copy(data[start:], node)
		var read []byte
		for p := 0; p < len(data); p += l[0] {
			read = append(append(read, data[p:p+l[0]]...), noise(l[1], int64(p))...)
		}
		if !flashImage(int64(len(read))) {
			t.Fatalf("%v: %d bytes is not a whole chip", l, len(read))
		}
		if fs, err := scanFlat(bytes.NewReader(read), int64(len(read)), false); err != nil || slices.ContainsFunc(fs.found, func(f Finding) bool { return f.Kind == "wifi_psk" }) {
			t.Fatalf("%v: read flat, the cut node is still found: %+v %v", l, fs.found, err)
		}
		d := dataArea{page: int64(l[0]), spare: int64(l[1])}
		want := Finding{Kind: "wifi_psk", Offset: d.inFile(int64(start + at)), In: "jffs2 zlib"}
		if fs := scan(t, read); !slices.Contains(fs, want) {
			t.Errorf("%v: %+v, want %+v", l, fs, want)
		}
		s, err := scanBackup(bytes.NewReader(read), int64(len(read)), true)
		if err != nil || redactable(s) {
			t.Errorf("%v: a redaction would try the read: %v", l, err)
		}
	}
}

// An ipctool backup whose total happens to be a NAND read's size with its
// spare area is still read flat: a secret where both page geometries would
// put spare bytes is found (OpenIPC/website#669, whose larger MaxBackup
// adds two such sizes).
func TestAnIpctoolBackupOfASpareAreaSizeIsReadFlat(t *testing.T) {
	yaml := "---\nchip:\n  vendor: Test\n"
	size := (1 << 20) / 32 * 33
	head := len(yaml) + 1 + 4
	part := noise(size-head, 5)
	raw := []byte("\x00wlanssid=TestNet\x00wlanpass=" + fakePassphrase + "\x00")
	at := 10*4224 + 4160 + 4 // spare in both 2048+64 and 4096+128 pages
	copy(part[at-head:], raw)
	b := backupOf(yaml, part)
	if len(b) != size || spareLayouts(int64(len(b))) == nil {
		t.Fatalf("%d bytes is not a spare-area size", len(b))
	}
	if _, err := ReadBackup(bytes.NewReader(b)); err != nil {
		t.Fatalf("not an ipctool backup: %v", err)
	}
	fs, err := ScanBackup(bytes.NewReader(b), int64(len(b)))
	if err != nil || !slices.ContainsFunc(fs, func(f Finding) bool { return f.Kind == "wifi_psk" && f.Offset >= int64(at) }) {
		t.Errorf("the backup's passphrase: %+v %v", fs, err)
	}
}

// A passphrase in any script is one: its UTF-8 characters do not cut the
// text it is read in, compressed or raw, nor where a chunk's end cuts one.
func TestTheBackupCheckReadsAPassphraseInAnyScript(t *testing.T) {
	conf := strings.Replace(wpaConf, fakePassphrase, "не-настоящий-пароль", 1)
	if fs := scan(t, append(noise(4096, 1), inodeNode(binary.LittleEndian, 7, []byte(conf), jffs2Zlib)...)); !slices.Equal(Kinds(fs), []string{"wifi_psk"}) {
		t.Errorf("compressed: %+v", fs)
	}
	raw := []byte("\x00wlanssid=TestNet\x00wlanpass=пароль-не-настоящий\x00")
	cut := bytes.Index(raw, []byte("п")) + 1 // inside its two bytes
	dump := append(noise(scanChunk-cut, 2), raw...)
	if fs := scan(t, dump); !slices.Equal(Kinds(fs), []string{"wifi_psk"}) {
		t.Errorf("across a chunk's end: %+v", fs)
	}
}

// A file JFFS2 wrote in fragments is read across them: a secret that one
// node's data starts and the next ends is found, in either order on the
// flash, compressed or not -- and fragments of two files are not joined.
func TestTheBackupCheckReadsAcrossAFilesFragments(t *testing.T) {
	// No secret whole on either side of the cut.
	creds := []byte(`{"Bucket":"b","accessKeySecret":"fake/secret/for/tests/only/0000"}`)
	key := []byte("-----BEGIN EC PRIVATE KEY-----\n" + strings.Repeat("RkFLRUtFWUZPUlRFU1RT", 4) + "\n-----END EC PRIVATE KEY-----\n")
	for _, c := range []struct {
		name string
		data []byte
		cut  int
		kind string
	}{
		{"a credential", creds, bytes.Index(creds, []byte("for/tests")), "cloud_credential"},
		{"a private key", key, 40, "private_key"},
	} {
		for _, compr := range []byte{jffs2Zlib, jffs2None} {
			first := fragmentNode(binary.LittleEndian, 5, 2, 0, c.data[:c.cut], compr)
			second := fragmentNode(binary.LittleEndian, 5, 3, uint32(c.cut), c.data[c.cut:], compr)
			for _, order := range [][][]byte{{first, second}, {second, first}} {
				dump := append(append(append(noise(2048, 1), order[0]...), noise(512, 2)...), order[1]...)
				if fs := scan(t, dump); !slices.Contains(Kinds(fs), c.kind) {
					t.Errorf("%s, compr %d: %+v", c.name, compr, fs)
				}
			}
			other := fragmentNode(binary.LittleEndian, 6, 3, uint32(c.cut), c.data[c.cut:], compr)
			if fs := scan(t, append(append(noise(2048, 1), first...), other...)); slices.Contains(Kinds(fs), c.kind) {
				t.Errorf("%s, compr %d: two files joined: %+v", c.name, compr, fs)
			}
		}
	}
}

// rtime nodes are read too; a node whose CRCs do not hold is no node, and
// is not inflated.
func TestTheBackupCheckReadsRtimeNodesAndOnlyRealNodes(t *testing.T) {
	creds := `{"Bucket":"b","accessKeyId":"FAKEACCESSKEYID0000","accessKeySecret":"fake/secret/for/tests/only/0000"}`
	node := inodeNode(binary.LittleEndian, 3, []byte(creds), jffs2Rtime)
	if fs := scan(t, append(noise(1000, 3), node...)); !slices.Equal(Kinds(fs), []string{"cloud_credential"}) || fs[0].In != "jffs2 rtime" {
		t.Errorf("rtime: %+v", fs)
	}
	bad := inodeNode(binary.LittleEndian, 7, []byte(wpaConf), jffs2Zlib)
	bad[70] ^= 0xff // the data, under its CRC
	if fs := scan(t, bad); len(fs) != 0 {
		t.Errorf("a node with a wrong CRC was read: %+v", fs)
	}
	// A partition in ipctool's backup starts wherever the YAML ends, so a
	// node's magic can straddle the chunk a scan reads at a time.
	node = inodeNode(binary.BigEndian, 7, []byte(wpaConf), jffs2Zlib)
	fs := scan(t, append(noise(scanChunk-1, 4), node...))
	if len(fs) != 1 || fs[0] != (Finding{Kind: "wifi_psk", Offset: scanChunk - 1, In: "jffs2 zlib"}) {
		t.Errorf("across a chunk's end: %+v", fs)
	}
}

// A node's data is inflated to the size its header gives and no further,
// and a header that claims more than a page's worth is not read at all.
func TestTheBackupCheckInflatesBounded(t *testing.T) {
	node := inodeNode(binary.LittleEndian, 7, []byte(strings.Repeat("#", 5000)+wpaConf), jffs2Zlib)
	binary.LittleEndian.PutUint32(node[52:], 4096) // dsize: the psk is past it
	binary.LittleEndian.PutUint32(node[64:], jffs2CRC(node[:60]))
	if fs := scan(t, node); len(fs) != 0 {
		t.Errorf("inflated past dsize: %+v", fs)
	}
	binary.LittleEndian.PutUint32(node[52:], maxNodeData+1)
	binary.LittleEndian.PutUint32(node[64:], jffs2CRC(node[:60]))
	if fs := scan(t, node); len(fs) != 0 {
		t.Errorf("a node over the bound was read: %+v", fs)
	}
}

// What is in the clear is found as it is: OpenIPC's U-Boot environment, a
// cloud's credentials, a PEM key, a dropbear key, a Xiongmai serial, a
// Gwell certificate's name -- each at its offset, across the chunk a scan
// reads at a time, and once.
func TestTheBackupCheckReadsTheRawDump(t *testing.T) {
	ed25519 := append(append([]byte("\x00\x00\x00\x0bssh-ed25519\x00\x00\x00\x40"), bytes.Repeat([]byte{0x5a}, 64)...), 0, 0)
	pieces := []struct {
		kind string
		b    []byte
	}{
		{"wifi_psk", []byte("bootdelay=1\x00wlanssid=TestNet\x00wlanpass=" + fakePassphrase + "\x00")},
		{"cloud_credential", []byte(`{"SecretId":"FAKESECRETID00000000","SecretKey":"fakeSecretKeyForTestsOnly0000"}`)},
		{"private_key", []byte("-----BEGIN EC PRIVATE KEY-----\n" + strings.Repeat("RkFLRUtFWUZPUlRFU1RT", 4) + "\n-----END EC PRIVATE KEY-----\n")},
		{"ssh_private_key", ed25519},
		{"cloud_id", []byte("\nSN:0123456789abcdefABCD\n")},
		{"device_certificate", direntNode(binary.LittleEndian, 9, "Certificate_ABCD.bin")},
		{"club_code", []byte("ls\nipctool upload --note club-AB12-CD34\n")},
	}
	var dump []byte
	want := map[string]int64{}
	for i, p := range pieces {
		gap := noise(300_000, int64(10+i))
		if i == 3 {
			// Its name across the first chunk's end.
			gap = noise(scanChunk-len(dump)-5, 9)
		}
		dump = append(append(dump, gap...), p.b...)
		at := int64(len(dump) - len(p.b))
		switch p.kind {
		case "wifi_psk":
			at += int64(bytes.Index(p.b, []byte("wlanpass")))
		case "cloud_credential":
			at += int64(bytes.Index(p.b, []byte("SecretId")))
		case "cloud_id":
			at++
		case "club_code":
			at += int64(bytes.Index(p.b, []byte("club-")))
		}
		want[p.kind] = at
	}
	fs := scan(t, append(dump, noise(1000, 99)...))
	got := map[string]int64{}
	for _, f := range fs {
		if _, dup := got[f.Kind]; dup && f.Kind != "cloud_credential" {
			t.Errorf("found twice: %+v", f)
		}
		if _, ok := got[f.Kind]; !ok {
			got[f.Kind] = f.Offset
		}
	}
	for k, at := range want {
		if got[k] != at {
			t.Errorf("%s at %d, want %d (%+v)", k, got[k], at, fs)
		}
	}
}

// A firmware image is full of the names of secrets with no secret beside
// them -- format strings, empty fields, a public key, a banner -- and a
// public dump of it must not be kept private for them.
func TestTheBackupCheckNeedsAValue(t *testing.T) {
	clean := strings.Join([]string{
		`psk="%s"`, `network={ ssid="%s" psk=%s }`, `"accessKeyId":"%s"`, `"sessionToken":""`, `callbackToken=`,
		`-----BEGIN RSA PRIVATE KEY-----`, `-----BEGIN PRIVATE KEY-----\n%s`, `uuid=%s`, `SN: none`, `uuid : General`,
		`SSID=%s Password=%s`, `wlanpass=`, `root::0:0:99999:7:::`, `root:x:0:0:root:/root:/bin/sh`,
		`club-%s`, `Usage: dropbearkey -t rsa|dss|ecdsa|ed25519`, `serialno=unknown`,
	}, "\x00")
	pub := append(append([]byte("\x00\x00\x00\x0bssh-ed25519\x00\x00\x00\x20"), bytes.Repeat([]byte{0x5a}, 32)...), 0, 0, 0, 0)
	dump := append(append(append(noise(3<<20, 5), clean...), pub...), noise(1<<20, 6)...)
	dump = append(dump, inodeNode(binary.LittleEndian, 4, []byte("hostname=camera\nnetwork={\n\tssid=\"x\"\n\tkey_mgmt=NONE\n}\n"), jffs2Zlib)...)
	dump = append(dump, direntNode(binary.LittleEndian, 0, "Certificate.bin")...) // removed
	if fs := scan(t, dump); len(fs) != 0 {
		t.Errorf("a clean dump: %+v", fs)
	}
}

// Publishing reads a dump shared publicly first and keeps it private,
// logged as the check's decision, when it holds a secret; a clean one is
// published as its sender chose; a reviewer who publishes the first as
// sent after all is not overruled by the next look.
func TestPublishingKeepsADumpWithSecretsPrivate(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	yaml := fixture(t, "hi3516cv300-imx291.txt")
	send := func(part []byte, ip string) string {
		rec, out := e.post(t, upload{fields: map[string]string{"consent": "public"},
			files: map[string][]byte{"backup": backupOf(yaml, part)}}, ip)
		if rec.Code != 201 {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		return out["id"].(string)
	}
	secret := send(append(noise(8192, 1), inodeNode(binary.LittleEndian, 7, []byte(wpaConf), jffs2Zlib)...), "203.0.113.70")
	clean := send(noise(8192, 2), "203.0.113.71")
	st := e.api.Store()
	d, err := st.Decide(ctx, secret, "publish", "maint", "", []string{"xiongmai-50h20l"}, Basis{}, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Backups) != 1 || !d.Backups[0].MadePrivate || !slices.Equal(d.Backups[0].Kinds, []string{"wifi_psk"}) {
		t.Errorf("decided: %+v", d.Backups)
	}
	if rec, _ := e.get(t, "/api/v1/reports/"+secret+"/files/1"); rec.Code != 404 {
		t.Errorf("the dump with a secret answered %d", rec.Code)
	}
	var by string
	if err := e.pool.QueryRow(ctx, `SELECT by FROM report_photo_reviews WHERE report_id = $1 AND position = 1 AND action = 'private'`, secret).Scan(&by); err != nil || by != BackupCheckBy+", for maint" {
		t.Errorf("logged as %q: %v", by, err)
	}
	d, err = st.Decide(ctx, clean, "publish", "maint", "", []string{"xiongmai-50h20l"}, Basis{}, nil, nil, nil)
	if err != nil || len(d.Backups) != 0 {
		t.Fatalf("%+v %v", d.Backups, err)
	}
	if rec, _ := e.get(t, "/api/v1/reports/"+clean+"/files/1"); rec.Code != 200 {
		t.Errorf("the clean dump answered %d", rec.Code)
	}
	// A reviewer's word alone does not publish it as sent; with the
	// override it does, logged with what the check found, and the next
	// check leaves it.
	var refused ErrBackupSecrets
	if err := e.api.DecidePhoto(ctx, secret, 1, PhotoAsSent, nil, "maint"); !errors.As(err, &refused) || !slices.Equal(refused.Kinds, []string{"wifi_psk"}) {
		t.Fatalf("as_sent without the override: %v", err)
	}
	if rec, _ := e.get(t, "/api/v1/reports/"+secret+"/files/1"); rec.Code != 404 {
		t.Errorf("a refused as_sent published the dump: %d", rec.Code)
	}
	if err := e.api.DecidePhotoOver(ctx, secret, 1, PhotoAsSent, nil, "maint", true); err != nil {
		t.Fatal(err)
	}
	var over []string
	if err := e.pool.QueryRow(ctx, `SELECT overrides FROM report_photo_reviews WHERE report_id = $1 ORDER BY id DESC LIMIT 1`, secret).Scan(&over); err != nil || !slices.Equal(over, []string{"wifi_psk"}) {
		t.Errorf("logged overrides %v: %v", over, err)
	}
	cs, err := st.CheckBackups(ctx, secret, BackupCheckBy, false)
	if err != nil || len(cs) != 1 || cs[0].MadePrivate || cs[0].Kept != "published as sent over the check by maint" {
		t.Errorf("after the override: %+v %v", cs, err)
	}
	if ids, err := st.PublicBackups(ctx); err != nil || !slices.Equal(ids, []string{secret, clean}) {
		t.Errorf("public backups: %v %v", ids, err)
	}
}

// A dump published as sent before the check existed, or over fewer kinds
// than it finds now, is kept private by the next check; and a publish the
// decision then refuses leaves a dump as it was.
func TestTheBackupCheckIsDecidedWithThePublish(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	yaml := fixture(t, "hi3516cv300-imx291.txt")
	rec, out := e.post(t, upload{fields: map[string]string{"consent": "public"},
		files: map[string][]byte{"backup": backupOf(yaml, append(noise(8192, 1), inodeNode(binary.LittleEndian, 7, []byte(wpaConf), jffs2Zlib)...))}}, "203.0.113.72")
	if rec.Code != 201 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	id := out["id"].(string)
	st := e.api.Store()
	public := func() bool {
		var pub *string
		if err := e.pool.QueryRow(ctx, `SELECT public_sha256 FROM report_files WHERE report_id = $1 AND position = 1`, id).Scan(&pub); err != nil {
			t.Fatal(err)
		}
		return pub != nil
	}
	stale := -1
	if _, err := st.Decide(ctx, id, "publish", "maint", "", []string{"xiongmai-50h20l"}, Basis{}, nil, nil, &stale); !errors.Is(err, ErrChanged) {
		t.Fatalf("a stale decision: %v", err)
	}
	if !public() {
		t.Error("a refused decision kept the dump private")
	}
	var reviews int
	if err := e.pool.QueryRow(ctx, `SELECT count(*) FROM report_photo_reviews WHERE report_id = $1`, id).Scan(&reviews); err != nil || reviews != 0 {
		t.Errorf("a refused decision logged %d reviews: %v", reviews, err)
	}
	// As sent with nothing overridden: what an as_sent before the check
	// was. The check keeps it private all the same.
	if _, _, err := st.SetPhotoPublic(ctx, id, 1, PhotoAsSent, nil, "maint", nil, &DumpChecked{Sum: sumOf(t, e, id, 1)}); err != nil {
		t.Fatal(err)
	}
	cs, err := st.CheckBackups(ctx, id, BackupCheckBy, false)
	if err != nil || len(cs) != 1 || !cs[0].MadePrivate || public() {
		t.Errorf("an as_sent without the override: %+v %v", cs, err)
	}
	// Published as sent only as checked: another file is refused.
	if _, _, err := st.SetPhotoPublic(ctx, id, 1, PhotoAsSent, nil, "maint", nil, &DumpChecked{Sum: strings.Repeat("0", 64)}); !errors.Is(err, errDumpChanged) {
		t.Errorf("as_sent of a file not checked: %v", err)
	}
}

func sumOf(t *testing.T, e *env, id string, pos int) string {
	t.Helper()
	var sum string
	if err := e.pool.QueryRow(context.Background(), `SELECT sha256 FROM report_files WHERE report_id = $1 AND position = $2`, id, pos).Scan(&sum); err != nil {
		t.Fatal(err)
	}
	return sum
}

// A dump is known to hold nothing of its owner's only when the scan read
// all of it: a JFFS2 node compressed with LZO or LZMA, or any UBIFS, is
// what it cannot read, and says so. Zeroes and nodes it reads are not.
func TestTheBackupScanSaysWhatItCouldNotRead(t *testing.T) {
	whole := func(dump []byte) []string {
		t.Helper()
		found, unread, err := ScanBackupWhole(bytes.NewReader(dump), int64(len(dump)))
		if err != nil || len(found) != 0 {
			t.Fatalf("%v %v", found, err)
		}
		return unread
	}
	e := binary.LittleEndian
	read := append(append(noise(4096, 3), inodeNode(e, 7, []byte("nothing of anyone's here\n"), jffs2Zlib)...),
		inodeNode(e, 8, bytes.Repeat([]byte{0}, 64), jffs2Zero)...)
	if u := whole(read); len(u) != 0 {
		t.Errorf("zlib and zero nodes: %v", u)
	}
	const lzo = 7
	if u := whole(append(noise(4096, 4), inodeNode(e, 9, []byte("compressed with lzo, unread"), lzo)...)); !slices.Equal(u, []string{UnreadJFFS2}) {
		t.Errorf("an LZO node: %v", u)
	}
	ubifs := append(noise(4096, 5), 0x31, 0x18, 0x10, 0x06)
	ubifs = append(ubifs, noise(4092, 6)...)
	if u := whole(ubifs); !slices.Equal(u, []string{UnreadUBIFS}) {
		t.Errorf("UBIFS: %v", u)
	}
}

// A JFFS2 node the scan cannot read whole -- larger than the kernel writes,
// its data torn, or inflating short of what it says -- is unread, not clean.
func TestTheWholeScanCountsADamagedNodeUnread(t *testing.T) {
	e := binary.LittleEndian
	unread := func(dump []byte) []string {
		t.Helper()
		_, u, err := ScanBackupWhole(bytes.NewReader(dump), int64(len(dump)))
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	node := inodeNode(e, 7, []byte(wpaConf), jffs2Zlib)

	big := append([]byte{}, node...)
	e.PutUint32(big[52:], maxNodeData+1) // dsize
	e.PutUint32(big[64:], jffs2CRC(big[:60]))
	torn := append([]byte{}, node...)
	torn[70] ^= 0xff // the data, after its CRC was taken
	short := append([]byte{}, node...)
	e.PutUint32(short[52:], uint32(len(wpaConf)+100)) // says it holds more than it inflates to
	e.PutUint32(short[64:], jffs2CRC(short[:60]))

	for name, n := range map[string][]byte{"oversized": big, "torn": torn, "short": short} {
		if u := unread(append(noise(4096, 7), n...)); !slices.Contains(u, UnreadJFFS2Damaged) {
			t.Errorf("%s: %v", name, u)
		}
	}
}

// Outside the factory's images, a gzip stream is inflated and read, and an
// xz is unread; inside a squashfs or a uImage, both are the factory's.
func TestTheWholeScanReadsWhatIsCompressedOutsideTheFactorysImages(t *testing.T) {
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write([]byte(wpaConf))
	zw.Close()
	// zstd: what the scan still cannot read (an xz is read since #586)
	xz := append([]byte{0x28, 0xb5, 0x2f, 0xfd}, noise(200, 8)...)

	scanWhole := func(dump []byte) ([]Finding, []string) {
		t.Helper()
		f, u, err := ScanBackupWhole(bytes.NewReader(dump), int64(len(dump)))
		if err != nil {
			t.Fatal(err)
		}
		return f, u
	}
	if bytes.Contains(gz.Bytes(), []byte("psk=")) {
		t.Fatal("not compressed")
	}
	f, u := scanWhole(append(append(noise(4096, 9), gz.Bytes()...), noise(4096, 10)...))
	if len(f) != 1 || f[0].Kind != "wifi_psk" || f[0].In != "gzip" || len(u) != 0 {
		t.Errorf("gzip outside: %v %v", f, u)
	}
	if fs := scan(t, append(noise(4096, 9), gz.Bytes()...)); len(fs) != 0 {
		t.Errorf("the backup check now inflates gzip: %v", fs)
	}
	if _, u := scanWhole(append(noise(4096, 11), xz...)); !slices.Equal(u, []string{UnreadCompressed}) {
		t.Errorf("zstd outside: %v", u)
	}

	// a squashfs 4.0 superblock, its bytes_used covering what follows
	inside := append(append(gz.Bytes(), xz...), noise(1024, 12)...)
	sq := make([]byte, 96)
	copy(sq, "hsqs")
	binary.LittleEndian.PutUint16(sq[28:], 4)
	binary.LittleEndian.PutUint64(sq[40:], uint64(96+len(inside)))
	if f, u := scanWhole(append(append(noise(4096, 13), sq...), inside...)); len(f) != 0 || len(u) != 0 {
		t.Errorf("inside a squashfs: %v %v", f, u)
	}

	// a uImage header with its CRC
	ui := make([]byte, 64)
	binary.BigEndian.PutUint32(ui[0:], 0x27051956)
	binary.BigEndian.PutUint32(ui[12:], uint32(len(inside)))
	binary.BigEndian.PutUint32(ui[4:], crc32.ChecksumIEEE(ui))
	if f, u := scanWhole(append(append(noise(4096, 14), ui...), inside...)); len(f) != 0 || len(u) != 0 {
		t.Errorf("inside a uImage: %v %v", f, u)
	}
}

// A Tange Cloud camera keeps its serial and key in /config/tange_sn.txt on
// a JFFS2: the backup check knows the file by its name, so the dump is
// kept private and the maintainers' tools are not sent it. A line of the
// same shape in another file -- or a fragment's end that looks like one --
// is not taken for it.
func TestTheBackupCheckFindsATangeSerialFile(t *testing.T) {
	const line = "1A2B3CDEF45G,aB1cD2eF3gH4iJ5kL6mN7oP8qR9sT0uV"
	e := binary.LittleEndian
	for _, compr := range []byte{jffs2None, jffs2Zlib} {
		part := append(append(noise(4096, 21), direntNode(e, 9, "tange_sn.txt")...),
			inodeNode(e, 9, []byte(line), compr)...)
		fs := scan(t, append(part, bytes.Repeat([]byte{0xff}, 4096)...))
		if k := Kinds(fs); !slices.Equal(k, []string{"cloud_secret", "device_id"}) {
			t.Errorf("compr %d: %v", compr, k)
		}
		if j, _ := json.Marshal(fs); bytes.Contains(j, []byte("1A2B3CDEF45G")) {
			t.Errorf("the finding carries the value: %s", j)
		}
	}
	// A list's first fragment ending where a Tange line would.
	first := fragmentNode(e, 11, 1, 0, []byte("1A2B3CDEF45G,aB1cD2eF3gH4iJ5kL6mN7oP8q"), jffs2None)
	next := fragmentNode(e, 11, 1, 38, []byte(",more,fields\n"), jffs2None)
	part := append(append(append(noise(4096, 22), direntNode(e, 11, "list.csv")...), first...), next...)
	if fs := scan(t, append(part, bytes.Repeat([]byte{0xff}, 4096)...)); len(fs) != 0 {
		t.Errorf("a list taken for tange_sn.txt: %+v", fs)
	}
}

// A Xiongmai keeps its cloud serial in /mnt/mtd/Config/SerialNumber, the
// sixteen hex digits alone (r-jpkarre8): the backup check knows the file by
// its name.
func TestTheBackupCheckFindsAXiongmaiSerialFile(t *testing.T) {
	e := binary.LittleEndian
	for _, compr := range []byte{jffs2None, jffs2Zlib} {
		part := append(append(noise(4096, 23), direntNode(e, 23, "SerialNumber")...),
			inodeNode(e, 23, []byte("0123456789abcdef"), compr)...)
		fs := scan(t, append(part, bytes.Repeat([]byte{0xff}, 4096)...))
		if k := Kinds(fs); !slices.Equal(k, []string{"cloud_id"}) {
			t.Errorf("compr %d: %v", compr, k)
		}
	}
	// Another file's name, a file of that name holding something else, and
	// a serial in an inode no SerialNumber names.
	for _, c := range []struct {
		name string
		ino  uint32
		data string
	}{
		{"SerialNumbers.txt", 24, "0123456789abcdef"},
		{"SerialNumber", 25, "not a serial at all"},
		{"SerialNumber", 26, "0000000000000000"},
	} {
		part := append(append(noise(4096, 24), direntNode(e, c.ino, c.name)...),
			inodeNode(e, c.ino, []byte(c.data), jffs2None)...)
		if fs := scan(t, append(part, bytes.Repeat([]byte{0xff}, 4096)...)); len(fs) != 0 {
			t.Errorf("%s holding %q taken for the serial: %+v", c.name, c.data, fs)
		}
	}
	part := append(append(noise(4096, 25), direntNode(e, 27, "SerialNumber")...),
		inodeNode(e, 28, []byte("0123456789abcdef"), jffs2None)...)
	if fs := scan(t, append(part, bytes.Repeat([]byte{0xff}, 4096)...)); len(fs) != 0 {
		t.Errorf("another inode's data taken for the serial: %+v", fs)
	}
}

// A JOOAN keeps its serial in a raw partition, in a record that names nothing
// (r-fswz4azs): the backup check knows the record by its magic.
func TestTheBackupCheckFindsAJooanSerial(t *testing.T) {
	record := func(v string) []byte {
		return append([]byte("JOAN\x01\x00\x00\x00\x80\x02\xff\x00"+v), make([]byte, 64)...)
	}
	const serial = "ABCD1234EFGHJKLM567N"
	// Where an ipctool backup puts it, unaligned, and across two chunks' reads.
	for _, at := range []int{0x12f9, scanChunk - 2, scanChunk - 20} {
		fs := scan(t, append(append(bytes.Repeat([]byte{0xff}, at), record(serial)...), bytes.Repeat([]byte{0xff}, 4096)...))
		if len(fs) != 1 || fs[0].Kind != "cloud_id" || fs[0].Offset != int64(at) {
			t.Errorf("at %#x: %+v", at, fs)
		}
		if j, _ := json.Marshal(fs); bytes.Contains(j, []byte(serial)) {
			t.Errorf("the finding carries the value: %s", j)
		}
	}
	// The partition's other records, an empty one, and the name in a program.
	for _, v := range []string{"admin", "JA-A1B", "", "00000000000000000000", "ABCDEFGHJKLMNPQRSTUV", serial + "XYZ"} {
		if fs := scan(t, append(bytes.Repeat([]byte{0xff}, 4096), record(v)...)); len(fs) != 0 {
			t.Errorf("a record holding %q taken for the serial: %+v", v, fs)
		}
	}
}

// A secret repeated all over a dump -- the same Wi-Fi network in every
// node of a JFFS2 -- keeps a few findings of its kind and does not stop the
// scan: a different secret after them is still found, so a review that
// published the dump over the first kind cannot leave the second public.
func TestTheBackupCheckFindsALaterKindPastRepeats(t *testing.T) {
	var dump []byte
	for i := 0; i < 200; i++ {
		dump = append(dump, noise(64, int64(30+i))...)
		dump = append(dump, []byte("\x00network={\n\tssid=\"TestNet\"\n\tpsk=\""+fakePassphrase+"\"\n}\n\x00")...)
	}
	dump = append(dump, []byte("\x00root:$6$abcdefgh$0123456789abcdefghijklmnopqrstuvwxyzABCDEFGHIJ:19000:0:99999:7:::\n\x00")...)
	fs := scan(t, dump)
	if k := Kinds(fs); !slices.Equal(k, []string{"password_hash", "wifi_psk"}) {
		t.Errorf("kinds: %v", k)
	}
	n := 0
	for _, f := range fs {
		if f.Kind == "wifi_psk" {
			n++
		}
	}
	if n == 0 || n > maxPerKind {
		t.Errorf("%d wifi_psk findings kept, want 1..%d", n, maxPerKind)
	}
}

// Outside the factory's images an xz, an LZMA and a zip entry are read as
// a gzip is: a Wi-Fi password in one is found. Bytes that only look like
// an LZMA header (three of them and a guess) are noise, not unread; zstd
// and an encrypted zip entry are what the scan cannot read.
func TestTheWholeScanReadsXZLZMAAndZip(t *testing.T) {
	whole := func(dump []byte) ([]string, []string) {
		t.Helper()
		f, u, err := ScanBackupWhole(bytes.NewReader(dump), int64(len(dump)))
		if err != nil {
			t.Fatal(err)
		}
		return Kinds(f), u
	}
	var xzb, lzb, zipb bytes.Buffer
	xw, _ := xz.NewWriter(&xzb)
	xw.Write([]byte(wpaConf))
	xw.Close()
	lw, _ := lzma.NewWriter(&lzb)
	lw.Write([]byte(wpaConf))
	lw.Close()
	zw := zip.NewWriter(&zipb)
	f, _ := zw.Create("etc/wpa_supplicant.conf")
	f.Write([]byte(wpaConf))
	zw.Close()
	for name, stream := range map[string][]byte{"xz": xzb.Bytes(), "lzma": lzb.Bytes(), "zip": zipb.Bytes()} {
		if bytes.Contains(stream, []byte("psk=")) {
			t.Fatalf("%s: not compressed", name)
		}
		k, u := whole(append(append(noise(4096, 41), stream...), noise(4096, 42)...))
		if !slices.Equal(k, []string{"wifi_psk"}) || len(u) != 0 {
			t.Errorf("%s: %v %v", name, k, u)
		}
	}
	// An LZMA-shaped header over noise: not a stream.
	fake := append([]byte{0x5d, 0, 0, 0x80, 0, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}, noise(512, 43)...)
	if k, u := whole(append(noise(4096, 44), fake...)); len(k) != 0 || len(u) != 0 {
		t.Errorf("LZMA-shaped noise: %v %v", k, u)
	}
	// An encrypted zip entry: unread.
	enc := append([]byte{}, zipb.Bytes()...)
	enc[6] |= 1
	if _, u := whole(append(noise(4096, 45), enc...)); !slices.Equal(u, []string{UnreadCompressed}) {
		t.Errorf("an encrypted zip entry: %v", u)
	}
}

// What the stream readers refuse to count as read: an LZMA stream cut after
// it has given real output, a zip entry cut by the end of the dump or whose
// CRC does not match. A stored entry whose size is in the descriptor after
// it is read to that descriptor.
func TestTheWholeScanKnowsAStreamCutShort(t *testing.T) {
	whole := func(dump []byte) ([]string, []string) {
		t.Helper()
		f, u, err := ScanBackupWhole(bytes.NewReader(dump), int64(len(dump)))
		if err != nil {
			t.Fatal(err)
		}
		return Kinds(f), u
	}
	// LZMA of a long text, cut in the middle, then the dump going on.
	// varied, as a log is: a stream that compresses to almost nothing
	// fails before it gives anything, as noise does
	text := noise(100<<10, 50)
	for i, c := range text {
		text[i] = "abcdefghij klmnop\nqrstuvwxyz"[int(c)%28]
	}
	var lz bytes.Buffer
	lw, _ := lzma.NewWriter(&lz)
	lw.Write(text)
	lw.Close()
	cut := lz.Bytes()[:lz.Len()/2]
	if _, u := whole(append(append(noise(4096, 51), cut...), noise(8192, 52)...)); !slices.Equal(u, []string{UnreadCompressed}) {
		t.Errorf("an LZMA stream cut short: %v", u)
	}

	// A stored entry with its sizes in a data descriptor.
	var zb bytes.Buffer
	zw := zip.NewWriter(&zb)
	f, _ := zw.CreateHeader(&zip.FileHeader{Name: "wpa_supplicant.conf", Method: zip.Store})
	f.Write([]byte(wpaConf))
	zw.Close()
	if zb.Bytes()[6]&8 == 0 {
		t.Fatal("the writer put no descriptor")
	}
	if k, u := whole(append(noise(4096, 53), zb.Bytes()...)); !slices.Equal(k, []string{"wifi_psk"}) || len(u) != 0 {
		t.Errorf("a stored entry with a descriptor: %v %v", k, u)
	}

	// A deflated entry, whole and then with its CRC wrong, and one cut.
	var db bytes.Buffer
	zw = zip.NewWriter(&db)
	f, _ = zw.CreateRaw(&zip.FileHeader{Name: "a.txt", Method: zip.Store, CRC32: 0xDEADBEEF,
		CompressedSize64: 12, UncompressedSize64: 12})
	f.Write([]byte("hello, world"))
	zw.Close()
	if _, u := whole(append(noise(4096, 54), db.Bytes()...)); !slices.Equal(u, []string{UnreadCompressed}) {
		t.Errorf("an entry whose CRC does not match: %v", u)
	}
	entry := db.Bytes()[:30+5+6] // header, name, half the data: the dump ends
	if _, u := whole(append(noise(4096, 55), entry...)); !slices.Equal(u, []string{UnreadCompressed}) {
		t.Errorf("an entry cut by the dump's end: %v", u)
	}
}
