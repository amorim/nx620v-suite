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
    let message = txt || `HTTP ${res.status}`;
    try {
      const parsed = JSON.parse(txt);
      if (parsed && typeof parsed === 'object') {
        message = String(parsed.detail || parsed.message || parsed.error || message);
      }
    } catch {
      // plain-text error body
    }
    throw new Error(message);
  }
  const ct = res.headers.get('content-type') || '';
  return (ct.includes('application/json') ? res.json() : res.text()) as Promise<T>;
}

/** Verifica se a resposta JSON de um endpoint mutável indica sucesso real (evita falsos positivos). */
export function isApiSuccess(r: unknown): boolean {
  if (!r || typeof r !== 'object') return true;
  const obj = r as Record<string, unknown>;
  if (obj.ok === false || obj.success === false) return false;
  if (obj.errorcode !== undefined && String(obj.errorcode) !== '0' && String(obj.errorcode) !== '') return false;
  if (typeof obj.error === 'string' && obj.error.trim().length > 0) return false;
  return true;
}

/** Detecta erros em respostas brutas de comandos AT / CLI do roteador. */
export function isModemError(raw: unknown): boolean {
  if (typeof raw !== 'string') return false;
  return /(^|\n)\s*(\+CM[ES]\s+ERROR|ERROR\b|COMMAND NOT SUPPORT|Usage:|not found\b|Invalid|Failed\b)/i.test(raw);
}
