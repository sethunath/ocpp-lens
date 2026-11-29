import { useEffect, useMemo, useRef, useState } from 'react';
import { ApiError, fetchFieldDefaults, fetchStations, fetchStatus, fetchTimeline } from './api';
import { Warnings } from './Warnings';
import { Anomalies } from './Anomalies';
import { Tracks } from './Tracks';
import { FieldSidebar } from './FieldSidebar';
import { decodePins, encodePins, fieldsFor, loadPins, resetAction, savePins, togglePin, type Pins } from './pins';
import { FilterBar, TypeChips } from './FilterBar';
import { PayloadPanel } from './PayloadPanel';
import { Timeline, groupKey } from './Timeline';
import type { Row, Station, Timeline as TL } from './types';
import { rowSeq } from './types';
import { readState, stateQuery, writeState, type ViewState } from './url';

// Pins from a shared link are used for this session only; they are saved locally once the
// viewer changes a pin themselves.
function initialPins(): { pins: Pins; fromUrl: boolean } {
  const p = new URLSearchParams(window.location.search).get('pins');
  const decoded = p ? decodePins(p) : undefined;
  return decoded ? { pins: decoded, fromUrl: true } : { pins: loadPins(), fromUrl: false };
}

function findRow(rows: Row[], seq: number): { row: Row; group?: Row } | undefined {
  for (const r of rows) {
    if (r.type === 'group') {
      const c = r.children?.find((c) => rowSeq(c) === seq);
      if (c) return { row: c, group: r };
    } else if (rowSeq(r) === seq) {
      return { row: r };
    }
  }
  return undefined;
}

