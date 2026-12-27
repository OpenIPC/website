package firmware

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/OpenIPC/website/service/internal/catalogue"
)

// NOR partition tables, keyed by the partition layout's size (8 or 16 MB),
// which is not always the chip's: a 32 MB chip carries the 16 MB layout, and
// a 16 MB chip may be asked for the 8 MB one. These offsets are what the
// installation page tells people to type into a bootloader; the image and the
// page must agree or a camera is bricked. The manifest golden
// (testdata/manifests.json, the reference images) is what proves this table
// is right.
type norLayout struct {
	KernelOffset, RootfsOffset, OverlayOffset int64
}

var norLayouts = map[int]norLayout{
	8:  {KernelOffset: 0x50000, RootfsOffset: 0x250000, OverlayOffset: 0x750000},
	16: {KernelOffset: 0x50000, RootfsOffset: 0x350000, OverlayOffset: 0xD50000},
}

// SigmaStar's vendor U-Boot boots with fixed mtdparts: its 16 MB layout
// keeps the 8 MB kernel partition, so the rootfs sits at 0x250000, not
// 0x350000. An image built from the other table was shipped once and panicked
// on root mount. The bootloader decides, not the chip: a SigmaStar SoC whose
// -nor.bin is OpenIPC/u-boot's openipc-sigmastar finds the layout at boot
// (ScansNORLayout, FixedMtdparts).
var fixedMtdpartsVendors = []string{"SigmaStar"}

var fixedMtdpartsLayouts = map[int]norLayout{
	8:  {KernelOffset: 0x50000, RootfsOffset: 0x250000, OverlayOffset: 0x750000},
	16: {KernelOffset: 0x50000, RootfsOffset: 0x250000, OverlayOffset: 0xC50000},
}

// NAND images put the kernel and rootfs at fixed offsets and end at the
// rootfs, rounded up to a page.
const (
	nandPage         = 2048
	nandKernelOffset = 0x100000
	nandRootfsOffset = 0x400000
	mb               = 1 << 20
)

// The UBI-only NAND layout (catalogue.SoC.UBINand), OpenIPC U-Boot's
// 768k(boot),256k(env),-(ubi): the NAND bootloader at 0 within its 768 KiB
// boot partition, the env left erased, and the whole UBI device, made from
// rootfs.ubifs.<board> (ubinize.go), at 0x100000, bounded by the end of the
// 128 MiB chip the installation page assumes. The image still ends at the
// UBI image rounded up to a page; the wizard writes it with write.trimffs.
// SplitOverlayMin is the least a split image leaves for rootfs_data: five
// 64 KiB erase blocks, the fewest jffs2 mounts, as the firmware build reserves
// (its Makefile's CHECK_SIZE of firmware.bin). With four, every boot formats
// the overlay, fails to mount it and loses the settings (OpenIPC/firmware#3286).
const SplitOverlayMin = 5 * 0x10000

// SplitFits says whether a build its size report describes makes a split
// image for a sizeMB chip: the uImage no longer than the bootloaders read,
// and firmware.bin -- the uImage, then the squashfs at the next 64 KiB --
// ending SplitOverlayMin short of the chip's end. The fixed slots' 2048 KiB kernel
// and 5120 KiB rootfs do not apply: the kernel divides the space at boot.
// The image builder still measures the members themselves.
func SplitFits(soc *catalogue.SoC, f Fit, sizeMB int) bool {
	kernel := int64(f.KernelKB) * 1024
	if f.KernelKB <= 0 || f.RootfsKB <= 0 || kernel > soc.KernelRead() {
		return false
	}
	firmware := (kernel+0xffff)&^0xffff + int64(f.RootfsKB)*1024
	return soc.FirmwareOffset()+firmware <= int64(sizeMB)*mb-SplitOverlayMin
}

const (
	ubiBootLimit = 0xc0000
	ubiOffset    = 0x100000
	ubiChipEnd   = 128 * mb
)

var (
	norSizes     = []int{8, 16, 32}
	norLayoutsMB = []int{8, 16}
	release      = regexp.MustCompile(`^[a-z0-9]+$`)
	// The SoC's own builds: t31a, t31l and t31x all build as t31.
	familyBuilds      = []string{"t31", "t40", "t30", "t23"}
	// The catalogue's linux_filename: the plain package, or on a split-only
	// SoC the split one it installs (openipc.<board>-nor-<edition>-split.tgz).
	boardFromFilename = regexp.MustCompile(`^openipc\.(.+)-(?:nor|nand|emmc|sd)-[a-z0-9]+(?:-split)?\.tgz$`)
)

// NaturalLayout is the partition layout a chip of this size carries.
func NaturalLayout(sizeMB int) int {
	if sizeMB <= 8 {
		return 8
	}
	return 16
}

