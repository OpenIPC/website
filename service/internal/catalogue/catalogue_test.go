package catalogue

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The slug becomes a file name in the wizard export; one that could leave the
// directory, or that nginx would not serve, is refused when the catalogue loads.
func TestLoadRefusesAnUnsafeSlug(t *testing.T) {
	for _, slug := range []string{"../escape", "/abs", "a/b", "Upper", ".hidden", "sp ace"} {
		dir := t.TempDir()
		yml := "name: Vendor\nurlname: vendor\nsocs:\n  - model: X\n    urlname: '" + slug + "'\n"
		if err := os.WriteFile(filepath.Join(dir, "vendor.yml"), []byte(yml), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir); err == nil || !strings.Contains(err.Error(), "urlname") {
			t.Errorf("%q: loaded, or refused for the wrong reason (%v)", slug, err)
		}
	}
}

func TestTheRealCatalogueLoads(t *testing.T) {
	if _, err := Load("../../../data/catalogue"); err != nil {
		t.Fatal(err)
	}
}

// A former slug answers for the SoC it was renamed to, and may be neither a
// live slug nor two SoCs' former one: either would send an address to the
// wrong page.
func TestFormerly(t *testing.T) {
	load := func(yml string) (*Catalogue, error) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "vendor.yml"), []byte("name: Vendor\nurlname: vendor\nsocs:\n"+yml), 0o644); err != nil {
			t.Fatal(err)
		}
		return Load(dir)
	}
	c, err := load("  - {model: A, urlname: a, formerly: [old-a]}\n  - {model: B, urlname: b}\n")
	if err != nil {
		t.Fatal(err)
	}
	if c.Renamed("old-a") != c.SoC("a") || c.Renamed("a") != nil || c.SoC("old-a") != nil {
		t.Error("formerly does not answer for the renamed SoC alone")
	}
	for name, yml := range map[string]string{
		"a live slug":  "  - {model: A, urlname: a, formerly: [b]}\n  - {model: B, urlname: b}\n",
		"two SoCs":     "  - {model: A, urlname: a, formerly: [old]}\n  - {model: B, urlname: b, formerly: [old]}\n",
		"an odd shape": "  - {model: A, urlname: a, formerly: [Old/A]}\n",
	} {
		if _, err := load(yml); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}

// Every name ipctool gives a HiSilicon, Goke or Ingenic chip, as uploads spell
// it (OpenIPC/ipctool, src/hal: hal_hisi.c and ingenic.c, December 2026), is
// one the catalogue answers for, or is written down here as a chip it lacks.
func TestTheNamesCamerasReport(t *testing.T) {
	c, err := Load("../../../data/catalogue")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range strings.Fields(`
		gk7201v200 gk7201v300 gk7202v300 gk7205v200 gk7205v210 gk7205v300 gk7205v500
		gk7205v510 gk7205v530 gk7206v10 gk7206v10b gk7206v11 gk7206v11a gk7206v11at
		gk7206v12a gk7605v100 hi3516av100 hi3516av200 hi3516av300 hi3516cv100 hi3516cv200
		hi3516cv300 hi3516cv500 hi3516cv608 hi3516cv610 hi3516cv613 hi3516dv100 hi3516dv200
		hi3516dv300 hi3516dv500 hi3516ev100 hi3516ev200 hi3516ev300 hi3518av100 hi3518cv100
		hi3518ev100 hi3518ev200 hi3518ev201 hi3518ev300 hi3519dv500 hi3519v101 hi3520dv200
		hi3520dv400 hi3521av100 hi3521dv100 hi3521v100 hi3531av100 hi3535v100 hi3536cv100
		hi3536dv100 hi3536v100 t10 t10l t20 t20l t20x t21l t21n t21x t21z t23n t23x t30a
		t30l t30n t30x t31a t31al t31l t31lc t31n t31x t31zl t31zx t40a t40n t40nn t40xp
		t41a t41l t41lc t41lq t41n t41nq t41zl t41zn t41zx`) {
		if c.Reported(name) == "" {
			t.Errorf("%s: a camera's chip the catalogue does not know", name)
		}
	}
	for _, name := range strings.Fields(`
		gk7202v330 hi3556v100 hi3559av100 hi3559v100 t30z t31zc`) {
		if got := c.Reported(name); got != "" {
			t.Errorf("%s is %s now: move it to the list above", name, got)
		}
	}
	for name, want := range map[string]string{
		"T21N": "t21", "hi3516cv613": "hi3516cv610-20s", "hi3521av100": "hi3521a",
		"hi3516cv610":          "hi3516cv610", // which of them it does not say
		"hi3516cv610-ddr2-64m": "hi3516cv610-10b", "V83x": "v83x", "gk7205v300": "gk7205v300",
		"": "", "nosuchchip": "",
	} {
		if got := c.Reported(name); got != want {
			t.Errorf("%q is %q, want %q", name, got, want)
		}
	}
	if c.SoC("t21n") != nil || c.Renamed("t21n") != nil {
		t.Error("a reported name became an address")
	}
}

func TestAReportedNameIsNobodysAddress(t *testing.T) {
	for name, yml := range map[string]string{
		"a live slug":   "  - {model: A, urlname: a, reported_as: [b]}\n  - {model: B, urlname: b}\n",
		"a former slug": "  - {model: A, urlname: a, reported_as: [old]}\n  - {model: B, urlname: b, formerly: [old]}\n",
		"two SoCs":      "  - {model: A, urlname: a, reported_as: [x]}\n  - {model: B, urlname: b, reported_as: [x]}\n",
		"upper case":    "  - {model: A, urlname: a, reported_as: [X1]}\n",
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "vendor.yml"), []byte("name: Vendor\nurlname: vendor\nsocs:\n"+yml), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(dir); err == nil {
			t.Errorf("%s: loaded", name)
		}
	}
}
