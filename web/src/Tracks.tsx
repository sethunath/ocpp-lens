import { useEffect, useRef, useState } from 'react';
import type { MouseEvent, ReactElement } from 'react';
import type { Tracks as T } from './types';
import { shortTime } from './format';

interface Props {
  tracks: T;
  from: string;
  to: string;
  partial: boolean;
  cursor?: string;
  onSeek: (at: string) => void;
}

const ROWS = ['Status', 'Transactions', 'Energy', 'Clock skew', 'Connected'] as const;
const RH = 26;
const AXIS = 18;
const SKEW_LIMIT = 300; // seconds; matches the clock-skew rule's default

const STATUS_COLOR: Record<string, string> = {
  Available: 'var(--green)',
  Preparing: 'var(--amber)',
  Finishing: 'var(--amber)',
  SuspendedEV: 'var(--amber)',
  SuspendedEVSE: 'var(--amber)',
  Charging: 'var(--accent)',
  Reserved: 'var(--accent)',
  Faulted: 'var(--red)',
  Unavailable: 'var(--ink-3)',
};

export function Tracks({ tracks, from, to, partial, cursor, onSeek }: Props) {
  const box = useRef<HTMLDivElement>(null);
  const [w, setW] = useState(0);
  useEffect(() => {
    const el = box.current;
    if (!el) return;
    // contentRect excludes padding, so the SVG fits inside the box.
    const ro = new ResizeObserver(([e]) => setW(Math.floor(e.contentRect.width)));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  const t0 = Date.parse(from);
  const t1 = Date.parse(to);
  const L = w < 520 ? 74 : 96;
  const R = 10;
  const H = ROWS.length * RH + AXIS;
  const x = (iso: string) => L + ((Date.parse(iso) - t0) / Math.max(1, t1 - t0)) * Math.max(1, w - L - R);
  const clampX = (iso: string) => Math.min(w - R, Math.max(L, x(iso)));
  const y = (i: number) => i * RH;

  function click(e: MouseEvent<SVGSVGElement>) {
    const px = e.clientX - e.currentTarget.getBoundingClientRect().left;
    if (px < L) return;
    onSeek(new Date(t0 + ((px - L) / (w - L - R)) * (t1 - t0)).toISOString());
  }

  const body: ReactElement[] = [];
  if (w > 0 && !partial) {
    // Status: one thin bar per connector, stacked.
    const conns = [...new Set(tracks.status.map((s) => s.connector))].sort((a, b) => a - b);
    const bh = Math.max(3, Math.min(8, (RH - 8) / Math.max(1, conns.length)));
    tracks.status.forEach((s, i) => {
      const k = conns.indexOf(s.connector);
      const x0 = clampX(s.from);
      body.push(
        <rect key={`s${i}`} x={x0} y={y(0) + 4 + k * (bh + 1)} width={Math.max(1, clampX(s.to) - x0)} height={bh} fill={STATUS_COLOR[s.status] ?? 'var(--ink-3)'}>
          <title>{`Connector ${s.connector}: ${s.status}${s.errorCode ? ` (${s.errorCode})` : ''} from ${shortTime(s.from)}`}</title>
        </rect>,
      );
    });
    tracks.transactions.forEach((b, i) => {
      const x0 = clampX(b.from);
      body.push(
        <g key={`t${i}`}>
          <rect x={x0} y={y(1) + 6} width={Math.max(2, clampX(b.to) - x0)} height={RH - 12} rx={3} fill="var(--ink-2)" opacity={b.open || !b.startInWindow ? 0.45 : 0.8}>
            <title>{`Transaction ${b.id}${b.connector > 0 ? ` on connector ${b.connector}` : ''}${b.open ? ', still open at the end of the range' : ''}${!b.startInWindow ? ', started before the range' : ''}`}</title>
          </rect>
          {clampX(b.to) - x0 > 44 && (
            <text x={x0 + 5} y={y(1) + RH / 2 + 4} className="tlabel">
              {b.id}
            </text>
          )}
        </g>,
      );
    });
    // Energy: kW as a light area, kWh per transaction as a line, each scaled to its own max.
    // Power is drawn by magnitude: some chargers report import as negative.
    const kws = tracks.energy.filter((p) => p.kW !== undefined);
    const maxKW = Math.max(0, ...kws.map((p) => Math.abs(p.kW!)));
    if (maxKW > 0) {
      const pts = kws.map((p) => `${x(p.at)},${y(3) - 3 - (Math.abs(p.kW!) / maxKW) * (RH - 6)}`).join(' ');
      body.push(<polyline key="kw" points={pts} fill="none" stroke="var(--accent)" strokeOpacity={0.35} strokeWidth={4} />);
    }
    const byTx = new Map<number, { at: string; kWh: number }[]>();
    tracks.energy.forEach((p) => p.kWh !== undefined && byTx.set(p.txId ?? 0, [...(byTx.get(p.txId ?? 0) ?? []), { at: p.at, kWh: p.kWh }]));
    byTx.forEach((list, tx) => {
      const lo = Math.min(...list.map((p) => p.kWh));
      const hi = Math.max(...list.map((p) => p.kWh));
      const pts = list.map((p) => `${x(p.at)},${y(3) - 3 - (hi > lo ? (p.kWh - lo) / (hi - lo) : 0.5) * (RH - 6)}`).join(' ');
      body.push(
        <polyline key={`e${tx}`} points={pts} fill="none" stroke="var(--accent)" strokeWidth={1.5}>
          <title>{`${tx ? `Transaction ${tx}: ` : ''}${lo.toFixed(2)} to ${hi.toFixed(2)} kWh${maxKW ? ` · up to ${maxKW.toFixed(1)} kW` : ''}`}</title>
        </polyline>,
      );
    });
    // Clock skew: log-scaled around zero, the ±5 min band shaded.
    const maxS = Math.max(SKEW_LIMIT * 4, ...tracks.skew.map((p) => Math.abs(p.seconds)));
    const sy = (s: number) => y(3) + RH / 2 - (Math.sign(s) * Math.log1p(Math.abs(s) / 60)) / Math.log1p(maxS / 60) * (RH / 2 - 3);
    body.push(<rect key="band" x={L} y={sy(SKEW_LIMIT)} width={Math.max(0, w - L - R)} height={sy(-SKEW_LIMIT) - sy(SKEW_LIMIT)} fill="var(--green)" opacity={0.15} />);
    tracks.skew.forEach((p, i) => {
      const bad = Math.abs(p.seconds) > SKEW_LIMIT;
      body.push(
        <circle key={`k${i}`} cx={x(p.at)} cy={sy(p.seconds)} r={bad ? 2.5 : 1.5} fill={bad ? 'var(--red)' : 'var(--ink-3)'}>
          {bad && <title>{`${p.action}: clock ${p.seconds > 0 ? '+' : ''}${Math.round(p.seconds / 60)} min`}</title>}
        </circle>,
      );
    });
    tracks.connectivity.gaps.forEach((g, i) => {
      const x0 = clampX(g.from);
      body.push(
        <rect key={`g${i}`} x={x0} y={y(4) + 4} width={Math.max(2, clampX(g.to) - x0)} height={RH - 8}
          fill="var(--red)" fillOpacity={0.25} stroke={g.open ? 'var(--red)' : 'none'} strokeDasharray="3 2">
          <title>
            {g.toNow
              ? `No message from the charger since ${shortTime(g.from)}: ${Math.round(g.seconds / 60)} min so far`
              : g.open
                ? `No message from the charger for at least ${Math.round(g.seconds / 60)} min, to the end of the range`
                : `No message from the charger for ${Math.round(g.seconds / 60)} min`}
          </title>
        </rect>,
      );
    });
    tracks.connectivity.boots.forEach((b, i) => body.push(<line key={`b${i}`} x1={x(b)} x2={x(b)} y1={y(4) + 4} y2={y(5) - 4} stroke="var(--ink)" strokeWidth={1.5} />));
  }

  const ticks = w > 0 ? (w < 520 ? [0, 0.5, 1] : [0, 0.25, 0.5, 0.75, 1]) : [];
  return (
    <div className="tracks" ref={box}>
      {partial ? (
        <p className="hint tracks-note">Tracks need every message type. Clear the type filter to see them.</p>
      ) : (
        w > 0 && (
          <svg width={w} height={H} onClick={click} role="img" aria-label="Tracks: status, transactions, energy, clock skew and connectivity over the range">
            {ROWS.map((r, i) => (
              <g key={r}>
                <text x={0} y={y(i) + RH / 2 + 4} className="rlabel">
                  {r}
                </text>
                <line x1={L} x2={w - R} y1={y(i + 1)} y2={y(i + 1)} stroke="var(--line-2)" />
              </g>
            ))}
            {body}
            {ticks.map((f) => {
              const at = new Date(t0 + f * (t1 - t0)).toISOString();
              return (
                <text key={f} x={L + f * (w - L - R)} y={H - 4} className="tick" textAnchor={f === 0 ? 'start' : f === 1 ? 'end' : 'middle'}>
                  {shortTime(at)}
                </text>
              );
            })}
            {cursor && <line x1={clampX(cursor)} x2={clampX(cursor)} y1={0} y2={ROWS.length * RH} stroke="var(--red)" strokeDasharray="3 3" />}
          </svg>
        )
      )}
    </div>
  );
}
