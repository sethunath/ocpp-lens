import { Fragment } from 'react';
import type { Row, Status } from './types';
import { field, rowSeq } from './types';
import { shortName } from './pins';
import { dayKey, dayLabel, duration, shortTime, timeOfDay, zoneLabel } from './format';

interface Props {
  rows: Row[];
  selected?: number;
  expanded: Set<string>;
  onSelect: (r: Row) => void;
  onToggle: (key: string) => void;
  filtered?: boolean;
  oldest?: string;
  shown: (action: string) => string[];
}

export const groupKey = (r: Row) => `${r.at}|${r.action}`;

export function tone(s: Status): '' | 'red' | 'amber' {
  if (s === 'rejected' || s === 'unanswered' || s === 'orphan') return 'red';
  if (s === 'fault' || s === 'error' || s === 'late') return 'amber';
  return '';
}

export const replyStatus = (r: Row) => field(r, 'res.idTagInfo.status') ?? field(r, 'res.status');

function result(r: Row): string {
  switch (r.status) {
    case 'ok': {
      const s = replyStatus(r);
      const lat = r.latencyMs !== undefined ? duration(r.latencyMs) : '';
      return s && s !== 'Accepted' ? `${s} · ${lat}` : lat;
    }
    case 'late':
      return `late ${duration(r.latencyMs ?? 0)}`;
    case 'error':
      return r.response?.errorCode ?? 'error';
    case 'unanswered':
      return 'no reply';
    case 'pending':
      return 'pending';
    case 'orphan':
      return 'no request';
    case 'rejected':
      return replyStatus(r) ?? 'rejected';
    case 'fault':
      return field(r, 'status') === 'Faulted' ? 'Faulted' : 'fault';
  }
}

// Short labels for the fields that appear on almost every row.
const LABELS: Record<string, string> = { connectorId: 'conn', transactionId: 'tx' };
const UNITS: Record<string, string> = { Percent: '%', Celsius: '°C' };

function KeyFields({ r, names }: { r: Row; names: string[] }) {
  const items = names.flatMap((n) => {
    const v = field(r, n);
    // NoError is the default, so it would repeat on every StatusNotification.
    if (v === undefined || v === '' || (n === 'errorCode' && v === 'NoError')) return [];
    const m = shortName(n).match(/^(.*) \((.*)\)$/);
    return [{ n, v, label: m ? m[1] : LABELS[n] ?? shortName(n), unit: m ? UNITS[m[2]] ?? m[2] : undefined }];
  });
  return (
    <span className="kv mono">
      {items.map(({ n, v, label, unit }, i) => (
        <Fragment key={n}>
          {i > 0 && <span className="sep" aria-hidden="true" />}
          <span title={`${n}: ${v}`} className={n === 'status' ? `st-${v}` : undefined}>
            {n !== 'status' && <span className="k">{label}</span>}
            {v.length > 40 ? `${v.slice(0, 39)}…` : v}
            {unit && <span className="u">{unit}</span>}
          </span>
        </Fragment>
      ))}
    </span>
  );
}

function Exchange({ r, selected, onSelect, nested, shown }: { r: Row; selected?: number; onSelect: (r: Row) => void; nested?: boolean; shown: (action: string) => string[] }) {
  const seq = rowSeq(r);
  const t = tone(r.status);
  const toCsms = r.direction === 'charger_to_csms';
  const cls = ['row', t && `p-${t}`, r.action === 'Heartbeat' && r.status === 'ok' && 'quiet', nested && 'nested', `status-${r.status}`, seq === selected && 'sel'];
  return (
    <div
      id={seq !== undefined ? `row-${seq}` : undefined}
      data-at={r.at}
      className={cls.filter(Boolean).join(' ')}
      onClick={() => onSelect(r)}
      onKeyDown={(e) => e.key === 'Enter' && onSelect(r)}
      tabIndex={0}
    >
      <div className="gut" title={toCsms ? 'Charger → CSMS' : 'CSMS → Charger'}>
        <span className={`ar ${toCsms ? 'r' : 'l'}`} />
      </div>
      <div className="t mono">{timeOfDay(r.at)}</div>
      <div className="act">{r.action || `#${r.response?.messageId}`}</div>
      <KeyFields r={r} names={shown(r.action)} />
      <div className={`res mono ${t}`}>
        {t && <span className="dot" />}
        {result(r)}
      </div>
    </div>
  );
}

export function Timeline({ rows, selected, expanded, onSelect, onToggle, filtered, oldest, shown }: Props) {
  if (rows.length === 0) {
    if (filtered) return <p className="empty">No messages match the filters.</p>;
    return <p className="empty">No messages in this range.{oldest && ` Oldest message for this charger: ${new Date(oldest).toLocaleString()}.`}</p>;
  }
  let lastDay = '';
  return (
    <div className="timeline">
      <div className="lanehead">
        <span className="lh">
          <b title="Charger">CP</b>
          <b title="CSMS">CS</b>
        </span>
        <span>{zoneLabel()}</span>
      </div>
      {rows.map((r, i) => {
        const day = dayKey(r.at);
        const divider = day !== lastDay ? <div className="day">{dayLabel(r.at)}</div> : null;
        lastDay = day;
        if (r.type === 'group') {
          const key = groupKey(r);
          const open = expanded.has(key);
          const lastChild = r.children?.[r.children.length - 1];
          return (
            <Fragment key={i}>
              {divider}
              <div className="row group quiet" data-at={r.at} onClick={() => onToggle(key)} onKeyDown={(e) => e.key === 'Enter' && onToggle(key)} tabIndex={0} aria-expanded={open}>
                <div className="gut caret">{open ? '▾' : '▸'}</div>
                <div className="t mono">{timeOfDay(r.at)}</div>
                <div className="act">
                  {r.action} <span className="n">×{r.count}</span>
                </div>
                <span className="kv mono">
                  {shortTime(r.at)}–{lastChild ? shortTime(lastChild.at) : ''}
                </span>
                <div className="res" />
              </div>
              {open && r.children?.map((c, j) => <Exchange key={j} r={c} selected={selected} onSelect={onSelect} nested shown={shown} />)}
            </Fragment>
          );
        }
        return (
          <Fragment key={i}>
            {divider}
            <Exchange r={r} selected={selected} onSelect={onSelect} shown={shown} />
          </Fragment>
        );
      })}
    </div>
  );
}
