import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Alert,
  Box,
  Button,
  Card,
  CardContent,
  CardHeader,
  Chip,
  FormControl,
  LinearProgress,
  MenuItem,
  Select,
  Stack,
  Typography,
  useTheme,
} from '@mui/material';
import PlayArrowRoundedIcon from '@mui/icons-material/PlayArrowRounded';
import StopRoundedIcon from '@mui/icons-material/StopRounded';
import { useTranslation } from 'react-i18next';
import { apiFetch } from '../api/client';
import { HelpBadge } from './HelpTip';

export interface BeamPanelInfo {
  key: string;
  n1: number;
  n2: number;
  ports: number;
  cols: number;
  rows: number;
  source: 'auto' | 'manual' | string;
}

export interface BeamPrecoderInfo {
  rank: number;
  cqi?: number;
  cri?: number;
  i1_1: number;
  i1_2: number;
  i1_3: number;
  i2: number;
  col: number;
  row: number;
  width: number;
  second_col?: number;
  second_row?: number;
  halved?: boolean;
}

export interface BeamSsbInfo {
  ssb: number;
  serving: boolean;
  rsrp: number;
  rsrq?: number;
  sinr?: number;
  age_ms?: number;
}

export interface BeamCriShare {
  cri: number;
  pct: number;
  active: boolean;
}

export interface BeamformingSnapshot {
  running: boolean;
  connected: boolean;
  endpoint?: string;
  modem_hw?: string;
  modem_sw?: string;
  error?: string;
  cell?: { pci: number; narfcn: number; band?: number } | null;
  ssb_beams?: BeamSsbInfo[];
  panel?: BeamPanelInfo | null;
  panel_selected?: string;
  panel_options?: Array<{ key: string; label: string }>;
  precoder?: BeamPrecoderInfo | null;
  trail?: number[];
  cri_shares?: BeamCriShare[];
  csi_count_10s?: number;
  ranks_10s?: Record<string, number>;
  last_csi_age_ms?: number | null;
  pusch_tx_pwr?: number | null;
  pucch_tx_pwr?: number | null;
  path_loss_db?: number | null;
  rat_mode?: string;
  nr_available?: boolean;
  held?: boolean;
  held_age_sec?: number | null;
}

const middled = (idx: number, count: number) => (count <= 1 ? idx : (idx + Math.floor(count / 2)) % count);

interface BeamGridProps {
  panel: BeamPanelInfo;
  precoder?: BeamPrecoderInfo | null;
  trail?: number[];
}

