import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import type { AlertColor } from '@mui/material';
import { useTranslation } from 'react-i18next';
import { apiFetch, getUiPin, PinRequiredError, registerPinRequiredHandler, setUiPin } from '../api/client';
import type {
  AcsStatus,
  AppUpdateInfo,
  BootAllStatus,
  BootReapplyMode,
  BootReapplyStatus,
  BootstrapData,
  NavTab,
  PresetItem,
  RebootPromptState,
  SessionItem,
  TelemetryData,
  UbusEvent,
  UpdaterStatus,
  Wifi160Guard,
} from '../types/api';
import { playSatelliteChime } from '../utils/format';

export type ThemePref = 'system' | 'light' | 'dark';
export type WsStatus = 'connecting' | 'live' | 'reconnecting' | 'error';

export interface TelemetryHistory {
  labels: string[];
  rsrp: (number | null)[];
  sinr: (number | null)[];
  soc: (number | null)[];
  pa5: (number | null)[];
  pa4: (number | null)[];
  w5: (number | null)[];
  w2Util: (number | null)[];
  w5Util: (number | null)[];
  mbps: number[];
  ri: (number | null)[];
  dlMod: (number | null)[];
  ulMod: (number | null)[];
  dlMcs: (number | null)[];
  ulMcs: (number | null)[];
  cqi: (number | null)[];
}

export type ModNameKey = 'BPSK' | 'QPSK' | '16QAM' | '64QAM' | '256QAM';

export interface RfWindowSample {
  ts: number;
  ri: 1 | 2 | 3 | 4 | null;
  dlMod: ModNameKey | null;
  ulMod: ModNameKey | null;
}

export interface RfSessionStats {
  rankCounts: Record<1 | 2 | 3 | 4, number>;
  rankSamples: number;
  dlModCounts: Record<ModNameKey, number>;
  dlModSamples: number;
  ulModCounts: Record<ModNameKey, number>;
  ulModSamples: number;
  windowSec: number;
}

export interface ConfirmRequest {
  message: string;
  onConfirm: () => Promise<void> | void;
}

interface AppContextValue {
  activeTab: NavTab;
  setActiveTab: (tab: NavTab, force?: boolean) => void;
  engMode: boolean;
  setEngMode: (v: boolean) => void;
  themePref: ThemePref;
  cycleThemePref: () => void;
  wsStatus: WsStatus;
  bootstrap: BootstrapData | null;
  telemetry: TelemetryData | null;
  history: TelemetryHistory;
  rfStats: RfSessionStats;
  resetRfStats: () => void;
  ubusEvents: UbusEvent[];
  clearUbusEvents: () => void;
  presets: PresetItem[];
  setPresets: React.Dispatch<React.SetStateAction<PresetItem[]>>;
  sessions: SessionItem[];
  setSessions: React.Dispatch<React.SetStateAction<SessionItem[]>>;
  recordingId: number | null;
  setRecordingId: React.Dispatch<React.SetStateAction<number | null>>;
  bootAll: BootAllStatus;
  setBootAll: React.Dispatch<React.SetStateAction<BootAllStatus>>;
  bootReapply: BootReapplyStatus | null;
  setBootReapply: React.Dispatch<React.SetStateAction<BootReapplyStatus | null>>;
  wifi160Guard: Wifi160Guard | null;
  setWifi160Guard: React.Dispatch<React.SetStateAction<Wifi160Guard | null>>;
  rebootPrompt: RebootPromptState | null;
  bootProfileOpen: boolean;
  setBootProfileOpen: React.Dispatch<React.SetStateAction<boolean>>;
  setBootReapplyMode: (mode: BootReapplyMode) => Promise<void>;
  removeBootProfileItem: (key: string) => Promise<void>;
  applyBootProfile: (keys?: string[]) => Promise<void>;
  dismissBootProfile: () => Promise<void>;
  updateInfo: AppUpdateInfo | null;
  checkAppUpdate: (force?: boolean) => Promise<void>;
  updaterStatus: UpdaterStatus | null;
  checkRouterUpdate: () => Promise<void>;
  setRouterAutoUpdate: (enabled: boolean) => Promise<void>;
  applyRouterUpdate: () => Promise<void>;
  rollbackRouterUpdate: () => Promise<void>;
  acsStatus: AcsStatus | null;
  setAcsStatus: React.Dispatch<React.SetStateAction<AcsStatus | null>>;
  enrollTicketInitial: string;
  enrollOpen: boolean;
  openEnrollDialog: (ticket?: string) => void;
  closeEnrollDialog: () => void;
  antennaCoords: [number, number] | null;
  setAntennaCoords: React.Dispatch<React.SetStateAction<[number, number] | null>>;
  satAudio: boolean;
  setSatAudio: React.Dispatch<React.SetStateAction<boolean>>;
  anatelSearchOverride: string;
  setAnatelSearchOverride: React.Dispatch<React.SetStateAction<string>>;
  settingsOpen: boolean;
  setSettingsOpen: React.Dispatch<React.SetStateAction<boolean>>;
  pinOpen: boolean;
  submitPin: (pin: string) => void;
  confirmReq: ConfirmRequest | null;
  confirmDanger: (message: string, onConfirm: () => Promise<void> | void) => void;
  closeConfirm: () => void;
  snackbar: { open: boolean; message: string; severity: AlertColor };
  notify: (message: string, severity?: AlertColor) => void;
  closeSnackbar: () => void;
  refreshNow: () => Promise<void>;
  reloadBootstrap: () => Promise<void>;
  toggleAllBootReapply: () => Promise<void>;
  confirmRevertAllMods: () => void;
  activateStarlinkQuick: () => Promise<void>;
  restoreNormalQuick: (rat?: string) => Promise<void>;
}

