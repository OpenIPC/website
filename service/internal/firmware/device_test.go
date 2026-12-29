package firmware

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Only a camera's own build with a split package is a device image: not a
// fixed-slot package, a generic build or anything named as firmware names it.
func TestBuilderDevice(t *testing.T) {
	for name, want := range map[string][3]string{
		"ak3918ev330_lite_rollei-ipc88-nor-split.tgz":      {"ak3918ev330", "lite", "rollei-ipc88"},
		"gk7202v300_lite_cootli_camv0103-nor-split.tgz":    {"gk7202v300", "lite", "cootli_camv0103"},
		"gk7205v300_lite_vixand-ivg-g6s-w-nor-split.tgz":   {"gk7205v300", "lite", "vixand-ivg-g6s-w"},
		"hi3516ev300_ultimate_rvi-1ncmw2028-nor-split.tgz": {"hi3516ev300", "ultimate", "rvi-1ncmw2028"},
	} {
		b, e, d, ok := BuilderDevice(name)
		if !ok || [3]string{b, e, d} != want {
			t.Errorf("%s: %v %v", name, [3]string{b, e, d}, ok)
		}
	}
	for _, name := range []string{
		"ak3918ev330_lite_rollei-ipc88-nor.tgz",
		"gk7205v200_otg_generic-nor-split.tgz",
		"openipc.ak3918ev330-nor-lite-split.tgz",
		"../ak3918ev330_lite_x-nor-split.tgz",
	} {
		if b, e, d, ok := BuilderDevice(name); ok {
			t.Errorf("%s taken as %s %s %s", name, b, e, d)
		}
	}
}

// A camera's image is the SoC's bootloader and the camera's own firmware.bin,
// and the SoC's image beside it stays the SoC's.
func TestDeviceImage(t *testing.T) {
	soc := loadCatalogue(t).SoC("ak3918ev330")
	dir := t.TempDir()
	fw := splitFirmware(1_800_000, 3_000_000)
	pkg := "ak3918ev330_lite_rollei-ipc88-nor-split.tgz"
	idx := splitIndex(t, filepath.Join(dir, "releases"), soc.UBootFilename, 240_640, pkg, "ak3918ev330", fw,
		SplitName("ak3918ev330", "lite"))
	a := idx.assets[pkg]
	a.Repo = RepoBuilder
	idx.assets[pkg] = a

	if got := idx.Devices(soc); len(got) != 0 {
		t.Fatalf("a build that reported no flash size is offered: %+v", got)
	}
	idx.fits = map[string]Fit{"ak3918ev330_lite_rollei-ipc88": {FlashMB: 8}}
	if got := idx.Devices(soc); len(got) != 1 || got[0].Name != "rollei-ipc88" || got[0].Edition != "lite" {
		t.Fatalf("devices: %+v", got)
	}
	if got := idx.Devices(loadCatalogue(t).SoC("hi3516ev300")); len(got) != 0 {
		t.Errorf("offered on another SoC: %+v", got)
	}

	spec, err := NewSpec(soc, "nor", "lite", 8, 0)
	if err != nil {
		t.Fatal(err)
	}
	if in, err := Resolve(spec, idx); err != nil || in.Linux.Name != SplitName("ak3918ev330", "lite") {
		t.Errorf("the SoC's own image: %+v %v", in.Linux, err)
	}
	spec.Device = "rollei-ipc88"
	in, err := Resolve(spec, idx)
	if err != nil {
		t.Fatal(err)
	}
	if got := in.Spec.Filename(); got != "openipc-ak3918ev330-nor-lite-rollei-ipc88-8mb.bin" {
		t.Errorf("file name %s", got)
	}
	images := &Images{Root: filepath.Join(dir, "images"), Releases: &Releases{Root: filepath.Join(dir, "releases")}}
	path, err := images.Build(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	off := soc.FirmwareOffset()
	if len(data) != 8<<20 || !bytes.Equal(data[:240_640], synthetic("boot", 240_640)) ||
		!bytes.Equal(data[off:off+int64(len(fw))], fw) {
		t.Error("not the bootloader and the camera's firmware.bin")
	}

	for name, s := range map[string]Spec{
		"unknown camera":  {SoC: soc, FlashType: "nor", Release: "lite", SizeMB: 8, Device: "nothing"},
		"path":            {SoC: soc, FlashType: "nor", Release: "lite", SizeMB: 8, Device: "../x"},
		"another edition": {SoC: soc, FlashType: "nor", Release: "ultimate", SizeMB: 8, Device: "rollei-ipc88"},
		"NAND":            {SoC: soc, FlashType: "nand", Release: "lite", Device: "rollei-ipc88"},
	} {
		if _, err := Resolve(s, idx); err == nil {
			t.Errorf("%s is not refused", name)
		}
	}
	idx.fits["ak3918ev330_lite_rollei-ipc88"] = Fit{FlashMB: 16}
	if _, err := Resolve(spec, idx); err == nil {
		t.Error("a build made for 16 MB is given for 8")
	}
}

// A camera's build may be another board's, which runs its SoC by an alias: its
// firmware.bin has that board's name, not the one in the package's.
func TestDeviceImageOfAnotherBoard(t *testing.T) {
	soc := loadCatalogue(t).SoC("gk7205v510")
	dir := t.TempDir()
	pkg := "gk7205v510_ultimate_zenointel-sd-2n-4g-nor-split.tgz"
	idx := splitIndex(t, filepath.Join(dir, "releases"), soc.UBootFilename, 240_640, pkg, "gk7205v500",
		splitFirmware(1_800_000, 3_000_000))
	a := idx.assets[pkg]
	a.Repo = RepoBuilder
	idx.assets[pkg] = a
	idx.fits = map[string]Fit{"gk7205v510_ultimate_zenointel-sd-2n-4g": {FlashMB: 16, Board: "gk7205v500"}}
	spec, err := NewSpec(soc, "nor", "ultimate", 16, 0)
	if err != nil {
		t.Fatal(err)
	}
	spec.Device = "zenointel-sd-2n-4g"
	in, err := Resolve(spec, idx)
	if err != nil {
		t.Fatal(err)
	}
	images := &Images{Root: filepath.Join(dir, "images"), Releases: &Releases{Root: filepath.Join(dir, "releases")}}
	if _, err := images.Build(context.Background(), in); err != nil {
		t.Error(err)
	}
}
