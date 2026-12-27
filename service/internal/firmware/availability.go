package firmware

import (
	"bytes"
	"encoding/json"
	"net/http"
	"slices"
	"sort"
	"time"

	"github.com/OpenIPC/website/service/internal/catalogue"
	"github.com/OpenIPC/website/service/internal/httpx"
)

// Availability is what the installation pages ask of each SoC (#298):
// `wizard` when upstream publishes firmware and a bootloader for it, so a
// full image can be assembled; `firmware_only` when it publishes firmware but
// no bootloader; `none` otherwise. It is the one column of the prerendered
// hardware pages that would go stale between builds, so it is answered live
// from the firmware index, which moves when a build is pushed.
func Availability(soc *catalogue.SoC, idx *Index) string {
	if idx == nil {
		// No index at all: a SoC naming a firmware file is assumed
		// published, so its firmware is still worth linking. It is never
		// `wizard`, whatever bootloader it names: the wizard builds every
		// document from the same index and answers 503 without one, so a
		// guide offered here would be refused when it was followed. First
		// V831 and the Anyka chips (no bootloader), then the Anyka chips
		// again once they named theirs, showed the gap one SoC at a time.
		if soc.LinuxFilename != "" {
			return "firmware_only"
		}
		return "none"
	}
	nand := BoardFor(soc, idx, "nand")
	if len(NORReleases(soc, idx)) == 0 && len(idx.Releases(nand, "nand")) == 0 {
		// A board that boots from eMMC or an SD card has its image to
		// download, and nothing the wizard installs.
		for _, storage := range CardStorages {
			if len(idx.Releases(Board(soc, idx), storage)) > 0 {
				return "firmware_only"
			}
		}
		return "none"
	}
	// A flash type counts when it has firmware and the bootloader that flash
	// type installs. That is one file for most SoCs, and two -- the NOR and
	// the NAND build -- for the UBI-only ones, which upstream publishes apart.
	for _, ft := range []string{"nor", "nand"} {
		rels := idx.Releases(BoardFor(soc, idx, ft), ft)
		if ft == "nor" {
			rels = NORReleases(soc, idx)
		}
		if ft == "nand" && !NANDInstallable(soc) {
			continue
		}
		if len(rels) > 0 && BootloaderPublished(soc, idx, ft) {
			return "wizard"
		}
	}
	return "firmware_only"
}

// CardStorages are the storage types whose images are only linked: the wizard
// installs NOR and NAND.
var CardStorages = []string{"emmc", "sd"}

// BootloaderPublished says whether the bootloader a flash type installs is in
// the index.
func BootloaderPublished(soc *catalogue.SoC, idx *Index, flashType string) bool {
	name := soc.Bootloader(flashType)
	if name == "" {
		return false
	}
	_, ok := idx.Asset(name)
	return ok
}

// AvailabilityMap is every SoC's state, keyed by slug.
func AvailabilityMap(cat *catalogue.Catalogue, idx *Index) map[string]string {
	out := map[string]string{}
	for _, soc := range cat.All() {
		out[soc.URLName] = Availability(soc, idx)
	}
	return out
}

// FPVMap is, for each SoC whose wizard can install one on NOR, the FPV
// editions builder publishes for it (#390), in FPVEditions order. /low-latency
// reads it to link each stack into the installer as a 16 MB NOR camera, so a
// NAND-only build is not listed: the installer would open on Lite instead.
func FPVMap(cat *catalogue.Catalogue, idx *Index) map[string][]string {
	out := map[string][]string{}
	if idx == nil {
		return out
	}
	for _, soc := range cat.All() {
		if !BootloaderPublished(soc, idx, "nor") {
			continue
		}
		board := BoardFor(soc, idx, "nor")
		var eds []string
		for _, e := range NORReleases(soc, idx) {
			// The package the installer makes the image from: a split-only
			// SoC's plain build is not one it can download.
			name := IndexName(board, "nor", e)
			if SplitEdition(soc, idx, e) {
				name = SplitName(board, e)
			}
			if a, ok := idx.Asset(name); ok && a.Repo == RepoBuilder && slices.Contains(FPVEditions, e) {
				eds = append(eds, e)
			}
		}
		if len(eds) > 0 {
			slices.SortFunc(eds, func(a, b string) int {
				return slices.Index(FPVEditions, a) - slices.Index(FPVEditions, b)
			})
			out[soc.URLName] = eds
		}
	}
	return out
}

// AvailabilityHandler answers /api/v1/hardware/availability.json: socs in slug
// order, and when the answer was made, because the page decides whether to
// trust it.
type AvailabilityHandler struct {
	Catalogue *catalogue.Catalogue
	Index     Source
	Now       func() time.Time
}

func (h *AvailabilityHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	idx, err := h.Index.Current()
	if err != nil {
		idx = nil
	}
	now := time.Now
	if h.Now != nil {
		now = h.Now
	}
	body := availabilityJSON(AvailabilityMap(h.Catalogue, idx), FPVMap(h.Catalogue, idx), now())
	hd := w.Header()
	hd.Set("Cache-Control", "max-age=300, public, stale-while-revalidate=3600")
	httpx.VaryByAcceptLanguage(hd)
	httpx.WriteJSON(w, r, body)
}

func availabilityJSON(socs map[string]string, fpv map[string][]string, at time.Time) []byte {
	slugs := make([]string, 0, len(socs))
	for s := range socs {
		slugs = append(slugs, s)
	}
	sort.Strings(slugs)
	var b bytes.Buffer
	b.WriteString(`{"generated_at":`)
	stamp, _ := json.Marshal(at.UTC().Format(time.RFC3339))
	b.Write(stamp)
	b.WriteString(`,"socs":{`)
	for i, s := range slugs {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(s)
		v, _ := json.Marshal(socs[s])
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteString(`},"fpv":`)
	// encoding/json writes map keys sorted, so the body stays stable.
	f, _ := json.Marshal(fpv)
	b.Write(f)
	b.WriteByte('}')
	return b.Bytes()
}
