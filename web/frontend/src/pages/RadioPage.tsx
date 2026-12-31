import React, { useEffect, useRef, useState } from 'react';
import {
  Box,
  Button,
  Card,
  CardContent,
  CardHeader,
  Checkbox,
  Chip,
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
  MenuItem,
  Select,
  Stack,
  Switch,
  TextField,
  Typography,
  useTheme,
} from '@mui/material';
import PlayArrowRoundedIcon from '@mui/icons-material/PlayArrowRounded';
import DeleteOutlineRoundedIcon from '@mui/icons-material/DeleteOutlineRounded';
import AddRoundedIcon from '@mui/icons-material/AddRounded';
import CheckRoundedIcon from '@mui/icons-material/CheckRounded';
import BoltRoundedIcon from '@mui/icons-material/BoltRounded';
import RefreshRoundedIcon from '@mui/icons-material/RefreshRounded';
import FileDownloadRoundedIcon from '@mui/icons-material/FileDownloadRounded';
import FileUploadRoundedIcon from '@mui/icons-material/FileUploadRounded';
import { useTranslation } from 'react-i18next';
import { apiFetch, getUiPin, isApiSuccess, isModemError } from '../api/client';
import { ConsoleBox } from '../components/ConsoleBox';
import { HelpBadge, HelpTip } from '../components/HelpTip';
import { useApp } from '../context/AppContext';
import type { RfPerfProfile } from '../types/api';