const HIST_MAX = 60;
const RF_WINDOW_SEC = 60;
const RF_WINDOW_MAX_SAMPLES = 60;
const EMPTY_HIST: TelemetryHistory = {
  labels: [],
  rsrp: [],
  sinr: [],
  soc: [],
  pa5: [],
  pa4: [],
  w5: [],
  w2Util: [],
  w5Util: [],
  mbps: [],
  ri: [],
  dlMod: [],
  ulMod: [],
  dlMcs: [],
  ulMcs: [],
  cqi: [],
};

const VALID_MOD_KEYS = new Set<string>(['BPSK', 'QPSK', '16QAM', '64QAM', '256QAM']);

function computeRfStats(samples: RfWindowSample[]): RfSessionStats {
  const rankCounts: Record<1 | 2 | 3 | 4, number> = { 1: 0, 2: 0, 3: 0, 4: 0 };
  const dlModCounts: Record<ModNameKey, number> = { BPSK: 0, QPSK: 0, '16QAM': 0, '64QAM': 0, '256QAM': 0 };
  const ulModCounts: Record<ModNameKey, number> = { BPSK: 0, QPSK: 0, '16QAM': 0, '64QAM': 0, '256QAM': 0 };
  let rankSamples = 0;
  let dlModSamples = 0;
  let ulModSamples = 0;

  for (const s of samples) {
    if (s.ri != null) {
      rankCounts[s.ri] += 1;
      rankSamples += 1;
    }
    if (s.dlMod != null) {
      dlModCounts[s.dlMod] += 1;
      dlModSamples += 1;
    }
    if (s.ulMod != null) {
      ulModCounts[s.ulMod] += 1;
      ulModSamples += 1;
    }
  }

  return {
    rankCounts,
    rankSamples,
    dlModCounts,
    dlModSamples,
    ulModCounts,
    ulModSamples,
    windowSec: RF_WINDOW_SEC,
  };
}

const AppContext = createContext<AppContextValue | null>(null);

