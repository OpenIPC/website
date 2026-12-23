/**
 * A member's cameras that send samples to train the cameras' models on
 * (service/internal/samples): the enrolment code, how many each sent,
 * revoking one, and deleting everything. Nobody reads the samples here:
 * they go to the training machines.
 */
import { ClubError } from './club';

export interface SampleCamera {
  id: string;
  name: string;
  enrolled_at: string;
  revoked_at?: string;
  samples: number;
  today: number;
  /** The owner lets maintainers see what it sent before samples were shown to them. */
  shown_all?: boolean;
}

async function call<T>(url: string, init?: RequestInit): Promise<T> {
  const r = await fetch(url, { credentials: 'same-origin', ...init, headers: { Accept: 'application/json', ...(init?.headers ?? {}) } });
  let body: unknown = null;
  try { body = await r.json(); } catch { /* not JSON */ }
  if (!r.ok) throw new ClubError(r.status, (body as { error?: string } | null)?.error ?? `HTTP ${r.status}`);
  return body as T;
}

export const fetchSampleCameras = () => call<{ cameras: SampleCamera[] }>('/api/v1/club/samples/mine');
export const newSampleCode = () => call<{ code: string; expires_at: string }>('/api/v1/club/samples/code', { method: 'POST' });
export const revokeSampleCamera = (id: string) =>
  call<{ revoked: boolean }>(`/api/v1/club/samples/cameras/${encodeURIComponent(id)}/revoke`, { method: 'POST' });
export const deleteMySamples = () => call<{ deleted: number }>('/api/v1/club/samples/delete', { method: 'POST' });

/**
 * The maintainers' first look at the training data
 * (GET /api/v1/club/samples/overview, samples.Overview): counts and
 * distributions only -- never a sample, a read plate or an owner.
 */
export interface Count { key: string; n: number }
export type FlagLevel = 'critical' | 'warning' | 'info';
export interface Flag { level: FlagLevel; kind: string; subject?: string; value?: number }
export interface OverviewDay { day: string; samples: number; bytes: number; models: Record<string, number> }
export interface OverviewCamera {
  id: string;
  enrolled_at: string;
  revoked: boolean;
  samples: number;
  bytes: number;
  last_at?: string;
  samples_24h: number;
  bytes_24h: number;
  share_7d: number;
  soc?: string;
  sensor?: string;
  build?: string;
}
export interface OverviewBuild { build: string; samples: number; cameras: number; first: string; last: string; defect?: string }
export interface OverviewModel {
  name: string;
  output: string;
  revs: number[];
  samples: number;
  stages: number;
  results: number;
  empty: number;
  /** Each stage's top score, in tenths: [0, 0.1), ..., [0.9, 1]. */
  scores: number[];
  /** The most given labels, of labels_all in all. */
  labels: Count[];
  labels_all: number;
  sizes?: Count[];
  /** The most made decisions, of decisions_all in all. */
  decisions: Count[];
  decisions_all: number;
  day: number;
  night: number;
}
export interface Overview {
  generated_at: string;
  /** readable false: the samples' disk could not be read, and free space is unknown. */
  storage: { readable: boolean; free_bytes: number; floor_bytes: number; sample_bytes: number; daily_bytes_7d: number };
  totals: {
    samples: number; samples_24h: number; cameras: number; revoked: number; sending_24h: number; members: number;
    codes_issued_30d: number; codes_used_30d: number;
  };
  limits: { per_camera: number; bytes_per_camera: number; bytes_per_member: number };
  daily: OverviewDay[];
  cameras: OverviewCamera[];
  builds: OverviewBuild[];
  models: OverviewModel[];
  triggers: Count[];
  light: Count[];
  answers: { since: string; enrol: Record<string, number>; upload: Record<string, number> };
  flags: Flag[];
}

export const fetchOverview = () => call<Overview>('/api/v1/club/samples/overview');

export const setShownAll = (id: string, all: boolean) =>
  call<{ shown_all: boolean }>(`/api/v1/club/samples/cameras/${encodeURIComponent(id)}/shown`, {
    method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ all }),
  });

/**
 * The maintainers' gallery (GET /api/v1/club/samples/gallery): samples
 * received since samples were shown to maintainers, and those of cameras
 * whose owners said so. Coordinates are in the picture's own pixels.
 */