export const RadioPage: React.FC = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const { bootstrap, telemetry, presets, setPresets, notify, refreshNow } = useApp();

  // Channel lock
  const [lckRat, setLckRat] = useState('7');
  const [lckEarfcn, setLckEarfcn] = useState('3425');
  const [lckPci, setLckPci] = useState('');
  const [lckMode, setLckMode] = useState('3');
  const [lckRatMode, setLckRatMode] = useState('4g');
  const [calcOut, setCalcOut] = useState('EARFCN 3425 → B7 (2687.50 MHz)');

  // 5G SA lock & RAT
  const [nrArfcn, setNrArfcn] = useState('632000');
  const [nrPci, setNrPci] = useState('100');
  const [nrBand, setNrBand] = useState('78');
  const [nrScs, setNrScs] = useState('30');
  const [tech3g, setTech3g] = useState(true);
  const [tech4g, setTech4g] = useState(true);
  const [tech5g, setTech5g] = useState(true);
  const [persistWeb, setPersistWeb] = useState(false);
  const [saToggleBusy, setSaToggleBusy] = useState(false);
  const ratSyncedRef = useRef(false);

  // Band chips
  const [selLte, setSelLte] = useState<number[]>([]);
  const [selNr, setSelNr] = useState<number[]>([]);
  const [selUmts, setSelUmts] = useState<number[]>([]);
  const bandsSyncedRef = useRef(false);

  // Config Profiles / Presets dialog
  const [presetDlg, setPresetDlg] = useState(false);
  const [presetName, setPresetName] = useState('');
  const [presetDesc, setPresetDesc] = useState('');
  const [profRadio, setProfRadio] = useState(true);
  const [profHardware, setProfHardware] = useState(true);
  const [profWifi, setProfWifi] = useState(true);
  const [profileBusy, setProfileBusy] = useState(false);
  const profileFileRef = useRef<HTMLInputElement | null>(null);

  // Scanner
  const [scanBands, setScanBands] = useState('1,3,7,28');
  const [scanDwell, setScanDwell] = useState('4.5');
  const [scanOut, setScanOut] = useState(t('common.ready'));
  const [scanning, setScanning] = useState(false);

  // Advanced 5G/4G RF Capabilities (AT+ESBP)
  const [rfPerf, setRfPerf] = useState<RfPerfProfile | null>(null);
  const [rfDraft, setRfDraft] = useState<Record<string, boolean>>({
    srs: false,
    ca_endc: false,
    ul_ca_4g: false,
    lte_2d1u: false,
    qam: false,
    rohc: false,
    plmn_ca_filters: false,
  });
  const [rfPerfLoading, setRfPerfLoading] = useState(false);
  const [rfPerfApplying, setRfPerfApplying] = useState(false);
  const [rfPerfError, setRfPerfError] = useState('');
  const [rfPendingPayload, setRfPendingPayload] = useState<{ preset?: 'max' | 'default'; blocks?: Record<string, boolean> } | null>(null);
  const rfMountedRef = useRef(true);
  const rfSeqRef = useRef(0);

  const loadRfPerf = async () => {
    const seq = ++rfSeqRef.current;
    setRfPerfLoading(true);
    setRfPerfError('');
    try {
      const data = await apiFetch<RfPerfProfile>('/api/radio/rf-perf');
      if (!rfMountedRef.current || seq !== rfSeqRef.current) return;
      setRfPerf(data);
      const next: Record<string, boolean> = {};
      for (const [k, v] of Object.entries(data.blocks || {})) {
        next[k] = Boolean(v.active);
      }
      setRfDraft(next);
    } catch (e) {
      if (!rfMountedRef.current || seq !== rfSeqRef.current) return;
      setRfPerfError((e as Error)?.message || 'Failed to load RF capabilities.');
    } finally {
      if (rfMountedRef.current && seq === rfSeqRef.current) {
        setRfPerfLoading(false);
      }
    }
  };

  useEffect(() => {
    rfMountedRef.current = true;
    void loadRfPerf();
    return () => {
      rfMountedRef.current = false;
    };
  }, []);

  const applyRfPerf = async (payload: { preset?: 'max' | 'default'; blocks?: Record<string, boolean> }) => {
    rfSeqRef.current += 1;
    setRfPerfApplying(true);
    setRfPerfError('');
    try {
      const data = await apiFetch<RfPerfProfile>('/api/radio/rf-perf', {
        method: 'POST',
        body: JSON.stringify({ ...payload, renegotiate: true }),
      });
      if (!rfMountedRef.current) return;
      setRfPerf(data);
      const next: Record<string, boolean> = {};
      for (const [k, v] of Object.entries(data.blocks || {})) {
        next[k] = Boolean(v.active);
      }
      setRfDraft(next);
      const label =
        data.state === 'max'
          ? t('radio.rfPerfStateMax')
          : data.state === 'default'
            ? t('radio.rfPerfStateDefault')
            : `${data.active_blocks}/${data.total_blocks}`;
      if (!data.ok && Array.isArray(data.errors) && data.errors.length > 0) {
        notify(`5G/4G RF → ${label}: ${data.errors[0]}`, 'warning');
      } else {
        notify(`5G/4G RF → ${label}`, data.ok ? 'success' : 'warning');
      }
      await refreshNow();
    } catch (e) {
      if (rfMountedRef.current) notify((e as Error).message, 'error');
    } finally {
      if (rfMountedRef.current) setRfPerfApplying(false);
    }
  };

  const rfPerfDirty = Boolean(
    rfPerf &&
      Object.entries(rfPerf.blocks || {}).some(([k, v]) => Boolean(rfDraft[k]) !== Boolean(v.active))
  );

  const supported = bootstrap?.supported_bands || { lte: [], nr: [], umts: [] };

  useEffect(() => {
    if (bandsSyncedRef.current || !telemetry?.bands?.lte) return;
    bandsSyncedRef.current = true;
    const parse = (arr?: string[]) =>
      (arr || []).map((x) => parseInt(x.replace(/^[BNW]/i, ''), 10)).filter((n) => !Number.isNaN(n));
    setSelLte(parse(telemetry.bands.lte));
    setSelNr(parse(telemetry.bands.nr));
    setSelUmts(parse(telemetry.bands.umts));
  }, [telemetry?.bands]);

  useEffect(() => {
    if (ratSyncedRef.current || telemetry?.rat_pref == null) return;
    ratSyncedRef.current = true;
    const pref = telemetry.rat_pref;
    const decode: Record<number, [boolean, boolean, boolean]> = {
      1: [true, false, false],
      2: [true, false, false],
      3: [false, true, false],
      4: [false, true, false],
      5: [true, true, false],
      6: [true, true, false],
      15: [false, false, true],
      16: [false, false, true],
      17: [true, false, true],
      18: [true, false, true],
      19: [false, true, true],
      20: [false, true, true],
      21: [true, true, true],
      22: [true, true, true],
    };
    const tuple = decode[pref];
    if (tuple) {
      setTech3g(tuple[0]);
      setTech4g(tuple[1]);
      setTech5g(tuple[2]);
    }
  }, [telemetry?.rat_pref]);

  const selectedRatMode = (() => {
    if (tech5g && tech4g && tech3g) return { key: 'auto', label: '5G + 4G + 3G', nativePersist: true };
    if (tech5g && tech4g && !tech3g) return { key: '5g4g', label: '5G + 4G', nativePersist: false };
    if (tech5g && !tech4g && tech3g) return { key: '5g3g', label: '5G + 3G', nativePersist: false };
    if (tech5g && !tech4g && !tech3g) return { key: '5g', label: '5G Only', nativePersist: true };
    if (!tech5g && tech4g && tech3g) return { key: '4g3g', label: '4G + 3G', nativePersist: false };
    if (!tech5g && tech4g && !tech3g) return { key: '4g', label: '4G Only', nativePersist: true };
    if (!tech5g && !tech4g && tech3g) return { key: '3g', label: '3G Only', nativePersist: true };
    return null;
  })();

  useEffect(() => {
    const ch = parseInt(lckEarfcn, 10);
    if (Number.isNaN(ch)) return;
    const id = window.setTimeout(async () => {
      try {
        const r = await apiFetch<any>(`/api/rf/calc?channel=${ch}`);
        const parts: string[] = [];
        if (r.umts) parts.push(`3G: ${r.umts.name} (${r.umts.freq_mhz} MHz)`);
        if (r.lte) parts.push(`4G: ${r.lte.name} (${r.lte.freq_mhz} MHz)`);
        if (r.nr?.bands?.length) parts.push(`5G: ${r.nr.freq_mhz} MHz (${r.nr.bands.join(', ')})`);
        setCalcOut(parts.join(' | ') || '--');
      } catch {
        // ignore
      }
    }, 200);
    return () => window.clearTimeout(id);
  }, [lckEarfcn]);

  const toggleBand = (list: number[], setList: React.Dispatch<React.SetStateAction<number[]>>, n: number) => {
    setList(list.includes(n) ? list.filter((x) => x !== n) : [...list, n]);
  };

  const applyEarfcnLock = async () => {
    const earfcn = parseInt(lckEarfcn, 10);
    if (Number.isNaN(earfcn) || earfcn < 0) {
      notify('EARFCN inválido', 'warning');
      return;
    }
    const pci = lckPci.trim() === '' ? null : parseInt(lckPci, 10);
    if (pci !== null && (Number.isNaN(pci) || pci < 0 || pci > 1007)) {
      notify('PCI inválido (0–1007)', 'warning');
      return;
    }
    try {
      const r = await apiFetch('/api/radio/lock-earfcn', {
        method: 'POST',
        body: JSON.stringify({
          earfcn,
          pci,
          rat: parseInt(lckRat, 10),
          mode: parseInt(lckMode, 10),
          rat_mode: lckRatMode,
          cycle: true,
        }),
      });
      const failed = isModemError(r.resp) || isModemError(r.verify);
      notify(`Lock: ${r.verify || r.resp || 'OK'}`, failed ? 'error' : 'success');
      await refreshNow();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const unlockAll = async (rat: string) => {
    try {
      await apiFetch('/api/radio/unlock', {
        method: 'POST',
        body: JSON.stringify({ target_rat: rat, restore_bands: true }),
      });
      bandsSyncedRef.current = false;
      ratSyncedRef.current = false;
      notify(`Unlocked (${rat})`, 'success');
      await refreshNow();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const cycleRadio = async () => {
    try {
      await apiFetch('/api/radio/cycle', { method: 'POST' });
      notify('CFUN 4→1 OK', 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const apply5gLock = async (enable: boolean) => {
    let payload: Record<string, unknown> = { enable };
    if (enable) {
      const nrarfcn = parseInt(nrArfcn, 10);
      const pci = parseInt(nrPci, 10);
      const band = parseInt(nrBand, 10);
      const scs = parseInt(nrScs, 10);
      if (Number.isNaN(nrarfcn) || Number.isNaN(pci) || Number.isNaN(band) || Number.isNaN(scs)) {
        notify('Preencha NR-ARFCN, PCI, Banda e SCS válidos', 'warning');
        return;
      }
      payload = { enable: true, nrarfcn, pci, band, scs };
    }
    try {
      const r = await apiFetch('/api/radio/lock-5g', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      const ok = isApiSuccess(r);
      notify(`5G Lock: ${ok ? 'OK' : JSON.stringify(r)}`, ok ? 'success' : 'error');
      await refreshNow();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const applyRat = async () => {
    if (!selectedRatMode) {
      notify('Selecione ao menos uma tecnologia (3G, 4G ou 5G).', 'warning');
      return;
    }
    if (!saEnabled && tech5g && !tech4g) {
      notify('5G SA está desativado: sem 4G ativo o 5G NSA não conecta.', 'warning');
    }
    try {
      const r = await apiFetch('/api/radio/rat', {
        method: 'POST',
        body: JSON.stringify({
          mode: selectedRatMode.key,
          persist_web: persistWeb && selectedRatMode.nativePersist,
          cycle: true,
        }),
      });
      const failed = isModemError(r.resp);
      ratSyncedRef.current = false;
      notify(`RAT → ${selectedRatMode.label}${failed ? ` (${r.resp})` : ''}`, failed ? 'error' : 'success');
      await refreshNow();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const saEnabled = telemetry?.e5g_sa_enabled ?? (telemetry?.e5g_opt != null ? (telemetry.e5g_opt === 3 || telemetry.e5g_opt === 7) : true);

  const toggle5gSa = async (enabled: boolean) => {
    setSaToggleBusy(true);
    try {
      const r = await apiFetch<{
        ok?: boolean;
        e5g_opt_name?: string;
        switched_rat_to?: number | null;
        switched_rat_name?: string | null;
        switched_rat_to_5g4g?: boolean;
      }>('/api/radio/5g-sa', {
        method: 'POST',
        body: JSON.stringify({ enabled, cycle: true }),
      });
      const switchedName = r.switched_rat_name || (r.switched_rat_to_5g4g ? '5G+4G' : '');
      const extra = switchedName ? ` · RAT → ${switchedName}` : '';
      ratSyncedRef.current = false;
      notify(`5G SA → ${enabled ? 'ON' : 'OFF'} (${r.e5g_opt_name || ''}${extra})`, 'success');
      await refreshNow();
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setSaToggleBusy(false);
    }
  };

  const applyBands = async () => {
    if (!selLte.length && !selNr.length && !selUmts.length) {
      notify('Selecione ao menos uma banda antes de aplicar.', 'warning');
      return;
    }
    try {
      const r = await apiFetch('/api/radio/lock-bands', {
        method: 'POST',
        body: JSON.stringify({
          lte: selLte.length ? selLte : null,
          nr: selNr.length ? selNr : null,
          umts: selUmts.length ? selUmts : null,
          cycle: true,
        }),
      });
      const failed = isModemError(r.resp);
      bandsSyncedRef.current = false;
      notify(failed ? `Bands error: ${r.resp}` : 'Bands applied', failed ? 'error' : 'success');
      await refreshNow();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const captureProfile = async () => {
    const name = presetName.trim();
    if (!name) return;
    if (!profRadio && !profHardware && !profWifi) {
      notify('Selecione ao menos uma seção para capturar.', 'warning');
      return;
    }
    setProfileBusy(true);
    try {
      const r = await apiFetch('/api/presets/capture', {
        method: 'POST',
        body: JSON.stringify({
          name,
          description: presetDesc.trim(),
          include: { radio: profRadio, hardware: profHardware, wifi: profWifi },
        }),
      });
      setPresets(r.presets || []);
      setPresetDlg(false);
      setPresetName('');
      setPresetDesc('');
      notify(t('radio.profileCaptured'), 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setProfileBusy(false);
    }
  };

  const importProfileFile = async (file: File) => {
    setProfileBusy(true);
    try {
      const raw = await file.text();
      const parsed = JSON.parse(raw);
      const r = await apiFetch('/api/presets/import', {
        method: 'POST',
        body: JSON.stringify(parsed),
      });
      setPresets(r.presets || []);
      notify(t('radio.profileImported'), 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setProfileBusy(false);
    }
  };

  const exportProfile = (id: number) => {
    const pin = getUiPin();
    const qs = pin ? `?pin=${encodeURIComponent(pin)}` : '';
    window.open(`/api/presets/${id}/export${qs}`, '_blank');
  };

  const applyPreset = async (id: number) => {
    setProfileBusy(true);
    try {
      const res = await apiFetch<{ ok?: boolean; applied?: string[]; warnings?: string[] }>(`/api/presets/${id}/apply`, { method: 'POST' });
      ratSyncedRef.current = false;
      bandsSyncedRef.current = false;
      if (res?.warnings && res.warnings.length > 0) {
        notify(`${t('radio.profileApplied')} (${res.warnings.join('; ')})`, 'warning');
      } else {
        notify(t('radio.profileApplied'), 'success');
      }
      await refreshNow();
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setProfileBusy(false);
    }
  };

  const deletePreset = async (id: number) => {
    try {
      const r = await apiFetch(`/api/presets/${id}`, { method: 'DELETE' });
      setPresets(r.presets || []);
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const runBandScan = async () => {
    setScanning(true);
    setScanOut(t('common.loading'));
    try {
      const r = await apiFetch<any>(
        `/api/radio/scan-bands?bands=${encodeURIComponent(scanBands)}&dwell=${scanDwell}`,
        { method: 'POST' }
      );
      let out = '';
      for (const [b, cells] of Object.entries<any[]>(r.results || {})) {
        out += `=== B${b} (${cells.length}) ===\n`;
        cells.forEach((c) => {
          out += `  ${c.is_serving ? 'SERV ' : 'NEIGH'} EARFCN=${c.arfcn} PCI=${c.pci} RSRP=${c.rsrp} SINR=${c.sinr} PLMN=${c.plmn}\n`;
        });
      }
      setScanOut(out || t('overview.noCells'));
    } catch (e) {
      setScanOut((e as Error).message);
    } finally {
      setScanning(false);
    }
  };

  const runOperatorScan = async () => {
    setScanning(true);
    setScanOut('AT+COPS=?...');
    try {
      const r = await apiFetch('/api/radio/scan-operators');
      setScanOut(r.raw || '--');
    } catch (e) {
      setScanOut((e as Error).message);
    } finally {
      setScanning(false);
    }
  };

  const renderBandGroup = (
    label: string,
    prefix: string,
    all: number[],
    selected: number[],
    setSelected: React.Dispatch<React.SetStateAction<number[]>>
  ) => (
    <Box mb={1.5}>
      <Typography variant="caption" color="text.secondary" fontWeight={600} display="block" mb={0.75}>
        {label}
      </Typography>
      <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
        {all.map((n) => {
          const on = selected.includes(n);
          return (
            <Chip
              key={n}
              size="small"
              clickable
              icon={on ? <CheckRoundedIcon sx={{ fontSize: '15px !important' }} /> : undefined}
              label={`${prefix}${n}`}
              onClick={() => toggleBand(selected, setSelected, n)}
              sx={{
                fontFamily: theme.m3.monoFont,
                bgcolor: on ? theme.m3.secondaryContainer : 'transparent',
                color: on ? theme.m3.onSecondaryContainer : theme.m3.onSurfaceVariant,
                border: `1px solid ${on ? 'transparent' : theme.m3.outlineVariant}`,
              }}
            />
          );
        })}
      </Stack>
    </Box>
  );

  return (
    <Stack spacing={2}>
      <Grid container spacing={2}>
        {/* 4G / 3G Channel Lock */}
        <Grid size={{ xs: 12, lg: 6 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader
              title={
                <Stack direction="row" alignItems="center" spacing={0.5}>
                  <span>{t('radio.earfcnLock')}</span>
                  <HelpBadge tip={t('tips.radioCellLock')} />
                </Stack>
              }
            />
            <CardContent>
              <Grid container spacing={1.5} mb={1}>
                <Grid size={{ xs: 6, sm: 4 }}>
                  <FormControl size="small" fullWidth>
                    <InputLabel>RAT</InputLabel>
                    <Select label="RAT" value={lckRat} onChange={(e) => setLckRat(e.target.value)}>
                      <MenuItem value="7">4G LTE</MenuItem>
                      <MenuItem value="2">3G WCDMA</MenuItem>
                      <MenuItem value="0">2G GSM</MenuItem>
                    </Select>
                  </FormControl>
                </Grid>
                <Grid size={{ xs: 6, sm: 4 }}>
                  <TextField
                    size="small"
                    type="number"
                    fullWidth
                    label="EARFCN"
                    value={lckEarfcn}
                    onChange={(e) => setLckEarfcn(e.target.value)}
                  />
                </Grid>
                <Grid size={{ xs: 6, sm: 4 }}>
                  <TextField
                    size="small"
                    type="number"
                    fullWidth
                    label={t('radio.pciOptional')}
                    value={lckPci}
                    onChange={(e) => setLckPci(e.target.value)}
                  />
                </Grid>
                <Grid size={{ xs: 6, sm: 6 }}>
                  <FormControl size="small" fullWidth>
                    <InputLabel>{t('radio.lockMode')}</InputLabel>
                    <Select label={t('radio.lockMode')} value={lckMode} onChange={(e) => setLckMode(e.target.value)}>
                      <MenuItem value="3">3 (Idle + Connected)</MenuItem>
                      <MenuItem value="0">0 (Idle)</MenuItem>
                    </Select>
                  </FormControl>
                </Grid>
                <Grid size={{ xs: 12, sm: 6 }}>
                  <FormControl size="small" fullWidth>
                    <InputLabel>{t('radio.preRat')}</InputLabel>
                    <Select label={t('radio.preRat')} value={lckRatMode} onChange={(e) => setLckRatMode(e.target.value)}>
                      <MenuItem value="4g">4G Only</MenuItem>
                      <MenuItem value="4g3g">4G + 3G</MenuItem>
                      <MenuItem value="4g5g">5G + 4G</MenuItem>
                      <MenuItem value="auto">Auto</MenuItem>
                      <MenuItem value="3g">3G Only</MenuItem>
                      <MenuItem value="2g">2G Only</MenuItem>
                    </Select>
                  </FormControl>
                </Grid>
              </Grid>

              <Typography variant="caption" color="primary" sx={{ fontFamily: theme.m3.monoFont, display: 'block', mb: 1.5 }}>
                {calcOut}
              </Typography>

              <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                <Button variant="contained" size="small" onClick={applyEarfcnLock}>
                  {t('radio.applyLock')}
                </Button>
                <Button variant="outlined" color="success" size="small" onClick={() => unlockAll('5g')}>
                  {t('radio.unlock5g')}
                </Button>
                <Button variant="outlined" size="small" onClick={() => unlockAll('auto')}>
                  {t('radio.unlockAuto')}
                </Button>
                <Button variant="outlined" size="small" onClick={cycleRadio}>
                  {t('radio.cfunCycle')}
                </Button>
              </Stack>
            </CardContent>
          </Card>
        </Grid>

        {/* 5G SA Lock & RAT */}
        <Grid size={{ xs: 12, lg: 6 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader
              title={
                <Stack direction="row" alignItems="center" spacing={0.5}>
                  <span>{t('radio.nrLock')}</span>
                  <HelpBadge tip={t('tips.radioCellLock')} />
                </Stack>
              }
            />
            <CardContent>
              <Grid container spacing={1.5} alignItems="center" mb={1.5}>
                <Grid size={{ xs: 6, sm: 3 }}>
                  <TextField size="small" type="number" fullWidth label={t('radio.nrarfcn')} value={nrArfcn} onChange={(e) => setNrArfcn(e.target.value)} />
                </Grid>
                <Grid size={{ xs: 6, sm: 2.5 }}>
                  <TextField size="small" type="number" fullWidth label="PCI" value={nrPci} onChange={(e) => setNrPci(e.target.value)} />
                </Grid>
                <Grid size={{ xs: 6, sm: 2 }}>
                  <TextField size="small" type="number" fullWidth label={t('overview.band')} value={nrBand} onChange={(e) => setNrBand(e.target.value)} />
                </Grid>
                <Grid size={{ xs: 6, sm: 2 }}>
                  <FormControl size="small" fullWidth>
                    <InputLabel>{t('radio.scs')}</InputLabel>
                    <Select label={t('radio.scs')} value={nrScs} onChange={(e) => setNrScs(e.target.value)}>
                      <MenuItem value="15">15</MenuItem>
                      <MenuItem value="30">30</MenuItem>
                      <MenuItem value="60">60</MenuItem>
                      <MenuItem value="120">120</MenuItem>
                      <MenuItem value="240">240</MenuItem>
                    </Select>
                  </FormControl>
                </Grid>
                <Grid size={{ xs: 12, sm: 2.5 }}>
                  <Stack direction="row" spacing={0.5}>
                    <Button size="small" variant="contained" onClick={() => apply5gLock(true)}>
                      {t('radio.lock5g')}
                    </Button>
                    <Button size="small" variant="outlined" onClick={() => apply5gLock(false)}>
                      Off
                    </Button>
                  </Stack>
                </Grid>
              </Grid>

              <Divider sx={{ my: 1.5 }} />

              <Stack spacing={1}>
                <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                  <Stack direction="row" alignItems="center" spacing={0.25}>
                    <Typography variant="body2" fontWeight={600}>
                      {t('radio.ratMode')}
                    </Typography>
                    <HelpBadge tip={t('tips.radioMode')} />
                  </Stack>
                  <Chip
                    size="small"
                    label={selectedRatMode ? selectedRatMode.label : 'Selecione ao menos 1'}
                    sx={{
                      height: 20,
                      fontSize: '0.68rem',
                      fontFamily: theme.m3.monoFont,
                      bgcolor: selectedRatMode ? theme.m3.primaryContainer : theme.m3.errorContainer,
                      color: selectedRatMode ? theme.m3.onPrimaryContainer : theme.m3.onErrorContainer,
                    }}
                  />
                  {telemetry?.rat_pref_name && (
                    <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                      ({telemetry.rat_pref_name})
                    </Typography>
                  )}
                </Stack>
                <Stack direction="row" spacing={1.5} alignItems="center" flexWrap="wrap" useFlexGap>
                  <FormControlLabel
                    sx={{ m: 0 }}
                    control={<Checkbox size="small" checked={tech5g} onChange={(e) => setTech5g(e.target.checked)} />}
                    label={<Typography variant="body2" fontWeight={600}>5G</Typography>}
                  />
                  <FormControlLabel
                    sx={{ m: 0 }}
                    control={<Checkbox size="small" checked={tech4g} onChange={(e) => setTech4g(e.target.checked)} />}
                    label={<Typography variant="body2" fontWeight={600}>4G</Typography>}
                  />
                  <FormControlLabel
                    sx={{ m: 0 }}
                    control={<Checkbox size="small" checked={tech3g} onChange={(e) => setTech3g(e.target.checked)} />}
                    label={<Typography variant="body2" fontWeight={600}>3G</Typography>}
                  />
                  {selectedRatMode?.nativePersist && (
                    <FormControlLabel
                      sx={{ m: 0 }}
                      control={<Switch size="small" checked={persistWeb} onChange={(e) => setPersistWeb(e.target.checked)} />}
                      label={<Typography variant="caption">{t('radio.persistWeb')}</Typography>}
                    />
                  )}
                  <Button size="small" variant="contained" disabled={!selectedRatMode} onClick={applyRat}>
                    {t('common.apply')}
                  </Button>
                </Stack>
                {tech5g && !tech4g && (
                  <Typography variant="caption" color="text.secondary">
                    5G sem 4G opera apenas em 5G SA (Standalone), pois 5G NSA requer âncora 4G.
                  </Typography>
                )}
              </Stack>

              <Divider sx={{ my: 1.5 }} />

              <Stack direction="row" justifyContent="space-between" alignItems="center" flexWrap="wrap" gap={1}>
                <Box>
                  <Stack direction="row" spacing={0.75} alignItems="center">
                    <Typography variant="body2" fontWeight={600}>
                      {t('radio.toggle5gSa')}
                    </Typography>
                    <Chip
                      size="small"
                      label={telemetry?.e5g_opt_name || (saEnabled ? 'SA + NSA' : 'NSA')}
                      sx={{
                        height: 20,
                        fontSize: '0.68rem',
                        fontFamily: theme.m3.monoFont,
                        bgcolor: saEnabled ? theme.m3.successContainer : theme.m3.tertiaryContainer,
                        color: saEnabled ? theme.m3.onSuccessContainer : theme.m3.onTertiaryContainer,
                      }}
                    />
                  </Stack>
                  <Typography variant="caption" color="text.secondary" display="block">
                    {t('radio.toggle5gSaHint')}
                  </Typography>
                </Box>
                <HelpTip tip={t('radio.toggle5gSaHint')}>
                  <Switch
                    checked={saEnabled}
                    disabled={saToggleBusy}
                    onChange={(e) => toggle5gSa(e.target.checked)}
                  />
                </HelpTip>
              </Stack>
            </CardContent>
          </Card>
        </Grid>
      </Grid>

      {/* Advanced 5G/4G RF Capabilities */}
      <Card>
        <CardHeader
          title={
            <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
              <span>{t('radio.rfPerfTitle')}</span>
              <HelpBadge tip={t('tips.radioRfPerf')} />
              {rfPerf && (
                <Chip
                  size="small"
                  label={
                    rfPerf.state === 'max'
                      ? t('radio.rfPerfStateMax')
                      : rfPerf.state === 'default'
                        ? t('radio.rfPerfStateDefault')
                        : `${t('radio.rfPerfStatePartial')} (${rfPerf.active_blocks}/${rfPerf.total_blocks})`
                  }
                  sx={{
                    height: 22,
                    fontSize: '0.72rem',
                    fontFamily: theme.m3.monoFont,
                    bgcolor:
                      rfPerf.state === 'max'
                        ? theme.m3.successContainer
                        : rfPerf.state === 'partial'
                          ? theme.m3.tertiaryContainer
                          : theme.m3.surfaceContainerHigh,
                    color:
                      rfPerf.state === 'max'
                        ? theme.m3.onSuccessContainer
                        : rfPerf.state === 'partial'
                          ? theme.m3.onTertiaryContainer
                          : theme.m3.onSurfaceVariant,
                  }}
                />
              )}
            </Stack>
          }
          subheader={t('radio.rfPerfSubtitle')}
          action={
            <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
              <IconButton size="small" onClick={() => void loadRfPerf()} disabled={rfPerfLoading || rfPerfApplying}>
                <RefreshRoundedIcon fontSize="small" />
              </IconButton>
              <Button
                size="small"
                variant="outlined"
                disabled={rfPerfApplying || !rfPerf}
                onClick={() => setRfPendingPayload({ preset: 'default' })}
              >
                {t('radio.rfPerfRestoreDefault')}
              </Button>
              <Button
                size="small"
                variant="contained"
                startIcon={<BoltRoundedIcon />}
                disabled={rfPerfApplying || !rfPerf}
                onClick={() => setRfPendingPayload({ preset: 'max' })}
              >
                {rfPerfApplying ? t('radio.rfPerfApplying') : t('radio.rfPerfUnlockMax')}
              </Button>
            </Stack>
          }
        />
        <CardContent>
          {rfPerfLoading && !rfPerf ? (
            <Typography variant="body2" color="text.secondary">
              {t('common.loading', { defaultValue: 'Loading…' })}
            </Typography>
          ) : rfPerfError && !rfPerf ? (
            <Stack direction="row" spacing={1.5} alignItems="center">
              <Typography variant="body2" color="error">
                {rfPerfError}
              </Typography>
              <Button size="small" variant="outlined" onClick={() => void loadRfPerf()}>
                {t('common.retry', { defaultValue: 'Retry' })}
              </Button>
            </Stack>
          ) : (
            <Grid container spacing={1.5}>
              {Object.entries(rfPerf?.blocks || {}).map(([key, block]) => (
                <Grid key={key} size={{ xs: 12, md: 6 }}>
                  <Box
                    sx={{
                      p: 1.25,
                      borderRadius: 3,
                      bgcolor: theme.m3.surfaceContainer,
                      border: `1px solid ${rfDraft[key] ? theme.palette.primary.main : theme.m3.outlineVariant}`,
                      display: 'flex',
                      justifyContent: 'space-between',
                      alignItems: 'center',
                      gap: 1.5,
                    }}
                  >
                    <Box>
                      <Typography variant="body2" fontWeight={600}>
                        {block.label}
                      </Typography>
                      <Typography variant="caption" color="text.secondary" display="block">
                        {block.description}
                      </Typography>
                    </Box>
                    <Switch
                      checked={Boolean(rfDraft[key])}
                      disabled={rfPerfApplying}
                      onChange={(e) => setRfDraft((prev) => ({ ...prev, [key]: e.target.checked }))}
                    />
                  </Box>
                </Grid>
              ))}
            </Grid>
          )}
          {rfPerfDirty && (
            <Box sx={{ display: 'flex', justifyContent: 'flex-end', mt: 1.5 }}>
              <Button
                size="small"
                variant="contained"
                disabled={rfPerfApplying || !rfPerf}
                onClick={() => setRfPendingPayload({ blocks: rfDraft })}
              >
                {rfPerfApplying ? t('radio.rfPerfApplying') : t('radio.rfPerfApplyBlocks')}
              </Button>
            </Box>
          )}
          <Dialog open={rfPendingPayload !== null} onClose={() => setRfPendingPayload(null)} maxWidth="xs" fullWidth>
            <DialogTitle>{t('radio.rfPerfTitle', { defaultValue: '5G/4G RF Capabilities' })}</DialogTitle>
            <DialogContent>
              <Typography variant="body2" color="text.secondary">
                Applying AT+ESBP changes will execute AT+CFUN=4 → AT+CFUN=1 to renegotiate UE capabilities, briefly dropping the cellular connection (~5–10 s).
              </Typography>
            </DialogContent>
            <DialogActions>
              <Button onClick={() => setRfPendingPayload(null)}>
                {t('common.cancel', { defaultValue: 'Cancel' })}
              </Button>
              <Button
                variant="contained"
                onClick={() => {
                  const p = rfPendingPayload;
                  setRfPendingPayload(null);
                  if (p) void applyRfPerf(p);
                }}
              >
                {t('common.confirm', { defaultValue: 'Confirm' })}
              </Button>
            </DialogActions>
          </Dialog>
        </CardContent>
      </Card>

      {/* Band Lock */}
      <Card>
        <CardHeader
          title={
            <Stack direction="row" alignItems="center" spacing={0.5}>
              <span>{t('radio.bandLock')}</span>
              <HelpBadge tip={t('tips.radioBands')} />
            </Stack>
          }
          action={
            <Stack direction="row" spacing={1}>
              <Button
                size="small"
                variant="text"
                onClick={() => {
                  setSelLte([...supported.lte]);
                  setSelNr([...supported.nr]);
                  setSelUmts([...supported.umts]);
                }}
              >
                {t('common.all')}
              </Button>
              <Button
                size="small"
                variant="text"
                onClick={() => {
                  setSelLte([]);
                  setSelNr([]);
                  setSelUmts([]);
                }}
              >
                {t('common.clear')}
              </Button>
              <Button size="small" variant="contained" onClick={applyBands}>
                {t('radio.applyBands')}
              </Button>
            </Stack>
          }
        />
        <CardContent>
          {renderBandGroup('4G LTE', 'B', supported.lte, selLte, setSelLte)}
          {renderBandGroup('5G NR', 'N', supported.nr, selNr, setSelNr)}
          {renderBandGroup('3G WCDMA', 'W', supported.umts, selUmts, setSelUmts)}
        </CardContent>
      </Card>

      {/* Config Profiles & Scanner */}
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, lg: 6 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader
              title={
                <Stack direction="row" alignItems="center" spacing={0.5}>
                  <span>{t('radio.presets')}</span>
                  <HelpBadge tip={t('tips.radioProfiles')} />
                </Stack>
              }
              subheader={t('radio.profilesSubtitle')}
              action={
                <Stack direction="row" spacing={0.75} alignItems="center">
                  <input
                    ref={profileFileRef}
                    type="file"
                    accept=".json,application/json"
                    style={{ display: 'none' }}
                    onChange={(e) => {
                      const f = e.target.files?.[0];
                      if (f) void importProfileFile(f);
                      e.target.value = '';
                    }}
                  />
                  <Button
                    size="small"
                    variant="outlined"
                    startIcon={<FileUploadRoundedIcon />}
                    disabled={profileBusy}
                    onClick={() => profileFileRef.current?.click()}
                  >
                    {t('radio.importProfile')}
                  </Button>
                  <Button
                    size="small"
                    variant="contained"
                    startIcon={<AddRoundedIcon />}
                    disabled={profileBusy}
                    onClick={() => setPresetDlg(true)}
                  >
                    {t('radio.saveCurrent')}
                  </Button>
                </Stack>
              }
            />
            <CardContent>
              {presets.length === 0 ? (
                <Typography variant="body2" color="text.secondary">
                  {t('radio.profileEmpty')}
                </Typography>
              ) : (
                <Stack spacing={1}>
                  {presets.map((p) => {
                    const cfg = (p.config || {}) as Record<string, any>;
                    const isProfile = cfg.type === 'profile';
                    const tags: string[] = [];
                    if (isProfile) {
                      if (cfg.radio) tags.push('Rádio');
                      if (cfg.hardware) tags.push('Hardware');
                      if (cfg.wifi) tags.push('Wi-Fi');
                    } else if (cfg.type === 'earfcn') {
                      tags.push(`EARFCN ${cfg.earfcn ?? ''}`.trim());
                    }
                    return (
                      <Box
                        key={p.id}
                        sx={{
                          p: 1.25,
                          borderRadius: 3,
                          bgcolor: theme.m3.surfaceContainer,
                          display: 'flex',
                          justifyContent: 'space-between',
                          alignItems: 'center',
                          gap: 1,
                        }}
                      >
                        <Box sx={{ minWidth: 0 }}>
                          <Stack direction="row" spacing={0.5} alignItems="center" flexWrap="wrap" useFlexGap>
                            <Typography variant="body2" fontWeight={600}>
                              {p.name}
                            </Typography>
                            {tags.map((tg) => (
                              <Chip key={tg} size="small" variant="outlined" label={tg} sx={{ height: 19, fontSize: '0.66rem' }} />
                            ))}
                          </Stack>
                          {p.description && (
                            <Typography variant="caption" color="text.secondary" display="block">
                              {p.description}
                            </Typography>
                          )}
                        </Box>
                        <Stack direction="row" spacing={0.25} flexShrink={0}>
                          <HelpTip tip={t('common.apply')}>
                            <IconButton size="small" color="primary" disabled={profileBusy} onClick={() => applyPreset(p.id)}>
                              <PlayArrowRoundedIcon fontSize="small" />
                            </IconButton>
                          </HelpTip>
                          <HelpTip tip={t('radio.exportProfile')}>
                            <IconButton size="small" disabled={profileBusy} onClick={() => exportProfile(p.id)}>
                              <FileDownloadRoundedIcon fontSize="small" />
                            </IconButton>
                          </HelpTip>
                          <HelpTip tip={t('common.delete')}>
                            <IconButton size="small" color="error" disabled={profileBusy} onClick={() => deletePreset(p.id)}>
                              <DeleteOutlineRoundedIcon fontSize="small" />
                            </IconButton>
                          </HelpTip>
                        </Stack>
                      </Box>
                    );
                  })}
                </Stack>
              )}
            </CardContent>
          </Card>
        </Grid>

        <Grid size={{ xs: 12, lg: 6 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader title={t('radio.scanner')} />
            <CardContent>
              <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap mb={1.5}>
                <TextField
                  size="small"
                  label={t('radio.bandsList')}
                  value={scanBands}
                  onChange={(e) => setScanBands(e.target.value)}
                  sx={{ width: 150 }}
                />
                <TextField
                  size="small"
                  type="number"
                  label={t('radio.dwell')}
                  value={scanDwell}
                  onChange={(e) => setScanDwell(e.target.value)}
                  slotProps={{ htmlInput: { step: 0.5, min: 2, max: 12 } }}
                  sx={{ width: 95 }}
                />
                <Button size="small" variant="contained" onClick={runBandScan} disabled={scanning}>
                  {t('radio.scanBands')}
                </Button>
                <Button size="small" variant="outlined" onClick={runOperatorScan} disabled={scanning}>
                  {t('radio.scanOperators')}
                </Button>
              </Stack>
              <ConsoleBox maxHeight={210}>{scanOut}</ConsoleBox>
            </CardContent>
          </Card>
        </Grid>
      </Grid>

      <Dialog open={presetDlg} onClose={() => !profileBusy && setPresetDlg(false)} maxWidth="xs" fullWidth>
        <DialogTitle>{t('radio.saveCurrent')}</DialogTitle>
        <DialogContent>
          <Stack spacing={1.5} sx={{ mt: 1 }}>
            <TextField
              autoFocus
              size="small"
              fullWidth
              label={t('radio.profileName')}
              value={presetName}
              onChange={(e) => setPresetName(e.target.value)}
              onKeyDown={(e) => e.key === 'Enter' && captureProfile()}
            />
            <TextField
              size="small"
              fullWidth
              label={t('radio.profileDesc')}
              value={presetDesc}
              onChange={(e) => setPresetDesc(e.target.value)}
            />
            <Box>
              <Typography variant="caption" color="text.secondary" fontWeight={600} display="block" mb={0.5}>
                {t('radio.profileSections')}
              </Typography>
              <Stack spacing={0}>
                <FormControlLabel
                  control={<Checkbox size="small" checked={profRadio} onChange={(e) => setProfRadio(e.target.checked)} />}
                  label={<Typography variant="body2">{t('radio.profileSectionRadio')}</Typography>}
                />
                <FormControlLabel
                  control={<Checkbox size="small" checked={profHardware} onChange={(e) => setProfHardware(e.target.checked)} />}
                  label={<Typography variant="body2">{t('radio.profileSectionHardware')}</Typography>}
                />
                <FormControlLabel
                  control={<Checkbox size="small" checked={profWifi} onChange={(e) => setProfWifi(e.target.checked)} />}
                  label={<Typography variant="body2">{t('radio.profileSectionWifi')}</Typography>}
                />
              </Stack>
            </Box>
            <Typography variant="caption" color="text.secondary">
              {t('radio.profileNoSecretsHint')}
            </Typography>
          </Stack>
        </DialogContent>
        <DialogActions sx={{ px: 3, pb: 2 }}>
          <Button onClick={() => setPresetDlg(false)} disabled={profileBusy}>{t('common.cancel')}</Button>
          <Button variant="contained" disabled={profileBusy || !presetName.trim()} onClick={captureProfile}>
            {t('common.save')}
          </Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
};
