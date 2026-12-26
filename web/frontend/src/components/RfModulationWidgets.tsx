import React, { useMemo } from 'react';
import { Box, Chip, LinearProgress, Stack, Tooltip, Typography, useTheme } from '@mui/material';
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
import type { ModDistribution, RankDistribution } from '../types/api';

ChartJS.register(CategoryScale, LinearScale, PointElement, LineElement, Filler, Legend, ChartTooltip);

export const MOD_LABELS = ['BPSK', 'QPSK', '16QAM', '64QAM', '256QAM'] as const;

export function modCodeToLabel(code: number | null | undefined): string {
  if (code == null || !Number.isFinite(code)) return '—';
  const idx = Math.round(code);
  return MOD_LABELS[idx] ?? `M${idx}`;
}

export const RankDistributionBars: React.FC<{
  dist: RankDistribution | null | undefined;
  title?: string;
  compact?: boolean;
  windowLabel?: string;
}> = ({ dist, title, compact = false, windowLabel }) => {
  const theme = useTheme();
  const samples = dist?.samples ?? 0;
  const rows: Array<{ rank: '1' | '2' | '3' | '4'; label: string; color: string }> = [
    { rank: '1', label: 'R1 (1×1)', color: theme.palette.warning.main },
    { rank: '2', label: 'R2 (2×2)', color: theme.palette.info.main },
    { rank: '3', label: 'R3 (3×3)', color: theme.palette.primary.main },
    { rank: '4', label: 'R4 (4×4)', color: theme.palette.success.main },
  ];

  return (
    <Box>
      {title && (
        <Stack direction="row" justifyContent="space-between" alignItems="center" sx={{ mb: 0.75 }}>
          <Typography variant="caption" color="text.secondary" sx={{ fontWeight: 700 }}>
            {title}
          </Typography>
          <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
            {samples > 0
              ? `Avg RI ${dist?.avg_rank != null ? dist.avg_rank.toFixed(2) : '—'} · Max R${dist?.max_rank ?? '—'} · ${windowLabel ? `${windowLabel} (${samples} smp)` : `${samples} smp`}`
              : '—'}
          </Typography>
        </Stack>
      )}
      <Stack spacing={compact ? 0.5 : 0.75}>
        {rows.map((r) => {
          const pct = samples > 0 ? Number(dist?.[r.rank] ?? 0) : 0;
          const cnt = dist?.counts?.[r.rank];
          return (
            <Tooltip
              key={r.rank}
              title={cnt != null ? `${r.label}: ${pct.toFixed(1)}% (${cnt}/${samples})` : `${r.label}: ${pct.toFixed(1)}%`}
              arrow
            >
              <Stack direction="row" spacing={1} alignItems="center">
                <Typography
                  variant="caption"
                  sx={{
                    width: compact ? 58 : 66,
                    fontFamily: theme.m3.monoFont,
                    fontWeight: 600,
                    color: pct > 0 ? r.color : 'text.secondary',
                    flexShrink: 0,
                  }}
                >
                  {r.label}
                </Typography>
                <LinearProgress
                  variant="determinate"
                  value={Math.min(100, Math.max(0, pct))}
                  sx={{
                    flex: 1,
                    height: compact ? 7 : 9,
                    borderRadius: 4,
                    bgcolor: theme.m3.surfaceContainerHighest,
                    '& .MuiLinearProgress-bar': {
                      bgcolor: r.color,
                      borderRadius: 4,
                    },
                  }}
                />
                <Typography
                  variant="caption"
                  sx={{
                    width: 44,
                    textAlign: 'right',
                    fontFamily: theme.m3.monoFont,
                    fontWeight: pct > 0 ? 700 : 400,
                    color: pct > 0 ? 'text.primary' : 'text.secondary',
                    flexShrink: 0,
                  }}
                >
                  {pct.toFixed(1)}%
                </Typography>
              </Stack>
            </Tooltip>
          );
        })}
      </Stack>
    </Box>
  );
};

