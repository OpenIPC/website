/**
 * The OpenIPC Club, as the site's own API answers it (service/internal/club):
 * who this browser is signed in as, the ways in, the member's own reports
 * and the maintainers' review queue.
 *
 * The session cookie's path is /api/v1/club, so the pages never carry it and
 * stay cached for everyone; a page learns who is signed in by asking
 * /api/v1/club/me. To spare every visitor that request, a browser that has
 * signed in remembers so in localStorage, and only then does the header ask.
 */
import type { Box } from './photo-check';
import type { ReportFile, ReportState } from './reports';

export interface Identity { provider: 'telegram' | 'github' | 'email'; handle: string; chat?: boolean }

export interface Member {
  id: string;
  name: string;
  maintainer: boolean;
  /** Was a maintainer, by a GitHub sign-in more than a week old: another one renews it. */
  maintainer_lapsed?: boolean;
  quiet: boolean;
  identities: Identity[];
  stars: number;
  /** The stars' sources: accepted reports, cameras on the Open Wall, and kernel crashes. */
  report_stars?: number;
  wall_stars?: number;
  crash_stars?: number;
  pending: number;
}

export interface Me {
  member: Member | null;
  sign_in: { telegram: string | null; github: boolean; email: boolean };
}

export interface MemberFile {
  position: number;
  kind: ReportFile['kind'];
  name: string;
  bytes: number;
  private?: boolean;
  url: string;
  /** What publishing it would pay now; once accepted, what it holds. */
  points: number;
  /** Why it pays less than alone: the same bytes published already, or the camera paid in another report. */
  reason?: StarReason;
  /** A photo's: its sender said it is of their own camera, taken by them. */
  own?: boolean;
  /** A photo's: what is published -- as sent, a blurred copy, or nothing. */
  public?: PhotoPublic;
  /** The blurred copy, for its sender and the maintainers. */
  public_url?: string;
  /** The regions the blurred copy has, as the reviewer drew them. */
  regions?: Box[];
}

export type PhotoPublic = 'as_sent' | 'blurred' | 'private';

/** Why a part of a report earns less than it would alone (service reports.Reason*). */
export type StarReason = 'known' | 'camera';

export interface BoardRef { id: string; model: string; manufacturer: string }

/** A camera the catalogue does not have, as its sender named it. */
export interface Proposal { maker: string; board: string; soc?: string }

/** The board publishing a proposal adds (service boards.NewModel). */
export interface NewBoard {
  maker_id: string;
  maker_name: string;
  model_id: string;
  model: string;
  soc?: string;
  /** A bare board, or a finished camera (board_models.kind); empty is a board. */
  kind?: string;
  /** Further markings as printed it answers to: the PCB under a camera's name. */
  aliases?: string[];
}

/** What the review page offers for a proposal (boards.Suggestion). */
export interface Suggestion extends NewBoard {
  maker_known: boolean;
  /** A board that already answers to the marking: link to it instead. */
  existing?: string;
  /** Boards it may be (a platform code, a device ID several share): a hint, not a link. */
  likely?: string[];
}

export interface MemberReport {
  id: string;
  received_at: string;
  status: ReportState;
  reviewed_at?: string;
  note?: string;
  review_note?: string;
  board?: BoardRef;
  proposal?: Proposal;
  /** When its sender last changed it. */
  edited_at?: string;
  /** The report this one was sent to go with, by a Club code. */
  joins?: string;
  chip?: string;
  files: MemberFile[];
  stars: number;
  pending: number;
  /** Never published and still waiting: its sender can take it back. */
  withdrawable?: boolean;
  /** ipctool's output's part, as a file's points and reason are the file's. */
  yaml_points?: number;
  yaml_reason?: StarReason;
  duplicate?: boolean;
}

