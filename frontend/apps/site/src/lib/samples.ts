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
