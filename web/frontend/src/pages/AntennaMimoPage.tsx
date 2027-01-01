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
import { apiFetch, isApiSuccess, isModemError } from '../api/client';
import { BeamformingCard } from '../components/BeamformingCard';
import { CatalogAutocomplete } from '../components/CatalogAutocomplete';
import { ConsoleBox } from '../components/ConsoleBox';
import { HelpBadge } from '../components/HelpTip';
import { useApp } from '../context/AppContext';
import { AC_APN, AC_PLMN } from '../data/catalogs';

export const AntennaMimoPage: React.FC = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const { telemetry, confirmDanger, notify, refreshNow } = useApp();

  const [fdParam, setFdParam] = useState('2,1');
  const [plmnManual, setPlmnManual] = useState('');
  const [plmnRat, setPlmnRat] = useState('7');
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
  const [clat, setClat] = useState<any>(null);
  const [clatBusy, setClatBusy] = useState(false);

  const loadOverview = useCallback(async () => {
    try {
      const d = await apiFetch<any>('/api/suites/overview');
      const ant = d.antenna || {};
      const wc = d.wan_cfg || {};
      setAntType(ant.tr181_type ?? '');
      const antLabel = ant.tr181_type === '1' ? 'External' : ant.tr181_type === '0' ? 'Internal' : 'Unknown';
      setAntSummary(`TR-181: ${antLabel} · MAIN=${ant.main_gpio ?? '-'} DIV=${ant.div_gpio ?? '-'}`);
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

  const loadClat = useCallback(async () => {
    try {
      setClat(await apiFetch<any>('/api/clat/status'));
    } catch {
      // ignora se o backend ainda nao tiver o endpoint
    }
  }, []);

  const setClatMode = async (mode: string) => {
    setClatBusy(true);
    try {
      const d = await apiFetch<any>('/api/clat/config', {
        method: 'POST',
        body: JSON.stringify({ mode }),
      });
      setClat(d);
      notify(`464XLAT → ${mode}`, 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setClatBusy(false);
    }
  };

  useEffect(() => {
    loadOverview();
    loadPdn();
    loadClat();
  }, [loadOverview, loadPdn, loadClat]);

  const rf = telemetry?.extra_rf || {};
  const parseNums = (s?: string) => {
    if (!s) return [];
    const line = s.split('\n').find((ln) => ln.includes('+QNWCFG:')) || s;
    const afterComma = line.includes(',') ? line.slice(line.indexOf(',') + 1) : '';
    if (!afterComma) return [];
    return afterComma
      .split(',')
      .map((x) => parseFloat(x.trim()))
      .filter((x) => !Number.isNaN(x));
  };

  const rxItems: Array<{ label: string; val: number }> = [];
  parseNums(rf.lte_rsrp_chains).forEach((v, i) => rxItems.push({ label: `LTE RX${i}`, val: v }));
  parseNums(rf.nr_ssb_rsrp_chains).forEach((v, i) => rxItems.push({ label: `5G NR SSB RX${i}`, val: v }));

  const setMimo = async (tech: '4g' | '5g', mode: '4x4' | '2x2') => {
    try {
      const r = await apiFetch('/api/radio/mimo', { method: 'POST', body: JSON.stringify({ tech, mode }) });
      const failed = isModemError(r.resp) || isModemError(r.verify);
      notify(`MIMO ${tech} → ${mode}: ${r.verify || r.resp || 'OK'}`, failed ? 'error' : 'success');
      await refreshNow();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const applyFd = async () => {
    if (!fdParam.trim()) {
      notify('Parâmetro EFD obrigatório (ex.: 2,0 ou 2,1)', 'warning');
      return;
    }
    try {
      const r = await apiFetch(`/api/radio/fast-dormancy?param=${encodeURIComponent(fdParam.trim())}`, { method: 'POST' });
      const failed = isModemError(r.resp) || isModemError(r.verify);
      notify(`EFD: ${r.verify || r.resp || 'OK'}`, failed ? 'error' : 'success');
      await refreshNow();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const applyPlmn = async (mode: 'manual' | 'auto') => {
    if (mode === 'manual' && !/^\d{5,6}$/.test(plmnManual.trim())) {
      notify('PLMN inválido (informe 5 ou 6 dígitos, ex.: 72435)', 'warning');
      return;
    }
    try {
      const r = await apiFetch('/api/radio/plmn', {
        method: 'POST',
        body: JSON.stringify({ mode, plmn: plmnManual.trim(), rat: parseInt(plmnRat, 10) || 7 }),
      });
      const failed = isModemError(r.resp);
      notify(`PLMN: ${r.resp}`, failed ? 'error' : 'success');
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
    if (!iaApn.trim()) {
      notify('APN obrigatória', 'warning');
      return;
    }
    try {
      const p = parseInt(iaPdp, 10);
      const r = await apiFetch('/api/radio/apn-ia', {
        method: 'POST',
        body: JSON.stringify({ apn: iaApn.trim(), pdp_type: p, roaming_type: p }),
      });
      setApnOut(r.raw || 'OK');
      notify(isModemError(r.raw) ? 'IA APN error' : 'IA APN saved', isModemError(r.raw) ? 'error' : 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const setWanOpt = async (updates: Record<string, string>) => {
    try {
      const r = await apiFetch('/api/suites/wan-cfg', { method: 'POST', body: JSON.stringify({ updates }) });
      const ok = isApiSuccess(r);
      notify(`WAN: ${ok ? 'OK' : r.error || r.errorcode}`, ok ? 'success' : 'error');
      setTimeout(loadOverview, 800);
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const setCemode = async (mode: number) => {
    try {
      const r = await apiFetch(`/api/suites/cemode?mode=${mode}`, { method: 'POST' });
      const failed = isModemError(r.output);
      notify(`AT+CEMODE=${mode}: ${r.output}`, failed ? 'error' : 'success');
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
      const failed = isModemError(r.output);
      notify(`PDN ${action}: ${failed ? 'error' : 'OK'}`, failed ? 'error' : 'success');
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
                    const invalid = it.val >= 0 || it.val <= -141 || it.val === 255 || it.val === 32767;
                    const pct = invalid ? 0 : Math.max(2, Math.min(100, ((it.val + 140) / 80) * 100));
                    const color = invalid ? 'inherit' : it.val >= -90 ? 'success' : it.val >= -108 ? 'warning' : 'error';
                    return (
                      <Box key={it.label}>
                        <Stack direction="row" justifyContent="space-between" mb={0.5}>
                          <Typography variant="caption" sx={{ fontFamily: theme.m3.monoFont }}>
                            {it.label}
                          </Typography>
                          <Typography variant="caption" fontWeight={600} sx={{ fontFamily: theme.m3.monoFont }}>
                            {invalid ? '--' : `${it.val} dBm`}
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
            <CardHeader
              title={
                <Stack direction="row" alignItems="center" spacing={0.5}>
                  <span>{t('mimo.mimoTitle')}</span>
                  <HelpBadge tip={t('tips.antMimo')} />
                </Stack>
              }
            />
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
                  <Stack direction="row" alignItems="center" spacing={0.25} sx={{ minWidth: 110 }}>
                    <Typography variant="body2" fontWeight={500}>
                      {t('mimo.fastDormancy')}
                    </Typography>
                    <HelpBadge tip={t('tips.radioFastDormancy')} />
                  </Stack>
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
                    sx={{ width: 150 }}
                  />
                  <FormControl size="small" sx={{ width: 105 }}>
                    <InputLabel>RAT</InputLabel>
                    <Select label="RAT" value={plmnRat} onChange={(e) => setPlmnRat(e.target.value)}>
                      <MenuItem value="7">4G (7)</MenuItem>
                      <MenuItem value="12">5G (12)</MenuItem>
                      <MenuItem value="2">3G (2)</MenuItem>
                      <MenuItem value="0">2G (0)</MenuItem>
                    </Select>
                  </FormControl>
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

      {/* Beamforming 5G NR (grade PMI + feixes SSB sob demanda) */}
      <BeamformingCard />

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
                  <Stack direction="row" alignItems="center" spacing={0.25}>
                    <Typography variant="body2" fontWeight={500}>
                      {t('mimo.antSwitch')}
                    </Typography>
                    <HelpBadge tip={t('tips.antSource')} />
                  </Stack>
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
                <Button
                  size="small"
                  variant="outlined"
                  color="warning"
                  onClick={() =>
                    confirmDanger(
                      'Acionar data_call_act via mipc_wan_cli? (Pode interferir com sessão 5G SA ativa)',
                      () => runPdnAction('data_act')
                    )
                  }
                >
                  {t('mimo.mipcAct')}
                </Button>
                <Button
                  size="small"
                  variant="outlined"
                  color="warning"
                  onClick={() =>
                    confirmDanger(
                      'Desativar sessão via mipc_wan_cli --data_call_deact? (Derruba conectividade WAN)',
                      () => runPdnAction('data_deact')
                    )
                  }
                >
                  {t('mimo.mipcDeact')}
                </Button>
              </Stack>
              <ConsoleBox maxHeight={180}>{pdnOut}</ConsoleBox>
            </CardContent>
          </Card>
        </Grid>
      </Grid>

      {/* 464XLAT / CLAT */}
      {clat && (
        <Card>
          <CardHeader
            title={
              <Stack direction="row" alignItems="center" spacing={0.75}>
                <span>{t('mimo.clatTitle')}</span>
                <HelpBadge tip={t('mimo.clatTip')} />
                <Chip
                  size="small"
                  color={clat.active ? 'success' : 'default'}
                  variant={clat.active ? 'filled' : 'outlined'}
                  label={clat.active ? t('mimo.clatActive') : t('mimo.clatInactive')}
                />
              </Stack>
            }
            action={
              <Stack direction="row" spacing={1} alignItems="center">
                <ToggleButtonGroup
                  size="small"
                  exclusive
                  disabled={clatBusy}
                  value={clat.mode || 'auto'}
                  onChange={(_e, v) => v && void setClatMode(v)}
                >
                  <ToggleButton value="auto">{t('mimo.clatModeAuto')}</ToggleButton>
                  <ToggleButton value="on">{t('mimo.clatModeOn')}</ToggleButton>
                  <ToggleButton value="off">{t('mimo.clatModeOff')}</ToggleButton>
                </ToggleButtonGroup>
                <Button size="small" startIcon={<RefreshRoundedIcon />} onClick={() => void loadClat()}>
                  {t('common.read')}
                </Button>
              </Stack>
            }
          />
          <CardContent>
            <Stack direction="row" spacing={1.5} flexWrap="wrap" useFlexGap sx={{ fontFamily: theme.m3.monoFont, fontSize: 12 }}>
              <Chip size="small" variant="outlined" label={`WAN: ${clat.wan_iface || '—'}`} />
              <Chip size="small" variant="outlined" label={`NAT64: ${clat.nat64_prefix || '—'}${clat.nat64_source ? ` (${clat.nat64_source})` : ''}`} />
              <Chip size="small" variant="outlined" label={`CLAT IPv6: ${clat.clat_ipv6 || '—'}`} />
              <Chip size="small" variant="outlined" label={`MTU/MSS: ${clat.mtu || 1420}/${clat.mss || 1380}`} />
              {clat.active && (
                <Chip
                  size="small"
                  variant="outlined"
                  label={`Queues: ${clat.queues || 1}${clat.vnet_hdr ? ' · GSO/TSO' : ''}`}
                />
              )}
              {clat.active && (
                <Chip
                  size="small"
                  variant="outlined"
                  label={`RX ${(Number(clat.rx_bytes || 0) / 1048576).toFixed(1)} MB · TX ${(Number(clat.tx_bytes || 0) / 1048576).toFixed(1)} MB`}
                />
              )}
              {clat.last_error && <Chip size="small" color="warning" label={clat.last_error} />}
            </Stack>
          </CardContent>
        </Card>
      )}
    </Stack>
  );
};