export interface Queued {
  id: string;
  received_at: string;
  channel: string;
  status: ReportState;
  chip: string;
  sensor: string;
  board: BoardRef | null;
  models: string[];
  backup_consent: string;
  note?: string;
  tool?: string;
  yaml?: string;
  member?: string;
  guess?: { model_id: string; model: string; manufacturer: string };
  file_list: MemberFile[];
  potential: number;
  yaml_points?: number;
  yaml_reason?: StarReason;
  proposal?: Proposal;
  new_board?: Suggestion;
  joins?: string;
  edited_at?: string;
  /** Its sender's edits; sent back with a decision, which is refused if it moved. */
  revision: number;
  /** Other reports sharing an identifier's keyed hash: the same camera. */
  same_camera?: Sibling[];
  /** Other reports from the same network within a day, not already the same camera. */
  same_sender?: Sibling[];
  /** A report that already holds everything this one does. */
  duplicate_of?: Sibling;
  /** The last question a reviewer asked its sender: open while asked, answered once pending again. */
  question?: string;
  asked_at?: string;
  /** The report this one was sent to answer, from its receipt; and those sent to answer this one. */
  answers?: string;
  answered_by?: string[];
}

/** Another report in the queue's view of this one: its id, state and the boards it is on. */
export interface Sibling { id: string; status: ReportState; boards?: BoardRef[] }

const BASE = '/api/v1/club';
export const FLAG = 'openipc.club';

export class ClubError extends Error {
  constructor(public status: number, message: string) { super(message); }
}

async function call<T>(path: string, init?: RequestInit): Promise<T> {
  const r = await fetch(BASE + path, { credentials: 'same-origin', ...init, headers: { Accept: 'application/json', ...(init?.headers ?? {}) } });
  let body: unknown = null;
  try { body = await r.json(); } catch { /* an empty or HTML answer */ }
  if (!r.ok) throw new ClubError(r.status, (body as { error?: string } | null)?.error ?? `HTTP ${r.status}`);
  return body as T;
}

const post = <T>(path: string, data?: unknown) => call<T>(path, {
  method: 'POST',
  headers: { 'Content-Type': 'application/json' },
  body: data === undefined ? undefined : JSON.stringify(data),
});

/** The flag the header reads; storage can be refused, and then it is just absent. */
export function remembered(): boolean {
  try { return localStorage.getItem(FLAG) === '1'; } catch { return false; }
}

/** The event the navbar's badge listens for: who is signed in now, or null. */
export const CHANGED = 'openipc-club';

function remember(member: Member | null) {
  try {
    if (member) localStorage.setItem(FLAG, '1');
    else localStorage.removeItem(FLAG);
  } catch { /* private mode */ }
  if (typeof window !== 'undefined') window.dispatchEvent(new CustomEvent<Member | null>(CHANGED, { detail: member }));
}

export async function fetchMe(): Promise<Me> {
  const me = await call<Me>('/me');
  remember(me.member);
  return me;
}

export const startTelegram = () => post<{ link: string; expires_at: string }>('/telegram');

export type Poll =
  | { state: 'none' | 'expired' }
  | { state: 'pending'; expires_at: string }
  | { state: 'signed_in'; member: Member };

export async function pollLogin(): Promise<Poll> {
  const p = await call<Poll>('/login');
  if (p.state === 'signed_in') remember(p.member);
  return p;
}

export const startEmail = (email: string, locale: string) => post<{ sent: boolean }>('/email', { email, locale });

export async function signOut(): Promise<void> {
  await post('/logout');
  remember(null);
}

export const setQuiet = (quiet: boolean) => post<{ member: Member }>('/quiet', { quiet });

export async function rename(name: string): Promise<Member> {
  const r = await post<{ member: Member }>('/name', { name });
  remember(r.member);
  return r.member;
}

/** Whose account a link opened in another browser signs into. */
export const finishWho = (code: string) =>
  call<{ provider: 'telegram' | 'email'; who: string }>(`/finish/who?${new URLSearchParams({ code })}`);

export async function finishConfirm(code: string): Promise<Member> {
  const r = await post<{ member: Member }>('/finish', { code });
  remember(r.member);
  return r.member;
}

export const fetchMine = () => call<{ member: Member; reports: MemberReport[] }>('/reports');

export const fetchQueue = (status = 'pending') => call<{ reports: Queued[] }>(`/review?${new URLSearchParams({ status })}`);

/**
 * A question to a report's sender instead of a decision: told is how it was
 * sent to a member ('telegram', 'email', '' when nothing was), quiet that
 * they muted notices; a report sent signed out shows it on its receipt.
 */
export const ask = (id: string, question: string, revision?: number) =>
  post<{ told: '' | 'telegram' | 'email'; quiet: boolean }>(`/review/${encodeURIComponent(id)}`, {
    decision: 'ask', note: question, ...(revision !== undefined ? { revision } : {}),
  });