export const AppProvider: React.FC<{ children: React.ReactNode }> = ({ children }) => {
  const { t } = useTranslation();

  const [activeTab, setActiveTabState] = useState<NavTab>('live');
  const [engMode, setEngModeState] = useState(false);
  const [themePref, setThemePref] = useState<ThemePref>(() => {
    const saved = localStorage.getItem('nx_theme_pref');
    if (saved === 'light' || saved === 'dark' || saved === 'system') return saved;
    return 'system';
  });

  const [wsStatus, setWsStatus] = useState<WsStatus>('connecting');
  const [bootstrap, setBootstrap] = useState<BootstrapData | null>(null);
  const [telemetry, setTelemetry] = useState<TelemetryData | null>(null);
  const [history, setHistory] = useState<TelemetryHistory>(EMPTY_HIST);
  const [rfWindow, setRfWindow] = useState<RfWindowSample[]>([]);
  const rfStats = useMemo(() => computeRfStats(rfWindow), [rfWindow]);
  const [ubusEvents, setUbusEvents] = useState<UbusEvent[]>([]);
  const [presets, setPresets] = useState<PresetItem[]>([]);
  const [sessions, setSessions] = useState<SessionItem[]>([]);
  const [recordingId, setRecordingId] = useState<number | null>(null);
  const [bootAll, setBootAll] = useState<BootAllStatus>({
    all_enabled: false,
    any_enabled: false,
    active_count: 0,
    total: 3,
    items: {},
  });
  const [bootReapply, setBootReapply] = useState<BootReapplyStatus | null>(null);
  const [wifi160Guard, setWifi160Guard] = useState<Wifi160Guard | null>(null);
  const [rebootPrompt, setRebootPrompt] = useState<RebootPromptState | null>(null);
  const [bootProfileOpen, setBootProfileOpen] = useState(false);
  const [updateInfo, setUpdateInfo] = useState<AppUpdateInfo | null>(null);
  const [updaterStatus, setUpdaterStatus] = useState<UpdaterStatus | null>(null);
  const [acsStatus, setAcsStatus] = useState<AcsStatus | null>(null);
  const [enrollOpen, setEnrollOpen] = useState(false);
  const [enrollTicketInitial, setEnrollTicketInitial] = useState('');
  const [antennaCoords, setAntennaCoords] = useState<[number, number] | null>(null);
  const [satAudio, setSatAudio] = useState(true);
  const [anatelSearchOverride, setAnatelSearchOverride] = useState('');

  const [settingsOpen, setSettingsOpen] = useState(false);
  const [pinOpen, setPinOpen] = useState(false);
  const [confirmReq, setConfirmReq] = useState<ConfirmRequest | null>(null);
  const [snackbar, setSnackbar] = useState<{ open: boolean; message: string; severity: AlertColor }>({
    open: false,
    message: '',
    severity: 'info',
  });

  const wsRef = useRef<WebSocket | null>(null);
  const reconnectTimerRef = useRef<number | null>(null);
  const mountedRef = useRef(true);
  const intentionalCloseRef = useRef(false);
  const backoffMsRef = useRef(1500);
  const wsStatusRef = useRef<WsStatus>('connecting');
  const bootstrapRef = useRef<BootstrapData | null>(null);
  const wasSatRef = useRef(false);
  const lastTelTsRef = useRef<number | null>(null);
  const lastRfAtTsRef = useRef<number | null>(null);
  const satAudioRef = useRef(satAudio);
  satAudioRef.current = satAudio;
  const engModeRef = useRef(engMode);
  engModeRef.current = engMode;
  const activeTabRef = useRef<NavTab>(activeTab);
  activeTabRef.current = activeTab;
  const tRef = useRef(t);
  tRef.current = t;

  const sendClientState = useCallback((tab?: NavTab, visible?: boolean) => {
    const ws = wsRef.current;
    if (!ws || ws.readyState !== WebSocket.OPEN) return;
    try {
      ws.send(
        JSON.stringify({
          type: 'client_state',
          tab: tab ?? activeTabRef.current,
          visible: visible ?? document.visibilityState === 'visible',
        })
      );
    } catch {
      // ignore send errors while closing
    }
  }, []);

  const updateWsStatus = useCallback((next: WsStatus) => {
    wsStatusRef.current = next;
    setWsStatus(next);
  }, []);

  const notify = useCallback((message: string, severity: AlertColor = 'info') => {
    setSnackbar({ open: true, message, severity });
  }, []);

  const closeSnackbar = useCallback(() => {
    setSnackbar((prev) => ({ ...prev, open: false }));
  }, []);

  const confirmDanger = useCallback((message: string, onConfirm: () => Promise<void> | void) => {
    setConfirmReq({ message, onConfirm });
  }, []);

  const closeConfirm = useCallback(() => setConfirmReq(null), []);

  const setActiveTab = useCallback(
    (tab: NavTab, force = false) => {
      if (tab === 'eng' && !force && !engModeRef.current) {
        notify(tRef.current('toast.engHint'), 'warning');
        return;
      }
      activeTabRef.current = tab;
      setActiveTabState(tab);
      sendClientState(tab, document.visibilityState === 'visible');
    },
    [notify, sendClientState]
  );

  const setEngMode = useCallback(
    (v: boolean) => {
      engModeRef.current = v;
      setEngModeState(v);
      if (!v && activeTabRef.current === 'eng') {
        activeTabRef.current = 'live';
        setActiveTabState('live');
        sendClientState('live', document.visibilityState === 'visible');
      }
    },
    [sendClientState]
  );

  const cycleThemePref = useCallback(() => {
    setThemePref((prev) => {
      const next: ThemePref = prev === 'system' ? 'light' : prev === 'light' ? 'dark' : 'system';
      localStorage.setItem('nx_theme_pref', next);
      return next;
    });
  }, []);

  const ingestTelemetry = useCallback(
    (tel: TelemetryData) => {
      setTelemetry(tel);
      if (tel.wifi_160_guard) setWifi160Guard(tel.wifi_160_guard);
      if (tel.boot_reapply) setBootReapply(tel.boot_reapply);
      if (tel.boot_all) setBootAll(tel.boot_all);
      if (tel.reboot_prompt) setRebootPrompt(tel.reboot_prompt);

      const sl = tel.starlink || {};
      if (sl.satellite_detected) {
        if (!wasSatRef.current) {
          wasSatRef.current = true;
          if (satAudioRef.current) playSatelliteChime();
          notify(tRef.current('toast.satDetected'), 'success');
        }
      } else {
        wasSatRef.current = false;
      }

      const srv = tel.serving;
      const ca = tel.ca;
      const th = tel.thermals || {};
      const sys = tel.system || {};
      const wl2 = tel.wifi_live?.ra0 || {};
      const wl5 = tel.wifi_live?.rai0 || {};
      const telTs = typeof tel.ts === 'number' && Number.isFinite(tel.ts) ? tel.ts : Date.now() / 1000;
      const isDuplicateTick = lastTelTsRef.current !== null && telTs === lastTelTsRef.current;
      lastTelTsRef.current = telTs;

      const lbl = new Date(telTs * 1000).toLocaleTimeString(undefined, { hour12: false });

      const riRaw = ca?.ri ?? srv?.ri ?? null;
      const riVal = typeof riRaw === 'number' && riRaw >= 1 && riRaw <= 4 ? riRaw : null;
      const dlModVal = ca?.dl_mod ?? srv?.dl_mod ?? null;
      const ulModVal = ca?.ul_mod ?? srv?.ul_mod ?? null;
      const dlModName = ca?.dl_mod_name ?? srv?.dl_mod_name ?? null;
      const ulModName = ca?.ul_mod_name ?? srv?.ul_mod_name ?? null;
      const dlMcsVal = ca?.dl_mcs ?? srv?.dl_mcs ?? null;
      const ulMcsVal = ca?.ul_mcs ?? srv?.ul_mcs ?? null;
      const cqiVal = ca?.cqi ?? srv?.cqi ?? null;

      // Em EN-DC (5G NSA), prioriza RSRP/SINR da portadora NR PCC (ca.rf_rsrp/ca.rf_sinr) para os gráficos RF
      const primaryRsrp = ca?.rf_rsrp != null && ca.rf_rsrp < 0 ? ca.rf_rsrp : (srv?.rsrp != null && srv.rsrp < 0 ? srv.rsrp : null);
      const primarySinr = ca?.rf_sinr != null ? ca.rf_sinr : (srv?.sinr ?? null);

      if (!isDuplicateTick) {
        setHistory((prev) => {
          const push = <T,>(arr: T[], val: T) => {
            const next = [...arr, val];
            return next.length > HIST_MAX ? next.slice(-HIST_MAX) : next;
          };
          return {
            labels: push(prev.labels, lbl),
            rsrp: push(prev.rsrp, primaryRsrp),
            sinr: push(prev.sinr, primarySinr),
            soc: push(prev.soc, th.soc_max ?? null),
            pa5: push(prev.pa5, th.nrpa_ntc ?? null),
            pa4: push(prev.pa4, th.ltepa_ntc ?? null),
            w5: push(prev.w5, th.wifi_5g ?? null),
            w2Util: push(prev.w2Util, wl2.util_pct ?? null),
            w5Util: push(prev.w5Util, wl5.util_pct ?? null),
            mbps: push(prev.mbps, Number(((sys.dl_mbps || 0) + (sys.ul_mbps || 0)).toFixed(2))),
            ri: push(prev.ri, riVal),
            dlMod: push(prev.dlMod, dlModVal),
            ulMod: push(prev.ulMod, ulModVal),
            dlMcs: push(prev.dlMcs, dlMcsVal),
            ulMcs: push(prev.ulMcs, ulMcsVal),
            cqi: push(prev.cqi, cqiVal),
          };
        });
      }

      // Deduplica amostras da janela móvel de 60s usando at_updated_at (não conta ticks cacheados sem nova leitura AT)
      const atTs = typeof tel.at_updated_at === 'number' && Number.isFinite(tel.at_updated_at) ? tel.at_updated_at : null;
      const isFreshAt = atTs != null ? atTs !== lastRfAtTsRef.current : !isDuplicateTick;
      if (atTs != null && isFreshAt) {
        lastRfAtTsRef.current = atTs;
      }

      const hasDlMod = Boolean(dlModName && VALID_MOD_KEYS.has(dlModName));
      const hasUlMod = Boolean(ulModName && VALID_MOD_KEYS.has(ulModName));
      const pruneNow = atTs ?? telTs ?? Date.now() / 1000;
      const cutoff = pruneNow - RF_WINDOW_SEC;
      if (isFreshAt && (riVal != null || hasDlMod || hasUlMod)) {
        const entry: RfWindowSample = {
          ts: pruneNow,
          ri: riVal != null ? (riVal as 1 | 2 | 3 | 4) : null,
          dlMod: hasDlMod && dlModName ? (dlModName as ModNameKey) : null,
          ulMod: hasUlMod && ulModName ? (ulModName as ModNameKey) : null,
        };
        setRfWindow((prev) => {
          const filtered = prev.filter((s) => s.ts >= cutoff && s.ts <= pruneNow + 5);
          filtered.push(entry);
          return filtered.length > RF_WINDOW_MAX_SAMPLES
            ? filtered.slice(-RF_WINDOW_MAX_SAMPLES)
            : filtered;
        });
      } else {
        setRfWindow((prev) => {
          const filtered = prev.filter((s) => s.ts >= cutoff && s.ts <= pruneNow + 5);
          return filtered.length === prev.length ? prev : filtered;
        });
      }
    },
    [notify]
  );

  const connectWs = useCallback(() => {
    if (!mountedRef.current) return;
    if (reconnectTimerRef.current) {
      window.clearTimeout(reconnectTimerRef.current);
      reconnectTimerRef.current = null;
    }
    if (wsRef.current && wsRef.current.readyState <= WebSocket.OPEN) {
      intentionalCloseRef.current = true;
      wsRef.current.close();
    }
    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const pin = getUiPin();
    const url = `${proto}//${window.location.host}/ws/telemetry${pin ? `?pin=${encodeURIComponent(pin)}` : ''}`;
    updateWsStatus('connecting');
    const ws = new WebSocket(url);
    wsRef.current = ws;
    intentionalCloseRef.current = false;

    ws.onopen = () => {
      backoffMsRef.current = 1500;
      updateWsStatus('live');
      sendClientState(activeTabRef.current, document.visibilityState === 'visible');
    };
    ws.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data);
        if (msg.type === 'telemetry' && msg.data) {
          const wasDown = wsStatusRef.current !== 'live';
          updateWsStatus('live');
          ingestTelemetry(msg.data);
          if (wasDown && !bootstrapRef.current) {
            void reloadBootstrapRef.current(false);
          }
        } else if (msg.type === 'state_sync') {
          window.dispatchEvent(new CustomEvent('nx:state_sync', { detail: msg.reason || '' }));
          if (Array.isArray(msg.presets)) setPresets(msg.presets);
          if (Array.isArray(msg.sessions)) setSessions(msg.sessions);
          const st = msg.states || {};
          if ('recording_session_id' in st) setRecordingId(st.recording_session_id ?? null);
          if (st.boot_all) setBootAll(st.boot_all);
          if (st.boot_reapply) setBootReapply(st.boot_reapply);
          if (st.wifi_160_guard) setWifi160Guard(st.wifi_160_guard);
          if (st.reboot_prompt) setRebootPrompt(st.reboot_prompt);
          if (msg.updater) setUpdaterStatus(msg.updater);
          if (msg.acs) setAcsStatus(msg.acs);
          if (msg.settings || msg.tls || 'pin_setup_pending' in msg || 'pin_required' in msg) {
            setBootstrap((prev) => {
              if (!prev) return prev;
              const next: BootstrapData = {
                ...prev,
                ...(msg.settings ? { settings: { ...prev.settings, ...msg.settings } } : {}),
                ...(msg.tls ? { tls: msg.tls } : {}),
                ...('pin_required' in msg ? { pin_required: Boolean(msg.pin_required) } : {}),
                ...('pin_setup_pending' in msg ? { pin_setup_pending: Boolean(msg.pin_setup_pending) } : {}),
              };
              bootstrapRef.current = next;
              return next;
            });
            const lat = msg.settings?.antenna_lat;
            const lon = msg.settings?.antenna_lon;
            if (typeof lat === 'string' && typeof lon === 'string') {
              if (lat && lon && !Number.isNaN(Number(lat)) && !Number.isNaN(Number(lon))) {
                setAntennaCoords([parseFloat(lat), parseFloat(lon)]);
              } else {
                setAntennaCoords(null);
              }
            }
          }
        } else if (msg.type === 'ubus' && msg.event) {
          setUbusEvents((prev) => [...prev.slice(-149), msg.event]);
        } else if (msg.type === 'error') {
          updateWsStatus('error');
        }
      } catch {
        // ignore malformed packet
      }
    };
    ws.onclose = (ev) => {
      if (!mountedRef.current || intentionalCloseRef.current || wsRef.current !== ws) {
        return;
      }
      if (ev.code === 4401) {
        updateWsStatus('error');
        setPinOpen(true);
        notify(tRef.current('toast.pinRequired'), 'warning');
        return;
      }
      updateWsStatus('reconnecting');
      const delay = backoffMsRef.current;
      backoffMsRef.current = Math.min(15000, Math.round(delay * 1.8));
      reconnectTimerRef.current = window.setTimeout(connectWs, delay);
    };
  }, [ingestTelemetry, notify, sendClientState, updateWsStatus]);

  const reloadBootstrapRef = useRef<(reconnectSocket?: boolean) => Promise<void>>(async () => {});

  const reloadBootstrap = useCallback(
    async (reconnectSocket = true) => {
      try {
        const data = await apiFetch<BootstrapData>('/api/bootstrap');
        if (!mountedRef.current) return;
        bootstrapRef.current = data;
        setBootstrap(data);
        setPresets(data.presets || []);
        setSessions(data.sessions || []);
        setRecordingId(data.recording_session_id ?? null);
        if (data.boot_all) setBootAll(data.boot_all);
        if (data.boot_reapply) setBootReapply(data.boot_reapply);
        if (data.wifi_160_guard) setWifi160Guard(data.wifi_160_guard);
        if (data.reboot_prompt) setRebootPrompt(data.reboot_prompt);
        if (data.updater) setUpdaterStatus(data.updater);
        if (data.acs) setAcsStatus(data.acs);
        const lat = String(data.settings?.antenna_lat ?? '');
        const lon = String(data.settings?.antenna_lon ?? '');
        if (lat && lon && !Number.isNaN(Number(lat)) && !Number.isNaN(Number(lon))) {
          setAntennaCoords([parseFloat(lat), parseFloat(lon)]);
        } else {
          setAntennaCoords(null);
        }
        if (data.telemetry?.ts) {
          ingestTelemetry(data.telemetry);
        }
        if (reconnectSocket) {
          connectWs();
        }
      } catch (e) {
        if (!(e instanceof PinRequiredError)) {
          notify(`Bootstrap: ${(e as Error).message}`, 'error');
          if (reconnectSocket) {
            connectWs();
          }
        }
      }
    },
    [connectWs, ingestTelemetry, notify]
  );
  reloadBootstrapRef.current = reloadBootstrap;

  const checkAppUpdate = useCallback(async (force = false) => {
    try {
      const info = await apiFetch<AppUpdateInfo>(`/api/app/update-check${force ? '?force=true' : ''}`);
      if (mountedRef.current) setUpdateInfo(info);
    } catch {
      // ignore offline/rate-limit errors silently
    }
  }, []);

  const checkRouterUpdate = useCallback(async () => {
    try {
      const st = await apiFetch<UpdaterStatus>('/api/updater/check', { method: 'POST' });
      if (mountedRef.current) setUpdaterStatus(st);
      if (st.error) {
        notify(st.error, 'warning');
      } else if (st.update_available) {
        notify(tRef.current('topbar.updateAvailable', { ver: st.latest_version }), 'info');
      } else {
        notify(tRef.current('dialogs.updaterUpToDate'), 'success');
      }
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [notify]);

  const setRouterAutoUpdate = useCallback(
    async (enabled: boolean) => {
      try {
        const st = await apiFetch<UpdaterStatus>('/api/updater/settings', {
          method: 'POST',
          body: JSON.stringify({ auto_update: enabled }),
        });
        if (mountedRef.current) setUpdaterStatus(st);
        notify(tRef.current('toast.settingsSaved'), 'success');
      } catch (e) {
        notify((e as Error).message, 'error');
      }
    },
    [notify]
  );

  const applyRouterUpdate = useCallback(async () => {
    try {
      const st = await apiFetch<UpdaterStatus>('/api/updater/apply', { method: 'POST' });
      if (mountedRef.current) setUpdaterStatus(st);
      notify(tRef.current('dialogs.updaterApplyingToast'), 'info');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [notify]);

  const openEnrollDialog = useCallback((ticket = '') => {
    setEnrollTicketInitial(ticket);
    setEnrollOpen(true);
  }, []);

  const closeEnrollDialog = useCallback(() => {
    setEnrollOpen(false);
    setEnrollTicketInitial('');
  }, []);

  useEffect(() => {
    const checkHashForEnroll = () => {
      const combined = `${window.location.search}&${window.location.hash}`;
      const m = combined.match(/[?&#]t=(nxinv1\.[^&#\s]+)/);
      if (m && m[1]) {
        try {
          setEnrollTicketInitial(decodeURIComponent(m[1]));
        } catch {
          setEnrollTicketInitial(m[1]);
        }
        setEnrollOpen(true);
        if (window.location.pathname === '/enroll' || window.location.hash.includes('enroll')) {
          window.history.replaceState(null, '', '/');
        }
      }
    };
    checkHashForEnroll();
    window.addEventListener('hashchange', checkHashForEnroll);
    return () => window.removeEventListener('hashchange', checkHashForEnroll);
  }, []);

  const rollbackRouterUpdate = useCallback(async () => {
    try {
      const st = await apiFetch<UpdaterStatus>('/api/updater/rollback', { method: 'POST' });
      if (mountedRef.current) setUpdaterStatus(st);
      notify(tRef.current('dialogs.updaterRollbackToast'), 'info');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [notify]);

  useEffect(() => {
    mountedRef.current = true;
    registerPinRequiredHandler(() => setPinOpen(true));
    reloadBootstrap(true);
    void checkAppUpdate(false);

    const handleNetworkRecover = () => {
      if (!mountedRef.current) return;
      const ws = wsRef.current;
      if (!ws || ws.readyState === WebSocket.CLOSED || ws.readyState === WebSocket.CLOSING) {
        backoffMsRef.current = 1500;
        connectWs();
      } else if (wsStatusRef.current !== 'live') {
        void apiFetch<TelemetryData>('/api/telemetry?fresh=true')
          .then((tel) => {
            if (!mountedRef.current) return;
            updateWsStatus('live');
            ingestTelemetry(tel);
          })
          .catch(() => {
            // mantém ciclo normal do backend até o roteador responder
          });
      }
    };
    let hiddenAt = 0;
    const handleVisibility = () => {
      const vis = document.visibilityState === 'visible';
      sendClientState(activeTabRef.current, vis);
      if (!vis) {
        hiddenAt = Date.now();
        return;
      }
      const awayMs = hiddenAt > 0 ? Date.now() - hiddenAt : 0;
      hiddenAt = 0;
      handleNetworkRecover();
      if (awayMs > 15000 && wsStatusRef.current === 'live') {
        void apiFetch<TelemetryData>('/api/telemetry?fresh=true')
          .then((tel) => {
            if (mountedRef.current) ingestTelemetry(tel);
          })
          .catch(() => {});
      }
    };
    window.addEventListener('online', handleNetworkRecover);
    document.addEventListener('visibilitychange', handleVisibility);

    return () => {
      mountedRef.current = false;
      intentionalCloseRef.current = true;
      window.removeEventListener('online', handleNetworkRecover);
      document.removeEventListener('visibilitychange', handleVisibility);
      if (reconnectTimerRef.current) {
        window.clearTimeout(reconnectTimerRef.current);
        reconnectTimerRef.current = null;
      }
      wsRef.current?.close();
    };
  }, [connectWs, ingestTelemetry, reloadBootstrap, sendClientState, updateWsStatus, checkAppUpdate]);

  const submitPin = useCallback(
    (pin: string) => {
      setUiPin(pin);
      setPinOpen(false);
      reloadBootstrap();
      void checkAppUpdate(false);
    },
    [reloadBootstrap, checkAppUpdate]
  );

  const refreshNow = useCallback(async () => {
    const ws = wsRef.current;
    if (!ws || ws.readyState === WebSocket.CLOSED || ws.readyState === WebSocket.CLOSING) {
      backoffMsRef.current = 1500;
      connectWs();
    }
    try {
      const tel = await apiFetch<TelemetryData>('/api/telemetry?fresh=true');
      updateWsStatus('live');
      ingestTelemetry(tel);
    } catch (e) {
      updateWsStatus('error');
      notify((e as Error).message, 'error');
    }
  }, [connectWs, ingestTelemetry, notify, updateWsStatus]);

  const applyBootProfile = useCallback(
    async (keys?: string[]) => {
      try {
        const res = await apiFetch<{
          ok: boolean;
          applied: string[];
          errors: Record<string, string>;
          reboot_prompt?: RebootPromptState;
        }>('/api/boot-profile/apply', {
          method: 'POST',
          body: JSON.stringify(keys ? { keys } : {}),
        });
        if (res.reboot_prompt) setRebootPrompt(res.reboot_prompt);
        const errKeys = Object.keys(res.errors || {});
        if (errKeys.length) {
          notify(`Partial (${res.applied.length} OK, error: ${errKeys.join(', ')})`, 'warning');
        } else {
          notify(tRef.current('dialogs.rebootApplied', { count: res.applied.length }), 'success');
        }
        await refreshNow();
      } catch (e) {
        notify((e as Error).message, 'error');
      }
    },
    [notify, refreshNow]
  );

  const setBootReapplyMode = useCallback(
    async (mode: BootReapplyMode) => {
      try {
        const res = await apiFetch<{
          ok: boolean;
          mode: BootReapplyMode;
          reboot_prompt?: RebootPromptState;
          acs?: AcsStatus;
        }>('/api/boot-profile/mode', {
          method: 'POST',
          body: JSON.stringify({ mode }),
        });
        if (res.reboot_prompt) setRebootPrompt(res.reboot_prompt);
        if (res.acs) setAcsStatus(res.acs);
        const label =
          mode === 'auto'
            ? tRef.current('dialogs.bootProfileModeAuto')
            : mode === 'prompt'
              ? tRef.current('dialogs.bootProfileModePrompt')
              : tRef.current('dialogs.bootProfileModeOff');
        notify(tRef.current('dialogs.bootProfileModeUpdated', { mode: label }), 'success');
      } catch (e) {
        notify((e as Error).message, 'error');
      }
    },
    [notify]
  );

  const removeBootProfileItem = useCallback(
    async (key: string) => {
      try {
        const res = await apiFetch<{
          ok: boolean;
          reboot_prompt?: RebootPromptState;
        }>('/api/boot-profile/remove', {
          method: 'POST',
          body: JSON.stringify({ key }),
        });
        if (res.reboot_prompt) setRebootPrompt(res.reboot_prompt);
        notify(tRef.current('dialogs.bootProfileRemoved'), 'info');
        await refreshNow();
      } catch (e) {
        notify((e as Error).message, 'error');
      }
    },
    [notify, refreshNow]
  );

  const dismissBootProfile = useCallback(async () => {
    try {
      const res = await apiFetch<{ ok: boolean; reboot_prompt?: RebootPromptState }>('/api/boot-profile/dismiss', {
        method: 'POST',
        body: JSON.stringify({ boot_epoch: rebootPrompt?.boot_epoch ?? null }),
      });
      setRebootPrompt(res.reboot_prompt ?? null);
      notify(tRef.current('dialogs.rebootIgnored'), 'info');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [notify, rebootPrompt?.boot_epoch]);

  const toggleAllBootReapply = useCallback(async () => {
    try {
      const target = !bootAll.all_enabled;
      const r = await apiFetch('/api/suites/boot-all', {
        method: 'POST',
        body: JSON.stringify({ enabled: target }),
      });
      if (r.boot_reapply) setBootReapply(r.boot_reapply);
      if (r.wifi_160_guard) setWifi160Guard(r.wifi_160_guard);
      if (r.boot_all) setBootAll(r.boot_all);
      const actCnt = r.boot_all?.active_count ?? (target ? bootAll.total : 0);
      const totCnt = r.boot_all?.total ?? bootAll.total;
      notify(`Boot reapply: ${target ? 'ON' : 'OFF'} (${actCnt}/${totCnt})`, 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [bootAll.all_enabled, bootAll.total, notify]);

  const confirmRevertAllMods = useCallback(() => {
    confirmDanger(t('dialogs.revertAllConfirm'), async () => {
      notify('Reverting mods...', 'info');
      const r = await apiFetch('/api/suites/revert-all', { method: 'POST' });
      if (r.boot_reapply) setBootReapply(r.boot_reapply);
      if (r.wifi_160_guard) setWifi160Guard(r.wifi_160_guard);
      if (r.boot_all) setBootAll(r.boot_all);
      const fails = Object.entries(r.steps || {})
        .filter(([, v]: [string, any]) => !v.ok)
        .map(([k]) => k);
      if (fails.length) {
        notify(`Partial revert (failed: ${fails.join(', ')})`, 'warning');
      } else {
        notify('All mods reverted', 'success');
      }
      await refreshNow();
    });
  }, [confirmDanger, notify, refreshNow, t]);

  const activateStarlinkQuick = useCallback(async () => {
    try {
      const cfg = telemetry?.starlink?.config || bootstrap?.starlink?.config;
      const body = {
        earfcn: cfg?.earfcn ?? 3425,
        plmn: cfg?.plmn ?? '72435',
        apn: cfg?.apn ?? 'zap.vivo.com.br',
        ipv4_only: cfg?.ipv4_only ?? true,
        force_plmn: cfg?.force_plmn ?? false,
        fast_pdn: cfg?.fast_pdn ?? true,
        pause_mobiledog: cfg?.pause_mobiledog ?? true,
        keepalive: cfg?.keepalive ?? true,
      };
      await apiFetch('/api/starlink/activate', { method: 'POST', body: JSON.stringify(body) });
      notify(`Starlink armed (EARFCN ${body.earfcn})`, 'success');
      await refreshNow();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [bootstrap?.starlink?.config, notify, refreshNow, telemetry?.starlink?.config]);

  const restoreNormalQuick = useCallback(
    async (rat = '') => {
      try {
        const qs = rat ? `?target_rat=${encodeURIComponent(rat)}` : '';
        const r = await apiFetch<{ restored_rat?: string; restored_exact?: boolean }>(`/api/starlink/restore${qs}`, {
          method: 'POST',
        });
        const label = r?.restored_rat || rat || 'anterior';
        notify(
          r?.restored_exact ? `Configuração anterior restaurada (${label})` : `Rede normal restaurada (${label})`,
          'success'
        );
        await refreshNow();
      } catch (e) {
        notify((e as Error).message, 'error');
      }
    },
    [notify, refreshNow]
  );

  const clearUbusEvents = useCallback(() => setUbusEvents([]), []);
  const resetRfStats = useCallback(() => {
    setRfWindow([]);
    lastRfAtTsRef.current = null;
    setHistory((prev) => ({
      ...prev,
      ri: prev.ri.map(() => null),
      dlMod: prev.dlMod.map(() => null),
      ulMod: prev.ulMod.map(() => null),
      dlMcs: prev.dlMcs.map(() => null),
      ulMcs: prev.ulMcs.map(() => null),
      cqi: prev.cqi.map(() => null),
    }));
  }, []);

  return (
    <AppContext.Provider
      value={{
        activeTab,
        setActiveTab,
        engMode,
        setEngMode,
        themePref,
        cycleThemePref,
        wsStatus,
        bootstrap,
        telemetry,
        history,
        rfStats,
        resetRfStats,
        ubusEvents,
        clearUbusEvents,
        presets,
        setPresets,
        sessions,
        setSessions,
        recordingId,
        setRecordingId,
        bootAll,
        setBootAll,
        bootReapply,
        setBootReapply,
        wifi160Guard,
        setWifi160Guard,
        rebootPrompt,
        bootProfileOpen,
        setBootProfileOpen,
        setBootReapplyMode,
        removeBootProfileItem,
        applyBootProfile,
        dismissBootProfile,
        updateInfo,
        checkAppUpdate,
        updaterStatus,
        checkRouterUpdate,
        setRouterAutoUpdate,
        applyRouterUpdate,
        rollbackRouterUpdate,
        acsStatus,
        setAcsStatus,
        enrollTicketInitial,
        enrollOpen,
        openEnrollDialog,
        closeEnrollDialog,
        antennaCoords,
        setAntennaCoords,
        satAudio,
        setSatAudio,
        anatelSearchOverride,
        setAnatelSearchOverride,
        settingsOpen,
        setSettingsOpen,
        pinOpen,
        submitPin,
        confirmReq,
        confirmDanger,
        closeConfirm,
        snackbar,
        notify,
        closeSnackbar,
        refreshNow,
        reloadBootstrap,
        toggleAllBootReapply,
        confirmRevertAllMods,
        activateStarlinkQuick,
        restoreNormalQuick,
      }}
    >
      {children}
    </AppContext.Provider>
  );
};

export function useApp() {
  const ctx = useContext(AppContext);
  if (!ctx) throw new Error('useApp must be used inside AppProvider');
  return ctx;
}