// Spec is one image somebody can ask for.
type Spec struct {
	SoC       *catalogue.SoC
	FlashType string // nor | nand
	Release   string // lite, ultimate, fpv, ...
	SizeMB    int    // NOR only
	LayoutMB  int    // NOR only
	// Split is a NOR image of the split layout (catalogue.SoC.NORSplit): the
	// bootloader, then the -split package's one firmware.bin at the SoC's
	// firmware offset. Resolve sets it where the board publishes only that
	// package for the edition (hi3516cv6xx, hi3519dv500); where the plain
	// package is published (the gk7205v200 family) the image keeps the fixed
	// slots its bootloader boots as well.
	Split bool
	// Device is a camera model whose own builder build the image is made from
	// (Index.Devices), "" for the SoC's. Always split.
	Device string
}

// ErrInvalid is a request for something this builder does not make.
type ErrInvalid struct{ Msg string }

func (e ErrInvalid) Error() string { return e.Msg }

// NewSpec validates what arrives from a query string before any of it becomes
// a file name or an allocation.
func NewSpec(soc *catalogue.SoC, flashType, rel string, size, layout int) (Spec, error) {
	s := Spec{SoC: soc, FlashType: flashType, Release: rel, SizeMB: size, LayoutMB: layout}
	if !release.MatchString(rel) {
		return s, ErrInvalid{fmt.Sprintf("unknown firmware edition %q", rel)}
	}
	switch flashType {
	case "nand":
		s.SizeMB, s.LayoutMB = 0, 0
		if !NANDInstallable(soc) {
			return s, ErrInvalid{fmt.Sprintf("%s has no NAND bootloader", soc.Model)}
		}
		// SigmaStar's NAND goes through its own page, on the vendor NAND
		// U-Boot. Its -nor.bin, which a NAND image would otherwise carry, is
		// OpenIPC/u-boot's NOR-only build.
		if soc.Vendor.Name == "SigmaStar" {
			return s, ErrInvalid{fmt.Sprintf("%s has no NAND full image: its NAND install has its own procedure", soc.Model)}
		}
		return s, nil
	case "nor":
	default:
		return s, ErrInvalid{fmt.Sprintf("unknown flash type %q", flashType)}
	}
	if !slices.Contains(norSizes, size) {
		return s, ErrInvalid{fmt.Sprintf("unsupported NOR flash size %dMB (expected 8, 16, 32)", size)}
	}
	if layout == 0 {
		s.LayoutMB = NaturalLayout(size)
	}
	if !slices.Contains(norLayoutsMB, s.LayoutMB) || s.LayoutMB > size {
		return s, ErrInvalid{fmt.Sprintf("unsupported NOR partition layout %dMB on a %dMB chip", s.LayoutMB, size)}
	}
	return s, nil
}

func (s Spec) nand() bool { return s.FlashType == "nand" }

// ScansNORLayout says whether a SoC's NOR bootloader is a per-flash-type
// OpenIPC U-Boot (-nor.bin) that finds the kernel and rootfs at boot, so it
// boots the split layout's firmware.bin as well as the fixed slots.
func ScansNORLayout(soc *catalogue.SoC) bool {
	return strings.HasSuffix(soc.Bootloader("nor"), "-nor.bin")
}

// FixedMtdparts says whether a SoC's NOR install runs on a vendor U-Boot with
// one mtdparts string (fixedMtdpartsLayouts): SigmaStar, unless the
// bootloader named is one that finds the layout.
func FixedMtdparts(soc *catalogue.SoC) bool {
	return slices.Contains(fixedMtdpartsVendors, soc.Vendor.Name) && !ScansNORLayout(soc)
}

// NANDInstallable says whether a SoC has a bootloader that can drive NAND:
// not when its only one is a layout-scanning OpenIPC/u-boot NOR build
// (-nor.bin), which knows SPI NOR alone. SigmaStar's NAND goes through its
// vendor NAND U-Boot (NewSpec).
func NANDInstallable(soc *catalogue.SoC) bool {
	return !strings.HasSuffix(soc.Bootloader("nand"), "-nor.bin") ||
		slices.Contains(fixedMtdpartsVendors, soc.Vendor.Name)
}

func (s Spec) nor() norLayout {
	table := norLayouts
	if FixedMtdparts(s.SoC) {
		table = fixedMtdpartsLayouts
	}
	return table[NaturalLayout(s.LayoutMB)]
}

// Filename is what the visitor's browser saves. Unchanged for years, because
// people keep these files and compare them: the layout suffix
// appears only when the layout is not the chip's own.
func (s Spec) Filename() string {
	model := s.SoC.ModelDowncase()
	if s.nand() {
		return fmt.Sprintf("openipc-%s-nand-%s.bin", model, s.Release)
	}
	suffix := ""
	if s.LayoutMB != NaturalLayout(s.SizeMB) {
		suffix = fmt.Sprintf("-parts%dm", s.LayoutMB)
	}
	if s.Device != "" {
		return fmt.Sprintf("openipc-%s-nor-%s-%s-%dmb.bin", model, s.Release, s.Device, s.SizeMB)
	}
	return fmt.Sprintf("openipc-%s-nor-%s-%dmb%s.bin", model, s.Release, s.SizeMB, suffix)
}

