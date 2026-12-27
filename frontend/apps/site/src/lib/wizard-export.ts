/**
 * The shape of one SoC's export (#163), as the island reads it.
 *
 * Written by `WizardExport.write_all` and served from /api/v1/wizard/<soc>.json
 * rather than built into the bundle: it is a function of the release index,
 * which a publisher refreshes on the host, and the bundle is built in CI where
 * that file does not exist.
 */
import type { Patterns } from './wizard-input';
import type { Availability } from './wizard-menu';

/** One combination the menu can offer, and what the page shows for it. */
export interface Combination {
  flash_type: string;
  partition_layout: string | null;
  edition: string;
  network_interface: string;
  sd_card_slot: string;
  /** Present instead of the rest on the two combinations with a page of their own. */
  page?: string;
  flash_size?: number;
  layout_size?: number;
  flash_family?: string;
  firmware_url?: string;
  firmware_filename?: string;
  default_bootloader_layout?: boolean;
  layout_commands?: boolean;
  bootloader_variables?: string[];
  warnings?: string[];
  blocks?: Record<string, string>;
  mac_variant?: Record<string, string>;
  /** The bootloader keeps the MAC it made up; the reader's goes on from Linux with set_mac (#544). */
  mac_in_linux?: boolean;
}

/** One pooled command block. */
export interface Block {
  lines: string[];
  /** `firmware.installation.*` keys for the notes under it. */
  notes: string[];
  /** Whether it opens with the do-not-paste line. */
  no_paste: boolean;
}

/** A bundle upstream actually publishes, for the links out to GitHub. */
export interface PublishedBundle {
  flash_type: string;
  release: string;
  url: string;
  filename: string;
  /** A split NOR bundle's one member, firmware.bin.<board>; absent on a plain bundle. */
  firmware_file?: string;
}

/** One camera model's own build, which download_full_image takes as `device`. */
export interface DeviceImage {
  /** As OpenIPC/builder names the camera. */
  name: string;
  release: string;
  /** The flash the build is made for, in MB. */
  flash_size: number;
}

export interface WizardDocument {
  soc: string;
  model: string;
  vendor: string;
  load_address: string;
  board: string;
  instructable: boolean;
  availability: 'wizard' | 'firmware_only' | 'none';
  bootloader_published: boolean;
  uboot_filename: string;
  linux_filename: string;
  /** What is inside the bundle: the kernel and the root filesystem. */
  kernel_file: string;
  rootfs_file: string;
  bl_url: string;
  /**
   * The NAND bootloader, present only on the SoCs whose NAND is one UBI
   * device (u-boot-xmedia's 768k(boot),256k(env),-(ubi)). Upstream builds it
   * apart from the NOR one, which `uboot_filename` and `bl_url` then name.
   * Absent everywhere else: one bootloader serves both flash types there.
   */
  uboot_nand_filename?: string;
  bl_nand_url?: string;
  bootloader_nand_published?: boolean;
  published: PublishedBundle[];
  /** Camera models with an image of their own; absent where there are none. */
  devices?: DeviceImage[];
  patterns: Patterns;
  editions: Availability;
  offerable: string[];
  default_flash_chip: string;
  /** The smallest NOR chip, in MB, any build fits, when more than 8 (#285). */
  needs_flash_mb?: number;
  /** NAND is installed from the camera's own bootloader: the only OpenIPC one is a NOR build. */
  nand_stock_only?: boolean;
  special_pages: Record<string, string | undefined>;
  blocks: Record<string, Block>;
  mac_variants: Record<string, string[]>;
  combinations: Combination[];
}

/**
 * The combination this configuration names, or nothing if the export has none.
 *
 * A blank interface or SD slot is eth and nosd. The form has no network menu,
 * and sends its SD one only when it says `sd`, so a submission usually
 * carries neither. The blank is kept in the settings so the permanent link
 * matches character for character, and turned into a page here.
 */
export function combinationFor(
  document: WizardDocument,
  settings: { flashType: string; partitionLayout?: string; firmwareVersion: string;
              networkInterface: string; sdCardSlot: string },
): Combination | null {
  const network = settings.networkInterface || 'eth';
  const sd = settings.sdCardSlot || 'nosd';

  return document.combinations.find((entry) => entry.flash_type === settings.flashType
    && (entry.partition_layout ?? '') === (settings.partitionLayout ?? '')
    && entry.edition === settings.firmwareVersion
    && entry.network_interface === network
    && entry.sd_card_slot === sd) ?? null;
}

/**
 * The bootloader a flash chip installs: the NAND build on NAND where the SoC
 * has one, and the single (or NOR) build otherwise. The commands already name
 * the right file; this is the download link beside them, which must match.
 */
export function bootloaderFor(
  document: Pick<WizardDocument, 'uboot_filename' | 'bl_url' | 'bootloader_published'
    | 'uboot_nand_filename' | 'bl_nand_url' | 'bootloader_nand_published'>,
  flashType: string,
): { filename: string; url: string; published: boolean } {
  if (flashType === 'nand' && document.uboot_nand_filename) {
    return {
      filename: document.uboot_nand_filename,
      url: document.bl_nand_url ?? '',
      published: document.bootloader_nand_published ?? false,
    };
  }
  return { filename: document.uboot_filename, url: document.bl_url, published: document.bootloader_published };
}
