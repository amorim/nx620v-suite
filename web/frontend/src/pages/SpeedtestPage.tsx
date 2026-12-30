import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Autocomplete,
  Box,
  Button,
  Card,
  CardContent,
  CardHeader,
  Checkbox,
  Chip,
  CircularProgress,
  Collapse,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  FormControl,
  FormControlLabel,
  Grid2 as Grid,
  IconButton,
  InputLabel,
  LinearProgress,
  Link,
  MenuItem,
  Select,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Tooltip,
  Typography,
  useTheme,
} from '@mui/material';
import SpeedRoundedIcon from '@mui/icons-material/SpeedRounded';
import CellTowerRoundedIcon from '@mui/icons-material/CellTowerRounded';
import WifiRoundedIcon from '@mui/icons-material/WifiRounded';
import SettingsEthernetRoundedIcon from '@mui/icons-material/SettingsEthernetRounded';
import PlayArrowRoundedIcon from '@mui/icons-material/PlayArrowRounded';
import StopRoundedIcon from '@mui/icons-material/StopRounded';
import RefreshRoundedIcon from '@mui/icons-material/RefreshRounded';
import CloudDownloadRoundedIcon from '@mui/icons-material/CloudDownloadRounded';
import DeleteOutlineRoundedIcon from '@mui/icons-material/DeleteOutlineRounded';
import OpenInNewRoundedIcon from '@mui/icons-material/OpenInNewRounded';
import FileDownloadRoundedIcon from '@mui/icons-material/FileDownloadRounded';
import EditRoundedIcon from '@mui/icons-material/EditRounded';
import SyncRoundedIcon from '@mui/icons-material/SyncRounded';
import BoltRoundedIcon from '@mui/icons-material/BoltRounded';
import KeyboardArrowDownRoundedIcon from '@mui/icons-material/KeyboardArrowDownRounded';
import KeyboardArrowUpRoundedIcon from '@mui/icons-material/KeyboardArrowUpRounded';
import ThermostatRoundedIcon from '@mui/icons-material/ThermostatRounded';
import GraphicEqRoundedIcon from '@mui/icons-material/GraphicEqRounded';
import {
  Chart as ChartJS,
  CategoryScale,
  LinearScale,
  PointElement,
  LineElement,
  Filler,
  Legend,
  Tooltip as ChartTooltip,
} from 'chart.js';
import { Line } from 'react-chartjs-2';
import { useTranslation } from 'react-i18next';
import { apiFetch, getUiPin } from '../api/client';
import { useApp } from '../context/AppContext';
import {
  ModulationDistributionChips,
  ModulationRankChart,
  RankDistributionBars,
} from '../components/RfModulationWidgets';
import { NetloadCard } from '../components/NetloadCard';
import { HelpBadge } from '../components/HelpTip';
import type {
  ModDistribution,
  OoklaServerItem,
  RankDistribution,
  RfTimelineSample,
  SpeedtestActiveState,
  SpeedtestCurvePoint,
  SpeedtestRunRecord,
  SpeedtestStatusData,
  ThermalProfile,
} from '../types/api';
import { fmtBytes } from '../utils/format';

ChartJS.register(CategoryScale, LinearScale, PointElement, LineElement, Filler, Legend, ChartTooltip);

interface LiveView {
  phase: string;
  pingMs: number | null;
  jitterMs: number | null;
  dlMbps: number | null;
  ulMbps: number | null;
  dlLatencyIqm: number | null;
  ulLatencyIqm: number | null;
  dlBytes: number;
  ulBytes: number;
  progress: number;
  dlCurve: SpeedtestCurvePoint[];
  ulCurve: SpeedtestCurvePoint[];
  rfTimeline: RfTimelineSample[];
  rankDist: RankDistribution | null;
  dlModDist: ModDistribution | null;
  ulModDist: ModDistribution | null;
  serverLabel: string;
  isp: string;
  iface: string;
  error: string;
  savedRun: SpeedtestRunRecord | null;
}

const EMPTY_LIVE: LiveView = {
  phase: '',
  pingMs: null,
  jitterMs: null,
  dlMbps: null,
  ulMbps: null,
  dlLatencyIqm: null,
  ulLatencyIqm: null,
  dlBytes: 0,
  ulBytes: 0,
  progress: 0,
  dlCurve: [],
  ulCurve: [],
  rfTimeline: [],
  rankDist: null,
  dlModDist: null,
  ulModDist: null,
  serverLabel: '',
  isp: '',
  iface: '',
  error: '',
  savedRun: null,
};

function fmtNum(v: number | null | undefined, digits = 1): string {
  if (v === null || v === undefined || Number.isNaN(v)) return '—';
  return Number(v).toFixed(digits);
}

function fmtDateTime(ts: number): string {
  try {
    return new Date(ts * 1000).toLocaleString(undefined, {
      day: '2-digit',
      month: '2-digit',
      hour: '2-digit',
      minute: '2-digit',
      second: '2-digit',
    });
  } catch {
    return String(ts);
  }
}

