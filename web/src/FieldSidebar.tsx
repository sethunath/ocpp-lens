import { useMemo, useState } from 'react';
import type { Row } from './types';

interface Props {
  rows: Row[];
  isPinned: (action: string, field: string) => boolean;
  onToggle: (action: string, field: string) => void;
}

interface Stat {
  name: string;
  count: number;
  top: [string, number][];
}

function collect(rows: Row[]): Map<string, Stat[]> {
  const acc = new Map<string, Map<string, Map<string, number>>>();
  const visit = (r: Row) => {
    if (r.type === 'group') return r.children?.forEach(visit);
    if (!r.action) return;
    let byField = acc.get(r.action);
    if (!byField) acc.set(r.action, (byField = new Map()));
    for (const f of r.fields ?? []) {
      let vals = byField.get(f.name);
      if (!vals) byField.set(f.name, (vals = new Map()));
      vals.set(f.value, (vals.get(f.value) ?? 0) + 1);
    }
  };
  rows.forEach(visit);
  const out = new Map<string, Stat[]>();
  for (const action of [...acc.keys()].sort()) {
    const stats: Stat[] = [];
    for (const [name, vals] of acc.get(action)!) {
      const sorted = [...vals].sort((a, b) => b[1] - a[1]);
      stats.push({ name, count: sorted.reduce((n, [, c]) => n + c, 0), top: sorted.slice(0, 5) });
    }
    stats.sort((a, b) => a.name.localeCompare(b.name));
    out.set(action, stats);
  }
  return out;
}

export function FieldSidebar({ rows, isPinned, onToggle }: Props) {
  // Open by default only where it leaves the timeline enough room.
  const [open, setOpen] = useState(() => window.innerWidth >= 1280);
  const [openAction, setOpenAction] = useState<string>();
  const stats = useMemo(() => collect(rows), [rows]);

  if (!open)
    return (
      <nav className="sidebar closed">
        <button onClick={() => setOpen(true)} title="Show fields">
          ▸ Fields
        </button>
      </nav>
    );
  return (
    <nav className="sidebar">
      <div className="sidebar-head">
        <strong>Fields</strong>
        <button onClick={() => setOpen(false)} title="Hide fields">
          ◂
        </button>
      </div>
      {stats.size === 0 && <p className="muted">No fields in this range.</p>}
      {[...stats].map(([action, list]) => (
        <section key={action}>
          <button className="action" onClick={() => setOpenAction(openAction === action ? undefined : action)}>
            {openAction === action ? '▾' : '▸'} {action} <span className="muted">{list.length}</span>
          </button>
          {openAction === action &&
            list.map((s) => (
              <div key={s.name} className="field">
                <div className="field-name">
                  <button
                    className={`pin${isPinned(action, s.name) ? ' on' : ''}`}
                    onClick={() => onToggle(action, s.name)}
                    title={isPinned(action, s.name) ? 'Unpin from rows' : 'Pin to rows'}
                    aria-pressed={isPinned(action, s.name)}
                  >
                    ●
                  </button>
                  <span title={s.name}>{s.name}</span> <span className="muted">{s.count}</span>
                </div>
                <ul>
                  {s.top.map(([v, c]) => (
                    <li key={v}>
                      <span className="v" title={v}>
                        {v}
                      </span>{' '}
                      <span className="muted">{c}</span>
                    </li>
                  ))}
                </ul>
              </div>
            ))}
        </section>
      ))}
    </nav>
  );
}