export const ModulationDistributionChips: React.FC<{
  label: string;
  dist: ModDistribution | null | undefined;
}> = ({ label, dist }) => {
  const theme = useTheme();
  const colors: Record<(typeof MOD_LABELS)[number], string> = {
    BPSK: theme.palette.text.secondary,
    QPSK: theme.palette.warning.main,
    '16QAM': theme.palette.info.main,
    '64QAM': theme.palette.primary.main,
    '256QAM': theme.palette.success.main,
  };
  const samples = dist?.samples ?? 0;

  return (
    <Stack direction="row" spacing={0.5} alignItems="center" flexWrap="wrap" useFlexGap>
      <Typography
        variant="caption"
        color="text.secondary"
        sx={{ fontWeight: 700, minWidth: 52, fontFamily: theme.m3.monoFont }}
      >
        {label}
      </Typography>
      {samples === 0 ? (
        <Typography variant="caption" color="text.secondary">
          —
        </Typography>
      ) : (
        MOD_LABELS.map((m) => {
          const pct = Number(dist?.[m] ?? 0);
          if (pct <= 0) return null;
          return (
            <Chip
              key={m}
              size="small"
              variant="outlined"
              label={`${m} ${pct.toFixed(0)}%`}
              sx={{
                height: 20,
                fontSize: '0.68rem',
                fontFamily: theme.m3.monoFont,
                fontWeight: 600,
                borderColor: colors[m],
                color: colors[m],
              }}
            />
          );
        })
      )}
    </Stack>
  );
};

export const ModulationRankChart: React.FC<{
  labels: string[];
  dlMod: (number | null)[];
  ulMod: (number | null)[];
  ri: (number | null)[];
  dlMcs?: (number | null)[];
  ulMcs?: (number | null)[];
  height?: number;
}> = ({ labels, dlMod, ulMod, ri, dlMcs, ulMcs, height = 185 }) => {
  const theme = useTheme();

  const data = useMemo(
    () => ({
      labels,
      datasets: [
        {
          label: 'DL Mod',
          data: dlMod,
          borderColor: theme.palette.primary.main,
          backgroundColor: `${theme.palette.primary.main}1a`,
          stepped: 'before' as const,
          fill: false,
          pointRadius: labels.length <= 25 ? 2 : 0,
          borderWidth: 2,
          spanGaps: true,
          yAxisID: 'y',
        },
        {
          label: 'UL Mod',
          data: ulMod,
          borderColor: theme.m3.tertiary,
          backgroundColor: `${theme.m3.tertiary}1a`,
          stepped: 'before' as const,
          fill: false,
          pointRadius: labels.length <= 25 ? 1.5 : 0,
          borderWidth: 1.75,
          borderDash: [4, 3],
          spanGaps: true,
          yAxisID: 'y',
        },
        {
          label: 'Rank Index (RI)',
          data: ri,
          borderColor: theme.palette.success.main,
          backgroundColor: `${theme.palette.success.main}18`,
          stepped: 'before' as const,
          fill: true,
          pointRadius: labels.length <= 25 ? 2 : 0,
          borderWidth: 2,
          spanGaps: true,
          yAxisID: 'y1',
        },
      ],
    }),
    [labels, dlMod, ulMod, ri, theme.palette.primary.main, theme.m3.tertiary, theme.palette.success.main]
  );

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
          labels: { color: theme.m3.onSurfaceVariant, boxWidth: 10, font: { size: 10 } },
        },
        tooltip: {
          callbacks: {
            label: (ctx: any) => {
              const idx = ctx.dataIndex;
              const raw = ctx.raw;
              if (raw == null) return `${ctx.dataset.label}: —`;
              if (ctx.dataset.yAxisID === 'y1') {
                return `Rank Index: R${raw} (${raw}×${raw})`;
              }
              const modStr = modCodeToLabel(raw);
              if (ctx.dataset.label === 'DL Mod' && dlMcs?.[idx] != null) {
                return `DL Mod: ${modStr} (MCS ${dlMcs[idx]})`;
              }
              if (ctx.dataset.label === 'UL Mod' && ulMcs?.[idx] != null) {
                return `UL Mod: ${modStr} (MCS ${ulMcs[idx]})`;
              }
              return `${ctx.dataset.label}: ${modStr}`;
            },
          },
        },
      },
      scales: {
        x: {
          ticks: { color: theme.m3.onSurfaceVariant, maxTicksLimit: 8, font: { size: 10 } },
          grid: { color: `${theme.m3.outlineVariant}44` },
        },
        y: {
          min: 0,
          max: 4,
          ticks: {
            stepSize: 1,
            color: theme.m3.onSurfaceVariant,
            font: { size: 10 },
            callback: (val: string | number) => MOD_LABELS[Number(val)] ?? '',
          },
          grid: { color: `${theme.m3.outlineVariant}55` },
        },
        y1: {
          position: 'right' as const,
          min: 1,
          max: 4,
          ticks: {
            stepSize: 1,
            color: theme.palette.success.main,
            font: { size: 10 },
            callback: (val: string | number) => `R${val}`,
          },
          grid: { display: false },
        },
      },
    }),
    [theme.m3.onSurfaceVariant, theme.m3.outlineVariant, theme.palette.success.main, dlMcs, ulMcs]
  );

  return (
    <Box sx={{ height, width: '100%' }}>
      <Line data={data} options={options} />
    </Box>
  );
};
