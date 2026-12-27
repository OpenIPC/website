import { describe, expect, it } from "vitest";
import { defaultChip, fitOn, flashSegments, flashUse, hexOffset, isFixedSlots, isPacked, measureChip, storages } from "./summary";
import type { Sizes } from "./types";

function sizes(flash: number | null, kernel: number, rootfs: number, packages: string[] = [], nor?: Sizes["nor"]): Sizes {
  return {
    schema: 1, board: "b", variant: "lite", flash_mb: flash, kernel_version: "4.9.37",
    rootfs: { uncompressed_bytes: 1, compressed_bytes: 1, compression: "xz", compression_ratio: 0.4 },
    kernel: { image_path: null, uimage_bytes: 1, vmlinux_bytes: 1 },
    headroom: {
      kernel: { used_kb: kernel, cap_kb: 2048, headroom_kb: 2048 - kernel },
      rootfs: { used_kb: rootfs, cap_kb: 5120, headroom_kb: 5120 - rootfs },
    },
    packages: [], linux_components: { kernel_image: { image_path: null, uimage_bytes: 1, vmlinux_bytes: 1 }, modules: [], built_in: [], autoload_list: [] },
    removed_by_finalize: [], nor,
    downloads: packages.map((name) => ({ name, size: 1, sha256: "", storage: /-(nor|nand|emmc)/.exec(name)![1], url: "" })),
  };
}

// gk7201v200-lite, nightly-20261226: 396 KiB past the old 5120 KiB slot, and it fits.
const lite = sizes(8, 1851, 5516, ["openipc.gk7201v200-nor-lite-split.tgz"]);

describe("fitOn", () => {
  it("adds up whole blocks, whatever the old slots held", () => {
    const use = flashUse(lite)!;
    expect(use).toEqual({ bootKb: 320, kernelKb: 1856, rootfsKb: 5568, overlayMinKb: 320, kernelSpareKb: null });
    expect(fitOn(use, 8)).toEqual({ mb: 8, fits: true, overlayKb: 448, spareKb: 128 });
  });

  it("takes exactly five blocks of overlay, and not four", () => {
    expect(fitOn(flashUse(sizes(8, 2048, 5504))!, 8)).toMatchObject({ fits: true, overlayKb: 320, spareKb: 0 });
    expect(fitOn(flashUse(sizes(8, 2048, 5505))!, 8)).toMatchObject({ fits: false, overlayKb: 256, spareKb: -64 });
  });

  it("refuses a kernel longer than the bootloaders read, on any chip", () => {
    const nor = { firmware_offset_kb: 320, overlay_min_kb: 320, kernel_read_kb: 2048 };
    expect(flashUse(sizes(16, 2048, 4000, [], nor))!.kernelSpareKb).toBe(0);
    expect(fitOn(flashUse(sizes(16, 2048, 4000, [], nor))!, 16).fits).toBe(true);
    expect(fitOn(flashUse(sizes(16, 2049, 4000, [], nor))!, 16).fits).toBe(false);
  });

  it("starts the firmware where the board does", () => {
    const use = flashUse(sizes(16, 5666, 9376, [], { firmware_offset_kb: 768, overlay_min_kb: 320 }))!;
    expect(fitOn(use, 16).overlayKb).toBe(16384 - 768 - 5696 - 9408);
  });
});

describe("flashUse", () => {
  it("is null for a build with no NOR package, and without both sizes", () => {
    const nand = sizes(16, 2000, 9000, ["openipc.rv1126-nand-ultimate.tgz"]);
    expect(storages(nand)).toEqual(["nand"]);
    expect(flashUse(nand)).toBeNull();
    expect(flashUse(sizes(8, 3334, 0))).toBeNull();
  });

  it("gives no verdict on a build in fixed slots", () => {
    const fixed = sizes(8, 1851, 5516, ["openipc.gk7205v200-nor-lite.tgz"]);
    expect(isFixedSlots(fixed)).toBe(true);
    expect(flashUse(fixed)).toBeNull();
    expect(isFixedSlots(lite)).toBe(false);
    expect(isFixedSlots(sizes(8, 1, 1))).toBe(false);
  });

  it("counts a build that ships for both", () => {
    expect(flashUse(sizes(16, 2037, 13592, ["a-nand-ultimate.tgz", "a-nor-ultimate-split.tgz"]))).not.toBeNull();
  });
});

describe("defaultChip", () => {
  it("is the chip the build is made for, else the smallest it fits", () => {
    expect(defaultChip(flashUse(sizes(16, 1000, 3000))!, 16)).toBe(16);
    expect(defaultChip(flashUse(sizes(8, 2037, 13592))!, 8)).toBe(16);
    expect(defaultChip(flashUse(sizes(null, 1851, 5516))!, null)).toBe(8);
    expect(defaultChip(flashUse(sizes(8, 2037, 40000))!, 8)).toBeNull();
  });
});

describe("measureChip", () => {
  it("is the chip shown, else the one the build is made for, else the largest", () => {
    expect(measureChip(16, 8)).toBe(16);
    expect(measureChip(null, 8)).toBe(8);
    expect(measureChip(null, 128)).toBe(32);
  });
});

describe("flashSegments", () => {
  it("lays the parts back to back to the end of the chip", () => {
    expect(flashSegments(flashUse(lite)!, 8).map((s) => [s.kind, hexOffset(s.offsetKb), s.sizeKb])).toEqual([
      ["boot", "0x0", 320],
      ["kernel", "0x50000", 1856],
      ["rootfs", "0x220000", 5568],
      ["overlay", "0x790000", 448],
    ]);
  });

  it("gives offsets only for a build known to be split", () => {
    expect(isPacked(lite)).toBe(true);
    expect(isPacked(sizes(8, 1, 1, ["openipc.gk7205v200-nor-lite.tgz"]))).toBe(false);
    expect(isPacked(sizes(8, 1, 1))).toBe(false);
  });
});
