export interface ViewState {
  station?: string;
  from?: string;
  to?: string;
  row?: number;
  actions?: string[];
  connector?: number;
  problems?: boolean;
}

export function readState(): ViewState {
  const q = new URLSearchParams(window.location.search);
  const row = q.get('row');
  const connector = q.get('connector');
  const actions = q.get('actions');
  return {
    station: q.get('station') ?? undefined,
    from: q.get('from') ?? undefined,
    to: q.get('to') ?? undefined,
    row: row ? Number(row) : undefined,
    actions: actions ? actions.split(',').filter(Boolean) : undefined,
    connector: connector && !Number.isNaN(Number(connector)) ? Number(connector) : undefined,
    problems: q.get('problems') === '1' || undefined,
  };
}

export function stateQuery(s: ViewState): URLSearchParams {
  const q = new URLSearchParams();
  if (s.station) q.set('station', s.station);
  if (s.from) q.set('from', s.from);
  if (s.to) q.set('to', s.to);
  if (s.actions?.length) q.set('actions', s.actions.join(','));
  if (s.connector !== undefined) q.set('connector', String(s.connector));
  if (s.problems) q.set('problems', '1');
  if (s.row !== undefined) q.set('row', String(s.row));
  return q;
}

export function writeState(s: ViewState, extra?: Record<string, string>): void {
  const q = stateQuery(s);
  for (const [k, v] of Object.entries(extra ?? {})) q.set(k, v);
  const qs = q.toString();
  history.replaceState(null, '', qs ? `?${qs}` : window.location.pathname);
}
