package wizard

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/OpenIPC/website/service/internal/catalogue"
	"github.com/OpenIPC/website/service/internal/firmware"
)

// The documents, pinned. testdata/documents.json holds each SoC's sha256 for
// the fixture catalogue and index; regenerate it with UPDATE_GOLDEN=1 after a
// deliberate change, and say in the commit what changed and why. When the
// previous exporter was retired, all 126 documents were checked to decode equal
// to its output, the release tag in download links aside.
type golden struct {
	Combinations int               `json:"combinations"`
	Files        map[string]string `json:"files"`
}

func TestDocumentsGolden(t *testing.T) {
	cat, idx := inputs(t)
	got := golden{Files: map[string]string{}}
	for _, soc := range cat.All() {
		body := Document(soc, idx)
		sum := sha256.Sum256(body)
		got.Files[soc.URLName] = hex.EncodeToString(sum[:])
		got.Combinations += strings.Count(string(body), `"sd_card_slot"`)
	}
	if os.Getenv("UPDATE_GOLDEN") != "" {
		raw, _ := json.MarshalIndent(got, "", "  ")
		if err := os.WriteFile("testdata/documents.json", append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile("testdata/documents.json")
	if err != nil {
		t.Fatal(err)
	}
	var want golden
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if got.Combinations != want.Combinations || len(got.Files) != len(want.Files) {
		t.Errorf("%d documents with %d combinations; the golden has %d and %d",
			len(got.Files), got.Combinations, len(want.Files), want.Combinations)
	}
	differ := 0
	for soc, sum := range got.Files {
		if want.Files[soc] != sum {
			differ++
			if differ <= 5 {
				t.Errorf("%s differs from the golden", soc)
			}
		}
	}
}

func inputs(t *testing.T) (*catalogue.Catalogue, *firmware.Index) {
	t.Helper()
	cat, err := catalogue.Load("../../../data/catalogue")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile("../firmware/testdata/release-index.json")
	if err != nil {
		t.Fatal(err)
	}
	idx, err := firmware.ParseIndex(raw)
	if err != nil {
		t.Fatal(err)
	}
	return cat, idx
}

func decode(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var d map[string]any
	if err := json.Unmarshal(body, &d); err != nil {
		t.Fatal(err)
	}
	return d
}

// withFit is the fixture index plus flash fits, as the builds tables give them.
func withFit(t *testing.T, fits map[string]firmware.Fit) *firmware.Index {
	t.Helper()
	_, idx := inputs(t)
	var assets []firmware.Asset
	for _, a := range idx.Assets() {
		assets = append(assets, a)
	}
	aliases := map[string]string{}
	for _, chip := range []string{"gk7205v210", "xm550"} {
		if b := idx.CanonicalBoard(chip); b != chip {
			aliases[chip] = b
		}
	}
	return firmware.NewIndex(idx.Build, assets, aliases, fits)
}

// #285: a Lite build made for 16 MB is never offered on an 8 MB chip or in the
// 8 MB layout, the page defaults to 16 MB, and it says what the build needs.
func TestEightMegabyteOnlyWhereTheBuildFits(t *testing.T) {
	cat, _ := inputs(t)
	// As the 2026-09-25 nightly reported them.
	fits := map[string]firmware.Fit{
		"hi3516cv500-lite": {FlashMB: 16, KernelKB: 1943, RootfsKB: 7864},
		"hi3516dv300-lite": {FlashMB: 16, KernelKB: 1930, RootfsKB: 7864},
		"hi3516av300-lite": {FlashMB: 16, KernelKB: 1932, RootfsKB: 7864},
		"ssc338q-lite":     {FlashMB: 16, KernelKB: 2025, RootfsKB: 6076},
		"ssc30kq-lite":     {FlashMB: 16, KernelKB: 2024, RootfsKB: 6076},
		"ssc30kd-lite":     {FlashMB: 16, KernelKB: 2024, RootfsKB: 6076},
		"gk7205v200-lite":  {FlashMB: 8, KernelKB: 1877, RootfsKB: 5116},
	}
	// Every other edition these boards publish is a 16 MB build too.
	_, base := inputs(t)
	for _, b := range []string{"hi3516cv500", "hi3516dv300", "hi3516av300", "ssc338q", "ssc30kq", "ssc30kd"} {
		for _, ed := range base.Releases(b, "nor") {
			if _, ok := fits[b+"-"+ed]; !ok {
				fits[b+"-"+ed] = firmware.Fit{FlashMB: 16, KernelKB: 2040, RootfsKB: 7900}
			}
		}
	}
	idx := withFit(t, fits)
	for _, slug := range []string{"hi3516cv500", "hi3516dv300", "hi3516av300", "ssc338q", "ssc30kq", "ssc30kd"} {
		soc := cat.SoC(slug)
		if soc == nil {
			t.Fatalf("%s is not in the catalogue", slug)
		}
		d := decode(t, Document(soc, idx))
		if d["default_flash_chip"] != "nor16m" {
			t.Errorf("%s: default chip %v, want nor16m", slug, d["default_flash_chip"])
		}
		if d["needs_flash_mb"] != float64(16) {
			t.Errorf("%s: needs_flash_mb %v, want 16", slug, d["needs_flash_mb"])
		}
		for _, c := range d["combinations"].([]any) {
			c := c.(map[string]any)
			if c["edition"] == "lite" && (c["flash_type"] == "nor8m" || c["partition_layout"] == "nor8m") {
				t.Errorf("%s: offers lite as %v/%v, which the build does not fit", slug, c["flash_type"], c["partition_layout"])
				break
			}
		}
	}
	d := decode(t, Document(cat.SoC("gk7205v200"), idx))
	if d["default_flash_chip"] != "nor8m" || d["needs_flash_mb"] != nil {
		t.Errorf("gk7205v200 fits 8 MB and must still default to it: %v, %v", d["default_flash_chip"], d["needs_flash_mb"])
	}
	eight := 0
	for _, c := range d["combinations"].([]any) {
		if c.(map[string]any)["flash_type"] == "nor8m" {
			eight++
		}
	}
	if eight == 0 {
		t.Error("gk7205v200 lost its 8 MB combinations")
	}
}

// #593: a Lite build whose rootfs outgrew the fixed slots' 5120 KiB ships only
// its split package, and is installed and offered on 8 MB as the split image it
// fits -- on the SoCs moved to the split layout with it (hi3516cv100,
// hi3516cv200, hi3518cv100) and on hi3516ev300, split-only since #491.
func TestSplitLiteOffersEightMegabytes(t *testing.T) {
	cat, idx := inputs(t)
	for _, slug := range []string{"hi3516cv100", "hi3516cv200", "hi3518cv100", "hi3516ev300"} {
		d := decode(t, Document(cat.SoC(slug), idx))
		if d["default_flash_chip"] != "nor8m" || d["needs_flash_mb"] != nil {
			t.Errorf("%s: default chip %v, needs %v; want nor8m and nothing", slug, d["default_flash_chip"], d["needs_flash_mb"])
		}
		eight := false
		for _, c := range d["combinations"].([]any) {
			c := c.(map[string]any)
			if c["edition"] != "lite" || c["flash_family"] != "nor" {
				continue
			}
			board := cat.SoC(slug).URLName
			if want := "openipc." + board + "-nor-lite-split.tgz"; c["firmware_filename"] != want {
				t.Errorf("%s %v: installs %v, want %s", slug, c["flash_type"], c["firmware_filename"], want)
			}
			if strings.Contains(c["firmware_url"].(string), "/download/latest/") {
				t.Errorf("%s %v: links the moving latest release: %v", slug, c["flash_type"], c["firmware_url"])
			}
			if c["flash_type"] == "nor8m" {
				eight = true
			}
		}
		if !eight {
			t.Errorf("%s: lite is not offered on an 8 MB chip", slug)
		}
	}
}

func TestSplitFitsEight(t *testing.T) {
	cat, _ := inputs(t)
	soc := cat.SoC("hi3516cv100")
	for _, tc := range []struct {
		f    firmware.Fit
		want bool
	}{
		{firmware.Fit{FlashMB: 8, KernelKB: 1822, RootfsKB: 5136}, true},
		// 0x50000 + 2048 KiB + 5504 KiB leaves exactly five blocks.
		{firmware.Fit{FlashMB: 8, KernelKB: 2048, RootfsKB: 5504}, true},
		{firmware.Fit{FlashMB: 8, KernelKB: 2048, RootfsKB: 5505}, false},
		// Longer than the 2 MiB the bootloaders read.
		{firmware.Fit{FlashMB: 8, KernelKB: 2049, RootfsKB: 4000}, false},
		{firmware.Fit{FlashMB: 8, KernelKB: 0, RootfsKB: 4000}, false},
	} {
		if got := firmware.SplitFits(soc, tc.f, 8); got != tc.want {
			t.Errorf("SplitFits(%+v) = %v, want %v", tc.f, got, tc.want)
		}
	}
}

// What the commands install is what the page links for download, on every
// SoC: the split package only where the install is the split one (behind a
// layout-scanning -nor.bin), the plain one everywhere else. And the NVRs keep
// their own page, whose procedure the generated commands do not cover.
func TestInstalledPackageIsTheListedOne(t *testing.T) {
	cat, idx := inputs(t)
	for _, soc := range cat.All() {
		d := decode(t, Document(soc, idx))
		listed := map[string]string{}
		for _, p := range d["published"].([]any) {
			p := p.(map[string]any)
			if p["flash_type"] == "nor" {
				listed[p["release"].(string)] = p["filename"].(string)
			}
		}
		for _, c := range d["combinations"].([]any) {
			c := c.(map[string]any)
			want, ok := listed[c["edition"].(string)]
			if c["flash_family"] != "nor" || !ok {
				continue
			}
			if c["firmware_filename"] != want {
				t.Errorf("%s %v %v: installs %v, the page lists %s", soc.URLName, c["flash_type"], c["edition"], c["firmware_filename"], want)
				break
			}
		}
	}
	for _, slug := range []string{"hi3536cv100", "hi3536dv100"} {
		for _, c := range decode(t, Document(cat.SoC(slug), idx))["combinations"].([]any) {
			if c.(map[string]any)["page"] != "hi3536dv100" {
				t.Errorf("%s: a combination without the NVR page: %v", slug, c)
				break
			}
		}
	}
}

// Links name the release that published the file, never the moving `latest`.
func TestLinksPointAtTheReleaseThatPublished(t *testing.T) {
	cat, idx := inputs(t)
	d := decode(t, Document(cat.SoC("hi3516ev300"), idx))
	for _, p := range d["published"].([]any) {
		u := p.(map[string]any)["url"].(string)
		if strings.Contains(u, "/download/latest/") {
			t.Errorf("%s links the moving latest release", u)
		}
	}
}

func TestHandler(t *testing.T) {
	cat, idx := inputs(t)
	h := &Handler{Catalogue: cat, Index: firmware.Fixed{Index: idx}, Log: slog.New(slog.DiscardHandler)}
	mux := http.NewServeMux()
	mux.Handle("GET /api/v1/wizard/{file}", h)
	get := func(path, etag string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		if etag != "" {
			r.Header.Set("If-None-Match", etag)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	w := get("/api/v1/wizard/hi3516ev300.json", "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("%d %s", w.Code, w.Header().Get("Content-Type"))
	}
	if !bytes.Equal(w.Body.Bytes(), Document(cat.SoC("hi3516ev300"), idx)) {
		t.Error("the handler serves something other than the document")
	}
	if w2 := get("/api/v1/wizard/hi3516ev300.json", w.Header().Get("ETag")); w2.Code != http.StatusNotModified {
		t.Errorf("a matching ETag got %d, want 304", w2.Code)
	}
	// A SoC renamed since (catalogue formerly) has its document at its own name.
	for from, to := range map[string]string{
		"/api/v1/wizard/hi3516cv610-ddr3-128m.json":    "/api/v1/wizard/hi3516cv610-20s.json",
		"/api/v1/wizard/hi3519dv500-dmeb.json?v=2&x=y": "/api/v1/wizard/hi3519dv500.json?v=2&x=y",
	} {
		if w := get(from, ""); w.Code != http.StatusMovedPermanently || w.Header().Get("Location") != to {
			t.Errorf("%s: %d %q, want 301 %s", from, w.Code, w.Header().Get("Location"), to)
		}
	}
	for _, path := range []string{"/api/v1/wizard/no-such-soc.json", "/api/v1/wizard/hi3516ev300", "/api/v1/wizard/..json"} {
		if w := get(path, ""); w.Code != 404 {
			t.Errorf("%s: %d, want 404", path, w.Code)
		}
	}
	empty := &Handler{Catalogue: cat, Index: firmware.Fixed{}, Log: slog.New(slog.DiscardHandler)}
	w = httptest.NewRecorder()
	r := httptest.NewRequest("GET", "/api/v1/wizard/hi3516ev300.json", nil)
	r.SetPathValue("file", "hi3516ev300.json")
	empty.ServeHTTP(w, r)
	if w.Code != 503 {
		t.Errorf("no index: %d, want 503", w.Code)
	}
}

// The UBI-only NAND layout (hi3516ev300 and the other HiSilicon/Goke NAND
// SoCs): the NAND bootloader into a 768 KiB boot partition, then the ubi
// partition erased and its `run fwupd`, which writes rootfs.ubifs into the rootfs volume; the full image
// with write.trimffs; and no uknand/urnand/setnand -- OpenIPC's NAND U-Boot
// defines none.
func TestUBINandLines(t *testing.T) {
	cat, idx := inputs(t)
	d := decode(t, Document(cat.SoC("hi3516ev300"), idx))
	if d["uboot_nand_filename"] != "u-boot-hi3516ev300-nand.bin" || d["bootloader_nand_published"] != true ||
		!strings.HasSuffix(d["bl_nand_url"].(string), "/u-boot-hi3516ev300-nand.bin") {
		t.Errorf("NAND bootloader fields: %v, %v, %v", d["uboot_nand_filename"], d["bootloader_nand_published"], d["bl_nand_url"])
	}
	if d["uboot_filename"] != "u-boot-hi3516ev300-nor.bin" {
		t.Errorf("uboot_filename %v, want the NOR build", d["uboot_filename"])
	}
	pool := d["blocks"].(map[string]any)
	block := func(c map[string]any, name string) string {
		var lines []string
		for _, l := range pool[c["blocks"].(map[string]any)[name].(string)].(map[string]any)["lines"].([]any) {
			lines = append(lines, l.(string))
		}
		return strings.Join(lines, "\n")
	}
	seen := 0
	for _, raw := range d["combinations"].([]any) {
		c := raw.(map[string]any)
		if c["flash_type"] != "nand" {
			continue
		}
		seen++
		if v := c["bootloader_variables"].([]any); len(v) != 1 || v[0] != "fwupd" || c["layout_commands"] != false {
			t.Errorf("NAND bootloader macros %v (layout_commands %v), want [fwupd]", v, c["layout_commands"])
		}
		uboot := block(c, "flashing_uboot")
		if !strings.Contains(uboot, "u-boot-hi3516ev300-nand.bin && nand erase 0x0 0xc0000 && nand write 0x42000000 0x0 0xc0000") ||
			!strings.Contains(uboot, "mw.b 0x42000000 0xff 0xc0000") || strings.Contains(uboot, "0x50000") {
			t.Errorf("U-Boot block:\n%s", uboot)
		}
		linux := block(c, "flashing_linux")
		// OpenIPC U-Boot's own install: rootfs.ubifs into the rootfs volume,
		// over a partition erased first, or UBI does not attach to what the
		// vendor's firmware left in it. By name only: no size is known here.
		erase := strings.Index(linux, "nand erase.part ubi\n")
		if erase < 0 || erase > strings.Index(linux, "setenv urfile rootfs.ubifs.hi3516ev300; run fwupd") ||
			strings.Contains(linux, "rootfs.ubi.") || strings.Count(linux, "nand erase") != 1 {
			t.Errorf("Linux block:\n%s", linux)
		}
		full := block(c, "flashing_everything")
		if !strings.Contains(full, "&& nand erase.chip && nand write.trimffs 0x42000000 0x0 ${filesize}") ||
			strings.Contains(full, "nand write 0x") || strings.Contains(full, "nand erase 0x0") {
			t.Errorf("full image block:\n%s", full)
		}
		for name := range c["blocks"].(map[string]any) {
			for _, bad := range []string{"uknand", "urnand", "setnand", "uImage", "rootfs.squashfs"} {
				if strings.Contains(block(c, name), bad) {
					t.Errorf("%s mentions %s:\n%s", name, bad, block(c, name))
				}
			}
		}
	}
	if seen == 0 {
		t.Fatal("hi3516ev300 offers no NAND combination")
	}

	// hi3516av100's NAND packages carry rootfs.ubi, not the rootfs.ubifs the
	// UBI-only install writes, so it names no -nand.bin: its NAND owners get
	// the stock backup and restore, as NT98566's do, and no OpenIPC install.
	d = decode(t, Document(cat.SoC("hi3516av100"), idx))
	if _, ok := d["uboot_nand_filename"]; ok || d["nand_stock_only"] != true {
		t.Errorf("hi3516av100: NAND bootloader %v, nand_stock_only %v", d["uboot_nand_filename"], d["nand_stock_only"])
	}
}

// A UBI-only SoC installs the bootloader its flash type names, so a flash type
// whose bootloader is not published is not offered at all: no editions, no
// combinations, no install lines pointing at a file that is not there.
func TestUBINandWithoutItsBootloaderIsNotOffered(t *testing.T) {
	cat, idx := inputs(t)
	soc := *cat.SoC("hi3516ev200")
	soc.UBootNANDFilename = "u-boot-hi3516ev200-unpublished-nand.bin"
	d := decode(t, Document(&soc, idx))
	if nand := d["editions"].(map[string]any)["nand"].([]any); len(nand) != 0 {
		t.Errorf("NAND editions %v offered without a published NAND bootloader", nand)
	}
	for _, raw := range d["combinations"].([]any) {
		if raw.(map[string]any)["flash_type"] == "nand" {
			t.Fatalf("a NAND combination was exported without a published NAND bootloader")
		}
	}
	if nor := d["editions"].(map[string]any)["nor"].([]any); len(nor) == 0 {
		t.Errorf("NOR stopped being offered too")
	}
}

// GK7205V510 installs the GK7205V500 build on NOR and on NAND alike, as
// defib does: one firmware serves the V500 family. Its bootloaders stay its
// own, and on NOR, where the split package is published, it is the split
// image.
func TestV510InstallsTheV500Build(t *testing.T) {
	cat, idx := inputs(t)
	d := decode(t, Document(cat.SoC("gk7205v510"), idx))
	if d["board"] != "gk7205v500" {
		t.Errorf("board %v, want the gk7205v500 build", d["board"])
	}
	pool := d["blocks"].(map[string]any)
	seen := map[string]bool{}
	for _, raw := range d["combinations"].([]any) {
		c := raw.(map[string]any)
		ft := c["flash_type"].(string)
		seen[strings.TrimRight(ft, "0123456789m")] = true
		var lines []string
		for _, l := range pool[c["blocks"].(map[string]any)["flashing_linux"].(string)].(map[string]any)["lines"].([]any) {
			lines = append(lines, l.(string))
		}
		all := strings.Join(lines, "\n")
		if strings.Contains(all, "gk7205v510") || !strings.Contains(all, "gk7205v500") {
			t.Errorf("%s install does not use the gk7205v500 build:\n%s", ft, all)
		}
		if strings.HasPrefix(ft, "nand") && !strings.Contains(all, "setenv urfile rootfs.ubifs.gk7205v500") {
			t.Errorf("%s install does not name the gk7205v500 rootfs.ubifs:\n%s", ft, all)
		}
		if strings.HasPrefix(ft, "nor") && !strings.Contains(all, "firmware.bin.gk7205v500") {
			t.Errorf("%s install is not the split image:\n%s", ft, all)
		}
	}
	if !seen["nor"] || !seen["nand"] {
		t.Errorf("combinations cover %v, want nor and nand", seen)
	}
}

// A NAND backup is 16 pieces of 8 MiB, never one 128 MiB read: no camera has
// the RAM for it. The restore writes them back at the same offsets, each one
// erasing the next piece's range as well, where a piece that skipped bad
// blocks runs on to.
func TestNANDBackupInPieces(t *testing.T) {
	cat, _ := inputs(t)
	for _, soc := range []string{"gk7205v510", "hi3516av100"} {
		c := &camera{soc: cat.SoC(soc), flashType: "nand", iface: "eth", sd: "nosd",
			ip: ipaddr, server: serverip, mac: "5a:8c:a8:5f:dd:f8"}
		la := c.soc.LoadAddress
		backup := strings.Join(c.firmwareBackup(), "\n")
		name := "backup-" + strings.ToLower(c.soc.Model) + "-nand-5a8ca85fddf8"
		for _, want := range []string{
			"mw.b " + la + " 0xff 0x800000",
			"nand read " + la + " 0x0 0x800000 && tftpput " + la + " 0x800000 " + name + "-00.bin",
			"nand read " + la + " 0x7000000 0x800000 && tftpput " + la + " 0x800000 " + name + "-14.bin",
			// The last piece steps down a block per bad block in it.
			"if nand read " + la + " 0x7800000 0x800000; then tftpput " + la + " 0x800000 " + name + "-15.bin; " +
				"elif nand read " + la + " 0x7800000 0x7e0000; then tftpput " + la + " 0x7e0000 " + name + "-15.bin; ",
			"elif nand read " + la + " 0x7800000 0x780000; then tftpput " + la + " 0x780000 " + name + "-15.bin; fi",
		} {
			if !strings.Contains(backup, want) {
				t.Errorf("%s backup lacks %q:\n%s", soc, want, backup)
			}
		}
		if strings.Contains(backup, "0x8000000") || strings.Contains(backup, "-16.bin") {
			t.Errorf("%s backup reads the whole chip or too many pieces:\n%s", soc, backup)
		}
		w := c.writeCmd()
		piece0 := "${filesize}\n"
		if w == "write.trimffs" {
			base, err := strconv.ParseUint(la, 0, 32)
			if err != nil {
				t.Fatalf("%s load address %q: %v", soc, la, err)
			}
			piece0 = "0x100000 && nand write.trimffs " + fmt.Sprintf("0x%x", base+0x100000) + " 0x100000 0x700000\n" +
				"# if `nand bad` lists a block below 0x100000, write piece 0 like this instead:\n" +
				"# tftpboot " + la + " " + name + "-00.bin && nand erase 0x0 0x1000000 && nand write " + la + " 0x0 ${filesize}\n"
		}
		restore := strings.Join(c.restoreFromBackup(), "\n")
		for _, want := range []string{
			// The bootloader's MiB goes on with a plain write, whatever the rest.
			"tftpboot " + la + " " + name + "-00.bin && nand erase 0x0 0x1000000 && nand write " + la + " 0x0 " + piece0,
			"tftpboot " + la + " " + name + "-01.bin && nand erase 0x800000 0x1000000 && nand " + w + " " + la + " 0x800000 ${filesize}",
			"tftpboot " + la + " " + name + "-14.bin && nand erase 0x7000000 0x1000000 && nand " + w + " " + la + " 0x7000000 ${filesize}",
			"if tftpboot " + la + " " + name + "-15.bin && nand erase 0x7800000 0x800000; then if nand " + w + " " + la + " 0x7800000 0x800000; ",
			"elif nand " + w + " " + la + " 0x7800000 0x780000; then echo restored; fi; fi",
		} {
			if !strings.Contains(restore, want) {
				t.Errorf("%s restore lacks %q:\n%s", soc, want, restore)
			}
		}
		if strings.Contains(restore, "0x8000000") || strings.Contains(restore, "-16.bin") {
			t.Errorf("%s restore:\n%s", soc, restore)
		}
		// UBI goes back with write.trimffs where the bootloader has it.
		if c.ubi() != (w == "write.trimffs") {
			t.Errorf("%s restores with nand %s", soc, w)
		}
		// U-Boot reads a command line into a 1 KiB buffer.
		for _, l := range append(c.firmwareBackup(), c.restoreFromBackup()...) {
			if len(l) >= 1024 {
				t.Errorf("%s line of %d bytes: %s", soc, len(l), l)
			}
		}

		c.iface, c.sd = "wifi", "sd"
		backup = strings.Join(c.firmwareBackup(), "\n")
		for _, want := range []string{
			"mmc dev 0; mmc erase 0x10 0x40000",
			"nand read " + la + " 0x0 0x800000 && mmc write " + la + " 0x10 0x4000",
			"if nand read " + la + " 0x7800000 0x800000; then mmc write " + la + " 0x3c010 0x4000; " +
				"elif nand read " + la + " 0x7800000 0x7e0000; then mmc write " + la + " 0x3c010 0x3f00; ",
			"of=./" + name + "-$(printf %02d $i).bin",
		} {
			if !strings.Contains(backup, want) {
				t.Errorf("%s SD backup lacks %q:\n%s", soc, want, backup)
			}
		}
		restore = strings.Join(c.restoreFromBackup(), "\n")
		if !strings.Contains(restore, "if fatload mmc 0:1 "+la+" "+name+"-15.bin && nand erase 0x7800000 0x800000; then") {
			t.Errorf("%s SD restore:\n%s", soc, restore)
		}
	}
}

// The FPV stacks builder builds are offered beside firmware's editions
// (#390): after them, linked to builder's release under the name builder
// published, and never on an 8 MB layout -- with a size report saying 16 MB
// or, for a build that sent none, without one.
func TestBuilderEditions(t *testing.T) {
	cat, base := inputs(t)
	var assets []firmware.Asset
	for _, a := range base.Assets() {
		assets = append(assets, a)
	}
	rel := "nightly-20261006-31bbf17"
	assets = append(assets,
		firmware.Asset{Name: "openipc.ssc338q-nor-fpv.tgz", Repo: firmware.RepoBuilder, Release: rel},
		firmware.Asset{Name: "openipc.ssc338q-nor-rubyfpv.tgz", File: "ssc338q_rubyfpv_generic-nor.tgz", Repo: firmware.RepoBuilder, Release: rel},
		firmware.Asset{Name: "openipc.ssc338q-nor-apfpv.tgz", Repo: firmware.RepoBuilder, Release: rel})
	idx := firmware.NewIndex(base.Build, assets, nil, map[string]firmware.Fit{
		"ssc338q-fpv":     {FlashMB: 16, KernelKB: 1999, RootfsKB: 7860},
		"ssc338q-rubyfpv": {FlashMB: 16, KernelKB: 1991, RootfsKB: 7856},
	})
	d := decode(t, Document(cat.SoC("ssc338q"), idx))

	nor := d["editions"].(map[string]any)["nor"].([]any)
	var got []string
	for _, e := range nor {
		got = append(got, e.(string))
	}
	if strings.Join(got, ",") != "lite,ultimate,fpv,rubyfpv,apfpv" {
		t.Errorf("nor editions %v", got)
	}
	for _, p := range d["published"].([]any) {
		p := p.(map[string]any)
		switch p["release"] {
		case "rubyfpv":
			if p["url"] != "https://github.com/OpenIPC/builder/releases/download/"+rel+"/ssc338q_rubyfpv_generic-nor.tgz" ||
				p["filename"] != "ssc338q_rubyfpv_generic-nor.tgz" {
				t.Errorf("rubyfpv published as %v", p)
			}
		case "fpv":
			if p["url"] != "https://github.com/OpenIPC/builder/releases/download/"+rel+"/openipc.ssc338q-nor-fpv.tgz" {
				t.Errorf("fpv published as %v", p)
			}
		}
	}
	count := 0
	for _, c := range d["combinations"].([]any) {
		c := c.(map[string]any)
		ed := c["edition"].(string)
		if ed == "rubyfpv" {
			count++
		}
		if (ed == "fpv" || ed == "rubyfpv" || ed == "apfpv") && (c["flash_type"] == "nor8m" || c["partition_layout"] == "nor8m") {
			t.Errorf("%s offered as %v/%v", ed, c["flash_type"], c["partition_layout"])
		}
		if ed == "rubyfpv" && c["firmware_filename"] != "ssc338q_rubyfpv_generic-nor.tgz" {
			t.Errorf("rubyfpv combination names %v", c["firmware_filename"])
		}
	}
	if count == 0 {
		t.Error("no rubyfpv combination")
	}
}

// A builder edition with no size report is not taken for an 8 MB build on
// either flash type: when NOR has nothing published, the menu offers the
// NAND-only editions on NOR as well.
func TestBuilderEditionWithoutAReportIsNotEightMegabytes(t *testing.T) {
	cat, _ := inputs(t)
	idx := firmware.NewIndex("b", []firmware.Asset{
		{Name: "openipc.ssc338q-nand-waybeam.tgz", Repo: firmware.RepoBuilder},
		{Name: "openipc.ssc338q-nand-ultimate.tgz"},
	}, nil, nil)
	e := &exporter{idx: idx, board: "ssc338q", soc: cat.SoC("ssc338q")}
	if e.fitsEight("waybeam") {
		t.Error("a NAND-only builder build with no report is offered on 8 MB")
	}
	if !e.fitsEight("ultimate") {
		t.Error("firmware's rule changed: no report is not evidence of either")
	}
}

// A NOR install under a per-flash-type (-nor.bin) bootloader writes each
// image at its offset itself: those bootloaders find the layout at boot and
// carry none of the uknor8m/urnor8m/setnor16m macros. The overlay is
// cleared from the earliest place rootfs_data can start, before the writes.
// Ingenic's -nor.bin is OpenIPC/u-boot's openipc-ingenic and installs the
// same way: no uknor/urnor, the scanned layout's offsets.
func TestScanningBootloaderNORInstall(t *testing.T) {
	cat, idx := inputs(t)
	cam := func(soc, ft, layout string) *camera {
		return &camera{soc: cat.SoC(soc), board: soc, flashType: ft, layout: layout, edition: "ultimate",
			iface: "eth", sd: "nosd", ip: ipaddr, server: serverip}
	}
	for _, tc := range []struct {
		c                            *camera
		kernel, rootfs, overlayErase string
	}{
		{cam("hi3516ev300", "nor8m", "nor8m"),
			"uImage.hi3516ev300 && sf erase 0x50000 0x200000 && sf write 0x42000000 0x50000 ${filesize}",
			"rootfs.squashfs.hi3516ev300 && sf erase 0x750000 0xb0000 && sf erase 0x250000 0x500000 && sf write 0x42000000 0x250000 ${filesize}",
			"sf erase 0x750000 0xb0000"},
		{cam("hi3516ev300", "nor16m", "nor16m"),
			"uImage.hi3516ev300 && sf erase 0x50000 0x300000 && sf write 0x42000000 0x50000 ${filesize}",
			"rootfs.squashfs.hi3516ev300 && sf erase 0x850000 0x7b0000 && sf erase 0x350000 0xA00000 && sf write 0x42000000 0x350000 ${filesize}",
			"sf erase 0x850000 0x7b0000"},
		{cam("t31x", "nor8m", "nor8m"),
			"uImage.t31x && sf erase 0x50000 0x200000 && sf write 0x80600000 0x50000 ${filesize}",
			"rootfs.squashfs.t31x && sf erase 0x750000 0xb0000 && sf erase 0x250000 0x500000 && sf write 0x80600000 0x250000 ${filesize}",
			"sf erase 0x750000 0xb0000"},
		{cam("t31x", "nor16m", "nor16m"),
			"uImage.t31x && sf erase 0x50000 0x300000 && sf write 0x80600000 0x50000 ${filesize}",
			"rootfs.squashfs.t31x && sf erase 0x850000 0x7b0000 && sf erase 0x350000 0xA00000 && sf write 0x80600000 0x350000 ${filesize}",
			"sf erase 0x850000 0x7b0000"},
		{cam("t40n", "nor8m", "nor8m"),
			"uImage.t40n && sf erase 0x50000 0x200000 && sf write 0x80600000 0x50000 ${filesize}",
			"rootfs.squashfs.t40n && sf erase 0x750000 0xb0000 && sf erase 0x250000 0x500000 && sf write 0x80600000 0x250000 ${filesize}",
			"sf erase 0x750000 0xb0000"},
		{cam("t40n", "nor16m", "nor16m"),
			"uImage.t40n && sf erase 0x50000 0x300000 && sf write 0x80600000 0x50000 ${filesize}",
			"rootfs.squashfs.t40n && sf erase 0x850000 0x7b0000 && sf erase 0x350000 0xA00000 && sf write 0x80600000 0x350000 ${filesize}",
			"sf erase 0x850000 0x7b0000"},
	} {
		c := tc.c
		la := c.soc.LoadAddress
		if !c.scansLayout() {
			t.Fatalf("%s %s: not a scanning bootloader (%s)", c.soc.Model, c.flashType, c.bootloader())
		}
		linux := strings.Join(c.flashingLinux(), "\n")
		for _, want := range []string{"tftpboot " + la + " " + tc.kernel, "tftpboot " + la + " " + tc.rootfs, tc.overlayErase} {
			if !strings.Contains(strings.ToLower(linux), strings.ToLower(want)) {
				t.Errorf("%s %s lacks %q:\n%s", c.soc.Model, c.flashType, want, linux)
			}
		}
		// The overlay is cleared only once the rootfs download worked: on
		// its line, after the transfer, before the rootfs is written.
		for _, l := range strings.Split(linux, "\n") {
			if strings.Contains(l, tc.overlayErase) && !strings.HasPrefix(l, "tftpboot "+la+" rootfs.squashfs.") {
				t.Errorf("%s %s clears the overlay outside the guarded rootfs line: %s", c.soc.Model, c.flashType, l)
			}
		}
		// The SD card path writes the same way.
		c.iface, c.sd = "wifi", "sd"
		sd := strings.Join(c.flashingLinux(), "\n")
		c.iface, c.sd = "eth", "nosd"
		if !strings.Contains(sd, "fatload mmc 0:1 "+la+" rootfs.squashfs."+c.board+" && "+tc.overlayErase+" && ") {
			t.Errorf("%s %s SD path does not clear the overlay in the rootfs line:\n%s", c.soc.Model, c.flashType, sd)
		}
		all := linux + strings.Join(c.postFlashCommands(), "\n") + strings.Join(c.layoutCommands(), "\n")
		for _, gone := range []string{"uknor", "urnor", "setnor", "run uk", "run ur", "sf lock"} {
			if strings.Contains(all, gone) {
				t.Errorf("%s %s still runs %q:\n%s", c.soc.Model, c.flashType, gone, all)
			}
		}
		if v := c.bootloaderVariables(); len(v) != 0 {
			t.Errorf("%s %s advertises bootloader macros %v", c.soc.Model, c.flashType, v)
		}
	}

	// What the index publishes for Ingenic is the split package: firmware.bin
	// at 0x50000, under the same scanning bootloader.
	for _, tc := range []struct {
		soc, board, ft, edition, erase string
	}{
		{"t31x", "t31", "nor8m", "lite", "0x7b0000"},
		{"t31x", "t31", "nor16m", "ultimate", "0xfb0000"},
		{"t40n", "t40", "nor8m", "lite", "0x7b0000"},
		{"t40n", "t40", "nor16m", "ultimate", "0xfb0000"},
	} {
		s := cat.SoC(tc.soc)
		e := &exporter{soc: s, idx: idx, board: firmware.Board(s, idx),
			poolIDs: map[string]string{}, varIDs: map[string]string{}}
		layout := tc.ft
		c := e.camera(tc.ft, &layout, tc.edition, "eth", "nosd", ethaddr)
		if !c.split || !c.scansLayout() || c.fixedMtdparts() {
			t.Fatalf("%s %s %s: split %v, scans %v, fixed mtdparts %v", tc.soc, tc.ft, tc.edition, c.split, c.scansLayout(), c.fixedMtdparts())
		}
		if got, want := c.firmwareFilename(), "openipc."+tc.board+"-nor-"+tc.edition+"-split.tgz"; got != want {
			t.Errorf("%s: firmware %s, want %s", tc.soc, got, want)
		}
		linux := strings.Join(c.flashingLinux(), "\n")
		want := "tftpboot 0x80600000 firmware.bin." + tc.board + " && sf erase 0x50000 " + tc.erase +
			" && sf write 0x80600000 0x50000 ${filesize}"
		if !strings.Contains(linux, want) || !strings.Contains(linux, "sf probe 0") {
			t.Errorf("%s %s lacks %q:\n%s", tc.soc, tc.ft, want, linux)
		}
		all := linux + strings.Join(c.postFlashCommands(), "\n") + strings.Join(c.layoutCommands(), "\n")
		for _, gone := range []string{"uknor", "urnor", "setnor", "run uk", "run ur", "sf lock", "rootmtd"} {
			if strings.Contains(all, gone) {
				t.Errorf("%s %s still runs %q:\n%s", tc.soc, tc.ft, gone, all)
			}
		}
		if v := c.bootloaderVariables(); len(v) != 0 {
			t.Errorf("%s %s advertises bootloader macros %v", tc.soc, tc.ft, v)
		}
	}
}

// withAssets is the fixture index plus the named assets, published in one
// nightly.
func withAssets(t *testing.T, names ...string) *firmware.Index {
	t.Helper()
	_, idx := inputs(t)
	var assets []firmware.Asset
	for _, a := range idx.Assets() {
		assets = append(assets, a)
	}
	for _, n := range names {
		assets = append(assets, firmware.Asset{Name: n, Size: 1, Release: "nightly-20261017-e8d577a"})
	}
	aliases := map[string]string{}
	for _, chip := range []string{"gk7205v210", "xm550"} {
		if b := idx.CanonicalBoard(chip); b != chip {
			aliases[chip] = b
		}
	}
	return firmware.NewIndex(idx.Build, assets, aliases, nil)
}

// withoutAssets is the fixture index less the named assets.
func withoutAssets(t *testing.T, names ...string) *firmware.Index {
	t.Helper()
	_, idx := inputs(t)
	var assets []firmware.Asset
	for _, a := range idx.Assets() {
		if !slices.Contains(names, a.Name) {
			assets = append(assets, a)
		}
	}
	aliases := map[string]string{}
	for _, chip := range []string{"gk7205v210", "xm550"} {
		if b := idx.CanonicalBoard(chip); b != chip {
			aliases[chip] = b
		}
	}
	return firmware.NewIndex(idx.Build, assets, aliases, nil)
}

// The split NOR layout (catalogue nor_split): where the -split package is
// published for the board and edition, the Linux step writes its one
// firmware.bin at 0x50000 and erases to the end of the chip in the same
// guarded line, and the page links that package. Without it the install stays
// the two-image one of a scanning bootloader.
func TestSplitNORInstall(t *testing.T) {
	cat, _ := inputs(t)
	idx := withAssets(t,
		"u-boot-gk7205v300-nor.bin",
		"openipc.gk7205v300-nor-lite-split.tgz",
		"openipc.gk7205v300-nor-ultimate-split.tgz",
		"openipc.gk7205v200-nor-lite-split.tgz",
		"openipc.xm530-nor-lite-split.tgz",
	)
	mk := func(idx *firmware.Index, soc, ft, edition string) *camera {
		s := cat.SoC(soc)
		e := &exporter{soc: s, idx: idx, board: firmware.Board(s, idx),
			poolIDs: map[string]string{}, varIDs: map[string]string{}}
		layout := ft
		return e.camera(ft, &layout, edition, "eth", "nosd", ethaddr)
	}
	for _, tc := range []struct {
		soc, ft, edition, board, erase string
	}{
		{"gk7205v300", "nor16m", "lite", "gk7205v300", "0xfb0000"},
		{"gk7205v300", "nor8m", "ultimate", "gk7205v300", "0x7b0000"},
		// gk7205v210 is published as gk7205v200.
		{"gk7205v210", "nor8m", "lite", "gk7205v200", "0x7b0000"},
		// xm550 is published as xm530 (firmware#3214).
		{"xm530", "nor8m", "lite", "xm530", "0x7b0000"},
		{"xm550", "nor8m", "lite", "xm530", "0x7b0000"},
	} {
		c := mk(idx, tc.soc, tc.ft, tc.edition)
		if !c.split {
			t.Fatalf("%s %s %s: not a split install", tc.soc, tc.ft, tc.edition)
		}
		if got, want := c.firmwareFilename(), "openipc."+tc.board+"-nor-"+tc.edition+"-split.tgz"; got != want {
			t.Errorf("%s: firmware %s, want %s", tc.soc, got, want)
		}
		load := c.soc.LoadAddress
		linux := strings.Join(c.flashingLinux(), "\n")
		want := "tftpboot " + load + " firmware.bin." + tc.board + " && sf erase 0x50000 " + tc.erase +
			" && sf write " + load + " 0x50000 ${filesize}"
		if !strings.Contains(strings.ToLower(linux), strings.ToLower(want)) {
			t.Errorf("%s %s lacks %q:\n%s", tc.soc, tc.ft, want, linux)
		}
		for _, gone := range []string{"uImage.", "rootfs.squashfs.", "sf lock", "run uk", "run ur"} {
			if strings.Contains(linux, gone) {
				t.Errorf("%s %s still writes %q:\n%s", tc.soc, tc.ft, gone, linux)
			}
		}
		c.iface, c.sd = "wifi", "sd"
		if sd := strings.Join(c.flashingLinux(), "\n"); !strings.Contains(strings.ToLower(sd), strings.ToLower("fatload mmc 0:1 "+load+" firmware.bin."+tc.board+" && sf erase 0x50000 "+tc.erase)) {
			t.Errorf("%s %s SD path does not write firmware.bin:\n%s", tc.soc, tc.ft, sd)
		}
	}

	// Not published (this edition, or this nightly): the two images.
	noSplit := withoutAssets(t, "openipc.gk7205v200-nor-ultimate-split.tgz", "openipc.gk7205v300-nor-lite-split.tgz")
	for _, c := range []*camera{
		mk(noSplit, "gk7205v210", "nor8m", "ultimate"),
		mk(noSplit, "gk7205v300", "nor16m", "lite"),
		mk(noSplit, "xm550", "nor8m", "lite"),
	} {
		if c.split {
			t.Errorf("%s %s: split without a published package", c.soc.Model, c.edition)
		}
		if !strings.Contains(strings.Join(c.flashingLinux(), "\n"), "rootfs.squashfs.") {
			t.Errorf("%s %s: no two-image install to fall back to", c.soc.Model, c.edition)
		}
	}
}

// With no OpenIPC bootloader indexed the page is the stock one, which names
// what is inside the bundle it links: firmware.bin of the board it is
// published under for a split bundle, the kernel and rootfs for a plain one.
func TestStockBundleNamesItsMembers(t *testing.T) {
	cat, _ := inputs(t)
	bundle := func(idx *firmware.Index, slug string) (map[string]any, map[string]any) {
		d := decode(t, Document(cat.SoC(slug), idx))
		if d["bootloader_published"] != false || d["availability"] != "firmware_only" {
			t.Fatalf("%s: bootloader %v, availability %v; want the stock page", slug, d["bootloader_published"], d["availability"])
		}
		for _, b := range d["published"].([]any) {
			b := b.(map[string]any)
			if b["flash_type"] == "nor" && b["release"] == "lite" {
				return d, b
			}
		}
		t.Fatalf("%s: no NOR lite bundle", slug)
		return nil, nil
	}
	split := withAssets(t, "openipc.xm530-nor-lite-split.tgz")
	for _, slug := range []string{"xm530", "xm550"} {
		_, b := bundle(split, slug)
		if b["filename"] != "openipc.xm530-nor-lite-split.tgz" || b["firmware_file"] != "firmware.bin.xm530" {
			t.Errorf("%s split: %v", slug, b)
		}
	}
	_, idx := inputs(t)
	d, b := bundle(idx, "xm550")
	if _, ok := b["firmware_file"]; ok || b["filename"] != "openipc.xm530-nor-lite.tgz" {
		t.Errorf("xm550 plain: %v", b)
	}
	if d["kernel_file"] != "uImage.xm530" || d["rootfs_file"] != "rootfs.squashfs.xm530" {
		t.Errorf("xm550 plain members: %v, %v", d["kernel_file"], d["rootfs_file"])
	}
}

// Boards that publish only the split NOR package (hi3516cv6xx, hi3519dv500):
// their editions count as published, the page links the -split package, and
// every NOR offset is the SoC's own -- 0x50000 on hi3516cv6xx, 0xC0000 behind
// hi3519dv500's 512K boot and 256K environment -- for the bootloader step and
// the firmware.bin step alike. Each board's entry installs its own signed
// boot image (one per DDR binning).
func TestSplitOnlySoCs(t *testing.T) {
	cat, idx := inputs(t)
	// HI3519DV500 names no bootloader (a demo board's DDR set-up is not a
	// camera's); with the DMEB demo board's boot image firmware publishes,
	// it is the case of a bootloader of 512K plus 256K of environment.
	demo := *cat.SoC("hi3519dv500")
	demo.UBootFilename = "u-boot-hi3519dv500-dmeb-nor.bin"
	for _, tc := range []struct {
		soc, ft, edition, board, uboot, off, erase string
		editions                                   []string
	}{
		{"hi3516cv610-20s", "nor8m", "lite", "hi3516cv6xx", "u-boot-hi3516cv610-20s-nor.bin",
			"0x50000", "0x7b0000", []string{"lite", "ultimate"}},
		{"hi3516cv608", "nor16m", "ultimate", "hi3516cv6xx", "u-boot-hi3516cv608-nor.bin",
			"0x50000", "0xfb0000", []string{"lite", "ultimate"}},
		{"demo", "nor16m", "ultimate", "hi3519dv500", "u-boot-hi3519dv500-dmeb-nor.bin",
			"0xC0000", "0xf40000", []string{"ultimate"}},
		{"demo", "nor32m", "ultimate", "hi3519dv500", "u-boot-hi3519dv500-dmeb-nor.bin",
			"0xC0000", "0x1f40000", []string{"ultimate"}},
	} {
		s := cat.SoC(tc.soc)
		if tc.soc == "demo" {
			s = &demo
		}
		if s == nil {
			t.Fatalf("%s: not in the catalogue", tc.soc)
		}
		e := &exporter{soc: s, idx: idx, board: firmware.Board(s, idx),
			poolIDs: map[string]string{}, varIDs: map[string]string{}}
		if got := e.releases("nor"); !slices.Equal(got, tc.editions) {
			t.Errorf("%s: NOR editions %v, want %v", tc.soc, got, tc.editions)
		}
		if got := firmware.Availability(s, idx); got != "wizard" {
			t.Errorf("%s: availability %q", tc.soc, got)
		}
		if got, want := e.packageName(tc.edition, "nor"), "openipc."+tc.board+"-nor-"+tc.edition+"-split.tgz"; got != want {
			t.Errorf("%s: published as %s, want %s", tc.soc, got, want)
		}
		layout := tc.ft
		c := e.camera(tc.ft, &layout, tc.edition, "eth", "nosd", ethaddr)
		if !c.split {
			t.Fatalf("%s %s: not a split install", tc.soc, tc.ft)
		}
		if got, want := c.firmwareFilename(), "openipc."+tc.board+"-nor-"+tc.edition+"-split.tgz"; got != want {
			t.Errorf("%s: firmware %s, want %s", tc.soc, got, want)
		}
		uboot := strings.Join(c.flashingUboot(), "\n")
		for _, want := range []string{"mw.b 0x42000000 0xff " + tc.off,
			"tftpboot 0x42000000 " + tc.uboot + " && sf erase 0x0 " + tc.off} {
			if !strings.Contains(uboot, want) {
				t.Errorf("%s: U-Boot step lacks %q:\n%s", tc.soc, want, uboot)
			}
		}
		linux := strings.Join(c.flashingLinux(), "\n")
		want := "tftpboot 0x42000000 firmware.bin." + tc.board + " && sf erase " + tc.off + " " + tc.erase +
			" && sf write 0x42000000 " + tc.off + " ${filesize}"
		if !strings.Contains(linux, want) {
			t.Errorf("%s %s lacks %q:\n%s", tc.soc, tc.ft, want, linux)
		}
		for _, gone := range []string{"uImage.", "rootfs.squashfs.", "run uk", "run ur"} {
			if strings.Contains(linux, gone) {
				t.Errorf("%s %s still writes %q:\n%s", tc.soc, tc.ft, gone, linux)
			}
		}
	}
}

// #537: the note under `sf lock` offers defib only on a chip its flash agent
// runs on; on the rest it names the external programmer alone.
func TestLockCaveatOffersDefibOnlyWhereItsAgentRuns(t *testing.T) {
	cat, idx := inputs(t)
	for soc, agent := range map[string]bool{
		"hi3516ev300": true, "gk7205v510": true, "hi3516cv500": true, "hi3516cv610-20s": true,
		"nt98566": false, "hi3516cv200": false, "t31a": false,
	} {
		body := string(Document(cat.SoC(soc), idx))
		defib := strings.Contains(body, `"lock_caveat_html"`)
		programmer := strings.Contains(body, `"lock_caveat_programmer_html"`)
		if defib != agent || programmer == agent {
			t.Errorf("%s: lock_caveat_html %v, lock_caveat_programmer_html %v; defib's agent runs on it: %v",
				soc, defib, programmer, agent)
		}
	}
}

// SigmaStar's and MStar's stock U-Boot have no tftpput and a tftp that takes
// no size, so their NOR backup is sfbin, which reads the chip itself (#627). Nobody else's, and not where the backup goes to an SD card.
func TestNORBackupOffersSfbinOnMStarLineage(t *testing.T) {
	cat, _ := inputs(t)
	for soc, want := range map[string]bool{"ssc338q": true, "msc313e": true, "hi3516ev300": false, "t31x": false} {
		c := &camera{soc: cat.SoC(soc), flashType: "nor16m", iface: "eth", sd: "nosd",
			ip: ipaddr, server: serverip, mac: "5a:8c:a8:5f:dd:f8"}
		line := "sfbin " + c.soc.LoadAddress + " 0x0 " + c.backupFilename()
		if got := slices.Contains(c.firmwareBackup(), line); got != want {
			t.Errorf("%s backup has %q: %v, want %v", soc, line, got, want)
		}
		c.iface, c.sd = "wifi", "sd"
		if backup := strings.Join(c.firmwareBackup(), "\n"); strings.Contains(backup, "sfbin") {
			t.Errorf("%s SD card backup mentions sfbin:\n%s", soc, backup)
		}
	}
}

// What runs on a SigmaStar or MStar stock U-Boot uses only what it has
// (#544): sfbin first for the backup, sf probe without sf lock, and the
// transfer, erase and write on lines of their own, since it has no &&.
// HiSilicon's steps are as they were.
func TestMStarSDKStepsRunOnTheStockUBoot(t *testing.T) {
	cat, _ := inputs(t)
	for _, soc := range []string{"ssc338q", "ssc378de", "msc313e"} {
		for _, sd := range []string{"nosd", "sd"} {
			c := &camera{soc: cat.SoC(soc), flashType: "nor16m", iface: "eth", sd: sd,
				ip: ipaddr, server: serverip, mac: "5a:8c:a8:5f:dd:f8"}
			if sd == "sd" {
				c.iface = "wifi"
			}
			for _, steps := range [][]string{c.flashingUboot(), c.flashingEverything(), c.restoreFromBackup()} {
				all := strings.Join(steps, "\n")
				if strings.Contains(all, "sf lock") || !slices.Contains(steps, "sf probe 0") {
					t.Errorf("%s/%s does not probe without sf lock:\n%s", soc, sd, all)
				}
				// transfer, wait, erase, write; then the one guarded line,
				// the only one with &&, for OpenIPC's bootloader.
				i := slices.Index(steps, stagedErase)
				if i < 1 || strings.Contains(steps[i-1], "&&") || !strings.HasPrefix(steps[i+1], "sf erase ") ||
					!strings.HasPrefix(steps[i+2], "sf write ") || !strings.HasPrefix(steps[i+3], "# on OpenIPC's bootloader") ||
					steps[i+4] != steps[i-1]+" && "+steps[i+1]+" && "+steps[i+2] {
					t.Errorf("%s/%s is not transfer, erase, write, then the guarded line:\n%s", soc, sd, all)
				}
				joined := 0
				for _, l := range steps {
					if !strings.HasPrefix(l, "#") && strings.Contains(l, "&&") {
						joined++
					}
				}
				if joined != 1 {
					t.Errorf("%s/%s has && outside the guarded line:\n%s", soc, sd, all)
				}
				if notes := c.caveatsFor(steps); !slices.Contains(notes, "stock_protect_caveat_html") ||
					slices.Contains(notes, "lock_caveat_programmer_html") {
					t.Errorf("%s/%s notes %v", soc, sd, notes)
				}
			}
			backup := c.firmwareBackup()
			if sd == "nosd" && backup[3] != "sfbin "+c.soc.LoadAddress+" 0x0 "+c.backupFilename() {
				t.Errorf("%s backup does not lead with sfbin:\n%s", soc, strings.Join(backup, "\n"))
			}
		}
	}
	c := &camera{soc: cat.SoC("hi3516ev300"), flashType: "nor16m", iface: "eth", sd: "nosd",
		ip: ipaddr, server: serverip, mac: "5a:8c:a8:5f:dd:f8"}
	if all := strings.Join(c.flashingUboot(), "\n"); !strings.Contains(all, "sf lock 0") || !strings.Contains(all, " && sf erase ") {
		t.Errorf("hi3516ev300 U-Boot step changed:\n%s", all)
	}
}

// OpenIPC/u-boot's SigmaStar build sets a random ethaddr at boot and will not
// overwrite it, so the reader's MAC goes on from Linux with set_mac (#544).
func TestMACFromLinuxOnOpenIPCSigmaStarUBoot(t *testing.T) {
	cat, idx := inputs(t)
	const mac = "5a:8c:a8:5f:dd:f8"
	for soc, once := range map[string]bool{"ssc338q": true, "msc313e": true, "hi3516ev300": false} {
		c := &camera{soc: cat.SoC(soc), flashType: "nor16m", iface: "eth", sd: "nosd",
			ip: ipaddr, server: serverip, mac: mac}
		for name, steps := range map[string][]string{"flashing_linux": c.flashingLinux(), "post_flash": c.postFlashCommands()} {
			all := strings.Join(steps, "\n")
			if got := strings.Contains(all, "setenv ethaddr"); got == once {
				t.Errorf("%s %s has setenv ethaddr: %v:\n%s", soc, name, got, all)
			}
			if got := slices.Contains(steps, "# set_mac "+mac); got != once {
				t.Errorf("%s %s points to set_mac: %v, want %v:\n%s", soc, name, got, once, all)
			}
		}
		d := decode(t, Document(cat.SoC(soc), idx))
		for _, raw := range d["combinations"].([]any) {
			cb := raw.(map[string]any)
			if _, page := cb["page"]; page {
				continue
			}
			if got := cb["mac_in_linux"] == true; got != (once && strings.HasPrefix(cb["flash_type"].(string), "nor")) {
				t.Errorf("%s %v mac_in_linux %v", soc, cb["flash_type"], cb["mac_in_linux"])
			}
		}
	}
}

// HiSilicon's DV500 parts are one firmware build (the firmware's
// hi3519dv500, aliased hi3516dv500) and one catalogue entry each, never one
// per demo board. Neither names a bootloader, so each page lists the
// firmware and offers no installation steps or full image.
func TestDV500IsFirmwareOnly(t *testing.T) {
	cat, idx := inputs(t)
	for _, slug := range []string{"hi3519dv500", "hi3516dv500"} {
		s := cat.SoC(slug)
		if s == nil {
			t.Fatalf("%s: not in the catalogue", slug)
		}
		if s.UBootFilename != "" || firmware.Board(s, idx) != "hi3519dv500" {
			t.Errorf("%s: bootloader %q, board %q", slug, s.UBootFilename, firmware.Board(s, idx))
		}
		if got := firmware.Availability(s, idx); got != "firmware_only" {
			t.Errorf("%s: availability %q, want firmware_only", slug, got)
		}
		d := decode(t, Document(s, idx))
		if d["instructable"] != false || d["bootloader_published"] != false {
			t.Errorf("%s: instructable %v, bootloader published %v", slug, d["instructable"], d["bootloader_published"])
		}
		var names []string
		for _, p := range d["published"].([]any) {
			names = append(names, p.(map[string]any)["filename"].(string))
		}
		if !slices.Contains(names, "openipc.hi3519dv500-nor-ultimate-split.tgz") {
			t.Errorf("%s: published %v", slug, names)
		}
	}
	for _, old := range []string{"hi3519dv500-dmeb", "hi3519dv500-dmebpro"} {
		if cat.SoC(old) != nil || cat.Renamed(old) == nil || cat.Renamed(old).URLName != "hi3519dv500" {
			t.Errorf("%s: still a SoC, or not formerly hi3519dv500", old)
		}
	}
}

// NT98566's one OpenIPC bootloader is a NOR build (#662), and its NAND
// package is published beside it. NOR is guided; NAND stays listed, with
// its combinations for the backup and the restore, and the document says
// the camera keeps its own bootloader there. A SoC with a NAND bootloader
// of its own says nothing of the kind.
func TestNORBootloaderLeavesNANDToTheStockOne(t *testing.T) {
	cat, idx := inputs(t)
	// The fixture predates NT98566's NAND package; add it, as it is on the
	// release now.
	raw, err := os.ReadFile("../firmware/testdata/release-index.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture map[string]any
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	nor := fixture["assets"].(map[string]any)["openipc.nt98566-nor-lite.tgz"]
	fixture["assets"].(map[string]any)["openipc.nt98566-nand-ultimate.tgz"] = nor
	if raw, err = json.Marshal(fixture); err != nil {
		t.Fatal(err)
	}
	withNAND, err := firmware.ParseIndex(raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := decode(t, Document(cat.SoC("nt98566"), idx))["nand_stock_only"]; ok {
		t.Error("nand_stock_only with no NAND package published")
	}
	d := decode(t, Document(cat.SoC("nt98566"), withNAND))
	if d["nand_stock_only"] != true {
		t.Errorf("nand_stock_only %v, want true", d["nand_stock_only"])
	}
	editions := d["editions"].(map[string]any)
	if len(editions["nand"].([]any)) == 0 || len(editions["nor"].([]any)) == 0 {
		t.Errorf("editions %v: want both NOR and NAND", editions)
	}
	nand := 0
	for _, raw := range d["combinations"].([]any) {
		if raw.(map[string]any)["flash_type"] == "nand" {
			nand++
		}
	}
	if nand == 0 {
		t.Error("no NAND combination: its owners lose the backup and the restore")
	}
	if _, ok := decode(t, Document(cat.SoC("hi3516ev300"), idx))["nand_stock_only"]; ok {
		t.Error("hi3516ev300, which has a NAND bootloader, is marked nand_stock_only")
	}
}

// The card is a choice of its own (#660): an Ethernet camera that loads
// from it is given no TFTP server to reach and no tftpboot, and its 32 MiB
// backup writes the 0x10000 sectors the flash read filled, not 0x16000.
func TestEthernetCameraInstallsFromTheCard(t *testing.T) {
	cat, idx := inputs(t)
	d := decode(t, Document(cat.SoC("hi3516ev300"), idx))
	pool := d["blocks"].(map[string]any)
	seen := 0
	for _, raw := range d["combinations"].([]any) {
		c := raw.(map[string]any)
		if c["network_interface"] != "eth" || c["sd_card_slot"] != "sd" || c["flash_family"] != "nor" {
			continue
		}
		seen++
		var all []string
		for name, id := range c["blocks"].(map[string]any) {
			for _, l := range pool[id.(string)].(map[string]any)["lines"].([]any) {
				line := l.(string)
				all = append(all, line)
				if strings.Contains(line, "tftp") || strings.Contains(line, "serverip") {
					t.Errorf("%s %s: %q on a camera loading from the card", c["flash_type"], name, line)
				}
			}
		}
		joined := strings.Join(all, "\n")
		if !strings.Contains(joined, "fatload mmc 0:1") {
			t.Errorf("%s: nothing loaded from the card", c["flash_type"])
		}
		if c["flash_type"] == "nor32m" && (!strings.Contains(joined, "mmc write") || !strings.Contains(joined, " 0x10 0x10000")) {
			t.Errorf("nor32m: the card backup does not write 0x10000 sectors")
		}
		if strings.Contains(joined, "0x16000") {
			t.Errorf("%s: 0x16000 sectors, past the 32 MiB read", c["flash_type"])
		}
	}
	if seen == 0 {
		t.Fatal("no Ethernet combination from the card")
	}
}

// A board that boots from eMMC or an SD card links its images, each at the
// release that holds it, and the wizard offers no edition for them.
func TestCardImagesAreLinked(t *testing.T) {
	cat, idx := inputs(t)
	for soc, want := range map[string][]string{
		"ax630c": {"openipc.ax630c-sd-lite.tgz"},
		"rk3568": {"openipc.rk3568-emmc-lite.tgz", "openipc.rk3568-sd-lite.tgz"},
	} {
		var doc struct {
			Availability string
			Offerable    []string
			Published    []struct{ Filename, URL string }
		}
		if err := json.Unmarshal(Document(cat.SoC(soc), idx), &doc); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, p := range doc.Published {
			got = append(got, p.Filename)
			if !strings.HasSuffix(p.URL, "/"+p.Filename) {
				t.Errorf("%s: %s links %s", soc, p.Filename, p.URL)
			}
		}
		if doc.Availability != "firmware_only" || len(doc.Offerable) != 0 || !slices.Equal(got, want) {
			t.Errorf("%s: %s, offers %v, links %v, want %v", soc, doc.Availability, doc.Offerable, got, want)
		}
	}
}
