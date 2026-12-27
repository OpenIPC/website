/**
 * How a build sits on a NOR chip. U-Boot and its environment come first; the
 * kernel and the root filesystem follow back to back, each taking whole erase
 * blocks; the rest of the chip is the overlay that keeps the settings, which
 * needs a minimum of its own. Nothing else is fixed, so a build fits a chip
 * when these add up to no more than it holds. Pure, so the page and its tests
 * agree.
 */
import type { Sizes } from "./types";

/** An erase block, and the kernel's alignment for each part. */
export const BLOCK_KB = 64;
/** What the service says for a board (Sizes.nor); these stand in without it. */
const FIRMWARE_OFFSET_KB = 320;
const OVERLAY_MIN_KB = 320;
/** The chips cameras carry, in MB. */
export const CHIPS = [8, 16, 32] as const;

export type FlashUse = {
  bootKb: number;
  /** Rounded up to whole blocks, as they lie on the chip. */
  kernelKb: number;
  rootfsKb: number;
  overlayMinKb: number;
  /** What the kernel can still grow by before bootloaders cut it short; null when not known. */
  kernelSpareKb: number | null;
};

const blocks = (kb: number) => Math.ceil(kb / BLOCK_KB) * BLOCK_KB;

/** What `kernelKb` and `rootfsKb` of images take on a chip, with this report's boot area. */
export function useOf(s: Sizes, kernelKb: number, rootfsKb: number): FlashUse {
  return {
    bootKb: s.nor?.firmware_offset_kb ?? FIRMWARE_OFFSET_KB,
    kernelKb: blocks(kernelKb),
    rootfsKb: blocks(rootfsKb),
    overlayMinKb: s.nor?.overlay_min_kb ?? OVERLAY_MIN_KB,
    kernelSpareKb: s.nor?.kernel_read_kb ? s.nor.kernel_read_kb - kernelKb : null,
  };
}

/** The storages the build was published for, NOR first; empty when it published no package. */
export function storages(s: Sizes): string[] {
  const order = ["nor", "nand", "emmc", "sd"];
  return order.filter((k) => s.downloads?.some((d) => d.storage === k));
}

/**
 * A build from before the split layout: its only NOR package puts the kernel
 * and root filesystem in fixed slots, which adding them up says nothing about.
 */
export function isFixedSlots(s: Sizes): boolean {
  const nor = s.downloads?.filter((d) => d.storage === "nor") ?? [];
  return nor.length > 0 && !nor.some((d) => d.name.endsWith("-split.tgz"));
}

/** The build on NOR flash; null when it ships for other flash only, uses fixed slots or did not report both sizes. */
export function flashUse(s: Sizes): FlashUse | null {
  const kernel = s.headroom?.kernel?.used_kb;
  const rootfs = s.headroom?.rootfs?.used_kb;
  const on = storages(s);
  if (!kernel || !rootfs || isFixedSlots(s) || (on.length > 0 && !on.includes("nor"))) return null;
  return useOf(s, kernel, rootfs);
}

export type Fit = {
  mb: number;
  fits: boolean;
  /** Left after the firmware for the overlay; negative when the firmware alone overruns the chip. */
  overlayKb: number;
  /** What the firmware can still grow by, or minus what it is over by. */
  spareKb: number;
};

export function fitOn(use: FlashUse, mb: number): Fit {
  const overlayKb = mb * 1024 - use.bootKb - use.kernelKb - use.rootfsKb;
  const spareKb = overlayKb - use.overlayMinKb;
  return { mb, fits: spareKb >= 0 && (use.kernelSpareKb ?? 0) >= 0, overlayKb, spareKb };
}

/** The chip to show first: the one the build is made for, else the smallest it fits. */
export function defaultChip(use: FlashUse, flashMb: number | null): number | null {
  const fitting = CHIPS.filter((mb) => fitOn(use, mb).fits);
  return fitting.find((mb) => mb === flashMb) ?? fitting[0] ?? null;
}

/**
 * The chip Trends and What if count against: the one shown, or when the build
 * fits none, the one it is made for, where what is left comes out negative.
 */
export function measureChip(shown: number | null, flashMb: number | null): number {
  return shown ?? CHIPS.find((mb) => mb === flashMb) ?? CHIPS[CHIPS.length - 1];
}

export type SegmentKind = "boot" | "kernel" | "rootfs" | "overlay";
export type Segment = { kind: SegmentKind; offsetKb: number; sizeKb: number };

/** A chip the build fits, part by part from its start. */
export function flashSegments(use: FlashUse, mb: number): Segment[] {
  const sizes: Array<[SegmentKind, number]> = [
    ["boot", use.bootKb],
    ["kernel", use.kernelKb],
    ["rootfs", use.rootfsKb],
    ["overlay", fitOn(use, mb).overlayKb],
  ];
  let offsetKb = 0;
  return sizes.map(([kind, sizeKb]) => {
    const seg = { kind, offsetKb, sizeKb };
    offsetKb += sizeKb;
    return seg;
  });
}

/** Whether the parts are known to lie where the map draws them: the build lists a split package. */
export function isPacked(s: Sizes): boolean {
  return !!s.downloads?.some((d) => d.storage === "nor" && d.name.endsWith("-split.tgz"));
}

/** "0x250000" -- an offset as a bootloader command would write it. */
export function hexOffset(kb: number): string {
  return "0x" + (kb * 1024).toString(16).toUpperCase();
}