export function App() {
  const [view, setView] = useState<ViewState>(readState);
  const [stations, setStations] = useState<Station[]>([]);
  const [timeline, setTimeline] = useState<TL>();
  const [error, setError] = useState<string>();
  const [expanded, setExpanded] = useState<Set<string>>(new Set());
  const [defaults, setDefaults] = useState<Pins>({});
  const [warnings, setWarnings] = useState<string[]>([]);
  const [pinState, setPinState] = useState(initialPins);
  const [copied, setCopied] = useState(false);
  // Type counts survive an error: the too-many-messages error asks the user to filter by type.
  const [counts, setCounts] = useState<Record<string, number>>();
  // Types too numerous to show even alone; their chips are disabled after a too-many error.
  const [tooBig, setTooBig] = useState<string[]>([]);
  // Connectors seen for this charger across loads: a connector filter hides the others' rows,
  // so deriving the list from the current rows alone would leave nothing to switch to.
  // The charger's newest message time, kept across a failed load so the presets still work.
  const [newest, setNewest] = useState<{ station: string; at: string }>();
  const [masked, setMasked] = useState(false);
  const [connectors, setConnectors] = useState<{ station?: string; list: number[] }>({ list: [] });

  useEffect(() => {
    fetchStations().then(setStations, (e: Error) => setError(e.message));
    fetchFieldDefaults().then(setDefaults, (e: Error) => setError(e.message));
    // Warnings are advice; the timeline works without them.
    fetchStatus().then(
      (s) => {
        setWarnings(s.warnings);
        setMasked(s.masked);
      },
      () => {},
    );
  }, []);

  useEffect(() => {
    if (!view.station) {
      setTimeline(undefined);
      return;
    }
    let cancelled = false;
    setError(undefined);
    const station = view.station;
    fetchTimeline(station, view.from, view.to, { actions: view.actions, connector: view.connector, problems: view.problems }).then(
      (t) => {
        if (cancelled) return;
        setTimeline(t);
        setCounts(t.actionCounts);
        setTooBig([]);
        setNewest({ station, at: t.newest });
        setConnectors((prev) => {
          const s = new Set(prev.station === station ? prev.list : []);
          if (view.connector !== undefined) s.add(view.connector);
          const walk = (rows: Row[]) => rows.forEach((r) => (r.connector !== undefined && s.add(r.connector), walk(r.children ?? [])));
          walk(t.rows);
          s.delete(0); // connector 0 is the whole charger; its rows show under every connector
          return { station, list: [...s].sort((a, b) => a - b) };
        });
        const hit = view.row !== undefined ? findRow(t.rows, view.row) : undefined;
        setExpanded(hit?.group ? new Set([groupKey(hit.group)]) : new Set());
        if (hit) requestAnimationFrame(() => document.getElementById(`row-${view.row}`)?.scrollIntoView({ block: 'center' }));
      },
      (e: Error) => {
        if (cancelled) return;
        setTimeline(undefined);
        setError(e.message);
        const c = e instanceof ApiError ? e.body.actionCounts : undefined;
        setCounts(c && typeof c === 'object' ? (c as Record<string, number>) : undefined);
        const big = e instanceof ApiError ? e.body.tooBig : undefined;
        setTooBig(Array.isArray(big) ? big.filter((x): x is string => typeof x === 'string') : []);
      },
    );
    return () => {
      cancelled = true;
    };
    // view.row is read only to restore a deep link on load; selecting a row must not refetch.
  }, [view.station, view.from, view.to, view.actions?.join(','), view.connector, view.problems]);

  // Keep the URL a complete, shareable description of what is on screen.
  useEffect(() => {
    const state = { ...view, from: timeline?.from ?? view.from, to: timeline?.to ?? view.to };
    writeState(state, pinState.fromUrl ? { pins: encodePins(pinState.pins) } : undefined);
  }, [view, timeline, pinState]);

  const pins = pinState.pins;
  const shown = (action: string) => fieldsFor(action, defaults, pins);
  const isPinned = (action: string, f: string) => shown(action).includes(f);
  function updatePins(next: Pins) {
    savePins(next);
    setPinState({ pins: next, fromUrl: false });
  }
  function copyLink() {
    const q = stateQuery({ ...view, from: timeline?.from ?? view.from, to: timeline?.to ?? view.to });
    q.set('pins', encodePins(pins));
    navigator.clipboard.writeText(`${location.origin}${location.pathname}?${q}`).then(
      () => {
        setCopied(true);
        setTimeout(() => setCopied(false), 1500);
      },
      () => setError('Could not copy the link; copy it from the address bar.'),
    );
  }

  const selected = useMemo(
    () => (timeline && view.row !== undefined ? findRow(timeline.rows, view.row)?.row : undefined),
    [timeline, view.row],
  );

  // Scrolling waits for the render that expands a group, so the target row exists.
  const [scrollTarget, setScrollTarget] = useState<number>();
  useEffect(() => {
    if (scrollTarget === undefined) return;
    document.getElementById(`row-${scrollTarget}`)?.scrollIntoView({ block: 'center' });
    setScrollTarget(undefined);
  }, [scrollTarget, expanded]);

  function goTo(seq: number) {
    const hit = timeline ? findRow(timeline.rows, seq) : undefined;
    // Problems are found on the whole range; a connector or problems filter can hide the row.
    // Dropping those filters refetches, and the load restores the row from view.row.
    if (!hit) return setView((v) => ({ ...v, connector: undefined, problems: undefined, row: seq }));
    if (hit.group) setExpanded((prev) => new Set(prev).add(groupKey(hit.group!)));
    setView((v) => ({ ...v, row: seq }));
    setScrollTarget(seq);
  }

  // The tracks' cursor follows the row at the top of the list.
  const scroller = useRef<HTMLDivElement>(null);
  const center = useRef<HTMLDivElement>(null);
  const [cursor, setCursor] = useState<string>();
  function onScroll() {
    const el = scroller.current;
    if (!el) return;
    // On narrow screens the whole centre column scrolls, so the list's own top can be off screen.
    const top = Math.max(el.getBoundingClientRect().top, center.current?.getBoundingClientRect().top ?? 0);
    for (const row of el.querySelectorAll<HTMLElement>('[data-at]')) {
      if (row.getBoundingClientRect().bottom > top) return setCursor(row.dataset.at);
    }
    setCursor(undefined);
  }
  useEffect(onScroll, [timeline]);

  function seek(at: string) {
    if (!timeline?.rows.length) return;
    const t = Date.parse(at);
    let best = timeline.rows[0];
    for (const r of timeline.rows) if (Math.abs(Date.parse(r.at) - t) < Math.abs(Date.parse(best.at) - t)) best = r;
    document.querySelector(`.scroll [data-at="${CSS.escape(best.at)}"]`)?.scrollIntoView({ block: 'start' });
  }

  function toggle(key: string) {
    setExpanded((prev) => {
      const next = new Set(prev);
      if (next.has(key)) next.delete(key);
      else next.add(key);
      return next;
    });
  }

  return (
    <div className="app">
      <header>
        <h1>ocpp-lens</h1>
        {masked && (
          <span className="masked" title="MASK_IDTAGS is on: idTags show as a stable hash, DataTransfer data is hidden">
            idTags masked
          </span>
        )}
        <FilterBar
          stations={stations}
          station={view.station}
          from={timeline?.from ?? view.from}
          to={timeline?.to ?? view.to}
          messageCount={timeline?.messageCount}
          newest={newest?.station === view.station ? newest?.at : undefined}
          connectors={connectors.station === view.station ? connectors.list : []}
          connector={view.connector}
          problems={view.problems}
          onChange={(next) =>
            setView((v) => ({
              ...next,
              actions: v.actions,
              problems: v.problems,
              // Connector numbers belong to one charger.
              connector: next.station === v.station ? v.connector : undefined,
            }))
          }
          onConnector={(connector) => setView((v) => ({ ...v, connector, row: undefined }))}
          onProblems={(on) => setView((v) => ({ ...v, problems: on || undefined, row: undefined }))}
        />
        <button className="box copy" onClick={copyLink} disabled={!view.station} title="Copy a link to this view, including your pinned fields">
          {copied ? 'Copied' : 'Copy link'}
        </button>
        <form method="post" action="/logout" className="logout">
          <button className="box" type="submit">Log out</button>
        </form>
      </header>
      <Warnings items={warnings} />
      {view.station && counts && (
        <TypeChips
          counts={counts}
          tooBig={tooBig}
          selected={view.actions}
          onChange={(actions) => setView((v) => ({ ...v, actions, row: undefined }))}
        />
      )}
      <main>
        <aside className="leftcol">
          {timeline && <Anomalies items={timeline.anomalies} partial={timeline.tracksPartial} selected={view.row} onPick={goTo} />}
          <FieldSidebar
            rows={timeline?.rows ?? []}
            isPinned={isPinned}
            onToggle={(a, f) => updatePins(togglePin(a, f, defaults, pins))}
          />
        </aside>
        <div className="center" ref={center} onScroll={onScroll}>
        {timeline && !error && (
          <>
            {timeline.anomalies.length > 0 && (
              <details className="anoms-mobile">
                <summary>
                  {timeline.anomalies.length} problem{timeline.anomalies.length === 1 ? '' : 's'} found
                </summary>
                <Anomalies items={timeline.anomalies} partial={false} selected={view.row} onPick={goTo} />
              </details>
            )}
            <Tracks tracks={timeline.tracks} from={timeline.from} to={timeline.to} partial={timeline.tracksPartial} cursor={cursor} onSeek={seek} />
          </>
        )}
        <div className="scroll" ref={scroller} onScroll={onScroll}>
          {error ? (
            <p className="error">{error}</p>
          ) : timeline ? (
            <Timeline
              rows={timeline.rows}
              selected={view.row}
              expanded={expanded}
              onToggle={toggle}
              shown={shown}
              oldest={timeline.oldest}
              filtered={!!(view.actions?.length || view.connector !== undefined || view.problems)}
              onSelect={(r) => setView((v) => ({ ...v, row: rowSeq(r) }))}
            />
          ) : (
            <p className="empty">Choose a charger to see its messages.</p>
          )}
        </div>
        </div>
        <PayloadPanel
          row={selected}
          isPinned={isPinned}
          onToggle={(a, f) => updatePins(togglePin(a, f, defaults, pins))}
          hasOverride={(a) => a in pins}
          onReset={(a) => updatePins(resetAction(a, pins))}
        />
      </main>
    </div>
  );
}
