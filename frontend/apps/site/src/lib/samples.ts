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