/** How sure a link a decision makes is, and why (the service's reports.Basis). */
export interface LinkBasis { certainty: 'confirmed' | 'probable' | 'guess'; evidence?: string }

/** A maintainer's decision. markings are what the existing board it is linked to was seen to carry. */
export const decide = (id: string, decision: 'publish' | 'reject', models: string[], note: string, newBoard?: NewBoard, revision?: number, basis?: LinkBasis,
  markings: string[] = []) =>
  post<{ points: number; total: number; board?: string }>(`/review/${encodeURIComponent(id)}`, {
    decision, models, note, ...(newBoard ? { new_board: newBoard } : {}), ...(revision !== undefined ? { revision } : {}),
    // A confirmed link with nothing to add is the service's default, left unsaid.
    ...(basis && (basis.certainty !== 'confirmed' || basis.evidence) ? { certainty: basis.certainty, ...(basis.evidence ? { evidence: basis.evidence } : {}) } : {}),
    ...(markings.length ? { markings } : {}),
  });

/**
 * A maintainer's word on one photo (service reports.ReviewPhoto): blur the
 * regions in its public copy, keep it private (not the sender's unit), or
 * publish it as sent again.
 */
export const reviewPhoto = (id: string, position: number, action: 'blur' | 'private' | 'as_sent', regions?: Box[]) =>
  post<{ public: PhotoPublic }>(`/review/${encodeURIComponent(id)}/files/${position}`, { action, ...(regions ? { regions } : {}) });

/** Markings typed one per line or comma-separated, as printed. */
export const markingList = (text: string) => text.split(/[\n,]+/).map((s) => s.trim()).filter(Boolean);

/** A code that makes `ipctool upload --note <code>` the member's report. */
export interface ReportCode { code: string; expires_at: string; joins?: string }

/** A code for a report sent from the camera, joining report joins if given. */
export const newReportCode = (joins?: string) =>
  post<{ code: ReportCode }>('/reports/code', joins ? { joins } : {}).then((r) => r.code);

/** The send form's answer: the report's receipt. */
export interface Sent {
  id: string;
  receipt_url: string;
  files: { kind: string; name: string; private?: boolean }[];
  /** Nothing in it names its board: a photo of the board's marking would place it. */
  marking_wanted?: boolean;
  /** The report it was sent to answer. */
  answers?: string;
  /** Sent signed out: the code that makes it a member's at /club. */
  claim_code?: string;
}

/** A report sent signed out, made the member's by its claim code. */
export interface Claimed { id: string; points: number; total: number }

export const claimReport = (code: string) => post<Claimed>('/reports/claim', { code: code.trim() });

/** Takes back a report never published: its files are deleted for good. */
export const withdrawReport = (id: string) => post<{ status: ReportState }>(`/reports/${encodeURIComponent(id)}/withdraw`);

/** A member's change to a report of theirs; pending again if it had been decided. */
export async function editReport(id: string, form: FormData): Promise<{ status: ReportState; rereview: boolean }> {
  const r = await fetch(`${BASE}/reports/${encodeURIComponent(id)}/edit`, { method: 'POST', body: form, credentials: 'same-origin' });
  let body: unknown = null;
  try { body = await r.json(); } catch { /* not JSON */ }
  if (!r.ok) throw new ClubError(r.status, (body as { error?: string } | null)?.error ?? `HTTP ${r.status}`);
  return body as { status: ReportState; rereview: boolean };
}

/**
 * The most one send may carry, all its files together, in MB. nginx takes at
 * most 300m in one request to /api/v1/reports and /api/v1/club/ (and so do
 * the mirrors), and refuses more before the service reads a byte; this
 * leaves room for the multipart framing and the fields.
 */
export const MAX_SEND_MB = 290;

/** Whether the files chosen are together more than one send may carry. */
export function tooLarge(files: (Blob | null)[]): boolean {
  return files.reduce((n, f) => n + (f?.size ?? 0), 0) > MAX_SEND_MB * 2 ** 20;
}