// Board is the build name upstream publishes this SoC under.
func Board(soc *catalogue.SoC, idx *Index) string {
	board := ""
	if m := boardFromFilename.FindStringSubmatch(soc.LinuxFilename); m != nil {
		board = m[1]
	} else {
		board = soc.ModelDowncase()
		for _, f := range familyBuilds {
			if strings.HasPrefix(board, f) {
				board = f
				break
			}
		}
	}
	if idx != nil {
		board = idx.CanonicalBoard(board)
	}
	return board
}

// NORLimits is what a board's flash asks of a split image besides its size:
// where the firmware starts, and how much of it the bootloaders read as the
// kernel (0 when the board is not in the catalogue).
type NORLimits struct{ FirmwareOffset, KernelRead int64 }

// NORLimitsOf answers a board's limits by the name its builds carry, from the
// catalogue's SoC that installs that board.
func NORLimitsOf(cat *catalogue.Catalogue) func(board string) NORLimits {
	limits := map[string]NORLimits{}
	for _, s := range cat.All() {
		limits[Board(s, nil)] = NORLimits{s.FirmwareOffset(), s.KernelRead()}
	}
	return func(board string) NORLimits {
		if l, ok := limits[board]; ok {
			return l
		}
		return NORLimits{FirmwareOffset: (&catalogue.SoC{}).FirmwareOffset()}
	}
}

// BoardFor is the build name a flash type's firmware is published under:
// Board, unless the SoC names a separate NAND build (nand_board).
func BoardFor(soc *catalogue.SoC, idx *Index, flashType string) string {
	if flashType == "nand" && soc.NANDBoard != "" {
		if idx != nil {
			return idx.CanonicalBoard(soc.NANDBoard)
		}
		return soc.NANDBoard
	}
	return Board(soc, idx)
}

// LinuxAsset is the tarball carrying the kernel and rootfs: the split package
// for a split image.
func (s Spec) LinuxAsset(idx *Index) string {
	if s.Split {
		return SplitName(BoardFor(s.SoC, idx, s.FlashType), s.Release)
	}
	return fmt.Sprintf("openipc.%s-%s-%s.tgz", BoardFor(s.SoC, idx, s.FlashType), s.FlashType, s.Release)
}

// splitOnly says whether a NOR spec is made from the split package.
func splitOnly(s Spec, idx *Index) bool {
	return !s.nand() && SplitEdition(s.SoC, idx, s.Release)
}

// SplitEdition says whether a NOR edition installs from the split package:
// on a SoC with no fixed-slot build (nor_split_only) always, whatever plain
// package the index still lists for the board from before, and on any split
// SoC whenever the edition's split package is published -- the split layout
// is the standard, and a fixed-slot package beside it is not offered. Only an
// edition with no split package at all (builder's FPV builds) keeps the fixed
// slots.
func SplitEdition(soc *catalogue.SoC, idx *Index, edition string) bool {
	if !soc.NORSplit {
		return false
	}
	// A split-only SoC has nothing else to install, and needs no bootloader
	// that finds the layout: its kernel divides firmware.bin itself and
	// ignores the mtdparts= the bootloader passes (SigmaStar Infinity6C's
	// split_layout.c), so any U-Boot that bootm's the uImage at the firmware
	// offset boots it -- a fixed-mtdparts vendor's included.
	if soc.NORSplitOnly {
		return !builderFixedSlots(soc, idx, edition)
	}
	// Otherwise only behind a bootloader that finds the layout: a camera's
	// own, or an older one with fixed partitions, does not boot firmware.bin,
	// so a SoC that names no -nor.bin keeps listing the plain package it
	// installs. SigmaStar's and Ingenic's kernels divide firmware.bin
	// themselves, as on a split-only SoC, so a camera still on a vendor
	// U-Boot boots the split package too.
	if !ScansNORLayout(soc) && !kernelSplits(soc) {
		return false
	}
	_, split := idx.Asset(SplitName(BoardFor(soc, idx, "nor"), edition))
	return split
}

// kernelSplits says whether the SoC's firmware finds the split layout's
// partitions in firmware.bin and ignores the bootloader's mtdparts=
// (drivers/mtd/split_layout.c), so the fixed-mtdparts vendor U-Boot, which
// bootm's the uImage at the firmware offset, boots the split package:
// SigmaStar's Infinity6 to 6C kernels and Ingenic's T10 to T41 all have
// CONFIG_MTD_SPLIT_LAYOUT.
func kernelSplits(soc *catalogue.SoC) bool {
	return soc.Vendor.Name == "SigmaStar" || soc.Vendor.Name == "Ingenic"
}

