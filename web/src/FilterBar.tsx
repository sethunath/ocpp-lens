import { useEffect, useState } from 'react';
import type { Station } from './types';
import { fromLocalInput, toLocalInput } from './format';

interface Props {
  stations: Station[];
  station?: string;
  from?: string;
  to?: string;
  messageCount?: number;
  /** Time of the charger's newest message, once a timeline for it has loaded. */
  newest?: string;
  connectors: number[];
  connector?: number;
  problems?: boolean;
  onChange: (next: { station?: string; from?: string; to?: string }) => void;
  onConnector: (c?: number) => void;
  onProblems: (on: boolean) => void;
}

const PRESETS: [string, number][] = [
  ['1h', 1],
  ['6h', 6],
  ['24h', 24],
];

export function FilterBar(p: Props) {
  const { stations, station, from, to, messageCount, newest, onChange } = p;
  const [search, setSearch] = useState(station ?? '');
  useEffect(() => setSearch(station ?? ''), [station]);

  // Presets end just after the charger's last message, so "1h" means its last hour of traffic.
  const end = newest ? new Date(newest).getTime() + 1 : undefined;
  function preset(hours: number) {
    if (end === undefined) return;
    onChange({ station, from: new Date(end - hours * 3600_000).toISOString(), to: new Date(end).toISOString() });
  }
  const active = (hours: number) =>
    end !== undefined && !!from && !!to && new Date(to).getTime() === end && end - new Date(from).getTime() === hours * 3600_000;

  function pick(v: string) {
    setSearch(v);
    // A charger is chosen only on an exact ID match, so typing a prefix never loads a timeline.
    if (stations.some((s) => s.id === v) && v !== station) onChange({ station: v });
  }

  return (
    <div className="filterbar">
      <label className="box search">
        <span className="ico" aria-hidden="true">⌕</span>
        <input list="stations" placeholder="Search chargers" value={search} onChange={(e) => pick(e.target.value)} aria-label="Charger" />
      </label>
      <datalist id="stations">
        {stations.map((s) => (
          <option key={s.id} value={s.id}>
            {s.count !== undefined ? `${s.count} messages` : ''}
          </option>
        ))}
      </datalist>
      <div className="seg" role="group" aria-label="Time range">
        {PRESETS.map(([label, h]) => (
          <button key={label} className={active(h) ? 'on' : undefined} disabled={end === undefined} onClick={() => preset(h)} title="Relative to the charger's last message">
            {label}
          </button>
        ))}
      </div>
      <div className={`box range${station ? '' : ' off'}`}>
        <input
          type="datetime-local"
          step="1"
          value={from ? toLocalInput(from) : ''}
          disabled={!station}
          aria-label="From"
          onChange={(e) => e.target.value && onChange({ station, from: fromLocalInput(e.target.value), to })}
        />
        <span className="dash">–</span>
        <input
          type="datetime-local"
          step="1"
          value={to ? toLocalInput(to) : ''}
          disabled={!station}
          aria-label="To"
          onChange={(e) => e.target.value && onChange({ station, from, to: fromLocalInput(e.target.value) })}
        />
      </div>
      <select
        className="box"
        value={p.connector ?? ''}
        disabled={!station}
        onChange={(e) => p.onConnector(e.target.value === '' ? undefined : Number(e.target.value))}
        aria-label="Connector"
      >
        <option value="">All connectors</option>
        {p.connectors.map((c) => (
          <option key={c} value={c}>
            Connector {c}
          </option>
        ))}
      </select>
      <label className={`switch${station ? '' : ' off'}`}>
        <input type="checkbox" role="switch" checked={!!p.problems} disabled={!station} onChange={(e) => p.onProblems(e.target.checked)} />
        Only problems
      </label>
      <span className="spacer" />
      {messageCount !== undefined && <span className="meta">{messageCount.toLocaleString()} messages</span>}
    </div>
  );
}

interface TagProps {
  counts: Record<string, number>;
  tooBig?: string[];
  selected?: string[];
  onChange: (actions?: string[]) => void;
}

// Click shows only that type; ctrl/cmd-click adds or removes it from the shown set.
export function TypeChips({ counts, tooBig = [], selected, onChange }: TagProps) {
  // Unmatched replies have no action, so a type filter cannot select them.
  const names = Object.keys(counts).filter((a) => a !== '');
  for (const a of selected ?? []) if (!(a in counts)) names.push(a);
  names.sort((a, b) => (counts[b] ?? 0) - (counts[a] ?? 0) || a.localeCompare(b));
  const on = new Set(selected ?? []);
  const total = Object.values(counts).reduce((n, c) => n + c, 0);

  function click(a: string, multi: boolean) {
    if (!multi) return onChange(on.size === 1 && on.has(a) ? undefined : [a]);
    const next = new Set(on);
    if (next.has(a)) next.delete(a);
    else next.add(a);
    onChange(next.size ? [...next] : undefined);
  }

  return (
    <div className="tags" role="toolbar" aria-label="Message types">
      <button className={`tag${on.size === 0 ? ' on' : ''}`} aria-pressed={on.size === 0} onClick={() => onChange(undefined)}>
        All<em>{total}</em>
      </button>
      {names.map((a) => {
        const big = tooBig.includes(a) && !on.has(a);
        return (
          <button
            key={a}
            className={`tag${on.has(a) ? ' on' : ''}`}
            aria-pressed={on.has(a)}
            disabled={big}
            title={big ? 'Too many to show in this range' : 'Click: only this type · Ctrl/⌘-click: add or remove'}
            onClick={(e) => click(a, e.ctrlKey || e.metaKey)}
          >
            {a}
            <em>{counts[a] ?? 0}</em>
          </button>
        );
      })}
    </div>
  );
}
