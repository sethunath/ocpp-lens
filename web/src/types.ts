export type Direction = 'charger_to_csms' | 'csms_to_charger';
export type Status = 'ok' | 'error' | 'late' | 'unanswered' | 'pending' | 'orphan' | 'rejected' | 'fault';

export interface Field {
  name: string;
  value: string;
}

export interface Message {
  seq: number;
  station: string;
  receivedAt: string;
  direction: Direction;
  kind: 2 | 3 | 4;
  messageId: string;
  action?: string;
  payload?: unknown;
  errorCode?: string;
  errorDescription?: string;
}

export interface Row {
  type: 'exchange' | 'group';
  at: string;
  direction: Direction;
  action: string;
  status: Status;
  request?: Message;
  response?: Message;
  latencyMs?: number;
  duplicateReplies?: number;
  fields?: Field[];
  connector?: number;
  count?: number;
  children?: Row[];
}

export interface Station {
  id: string;
  // Only file sources fill these; a database can't afford them per charger.
  first?: string;
  last?: string;
  count?: number;
}

export interface Timeline {
  station: string;
  from: string;
  to: string;
  oldest: string;
  newest: string;
  messageCount: number;
  actionCounts: Record<string, number>;
  rows: Row[];
  tracks: Tracks;
  anomalies: Anomaly[];
  // A type filter left messages out: tracks are incomplete and no rules ran.
  tracksPartial: boolean;
}

// The seq that identifies a row in the URL: the request's, or the response's for an orphan.
export function rowSeq(r: Row): number | undefined {
  return r.request?.seq ?? r.response?.seq;
}

export function field(r: Row, name: string): string | undefined {
  return r.fields?.find((f) => f.name === name)?.value;
}

export type Rule = 'no-response' | 'refused' | 'meter-backwards' | 'tx-no-stop' | 'clock-skew' | 'heartbeat-gap' | 'boot-loop' | 'status-stuck' | 'stop-lost';

export interface Anomaly {
  rule: Rule;
  at: string;
  until?: string;
  seq: number;
  connector?: number;
  txId?: number;
  message: string;
  count: number;
  // Every occurrence in time order, capped at 1,000; count is the true total.
  seqs: number[];
}

export interface StatusSpan { connector: number; status: string; errorCode?: string; from: string; to: string; seq: number }
// connector is -1 when the transaction started before the range (a stop carries no connector).
export interface TxBand { id: number; connector: number; idTag?: string; from: string; to: string; startInWindow: boolean; open: boolean; startSeq?: number; stopSeq?: number }
export interface EnergyPoint { at: string; connector: number; txId?: number; kWh?: number; kW?: number; seq: number }
export interface SkewPoint { at: string; seconds: number; action: string; seq: number }
// open: nothing in the range ended the silence. toNow: it runs to now (past the right edge);
// otherwise to is the range's end.
export interface Gap { from: string; to: string; seconds: number; seq: number; open?: boolean; toNow?: boolean }

export interface Tracks {
  status: StatusSpan[];
  transactions: TxBand[];
  energy: EnergyPoint[];
  skew: SkewPoint[];
  connectivity: { boots: string[]; intervalSeconds: number; intervalSource: '' | 'boot' | 'median'; gaps: Gap[] };
}