const BeamGridCanvas: React.FC<BeamGridProps> = ({ panel, precoder, trail }) => {
  const theme = useTheme();
  const isDark = theme.palette.mode === 'dark';
  const accent = theme.palette.primary.main;
  const trackBg = isDark ? 'rgba(255,255,255,0.06)' : 'rgba(15,23,42,0.07)';
  const centerGuide = isDark ? 'rgba(255,255,255,0.16)' : 'rgba(15,23,42,0.16)';

  const cols = Math.max(1, panel.cols);
  const rows = Math.max(1, panel.rows);
  const rowH = rows === 1 ? 26 : Math.max(11, Math.min(18, Math.round(132 / rows)));
  const svgW = 640;
  const svgH = rows * rowH;
  const cellW = svgW / cols;
  const gap = cellW > 14 ? 2 : 1.25;
  const radius = Math.min(4, cellW / 4, rowH / 4);

  const cellX = (c: number) => middled(c, cols) * cellW + gap / 2;
  const cellY = (r: number) => (rows - 1 - r) * rowH + gap / 2;
  const boxW = Math.max(2, cellW - gap);
  const boxH = Math.max(2, rowH - gap);

  // Calcula os segmentos do feixe primario (suportando largura 2 e wrap na borda da grade)
  const primaryRects = useMemo(() => {
    if (!precoder) return [];
    const out: Array<{ x: number; y: number; w: number }> = [];
    const w = Math.max(1, precoder.width || 1);
    const y = cellY(precoder.row);
    const firstVis = middled(precoder.col, cols);
    if (w === 1 || firstVis + w <= cols) {
      out.push({ x: firstVis * cellW + gap / 2, y, w: cellW * w - gap });
    } else {
      for (let i = 0; i < w; i++) {
        const vis = middled((precoder.col + i) % cols, cols);
        out.push({ x: vis * cellW + gap / 2, y, w: boxW });
      }
    }
    return out;
  }, [precoder, cols, rows, cellW, rowH, gap, boxW]);

  const secondRect = useMemo(() => {
    if (!precoder || precoder.second_col == null || precoder.second_row == null) return null;
    return {
      x: cellX(precoder.second_col) + 1,
      y: cellY(precoder.second_row) + 1,
      w: Math.max(2, boxW - 2),
      h: Math.max(2, boxH - 2),
    };
  }, [precoder, cols, rows, cellW, rowH, gap, boxW, boxH]);

  return (
    <Box sx={{ width: '100%', overflow: 'hidden' }}>
      <svg
        viewBox={`0 0 ${svgW} ${svgH}`}
        preserveAspectRatio="none"
        style={{ width: '100%', height: svgH, display: 'block', borderRadius: 6 }}
        aria-label="5G NR PMI Beamforming Grid"
      >
        {/* Fundo + rastro temporal de 10 s */}
        {Array.from({ length: rows }).map((_, r) =>
          Array.from({ length: cols }).map((__, c) => {
            const share = trail && trail.length === rows * cols ? trail[r * cols + c] || 0 : 0;
            const x = cellX(c);
            const y = cellY(r);
            return (
              <g key={`${r}-${c}`}>
                <rect x={x} y={y} width={boxW} height={boxH} rx={radius} fill={trackBg} />
                {share > 0.005 && (
                  <rect
                    x={x}
                    y={y}
                    width={boxW}
                    height={boxH}
                    rx={radius}
                    fill={accent}
                    fillOpacity={0.12 * Math.min(1, share * 8) + 0.34 * share}
                    style={{ transition: 'fill-opacity 200ms ease' }}
                  />
                )}
              </g>
            );
          })
        )}

        {/* Linha sutil do eixo central (indice 0 = bore-sight) */}
        {cols > 1 && (
          <line
            x1={middled(0, cols) * cellW}
            y1={0}
            x2={middled(0, cols) * cellW}
            y2={svgH}
            stroke={centerGuide}
            strokeWidth={1}
            strokeDasharray="3 3"
          />
        )}

        {/* Segundo feixe (contorno) quando i1,3 separa camadas */}
        {secondRect && (
          <rect
            x={secondRect.x}
            y={secondRect.y}
            width={secondRect.w}
            height={secondRect.h}
            rx={radius}
            fill="none"
            stroke={accent}
            strokeWidth={2}
            strokeOpacity={0.85}
            style={{ transition: 'x 220ms ease, y 220ms ease' }}
          />
        )}

        {/* Feixe primario ativo (preenchido) */}
        {primaryRects.map((rect, i) => (
          <rect
            key={i}
            x={rect.x}
            y={rect.y}
            width={rect.w}
            height={boxH}
            rx={radius}
            fill={accent}
            fillOpacity={0.88}
            style={{ transition: 'x 220ms ease, y 220ms ease, width 220ms ease' }}
          />
        ))}
      </svg>
    </Box>
  );
};