const CurveChart: React.FC<{
  dlCurve: SpeedtestCurvePoint[];
  ulCurve: SpeedtestCurvePoint[];
  dlLabel: string;
  ulLabel: string;
  useInstant?: boolean;
  height?: number;
}> = ({ dlCurve, ulCurve, dlLabel, ulLabel, useInstant = false, height = 185 }) => {
  const theme = useTheme();
  const maxLen = Math.max(dlCurve.length, ulCurve.length, 2);

  const data = useMemo(() => {
    const labels = Array.from({ length: maxLen }, (_, idx) => {
      const pt = dlCurve[idx] || ulCurve[idx];
      if (pt && typeof pt.elapsed_ms === 'number') {
        return `${(pt.elapsed_ms / 1000).toFixed(1)}s`;
      }
      return `${idx + 1}`;
    });
    const dlVals = dlCurve.map((p) => (useInstant && p.instant_mbps != null ? p.instant_mbps : p.mbps));
    const ulVals = ulCurve.map((p) => (useInstant && p.instant_mbps != null ? p.instant_mbps : p.mbps));
    return {
      labels,
      datasets: [
        {
          label: dlLabel,
          data: dlVals,
          borderColor: theme.palette.primary.main,
          backgroundColor: `${theme.palette.primary.main}22`,
          fill: true,
          tension: 0.28,
          pointRadius: 0,
          borderWidth: 2,
        },
        {
          label: ulLabel,
          data: ulVals,
          borderColor: theme.palette.secondary.main,
          backgroundColor: `${theme.palette.secondary.main}1f`,
          fill: true,
          tension: 0.28,
          pointRadius: 0,
          borderWidth: 2,
        },
      ],
    };
  }, [dlCurve, ulCurve, maxLen, dlLabel, ulLabel, useInstant, theme.palette.primary.main, theme.palette.secondary.main]);

  const options = useMemo(
    () => ({
      responsive: true,
      maintainAspectRatio: false,
      animation: { duration: 0 },
      interaction: { mode: 'index' as const, intersect: false },
      plugins: {
        legend: {
          display: true,
          position: 'top' as const,
          labels: { color: theme.palette.text.secondary, boxWidth: 12, font: { size: 11 } },
        },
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
    <Box sx={{ height, width: '100%' }}>
      <Line data={data} options={options} />
    </Box>
  );
};

const ThermalRfChart: React.FC<{
  timeline: RfTimelineSample[];
  kind: 'wan' | 'lan';
  height?: number;
}> = ({ timeline, kind, height = 180 }) => {
  const theme = useTheme();
  const labels = useMemo(() => timeline.map((s) => `${s.t_s.toFixed(0)}s`), [timeline]);

  const data = useMemo(() => {
    const datasets: any[] = [
      {
        label: 'SoC (°C)',
        data: timeline.map((s) => s.soc_temp ?? null),
        borderColor: theme.palette.warning.main,
        tension: 0.25,
        pointRadius: timeline.length <= 16 ? 2 : 0,
        borderWidth: 2,
        spanGaps: true,
        yAxisID: 'y',
      },
    ];
    if (kind === 'wan') {
      datasets.push(
        {
          label: 'PA (°C)',
          data: timeline.map((s) => s.pa_temp ?? null),
          borderColor: theme.palette.error.main,
          tension: 0.25,
          pointRadius: timeline.length <= 16 ? 2 : 0,
          borderWidth: 1.75,
          borderDash: [4, 3],
          spanGaps: true,
          yAxisID: 'y',
        },
        {
          label: 'SINR (dB)',
          data: timeline.map((s) => s.sinr ?? null),
          borderColor: theme.palette.success.main,
          tension: 0.25,
          pointRadius: timeline.length <= 16 ? 2 : 0,
          borderWidth: 1.75,
          spanGaps: true,
          yAxisID: 'y1',
        },
        {
          label: 'RSRP (dBm)',
          data: timeline.map((s) => s.rsrp ?? null),
          borderColor: theme.palette.info.main,
          tension: 0.25,
          pointRadius: 0,
          borderWidth: 1.5,
          borderDash: [2, 2],
          spanGaps: true,
          yAxisID: 'y2',
        }
      );
    } else {
      datasets.push({
        label: 'Wi-Fi (°C)',
        data: timeline.map((s) => s.wifi_temp ?? null),
        borderColor: theme.palette.info.main,
        tension: 0.25,
        pointRadius: 2.5,
        borderWidth: 2,
        spanGaps: true,
        yAxisID: 'y',
      });
    }
    return { labels, datasets };
  }, [timeline, kind, labels, theme.palette.warning.main, theme.palette.error.main, theme.palette.success.main, theme.palette.info.main]);

  const options = useMemo(
    () => ({
      responsive: true,
      maintainAspectRatio: false,
      animation: { duration: 0 },
      interaction: { mode: 'index' as const, intersect: false },
      plugins: {
        legend: {
          display: true,
          position: 'top' as const,
          labels: { color: theme.palette.text.secondary, boxWidth: 10, font: { size: 10 } },
        },
      },
      scales: {
        x: {
          ticks: { color: theme.palette.text.secondary, maxTicksLimit: 8, font: { size: 10 } },
          grid: { color: `${theme.palette.divider}44` },
        },
        y: {
          ticks: { color: theme.palette.warning.main, font: { size: 10 } },
          grid: { color: `${theme.palette.divider}55` },
          title: { display: true, text: '°C', color: theme.palette.warning.main, font: { size: 10 } },
        },
        y1: {
          position: 'right' as const,
          display: kind === 'wan',
          ticks: { color: theme.palette.success.main, font: { size: 10 } },
          grid: { display: false },
          title: { display: kind === 'wan', text: 'SINR dB', color: theme.palette.success.main, font: { size: 10 } },
        },
        y2: {
          position: 'right' as const,
          display: false,
        },
      },
    }),
    [kind, theme.palette.text.secondary, theme.palette.divider, theme.palette.warning.main, theme.palette.success.main]
  );

  return (
    <Box sx={{ height, width: '100%' }}>
      <Line data={data} options={options} />
    </Box>
  );
};

const RunExpandedDetails: React.FC<{ run: SpeedtestRunRecord }> = ({ run }) => {
  const { t } = useTranslation();
  const theme = useTheme();
  const res = run.result || {};
  const dlCurve: SpeedtestCurvePoint[] = Array.isArray(res?.download?.curve) ? res.download.curve : [];
  const ulCurve: SpeedtestCurvePoint[] = Array.isArray(res?.upload?.curve) ? res.upload.curve : [];
  const rfTimeline: RfTimelineSample[] = Array.isArray(res?.rf_timeline) ? res.rf_timeline : [];
  const rankDist: RankDistribution | null = res?.rank_distribution || null;
  const dlModDist: ModDistribution | null = res?.dl_mod_distribution || null;
  const ulModDist: ModDistribution | null = res?.ul_mod_distribution || null;
  const thermal: ThermalProfile | null = res?.thermal_profile || null;
  const rfSnap = res?.rf_snapshot || {};

  const timelineLabels = useMemo(() => rfTimeline.map((s) => `${s.t_s.toFixed(0)}s`), [rfTimeline]);
  const timelineDlMod = useMemo(() => rfTimeline.map((s) => s.dl_mod ?? null), [rfTimeline]);
  const timelineUlMod = useMemo(() => rfTimeline.map((s) => s.ul_mod ?? null), [rfTimeline]);
  const timelineRi = useMemo(() => rfTimeline.map((s) => s.ri ?? null), [rfTimeline]);
  const timelineDlMcs = useMemo(() => rfTimeline.map((s) => s.dl_mcs ?? null), [rfTimeline]);
  const timelineUlMcs = useMemo(() => rfTimeline.map((s) => s.ul_mcs ?? null), [rfTimeline]);

  return (
    <Box
      sx={{
        p: 2,
        bgcolor: theme.m3.surfaceContainerLow,
        borderTop: `1px solid ${theme.m3.outlineVariant}`,
      }}
    >
      {/* Top summary strip: Thermal + RF/Wi-Fi metrics */}
      <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap sx={{ mb: 1.75 }}>
        {thermal?.start_soc != null && (
          <Chip
            size="small"
            icon={<ThermostatRoundedIcon />}
            color="warning"
            variant="outlined"
            label={`SoC ${thermal.start_soc}° → ${thermal.peak_soc ?? thermal.start_soc}° → ${thermal.end_soc ?? thermal.start_soc}°C`}
            sx={{ fontFamily: theme.m3.monoFont }}
          />
        )}
        {thermal?.peak_pa != null && (
          <Chip
            size="small"
            icon={<ThermostatRoundedIcon />}
            color="error"
            variant="outlined"
            label={`PA ${thermal.start_pa ?? '—'}° → ${thermal.peak_pa}° → ${thermal.end_pa ?? '—'}°C`}
            sx={{ fontFamily: theme.m3.monoFont }}
          />
        )}
        {thermal?.peak_wifi != null && (
          <Chip
            size="small"
            icon={<ThermostatRoundedIcon />}
            color="info"
            variant="outlined"
            label={`Wi-Fi peak ${thermal.peak_wifi}°C`}
            sx={{ fontFamily: theme.m3.monoFont }}
          />
        )}
        {thermal?.peak_overall != null && (
          <Chip
            size="small"
            variant="outlined"
            label={`Peak ${thermal.peak_overall}°C`}
            sx={{ fontFamily: theme.m3.monoFont }}
          />
        )}
        {run.kind === 'wan' && (
          <>
            {rfSnap.rat && <Chip size="small" color="primary" variant="outlined" label={`${rfSnap.rat} ${rfSnap.ca_combo || rfSnap.band || ''}`} />}
            {rfSnap.pci != null && <Chip size="small" variant="outlined" label={`PCI ${rfSnap.pci}${rfSnap.arfcn ? ` · ARFCN ${rfSnap.arfcn}` : ''}`} sx={{ fontFamily: theme.m3.monoFont }} />}
            {rfSnap.rsrp != null && <Chip size="small" variant="outlined" label={`RSRP ${rfSnap.rsrp} dBm · SINR ${rfSnap.sinr ?? '—'} dB`} sx={{ fontFamily: theme.m3.monoFont }} />}
            {rfSnap.cqi != null && <Chip size="small" variant="outlined" label={`CQI ${rfSnap.cqi}`} sx={{ fontFamily: theme.m3.monoFont }} />}
            {run.dl_latency_ms != null && (
              <Chip size="small" variant="outlined" label={`DL lat ${run.dl_latency_ms} ms · UL lat ${run.ul_latency_ms ?? '—'} ms`} sx={{ fontFamily: theme.m3.monoFont }} />
            )}
            {run.packet_loss != null && (
              <Chip size="small" variant="outlined" label={`${t('speedtest.packetLoss')} ${run.packet_loss}%`} sx={{ fontFamily: theme.m3.monoFont }} />
            )}
            {rfSnap.cpu_busy_pct != null && (
              <Chip size="small" variant="outlined" label={`CPU ${rfSnap.cpu_busy_pct}%`} sx={{ fontFamily: theme.m3.monoFont }} />
            )}
            {rfSnap.fan_rpm != null && (
              <Chip size="small" variant="outlined" label={`Fan ${rfSnap.fan_rpm} RPM`} sx={{ fontFamily: theme.m3.monoFont }} />
            )}
            {res?.download?.bytes ? (
              <Chip size="small" variant="outlined" label={`DL ${fmtBytes(res.download.bytes)} · UL ${fmtBytes(res?.upload?.bytes || 0)}`} sx={{ fontFamily: theme.m3.monoFont }} />
            ) : null}
          </>
        )}
        {run.kind === 'lan' && (
          <>
            <Chip size="small" color="secondary" variant="outlined" label={`${run.iface} · ${res.streams ?? '—'}× TCP · ${res.duration_secs ?? '—'}s`} sx={{ fontFamily: theme.m3.monoFont }} />
            {res?.ping && (
              <Chip
                size="small"
                variant="outlined"
                label={`Ping min ${res.ping.min_ms} / med ${res.ping.median_ms} / max ${res.ping.max_ms} ms`}
                sx={{ fontFamily: theme.m3.monoFont }}
              />
            )}
            {res?.download?.delta_tx_per_pct != null && (
              <Chip size="small" variant="outlined" label={`TX PER ${res.download.delta_tx_per_pct}% · ${res.download.bytes_per_mpdu ?? '—'} B/MPDU`} sx={{ fontFamily: theme.m3.monoFont }} />
            )}
            {res?.upload?.delta_rx_per_pct != null && (
              <Chip size="small" variant="outlined" label={`RX PER ${res.upload.delta_rx_per_pct}%`} sx={{ fontFamily: theme.m3.monoFont }} />
            )}
            {(res?.download?.cpu_busy_pct != null || res?.upload?.cpu_busy_pct != null) && (
              <Chip size="small" variant="outlined" label={`CPU DL ${res?.download?.cpu_busy_pct ?? '—'}% / UL ${res?.upload?.cpu_busy_pct ?? '—'}%`} sx={{ fontFamily: theme.m3.monoFont }} />
            )}
          </>
        )}
      </Stack>

      <Grid container spacing={2}>
        {/* 1. Throughput Curve */}
        <Grid size={{ xs: 12, lg: 6 }}>
          <Box
            sx={{
              p: 1.5,
              borderRadius: 2,
              bgcolor: theme.m3.surfaceContainer,
              border: `1px solid ${theme.m3.outlineVariant}`,
              height: '100%',
            }}
          >
            <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 700 }} display="block" mb={0.75}>
              {t('speedtest.throughputCurve')}
            </Typography>
            {dlCurve.length > 0 || ulCurve.length > 0 ? (
              <CurveChart
                dlCurve={dlCurve}
                ulCurve={ulCurve}
                dlLabel={t('speedtest.download')}
                ulLabel={t('speedtest.upload')}
                useInstant={run.kind === 'lan'}
                height={180}
              />
            ) : (
              <Typography variant="caption" color="text.secondary">
                —
              </Typography>
            )}
          </Box>
        </Grid>

        {/* 2. RF & Thermal Timeline Chart */}
        <Grid size={{ xs: 12, lg: 6 }}>
          <Box
            sx={{
              p: 1.5,
              borderRadius: 2,
              bgcolor: theme.m3.surfaceContainer,
              border: `1px solid ${theme.m3.outlineVariant}`,
              height: '100%',
            }}
          >
            <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 700 }} display="block" mb={0.75}>
              {t('speedtest.rfThermalProfile')}
            </Typography>
            {rfTimeline.length >= 2 ? (
              <ThermalRfChart timeline={rfTimeline} kind={run.kind} height={180} />
            ) : (
              <Typography variant="caption" color="text.secondary">
                {t('speedtest.noTimelineData')}
              </Typography>
            )}
          </Box>
        </Grid>

        {/* 3. WAN-only: Rank Index % + Modulation Shift */}
        {run.kind === 'wan' && (rankDist?.samples || rfTimeline.length >= 2) ? (
          <>
            <Grid size={{ xs: 12, lg: 5 }}>
              <Box
                sx={{
                  p: 1.5,
                  borderRadius: 2,
                  bgcolor: theme.m3.surfaceContainer,
                  border: `1px solid ${theme.m3.outlineVariant}`,
                  height: '100%',
                }}
              >
                <Stack spacing={1.25}>
                  <RankDistributionBars dist={rankDist} title={t('speedtest.rankDist')} />
                  <Stack spacing={0.5}>
                    <ModulationDistributionChips label="DL Mod" dist={dlModDist} />
                    <ModulationDistributionChips label="UL Mod" dist={ulModDist} />
                  </Stack>
                </Stack>
              </Box>
            </Grid>
            <Grid size={{ xs: 12, lg: 7 }}>
              <Box
                sx={{
                  p: 1.5,
                  borderRadius: 2,
                  bgcolor: theme.m3.surfaceContainer,
                  border: `1px solid ${theme.m3.outlineVariant}`,
                  height: '100%',
                }}
              >
                <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 700 }} display="block" mb={0.75}>
                  {t('speedtest.modShift')}
                </Typography>
                <ModulationRankChart
                  labels={timelineLabels}
                  dlMod={timelineDlMod}
                  ulMod={timelineUlMod}
                  ri={timelineRi}
                  dlMcs={timelineDlMcs}
                  ulMcs={timelineUlMcs}
                  height={175}
                />
              </Box>
            </Grid>
          </>
        ) : null}

        {/* 4. LAN-only: Midpoint STA client info */}
        {run.kind === 'lan' && Array.isArray(res?.sta_clients) && res.sta_clients.length > 0 && (
          <Grid size={12}>
            <Box
              sx={{
                p: 1.5,
                borderRadius: 2,
                bgcolor: theme.m3.surfaceContainer,
                border: `1px solid ${theme.m3.outlineVariant}`,
              }}
            >
              <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 700 }} display="block" mb={0.5}>
                {t('speedtest.staMidpoint')}
              </Typography>
              {res.sta_clients.map((c: any, idx: number) => (
                <Typography key={idx} variant="caption" display="block" sx={{ fontFamily: theme.m3.monoFont }}>
                  {c.mac} · {c.phy_mode} · BW {c.tx_bw}/{c.rx_bw} · MCS {c.tx_mcs}/{c.rx_mcs} · PHY {c.tx_phy_mbps}/{c.rx_phy_mbps} Mbps · RSSI {c.rssi_chains}
                </Typography>
              ))}
            </Box>
          </Grid>
        )}
      </Grid>
    </Box>
  );
};

