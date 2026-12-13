package reports

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// What the lab cameras printed, with the banner extutils prints in front.
func TestRealOutputIsReadWithWhateverTheShellPrintedAroundIt(t *testing.T) {
	cases := []struct {
		file                     string
		chip, sensor, flash, mac string
	}{
		{"hi3516cv300-imx291.txt", "3516CV300", "Sony IMX291", "16M", "00:12:31:5e:e0:d2"},
		{"t31-sc2332.txt", "T31L", "", "", "38:01:46:a2:e6:38"},
		{"hi3516ev300-imx335.txt", "3516EV300", "Sony IMX335", "", "02:8f:5c:94:d7:e7"},
		{"xiongmai-50h20l-readme.yml", "3516CV300", "Sony IMX291", "8M", "00:12:89:12:88:e1"},
		// board: has model twice, the SoC board's and the vendor's.
		{"ssc37x-anjoy-mc800s5.yml", "SSC37X", "Sony IMX415", "16M", "02:12:34:56:78:9a"},
	}
	for _, c := range cases {
		raw := fixture(t, c.file)
		doc, f, err := Parse("root@camera:~# ipctool\r\n" + strings.ReplaceAll(raw, "\n", "\r\n") + "root@camera:~# ")
		if err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
		if !strings.HasPrefix(doc, "chip:") && !strings.HasPrefix(doc, "board:") {
			t.Errorf("%s: the document starts %q", c.file, doc[:20])
		}
		if strings.Contains(doc, "\r") || strings.Contains(doc, "GitHub plugin") || strings.Contains(doc, "root@camera") {
			t.Errorf("%s: the shell's text survived", c.file)
		}
		if f.ChipModel != c.chip || f.MAC != c.mac {
			t.Errorf("%s: chip %q mac %q", c.file, f.ChipModel, f.MAC)
		}
		if c.sensor != "" && f.Sensor != c.sensor {
			t.Errorf("%s: sensor %q, want %q", c.file, f.Sensor, c.sensor)
		}
		if c.flash != "" && f.FlashSize != c.flash {
			t.Errorf("%s: flash %q, want %q", c.file, f.FlashSize, c.flash)
		}
	}
	_, f, _ := Parse(fixture(t, "xiongmai-50h20l-readme.yml"))
	if f.BoardVendor != "Xiongmai" || f.BoardModel != "50H20L" || f.CloudID != "3beae2b40d84f889" || f.FlashID != "0xef4018" {
		t.Errorf("the Xiongmai board: %+v", f)
	}
}

func TestSomethingThatIsNotIpctoolOutputIsRefused(t *testing.T) {
	for _, raw := range []string{"", "hello", "board:\n  vendor: x\n", "chip: [unclosed\n"} {
		if _, _, err := Parse(raw); err == nil {
			t.Errorf("%q was accepted", raw)
		}
	}
}

// The public copy keeps everything that identifies the board's kind and
// nothing that identifies the board: MAC, die ID and cloud ID, in any
// spelling, anywhere in the text.
func TestThePublicCopyHasNoIdentifierInAnySpelling(t *testing.T) {
	const key = "k"
	doc, f, err := Parse(fixture(t, "hi3516ev300-imx335.txt"))
	if err != nil {
		t.Fatal(err)
	}
	pub := Redact(doc, f, key)
	if _, f2, err := Parse(pub); err != nil || f2.ChipModel != "3516EV300" || f2.Sensor != "Sony IMX335" {
		t.Fatalf("the redacted YAML no longer reads: %v %+v", err, f2)
	}
	for _, gone := range []string{"02:8f:5c:94:d7:e7", "02143906de0038e9c170030a8771e5942649f51410cf29e3"} {
		if strings.Contains(strings.ToLower(pub), gone) {
			t.Errorf("%s is in the public copy", gone)
		}
	}
	if !strings.Contains(pub, "<mac:"+Keyed(key, "mac", f.MAC)+">") {
		t.Error("the MAC's placeholder is missing")
	}
	log := "ethaddr=02:8F:5C:94:D7:E7\nMAC 02-8f-5c-94-d7-e7, raw 028f5c94d7e7, cisco 028f.5c94.d7e7, dotted 02.8f.5c.94.d7.e7\nchip id 0x02143906DE0038E9C170030A8771E5942649F51410CF29E3\n"
	got := Redact(log, f, key)
	if strings.Contains(strings.ToLower(got), "8f5c94") || strings.Contains(strings.ToLower(got), "0038e9c1") {
		t.Errorf("an identifier survived:\n%s", got)
	}
	_, x, _ := Parse(fixture(t, "xiongmai-50h20l-readme.yml"))
	if xp := Redact(fixture(t, "xiongmai-50h20l-readme.yml"), x, key); strings.Contains(xp, "3beae2b40d84f889") {
		t.Error("the Xiongmai cloud ID survived")
	}
}

func TestTheSameBoardHashesTheSameAndAZeroMACIsNoIdentifier(t *testing.T) {
	a := Facts{MAC: "02:8F:5C:94:D7:E7"}
	b := Facts{MAC: "02:8f:5c:94:d7:e7"}
	if a.IDHashes("k")["mac"] != b.IDHashes("k")["mac"] || a.IDHashes("k")["mac"] == a.IDHashes("other")["mac"] {
		t.Error("keyed hashes do not follow the board and the key")
	}
	if ids := (Facts{MAC: "00:00:00:00:00:00", DieID: "0x0", CloudID: "ffffffff"}).Identifiers(); len(ids) != 0 {
		t.Errorf("placeholders counted as identifiers: %v", ids)
	}
}

