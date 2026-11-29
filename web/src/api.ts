import type { Station, Timeline } from './types';

export class ApiError extends Error {
  constructor(
    message: string,
    readonly body: Record<string, unknown>,
  ) {
    super(message);
  }
}

async function getJSON<T>(url: string): Promise<T> {
  const res = await fetch(url);
  if (res.status === 401) {
    // The session expired or the server restarted: log in again and come back here.
    location.assign('/login?next=' + encodeURIComponent(location.pathname + location.search));
    throw new ApiError('Log in first.', {});
  }
  const body = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(body.error ?? `Request failed (${res.status})`, body);
  return body as T;
}

export function fetchStations(): Promise<Station[]> {
  return getJSON('/api/stations');
}

export interface Filters {
  actions?: string[];
  connector?: number;
  problems?: boolean;
}

export function fetchTimeline(station: string, from?: string, to?: string, f: Filters = {}): Promise<Timeline> {
  const q = new URLSearchParams({ station });
  if (from) q.set('from', from);
  if (to) q.set('to', to);
  if (f.actions?.length) q.set('actions', f.actions.join(','));
  if (f.connector !== undefined) q.set('connector', String(f.connector));
  if (f.problems) q.set('problems', '1');
  return getJSON(`/api/timeline?${q}`);
}

export interface Status {
  source: string;
  warnings: string[];
  masked: boolean;
}

export function fetchStatus(): Promise<Status> {
  return getJSON('/api/status');
}

export function fetchFieldDefaults(): Promise<Record<string, string[]>> {
  return getJSON('/api/fields/defaults');
}