export const SpeedtestPage: React.FC = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const { telemetry, notify, confirmDanger } = useApp();

  const autoServerOption = useMemo<OoklaServerItem>(
    () => ({
      id: 0,
      name: t('speedtest.serverAuto'),
      location: '',
      country: '',
      source: 'nearby',
    }),
    [t]
  );

  const [status, setStatus] = useState<SpeedtestStatusData | null>(null);
  const [installing, setInstalling] = useState(false);
  const [syncingCsv, setSyncingCsv] = useState(false);

  // Active run kind tracking
  const [runningKind, setRunningKind] = useState<'wan' | 'lan' | null>(null);

  // WAN controls & live state
  const [servers, setServers] = useState<OoklaServerItem[]>([]);
  const [serversLoading, setServersLoading] = useState(false);
  const [serverQuery, setServerQuery] = useState('');
  const [selectedServer, setSelectedServer] = useState<OoklaServerItem | null>(null);
  const [wanNote, setWanNote] = useState('');
  const [wanLive, setWanLive] = useState<LiveView>(EMPTY_LIVE);

  // LAN controls & live state (interface auto-detected by backend)
  const [lanMode, setLanMode] = useState<'both' | 'dl' | 'ul'>('both');
  const [lanSecs, setLanSecs] = useState<number>(8);
  const [lanStreams, setLanStreams] = useState<number>(8);
  const [lanNote, setLanNote] = useState('');
  const [lanLive, setLanLive] = useState<LiveView>(EMPTY_LIVE);

  // History state
  const [historyFilter, setHistoryFilter] = useState<'all' | 'wan' | 'lan'>('all');
  const [historyRuns, setHistoryRuns] = useState<SpeedtestRunRecord[]>([]);
  const [expandedIds, setExpandedIds] = useState<Record<number, boolean>>({});
  const [noteDialog, setNoteDialog] = useState<{ id: number; note: string } | null>(null);

  const searchTimerRef = useRef<number | null>(null);
  const loadHistoryRef = useRef<() => Promise<void>>(async () => {});
  const lanAbortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    return () => {
      lanAbortRef.current?.abort();
    };
  }, []);

  // Keep Automático ALWAYS as the 1st option in the Autocomplete list
  const serverOptions = useMemo(() => {
    const out: OoklaServerItem[] = [autoServerOption];
    if (selectedServer && selectedServer.id > 0 && !servers.some((s) => s.id === selectedServer.id)) {
      out.push(selectedServer);
    }
    for (const s of servers) {
      if (s.id > 0) out.push(s);
    }
    return out;
  }, [autoServerOption, selectedServer, servers]);

  const effectiveServerValue = useMemo<OoklaServerItem>(() => {
    if (selectedServer && selectedServer.id > 0) return selectedServer;
    return autoServerOption;
  }, [selectedServer, autoServerOption]);

  const loadHistory = useCallback(
    async (filterVal: 'all' | 'wan' | 'lan' = historyFilter) => {
      try {
        const qs = filterVal === 'all' ? '' : `?kind=${filterVal}`;
        const res = await apiFetch<{ runs: SpeedtestRunRecord[] }>(`/api/speedtest/history${qs}`);
        setHistoryRuns(res.runs || []);
      } catch (e) {
        notify((e as Error).message, 'error');
      }
    },
    [historyFilter, notify]
  );
  loadHistoryRef.current = () => loadHistory(historyFilter);

  const loadStatus = useCallback(async () => {
    try {
      const st = await apiFetch<SpeedtestStatusData>('/api/speedtest/status');
      setStatus(st);
      if (st.last_server && st.last_server.id > 0) {
        setSelectedServer(st.last_server);
      } else {
        setSelectedServer(null);
      }
      if (st.running && st.active) {
        setRunningKind(st.active.kind);
      } else {
        setRunningKind(null);
      }
      return st;
    } catch (e) {
      notify((e as Error).message, 'error');
      return null;
    }
  }, [notify]);

  const fetchServers = useCallback(
    async (q = '', refresh = false) => {
      setServersLoading(true);
      try {
        const params = new URLSearchParams();
        if (q.trim()) params.set('q', q.trim());
        if (refresh) params.set('refresh', 'true');
        params.set('limit', '40');
        const res = await apiFetch<{ servers: OoklaServerItem[]; catalog_count?: number }>(
          `/api/speedtest/servers?${params.toString()}`
        );
        setServers(res.servers || []);
        if (typeof res.catalog_count === 'number') {
          setStatus((prev) => (prev ? { ...prev, csv_catalog_count: res.catalog_count! } : prev));
        }
      } catch (e) {
        notify((e as Error).message, 'error');
      } finally {
        setServersLoading(false);
      }
    },
    [notify]
  );

  // Initial load
  useEffect(() => {
    let alive = true;
    (async () => {
      const st = await loadStatus();
      if (!alive) return;
      await loadHistory('all');
      if (st?.installed && st?.eula_accepted) {
        fetchServers('', false);
      }
    })();
    return () => {
      alive = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  // Reload history when filter changes
  useEffect(() => {
    loadHistory(historyFilter);
  }, [historyFilter, loadHistory]);

  // Debounced server autocomplete search
  useEffect(() => {
    if (!status?.installed || !status?.eula_accepted) return;
    if (searchTimerRef.current) window.clearTimeout(searchTimerRef.current);
    searchTimerRef.current = window.setTimeout(() => {
      fetchServers(serverQuery, false);
    }, 280);
    return () => {
      if (searchTimerRef.current) window.clearTimeout(searchTimerRef.current);
    };
  }, [serverQuery, status?.installed, status?.eula_accepted, fetchServers]);

  const handleSelectServer = async (val: OoklaServerItem | null) => {
    const chosen = val && val.id > 0 ? val : null;
    setSelectedServer(chosen);
    setServerQuery('');
    try {
      await apiFetch('/api/speedtest/server-pref', {
        method: 'POST',
        body: JSON.stringify({ server: chosen }),
      });
    } catch {
      // ignore transient preference save failure
    }
  };

  // Hydrate live view from active snapshot
  const applySnapshot = useCallback((snap: SpeedtestActiveState) => {
    const setter = snap.kind === 'wan' ? setWanLive : setLanLive;
    const dlLast = snap.dl_curve[snap.dl_curve.length - 1];
    const ulLast = snap.ul_curve[snap.ul_curve.length - 1];
    const srv = snap.meta?.server || {};
    const srvLabel = srv.name ? `${srv.name}${srv.location ? ` (${srv.location})` : ''}` : '';
    const savedRes = snap.saved_run?.result || {};
    setter({
      phase: snap.phase || '',
      pingMs: snap.ping?.latency_ms ?? null,
      jitterMs: snap.ping?.jitter_ms ?? null,
      dlMbps: dlLast?.mbps ?? snap.saved_run?.dl_mbps ?? null,
      ulMbps: ulLast?.mbps ?? snap.saved_run?.ul_mbps ?? null,
      dlLatencyIqm: dlLast?.latency_iqm ?? snap.saved_run?.dl_latency_ms ?? null,
      ulLatencyIqm: ulLast?.latency_iqm ?? snap.saved_run?.ul_latency_ms ?? null,
      dlBytes: 0,
      ulBytes: 0,
      progress: snap.status === 'done' ? 1 : dlLast?.progress ?? ulLast?.progress ?? 0,
      dlCurve: snap.dl_curve || [],
      ulCurve: snap.ul_curve || [],
      rfTimeline: snap.rf_timeline || savedRes.rf_timeline || [],
      rankDist: snap.rank_distribution || savedRes.rank_distribution || null,
      dlModDist: snap.dl_mod_distribution || savedRes.dl_mod_distribution || null,
      ulModDist: snap.ul_mod_distribution || savedRes.ul_mod_distribution || null,
      serverLabel: srvLabel,
      isp: snap.meta?.isp || '',
      iface: snap.meta?.iface || '',
      error: snap.error || '',
      savedRun: snap.saved_run || null,
    });
    setRunningKind(snap.status === 'running' ? snap.kind : null);
  }, []);

  // SSE stream subscription
  const uiPin = getUiPin();
  useEffect(() => {
    const url = uiPin ? `/api/speedtest/stream?pin=${encodeURIComponent(uiPin)}` : '/api/speedtest/stream';
    const es = new EventSource(url);

    es.onmessage = (msg) => {
      if (!msg.data) return;
      let ev: any;
      try {
        ev = JSON.parse(msg.data);
      } catch {
        return;
      }

      if (ev.type === 'snapshot' && ev.state) {
        applySnapshot(ev.state);
        return;
      }

      const kind: 'wan' | 'lan' | undefined = ev.kind;
      if (!kind) return;
      const setter = kind === 'wan' ? setWanLive : setLanLive;

      if (ev.type === 'run_started') {
        setRunningKind(kind);
        setter({ ...EMPTY_LIVE, phase: 'preparing' });
      } else if (ev.type === 'phase') {
        setter((prev) => ({
          ...prev,
          phase: ev.phase || prev.phase,
          iface: ev.iface || prev.iface,
        }));
      } else if (ev.type === 'start') {
        const srv = ev.server || {};
        const srvLabel = srv.name
          ? `${srv.name}${srv.location ? ` · ${srv.location}` : ''}${srv.id ? ` (#${srv.id})` : ''}`
          : '';
        setter((prev) => ({
          ...prev,
          phase: 'ping',
          isp: ev.isp || prev.isp,
          iface: ev.interface || prev.iface,
          serverLabel: srvLabel || prev.serverLabel,
        }));
      } else if (ev.type === 'ping') {
        setter((prev) => ({
          ...prev,
          phase: 'ping',
          pingMs: ev.latency_ms ?? prev.pingMs,
          jitterMs: ev.jitter_ms ?? prev.jitterMs,
          progress: ev.progress ?? prev.progress,
        }));
      } else if (ev.type === 'download') {
        setter((prev) => ({
          ...prev,
          phase: 'download',
          dlMbps: ev.mbps ?? prev.dlMbps,
          dlBytes: ev.bytes ?? prev.dlBytes,
          dlLatencyIqm: ev.latency_iqm ?? prev.dlLatencyIqm,
          progress: ev.progress ?? prev.progress,
          dlCurve: [
            ...prev.dlCurve,
            {
              mbps: ev.mbps ?? 0,
              instant_mbps: ev.instant_mbps,
              elapsed_ms: ev.elapsed_ms ?? prev.dlCurve.length * 250,
              progress: ev.progress,
              latency_iqm: ev.latency_iqm,
            },
          ],
        }));
      } else if (ev.type === 'upload') {
        setter((prev) => ({
          ...prev,
          phase: 'upload',
          ulMbps: ev.mbps ?? prev.ulMbps,
          ulBytes: ev.bytes ?? prev.ulBytes,
          ulLatencyIqm: ev.latency_iqm ?? prev.ulLatencyIqm,
          progress: ev.progress ?? prev.progress,
          ulCurve: [
            ...prev.ulCurve,
            {
              mbps: ev.mbps ?? 0,
              instant_mbps: ev.instant_mbps,
              elapsed_ms: ev.elapsed_ms ?? prev.ulCurve.length * 250,
              progress: ev.progress,
              latency_iqm: ev.latency_iqm,
            },
          ],
        }));
      } else if (ev.type === 'rf_sample') {
        setter((prev) => ({
          ...prev,
          rfTimeline: ev.sample ? [...prev.rfTimeline, ev.sample] : prev.rfTimeline,
          rankDist: ev.rank_distribution ?? prev.rankDist,
          dlModDist: ev.dl_mod_distribution ?? prev.dlModDist,
          ulModDist: ev.ul_mod_distribution ?? prev.ulModDist,
        }));
      } else if (ev.type === 'done') {
        const saved: SpeedtestRunRecord | null = ev.saved_run || null;
        const sRes = saved?.result || {};
        setRunningKind(null);
        setter((prev) => ({
          ...prev,
          phase: 'done',
          progress: 1,
          pingMs: saved?.ping_ms ?? prev.pingMs,
          jitterMs: saved?.jitter_ms ?? prev.jitterMs,
          dlMbps: saved?.dl_mbps ?? prev.dlMbps,
          ulMbps: saved?.ul_mbps ?? prev.ulMbps,
          dlLatencyIqm: saved?.dl_latency_ms ?? prev.dlLatencyIqm,
          ulLatencyIqm: saved?.ul_latency_ms ?? prev.ulLatencyIqm,
          rfTimeline: Array.isArray(sRes.rf_timeline) && sRes.rf_timeline.length ? sRes.rf_timeline : prev.rfTimeline,
          rankDist: sRes.rank_distribution ?? prev.rankDist,
          dlModDist: sRes.dl_mod_distribution ?? prev.dlModDist,
          ulModDist: sRes.ul_mod_distribution ?? prev.ulModDist,
          savedRun: saved,
          error: '',
        }));
        notify(t('speedtest.runCompleted'), 'success');
        void loadHistoryRef.current();
      } else if (ev.type === 'cancelled') {
        setRunningKind(null);
        setter((prev) => ({ ...prev, phase: 'cancelled', error: '' }));
        notify(t('speedtest.runCancelled'), 'info');
      } else if (ev.type === 'error') {
        setRunningKind(null);
        setter((prev) => ({ ...prev, phase: 'error', error: ev.error || 'Error' }));
        notify(ev.error || 'Speedtest error', 'error');
      }
    };

    return () => {
      es.close();
    };
  }, [applySnapshot, notify, t, uiPin]);

  const handleToggleEula = async (checked: boolean) => {
    try {
      await apiFetch('/api/speedtest/eula', {
        method: 'POST',
        body: JSON.stringify({ accepted: checked }),
      });
      setStatus((prev) => (prev ? { ...prev, eula_accepted: checked } : prev));
      if (checked && status?.installed) {
        fetchServers('', false);
      }
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const handleInstall = async (force = false) => {
    setInstalling(true);
    try {
      const st = await apiFetch<SpeedtestStatusData>('/api/speedtest/install', {
        method: 'POST',
        body: JSON.stringify({ force }),
      });
      setStatus((prev) => ({ ...(prev || st), ...st }));
      notify(t('speedtest.installSuccess'), 'success');
      if (st.eula_accepted || status?.eula_accepted) {
        fetchServers('', true);
      }
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setInstalling(false);
    }
  };

  const handleUninstall = () => {
    confirmDanger('Remover /data/nx620v/speedtest e cacert.pem do roteador?', async () => {
      try {
        const st = await apiFetch<SpeedtestStatusData>('/api/speedtest/install', { method: 'DELETE' });
        setStatus((prev) => ({ ...(prev || st), ...st }));
        setServers([]);
        notify(t('speedtest.uninstallSuccess'), 'info');
      } catch (e) {
        notify((e as Error).message, 'error');
      }
    });
  };

  const handleSyncCsv = async () => {
    setSyncingCsv(true);
    try {
      const r = await apiFetch<{ count: number }>('/api/speedtest/servers/sync', {
        method: 'POST',
        body: JSON.stringify({ force: true }),
      });
      setStatus((prev) => (prev ? { ...prev, csv_catalog_count: r.count } : prev));
      notify(t('speedtest.catalogSynced', { count: r.count }), 'success');
      fetchServers(serverQuery, false);
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setSyncingCsv(false);
    }
  };

  const handleStartWan = async () => {
    try {
      setWanLive({ ...EMPTY_LIVE, phase: 'preparing' });
      setRunningKind('wan');
      const isSpecific = Boolean(selectedServer && selectedServer.id > 0);
      await apiFetch('/api/speedtest/wan/start', {
        method: 'POST',
        body: JSON.stringify({
          server_id: isSpecific ? selectedServer!.id : null,
          server: isSpecific ? selectedServer : null,
          iface: '',
          note: wanNote.trim(),
        }),
      });
    } catch (e) {
      setRunningKind(null);
      setWanLive((prev) => ({ ...prev, phase: 'error', error: (e as Error).message }));
      notify((e as Error).message, 'error');
    }
  };

  const runBrowserLanTest = async () => {
    lanAbortRef.current?.abort();
    const ac = new AbortController();
    lanAbortRef.current = ac;
    const { signal } = ac;
    const pin = getUiPin();
    const hdrs: Record<string, string> = pin ? { 'X-UI-Pin': pin } : {};
    const workers = Math.max(1, Math.min(lanStreams, 6));
    const durMs = Math.max(2, lanSecs) * 1000;
    const doDl = lanMode === 'both' || lanMode === 'dl';
    const doUl = lanMode === 'both' || lanMode === 'ul';
    const ifaceName = status?.detected_lan?.iface || 'auto';

    setLanLive({ ...EMPTY_LIVE, phase: 'ping', iface: ifaceName });
    setRunningKind('lan');

    try {
      // 1. Ping & jitter (1 warmup + 8 samples)
      const rtts: number[] = [];
      for (let i = 0; i < 9; i++) {
        if (signal.aborted) throw new DOMException('Aborted', 'AbortError');
        const t0 = performance.now();
        const resp = await fetch(`/api/speedtest/lan/ping?n=${i}&t=${Date.now()}`, {
          cache: 'no-store',
          headers: hdrs,
          signal,
        });
        await resp.text();
        const dt = performance.now() - t0;
        if (i > 0) rtts.push(dt);
      }
      const pingMs = Number((rtts.reduce((a, b) => a + b, 0) / Math.max(1, rtts.length)).toFixed(2));
      let jSum = 0;
      for (let i = 1; i < rtts.length; i++) jSum += Math.abs(rtts[i] - rtts[i - 1]);
      const jitterMs = Number((jSum / Math.max(1, rtts.length - 1)).toFixed(2));
      setLanLive((prev) => ({ ...prev, pingMs, jitterMs, progress: 0.08 }));

      // 2. Download phase (multi-stream streaming reader)
      let dlMbps: number | null = null;
      let dlBytes = 0;
      const dlCurve: SpeedtestCurvePoint[] = [];
      if (doDl) {
        setLanLive((prev) => ({ ...prev, phase: 'download', progress: 0.1 }));
        const startAt = performance.now();
        const endAt = startAt + durMs;
        let lastBytes = 0;
        let lastT = startAt;
        const ticker = window.setInterval(() => {
          const now = performance.now();
          const elapsed = Math.max(1, now - startAt);
          const dt = Math.max(1, now - lastT);
          const avg = Number(((dlBytes * 8) / (elapsed / 1000) / 1e6).toFixed(2));
          const inst = Number((((dlBytes - lastBytes) * 8) / (dt / 1000) / 1e6).toFixed(2));
          lastBytes = dlBytes;
          lastT = now;
          const frac = Math.min(1, elapsed / durMs);
          const pt: SpeedtestCurvePoint = { mbps: avg, instant_mbps: inst, elapsed_ms: Math.round(elapsed), progress: frac };
          dlCurve.push(pt);
          const overall = doUl ? 0.1 + frac * 0.42 : 0.1 + frac * 0.85;
          setLanLive((prev) => ({
            ...prev,
            phase: 'download',
            dlMbps: avg,
            dlBytes,
            progress: overall,
            dlCurve: [...dlCurve],
          }));
        }, 250);

        const dlWorker = async (idx: number) => {
          const workerAc = new AbortController();
          const onOuterAbort = () => workerAc.abort();
          signal.addEventListener('abort', onOuterAbort, { once: true });
          const timer = window.setTimeout(() => workerAc.abort(), Math.max(100, endAt - performance.now()));
          try {
            let seq = 0;
            while (performance.now() < endAt && !workerAc.signal.aborted) {
              const resp = await fetch(`/api/speedtest/lan/dl?mb=8&w=${idx}&s=${seq++}&t=${Date.now()}`, {
                cache: 'no-store',
                headers: hdrs,
                signal: workerAc.signal,
              });
              if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
              const reader = resp.body?.getReader();
              if (!reader) {
                const buf = await resp.arrayBuffer();
                dlBytes += buf.byteLength;
              } else {
                while (performance.now() < endAt && !workerAc.signal.aborted) {
                  const { done, value } = await reader.read();
                  if (done) break;
                  if (value) dlBytes += value.byteLength;
                }
                reader.cancel().catch(() => {});
              }
            }
          } catch (err) {
            if (!workerAc.signal.aborted && !signal.aborted) throw err;
          } finally {
            window.clearTimeout(timer);
            signal.removeEventListener('abort', onOuterAbort);
          }
        };

        try {
          await Promise.all(Array.from({ length: workers }, (_, i) => dlWorker(i)));
        } finally {
          window.clearInterval(ticker);
        }
        if (signal.aborted) throw new DOMException('Aborted', 'AbortError');
        const dlElapsedS = Math.max(0.1, (performance.now() - startAt) / 1000);
        dlMbps = Number(((dlBytes * 8) / dlElapsedS / 1e6).toFixed(2));
        setLanLive((prev) => ({ ...prev, dlMbps, dlBytes, dlCurve: [...dlCurve] }));
      }

      // 3. Upload phase (multi-stream 2 MiB binary chunks)
      let ulMbps: number | null = null;
      let ulBytes = 0;
      const ulCurve: SpeedtestCurvePoint[] = [];
      if (doUl) {
        setLanLive((prev) => ({ ...prev, phase: 'upload', progress: doDl ? 0.54 : 0.1 }));
        const chunkBytes = 2 * 1024 * 1024;
        const payload = new Uint8Array(chunkBytes);
        for (let i = 0; i < payload.length; i += 4096) {
          payload[i] = (i >> 12) & 0xff;
          payload[i + 1] = 0xa5;
        }
        const startAt = performance.now();
        const endAt = startAt + durMs;
        let lastBytes = 0;
        let lastT = startAt;
        const ticker = window.setInterval(() => {
          const now = performance.now();
          const elapsed = Math.max(1, now - startAt);
          const dt = Math.max(1, now - lastT);
          const avg = Number(((ulBytes * 8) / (elapsed / 1000) / 1e6).toFixed(2));
          const inst = Number((((ulBytes - lastBytes) * 8) / (dt / 1000) / 1e6).toFixed(2));
          lastBytes = ulBytes;
          lastT = now;
          const frac = Math.min(1, elapsed / durMs);
          const pt: SpeedtestCurvePoint = { mbps: avg, instant_mbps: inst, elapsed_ms: Math.round(elapsed), progress: frac };
          ulCurve.push(pt);
          const overall = doDl ? 0.54 + frac * 0.42 : 0.1 + frac * 0.85;
          setLanLive((prev) => ({
            ...prev,
            phase: 'upload',
            ulMbps: avg,
            ulBytes,
            progress: overall,
            ulCurve: [...ulCurve],
          }));
        }, 250);

        const ulWorker = async (idx: number) => {
          const workerAc = new AbortController();
          const onOuterAbort = () => workerAc.abort();
          signal.addEventListener('abort', onOuterAbort, { once: true });
          const timer = window.setTimeout(() => workerAc.abort(), Math.max(100, endAt - performance.now()));
          try {
            let seq = 0;
            while (performance.now() < endAt && !workerAc.signal.aborted) {
              const resp = await fetch(`/api/speedtest/lan/ul?w=${idx}&s=${seq++}&t=${Date.now()}`, {
                method: 'POST',
                cache: 'no-store',
                headers: { ...hdrs, 'Content-Type': 'application/octet-stream' },
                body: payload,
                signal: workerAc.signal,
              });
              if (!resp.ok) throw new Error(`HTTP ${resp.status}`);
              await resp.text();
              ulBytes += chunkBytes;
            }
          } catch (err) {
            if (!workerAc.signal.aborted && !signal.aborted) throw err;
          } finally {
            window.clearTimeout(timer);
            signal.removeEventListener('abort', onOuterAbort);
          }
        };

        try {
          await Promise.all(Array.from({ length: workers }, (_, i) => ulWorker(i)));
        } finally {
          window.clearInterval(ticker);
        }
        if (signal.aborted) throw new DOMException('Aborted', 'AbortError');
        const ulElapsedS = Math.max(0.1, (performance.now() - startAt) / 1000);
        ulMbps = Number(((ulBytes * 8) / ulElapsedS / 1e6).toFixed(2));
        setLanLive((prev) => ({ ...prev, ulMbps, ulBytes, ulCurve: [...ulCurve] }));
      }

      // 4. Persist result in SQLite history
      const recResp = await apiFetch<{ saved_run?: SpeedtestRunRecord }>('/api/speedtest/lan/record', {
        method: 'POST',
        body: JSON.stringify({
          iface: ifaceName,
          mode: lanMode,
          duration_secs: lanSecs,
          streams: workers,
          ping_ms: pingMs,
          jitter_ms: jitterMs,
          dl_mbps: dlMbps,
          ul_mbps: ulMbps,
          dl_bytes: dlBytes,
          ul_bytes: ulBytes,
          dl_curve: dlCurve,
          ul_curve: ulCurve,
          note: lanNote.trim(),
        }),
      });
      const saved = recResp?.saved_run || null;
      setRunningKind(null);
      setLanLive((prev) => ({
        ...prev,
        phase: 'done',
        progress: 1,
        pingMs,
        jitterMs,
        dlMbps,
        ulMbps,
        dlBytes,
        ulBytes,
        savedRun: saved,
        error: '',
      }));
      notify(t('speedtest.runCompleted'), 'success');
      void loadHistoryRef.current();
    } catch (e) {
      setRunningKind(null);
      if (signal.aborted || (e instanceof DOMException && e.name === 'AbortError')) {
        setLanLive((prev) => ({ ...prev, phase: 'cancelled', error: '' }));
        notify(t('speedtest.runCancelled'), 'info');
      } else {
        const msg = (e as Error).message || 'LAN speedtest error';
        setLanLive((prev) => ({ ...prev, phase: 'error', error: msg }));
        notify(msg, 'error');
      }
    } finally {
      if (lanAbortRef.current === ac) lanAbortRef.current = null;
    }
  };

  const handleStartLan = async () => {
    if (status?.lan_mode === 'browser') {
      await runBrowserLanTest();
      return;
    }
    try {
      setLanLive({ ...EMPTY_LIVE, phase: 'preparing' });
      setRunningKind('lan');
      const r = await apiFetch<{ detected_lan?: SpeedtestStatusData['detected_lan']; lan_mode?: string }>('/api/speedtest/lan/start', {
        method: 'POST',
        body: JSON.stringify({
          duration_secs: lanSecs,
          streams: lanStreams,
          mode: lanMode,
          iface: 'auto',
          note: lanNote.trim(),
        }),
      });
      if (r?.detected_lan) {
        setStatus((prev) => (prev ? { ...prev, detected_lan: r.detected_lan } : prev));
      }
      if (r?.lan_mode === 'browser') {
        await runBrowserLanTest();
      }
    } catch (e) {
      setRunningKind(null);
      setLanLive((prev) => ({ ...prev, phase: 'error', error: (e as Error).message }));
      notify((e as Error).message, 'error');
    }
  };

  const handleCancel = async () => {
    if (lanAbortRef.current) {
      lanAbortRef.current.abort();
      return;
    }
    try {
      await apiFetch('/api/speedtest/cancel', { method: 'POST' });
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const handleExport = (fmt: 'csv' | 'json') => {
    const params = new URLSearchParams({ format: fmt });
    if (historyFilter !== 'all') params.set('kind', historyFilter);
    const pin = getUiPin();
    if (pin) params.set('pin', pin);
    window.open(`/api/speedtest/history/export?${params.toString()}`, '_blank');
  };

  const handleClearHistory = () => {
    confirmDanger(t('speedtest.clearHistoryConfirm'), async () => {
      try {
        const qs = historyFilter === 'all' ? '' : `?kind=${historyFilter}`;
        await apiFetch(`/api/speedtest/history${qs}`, { method: 'DELETE' });
        setExpandedIds({});
        await loadHistory(historyFilter);
      } catch (e) {
        notify((e as Error).message, 'error');
      }
    });
  };

  const handleDeleteRun = async (id: number) => {
    try {
      await apiFetch(`/api/speedtest/history/${id}`, { method: 'DELETE' });
      setHistoryRuns((prev) => prev.filter((r) => r.id !== id));
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const handleSaveNote = async () => {
    if (!noteDialog) return;
    try {
      await apiFetch(`/api/speedtest/history/${noteDialog.id}`, {
        method: 'PATCH',
        body: JSON.stringify({ note: noteDialog.note }),
      });
      setHistoryRuns((prev) => prev.map((r) => (r.id === noteDialog.id ? { ...r, note: noteDialog.note } : r)));
      setNoteDialog(null);
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const toggleExpandRun = (id: number) => {
    setExpandedIds((prev) => ({ ...prev, [id]: !prev[id] }));
  };

  const phaseLabel = (p: string) => {
    switch (p) {
      case 'preparing':
        return t('speedtest.phasePreparing');
      case 'ping':
        return t('speedtest.phasePing');
      case 'download':
        return t('speedtest.phaseDownload');
      case 'upload':
        return t('speedtest.phaseUpload');
      case 'done':
        return t('speedtest.phaseDone');
      case 'cancelled':
        return t('speedtest.phaseCancelled');
      case 'error':
        return t('speedtest.phaseError');
      default:
        return '';
    }
  };

  // Live telemetry summary chips
  const serving = telemetry?.serving;
  const ca = telemetry?.ca;
  const sysM = telemetry?.system;
  const fan = telemetry?.fan;
  const wanResult = wanLive.savedRun?.result;
  const lanResult = lanLive.savedRun?.result;
  const detectedLan = status?.detected_lan;

  const canRunWan = Boolean(status?.installed && status?.eula_accepted && !runningKind && !installing);
  const canRunLan = Boolean(!runningKind);

  const wanRfLabels = useMemo(() => wanLive.rfTimeline.map((s) => `${s.t_s.toFixed(0)}s`), [wanLive.rfTimeline]);
  const wanRfDlMod = useMemo(() => wanLive.rfTimeline.map((s) => s.dl_mod ?? null), [wanLive.rfTimeline]);
  const wanRfUlMod = useMemo(() => wanLive.rfTimeline.map((s) => s.ul_mod ?? null), [wanLive.rfTimeline]);
  const wanRfRi = useMemo(() => wanLive.rfTimeline.map((s) => s.ri ?? null), [wanLive.rfTimeline]);
  const wanRfDlMcs = useMemo(() => wanLive.rfTimeline.map((s) => s.dl_mcs ?? null), [wanLive.rfTimeline]);
  const wanRfUlMcs = useMemo(() => wanLive.rfTimeline.map((s) => s.ul_mcs ?? null), [wanLive.rfTimeline]);

  return (
    <Stack spacing={2}>
      {/* Header & Live Hardware/RF Context */}
      <Card variant="outlined">
        <CardContent sx={{ py: 1.5, '&:last-child': { pb: 1.5 } }}>
          <Stack direction={{ xs: 'column', md: 'row' }} justifyContent="space-between" alignItems={{ md: 'center' }} spacing={1.25}>
            <Box>
              <Stack direction="row" spacing={1} alignItems="center">
                <SpeedRoundedIcon color="primary" />
                <Typography variant="h6" sx={{ fontWeight: 700 }}>
                  {t('speedtest.title')}
                </Typography>
                {runningKind && (
                  <Chip
                    size="small"
                    color="warning"
                    icon={<BoltRoundedIcon />}
                    label={`Performance${sysM?.cpu_mhz ? ` (${Math.round(sysM.cpu_mhz)} MHz)` : ''} + Fan TURBO (${runningKind.toUpperCase()})`}
                  />
                )}
              </Stack>
              <Typography variant="body2" color="text.secondary">
                {t('speedtest.boostBanner')}
              </Typography>
            </Box>
            <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
              {(telemetry?.tech_badge || serving?.rat_name) && (
                <Chip size="small" color="primary" variant="outlined" label={telemetry?.tech_badge || serving?.rat_name} />
              )}
              {(ca?.combo || serving?.band) && (
                <Chip
                  size="small"
                  variant="outlined"
                  label={`${ca?.combo || serving?.band}${ca?.total_dl_bw_mhz ? ` (${ca.total_dl_bw_mhz} MHz)` : ''}`}
                />
              )}
              {(ca?.ri ?? serving?.ri) != null && (
                <Chip
                  size="small"
                  color={(ca?.ri ?? serving?.ri ?? 0) >= 3 ? 'success' : 'default'}
                  variant="outlined"
                  label={`${ca?.rf_band ? `${ca.rf_band} · ` : ''}RI ${ca?.ri ?? serving?.ri}${ca?.dl_mod_name ? ` · ${ca.dl_mod_name}` : ''}`}
                />
              )}
              {(ca?.rf_rsrp ?? serving?.rsrp) != null && (
                <Chip
                  size="small"
                  variant="outlined"
                  label={`RSRP ${ca?.rf_rsrp ?? serving?.rsrp} · SINR ${ca?.rf_sinr ?? serving?.sinr ?? '—'}`}
                />
              )}
              {(status?.wan_iface || telemetry?.wan_iface) && (
                <Chip size="small" variant="outlined" label={`WAN ${status?.wan_iface || telemetry?.wan_iface}`} />
              )}
              {sysM?.cpu_gov && (
                <Chip
                  size="small"
                  variant="outlined"
                  label={`CPU ${sysM.cpu_gov}${sysM.cpu_mhz ? ` ${Math.round(sysM.cpu_mhz)} MHz` : ''}`}
                />
              )}
              {fan && (
                <Chip
                  size="small"
                  variant="outlined"
                  label={`Fan ${fan.gear_name}${fan.rpm ? ` · ${fan.rpm} RPM` : ''}${fan.peak_temp != null ? ` · ${fan.peak_temp.toFixed(0)}°C` : ''}`}
                />
              )}
            </Stack>
          </Stack>
        </CardContent>
      </Card>

      {/* Main 2-Block Grid: WAN (Quectel Ookla) + LAN (Wi-Fi nx_speedd) */}
      <Grid container spacing={2} alignItems="stretch">
        {/* ==================== BLOCO 1: WAN QUECTEL (OOKLA CLI) ==================== */}
        <Grid size={{ xs: 12, lg: 6 }}>
          <Card variant="outlined" sx={{ height: '100%', display: 'flex', flexDirection: 'column' }}>
            <CardHeader
              avatar={<CellTowerRoundedIcon color="primary" />}
              title={
                <Stack direction="row" alignItems="center" spacing={0.5}>
                  <span>{t('speedtest.wanTitle')}</span>
                  <HelpBadge tip={t('tips.stMode')} />
                </Stack>
              }
              subheader={t('speedtest.wanSubtitle')}
              action={
                <Stack direction="row" spacing={0.75} alignItems="center">
                  {status && (
                    <Chip
                      size="small"
                      color={status.installed ? 'success' : 'default'}
                      label={
                        status.installed
                          ? t('speedtest.installed', { ver: status.version })
                          : t('speedtest.notInstalled')
                      }
                    />
                  )}
                  {status?.data_free_mb != null && (
                    <Chip size="small" variant="outlined" label={t('speedtest.dataFree', { mb: status.data_free_mb })} />
                  )}
                  {status?.installed && (
                    <Tooltip title={t('speedtest.uninstallBtn')}>
                      <span>
                        <IconButton size="small" disabled={!!runningKind || installing} onClick={handleUninstall}>
                          <DeleteOutlineRoundedIcon fontSize="small" />
                        </IconButton>
                      </span>
                    </Tooltip>
                  )}
                </Stack>
              }
            />
            <CardContent sx={{ pt: 0, flexGrow: 1, display: 'flex', flexDirection: 'column', gap: 1.75 }}>
              {/* Setup & EULA banner */}
              {(!status?.installed || !status?.eula_accepted) && (
                <Alert severity="info" variant="outlined">
                  <Typography variant="subtitle2" sx={{ fontWeight: 700, mb: 0.5 }}>
                    {t('speedtest.eulaTitle')}
                  </Typography>
                  <Typography variant="caption" display="block" sx={{ mb: 1 }}>
                    {t('speedtest.eulaText')}{' '}
                    <Link href="https://www.speedtest.net/about/eula" target="_blank" rel="noreferrer">
                      EULA
                    </Link>
                    {' · '}
                    <Link href="https://www.speedtest.net/about/terms" target="_blank" rel="noreferrer">
                      Terms
                    </Link>
                    {' · '}
                    <Link href="https://www.speedtest.net/about/privacy" target="_blank" rel="noreferrer">
                      Privacy
                    </Link>
                  </Typography>
                  <Stack direction={{ xs: 'column', sm: 'row' }} spacing={1} alignItems={{ sm: 'center' }} justifyContent="space-between">
                    <FormControlLabel
                      control={
                        <Checkbox
                          size="small"
                          checked={Boolean(status?.eula_accepted)}
                          onChange={(e) => handleToggleEula(e.target.checked)}
                        />
                      }
                      label={<Typography variant="caption">{t('speedtest.eulaCheck')}</Typography>}
                    />
                    <Button
                      size="small"
                      variant="contained"
                      disabled={installing || !status?.eula_accepted}
                      startIcon={installing ? <CircularProgress size={14} color="inherit" /> : <CloudDownloadRoundedIcon />}
                      onClick={() => handleInstall(Boolean(status?.installed))}
                    >
                      {installing
                        ? t('speedtest.installing')
                        : status?.installed
                          ? t('speedtest.reinstallBtn')
                          : t('speedtest.installBtn')}
                    </Button>
                  </Stack>
                </Alert>
              )}

              {/* Server Autocomplete (Automático always 1st + persists last selected) */}
              <Stack spacing={1.25}>
                <Stack direction="row" spacing={1} alignItems="center">
                  <Autocomplete
                    fullWidth
                    size="small"
                    disableClearable
                    disabled={!status?.installed || !status?.eula_accepted || runningKind === 'wan'}
                    options={serverOptions}
                    loading={serversLoading}
                    value={effectiveServerValue}
                    onChange={(_, val) => handleSelectServer(val)}
                    onInputChange={(_, val, reason) => {
                      if (reason === 'input') setServerQuery(val);
                      else if (reason === 'clear') setServerQuery('');
                    }}
                    filterOptions={(x) => x}
                    isOptionEqualToValue={(a, b) => a.id === b.id}
                    getOptionLabel={(opt) =>
                      opt.id === 0
                        ? opt.name
                        : `${opt.name}${opt.location ? ` — ${opt.location}` : ''}${opt.country ? `, ${opt.country}` : ''} (#${opt.id})`
                    }
                    renderOption={(props, opt) => (
                      <Box component="li" {...props} key={opt.id}>
                        <Stack direction="row" spacing={1} alignItems="center" justifyContent="space-between" sx={{ width: '100%' }}>
                          <Box sx={{ minWidth: 0 }}>
                            <Typography variant="body2" noWrap sx={{ fontWeight: opt.id === 0 ? 700 : 600 }}>
                              {opt.name}
                            </Typography>
                            {opt.id > 0 && (
                              <Typography variant="caption" color="text.secondary" noWrap display="block">
                                {opt.location}
                                {opt.country ? `, ${opt.country}` : ''} · #{opt.id}
                              </Typography>
                            )}
                          </Box>
                          <Chip
                            size="small"
                            color={opt.id === 0 ? 'success' : opt.source === 'nearby' ? 'primary' : 'default'}
                            variant="outlined"
                            label={
                              opt.id === 0
                                ? t('common.auto')
                                : opt.source === 'nearby'
                                  ? t('speedtest.serverNearby')
                                  : t('speedtest.serverCatalog')
                            }
                          />
                        </Stack>
                      </Box>
                    )}
                    renderInput={(params) => (
                      <TextField
                        {...params}
                        label={t('speedtest.serverLabel')}
                        placeholder={t('speedtest.serverPlaceholder')}
                        slotProps={{
                          input: {
                            ...params.InputProps,
                            endAdornment: (
                              <>
                                {serversLoading ? <CircularProgress color="inherit" size={16} /> : null}
                                {params.InputProps.endAdornment}
                              </>
                            ),
                          },
                        }}
                      />
                    )}
                  />
                  <Tooltip title={t('speedtest.refreshServers')}>
                    <span>
                      <IconButton
                        size="small"
                        disabled={!status?.installed || !status?.eula_accepted || serversLoading || runningKind === 'wan'}
                        onClick={() => fetchServers(serverQuery, true)}
                      >
                        <RefreshRoundedIcon fontSize="small" />
                      </IconButton>
                    </span>
                  </Tooltip>
                  <Tooltip
                    title={
                      status?.csv_catalog_count
                        ? `${t('speedtest.syncCatalog')} (${t('speedtest.catalogCount', { count: status.csv_catalog_count })})`
                        : t('speedtest.syncCatalog')
                    }
                  >
                    <span>
                      <IconButton size="small" disabled={syncingCsv} onClick={handleSyncCsv}>
                        {syncingCsv ? <CircularProgress size={16} /> : <SyncRoundedIcon fontSize="small" />}
                      </IconButton>
                    </span>
                  </Tooltip>
                </Stack>

                <Stack direction={{ xs: 'column', sm: 'row' }} spacing={1} alignItems={{ sm: 'center' }}>
                  <TextField
                    size="small"
                    fullWidth
                    label={t('speedtest.noteLabel')}
                    placeholder={t('speedtest.notePlaceholderWan')}
                    value={wanNote}
                    disabled={runningKind === 'wan'}
                    onChange={(e) => setWanNote(e.target.value)}
                  />
                  {runningKind === 'wan' ? (
                    <Button
                      variant="contained"
                      color="error"
                      startIcon={<StopRoundedIcon />}
                      onClick={handleCancel}
                      sx={{ minWidth: 148, whiteSpace: 'nowrap' }}
                    >
                      {t('speedtest.cancelBtn')}
                    </Button>
                  ) : (
                    <Button
                      variant="contained"
                      disabled={!canRunWan}
                      startIcon={<PlayArrowRoundedIcon />}
                      onClick={handleStartWan}
                      sx={{ minWidth: 168, whiteSpace: 'nowrap' }}
                    >
                      {t('speedtest.startWan')}
                    </Button>
                  )}
                </Stack>
              </Stack>

              {/* Progress bar */}
              {runningKind === 'wan' && (
                <Box>
                  <Stack direction="row" justifyContent="space-between" sx={{ mb: 0.5 }}>
                    <Typography variant="caption" color="primary" sx={{ fontWeight: 600 }}>
                      {phaseLabel(wanLive.phase)}
                    </Typography>
                    <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                      {wanLive.serverLabel || (wanLive.iface ? `WAN ${wanLive.iface}` : '')}
                    </Typography>
                  </Stack>
                  <LinearProgress
                    variant={wanLive.phase === 'preparing' ? 'indeterminate' : 'determinate'}
                    value={Math.min(100, Math.round((wanLive.progress || 0) * 100))}
                    sx={{ borderRadius: 1, height: 6 }}
                  />
                </Box>
              )}

              {wanLive.error && (
                <Alert severity="error" variant="outlined">
                  {wanLive.error}
                </Alert>
              )}

              {/* Live / Final Metric Tiles */}
              <Grid container spacing={1.25}>
                <Grid size={{ xs: 12, sm: 4 }}>
                  <Box
                    sx={{
                      p: 1.5,
                      borderRadius: 2,
                      bgcolor: theme.m3.surfaceContainerLow,
                      border: `1px solid ${theme.m3.outlineVariant}`,
                      height: '100%',
                    }}
                  >
                    <Typography variant="caption" color="text.secondary">
                      {t('speedtest.ping')}
                    </Typography>
                    <Typography variant="h5" sx={{ fontFamily: theme.m3.monoFont, fontWeight: 700 }}>
                      {fmtNum(wanLive.pingMs, 1)} <Typography component="span" variant="caption">ms</Typography>
                    </Typography>
                    <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }} display="block">
                      {t('speedtest.jitter')} {fmtNum(wanLive.jitterMs, 1)} ms
                      {wanLive.savedRun?.packet_loss != null ? ` · ${t('speedtest.packetLoss')} ${wanLive.savedRun.packet_loss}%` : ''}
                    </Typography>
                  </Box>
                </Grid>

                <Grid size={{ xs: 12, sm: 4 }}>
                  <Box
                    sx={{
                      p: 1.5,
                      borderRadius: 2,
                      bgcolor: theme.m3.primaryContainer,
                      color: theme.m3.onPrimaryContainer,
                      height: '100%',
                    }}
                  >
                    <Typography variant="caption" sx={{ opacity: 0.85 }}>
                      {t('speedtest.download')}
                    </Typography>
                    <Typography variant="h5" sx={{ fontFamily: theme.m3.monoFont, fontWeight: 700 }}>
                      {fmtNum(wanLive.dlMbps, 1)} <Typography component="span" variant="caption">Mbps</Typography>
                    </Typography>
                    <Typography variant="caption" sx={{ fontFamily: theme.m3.monoFont, opacity: 0.9 }} display="block">
                      {t('speedtest.loadedLatency')} {fmtNum(wanLive.dlLatencyIqm, 0)} ms
                      {wanResult?.download?.bytes ? ` · ${fmtBytes(wanResult.download.bytes)}` : wanLive.dlBytes ? ` · ${fmtBytes(wanLive.dlBytes)}` : ''}
                    </Typography>
                  </Box>
                </Grid>

                <Grid size={{ xs: 12, sm: 4 }}>
                  <Box
                    sx={{
                      p: 1.5,
                      borderRadius: 2,
                      bgcolor: theme.m3.tertiaryContainer,
                      color: theme.m3.onTertiaryContainer,
                      height: '100%',
                    }}
                  >
                    <Typography variant="caption" sx={{ opacity: 0.85 }}>
                      {t('speedtest.upload')}
                    </Typography>
                    <Typography variant="h5" sx={{ fontFamily: theme.m3.monoFont, fontWeight: 700 }}>
                      {fmtNum(wanLive.ulMbps, 1)} <Typography component="span" variant="caption">Mbps</Typography>
                    </Typography>
                    <Typography variant="caption" sx={{ fontFamily: theme.m3.monoFont, opacity: 0.9 }} display="block">
                      {t('speedtest.loadedLatency')} {fmtNum(wanLive.ulLatencyIqm, 0)} ms
                      {wanResult?.upload?.bytes ? ` · ${fmtBytes(wanResult.upload.bytes)}` : wanLive.ulBytes ? ` · ${fmtBytes(wanLive.ulBytes)}` : ''}
                    </Typography>
                  </Box>
                </Grid>
              </Grid>

              {/* Real-time Curve Chart */}
              <CurveChart
                dlCurve={wanLive.dlCurve}
                ulCurve={wanLive.ulCurve}
                dlLabel={t('speedtest.download')}
                ulLabel={t('speedtest.upload')}
              />

              {/* Live / Post-test Rank Index % & Modulation Shift */}
              {(wanLive.rfTimeline.length > 0 || (wanLive.rankDist?.samples ?? 0) > 0) && (
                <Box
                  sx={{
                    p: 1.5,
                    borderRadius: 2,
                    bgcolor: theme.m3.surfaceContainerLow,
                    border: `1px solid ${theme.m3.outlineVariant}`,
                  }}
                >
                  <Stack direction="row" spacing={0.75} alignItems="center" mb={1}>
                    <GraphicEqRoundedIcon sx={{ fontSize: 16, color: 'primary.main' }} />
                    <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 700 }}>
                      {t('speedtest.rankIndexLive')}
                    </Typography>
                  </Stack>
                  <Grid container spacing={1.5} alignItems="center">
                    <Grid size={{ xs: 12, sm: 5 }}>
                      <Stack spacing={0.75}>
                        <RankDistributionBars dist={wanLive.rankDist} compact />
                        <ModulationDistributionChips label="DL" dist={wanLive.dlModDist} />
                        <ModulationDistributionChips label="UL" dist={wanLive.ulModDist} />
                      </Stack>
                    </Grid>
                    <Grid size={{ xs: 12, sm: 7 }}>
                      <ModulationRankChart
                        labels={wanRfLabels}
                        dlMod={wanRfDlMod}
                        ulMod={wanRfUlMod}
                        ri={wanRfRi}
                        dlMcs={wanRfDlMcs}
                        ulMcs={wanRfUlMcs}
                        height={150}
                      />
                    </Grid>
                  </Grid>
                </Box>
              )}

              {/* Correlated RF Snapshot + Official Ookla Result URL */}
              {wanLive.savedRun && (
                <Box
                  sx={{
                    p: 1.25,
                    borderRadius: 2,
                    bgcolor: theme.m3.surfaceContainerLow,
                    border: `1px solid ${theme.m3.outlineVariant}`,
                  }}
                >
                  <Stack direction="row" justifyContent="space-between" alignItems="center" flexWrap="wrap" gap={1} sx={{ mb: 0.75 }}>
                    <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 700 }}>
                      {t('speedtest.rfSnapshot')} · {wanLive.savedRun.isp || 'WAN'} ({wanLive.savedRun.iface})
                    </Typography>
                    {wanLive.savedRun.result_url && (
                      <Button
                        size="small"
                        variant="text"
                        endIcon={<OpenInNewRoundedIcon fontSize="small" />}
                        href={wanLive.savedRun.result_url}
                        target="_blank"
                        rel="noreferrer"
                      >
                        {t('speedtest.openOoklaResult')}
                      </Button>
                    )}
                  </Stack>
                  <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
                    {wanLive.savedRun.server_name && (
                      <Chip
                        size="small"
                        label={`${wanLive.savedRun.server_name}${wanLive.savedRun.server_location ? ` (${wanLive.savedRun.server_location})` : ''}`}
                      />
                    )}
                    {wanLive.savedRun.rf_summary && <Chip size="small" variant="outlined" label={wanLive.savedRun.rf_summary} />}
                    {wanResult?.thermal_profile?.peak_soc != null && (
                      <Chip size="small" variant="outlined" color="warning" label={`SoC peak ${wanResult.thermal_profile.peak_soc}°C`} />
                    )}
                    {wanResult?.rf_snapshot?.cpu_busy_pct != null && (
                      <Chip size="small" variant="outlined" label={`CPU ${wanResult.rf_snapshot.cpu_busy_pct}%`} />
                    )}
                  </Stack>
                </Box>
              )}
            </CardContent>
          </Card>
        </Grid>

        {/* ==================== BLOCO 2: LAN WI-FI / LOCAL (nx_speedd) ==================== */}
        <Grid size={{ xs: 12, lg: 6 }}>
          <Card variant="outlined" sx={{ height: '100%', display: 'flex', flexDirection: 'column' }}>
            <CardHeader
              avatar={
                detectedLan?.kind === 'ethernet' ? (
                  <SettingsEthernetRoundedIcon color="secondary" />
                ) : (
                  <WifiRoundedIcon color="secondary" />
                )
              }
              title={t('speedtest.lanTitle')}
              subheader={t('speedtest.lanSubtitle')}
              action={
                <Stack direction="row" spacing={0.75} alignItems="center">
                  {detectedLan && (
                    <Tooltip
                      title={`${t('speedtest.lanAutoHint')}${detectedLan.client_ip ? ` · IP ${detectedLan.client_ip}` : ''}${detectedLan.client_mac ? ` · MAC ${detectedLan.client_mac}` : ''}`}
                    >
                      <Chip
                        size="small"
                        color="secondary"
                        variant="outlined"
                        label={detectedLan.label}
                        sx={{ fontFamily: theme.m3.monoFont, fontWeight: 600 }}
                      />
                    </Tooltip>
                  )}
                  <Chip size="small" variant="outlined" label={status?.lan_mode === 'browser' ? 'LAN HTTP' : 'LAN TCP'} />
                </Stack>
              }
            />
            <CardContent sx={{ pt: 0, flexGrow: 1, display: 'flex', flexDirection: 'column', gap: 1.75 }}>
              {/* Controls (No manual interface selector — auto-detected!) */}
              <Grid container spacing={1.25}>
                <Grid size={{ xs: 12, sm: 5 }}>
                  <FormControl size="small" fullWidth>
                    <InputLabel>{t('speedtest.direction')}</InputLabel>
                    <Select
                      label={t('speedtest.direction')}
                      value={lanMode}
                      disabled={runningKind === 'lan'}
                      onChange={(e) => setLanMode(e.target.value as 'both' | 'dl' | 'ul')}
                    >
                      <MenuItem value="both">{t('speedtest.dirBoth')}</MenuItem>
                      <MenuItem value="dl">{t('speedtest.dirDl')}</MenuItem>
                      <MenuItem value="ul">{t('speedtest.dirUl')}</MenuItem>
                    </Select>
                  </FormControl>
                </Grid>
                <Grid size={{ xs: 6, sm: 3.5 }}>
                  <FormControl size="small" fullWidth>
                    <InputLabel>{t('speedtest.duration')}</InputLabel>
                    <Select
                      label={t('speedtest.duration')}
                      value={lanSecs}
                      disabled={runningKind === 'lan'}
                      onChange={(e) => setLanSecs(Number(e.target.value))}
                    >
                      <MenuItem value={5}>5 s</MenuItem>
                      <MenuItem value={8}>8 s</MenuItem>
                      <MenuItem value={10}>10 s</MenuItem>
                    </Select>
                  </FormControl>
                </Grid>
                <Grid size={{ xs: 6, sm: 3.5 }}>
                  <FormControl size="small" fullWidth>
                    <InputLabel>{t('speedtest.streams')}</InputLabel>
                    <Select
                      label={t('speedtest.streams')}
                      value={lanStreams}
                      disabled={runningKind === 'lan'}
                      onChange={(e) => setLanStreams(Number(e.target.value))}
                    >
                      <MenuItem value={1}>1</MenuItem>
                      <MenuItem value={4}>4</MenuItem>
                      <MenuItem value={8}>8</MenuItem>
                    </Select>
                  </FormControl>
                </Grid>
              </Grid>

              <Stack direction={{ xs: 'column', sm: 'row' }} spacing={1} alignItems={{ sm: 'center' }}>
                <TextField
                  size="small"
                  fullWidth
                  label={t('speedtest.noteLabel')}
                  placeholder={t('speedtest.notePlaceholderLan')}
                  value={lanNote}
                  disabled={runningKind === 'lan'}
                  onChange={(e) => setLanNote(e.target.value)}
                />
                {runningKind === 'lan' ? (
                  <Button
                    variant="contained"
                    color="error"
                    startIcon={<StopRoundedIcon />}
                    onClick={handleCancel}
                    sx={{ minWidth: 148, whiteSpace: 'nowrap' }}
                  >
                    {t('speedtest.cancelBtn')}
                  </Button>
                ) : (
                  <Button
                    variant="contained"
                    color="secondary"
                    disabled={!canRunLan}
                    startIcon={<PlayArrowRoundedIcon />}
                    onClick={handleStartLan}
                    sx={{ minWidth: 168, whiteSpace: 'nowrap' }}
                  >
                    {t('speedtest.startLan')}
                  </Button>
                )}
              </Stack>

              {/* Progress bar */}
              {runningKind === 'lan' && (
                <Box>
                  <Stack direction="row" justifyContent="space-between" sx={{ mb: 0.5 }}>
                    <Typography variant="caption" color="secondary" sx={{ fontWeight: 600 }}>
                      {phaseLabel(lanLive.phase)}
                    </Typography>
                    <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                      {lanLive.iface || detectedLan?.iface || 'auto'} · {lanStreams}× {status?.lan_mode === 'browser' ? 'HTTP' : 'TCP'} · {lanSecs}s
                    </Typography>
                  </Stack>
                  <LinearProgress
                    color="secondary"
                    variant={lanLive.phase === 'preparing' ? 'indeterminate' : 'determinate'}
                    value={Math.min(100, Math.round((lanLive.progress || 0) * 100))}
                    sx={{ borderRadius: 1, height: 6 }}
                  />
                </Box>
              )}

              {lanLive.error && (
                <Alert severity="error" variant="outlined">
                  {lanLive.error}
                </Alert>
              )}

              {/* Live / Final Metric Tiles */}
              <Grid container spacing={1.25}>
                <Grid size={{ xs: 12, sm: 4 }}>
                  <Box
                    sx={{
                      p: 1.5,
                      borderRadius: 2,
                      bgcolor: theme.m3.surfaceContainerLow,
                      border: `1px solid ${theme.m3.outlineVariant}`,
                      height: '100%',
                    }}
                  >
                    <Typography variant="caption" color="text.secondary">
                      {t('speedtest.ping')} LAN
                    </Typography>
                    <Typography variant="h5" sx={{ fontFamily: theme.m3.monoFont, fontWeight: 700 }}>
                      {fmtNum(lanLive.pingMs, 2)} <Typography component="span" variant="caption">ms</Typography>
                    </Typography>
                    <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }} display="block">
                      {lanResult?.ping
                        ? `min ${lanResult.ping.min_ms} · max ${lanResult.ping.max_ms}`
                        : `${t('speedtest.jitter')} ${fmtNum(lanLive.jitterMs, 2)} ms`}
                    </Typography>
                  </Box>
                </Grid>

                <Grid size={{ xs: 12, sm: 4 }}>
                  <Box
                    sx={{
                      p: 1.5,
                      borderRadius: 2,
                      bgcolor: theme.m3.primaryContainer,
                      color: theme.m3.onPrimaryContainer,
                      height: '100%',
                    }}
                  >
                    <Typography variant="caption" sx={{ opacity: 0.85 }}>
                      {t('speedtest.download')} (NX→PC)
                    </Typography>
                    <Typography variant="h5" sx={{ fontFamily: theme.m3.monoFont, fontWeight: 700 }}>
                      {fmtNum(lanLive.dlMbps, 1)} <Typography component="span" variant="caption">Mbps</Typography>
                    </Typography>
                    <Typography variant="caption" sx={{ fontFamily: theme.m3.monoFont, opacity: 0.9 }} display="block">
                      {lanResult?.download
                        ? `${lanResult.download.delta_tx_per_pct != null ? `PER ${lanResult.download.delta_tx_per_pct}% · ` : ''}${lanResult.download.bytes_per_mpdu != null ? `${lanResult.download.bytes_per_mpdu} B/MPDU · ` : ''}CPU ${lanResult.download.cpu_busy_pct ?? '-'}%`
                        : lanLive.dlBytes
                          ? fmtBytes(lanLive.dlBytes)
                          : '—'}
                    </Typography>
                  </Box>
                </Grid>

                <Grid size={{ xs: 12, sm: 4 }}>
                  <Box
                    sx={{
                      p: 1.5,
                      borderRadius: 2,
                      bgcolor: theme.m3.tertiaryContainer,
                      color: theme.m3.onTertiaryContainer,
                      height: '100%',
                    }}
                  >
                    <Typography variant="caption" sx={{ opacity: 0.85 }}>
                      {t('speedtest.upload')} (PC→NX)
                    </Typography>
                    <Typography variant="h5" sx={{ fontFamily: theme.m3.monoFont, fontWeight: 700 }}>
                      {fmtNum(lanLive.ulMbps, 1)} <Typography component="span" variant="caption">Mbps</Typography>
                    </Typography>
                    <Typography variant="caption" sx={{ fontFamily: theme.m3.monoFont, opacity: 0.9 }} display="block">
                      {lanResult?.upload
                        ? `${lanResult.upload.delta_rx_per_pct != null ? `RX PER ${lanResult.upload.delta_rx_per_pct}% · ` : ''}CPU ${lanResult.upload.cpu_busy_pct ?? '-'}%${lanResult.upload.temp_c != null ? ` · ${lanResult.upload.temp_c}°C` : ''}`
                        : lanLive.ulBytes
                          ? fmtBytes(lanLive.ulBytes)
                          : '—'}
                    </Typography>
                  </Box>
                </Grid>
              </Grid>

              {/* Real-time Curve Chart */}
              <CurveChart
                dlCurve={lanLive.dlCurve}
                ulCurve={lanLive.ulCurve}
                dlLabel={`${t('speedtest.download')} (NX→PC)`}
                ulLabel={`${t('speedtest.upload')} (PC→NX)`}
                useInstant
              />

              {/* Midpoint Wi-Fi client stainfo + thermal chips */}
              {(lanResult?.thermal_profile?.peak_soc != null || (Array.isArray(lanResult?.sta_clients) && lanResult.sta_clients.length > 0)) && (
                <Box
                  sx={{
                    p: 1.25,
                    borderRadius: 2,
                    bgcolor: theme.m3.surfaceContainerLow,
                    border: `1px solid ${theme.m3.outlineVariant}`,
                  }}
                >
                  {lanResult?.thermal_profile?.peak_soc != null && (
                    <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap sx={{ mb: lanResult?.sta_clients?.length ? 0.75 : 0 }}>
                      <Chip
                        size="small"
                        variant="outlined"
                        color="warning"
                        label={`SoC ${lanResult.thermal_profile.start_soc ?? '—'}° → ${lanResult.thermal_profile.peak_soc}° → ${lanResult.thermal_profile.end_soc ?? '—'}°C`}
                        sx={{ fontFamily: theme.m3.monoFont }}
                      />
                      {lanResult.thermal_profile.peak_wifi != null && (
                        <Chip
                          size="small"
                          variant="outlined"
                          color="info"
                          label={`Wi-Fi peak ${lanResult.thermal_profile.peak_wifi}°C`}
                          sx={{ fontFamily: theme.m3.monoFont }}
                        />
                      )}
                    </Stack>
                  )}
                  {Array.isArray(lanResult?.sta_clients) && lanResult.sta_clients.length > 0 && (
                    <>
                      <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 700 }}>
                        {t('speedtest.staMidpoint')}:
                      </Typography>
                      {lanResult.sta_clients.map((c: any, idx: number) => (
                        <Typography key={idx} variant="caption" display="block" sx={{ fontFamily: theme.m3.monoFont, mt: 0.25 }}>
                          {c.mac} · {c.tx_bw}/{c.rx_bw} · MCS {c.tx_mcs}/{c.rx_mcs} · PHY {c.tx_phy_mbps}/{c.rx_phy_mbps} Mbps · RSSI{' '}
                          {c.rssi_chains}
                        </Typography>
                      ))}
                    </>
                  )}
                </Box>
              )}
            </CardContent>
          </Card>
        </Grid>
      </Grid>

      {/* ==================== BLOCO NETLOAD: CARGA SINTÉTICA EM RAM NO NX620v ==================== */}
      <NetloadCard wanIface={status?.wan_iface || telemetry?.wan_iface || ''} />

      {/* ==================== BLOCO 3: HISTÓRICO EXPANSÍVEL COM GRÁFICOS ==================== */}
      <Card variant="outlined">
        <CardHeader
          title={t('speedtest.historyTitle')}
          action={
            <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
              <ToggleButtonGroup
                size="small"
                exclusive
                value={historyFilter}
                onChange={(_, val) => val && setHistoryFilter(val)}
              >
                <ToggleButton value="all">{t('speedtest.filterAll')}</ToggleButton>
                <ToggleButton value="wan">{t('speedtest.filterWan')}</ToggleButton>
                <ToggleButton value="lan">{t('speedtest.filterLan')}</ToggleButton>
              </ToggleButtonGroup>
              <Button size="small" variant="outlined" startIcon={<FileDownloadRoundedIcon />} onClick={() => handleExport('csv')}>
                {t('speedtest.exportCsv')}
              </Button>
              <Button size="small" variant="outlined" startIcon={<FileDownloadRoundedIcon />} onClick={() => handleExport('json')}>
                {t('speedtest.exportJson')}
              </Button>
              <Button
                size="small"
                color="error"
                variant="text"
                disabled={historyRuns.length === 0}
                onClick={handleClearHistory}
              >
                {t('speedtest.clearHistory')}
              </Button>
            </Stack>
          }
        />
        <Divider />
        <TableContainer>
          <Table size="small">
            <TableHead>
              <TableRow>
                <TableCell sx={{ width: 36, px: 0.5 }} />
                <TableCell>{t('speedtest.colTime')}</TableCell>
                <TableCell>{t('speedtest.colKind')}</TableCell>
                <TableCell align="right">{t('speedtest.colDl')}</TableCell>
                <TableCell align="right">{t('speedtest.colUl')}</TableCell>
                <TableCell align="right">{t('speedtest.colPing')}</TableCell>
                <TableCell>{t('speedtest.colTarget')}</TableCell>
                <TableCell>{t('speedtest.colRf')}</TableCell>
                <TableCell>{t('speedtest.colNote')}</TableCell>
                <TableCell align="right">{t('speedtest.colActions')}</TableCell>
              </TableRow>
            </TableHead>
            <TableBody>
              {historyRuns.length === 0 ? (
                <TableRow>
                  <TableCell colSpan={10} align="center" sx={{ py: 3, color: 'text.secondary' }}>
                    {t('speedtest.noHistory')}
                  </TableCell>
                </TableRow>
              ) : (
                historyRuns.map((run) => {
                  const isExpanded = Boolean(expandedIds[run.id]);
                  const rDist: RankDistribution | undefined = run.result?.rank_distribution;
                  const tProf: ThermalProfile | undefined = run.result?.thermal_profile;
                  return (
                    <React.Fragment key={run.id}>
                      <TableRow
                        hover
                        onClick={() => toggleExpandRun(run.id)}
                        sx={{ cursor: 'pointer', '& > *': { borderBottom: isExpanded ? 'none' : undefined } }}
                      >
                        <TableCell sx={{ px: 0.5 }}>
                          <Tooltip title={t('speedtest.expandDetails')}>
                            <IconButton
                              size="small"
                              onClick={(e) => {
                                e.stopPropagation();
                                toggleExpandRun(run.id);
                              }}
                            >
                              {isExpanded ? <KeyboardArrowUpRoundedIcon fontSize="small" /> : <KeyboardArrowDownRoundedIcon fontSize="small" />}
                            </IconButton>
                          </Tooltip>
                        </TableCell>
                        <TableCell sx={{ fontFamily: theme.m3.monoFont, fontSize: 12, whiteSpace: 'nowrap' }}>
                          {fmtDateTime(run.ts)}
                        </TableCell>
                        <TableCell>
                          <Chip
                            size="small"
                            color={run.kind === 'wan' ? 'primary' : 'secondary'}
                            label={run.kind.toUpperCase()}
                          />
                        </TableCell>
                        <TableCell align="right" sx={{ fontFamily: theme.m3.monoFont, fontWeight: 700, whiteSpace: 'nowrap' }}>
                          {run.dl_mbps != null ? `${run.dl_mbps.toFixed(1)} Mbps` : '—'}
                        </TableCell>
                        <TableCell align="right" sx={{ fontFamily: theme.m3.monoFont, fontWeight: 700, whiteSpace: 'nowrap' }}>
                          {run.ul_mbps != null ? `${run.ul_mbps.toFixed(1)} Mbps` : '—'}
                        </TableCell>
                        <TableCell align="right" sx={{ fontFamily: theme.m3.monoFont, fontSize: 12, whiteSpace: 'nowrap' }}>
                          {run.ping_ms != null ? `${run.ping_ms.toFixed(1)} ms` : '—'}
                          {run.jitter_ms != null ? ` / ${run.jitter_ms.toFixed(1)}` : ''}
                        </TableCell>
                        <TableCell sx={{ maxWidth: 210 }}>
                          <Typography variant="caption" display="block" noWrap sx={{ fontWeight: 600 }}>
                            {run.server_name || run.iface}
                          </Typography>
                          <Typography variant="caption" color="text.secondary" display="block" noWrap>
                            {run.server_location || run.isp}
                          </Typography>
                        </TableCell>
                        <TableCell sx={{ maxWidth: 260 }}>
                          <Typography variant="caption" sx={{ fontFamily: theme.m3.monoFont }} noWrap display="block">
                            {run.rf_summary || '—'}
                          </Typography>
                          <Stack direction="row" spacing={0.5} mt={0.25} flexWrap="wrap" useFlexGap>
                            {rDist?.avg_rank != null && (
                              <Chip
                                size="small"
                                variant="outlined"
                                color={rDist.avg_rank >= 3 ? 'success' : 'primary'}
                                label={`RI ${rDist.avg_rank.toFixed(1)}${rDist['4'] != null ? ` (R4 ${Number(rDist['4']).toFixed(0)}%)` : ''}`}
                                sx={{ height: 18, fontSize: '0.66rem', fontFamily: theme.m3.monoFont }}
                              />
                            )}
                            {tProf?.peak_soc != null && (
                              <Chip
                                size="small"
                                variant="outlined"
                                color="warning"
                                label={`${tProf.peak_soc}°C`}
                                sx={{ height: 18, fontSize: '0.66rem', fontFamily: theme.m3.monoFont }}
                              />
                            )}
                          </Stack>
                        </TableCell>
                        <TableCell sx={{ maxWidth: 160 }}>
                          <Typography variant="caption" noWrap display="block" title={run.note}>
                            {run.note || '—'}
                          </Typography>
                        </TableCell>
                        <TableCell align="right" sx={{ whiteSpace: 'nowrap' }} onClick={(e) => e.stopPropagation()}>
                          {run.result_url && (
                            <Tooltip title={t('speedtest.openOoklaResult')}>
                              <IconButton size="small" component="a" href={run.result_url} target="_blank" rel="noreferrer">
                                <OpenInNewRoundedIcon fontSize="small" />
                              </IconButton>
                            </Tooltip>
                          )}
                          <Tooltip title={t('speedtest.editNoteTitle')}>
                            <IconButton size="small" onClick={() => setNoteDialog({ id: run.id, note: run.note || '' })}>
                              <EditRoundedIcon fontSize="small" />
                            </IconButton>
                          </Tooltip>
                          <IconButton size="small" color="error" onClick={() => handleDeleteRun(run.id)}>
                            <DeleteOutlineRoundedIcon fontSize="small" />
                          </IconButton>
                        </TableCell>
                      </TableRow>
                      <TableRow>
                        <TableCell colSpan={10} sx={{ p: 0, borderBottom: isExpanded ? undefined : 'none' }}>
                          <Collapse in={isExpanded} timeout="auto" unmountOnExit>
                            <RunExpandedDetails run={run} />
                          </Collapse>
                        </TableCell>
                      </TableRow>
                    </React.Fragment>
                  );
                })
              )}
            </TableBody>
          </Table>
        </TableContainer>
      </Card>

      {/* Edit Note Dialog */}
      <Dialog open={Boolean(noteDialog)} onClose={() => setNoteDialog(null)} maxWidth="xs" fullWidth>
        <DialogTitle>{t('speedtest.editNoteTitle')}</DialogTitle>
        <DialogContent dividers>
          <TextField
            autoFocus
            fullWidth
            size="small"
            label={t('speedtest.noteLabel')}
            value={noteDialog?.note ?? ''}
            onChange={(e) => setNoteDialog((prev) => (prev ? { ...prev, note: e.target.value } : null))}
          />
        </DialogContent>
        <DialogActions>
          <Button size="small" onClick={() => setNoteDialog(null)}>
            {t('common.cancel')}
          </Button>
          <Button size="small" variant="contained" onClick={handleSaveNote}>
            {t('common.save')}
          </Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
};
