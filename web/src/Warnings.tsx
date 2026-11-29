import { useState } from 'react';

// A warning may end in a statement to hand to a DBA; that part gets a copy button.
const SQL = /(CREATE INDEX[^;]*;)/;

function Warning({ text }: { text: string }) {
  const [copied, setCopied] = useState(false);
  const [lead, sql] = text.split(SQL);
  return (
    <div className="warning" role="status">
      <span>{lead.trim()}</span>
      {sql && (
        <span className="sql">
          <code>{sql}</code>
          <button
            className="box"
            onClick={() =>
              navigator.clipboard.writeText(sql).then(() => {
                setCopied(true);
                setTimeout(() => setCopied(false), 1500);
              })
            }
          >
            {copied ? 'Copied' : 'Copy'}
          </button>
        </span>
      )}
    </div>
  );
}

export function Warnings({ items }: { items: string[] }) {
  if (items.length === 0) return null;
  return (
    <div className="warnings">
      {items.map((w) => (
        <Warning key={w} text={w} />
      ))}
    </div>
  );
}
