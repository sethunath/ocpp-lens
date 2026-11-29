import { Fragment } from 'react';
import type { Anomaly, Rule } from './types';
import { dayLabel, dayKey, shortTime } from './format';

export const RULE_LABELS: Record<Rule, string> = {
  'no-response': 'No reply',
  refused: 'Refused',
  'meter-backwards': 'Meter backwards',
  'tx-no-stop': 'Transaction not stopped',
  'clock-skew': 'Clock skew',
  'heartbeat-gap': 'Charger silent',
  'boot-loop': 'Boot loop',
  'status-stuck': 'Status stuck',
  'stop-lost': 'Stop lost',
};

interface Props {
  items: Anomaly[];
  partial: boolean;
  selected?: number;
  // Jump to one occurrence's row.
  onPick: (seq: number) => void;
}

export function Anomalies({ items, partial, selected, onPick }: Props) {
  if (partial) return <section className="anoms"><h2>Problems</h2><p className="hint">Clear the type filter to check for problems.</p></section>;
  let lastDay = '';
  const multiDay = items.length > 0 && dayKey(items[0].at) !== dayKey(items[items.length - 1].at);
  return (
    <section className="anoms" aria-label="Problems found">
      <h2>
        Problems <span className="muted">{items.length}</span>
      </h2>
      {items.length === 0 ? (
        <p className="hint">No problems found in this range.</p>
      ) : (
        <ol>
          {items.map((a, i) => {
            const day = dayKey(a.at);
            const head = multiDay && day !== lastDay ? <li className="aday">{dayLabel(a.at)}</li> : null;
            lastDay = day;
            const at = selected === undefined ? -1 : a.seqs.indexOf(selected);
            return (
              <Fragment key={i}>
                {head}
                <li className={`arow${at >= 0 ? ' sel' : ''}`}>
                <button className={`aitem r-${a.rule}`} onClick={() => onPick(a.seqs[0] ?? a.seq)}>
                  <span className="ahead">
                    <b>{RULE_LABELS[a.rule] ?? a.rule}</b>
                    <span className="mono">{shortTime(a.at)}</span>
                  </span>
                  <span className="amsg">
                    {a.message}
                    {a.count > 1 && <span className="muted"> · ×{a.count}{a.until && ` until ${shortTime(a.until)}`}</span>}
                  </span>
                </button>
                {a.seqs.length > 1 && (
                  <span className="astep" aria-label={`Step through the ${a.count} occurrences`}>
                    <button className="box" aria-label="Previous occurrence" disabled={at <= 0} onClick={() => onPick(a.seqs[at - 1])}>
                      ‹
                    </button>
                    <span className="mono">{at >= 0 ? at + 1 : '–'} of {a.count}</span>
                    <button className="box" aria-label="Next occurrence" disabled={at >= a.seqs.length - 1} onClick={() => onPick(a.seqs[at + 1])}>
                      ›
                    </button>
                  </span>
                )}
                </li>
              </Fragment>
            );
          })}
        </ol>
      )}
    </section>
  );
}
