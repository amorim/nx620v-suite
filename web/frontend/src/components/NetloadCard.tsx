import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Box,
  Button,
  Card,
  CardContent,
  CardHeader,
  Chip,
  CircularProgress,
  FormControl,
  Grid2 as Grid,
  InputLabel,
  LinearProgress,
  ListSubheader,
  MenuItem,
  Select,
  Stack,
  TextField,
  Tooltip,
  Typography,
  useTheme,
} from '@mui/material';
import DownloadingRoundedIcon from '@mui/icons-material/DownloadingRounded';
import PlayArrowRoundedIcon from '@mui/icons-material/PlayArrowRounded';
import PauseRoundedIcon from '@mui/icons-material/PauseRounded';
import StopRoundedIcon from '@mui/icons-material/StopRounded';
import AddAlarmRoundedIcon from '@mui/icons-material/AddAlarmRounded';
import MemoryRoundedIcon from '@mui/icons-material/MemoryRounded';
import RestartAltRoundedIcon from '@mui/icons-material/RestartAltRounded';
import { Line } from 'react-chartjs-2';
import { useTranslation } from 'react-i18next';
import { apiFetch } from '../api/client';
import { useApp } from '../context/AppContext';
import { HelpBadge, HelpTip } from './HelpTip';
import type { NetloadRegionGroup, NetloadState } from '../types/api';

const THREAD_PRESETS = [1, 2, 4, 8, 16, 32];
const RATE_PRESETS = [0, 50, 100, 250, 500];
const DURATION_PRESETS = [
  { label: '1m', sec: 60 },
  { label: '5m', sec: 300 },
  { label: '10m', sec: 600 },
  { label: '30m', sec: 1800 },
  { label: '∞', sec: 0 },
];
const EMPTY_HISTORY: number[] = [];

function fmtDuration(sec: number): string {
  const s = Math.max(0, Math.floor(sec || 0));
  const h = Math.floor(s / 3600);
  const m = Math.floor((s % 3600) / 60);
  const r = s % 60;
  if (h > 0) return `${h}:${String(m).padStart(2, '0')}:${String(r).padStart(2, '0')}`;
  return `${String(m).padStart(2, '0')}:${String(r).padStart(2, '0')}`;
}

function fmtBytesBinary(bytes: number): string {
  const b = Math.max(0, Number(bytes) || 0);
  if (b >= 1024 * 1024 * 1024) return `${(b / (1024 * 1024 * 1024)).toFixed(2)} GiB`;
  if (b >= 1024 * 1024) return `${(b / (1024 * 1024)).toFixed(1)} MiB`;
  if (b >= 1024) return `${(b / 1024).toFixed(1)} KiB`;
  return `${Math.round(b)} B`;
}