export const BeamformingCard: React.FC = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const [live, setLive] = useState(true);
  const [panelChoice, setPanelChoice] = useState('auto');
  const [snap, setSnap] = useState<BeamformingSnapshot | null>(null);
  const [busy, setBusy] = useState(false);
  const [enablingDiag, setEnablingDiag] = useState(false);
  const panelRef = useRef(panelChoice);
  panelRef.current = panelChoice;

  const poll = useCallback(async (active: boolean, panelOverride?: string) => {
    try {
      const p = panelOverride ?? panelRef.current;
      const qs = new URLSearchParams();
      if (active) qs.set('active', '1');
      if (p) qs.set('panel', p);
      const d = await apiFetch<BeamformingSnapshot>(`/api/radio/beamforming?${qs.toString()}`);
      setSnap(d);
    } catch {
      // ignora erro transitorio de polling
    }
  }, []);

  useEffect(() => {
    if (!live) return;
    let cancelled = false;
    void poll(true);
    const id = window.setInterval(() => {
      if (!cancelled && document.visibilityState === 'visible') {
        void poll(true);
      }
    }, 650);
    return () => {
      cancelled = true;
      window.clearInterval(id);
    };
  }, [live, poll]);

  // Encerra a captura no backend automaticamente ao sair da tela (CPU 0%)
  useEffect(() => {
    return () => {
      void apiFetch('/api/radio/beamforming/stop', { method: 'POST' }).catch(() => {});
    };
  }, []);

  const toggleLive = async () => {
    setBusy(true);
    try {
      if (live) {
        setLive(false);
        const d = await apiFetch<BeamformingSnapshot>('/api/radio/beamforming/stop', { method: 'POST' });
        setSnap(d);
      } else {
        setLive(true);
        await poll(true);
      }
    } finally {
      setBusy(false);
    }
  };

  const enableDiagStream = async () => {
    setEnablingDiag(true);
    try {
      await apiFetch('/api/suites/diag-stream', {
        method: 'POST',
        body: JSON.stringify({ enabled: true, port: 10001 }),
      });
      setLive(true);
      await poll(true);
    } catch {
      // erro sera refletido no proximo poll
    } finally {
      setEnablingDiag(false);
    }
  };

  const handlePanelChange = async (next: string) => {
    setPanelChoice(next);
    await poll(live, next);
  };

  const panel = snap?.panel || null;
  const precoder = snap?.precoder || null;
  const ssbBeams = snap?.ssb_beams || [];
  const criShares = snap?.cri_shares || [];
  const ranks = snap?.ranks_10s || {};
  const rankSummary = ['1', '2', '3', '4']
    .filter((k) => (ranks[k] || 0) > 0)
    .map((k) => `R${k}:${ranks[k]}`)
    .join(' · ');

  const statusChip = !live
    ? { label: t('mimo.bfPaused'), color: 'default' as const, variant: 'outlined' as const }
    : snap?.connected
    ? { label: t('mimo.bfLive'), color: 'success' as const, variant: 'filled' as const }
    : snap?.error
    ? { label: t('mimo.bfUnavailable'), color: 'warning' as const, variant: 'outlined' as const }
    : { label: t('mimo.bfConnecting'), color: 'info' as const, variant: 'outlined' as const };

  return (
    <Card>
      <CardHeader
        title={
          <Stack direction="row" alignItems="center" spacing={0.75} flexWrap="wrap" useFlexGap>
            <span>{t('mimo.bfTitle')}</span>
            <HelpBadge tip={t('mimo.bfTip')} />
            <Chip size="small" color={statusChip.color} variant={statusChip.variant} label={statusChip.label} />
          </Stack>
        }
        action={
          <Stack direction="row" spacing={1} alignItems="center">
            <FormControl size="small" sx={{ minWidth: 118 }}>
              <Select
                value={panelChoice}
                onChange={(e) => void handlePanelChange(String(e.target.value))}
                sx={{ fontFamily: theme.m3.monoFont, fontSize: 12 }}
              >
                {(snap?.panel_options || [
                  { key: 'auto', label: 'Auto' },
                  { key: '8x2', label: '8×2 (32p)' },
                  { key: '4x4', label: '4×4 (32p)' },
                  { key: '4x2', label: '4×2 (16p)' },
                  { key: '8x1', label: '8×1 (16p)' },
                  { key: '4x1', label: '4×1 (8p)' },
                  { key: '2x2', label: '2×2 (8p)' },
                  { key: '2x1', label: '2×1 (4p)' },
                ]).map((opt) => (
                  <MenuItem key={opt.key} value={opt.key} sx={{ fontFamily: theme.m3.monoFont, fontSize: 12 }}>
                    {opt.label}
                  </MenuItem>
                ))}
              </Select>
            </FormControl>
            <Button
              size="small"
              variant={live ? 'outlined' : 'contained'}
              color={live ? 'inherit' : 'primary'}
              disabled={busy}
              startIcon={live ? <StopRoundedIcon /> : <PlayArrowRoundedIcon />}
              onClick={() => void toggleLive()}
            >
              {live ? t('mimo.bfPause') : t('mimo.bfStart')}
            </Button>
          </Stack>
        }
      />
      <CardContent>
        <Stack spacing={2}>
          {snap?.error && !snap.connected && (
            <Alert
              severity="info"
              variant="outlined"
              sx={{ py: 0.5 }}
              action={
                <Button
                  size="small"
                  color="inherit"
                  disabled={enablingDiag}
                  onClick={() => void enableDiagStream()}
                >
                  {enablingDiag ? t('mimo.bfEnablingDiag') : t('mimo.bfEnableDiag')}
                </Button>
              }
            >
              {t('mimo.bfLoggerHint')}
            </Alert>
          )}

          {snap?.nr_available === false && (
            <Alert severity="info" variant="outlined" sx={{ py: 0.5 }}>
              {t('mimo.bf4gUnavailable')}
            </Alert>
          )}
          {snap?.held && (
            <Alert severity="warning" variant="outlined" sx={{ py: 0.5 }}>
              {t('mimo.bfNsaHeld', { sec: snap.held_age_sec ?? 0 })}
            </Alert>
          )}

          {/* Metadados da celula e painel */}
          <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap sx={{ fontFamily: theme.m3.monoFont }}>
            {snap?.cell && (
              <Chip
                size="small"
                variant="outlined"
                label={`n${snap.cell.band || '?'} · PCI ${snap.cell.pci} · ARFCN ${snap.cell.narfcn}`}
              />
            )}
            {panel && (
              <Chip
                size="small"
                color="primary"
                variant="outlined"
                label={`${t('mimo.bfPanel')}: ${panel.n1}×${panel.n2} (${panel.ports}p · ${panel.cols}×${panel.rows} · ${panel.source})`}
              />
            )}
            {typeof snap?.csi_count_10s === 'number' && snap.connected && (
              <Chip size="small" variant="outlined" label={`CSI (10s): ${snap.csi_count_10s}`} />
            )}
            {rankSummary && <Chip size="small" variant="outlined" label={rankSummary} />}
            {snap?.pusch_tx_pwr != null && (
              <Chip size="small" color="secondary" variant="outlined" label={`${t('mimo.bfPusch')}: ${snap.pusch_tx_pwr} dBm`} />
            )}
            {snap?.pucch_tx_pwr != null && (
              <Chip size="small" variant="outlined" label={`${t('mimo.bfPucch')}: ${snap.pucch_tx_pwr} dBm`} />
            )}
            {snap?.path_loss_db != null && (
              <Chip size="small" variant="outlined" label={`${t('mimo.bfPathLoss')}: ${snap.path_loss_db} dB`} />
            )}
          </Stack>

          {/* Feixes SSB da celula servidora */}
          {ssbBeams.length > 0 && (
            <Box>
              <Typography variant="caption" color="text.secondary" fontWeight={600} sx={{ display: 'block', mb: 0.75 }}>
                {t('mimo.bfSsbBeams')}
              </Typography>
              <Box
                sx={{
                  display: 'grid',
                  gridTemplateColumns: { xs: 'repeat(2, 1fr)', sm: 'repeat(4, 1fr)' },
                  gap: 1.25,
                }}
              >
                {ssbBeams.slice(0, 8).map((bm) => {
                  const pct = Math.max(2, Math.min(100, ((bm.rsrp + 140) / 80) * 100));
                  const barColor = bm.rsrp >= -90 ? 'success' : bm.rsrp >= -108 ? 'warning' : 'error';
                  return (
                    <Box key={bm.ssb}>
                      <Stack direction="row" justifyContent="space-between" alignItems="center" mb={0.4}>
                        <Typography
                          variant="caption"
                          fontWeight={bm.serving ? 700 : 500}
                          color={bm.serving ? 'primary.main' : 'text.secondary'}
                          sx={{ fontFamily: theme.m3.monoFont }}
                        >
                          SSB {bm.ssb}
                          {bm.serving ? ' ●' : ''}
                        </Typography>
                        <Typography variant="caption" fontWeight={600} sx={{ fontFamily: theme.m3.monoFont }}>
                          {Math.round(bm.rsrp)} dBm
                          {bm.sinr != null ? ` · ${bm.sinr} dB` : ''}
                        </Typography>
                      </Stack>
                      <LinearProgress
                        variant="determinate"
                        value={pct}
                        color={barColor}
                        sx={{ height: 7, borderRadius: 4 }}
                      />
                    </Box>
                  );
                })}
              </Box>
            </Box>
          )}

          {/* Escolha CSI-RS (CRI) quando houver multiplos recursos */}
          {criShares.length > 1 && (
            <Box>
              <Typography variant="caption" color="text.secondary" fontWeight={600} sx={{ display: 'block', mb: 0.75 }}>
                CSI-RS (CRI · 10 s)
              </Typography>
              <Box
                sx={{
                  display: 'grid',
                  gridTemplateColumns: { xs: 'repeat(2, 1fr)', sm: 'repeat(4, 1fr)' },
                  gap: 1.25,
                }}
              >
                {criShares.slice(0, 8).map((c) => (
                  <Box key={c.cri}>
                    <Stack direction="row" justifyContent="space-between" mb={0.3}>
                      <Typography
                        variant="caption"
                        fontWeight={c.active ? 700 : 500}
                        color={c.active ? 'primary.main' : 'text.secondary'}
                        sx={{ fontFamily: theme.m3.monoFont }}
                      >
                        CRI {c.cri}
                      </Typography>
                      <Typography variant="caption" fontWeight={600} sx={{ fontFamily: theme.m3.monoFont }}>
                        {Math.round(c.pct)}%
                      </Typography>
                    </Stack>
                    <LinearProgress variant="determinate" value={c.pct} sx={{ height: 6, borderRadius: 3 }} />
                  </Box>
                ))}
              </Box>
            </Box>
          )}

          {/* Grade 2D PMI */}
          {panel ? (
            <Box>
              <Stack direction="row" justifyContent="space-between" alignItems="center" mb={0.75} flexWrap="wrap" useFlexGap>
                <Typography variant="caption" color="text.secondary" fontWeight={600}>
                  {t('mimo.bfGridTitle')} ({panel.cols} × {panel.rows})
                </Typography>
                <Stack direction="row" spacing={1.5} alignItems="center">
                  <Stack direction="row" spacing={0.5} alignItems="center">
                    <Box sx={{ width: 10, height: 10, borderRadius: '2px', bgcolor: 'primary.main', opacity: 0.9 }} />
                    <Typography variant="caption" color="text.secondary">
                      {t('mimo.bfPrimaryBeam')}
                    </Typography>
                  </Stack>
                  <Stack direction="row" spacing={0.5} alignItems="center">
                    <Box
                      sx={{
                        width: 10,
                        height: 10,
                        borderRadius: '2px',
                        border: '1.5px solid',
                        borderColor: 'primary.main',
                      }}
                    />
                    <Typography variant="caption" color="text.secondary">
                      {t('mimo.bfSecondBeam')}
                    </Typography>
                  </Stack>
                  <Stack direction="row" spacing={0.5} alignItems="center">
                    <Box sx={{ width: 10, height: 10, borderRadius: '2px', bgcolor: 'primary.main', opacity: 0.28 }} />
                    <Typography variant="caption" color="text.secondary">
                      {t('mimo.bfTrail')}
                    </Typography>
                  </Stack>
                </Stack>
              </Stack>

              <BeamGridCanvas panel={panel} precoder={precoder} trail={snap?.trail} />

              <Stack direction="row" justifyContent="space-between" mt={0.5}>
                <Typography variant="caption" color="text.secondary" sx={{ fontSize: 11 }}>
                  {t('mimo.bfAxisAzimuth', { cols: panel.cols })}
                </Typography>
                <Typography variant="caption" color="text.secondary" sx={{ fontSize: 11 }}>
                  {panel.rows > 1 ? t('mimo.bfAxisElevation', { rows: panel.rows }) : '1D'}
                </Typography>
              </Stack>
            </Box>
          ) : (
            snap?.connected && (
              <Typography variant="body2" color="text.secondary">
                {t('mimo.bfWaitingTraffic')}
              </Typography>
            )
          )}

          {/* Resumo numerico de Precoder (PMI i1, PMI i2, Rank, CQI) */}
          <Box
            sx={{
              display: 'grid',
              gridTemplateColumns: { xs: 'repeat(2, 1fr)', sm: 'repeat(4, 1fr)' },
              gap: 1,
            }}
          >
            {[
              {
                label: 'PMI i1 (i1,1 / i1,2 / i1,3)',
                value: precoder
                  ? `${precoder.i1_1} / ${precoder.i1_2} / ${precoder.i1_3}${precoder.halved ? ' (×2)' : ''}`
                  : '—',
              },
              {
                label: 'PMI i2',
                value: precoder ? String(precoder.i2) : '—',
              },
              {
                label: 'Rank (RI)',
                value: precoder ? `${precoder.rank}` : '—',
              },
              {
                label: 'CQI',
                value: precoder?.cqi != null ? String(precoder.cqi) : '—',
              },
            ].map((item) => (
              <Box
                key={item.label}
                sx={{
                  px: 1.25,
                  py: 0.9,
                  borderRadius: 1.5,
                  border: '1px solid',
                  borderColor: 'divider',
                  bgcolor: 'action.hover',
                }}
              >
                <Typography variant="caption" color="text.secondary" sx={{ display: 'block', fontSize: 11 }}>
                  {item.label}
                </Typography>
                <Typography variant="body2" fontWeight={700} sx={{ fontFamily: theme.m3.monoFont }}>
                  {item.value}
                </Typography>
              </Box>
            ))}
          </Box>
        </Stack>
      </CardContent>
    </Card>
  );
};
