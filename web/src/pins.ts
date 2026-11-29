// Pins: per message type, the fields shown on its timeline rows. An action missing from the
// object uses the defaults (built-in or the deployment's --fields file).
export type Pins = Record<string, string[]>;

const KEY = 'ocpp-lens.pins.v1';

function isPins(v: unknown): v is Pins {
  return (
    typeof v === 'object' &&
    v !== null &&
    !Array.isArray(v) &&
    Object.values(v).every((l) => Array.isArray(l) && l.every((x) => typeof x === 'string'))
  );
}

export function loadPins(): Pins {
  try {
    const v: unknown = JSON.parse(localStorage.getItem(KEY) ?? '{}');
    return isPins(v) ? v : {};
  } catch {
    return {};
  }
}

export function savePins(p: Pins): void {
  try {
    localStorage.setItem(KEY, JSON.stringify(p));
  } catch {
    // Storage blocked (private window, quota): pins still work for this session.
  }
}

export function fieldsFor(action: string, defaults: Pins, pins: Pins): string[] {
  return pins[action] ?? defaults[action] ?? [];
}

// The first change to an action copies its defaults, so unpinning a default works too.
export function togglePin(action: string, field: string, defaults: Pins, pins: Pins): Pins {
  const cur = fieldsFor(action, defaults, pins);
  const next = cur.includes(field) ? cur.filter((f) => f !== field) : [...cur, field];
  return { ...pins, [action]: next };
}

export function resetAction(action: string, pins: Pins): Pins {
  const { [action]: _, ...rest } = pins;
  return rest;
}

export function encodePins(p: Pins): string {
  const bytes = new TextEncoder().encode(JSON.stringify(p));
  let bin = '';
  bytes.forEach((b) => (bin += String.fromCharCode(b)));
  return btoa(bin).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
}

export function decodePins(s: string): Pins | undefined {
  try {
    const bin = atob(s.replace(/-/g, '+').replace(/_/g, '/'));
    const v: unknown = JSON.parse(new TextDecoder().decode(Uint8Array.from(bin, (c) => c.charCodeAt(0))));
    return isPins(v) ? v : undefined;
  } catch {
    return undefined;
  }
}

// shortName keeps row chips compact: a reading keeps its measurand (without the generic
// Active/Import/Register words), phase and unit; a payload path keeps its last segment.
export function shortName(name: string): string {
  const m = name.match(/^(.*) \((.*)\)$/);
  if (m) {
    const parts = m[1].split('.').filter((p) => !['Active', 'Import', 'Register'].includes(p));
    return `${parts.join('.')} (${m[2]})`;
  }
  const segs = name.replace(/\[\]/g, '').split('.');
  return segs[segs.length - 1];
}