export const NetloadCard: React.FC<{ wanIface?: string }> = ({ wanIface }) => {
  const { t } = useTranslation();
  const theme = useTheme();
  const { notify } = useApp();

  const [regions, setRegions] = useState<NetloadRegionGroup[]>([]);
  const [nlState, setNlState] = useState<NetloadState | null>(null);
  const [statusError, setStatusError] = useState('');
  const [busy, setBusy] = useState(false);

  // Config inputs (synced from active instance when attached)
  const [serverCode, setServerCode] = useState('sao');
  const [customUrl, setCustomUrl] = useState('');
  const [threads, setThreads] = useState(8);
  const [rateMbps, setRateMbps] = useState<number>(0);
  const [customRateInput, setCustomRateInput] = useState('');
  const [durationSec, setDurationSec] = useState(300);
  const [targetMb, setTargetMb] = useState('');

  const mountedRef = useRef(true);
  const attachedRunRef = useRef('');
  const pollInFlightRef = useRef(false);
  const reqSeqRef = useRef(0);
  const pollAbortRef = useRef<AbortController | null>(null);

  const statusChipProps = (status: string): { label: string; color: 'success' | 'warning' | 'error' | 'info' | 'default' } => {
    switch (status) {
      case 'running':
        return { label: t('netload.statusRunning'), color: 'success' };
      case 'paused':
        return { label: t('netload.statusPaused'), color: 'warning' };
      case 'finished':
        return { label: t('netload.statusFinished'), color: 'info' };
      case 'stopped':
        return { label: t('netload.statusStopped'), color: 'default' };
      case 'error':
        return { label: t('netload.statusError'), color: 'error' };
      default:
        return { label: t('netload.statusIdle'), color: 'default' };
    }
  };

  const syncFromState = useCallback((st: NetloadState) => {
    setNlState(st);
    setStatusError('');
    if (st.running && st.run_id && attachedRunRef.current !== st.run_id) {
      attachedRunRef.current = st.run_id;
      if (st.server_code && st.server_code !== 'custom') {
        setServerCode(st.server_code);
        setCustomUrl('');
      } else if (st.url) {
        setCustomUrl(st.url);
      }
      setThreads(st.threads || 8);
      const rl = st.rate_limit_mbps || 0;
      setRateMbps(rl);
      setCustomRateInput(rl > 0 ? String(rl) : '');
      setDurationSec(st.duration_sec ?? 300);
      setTargetMb(st.target_bytes > 0 ? String(Math.round(st.target_bytes / (1024 * 1024))) : '');
    }
    if (!st.running) {
      attachedRunRef.current = '';
    }
  }, []);

  const fetchStatus = useCallback(async () => {
    if (pollInFlightRef.current) return;
    pollInFlightRef.current = true;
    const seq = ++reqSeqRef.current;
    const controller = new AbortController();
    pollAbortRef.current = controller;
    try {
      const res = await apiFetch<{ ok: boolean; error?: string; state: NetloadState }>(
        '/api/speedtest/netload/status',
        { signal: controller.signal }
      );
      if (!mountedRef.current || seq !== reqSeqRef.current) return;
      if (res && res.ok === false) {
        // Preserve existing active UI state on transient SSH/status errors
        setStatusError(res.error || t('netload.statusErrorBanner'));
        return;
      }
      if (res?.state) {
        syncFromState(res.state);
      }
    } catch (e) {
      if ((e as Error)?.name === 'AbortError') return;
      // keep last valid state during transient network blips
    } finally {
      if (pollAbortRef.current === controller) {
        pollAbortRef.current = null;
      }
      pollInFlightRef.current = false;
    }
  }, [syncFromState, t]);

  useEffect(() => {
    mountedRef.current = true;
    (async () => {
      try {
        const res = await apiFetch<{ default_code: string; regions: NetloadRegionGroup[] }>(
          '/api/speedtest/netload/servers'
        );
        if (mountedRef.current && Array.isArray(res?.regions)) {
          setRegions(res.regions);
        }
      } catch {
        // ignore
      }
      await fetchStatus();
    })();
    return () => {
      mountedRef.current = false;
      pollAbortRef.current?.abort();
    };
  }, [fetchStatus]);

  // Live polling: 1s when active, 3.5s when idle (auto-attaches if started from Android!)
  useEffect(() => {
    const intervalMs = nlState?.running ? 1000 : 3500;
    const id = window.setInterval(() => {
      void fetchStatus();
    }, intervalMs);
    return () => window.clearInterval(id);
  }, [nlState?.running, fetchStatus]);

  const bumpSeq = () => {
    reqSeqRef.current += 1;
    pollAbortRef.current?.abort();
  };

  const handleStart = async () => {
    const rawTarget = targetMb.trim() === '' ? 0 : Number(targetMb);
    if (!Number.isFinite(rawTarget) || rawTarget < 0 || rawTarget > 1048576) {
      notify(t('netload.invalidTargetError'), 'warning');
      return;
    }
    const parsedTarget = Math.floor(rawTarget);
    if (!Number.isFinite(rateMbps) || rateMbps < 0 || rateMbps > 10000) {
      notify(t('netload.invalidRateError'), 'warning');
      return;
    }
    bumpSeq();
    setBusy(true);
    try {
      const res = await apiFetch<{ ok: boolean; state: NetloadState; already_running?: boolean }>(
        '/api/speedtest/netload/start',
        {
          method: 'POST',
          body: JSON.stringify({
            server_code: serverCode,
            custom_url: customUrl.trim(),
            threads,
            rate_mbps: rateMbps,
            duration_sec: durationSec,
            target_mb: parsedTarget,
            iface: '',
          }),
        }
      );
      if (res?.state) {
        syncFromState(res.state);
      }
      if (res?.already_running) {
        notify(t('netload.attachedToast'), 'info');
      } else {
        notify(t('netload.startedToast'), 'success');
      }
    } catch (e: unknown) {
      notify((e as Error)?.message || t('netload.startError'), 'error');
    } finally {
      setBusy(false);
    }
  };

  const sendControl = async (payload: Record<string, unknown>, toastMsg?: string) => {
    bumpSeq();
    setBusy(true);
    try {
      const res = await apiFetch<{ ok: boolean; state: NetloadState }>('/api/speedtest/netload/control', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      if (res?.state) syncFromState(res.state);
      if (toastMsg) notify(toastMsg, 'info');
    } catch (e: unknown) {
      notify((e as Error)?.message || t('netload.controlError'), 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleStop = async () => {
    bumpSeq();
    setBusy(true);
    try {
      const res = await apiFetch<{ ok: boolean; state: NetloadState }>('/api/speedtest/netload/stop', {
        method: 'POST',
      });
      if (res?.state) syncFromState(res.state);
      notify(t('netload.stoppedToast'), 'info');
    } catch (e: unknown) {
      notify((e as Error)?.message || t('netload.stopError'), 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleReset = async () => {
    bumpSeq();
    setBusy(true);
    try {
      const res = await apiFetch<{ ok: boolean; state: NetloadState }>('/api/speedtest/netload/reset', {
        method: 'POST',
      });
      if (res?.state) {
        syncFromState(res.state);
        setCustomUrl('');
      }
    } catch (e: unknown) {
      notify((e as Error)?.message || t('netload.resetError'), 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleThreadsClick = (tCount: number) => {
    setThreads(tCount);
    if (nlState?.running) {
      void sendControl({ threads: tCount });
    }
  };

  const handleRateClick = (mbps: number) => {
    setRateMbps(mbps);
    setCustomRateInput(mbps > 0 ? String(mbps) : '');
    if (nlState?.running) {
      void sendControl({ rate_mbps: mbps });
    }
  };

  const handleApplyCustomRate = () => {
    const raw = customRateInput.trim() === '' ? 0 : Number(customRateInput.replace(',', '.'));
    if (!Number.isFinite(raw) || raw < 0 || raw > 10000) {
      notify(t('netload.invalidRateError'), 'warning');
      return;
    }
    setRateMbps(raw);
    if (nlState?.running) {
      void sendControl({ rate_mbps: raw });
    }
  };

  const isRunning = Boolean(nlState?.running);
  const isPaused = Boolean(nlState?.paused);
  const status = nlState?.status || 'idle';
  const chip = statusChipProps(status);
  const history = nlState?.history ?? EMPTY_HISTORY;
  const effectiveIface = nlState?.iface || (isRunning ? '' : wanIface || '');
  const activeRateVal = isRunning ? nlState?.rate_limit_mbps || 0 : rateMbps;

  const progressPct = useMemo(() => {
    if (!nlState) return 0;
    if (nlState.target_bytes > 0) {
      return Math.min(100, (nlState.total_bytes / nlState.target_bytes) * 100);
    }
    if (nlState.duration_sec > 0) {
      return Math.min(100, (nlState.elapsed_sec / nlState.duration_sec) * 100);
    }
    return 0;
  }, [nlState]);

  const chartData = useMemo(() => {
    const len = history.length;
    const labels = history.map((_, idx) => {
      const ago = len - 1 - idx;
      return ago === 0 ? '0s' : `-${ago}s`;
    });
    return {
      labels,
      datasets: [
        {
          label: 'NetLoad (Mbps)',
          data: history,
          borderColor: theme.palette.primary.main,
          backgroundColor: `${theme.palette.primary.main}22`,
          fill: true,
          tension: 0.28,
          pointRadius: 0,
          borderWidth: 2,
        },
      ],
    };
  }, [history, theme.palette.primary.main]);

  const chartOptions = useMemo(
    () => ({
      responsive: true,
      maintainAspectRatio: false,
      animation: { duration: 0 },
      plugins: {
        legend: { display: false },
      },
      scales: {
        x: {
          ticks: { color: theme.palette.text.secondary, maxTicksLimit: 8, font: { size: 10 } },
          grid: { color: `${theme.palette.divider}44` },
        },
        y: {
          beginAtZero: true,
          ticks: { color: theme.palette.text.secondary, font: { size: 10 } },
          grid: { color: `${theme.palette.divider}55` },
          title: { display: true, text: 'Mbps', color: theme.palette.text.secondary, font: { size: 10 } },
        },
      },
    }),
    [theme.palette.text.secondary, theme.palette.divider]
  );

  return (
    <Card variant="outlined">
      <CardHeader
        avatar={<DownloadingRoundedIcon color="primary" />}
        title={
          <Stack direction="row" alignItems="center" spacing={0.5}>
            <span>{t('netload.title')}</span>
            <HelpBadge tip={t('tips.nlRam')} />
          </Stack>
        }
        subheader={t('netload.subtitle')}
        action={
          <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
            <HelpTip tip={t('tips.nlRam')}>
              <Chip
                size="small"
                icon={<MemoryRoundedIcon />}
                variant="outlined"
                label={t('netload.ramBadge')}
              />
            </HelpTip>
            {nlState?.pid ? (
              <Chip
                size="small"
                variant="outlined"
                label={`PID ${nlState.pid}`}
                sx={{ fontFamily: theme.m3.monoFont }}
              />
            ) : null}
            <Chip size="small" color={chip.color} label={chip.label} />
          </Stack>
        }
      />
      <CardContent sx={{ pt: 0, display: 'flex', flexDirection: 'column', gap: 1.75 }}>
        {statusError ? (
          <Alert severity="warning" variant="outlined">
            {t('netload.statusErrorBanner')}: {statusError}
          </Alert>
        ) : null}
        {nlState?.error_msg ? (
          <Alert severity="error" variant="outlined">
            {nlState.error_msg}
          </Alert>
        ) : null}

        {isRunning && (nlState?.duration_sec || nlState?.target_bytes) ? (
          <LinearProgress
            variant="determinate"
            value={progressPct}
            color={isPaused ? 'warning' : 'primary'}
            sx={{ height: 6, borderRadius: 3 }}
          />
        ) : isRunning && !isPaused ? (
          <LinearProgress color="primary" sx={{ height: 6, borderRadius: 3 }} />
        ) : isRunning && isPaused ? (
          <LinearProgress variant="determinate" value={100} color="warning" sx={{ height: 6, borderRadius: 3 }} />
        ) : null}

        {/* Configuration Row */}
        <Grid container spacing={1.5} alignItems="center">
          <Grid size={{ xs: 12, md: 4 }}>
            <FormControl fullWidth size="small" disabled={isRunning || busy}>
              <InputLabel>{t('netload.serverLabel')}</InputLabel>
              <Select
                label={t('netload.serverLabel')}
                value={serverCode}
                onChange={(e) => {
                  setServerCode(String(e.target.value));
                  setCustomUrl('');
                }}
              >
                {regions.length > 0 ? (
                  regions.flatMap((reg) => [
                    <ListSubheader key={`hdr-${reg.slug}`}>{reg.name}</ListSubheader>,
                    ...reg.servers.map((srv) => (
                      <MenuItem key={srv.code} value={srv.code}>
                        {srv.label} — {srv.code.toUpperCase()} ({srv.ip})
                      </MenuItem>
                    )),
                  ])
                ) : (
                  <MenuItem value="sao">São Paulo (BR) — SAO (138.199.4.1)</MenuItem>
                )}
              </Select>
            </FormControl>
          </Grid>

          <Grid size={{ xs: 12, md: 4 }}>
            <TextField
              fullWidth
              size="small"
              label={t('netload.customUrlLabel')}
              placeholder={t('netload.customUrlPlaceholder')}
              value={customUrl}
              disabled={isRunning || busy}
              helperText={customUrl.trim() ? t('netload.customUrlActive') : undefined}
              onChange={(e) => setCustomUrl(e.target.value)}
            />
          </Grid>

          <Grid size={{ xs: 6, md: 2 }}>
            <TextField
              fullWidth
              size="small"
              type="number"
              inputProps={{ min: 0, max: 1048576 }}
              label={t('netload.targetLabel')}
              placeholder={t('netload.targetPlaceholder')}
              value={targetMb}
              disabled={isRunning || busy}
              onChange={(e) => setTargetMb(e.target.value)}
            />
          </Grid>

          <Grid size={{ xs: 6, md: 2 }}>
            <Stack direction="row" spacing={0.75} justifyContent="flex-end">
              {!isRunning ? (
                <>
                  <Button
                    fullWidth
                    variant="contained"
                    startIcon={busy ? <CircularProgress size={16} color="inherit" /> : <PlayArrowRoundedIcon />}
                    disabled={busy}
                    onClick={handleStart}
                  >
                    {t('netload.start')}
                  </Button>
                  {status !== 'idle' && (
                    <Tooltip title={t('netload.resetTooltip')}>
                      <span>
                        <Button
                          variant="outlined"
                          size="small"
                          disabled={busy}
                          aria-label={t('netload.resetTooltip')}
                          onClick={handleReset}
                          sx={{ minWidth: 38, px: 1 }}
                        >
                          <RestartAltRoundedIcon fontSize="small" />
                        </Button>
                      </span>
                    </Tooltip>
                  )}
                </>
              ) : (
                <Button
                  fullWidth
                  variant="contained"
                  color="error"
                  startIcon={<StopRoundedIcon />}
                  disabled={busy}
                  onClick={handleStop}
                >
                  {t('netload.stop')}
                </Button>
              )}
            </Stack>
          </Grid>
        </Grid>

        {/* Live-tunable Chips: Threads, Rate Limit, Duration + Live Actions */}
        <Stack direction={{ xs: 'column', lg: 'row' }} spacing={1.5} alignItems={{ lg: 'center' }} justifyContent="space-between" flexWrap="wrap" useFlexGap>
          <Stack direction="row" spacing={0.5} alignItems="center" flexWrap="wrap" useFlexGap>
            <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 700, mr: 0.5 }}>
              {t('netload.threads')}:
            </Typography>
            {THREAD_PRESETS.map((n) => (
              <Chip
                key={n}
                size="small"
                clickable
                color={(isRunning ? nlState?.threads : threads) === n ? 'primary' : 'default'}
                variant={(isRunning ? nlState?.threads : threads) === n ? 'filled' : 'outlined'}
                label={String(n)}
                disabled={busy}
                onClick={() => handleThreadsClick(n)}
              />
            ))}
          </Stack>

          <Stack direction="row" spacing={0.5} alignItems="center" flexWrap="wrap" useFlexGap>
            <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 700, mr: 0.5 }}>
              {t('netload.rate')}:
            </Typography>
            {RATE_PRESETS.map((r) => (
              <Chip
                key={r}
                size="small"
                clickable
                color={Math.abs(activeRateVal - r) < 0.01 ? 'primary' : 'default'}
                variant={Math.abs(activeRateVal - r) < 0.01 ? 'filled' : 'outlined'}
                label={r === 0 ? 'MAX' : `${r}M`}
                disabled={busy}
                onClick={() => handleRateClick(r)}
              />
            ))}
            <TextField
              size="small"
              type="number"
              inputProps={{ min: 0, max: 10000, step: 0.5 }}
              placeholder="Mbps"
              value={customRateInput}
              onChange={(e) => setCustomRateInput(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === 'Enter') handleApplyCustomRate();
              }}
              sx={{ width: 88, '& input': { py: 0.4, fontSize: 12 } }}
            />
            <Button size="small" variant="outlined" disabled={busy} onClick={handleApplyCustomRate}>
              {t('netload.apply')}
            </Button>
          </Stack>

          {!isRunning ? (
            <Stack direction="row" spacing={0.5} alignItems="center" flexWrap="wrap" useFlexGap>
              <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 700, mr: 0.5 }}>
                {t('netload.duration')}:
              </Typography>
              {DURATION_PRESETS.map((d) => (
                <Chip
                  key={d.sec}
                  size="small"
                  clickable
                  color={durationSec === d.sec ? 'primary' : 'default'}
                  variant={durationSec === d.sec ? 'filled' : 'outlined'}
                  label={d.label}
                  disabled={busy}
                  onClick={() => setDurationSec(d.sec)}
                />
              ))}
            </Stack>
          ) : (
            <Stack direction="row" spacing={0.75} alignItems="center">
              <Button
                size="small"
                variant="outlined"
                color={isPaused ? 'success' : 'warning'}
                startIcon={isPaused ? <PlayArrowRoundedIcon /> : <PauseRoundedIcon />}
                disabled={busy}
                onClick={() => sendControl({ pause: !isPaused })}
              >
                {isPaused ? t('netload.resume') : t('netload.pause')}
              </Button>
              <Button
                size="small"
                variant="outlined"
                startIcon={<AddAlarmRoundedIcon />}
                disabled={busy}
                onClick={() => sendControl({ extend_sec: 600 }, t('netload.extendedToast'))}
              >
                {t('netload.extend10m')}
              </Button>
            </Stack>
          )}
        </Stack>

        {/* Live Telemetry & Counters */}
        <Grid container spacing={1.25}>
          <Grid size={{ xs: 6, sm: 3 }}>
            <Box
              sx={{
                p: 1.25,
                borderRadius: 2,
                bgcolor: theme.m3.surfaceContainerLow,
                border: `1px solid ${theme.m3.outlineVariant}`,
              }}
            >
              <Typography variant="caption" color="text.secondary">
                {t('netload.currentRate')}
              </Typography>
              <Typography variant="h5" sx={{ fontWeight: 800, fontFamily: theme.m3.monoFont, color: 'primary.main' }}>
                {(nlState?.current_mbps ?? 0).toFixed(1)}
                <Typography component="span" variant="caption" color="text.secondary" sx={{ ml: 0.5 }}>
                  Mbps
                </Typography>
              </Typography>
              <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                {t('netload.avgShort')} {(nlState?.avg_mbps ?? 0).toFixed(1)} · {t('netload.peakShort')}{' '}
                {(nlState?.peak_mbps ?? 0).toFixed(1)}
              </Typography>
            </Box>
          </Grid>

          <Grid size={{ xs: 6, sm: 3 }}>
            <Box
              sx={{
                p: 1.25,
                borderRadius: 2,
                bgcolor: theme.m3.surfaceContainerLow,
                border: `1px solid ${theme.m3.outlineVariant}`,
              }}
            >
              <Typography variant="caption" color="text.secondary">
                {t('netload.transferred')}
              </Typography>
              <Typography variant="h5" sx={{ fontWeight: 800, fontFamily: theme.m3.monoFont }}>
                {fmtBytesBinary(nlState?.total_bytes ?? 0)}
              </Typography>
              <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                {nlState?.target_bytes
                  ? `${t('netload.targetPrefix')} ${fmtBytesBinary(nlState.target_bytes)}`
                  : t('netload.discardedInRam')}
              </Typography>
            </Box>
          </Grid>

          <Grid size={{ xs: 6, sm: 3 }}>
            <Box
              sx={{
                p: 1.25,
                borderRadius: 2,
                bgcolor: theme.m3.surfaceContainerLow,
                border: `1px solid ${theme.m3.outlineVariant}`,
              }}
            >
              <Typography variant="caption" color="text.secondary">
                {t('netload.timeThreads')}
              </Typography>
              <Typography variant="h5" sx={{ fontWeight: 800, fontFamily: theme.m3.monoFont }}>
                {fmtDuration(nlState?.elapsed_sec ?? 0)}
              </Typography>
              <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                {nlState?.duration_sec
                  ? `${t('netload.remainingShort')} ${fmtDuration(nlState.remaining_sec)}`
                  : t('netload.continuous')}{' '}
                · {nlState?.active_threads ?? 0}/{nlState?.threads ?? threads}T
              </Typography>
            </Box>
          </Grid>

          <Grid size={{ xs: 6, sm: 3 }}>
            <Box
              sx={{
                p: 1.25,
                borderRadius: 2,
                bgcolor: theme.m3.surfaceContainerLow,
                border: `1px solid ${theme.m3.outlineVariant}`,
              }}
            >
              <Typography variant="caption" color="text.secondary">
                {t('netload.pingUnderLoad')}
              </Typography>
              <Typography variant="h5" sx={{ fontWeight: 800, fontFamily: theme.m3.monoFont }}>
                {nlState?.ping_ms != null ? `${nlState.ping_ms.toFixed(1)}` : '—'}
                <Typography component="span" variant="caption" color="text.secondary" sx={{ ml: 0.5 }}>
                  ms
                </Typography>
              </Typography>
              <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                {t('netload.jitterShort')} {nlState?.jitter_ms != null ? `${nlState.jitter_ms.toFixed(1)} ms` : '—'} ·{' '}
                {t('netload.lossShort')} {(nlState?.packet_loss_pct ?? 0).toFixed(0)}%
              </Typography>
            </Box>
          </Grid>
        </Grid>

        {/* Live 60s Throughput Curve (hydrated directly from router state.json) */}
        <Box sx={{ height: 150, width: '100%' }}>
          {history.length > 0 ? (
            <Line data={chartData} options={chartOptions} />
          ) : (
            <Box
              sx={{
                height: '100%',
                display: 'flex',
                alignItems: 'center',
                justifyContent: 'center',
                borderRadius: 2,
                border: `1px dashed ${theme.m3.outlineVariant}`,
                color: 'text.secondary',
              }}
            >
              <Typography variant="caption">{t('netload.emptyChart')}</Typography>
            </Box>
          )}
        </Box>

        {/* Footer metadata */}
        <Stack direction="row" spacing={1} justifyContent="space-between" flexWrap="wrap" useFlexGap>
          <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
            {t('netload.targetFooter')}: {nlState?.server_label || 'São Paulo (BR)'}
            {nlState?.server_ip ? ` (${nlState.server_ip})` : ''}
            {effectiveIface ? ` · ${effectiveIface}` : ''}
          </Typography>
          <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
            {nlState?.run_id ? `${t('netload.instanceFooter')} ${nlState.run_id}` : t('netload.noInstance')}
            {nlState?.errors ? ` · ${t('netload.errorsShort')} ${nlState.errors}` : ''}
          </Typography>
        </Stack>
      </CardContent>
    </Card>
  );
};