// NORReleases are the NOR editions a SoC installs from. A split-only SoC
// (nor_split_only) counts only those whose split package is published: the
// plain one its board may still list is not what it installs.
func NORReleases(soc *catalogue.SoC, idx *Index) []string {
	board := BoardFor(soc, idx, "nor")
	rels := idx.Releases(board, "nor")
	if !soc.NORSplit || !soc.NORSplitOnly {
		return rels
	}
	var out []string
	for _, r := range rels {
		if _, ok := idx.Asset(SplitName(board, r)); ok || builderFixedSlots(soc, idx, r) {
			out = append(out, r)
		}
	}
	return out
}

// builderFixedSlots says whether a NOR edition is a builder stack published
// only as the plain package: the fixed-slot image it is made into is the one
// builder ships, even on a split-only SoC, whose own firmware's plain package
// is the stale one nor_split_only is there to skip.
func builderFixedSlots(soc *catalogue.SoC, idx *Index, edition string) bool {
	if idx == nil {
		return false
	}
	board := BoardFor(soc, idx, "nor")
	if _, split := idx.Asset(SplitName(board, edition)); split {
		return false
	}
	a, ok := idx.Asset(IndexName(board, "nor", edition))
	return ok && a.Repo == RepoBuilder
}

func (s Spec) ubi() bool { return s.nand() && s.SoC.UBINand() }

// Bootloader is the U-Boot asset the image starts with.
func (s Spec) Bootloader() string { return s.SoC.Bootloader(s.FlashType) }

// Members are the tarball entries the image is made of. On the UBI-only
// layout the kernel is inside the rootfs (its /boot), so there is no kernel
// member and kernel is "", and the rootfs is rootfs.ubifs, made into the UBI
// device as it is written (ubinize.go).
func (s Spec) Members(idx *Index) (kernel, rootfs string) {
	board := BoardFor(s.SoC, idx, s.FlashType)
	if s.Split {
		return "", "firmware.bin." + board
	}
	if s.ubi() {
		return "", "rootfs.ubifs." + board
	}
	if s.nand() {
		return "uImage." + board, "rootfs.ubi." + board
	}
	return "uImage." + board, "rootfs.squashfs." + board
}

// part is one region of the image: the bootloader, or the tarball member
// named by member.
type part struct {
	name          string
	member        string
	offset, limit int64
	limitName     string
	// ubinize: the member is a UBIFS image, written as the UBI device it
	// makes (ubinize.go)
	ubinize bool
}

// parts are the regions in flash order, the bootloader first, each bounded by
// the next. For the split NAND layout the rootfs is bounded only by the
// image, which it defines; on the UBI-only layout by the end of the chip.
func (s Spec) parts(kernel, rootfs string) []part {
	if s.Split {
		// firmware.bin -- the uImage, then the squashfs -- from where the
		// environment ends to SplitOverlayMin short of the chip's end: the
		// kernel makes rootfs_data of what follows the image, and with less
		// there would be no overlay to keep settings in.
		off := s.SoC.FirmwareOffset()
		return []part{
			{"u-boot", "", 0, off, "the firmware offset", false},
			{"firmware", rootfs, off, int64(s.SizeMB)*mb - SplitOverlayMin, "the last five blocks, kept for settings,", false},
		}
	}
	if s.ubi() {
		return []part{
			{"u-boot", "", 0, ubiBootLimit, "the boot partition", false},
			{"rootfs", rootfs, ubiOffset, ubiChipEnd, "the end of the chip", true},
		}
	}
	if s.nand() {
		return []part{
			{"u-boot", "", 0, nandKernelOffset, "the kernel offset", false},
			{"kernel", kernel, nandKernelOffset, nandRootfsOffset, "the rootfs offset", false},
			{"rootfs", rootfs, nandRootfsOffset, 1 << 40, "the end of the image", false},
		}
	}
	l := s.nor()
	return []part{
		{"u-boot", "", 0, l.KernelOffset, "the kernel offset", false},
		{"kernel", kernel, l.KernelOffset, l.RootfsOffset, "the rootfs offset", false},
		{"rootfs", rootfs, l.RootfsOffset, l.OverlayOffset, "the rootfs partition", false},
	}
}

// imageSize is the chip for NOR, and the end of the rootfs (the last part)
// rounded up to a page for NAND.
func (s Spec) imageSize(rootfs part, rootfsBytes int64) int64 {
	if !s.nand() {
		return int64(s.SizeMB) * mb
	}
	end := rootfs.offset + rootfsBytes
	return (end + nandPage - 1) / nandPage * nandPage
}
