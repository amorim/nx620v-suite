import React, { useCallback, useEffect, useState } from 'react';
import {
  Box,
  Button,
  Card,
  CardContent,
  CardHeader,
  Chip,
  Divider,
  FormControl,
  Grid2 as Grid,
  InputLabel,
  LinearProgress,
  MenuItem,
  Select,
  Stack,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
  useTheme,
} from '@mui/material';
import RefreshRoundedIcon from '@mui/icons-material/RefreshRounded';
import { useTranslation } from 'react-i18next';
import { apiFetch } from '../api/client';
import { CatalogAutocomplete } from '../components/CatalogAutocomplete';
import { ConsoleBox } from '../components/ConsoleBox';
import { useApp } from '../context/AppContext';
import { AC_APN, AC_PLMN } from '../data/catalogs';

export const AntennaMimoPage: React.FC = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const { telemetry, confirmDanger, notify } = useApp();

  const [fdParam, setFdParam] = useState('0');
  const [plmnManual, setPlmnManual] = useState('');
  const [iaApn, setIaApn] = useState('zap.vivo.com.br');
  const [iaPdp, setIaPdp] = useState('1');
  const [apnOut, setApnOut] = useState('--');

  const [antSummary, setAntSummary] = useState('--');
  const [wanFlags, setWanFlags] = useState('--');
  const [antType, setAntType] = useState<string>('');

  const [rrcState, setRrcState] = useState('--');
  const [pdnApn, setPdnApn] = useState('zap.vivo.com.br');
  const [pdnIpType, setPdnIpType] = useState('1');
  const [pdnOut, setPdnOut] = useState('--');

  const loadOverview = useCallback(async () => {
    try {
      const d = await apiFetch<any>('/api/suites/overview');
      const ant = d.antenna || {};
      const wc = d.wan_cfg || {};
      setAntType(ant.tr181_type ?? '');
      setAntSummary(`TR-181: ${ant.tr181_type === '1' ? 'External' : 'Internal'} · MAIN=${ant.main_gpio ?? '-'} DIV=${ant.div_gpio ?? '-'}`);
      setWanFlags(
        `Data=${wc.dataSwitchStatus ?? '-'} · Roaming=${wc.roamingEnabled ?? '-'} · IMS=${wc.imsSwitch ?? '-'} · NAT=${wc.NATEnabled ?? '-'} · Bridge=${wc.bridgeModeSwitch ?? '-'} · Pref=${wc.networkPreferredModeSelected || '-'}`
      );
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [notify]);

  const loadPdn = useCallback(async () => {
    try {
      const d = await apiFetch<any>('/api/suites/pdn');
      setRrcState(d.rrc_state || '--');
      setPdnOut(
        `RRC: ${d.cscon}\nCEMODE: ${d.cemode}\nCGDCONT:\n${d.cgdcont}\nCGACT: ${d.cgact}\nCGPADDR: ${d.cgpaddr}\nIMS: ${d.ims}\nMIPC Data: ${d.data_call}\nubus PDN: ${d.ubus_pdn}`
      );
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [notify]);

  useEffect(() => {
    loadOverview();
    loadPdn();
  }, [loadOverview, loadPdn]);

  const rf = telemetry?.extra_rf || {};
  const parseNums = (s?: string) =>
    (s || '')
      .replace(/^[^,]*,/, '')
      .split(',')
      .map((x) => parseFloat(x.trim()))
      .filter((x) => !Number.isNaN(x));

  const rxItems: Array<{ label: string; val: number }> = [];
  parseNums(rf.lte_rsrp_chains).forEach((v, i) => rxItems.push({ label: `LTE RX${i}`, val: v }));
  parseNums(rf.nr_ssb_rsrp_chains).forEach((v, i) => rxItems.push({ label: `5G NR SSB RX${i}`, val: v }));

  const setMimo = async (tech: '4g' | '5g', mode: '4x4' | '2x2') => {
    try {
      const r = await apiFetch('/api/radio/mimo', { method: 'POST', body: JSON.stringify({ tech, mode }) });
      notify(`MIMO ${tech} → ${mode}: ${r.verify || 'OK'}`, 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const applyFd = async () => {
    try {
      const r = await apiFetch(`/api/radio/fast-dormancy?param=${encodeURIComponent(fdParam)}`, { method: 'POST' });
      notify(`EFD: ${r.verify || 'OK'}`, 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const applyPlmn = async (mode: 'manual' | 'auto') => {
    try {
      const r = await apiFetch('/api/radio/plmn', {
        method: 'POST',
        body: JSON.stringify({ mode, plmn: plmnManual.trim(), rat: 7 }),
      });
      notify(`PLMN: ${r.resp}`, 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const readApnIa = async () => {
    try {
      const r = await apiFetch('/api/radio/apn-ia');
      setApnOut(r.raw || '--');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const applyApnIa = async () => {
    try {
      const p = parseInt(iaPdp, 10);
      const r = await apiFetch('/api/radio/apn-ia', {
        method: 'POST',
        body: JSON.stringify({ apn: iaApn.trim(), pdp_type: p, roaming_type: p }),
      });
      setApnOut(r.raw || 'OK');
      notify('IA APN saved', 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const setWanOpt = async (updates: Record<string, string>) => {
    try {
      const r = await apiFetch('/api/suites/wan-cfg', { method: 'POST', body: JSON.stringify({ updates }) });
      notify(`WAN: ${r.success ? 'OK' : r.errorcode}`, r.success ? 'success' : 'error');
      setTimeout(loadOverview, 800);
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const setCemode = async (mode: number) => {
    try {
      const r = await apiFetch(`/api/suites/cemode?mode=${mode}`, { method: 'POST' });
      notify(`AT+CEMODE=${mode}: ${r.output}`, 'success');
      loadPdn();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const runPdnAction = async (action: string) => {
    try {
      const r = await apiFetch('/api/suites/pdn', {
        method: 'POST',
        body: JSON.stringify({ action, apn: pdnApn.trim() || 'zap.vivo.com.br', ip_type: parseInt(pdnIpType, 10) || 1 }),
      });
      setPdnOut(`$ ${r.cmd}\n${r.output}`);
      notify(`PDN ${action}: OK`, 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  return (
    <Stack spacing={2}>
      <Grid container spacing={2}>
        {/* RX Aligner */}
        <Grid size={{ xs: 12, lg: 5 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader title={t('mimo.rxAligner')} />
            <CardContent>
              {!rxItems.length ? (
                <Typography variant="body2" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                  LTE: {rf.lte_rsrp_chains || '--'}
                  <br />
                  5G: {rf.nr_ssb_rsrp_chains || '--'}
                </Typography>
              ) : (
                <Stack spacing={1.25}>
                  {rxItems.map((it) => {
                    const pct = it.val === 0 ? 0 : Math.max(2, Math.min(100, ((it.val + 140) / 80) * 100));
                    const color = it.val === 0 ? 'inherit' : it.val >= -90 ? 'success' : it.val >= -108 ? 'warning' : 'error';
                    return (
                      <Box key={it.label}>
                        <Stack direction="row" justifyContent="space-between" mb={0.5}>
                          <Typography variant="caption" sx={{ fontFamily: theme.m3.monoFont }}>
                            {it.label}
                          </Typography>
                          <Typography variant="caption" fontWeight={600} sx={{ fontFamily: theme.m3.monoFont }}>
                            {it.val === 0 ? '--' : `${it.val} dBm`}
                          </Typography>
                        </Stack>
                        <LinearProgress
                          variant="determinate"
                          value={pct}
                          color={color}
                          sx={{ height: 8, borderRadius: 4 }}
                        />
                      </Box>
                    );
                  })}
                </Stack>
              )}
              {rf.errc_nr_meas && (
                <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont, display: 'block', mt: 2 }}>
                  ERRC NR: {rf.errc_nr_meas.replace(/\n/g, ' | ')}
                </Typography>
              )}
            </CardContent>
          </Card>
        </Grid>

        {/* MIMO, PLMN & IA APN */}
        <Grid size={{ xs: 12, lg: 7 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader title={t('mimo.mimoTitle')} />
            <CardContent>
              <Stack spacing={1.5}>
                <Stack direction="row" spacing={1.5} alignItems="center" flexWrap="wrap" useFlexGap>
                  <Typography variant="body2" fontWeight={500} sx={{ minWidth: 110 }}>
                    {t('mimo.mimo4g')}
                  </Typography>
                  <Button size="small" variant="contained" onClick={() => setMimo('4g', '4x4')}>
                    4x4
                  </Button>
                  <Button size="small" variant="outlined" onClick={() => setMimo('4g', '2x2')}>
                    2x2
                  </Button>
                  <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                    {(rf.lte_mimo || '--').split('\n')[0]}
                  </Typography>
                </Stack>

                <Stack direction="row" spacing={1.5} alignItems="center" flexWrap="wrap" useFlexGap>
                  <Typography variant="body2" fontWeight={500} sx={{ minWidth: 110 }}>
                    {t('mimo.mimo5g')}
                  </Typography>
                  <Button size="small" variant="contained" onClick={() => setMimo('5g', '4x4')}>
                    4x4 (0)
                  </Button>
                  <Button size="small" variant="outlined" onClick={() => setMimo('5g', '2x2')}>
                    2x2 (3)
                  </Button>
                  <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                    {(rf.nr_mimo_downgrade || '--').split('\n')[0]}
                  </Typography>
                </Stack>

                <Stack direction="row" spacing={1.5} alignItems="center" flexWrap="wrap" useFlexGap>
                  <Typography variant="body2" fontWeight={500} sx={{ minWidth: 110 }}>
                    {t('mimo.fastDormancy')}
                  </Typography>
                  <TextField size="small" value={fdParam} onChange={(e) => setFdParam(e.target.value)} sx={{ width: 90 }} />
                  <Button size="small" variant="outlined" onClick={applyFd}>
                    {t('common.apply')}
                  </Button>
                  <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                    {(rf.fast_dormancy || '--').split('\n')[0]}
                  </Typography>
                </Stack>

                <Stack direction="row" spacing={1.5} alignItems="center" flexWrap="wrap" useFlexGap>
                  <Typography variant="body2" fontWeight={500} sx={{ minWidth: 110 }}>
                    {t('mimo.manualPlmn')}
                  </Typography>
                  <CatalogAutocomplete
                    value={plmnManual}
                    onChange={(v) => setPlmnManual(v)}
                    options={AC_PLMN}
                    placeholder="72435"
                    fullWidth={false}
                    sx={{ width: 170 }}
                  />
                  <Button size="small" variant="contained" onClick={() => applyPlmn('manual')}>
                    {t('mimo.force')}
                  </Button>
                  <Button size="small" variant="outlined" onClick={() => applyPlmn('auto')}>
                    {t('common.auto')}
                  </Button>
                </Stack>

                <Divider />

                <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                  <CatalogAutocomplete
                    label={t('mimo.iaApn')}
                    value={iaApn}
                    onChange={(v) => setIaApn(v)}
                    options={AC_APN}
                    fullWidth={false}
                    sx={{ flex: 1, minWidth: 180 }}
                  />
                  <FormControl size="small" sx={{ width: 120 }}>
                    <InputLabel>PDP</InputLabel>
                    <Select label="PDP" value={iaPdp} onChange={(e) => setIaPdp(e.target.value)}>
                      <MenuItem value="1">IPv4 (1)</MenuItem>
                      <MenuItem value="3">IPv4v6 (3)</MenuItem>
                    </Select>
                  </FormControl>
                  <Button size="small" variant="contained" onClick={applyApnIa}>
                    {t('mimo.saveIaApn')}
                  </Button>
                  <Button size="small" variant="outlined" onClick={readApnIa}>
                    {t('common.read')}
                  </Button>
                </Stack>
                <ConsoleBox maxHeight={100} minHeight={48}>
                  {apnOut}
                </ConsoleBox>
              </Stack>
            </CardContent>
          </Card>
        </Grid>
      </Grid>

      {/* Antenna Switch & WAN + PDN */}
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, lg: 6 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader
              title={t('mimo.antennaWan')}
              action={
                <Button size="small" startIcon={<RefreshRoundedIcon />} onClick={loadOverview}>
                  {t('common.read')}
                </Button>
              }
            />
            <CardContent>
              <Stack spacing={1.5}>
                <Stack direction="row" spacing={1.5} alignItems="center" flexWrap="wrap" useFlexGap>
                  <Typography variant="body2" fontWeight={500}>
                    {t('mimo.antSwitch')}
                  </Typography>
                  <ToggleButtonGroup
                    size="small"
                    exclusive
                    value={antType}
                    onChange={(_e, v) => v && setWanOpt({ antennaType: v })}
                  >
                    <ToggleButton value="0">{t('mimo.internal')}</ToggleButton>
                    <ToggleButton value="1">{t('mimo.external')}</ToggleButton>
                  </ToggleButtonGroup>
                  <Typography variant="caption" color="primary" sx={{ fontFamily: theme.m3.monoFont }}>
                    {antSummary}
                  </Typography>
                </Stack>

                <Stack direction="row" spacing={1.5} flexWrap="wrap" useFlexGap>
                  <Stack direction="row" spacing={0.5} alignItems="center">
                    <Typography variant="caption" fontWeight={600}>
                      {t('mimo.mobileData')}:
                    </Typography>
                    <Button size="small" variant="outlined" color="success" onClick={() => setWanOpt({ dataSwitchStatus: '1' })}>
                      ON
                    </Button>
                    <Button size="small" variant="outlined" color="error" onClick={() => setWanOpt({ dataSwitchStatus: '0' })}>
                      OFF
                    </Button>
                  </Stack>
                  <Stack direction="row" spacing={0.5} alignItems="center">
                    <Typography variant="caption" fontWeight={600}>
                      {t('mimo.roaming')}:
                    </Typography>
                    <Button size="small" variant="outlined" color="success" onClick={() => setWanOpt({ roamingEnabled: '1' })}>
                      ON
                    </Button>
                    <Button size="small" variant="outlined" onClick={() => setWanOpt({ roamingEnabled: '0' })}>
                      OFF
                    </Button>
                  </Stack>
                  <Stack direction="row" spacing={0.5} alignItems="center">
                    <Typography variant="caption" fontWeight={600}>
                      {t('mimo.imsVolte')}:
                    </Typography>
                    <Button size="small" variant="outlined" color="success" onClick={() => setWanOpt({ imsSwitch: '1' })}>
                      ON
                    </Button>
                    <Button size="small" variant="outlined" onClick={() => setWanOpt({ imsSwitch: '0' })}>
                      OFF
                    </Button>
                  </Stack>
                  <Stack direction="row" spacing={0.5} alignItems="center">
                    <Typography variant="caption" fontWeight={600}>
                      {t('mimo.nat')}:
                    </Typography>
                    <Button size="small" variant="outlined" onClick={() => setWanOpt({ NATEnabled: '1' })}>
                      ON
                    </Button>
                    <Button size="small" variant="outlined" onClick={() => setWanOpt({ NATEnabled: '0' })}>
                      OFF
                    </Button>
                  </Stack>
                  <Stack direction="row" spacing={0.5} alignItems="center">
                    <Typography variant="caption" fontWeight={600}>
                      {t('mimo.bridge')}:
                    </Typography>
                    <Button
                      size="small"
                      variant="outlined"
                      color="warning"
                      onClick={() => confirmDanger('Enable Bridge / IP Passthrough on WAN?', () => setWanOpt({ bridgeModeSwitch: '1' }))}
                    >
                      ON
                    </Button>
                    <Button size="small" variant="outlined" onClick={() => setWanOpt({ bridgeModeSwitch: '0' })}>
                      OFF
                    </Button>
                  </Stack>
                </Stack>

                <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                  <Typography variant="caption" fontWeight={600}>
                    {t('mimo.epsMode')}:
                  </Typography>
                  <Button size="small" variant="outlined" onClick={() => setCemode(0)}>
                    0: PS-Only
                  </Button>
                  <Button size="small" variant="outlined" onClick={() => setCemode(1)}>
                    1: CS/PS Voice
                  </Button>
                  <Button size="small" variant="outlined" onClick={() => setCemode(2)}>
                    2: CS/PS Data
                  </Button>
                </Stack>

                <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                  {wanFlags}
                </Typography>
              </Stack>
            </CardContent>
          </Card>
        </Grid>

        <Grid size={{ xs: 12, lg: 6 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader
              title={t('mimo.pdnTitle')}
              action={
                <Stack direction="row" spacing={1} alignItems="center">
                  <Chip
                    size="small"
                    label={`RRC ${rrcState}`}
                    sx={{
                      bgcolor: rrcState === 'CONNECTED' ? theme.m3.successContainer : theme.m3.surfaceContainerHigh,
                      color: rrcState === 'CONNECTED' ? theme.m3.onSuccessContainer : theme.m3.onSurfaceVariant,
                    }}
                  />
                  <Button size="small" onClick={loadPdn}>
                    {t('mimo.readPdn')}
                  </Button>
                </Stack>
              }
            />
            <CardContent>
              <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap mb={1.5}>
                <CatalogAutocomplete
                  label="APN"
                  value={pdnApn}
                  onChange={(v) => setPdnApn(v)}
                  options={AC_APN}
                  fullWidth={false}
                  sx={{ flex: 1, minWidth: 160 }}
                />
                <FormControl size="small" sx={{ width: 115 }}>
                  <InputLabel>IP</InputLabel>
                  <Select label="IP" value={pdnIpType} onChange={(e) => setPdnIpType(e.target.value)}>
                    <MenuItem value="1">IPv4 (1)</MenuItem>
                    <MenuItem value="2">IPv6 (2)</MenuItem>
                    <MenuItem value="3">Dual (3)</MenuItem>
                  </Select>
                </FormControl>
                <Button size="small" variant="contained" color="success" onClick={() => runPdnAction('start')}>
                  {t('mimo.startPdn')}
                </Button>
                <Button size="small" variant="outlined" color="error" onClick={() => runPdnAction('stop')}>
                  {t('mimo.stopPdn')}
                </Button>
                <Button size="small" variant="outlined" onClick={() => runPdnAction('data_act')}>
                  {t('mimo.mipcAct')}
                </Button>
                <Button size="small" variant="outlined" onClick={() => runPdnAction('data_deact')}>
                  {t('mimo.mipcDeact')}
                </Button>
              </Stack>
              <ConsoleBox maxHeight={180}>{pdnOut}</ConsoleBox>
            </CardContent>
          </Card>
        </Grid>
      </Grid>
    </Stack>
  );
};
