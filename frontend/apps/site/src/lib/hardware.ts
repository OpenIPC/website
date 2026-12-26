/**
 * The SoC catalogue, as the hardware pages read it (#162).
 *
 * The data is data/catalogue/*.yml in the repository root -- one file per
 * vendor, reviewed in a pull request -- baked into ../data/catalogue.json by
 * `npm run export` (scripts/export-data.mjs), so that pages import JSON rather
 * than parse YAML, and export-data.test.ts fails when the two drift.
 *
 * What is NOT here is availability -- whether a visitor can generate an
 * installation guide, download firmware only, or neither. That is a question
 * about what upstream has published, answered from a release index a cron
 * refreshes hourly, so it cannot be baked into a page that may sit in a cache
 * for a week. The page states what was true when it was built and corrects
 * itself from /api/v1/hardware/availability.json on load; see
 * ../components/AvailabilityCell.tsx.
 */
import catalogue from '../data/catalogue.json';

export type Status = 'done' | 'mvp' | 'nos' | 'wip' | 'twin' | 'hlp' | 'neq' | 'rnd';

/** What a visitor can do with a chip. Soc#availability, in three states. */
export type Availability = 'wizard' | 'firmware_only' | 'none';

/** Whether majestic detects objects on the chip's NPU (scripts/export-data.mjs says what each means). */
export type ObjectDetection = 'yes' | 'untested' | 'not_yet';

export interface Soc {
  model: string;
  family: string | null;
  version: string | null;
  urlname: string;
  status: Status;
  load_address: string;
  featured: boolean;
  /** What a buyer compares the recommended chips by; the export requires them of every featured chip. */
  ram_mb?: number;
  /** The RAM is on the board rather than in the chip, and ram_mb is the most it takes. */
  ram_external?: boolean;
  npu_tops?: number;
  /** The figure is not the chip maker's own. */
  npu_tops_estimated?: boolean;
  object_detection?: ObjectDetection;
  segment: string | null;
  /** What a community expert has said about the chip, each point with its sources. */
  community_notes?: CommunityNotes;
  /** The wiki page that installs this chip, where it is not its vendor's (installGuide). */
  install_guide?: string;
}

export interface CommunityNotes {
  by: string;
  points: { text: string; sources: string[] }[];
}

export interface Vendor {
  name: string;
  urlname: string;
  full_name: string | null;
  website_url: string | null;
  /** The wiki page that installs this vendor's chips (installGuide). */
  install_guide?: string;
  socs: Soc[];
}

export const VENDORS: Vendor[] = catalogue.vendors as Vendor[];

/** The wiki's general installation page, for a chip with no guide of its own. */
export const GENERAL_INSTALL_GUIDE = 'https://github.com/OpenIPC/wiki/blob/master/en/installation.md';

/**
 * The wiki page that installs this chip: its own (Xiongmai's are one per
 * chip), else its vendor's (install-fullhan.md and the like), else the
 * general one. data/catalogue's install_guide.
 */
export function installGuide(vendor: Vendor, soc: Soc): string {
  return soc.install_guide ?? vendor.install_guide ?? GENERAL_INSTALL_GUIDE;
}

/** Soc#full_name: the vendor's name and the model, as the row prints it. */
export function fullName(vendor: Vendor, soc: Soc): string {
  return `${vendor.name} ${soc.model}`;
}

export interface Row {
  vendor: Vendor;
  soc: Soc;
}

/** Every SoC of every vendor, ordered as `Soc.order(:name, :model)` is. */
export function allRows(): Row[] {
  return VENDORS.flatMap((vendor) => vendor.socs.map((soc) => ({ vendor, soc })));
}

const DETECTION_ORDER: ObjectDetection[] = ['yes', 'untested', 'not_yet'];

/** The recommended chips, those that detect objects today first. */
export function featuredRows(): Row[] {
  const rank = ({ soc }: Row) => DETECTION_ORDER.indexOf(soc.object_detection!);
  return allRows().filter(({ soc }) => soc.featured).sort((a, b) => rank(a) - rank(b));
}

export function vendorRows(urlname: string): Row[] {
  const vendor = VENDORS.find((v) => v.urlname === urlname);
  if (!vendor) throw new Error(`No vendor "${urlname}" in the catalogue.`);
  return vendor.socs.map((soc) => ({ vendor, soc }));
}

export function vendorBySlug(urlname: string): Vendor {
  const vendor = VENDORS.find((v) => v.urlname === urlname);
  if (!vendor) throw new Error(`No vendor "${urlname}" in the catalogue.`);
  return vendor;
}

/** The address of a vendor's tab. */
export function vendorPath(vendor: Vendor): string {
  return `/cameras/vendors/${vendor.urlname}`;
}

/** The address of one SoC's wizard. */
export function socPath(vendor: Vendor, soc: Soc): string {
  return `/cameras/vendors/${vendor.urlname}/socs/${soc.urlname}`;
}

export const STATUSES: Status[] = ['neq', 'rnd', 'hlp', 'twin', 'wip', 'nos', 'mvp', 'done'];

/**
 * Each stage in words: `Soc::STATUS`, English in every locale as the origin
 * had it. It is the stage icon's title and alt, on the catalogue and in the
 * wizard, where an acronym -- "HLP" -- told a reader nothing.
 */
export const STATUS_WORDS: Record<Status, string> = {
  neq: 'No equipment on hands',
  rnd: 'Research and development',
  hlp: 'Looking for help',
  twin: 'Tested only in a digital twin',
  wip: 'Work in progress',
  nos: 'No streamer',
  mvp: 'Minimum viable product',
  done: 'Done and done!',
};

export const SOC_COUNT = allRows().length;

export const VENDOR_NAMES = VENDORS.map((v) => v.name);