export interface GalleryBox { box?: number[]; quad?: number[]; label?: string; score?: number; kept?: boolean }
export interface GalleryItem {
  id: string;
  camera: string;
  received_at: string;
  why: string;
  light: string;
  build?: string;
  frame_w: number;
  frame_h: number;
  frame: boolean;
  boxes: GalleryBox[];
  models: string[];
  regions: number;
  /** The stage the sample was kept for: its model, decision and best score. */
  trigger_model?: string;
  decision?: string;
  top_score?: number;
  /** A plate look: the crop the reader read (regions/<n>.jpg), its read and confidence. */
  crop?: string;
  text?: string;
  text_conf?: number;
}
export interface GalleryPage { items: GalleryItem[]; next?: string; shown: number; hidden: number; collapsed: number }
/** Each list is any of its values. */
export interface GalleryFilter {
  model?: string[]; label?: string[]; decision?: string[]; why?: string[]; light?: string[]; camera?: string[]; build?: string[];
  score_min?: number; score_max?: number; dropped?: boolean; collapse?: Collapse; before?: string;
}
export const FACETS = ['model', 'label', 'decision', 'why', 'light', 'camera', 'build'] as const;
/** Near-duplicates folded: one sample a camera sent in each minute, hour or day. */
export const COLLAPSE = ['minute', 'hour', 'day'] as const;
export type Collapse = (typeof COLLAPSE)[number];
export type Facet = (typeof FACETS)[number];
export type GalleryFacets = Record<Facet, Count[]>;

/** A filter as query parameters, the service's and the address's alike. */
export function filterParams(f: GalleryFilter): URLSearchParams {
  const q = new URLSearchParams();
  for (const k of FACETS) for (const v of f[k] ?? []) q.append(k, v);
  if (f.score_min !== undefined) q.set('score_min', String(f.score_min));
  if (f.score_max !== undefined) q.set('score_max', String(f.score_max));
  if (f.dropped) q.set('dropped', '1');
  if (f.collapse) q.set('collapse', f.collapse);
  if (f.before) q.set('before', f.before);
  return q;
}

/** A filter from the address: near-duplicates are folded by the minute unless it says otherwise (collapse=0 keeps them). */
export function parseFilter(q: URLSearchParams): GalleryFilter {
  const f: GalleryFilter = {};
  for (const k of FACETS) {
    const v = q.getAll(k).filter(Boolean);
    if (v.length) f[k] = v;
  }
  const num = (k: string) => {
    const v = q.get(k);
    const n = v === null || v === '' ? NaN : Number(v);
    return Number.isFinite(n) && n >= 0 && n <= 1 ? n : undefined;
  };
  const lo = num('score_min');
  const hi = num('score_max');
  if (lo !== undefined) f.score_min = lo;
  if (hi !== undefined) f.score_max = hi;
  if (q.get('dropped') === '1') f.dropped = true;
  const c = q.get('collapse');
  if (c === null) f.collapse = 'minute';
  else if ((COLLAPSE as readonly string[]).includes(c)) f.collapse = c as Collapse;
  return f;
}

/** A stage of a sample's document, as much of it as the gallery draws. */
export interface SampleStage {
  id: string;
  parent?: { stage: string; item: number };
  model: { name: string; rev: number };
  output: string;
  labels?: string[];
  input?: { file?: string; box?: number[] };
  result: Array<{ box?: number[]; quad?: number[] | number[][]; label?: string; score?: number; kept?: boolean;
    text?: string; conf?: number; glyph_conf?: number[]; track?: number; mask?: string }>;
  logic?: { name: string; rev: number; decision: string };
}
export interface SampleDoc {
  time?: string;
  device?: Record<string, string>;
  scene?: Record<string, unknown>;
  frame?: { w: number; h: number; file?: string };
  stages: SampleStage[];
  trigger: { stage?: string; why: string };
}
export interface GallerySample extends GalleryItem { doc: SampleDoc; files: string[] }

export const fetchGallery = (f: GalleryFilter) => {
  const q = filterParams(f);
  return call<GalleryPage>(`/api/v1/club/samples/gallery${q.size ? `?${q}` : ''}`);
};
export const fetchFacets = (f: GalleryFilter) => {
  const q = filterParams({ ...f, before: undefined });
  return call<GalleryFacets>(`/api/v1/club/samples/facets${q.size ? `?${q}` : ''}`);
};
export const fetchSample = (id: string) => call<GallerySample>(`/api/v1/club/samples/${encodeURIComponent(id)}`);
export const sampleFile = (id: string, name: string) => `/api/v1/club/samples/${encodeURIComponent(id)}/files/${name}`;