export async function sendReport(form: FormData): Promise<Sent> {
  const r = await fetch(`${BASE}/reports`, { method: 'POST', body: form, credentials: 'same-origin' });
  let body: unknown = null;
  try { body = await r.json(); } catch { /* not JSON */ }
  if (!r.ok) throw new ClubError(r.status, (body as { error?: string } | null)?.error ?? `HTTP ${r.status}`);
  return body as Sent;
}

/**
 * What one accepted thing earns, as the service counts it: reports.Points
 * for reports, wallstars.JoinStars/MonthStars/RareStars for cameras.
 */
// dump: ipctool's backup; rawDump: a chip read with a programmer or over TFTP (#458).
export const STARS = { item: 1, dump: 10, rawDump: 3, join: 5, month: 1, rare: 2 } as const;

/** A camera of the member's on the Open Wall (service/internal/wallstars). */
export interface Camera {
  token: string;
  name: string;
  soc: string;
  sensor: string;
  firmware: string;
  linked_at: string;
  first_seen: string;
  last_frame?: string;
  /** The last UTC day with a picture, YYYY-MM-DD. */
  last_day?: string;
  /** Qualifying days: a picture worth showing, and pictures that changed. */
  days: number;
  wall_days: number;
  stars: number;
  status: 'counting' | 'joined' | 'limit' | 'dark' | 'silent' | 'revoked';
  /** It holds one of the member's places; one silent for a month does not. */
  counts: boolean;
  need_days: number;
  need_age: number;
  next_star: number;
  rare: boolean;
  /** Its +5: still to be earned, paid, or why it earns none. */
  bonus: 'open' | 'paid' | 'same' | 'unknown' | 'max';
  show_owner: boolean;
  /** What its wall page says of it, in the member's words, and its board in the catalogue. */
  about: { text?: string; board?: { id: string; name: string } };
  /** Why a maintainer took that off the page. */
  about_hidden?: string;
}

/** The service's limit, wallstars.MaxAbout. */
export const MAX_ABOUT = 1000;

export interface LinkCode { code: string; expires_at: string; blocked?: boolean }

export interface Cameras { cameras: Camera[]; code: LinkCode | null; listed: boolean; max_cameras: number }

export const fetchCameras = () => call<Cameras>('/cameras');

export const newCameraCode = () => post<{ code: LinkCode }>('/cameras/code');

export const unlinkCamera = (token: string) => post<{ unlinked: boolean }>(`/cameras/${encodeURIComponent(token)}/unlink`);

export const showOwner = (token: string, show: boolean) => post<{ show: boolean }>(`/cameras/${encodeURIComponent(token)}/owner`, { show });

export const describeCamera = (token: string, text: string, board: string) =>
  post<{ saved: boolean }>(`/cameras/${encodeURIComponent(token)}/about`, { text, board });

export const setListed = (listed: boolean) => post<{ listed: boolean }>('/listed', { listed });

export interface Leader { rank: number; name: string; reports: number; wall: number; crashes: number; stars: number; you?: boolean }

/** How many take part over the period: counts, which list nobody. */
export interface ClubTotals { members: number; reporters: number; cameras: number }

export const fetchLeaderboard = (period: 'all' | '30d') =>
  call<{ period: string; members: Leader[]; totals?: ClubTotals }>(`/leaderboard?${new URLSearchParams({ period })}`);

/** Seconds left until an ISO time, never below zero. */
export function secondsLeft(iso: string, now = Date.now()): number {
  return Math.max(0, Math.round((Date.parse(iso) - now) / 1000));
}

/** 9:41 */
export function clock(seconds: number): string {
  return `${Math.floor(seconds / 60)}:${String(seconds % 60).padStart(2, '0')}`;
}

/** A maintainer's token for their own tools (GET /api/v1/club/tokens), never its value. */
export interface ClubToken {
  id: number; name: string; scope: string; allowed_cidr?: string;
  created_at: string; expires_at: string; revoked_at?: string; last_used_at?: string;
}
export const fetchTokens = () => call<{ tokens: ClubToken[] }>('/tokens').then((r) => r.tokens);
/** A new token: its value is in this answer and never again. */
export const mintToken = (name: string, days: number, allowedCidr: string, correct = false, samples = false) =>
  post<{ token: string; about: ClubToken }>('/tokens', { name, days, allowed_cidr: allowedCidr, correct, samples });
export const revokeToken = (id: number) => post<{ id: number; revoked: boolean }>(`/tokens/${id}/revoke`);
