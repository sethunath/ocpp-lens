import { useState } from 'react';
import type { Field, Message, Row } from './types';
import { field } from './types';
import { duration, timeOfDay } from './format';
import { replyStatus, tone } from './Timeline';

function callout(r: Row): string | undefined {
  switch (r.status) {
    case 'rejected':
      return `The reply refused this request: ${replyStatus(r) ?? 'rejected'}.`;
    case 'fault': {
      const parts = [field(r, 'status'), field(r, 'errorCode'), field(r, 'vendorErrorCode'), field(r, 'info')];
      return `The charger reported a fault: ${parts.filter((p) => p && p !== 'NoError').join(' · ')}.`;
    }
    case 'unanswered':
      return 'No reply came back.';
    case 'orphan':
      return 'This reply matches no request in the range.';
    case 'late':
      return `The reply took ${duration(r.latencyMs ?? 0)}.`;
    case 'error':
      return `CALLERROR ${r.response?.errorCode ?? ''}${r.response?.errorDescription ? `: ${r.response.errorDescription}` : ''}`;
  }
}

interface PinProps {
  isPinned: (action: string, field: string) => boolean;
  onToggle: (action: string, field: string) => void;
  hasOverride: (action: string) => boolean;
  onReset: (action: string) => void;
}

function FieldList({ title, list, action, isPinned, onToggle }: { title: string; list: Field[]; action: string } & Pick<PinProps, 'isPinned' | 'onToggle'>) {
  if (list.length === 0) return null;
  return (
    <>
      <h3>{title}</h3>
      {list.map((f) => {
        const on = !!action && isPinned(action, f.name);
        return (
          <div key={f.name} className="pf">
            {action ? (
              <button className={`pin${on ? ' on' : ''}`} onClick={() => onToggle(action, f.name)} title={on ? 'Unpin from rows' : `Pin to ${action} rows`} aria-pressed={on}>
                ●
              </button>
            ) : (
              <span />
            )}
            <span className="n">{f.name.replace(/^res\./, '')}</span>
            <span className="v mono">{f.value}</span>
          </div>
        );
      })}
    </>
  );
}

function Raw({ title, m }: { title: string; m?: Message }) {
  if (!m) return null;
  return (
    <>
      <h3>
        {title} <span className="muted">{timeOfDay(m.receivedAt)} · id {m.messageId}</span>
      </h3>
      {m.errorCode && (
        <p className="err">
          {m.errorCode}: {m.errorDescription}
        </p>
      )}
      <pre>{JSON.stringify(m.payload ?? null, null, 2)}</pre>
    </>
  );
}

export function PayloadPanel({ row, ...pins }: { row?: Row } & PinProps) {
  const [tab, setTab] = useState<'fields' | 'raw'>('fields');
  if (!row) return <aside className="panel empty-panel">Click a message to see its fields and payload.</aside>;
  const a = row.action;
  const fields = row.fields ?? [];
  const req = fields.filter((f) => !f.name.startsWith('res.'));
  const res = fields.filter((f) => f.name.startsWith('res.'));
  const note = callout(row);
  const showFields = tab === 'fields' && fields.length > 0;
  return (
    <aside className="panel">
      <h2>{a || 'Unmatched reply'}</h2>
      <div className="sub mono">
        {timeOfDay(row.at)} · {row.direction === 'charger_to_csms' ? 'Charger → CSMS' : 'CSMS → Charger'}
        {row.latencyMs !== undefined && ` · ${duration(row.latencyMs)}`} · {row.status}
      </div>
      {note && <div className={`callout ${tone(row.status) || 'neutral'}`}>{note}</div>}
      <div className="ptabs" role="tablist">
        <button role="tab" aria-selected={showFields} className={showFields ? 'on' : undefined} disabled={fields.length === 0} onClick={() => setTab('fields')}>
          Fields
        </button>
        <button role="tab" aria-selected={!showFields} className={!showFields ? 'on' : undefined} onClick={() => setTab('raw')}>
          Raw
        </button>
        {a && pins.hasOverride(a) && (
          <button className="link" onClick={() => pins.onReset(a)}>
            Reset pins for {a}
          </button>
        )}
      </div>
      {showFields ? (
        <>
          <FieldList title="Request" list={req} action={a} {...pins} />
          <FieldList title="Response" list={res} action={a} {...pins} />
          {a && <p className="hint">● pins a field to every {a} row.</p>}
        </>
      ) : (
        <>
          <Raw title="Request" m={row.request} />
          <Raw title="Response" m={row.response} />
        </>
      )}
      {!!row.duplicateReplies && <p className="hint">The reply was logged {row.duplicateReplies + 1} times with an identical payload.</p>}
    </aside>
  );
}
