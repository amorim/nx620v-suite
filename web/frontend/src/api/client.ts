export class PinRequiredError extends Error {
  constructor() {
    super('PIN required');
    this.name = 'PinRequiredError';
  }
}

let currentPin = localStorage.getItem('nx_ui_pin') || '';
let onPinRequiredCb: (() => void) | null = null;

export function getUiPin(): string {
  return currentPin;
}

export function setUiPin(pin: string) {
  currentPin = pin.trim();
  localStorage.setItem('nx_ui_pin', currentPin);
}

export function registerPinRequiredHandler(cb: () => void) {
  onPinRequiredCb = cb;
}

export async function apiFetch<T = any>(url: string, opts: RequestInit = {}): Promise<T> {
  const headers: Record<string, string> = {
    'Content-Type': 'application/json',
    ...((opts.headers as Record<string, string>) || {}),
  };
  if (currentPin) {
    headers['X-UI-Pin'] = currentPin;
  }
  const res = await fetch(url, { ...opts, headers });
  if (res.status === 401) {
    onPinRequiredCb?.();
    throw new PinRequiredError();
  }
  if (!res.ok) {
    const txt = await res.text();
    throw new Error(txt || `HTTP ${res.status}`);
  }
  const ct = res.headers.get('content-type') || '';
  return (ct.includes('application/json') ? res.json() : res.text()) as Promise<T>;
}