func backupOf(yaml string, parts ...[]byte) []byte {
	var b bytes.Buffer
	b.WriteString(yaml)
	b.WriteByte(0)
	for _, p := range parts {
		_ = binary.Write(&b, binary.LittleEndian, uint32(len(p)))
		b.Write(p)
	}
	return b.Bytes()
}

func TestABackupIsReadToItsLastByte(t *testing.T) {
	yaml := fixture(t, "hi3516cv300-imx291.txt")
	whole := backupOf(yaml, bytes.Repeat([]byte{1}, 4096), bytes.Repeat([]byte{2}, 100))
	b, err := ReadBackup(bytes.NewReader(whole))
	if err != nil {
		t.Fatal(err)
	}
	if b.YAML != yaml || len(b.Blocks) != 2 || b.Size() != 4196 {
		t.Errorf("read %d blocks, %d bytes", len(b.Blocks), b.Size())
	}
	for name, bad := range map[string][]byte{
		"cut short":   whole[:len(whole)-1],
		"no flash":    backupOf(yaml),
		"no NUL":      []byte(yaml),
		"empty block": backupOf(yaml, []byte{}),
		"stray bytes": append(append([]byte{}, whole...), 1, 2),
	} {
		if _, err := ReadBackup(bytes.NewReader(bad)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestTheCatalogueNamesTheChipAsIpctoolDoesNot(t *testing.T) {
	for in, want := range map[[2]string]string{
		{"HiSilicon", "3516CV300"}: "hi3516cv300", {"Goke", "7205V200"}: "gk7205v200",
		{"Ingenic", "T31L"}: "t31l", {"SigmaStar", "SSC335"}: "ssc335",
		{"Anyka", "AK39EV330"}: "ak3918ev330", {"", "AK39EV330"}: "ak3918ev330", {"Other", "AK39EV330"}: "ak39ev330",
		{"Anyka", "AK3918EV300"}: "ak3918ev300",
	} {
		if got := SoCID(in[0], in[1]); got != want {
			t.Errorf("%v: %q, want %q", in, got, want)
		}
	}
	if c := socCandidates("t31l"); len(c) != 2 || c[1] != "t31" {
		t.Errorf("t31l candidates %v", c)
	}
}

// A SigmaStar board prints chip-id, a Xiongmai one cloudId; a board with both
// has both redacted.
func TestBothBoardIdentifiersAreRedacted(t *testing.T) {
	yaml := "board:\n  vendor: X\n  cloudId: 3beae2b40d84f889\n  chip-id: 5a5a0123456789ab\nchip:\n  vendor: SigmaStar\n  model: SSC335\n"
	doc, f, err := Parse(yaml)
	if err != nil {
		t.Fatal(err)
	}
	pub := Redact(doc, f, "k")
	for _, v := range []string{"3beae2b40d84f889", "5a5a0123456789ab"} {
		if strings.Contains(pub, v) {
			t.Errorf("%s survived:\n%s", v, pub)
		}
	}
}

// SigmaStar boards print board.model twice: the SoC board's name from the
// chip, then the vendor's model. The vendor's is the one the catalogue knows.
func TestARepeatedKeyIsReadAsItsLastValue(t *testing.T) {
	doc, f, err := Parse(fixture(t, "ssc37x-anjoy-mc800s5.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if f.BoardVendor != "Anjoy" || f.BoardModel != "MC800S5" {
		t.Errorf("board: %q %q", f.BoardVendor, f.BoardModel)
	}
	// The document is kept as sent, both lines included.
	if !strings.Contains(doc, "INFINITY6C SSC027D-S01A") {
		t.Error("the stored document lost the first board.model")
	}
}

// A repeated key's earlier value is not the board's, but it is in the
// document: the public copy must not show it either.
func TestAnIdentifierARepeatedKeyShadowsIsRedactedToo(t *testing.T) {
	raw := strings.Replace(fixture(t, "ssc37x-anjoy-mc800s5.yml"),
		"  mac: \"02:12:34:56:78:9a\"\n", "  mac: \"02:aa:bb:cc:dd:ee\"\n  mac: \"02:12:34:56:78:9a\"\n", 1)
	doc, f, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.MAC != "02:12:34:56:78:9a" {
		t.Errorf("mac %q", f.MAC)
	}
	pub := Redact(doc, f, "k")
	for _, mac := range []string{"02:aa:bb:cc:dd:ee", "02:12:34:56:78:9a"} {
		if strings.Contains(pub, mac) {
			t.Errorf("%s is in the public copy", mac)
		}
	}
	if got, want := f.IDHashes("k")["mac"], Keyed("k", "mac", "02:12:34:56:78:9a"); got != want {
		t.Errorf("the mac hash is %s, not the board's own %s", got, want)
	}
}

// Without ipctool's output there are no facts to redact by, and a boot log
// or a U-Boot environment still carries the camera's MAC: any MAC written
// as six pairs is replaced, the same board hashing the same in either case.
func TestAMACIsRedactedWithoutIpctoolsOutput(t *testing.T) {
	env := "bootargs=mem=64M console=ttyAMA0\nethaddr=00:12:41:AB:cd:ef\nother=00-12-41-ab-cd-ef\nnone=00:00:00:00:00:00\n"
	got := Redact(env, Facts{}, "k")
	mark := "<mac:" + Keyed("k", "mac", "00:12:41:ab:cd:ef") + ">"
	if strings.Contains(strings.ToLower(got), "41:ab:cd") || strings.Contains(strings.ToLower(got), "41-ab-cd") ||
		strings.Count(got, mark) != 2 || !strings.Contains(got, "none=00:00:00:00:00:00") {
		t.Errorf("redacted:\n%s", got)
	}
}

// A long name keeps its start and its end: what it is (a pinout, #474) and
// what it holds.
func TestALongFileNameKeepsBothEnds(t *testing.T) {
	n := fileName("pinout-"+strings.Repeat("x", 200)+".png", "photo", 1)
	if len(n) != 120 || !strings.HasPrefix(n, "pinout-") || !strings.HasSuffix(n, "x.png") {
		t.Errorf("%d %q", len(n), n)
	}
	if n := fileName("pinout.PNG", "photo", 1); n != "pinout.PNG" {
		t.Errorf("%q", n)
	}
}

// A stock camera's log names its vendor-cloud identity itself -- Xiongmai's
// serial a dozen ways, UBIA's gUID and the access point named after it --
// and the public copy carries none of it without ipctool's output, the
// serial hashing as ipctool's cloudId would; a Tange camera's uuid, key and
// DID. The values here are made up in the shapes r-7tb674nu, r-sfbcnir8 and
// r-e34zcasq carried.
func TestAVendorCloudIDATextNamesIsRedacted(t *testing.T) {
	const serial = "0f1e2d3c4b5a6978qrst"
	log := strings.Join([]string{
		"[INF]--- use v3 SN --- SN:0f1e2d3c4b5a6978qrsxt_common_init",
		`[INF]GetNatServerFromMyDNS from[178.170.194.200] ;for uuid[` + serial + `]=[45.255.134.145]`,
		`[INF]rps set config:{ "authcode" : "` + serial + `", "uuid" : "` + serial + `" }`,
		`msg:{ "CapsCenter" : { "Body" : { "CloudCryNum" : "a1bC2dE3", "DevInfo" : { "CRC" : 5507, "Data" : "Zm9vYmFyMTIzNDU2Nzg5MA==", "Key" : "31415926" }, "NewVersionSN" : "` + serial + `", "SerialNumber" : "` + serial + `" } } }`,
		`{"UUID":"` + serial + `","DevID":"000749O71001014060000200","DevType":"IPC"}`,
		"Transport: vv_nat_init successful UUID=[" + serial + "]",
		"[ULOG_INFO]ubia_get_local_mgmt[5243] local gUID:ABCD1EFG2HIJ3KLM4NOP PKG:122 ModelNum:842!",
		"[ULOG_INFO]ubia_load_user_conf[4626] ###############AP:UCon_ABCD      len:9",
		"SN file read success, uuid=Q7RT9XKC2M, key=k3yS3cr3tXz",
		"[NORM][platform_start/548] Get sn:Q7RT9XKC2M,k3yS3cr3tXz",
		"DID          :[TANGE-000123-ABCDE]",
		"printf(\"uuid[%s]\"), SN: none, did not start",
	}, "\n")
	got := Redact(log, Facts{}, "k")
	for _, gone := range []string{"0f1e2d3c4b5a6978", "a1bC2dE3", "Zm9vYmFyMTIzNDU2Nzg5MA==", "31415926", "ABCD1EFG2HIJ3KLM4NOP", "UCon_ABCD", "Q7RT9XKC2M", "k3yS3cr3tXz", "TANGE-000123-ABCDE"} {
		if strings.Contains(got, gone) {
			t.Errorf("%s survived:\n%s", gone, got)
		}
	}
	for _, kept := range []string{"000749O71001014060000200", "178.170.194.200", "uuid[%s]", "SN: none", "did not start", "_common_init"} {
		if !strings.Contains(got, kept) {
			t.Errorf("%s was taken out:\n%s", kept, got)
		}
	}
	mark := "<cloud_id:" + (Facts{CloudID: serial}).IDHashes("k")["cloud_id"] + ">"
	if n := strings.Count(got, mark); n != 8 {
		t.Errorf("the serial's placeholder %d times, not 8:\n%s", n, got)
	}
	if again := Redact(log, Facts{CloudID: serial}, "k"); again != got {
		t.Errorf("with ipctool's cloudId the copy differs:\n%s", again)
	}
}

// What a TRASSIR and a Reolink print of themselves, in the shapes r-iyu833qv,
// r-fn65gu3u and r-9vhtbwc5 carried, with made-up values. Each form is tried
// alone: in a whole log one form's value takes the others' with it.
func TestATrassirAndAReolinkIdentifiersAreRedacted(t *testing.T) {
	const license, serial, device, uid, key = "0123456789abcdef0123456789abcdef", "T1234AB5C6DEF789G012345678", "X1Y2M207Z012345678", "123456789ABCDEFG", "KEY7"
	for _, c := range []struct{ line, gone string }{
		{"license=" + license, license},
		{"[ipcam_authorize_license:125] license:" + license + " expired:0", license},
		{"serialno=" + serial, serial},
		{"exec[./dssl/tube 80 554 --model TR-X --device_id " + device + "]", device},
		{"<Uid>" + uid + "</Uid>", uid},
		{"Sp_init[Uid] = [" + uid + "]", uid},
		{"<Uidkey>" + key + "</Uidkey>", key},
		{"Sp_init[Uidkey] = [" + key + "]", key},
	} {
		if got := Redact(c.line, Facts{}, "k"); strings.Contains(got, c.gone) {
			t.Errorf("%s stayed: %s", c.gone, got)
		}
	}
	// Whole, even where it starts as a Xiongmai serial does.
	const xmLike = "0123456789abcdefWXYZ"
	for _, line := range []string{
		"serialno=" + xmLike + "_TAIL",
		"serialno=" + xmLike + "-TAIL",
		"--device_id " + xmLike + "_TAIL",
		"<Uid>" + xmLike + "-TAIL</Uid>",
		"Sp_init[Uid] = [" + xmLike + "_TAIL]",
	} {
		if got := Redact(line, Facts{}, "k"); strings.Contains(got, "TAIL") || strings.Contains(got, xmLike) {
			t.Errorf("%q left part of the ID: %s", line, got)
		}
	}
	// Taken out wherever the ID goes on to appear.
	got := Redact(strings.Join([]string{
		"--device_id " + device,
		"exec[qrencode TR-X_" + device + " -o www/logo/qrcode.png]",
		`and ssid "TR-` + device + `"`,
	}, "\n"), Facts{}, "k")
	if strings.Contains(got, device) {
		t.Errorf("the ID survived in what repeats it:\n%s", got)
	}
	// None of these names a camera.
	for _, line := range []string{
		"<WifiSSID></WifiSSID>",
		"[uid=11112222, driver=SStar 10/100 Ethernet Phy]",
		"mhal: module license 'PROPRIETARY' taints kernel.",
		"license authorize success expire:0",
		`## Error: "ivalicense" not defined`,
		"uToken.a                             1.00.000      SHA.B64411EB",
		"--model TR-X",
	} {
		if got := Redact(line, Facts{}, "k"); got != line {
			t.Errorf("%q became %q", line, got)
		}
	}
}

// What a Dahua's U-Boot environment (with a Tuya UUID and key) and a TP-Link's
// identity block, read out by an agent, say of the camera, in the shapes
// r-6gvwnqed and r-zia9bn65 carried, with made-up values.
func TestADahuaATuyaAndATPLinkIdentifiersAreRedacted(t *testing.T) {
	const bsn, id, authkey = "1A23B45CDE67890", "1A2345BCDEFG01H", "Ab1Cd2Ef3Gh4Ij5Kl6Mn7Op8Qr9St0Uv"
	const serial, devID, hwID = "123456789012345", "00112233445566778899AABBCCDDEEFF00112233", "0123456789ABCDEF0123456789ABCDEF"
	const jcoID, jcoInfo = "30123456789", "jcoxa20180101abcdef0123456789abcdef0123456789abcdefyo7iphd"
	for _, c := range []struct{ line, gone string }{
		{"BSN=" + bsn, bsn},
		{"BSN=1A23B45C", "1A23B45C"},
		{"Serial number: " + serial + "-XYZ", "XYZ"},
		{"serial_no=" + serial + "_rev2", "rev2"},
		{"ID=" + id + "\r", id},
		{"- `BSN=" + bsn + "`, `ID=" + id + "`, `ethaddr=<mac:1>`", bsn},
		{"- `BSN=" + bsn + "`, `ID=" + id + "`, `ethaddr=<mac:1>`", id},
		{"AUTHKEY=" + authkey, authkey},
		{`authKey: "` + authkey + `"`, authkey},
		{`  dot_serial_num: "` + serial + `"`, serial},
		{"- MAC <mac:1>, serial " + serial + ", focalLength 4", serial},
		{"Serial number: " + serial, serial},
		{`  dev_id: "` + devID + `"`, devID},
		{`"deviceId":"` + devID + `"`, devID},
		{`  hw_id: "` + hwID + `"`, hwID},
		{`"hwId": "` + hwID + `"`, hwID},
		// A JCO camera's U-Boot environment (r-8dms3edt): each a line of
		// its own, and device_id again in bootargs.
		{"device_id=" + jcoID, jcoID},
		{"device_id=" + jcoID + "\r", jcoID},
		{"bootargs=console=ttyS0,115200n8r mem=64M device_id=" + jcoID + " ethaddr=<mac:1>", jcoID},
		{"devinfo=" + jcoInfo, jcoInfo},
		{"bootdelay=1\x00device_id=" + jcoID + "\x00devinfo=" + jcoInfo + "\x00", jcoID},
	} {
		if got := Redact(c.line, Facts{}, "k"); strings.Contains(got, c.gone) {
			t.Errorf("%s stayed: %s", c.gone, got)
		}
	}
	// The environment whole: each line goes, and the model it names stays.
	env := strings.Join([]string{
		"UUID=tuya0123456789abcdef", "AUTHKEY=" + authkey, "BSN=" + bsn,
		"HWID=IPC-HDW2230TP-AS:01:02:05:77:3B:00:01:10:01:00:04:320:00:00:00:00:00:01:00:00:80",
		"devalias=DH-IPC-HDW2230TP-AS-0280B", "ID=" + id,
	}, "\n")
	got := Redact(env, Facts{}, "k")
	for _, gone := range []string{"tuya0123456789abcdef", authkey, bsn, id} {
		if strings.Contains(got, gone) {
			t.Errorf("%s survived:\n%s", gone, got)
		}
	}
	for _, kept := range []string{"HWID=IPC-HDW2230TP-AS:01:02", "devalias=DH-IPC-HDW2230TP-AS-0280B"} {
		if !strings.Contains(got, kept) {
			t.Errorf("%s was taken out:\n%s", kept, got)
		}
	}
	// None of these names a camera.
	for _, line := range []string{
		"Serial: 8250/16550 driver, 4 ports, IRQ sharing disabled",
		"serial 8250-compatible UART",
		"serial8250.0: ttyS0 at MMIO 0x1f221000 (irq = 38, base_baud = 10800000) is a 16550A",
		"serial console enabled on ttyS000",
		"usb 1-1: SerialNumber: 0",
		"ID=0", "Product ID=0x8179",
		"hw_id = 0x12",
		"dev_id: 3",
		"PCI: dev_id=10ec8168",
		"device_id=3", "DEVINFO: 313E",
	} {
		if got := Redact(line, Facts{}, "k"); got != line {
			t.Errorf("%q became %q", line, got)
		}
	}
}

// ipctool's cloudId is often the sixteen digits alone; the log's longer
// spelling of the same serial is the same identifier, one placeholder,
// nothing of it left beside the mark.
func TestIpctoolsShortCloudIDAndTheLogsSerialAreOne(t *testing.T) {
	f := Facts{CloudID: "3beae2b40d84f889"}
	got := Redact("uuid[3beae2b40d84f889wxyz]\nSerialNumber : 3beae2b40d84f889wxyz\ncloud 3beae2b40d84f889\n", f, "k")
	mark := "<cloud_id:" + f.IDHashes("k")["cloud_id"] + ">"
	if strings.Count(got, mark) != 3 || strings.Contains(got, "wxyz") || strings.Contains(got, "3beae2b4") {
		t.Errorf("redacted:\n%s", got)
	}
}

// A Hikvision serial comes whole from prtHardInfo and as its last nine
// characters from the DSP's watermark line, and a log can have either: both
// are one placeholder, so two reports from one camera still read as one, and
// nothing of it stays. Its model and date go with it; the model elsewhere in
// the log does not.
func TestAHikvisionSerialIsOneIdentifierWholeOrShort(t *testing.T) {
	const tail = "E12345678"
	full := "Serial NO :DS-2CD2423G0-I20201024AAWR" + tail + " \n"
	// As the camera prints it: NUL bytes after the letter (lab unit, 2026-11).
	short := "[DSP][LOG]<12>[DSP]<waterMark.c><53>:ext_tag X,sn E\x00\x0012345678 \n"
	model := "dev_model:DS-2CD2423G0-I\n"
	both := Redact(model+full+short, Facts{}, "k")
	alone := Redact(short, Facts{}, "k")
	mark := "<hik_serial:" + Keyed("k", "hik_serial", tail) + ">"
	clean := Redact("ext_tag X,sn "+tail+" \n", Facts{}, "k")
	for name, got := range map[string]string{"both": both, "alone": alone, "without NULs": clean, "lower case": Redact(strings.ToLower(short), Facts{}, "k")} {
		if !strings.Contains(got, mark) {
			t.Errorf("%s: no %s in:\n%q", name, mark, got)
		}
		if strings.Contains(got, "12345678") || strings.Contains(got, "20201024") {
			t.Errorf("%s: the serial stayed:\n%s", name, got)
		}
	}
	if n := strings.Count(both, mark); n != 2 {
		t.Errorf("the placeholder %d times, not 2:\n%s", n, both)
	}
	if !strings.Contains(both, model) {
		t.Errorf("the model line changed:\n%s", both)
	}
	if again := Redact(model+full+short, Facts{}, "k"); again != both {
		t.Errorf("not stable:\n%s", again)
	}
	// An iDS- camera, a slash in a recorder's model, HiLook's IPC- names.
	for _, s := range []string{"iDS-2CD7A46G0-IZHS20211130AACH" + tail, "DS-7604NI-K1/4P20190101CCRR" + tail, "IPC-B120-D20220312AAWR" + tail} {
		if got := Redact(s, Facts{}, "k"); got != mark {
			t.Errorf("%s reads as %s", s, got)
		}
	}
}

// The nine characters can also reach Redact as a cloud ID, from ipctool or
// from a line the cloud patterns know. They are still one identifier, and its
// NUL spelling is still found.
func TestAHikvisionSerialThatIsAlsoACloudID(t *testing.T) {
	const tail = "E12345678"
	watermark := "ext_tag X,sn E\x00\x0012345678 \n"
	mark := "<hik_serial:" + Keyed("k", "hik_serial", tail) + ">"
	for name, got := range map[string]string{
		"from ipctool":  Redact(watermark+"plain "+tail+"\n", Facts{CloudID: tail}, "k"),
		"from the text": Redact("sn: "+tail+"\n"+watermark, Facts{}, "k"),
	} {
		if strings.Contains(got, "12345678") {
			t.Errorf("%s: the serial stayed:\n%q", name, got)
		}
		if n := strings.Count(got, mark); n != 2 {
			t.Errorf("%s: the placeholder %d times, not 2:\n%q", name, n, got)
		}
		if strings.Contains(got, "<cloud_id:") {
			t.Errorf("%s: a second placeholder:\n%q", name, got)
		}
	}
}

// A file can name a different serial on every line, up to the upload limit.
// One pass takes a moment; a pass per serial would take many minutes.
func TestManyHikvisionSerialsAreOnePass(t *testing.T) {
	var b strings.Builder
	for i := 0; b.Len() < maxText; i++ {
		fmt.Fprintf(&b, "ext_tag X,sn E%08d \n", i)
	}
	start := time.Now()
	got := Redact(b.String(), Facts{}, "k")
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("%v for %d bytes", d, b.Len())
	}
	if strings.Contains(got, "sn E0") {
		t.Errorf("a serial stayed: %.80q", got)
	}
}

// What only looks like a Hikvision serial is left alone: a model with no
// serial, and a serial masked by hand.
func TestNotAHikvisionSerial(t *testing.T) {
	for _, s := range []string{"DS-2CD2423G0-I", "DS-2CD2423G0-I20201024AAWRXXXXXXXXX", "ext_tag X,sn XXXXXXXXX", "ext_tag X,sn #########"} {
		if got := Redact(s, Facts{}, "k"); got != s {
			t.Errorf("%q became %q", s, got)
		}
	}
}

// A value its sender masked by hand is no identifier: the #s it was masked
// with stay, and so do the log's other runs of them.
func TestAValueMaskedByHandIsLeftAlone(t *testing.T) {
	log := `{ "CloudCryNum" : "#######", "DevInfo" : { "Data" : "*********", "Key" : "31415926" } }` + "\n####### boot #######\n"
	got := Redact(log, Facts{}, "k")
	if strings.Count(got, "#######") != 3 || !strings.Contains(got, `"*********"`) || strings.Contains(got, "31415926") {
		t.Errorf("redacted:\n%s", got)
	}
}

// A Gwell (Yoosee) camera's boot log names the owner's Wi-Fi network and
// password, its P2P keys and passwords, and the object storage credentials
// its server hands it, in the shapes r-undyvyem carried, with made-up
// values. Each is taken out, a mark naming its kind in its place; the P2P
// ID stays an identifier, keyed.
func TestAGwellCamerasSecretsAreTakenOut(t *testing.T) {
	const (
		ssid, password = "HomeNet5", "pa55 w0rd@Home#"
		r1, r2         = "12345678", "87654321"
		r1x, r2x, pid  = "0xbc614e", "0x5397fb1", "0x1234abcd5678ef"
		guest, host    = "246813579", "135792468"
		keyID, secret  = "AKID1EXAMPLE2KEY3ID4", "s3cr3tEXAMPLEs3cr3tEXAMPLEs3cr3t"
		token, source  = "dG9rZW4tZXhhbXBsZS10b2tlbi1leGFtcGxl", "0123456789abcdef0123456789abcdef"
	)
	log := strings.Join([]string{
		"sChipInfo.dwR1=" + r1 + ", sChipInfo.dwR2=" + r2,
		"P2P: ID=24681357, R1=" + r1x + ", R2=" + r2x + " id=" + pid,
		"_convert_init_parm_cfg, devID=24681357, pcfg->devR1=" + r1 + ", pcfg->devR2=" + r2 + ", devType=7",
		"p2pc_unit_v2_init R1=" + r1 + " R2=" + r2,
		"sChipInfo.dwR1 = " + r1 + ", sChipInfo.dwR2: " + r2,
		"passwdSuper = 0, passwdGuest = " + guest + ", passwdHost=" + host,
		"vP2PSetMyPassword... dwPW=" + host + " pwdGuest=" + guest,
		"vP2PSetMyPassword... encodepwdHost=4011223344 encodepwdGuest=3011223344",
		"Init SSID=" + ssid + " , EncType=2, Password=" + password + " ",
		"Init SSID=Free-AP1 , EncType=0, Password= ",
		"[RDAWLAN_CFG80211]<wland_cfg80211_scan,949>  index:0: START scan bss:1,ssids->ssid_len:8,request->n_ssids:1, ssids->ssid=" + ssid,
		`NewBSS(BSSID:02:11:22:33:44:55, RSSI:-87, SSID:"` + ssid + `", PROBE_RSP)`,
		"<wland_cfg80211_connect,1440>  sme->ssid:" + ssid + ", sme->bssid:02:11:22:33:44:55, sme->channel:7",
		`resp_ctx.content:{"code":0,"data":{"did":24681357,"Data":{"accessKeyId":"` + keyID + `","accessKeySecret":"` + secret + `","sessionToken":"` + token + `","expiration":1794326939,"region":"ap-southeast-3"}}}`,
		`{"SecretId":"` + keyID + `","SecretKey":"` + secret + `","securityToken":"` + token + `","callbackToken":"` + token + `"}`,
		"GET /vas/ipc/gdev_vmode/upload/getCredential?source=" + source + "&dwID=24681357&action=CreatePicUpload HTTP/1.1",
		"echo " + password,
	}, "\n")
	got := Redact(log, Facts{}, "k")
	for _, gone := range []string{ssid, password, r1, r2, r1x, r2x, pid, guest, host, "4011223344", "3011223344", keyID, secret, token, source, "24681357", "33:44:55"} {
		if strings.Contains(got, gone) {
			t.Errorf("%s survived:\n%s", gone, got)
		}
	}
	for _, kept := range []string{
		"passwdSuper = 0", "Password= ", "ssids->ssid_len:8", "devType=7", `"expiration":1794326939`, `"region":"ap-southeast-3"`,
		"Init SSID=<wifi_ssid> , EncType=2, Password=<wifi_password> \n", "echo <wifi_password>",
		"P2P: ID=<cloud_id:", "R1=<p2p_key>, R2=<p2p_key> id=<p2p_key>", "pwdGuest=<p2p_password>",
		`"accessKeyId":"<cloud_credential>"`, "getCredential?source=<cloud_credential>&",
	} {
		if !strings.Contains(got, kept) {
			t.Errorf("%q is not in:\n%s", kept, got)
		}
	}
}

// What wpa_supplicant's and hostapd's configurations, pasted into a note,
// say of the network.
func TestAWiFiConfigurationLosesItsNetworkAndPassword(t *testing.T) {
	conf := strings.Join([]string{
		"network={",
		`	ssid="My Home Net"`,
		`	psk="correct horse battery"`,
		"}",
		"network={",
		"	ssid=OfficeNet",
		"	psk=" + strings.Repeat("0123456789abcdef", 4),
		"}",
		"wpa_passphrase=hostapd pass phrase",
		"sae_password=saeSecret99",
		"wpa_key_mgmt=WPA-PSK",
		`{"ssid":"Esc\"aped Net","psk":"esc\"aped\\pass"}`,
		"wlan0: Associated with My Home Net, OfficeNet up",
	}, "\n")
	got := Redact(conf, Facts{}, "k")
	for _, gone := range []string{"My Home Net", "correct horse", "OfficeNet", "0123456789abcdef", "pass phrase", "saeSecret99", "aped"} {
		if strings.Contains(got, gone) {
			t.Errorf("%s survived:\n%s", gone, got)
		}
	}
	for _, kept := range []string{`ssid="<wifi_ssid>"`, `psk="<wifi_password>"`, "psk=<wifi_password>", "wpa_passphrase=<wifi_password>", "wpa_key_mgmt=WPA-PSK"} {
		if !strings.Contains(got, kept) {
			t.Errorf("%q is not in:\n%s", kept, got)
		}
	}
	// None of these is a secret: an oops's registers, an empty network.
	for _, line := range []string{
		"r0 : 00000000  r1 : c0a81234  r2 : 00012345  r3 : 00000001",
		"ssids->ssid=",
		"<WifiSSID></WifiSSID>",
		"bssidx:0",
	} {
		if got := Redact(line, Facts{}, "k"); got != line {
			t.Errorf("%q became %q", line, got)
		}
	}
}

// An AltoBeam driver prints the MAC in its efuse as hex bytes (r-w2ztptxv);
// it is the MAC ipctool reads, with the same mark.
func TestAMACAsHexBytesIsRedacted(t *testing.T) {
	const mac = "02:12:07:7c:d6:0b"
	line := "[atbm_log]:efuse data is [0x1,0x2d,0x1b,0x0,0x2:0x12:0x7:0x7C:0xd6:0xb]\n"
	mark := "<mac:" + Keyed("k", "mac", mac) + ">"
	for name, got := range map[string]string{
		"from ipctool":  Redact(line, Facts{MAC: mac}, "k"),
		"from the text": Redact(line, Facts{}, "k"),
	} {
		if !strings.Contains(got, "[0x1,0x2d,0x1b,0x0,"+mark+"]") {
			t.Errorf("%s: %s", name, got)
		}
	}
	if line := "efuse data is [0x0:0x0:0x0:0x0:0x0:0x0]"; Redact(line, Facts{}, "k") != line {
		t.Error("a zero MAC was redacted")
	}
}

// A MAC as twelve bare hex digits is known by the name before it
// (r-km7w3b8i's log), with the mark of the MAC written out; a number of
// that length named nothing so is not taken for one.
func TestANamedBareMACIsRedacted(t *testing.T) {
	const mac = "02:12:07:7c:d6:0b"
	mark := "<mac:" + Keyed("k", "mac", mac) + ">"
	for _, line := range []string{
		"[INFO][SWOVD ovd_client_init 2312][852] ---------mac-------0212077CD60B",
		"macID 0212077cd60b Match SUCCESS.",
		"mac_addr=0212077cd60b",
		"MAC ID 0212077CD60B",
		"MAC Address: 0212077cd60b",
	} {
		if got := Redact(line, Facts{}, "k"); !strings.Contains(got, mark) || strings.Contains(strings.ToLower(got), "077cd60b") {
			t.Errorf("%q became %q", line, got)
		}
	}
	for _, line := range []string{
		"hmac 0212077cd60b",
		"crc 0212077cd60b",
		"mac=000000000000",
		"mac 0212077cd60b0c0d",
		"machine 0212077cd60b",
	} {
		if got := Redact(line, Facts{}, "k"); got != line {
			t.Errorf("%q became %q", line, got)
		}
	}
}

// An SSID as wpa_supplicant's SME quotes it and as an AltoBeam driver
// brackets it (r-s3mztw34's log), however short.
func TestAnSSIDQuotedSinglyOrBracketedIsRedacted(t *testing.T) {
	log := strings.Join([]string{
		"[    7.565328] [atbm_log]:authen:(<mac:1>),ssid(HOMENET)",
		"SME: Trying to authenticate with <mac:1> (SSID='HOMENET' freq=2447 MHz)",
		"eth3: Trying to associate with <mac:1> (SSID='Home Net 5' freq=2447 MHz)",
	}, "\n")
	got := Redact(log, Facts{}, "k")
	if strings.Contains(got, "HOMENET") || strings.Contains(got, "Home Net") ||
		!strings.Contains(got, "ssid(<wifi_ssid>)") || !strings.Contains(got, "(SSID='<wifi_ssid>' freq=2447 MHz)") {
		t.Errorf("redacted:\n%s", got)
	}
	for _, line := range []string{"ssid()", "SSID='' freq=2447", "ssids->ssid_len:8"} {
		if got := Redact(line, Facts{}, "k"); got != line {
			t.Errorf("%q became %q", line, got)
		}
	}
}

// A Jooan camera's log names its network in hex, XORed with a constant, and
// plainly beside it (r-t2uz8x6m's log).
func TestAJooanLogsNetworkIsRedacted(t *testing.T) {
	log := strings.Join([]string{
		"[check_wifi_connect:2499]It's have wifi security,so don't scanning,security=WPA-PSK [2A0D0F07420C0716] [120303115216] ",
		"[check_wifi_connect:2517]wifi ssid(Home (5G) net) (pa(ss) w0rd) secrity(WPA-PSK) sMac()",
		"[_JOA_NETWORK_ScanAroundWifi:3952](0) ssid:(Next Door) mac:(XX:XX:XX:XX:XX:XX) security:2 channel:3 signal:-36",
	}, "\n")
	got := Redact(log, Facts{}, "k")
	for _, gone := range []string{"2A0D0F", "120303", "Home", "5G", "net)", "pa(ss", "w0rd", "Next", "Door"} {
		if strings.Contains(got, gone) {
			t.Errorf("%q is still in:\n%s", gone, got)
		}
	}
	for _, kept := range []string{"security=WPA-PSK [<wifi_ssid>] [<wifi_password>]", "wifi ssid(<wifi_ssid>) (<wifi_password>) secrity(WPA-PSK)", "ssid:<wifi_ssid> mac:("} {
		if !strings.Contains(got, kept) {
			t.Errorf("no %q in:\n%s", kept, got)
		}
	}
	for _, line := range []string{"security=0 [ok]", "security:2 channel:3", "wifi ssid() () secrity()"} {
		if got := Redact(line, Facts{}, "k"); got != line {
			t.Errorf("%q became %q", line, got)
		}
	}
}

// A MAC the text names is taken out of a UUID that ends in it, whichever
// way it is named (r-4s8ue3kz's log); another UUID stays.
func TestANamedMACIsRedactedInAUUID(t *testing.T) {
	mark := "<mac:" + Keyed("k", "mac", "02:cf:89:1d:e9:79") + ">"
	const ble = "00001800-0000-1000-8000-00805f9b34fb"
	for _, named := range []string{"mac = 02cf891de979", "ethaddr=02:CF:89:1D:E9:79", "02-cf-89-1d-e9-79", "efuse [0x2:0xcf:0x89:0x1d:0xe9:0x79]"} {
		got := Redact("uuid is 1df2e14e-1dd2-11b2-8323-02CF891de979 and "+named+"\nservice "+ble+"\n", Facts{}, "k")
		if !strings.Contains(got, "uuid is 1df2e14e-1dd2-11b2-8323-"+mark+" and") || strings.Count(got, mark) != 2 || !strings.Contains(got, ble) {
			t.Errorf("%q: redacted:\n%s", named, got)
		}
	}
	// Six groups of a longer identifier are no MAC.
	if line := "id 2d0:200:02:cf:89:1d:e9:79 1df2e14e-1dd2-11b2-8323-02cf891de979"; Redact(line, Facts{}, "k") != line {
		t.Errorf("%q became %q", line, Redact(line, Facts{}, "k"))
	}
	if line := "service " + ble; Redact(line, Facts{}, "k") != line {
		t.Error("a UUID alone was changed")
	}
}

// A MAC percent-encoded in a URL (r-bxuf57u3's updater request) has the
// same mark as the MAC written out.
func TestAPercentEncodedMACIsRedacted(t *testing.T) {
	const mac = "02:12:07:7c:d6:0b"
	line := "version.json?fw_env=prod&mac_address=02%3A12%3A07%3a7C%3Ad6%3A0b&model=x\n"
	mark := "<mac:" + Keyed("k", "mac", mac) + ">"
	for name, got := range map[string]string{
		"from ipctool":  Redact(line, Facts{MAC: mac}, "k"),
		"from the text": Redact(line, Facts{}, "k"),
	} {
		if !strings.Contains(got, "&mac_address="+mark+"&model=x") {
			t.Errorf("%s: %s", name, got)
		}
	}
	for _, line := range []string{
		"mac_address=00%3A00%3A00%3A00%3A00%3A00",
		"mac_address=ff%3AFF%3Aff%3Aff%3Aff%3Aff",
		"hwid=2D0%3A01%3A02%3A03%3A04%3A05%3A06%3A07",
	} {
		if got := Redact(line, Facts{}, "k"); got != line {
			t.Errorf("%q became %q", line, got)
		}
	}
}

// Six pairs inside a longer colon run are no MAC: a Dahua hardware ID
// (r-wzjhqxvu's note). A MAC in its usual places still is.
func TestALongerColonRunIsNoMAC(t *testing.T) {
	for _, line := range []string{
		"HWID IPC-HFW1000S-Model:01:02:02:23:21:00:01:00:00:00:00:2D0:00:00:00:00:00:01:00:00:200",
		"a:b:01:02:03:04:05:06",
		"a:01:02:03:04:05:06:07",
		"01-02-03-04-05-06-07-08",
	} {
		if got := Redact(line, Facts{}, "k"); got != line {
			t.Errorf("%q became %q", line, got)
		}
	}
	const mac = "00:12:41:ab:cd:ef"
	mark := "<mac:" + Keyed("k", "mac", mac) + ">"
	for _, line := range []string{
		"ethaddr=" + mac,
		"eth0      Link encap:Ethernet  HWaddr " + strings.ToUpper(mac) + "  ",
		`mac: "` + mac + `"`,
		"eth0:" + mac,
		"MAC " + mac + ": up",
		"MAC " + mac + ":8080",
	} {
		if got := Redact(line, Facts{}, "k"); !strings.Contains(got, mark) || strings.Contains(strings.ToLower(got), "ab:cd") {
			t.Errorf("%q became %q", line, got)
		}
	}
}

// /config/tange_sn.txt, a Tange Cloud camera's serial and key, "<SN>,<key>"
// on a line of its own with neither named, as r-7zfidjfk's flash held it
// (made-up values). Its logs' forms were already read.
func TestATangeSerialAndKeyFileIsRedacted(t *testing.T) {
	const sn, key = "1A2B3CDEF45G", "aB1cD2eF3gH4iJ5kL6mN7oP8qR9sT0uV"
	for _, text := range []string{sn + "," + key, sn + "," + key + "\r\n", "# cat /config/tange_sn.txt\n" + sn + "," + key + "\n#"} {
		got := Redact(text, Facts{}, "k")
		for _, gone := range []string{sn, key} {
			if strings.Contains(got, gone) {
				t.Errorf("%s survived:\n%s", gone, got)
			}
		}
	}
	// A list a log prints, or a pair inside a line, names no camera.
	for _, line := range []string{
		"CONFIG_CMDLINE,console=ttyS1",
		"ABCDEFGH1234,short",
		"x 1A2B3CDEF45G," + key,
	} {
		if got := Redact(line, Facts{}, "k"); got != line {
			t.Errorf("%q became %q", line, got)
		}
	}
}
