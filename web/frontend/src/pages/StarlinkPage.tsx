import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  Button,
  Card,
  CardContent,
  CardHeader,
  Chip,
  FormControlLabel,
  Grid2 as Grid,
  Stack,
  Switch,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  TextField,
  Typography,
  useTheme,
} from '@mui/material';
import RefreshRoundedIcon from '@mui/icons-material/RefreshRounded';
import { useTranslation } from 'react-i18next';
import { apiFetch, isModemError } from '../api/client';
import { CatalogAutocomplete } from '../components/CatalogAutocomplete';
import { ConsoleBox } from '../components/ConsoleBox';
import { useApp } from '../context/AppContext';
import { AC_APN, AC_PLMN } from '../data/catalogs';
import type { StarlinkPass } from '../types/api';

export const StarlinkPage: React.FC = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const { bootstrap, telemetry, satAudio, setSatAudio, notify, refreshNow, restoreNormalQuick } = useApp();

  const [earfcn, setEarfcn] = useState('3425');
  const [plmn, setPlmn] = useState('72435');
  const [apn, setApn] = useState('zap.vivo.com.br');
  const [ipv4Only, setIpv4Only] = useState(true);
  const [fastPdn, setFastPdn] = useState(true);
  const [pauseMdog, setPauseMdog] = useState(true);
  const [forcePlmn, setForcePlmn] = useState(false);
  const [keepalive, setKeepalive] = useState(true);
  const [passes, setPasses] = useState<StarlinkPass[]>([]);
  const [busy, setBusy] = useState(false);
  const cfgSyncedRef = useRef(false);

  useEffect(() => {
    if (cfgSyncedRef.current) return;
    const s = bootstrap?.settings;
    if (!s) return;
    cfgSyncedRef.current = true;
    if (s.starlink_earfcn) setEarfcn(s.starlink_earfcn);
    if (s.starlink_plmn) setPlmn(s.starlink_plmn);
    if (s.starlink_apn) setApn(s.starlink_apn);
    setIpv4Only(s.starlink_ipv4_only !== '0');
    setForcePlmn(s.starlink_force_plmn === '1');
    setFastPdn(s.starlink_fast_pdn !== '0');
    setPauseMdog(s.starlink_pause_mobiledog !== '0');
    setKeepalive(s.starlink_keepalive !== '0');
  }, [bootstrap]);

  const loadHistory = useCallback(async () => {
    try {
      const r = await apiFetch<{ passes: StarlinkPass[] }>('/api/starlink/status');
      setPasses(r.passes || []);
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [notify]);

  useEffect(() => {
    loadHistory();
  }, [loadHistory]);

  const sl = telemetry?.starlink || bootstrap?.starlink || {};

  const handleActivate = async () => {
    const earfcnNum = parseInt(earfcn, 10);
    if (Number.isNaN(earfcnNum) || earfcnNum < 0 || earfcnNum > 262143) {
      notify('EARFCN inválido (0–262143)', 'warning');
      return;
    }
    const cleanPlmn = plmn.trim();
    if (!/^\d{5,6}$/.test(cleanPlmn)) {
      notify('PLMN inválido (5 ou 6 dígitos, ex.: 72435)', 'warning');
      return;
    }
    const cleanApn = apn.trim();
    if (!cleanApn) {
      notify('APN obrigatória', 'warning');
      return;
    }
    setBusy(true);
    try {
      const body = {
        earfcn: earfcnNum,
        plmn: cleanPlmn,
        apn: cleanApn,
        ipv4_only: ipv4Only,
        force_plmn: forcePlmn,
        fast_pdn: fastPdn,
        pause_mobiledog: pauseMdog,
        keepalive,
      };
      await apiFetch('/api/starlink/activate', { method: 'POST', body: JSON.stringify(body) });
      notify(`Starlink armed (EARFCN ${body.earfcn})`, 'success');
      await refreshNow();
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const handleTriggerPdn = async () => {
    try {
      const r = await apiFetch(`/api/starlink/trigger-pdn?apn=${encodeURIComponent(apn.trim() || 'zap.vivo.com.br')}`, {
        method: 'POST',
      });
      const failed = isModemError(r.output);
      notify(`PDN: ${r.output || 'OK'}`, failed ? 'error' : 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const logText = sl.actions_log?.length
    ? sl.actions_log
        .map((x) => `[${new Date(x.ts * 1000).toLocaleTimeString(undefined, { hour12: false })}] ${x.msg}`)
        .join('\n')
    : t('common.ready');

  return (
    <Stack spacing={2}>
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, lg: 7 }}>
          <Card>
            <CardHeader
              title={t('starlink.title')}
              action={
                <Stack direction="row" spacing={0.75} alignItems="center">
                  {sl.current_enb_id ? (
                    <Chip
                      size="small"
                      label={`Satélite eNB ${sl.current_enb_id}`}
                      sx={{
                        fontFamily: theme.m3.monoFont,
                        fontWeight: 600,
                        bgcolor: theme.m3.tertiaryContainer,
                        color: theme.m3.onTertiaryContainer,
                      }}
                    />
                  ) : null}
                  <Chip
                    size="small"
                    label={
                      sl.satellite_has_ip
                        ? t('overview.satWithIp')
                        : sl.satellite_detected
                          ? t('overview.satellite')
                          : sl.active
                            ? t('overview.hunting')
                            : t('common.inactive')
                    }
                    sx={{
                      bgcolor: sl.satellite_detected
                        ? theme.m3.successContainer
                        : sl.active
                          ? theme.m3.infoContainer
                          : theme.m3.surfaceContainerHigh,
                      color: sl.satellite_detected
                        ? theme.m3.onSuccessContainer
                        : sl.active
                          ? theme.m3.onInfoContainer
                          : theme.m3.onSurfaceVariant,
                    }}
                  />
                </Stack>
              }
            />
            <CardContent>
              <Grid container spacing={1.5} mb={2}>
                <Grid size={{ xs: 12, sm: 4 }}>
                  <TextField
                    size="small"
                    type="number"
                    fullWidth
                    label={t('starlink.earfcn')}
                    value={earfcn}
                    onChange={(e) => setEarfcn(e.target.value)}
                  />
                </Grid>
                <Grid size={{ xs: 12, sm: 4 }}>
                  <CatalogAutocomplete
                    label={t('starlink.plmn')}
                    value={plmn}
                    onChange={(v) => setPlmn(v)}
                    options={AC_PLMN}
                  />
                </Grid>
                <Grid size={{ xs: 12, sm: 4 }}>
                  <CatalogAutocomplete
                    label={t('starlink.apn')}
                    value={apn}
                    onChange={(v) => setApn(v)}
                    options={AC_APN}
                  />
                </Grid>
              </Grid>

              <Stack spacing={0.5} mb={2}>
                <FormControlLabel
                  control={<Switch size="small" checked={ipv4Only} onChange={(e) => setIpv4Only(e.target.checked)} />}
                  label={
                    <span>
                      <Typography variant="body2" component="span" fontWeight={500}>
                        {t('starlink.ipv4Only')}
                      </Typography>
                      <Typography variant="caption" color="text.secondary" sx={{ ml: 1 }}>
                        {t('starlink.ipv4OnlyHint')}
                      </Typography>
                    </span>
                  }
                />
                <FormControlLabel
                  control={<Switch size="small" checked={fastPdn} onChange={(e) => setFastPdn(e.target.checked)} />}
                  label={
                    <span>
                      <Typography variant="body2" component="span" fontWeight={500}>
                        {t('starlink.fastPdn')}
                      </Typography>
                      <Typography variant="caption" color="text.secondary" sx={{ ml: 1 }}>
                        {t('starlink.fastPdnHint')}
                      </Typography>
                    </span>
                  }
                />
                <FormControlLabel
                  control={<Switch size="small" checked={pauseMdog} onChange={(e) => setPauseMdog(e.target.checked)} />}
                  label={
                    <span>
                      <Typography variant="body2" component="span" fontWeight={500}>
                        {t('starlink.pauseMdog')}
                      </Typography>
                      <Typography variant="caption" color="text.secondary" sx={{ ml: 1 }}>
                        {t('starlink.pauseMdogHint')}
                      </Typography>
                    </span>
                  }
                />
                <Stack direction="row" spacing={2} flexWrap="wrap">
                  <FormControlLabel
                    control={<Switch size="small" checked={forcePlmn} onChange={(e) => setForcePlmn(e.target.checked)} />}
                    label={<Typography variant="body2">{t('starlink.forcePlmn')}</Typography>}
                  />
                  <FormControlLabel
                    control={<Switch size="small" checked={keepalive} onChange={(e) => setKeepalive(e.target.checked)} />}
                    label={<Typography variant="body2">{t('starlink.keepalive')}</Typography>}
                  />
                  <FormControlLabel
                    control={<Switch size="small" checked={satAudio} onChange={(e) => setSatAudio(e.target.checked)} />}
                    label={<Typography variant="body2">{t('overview.audioAlert')}</Typography>}
                  />
                </Stack>
              </Stack>

              <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                <Button variant="contained" onClick={handleActivate} disabled={busy}>
                  {t('starlink.activate')}
                </Button>
                <Button variant="outlined" onClick={handleTriggerPdn}>
                  {t('starlink.triggerPdn')}
                </Button>
                <Button variant="outlined" color="success" onClick={() => restoreNormalQuick()}>
                  {t('starlink.restoreNormal')}
                </Button>
                <Button variant="outlined" onClick={() => restoreNormalQuick('auto')}>
                  {t('starlink.restoreAuto')}
                </Button>
              </Stack>
            </CardContent>
          </Card>
        </Grid>

        <Grid size={{ xs: 12, lg: 5 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader title={t('starlink.actionsLog')} />
            <CardContent>
              <ConsoleBox maxHeight={290} minHeight={240}>
                {logText}
              </ConsoleBox>
            </CardContent>
          </Card>
        </Grid>
      </Grid>

      <Card>
        <CardHeader
          title={t('starlink.passHistory')}
          action={
            <Button size="small" startIcon={<RefreshRoundedIcon />} onClick={loadHistory}>
              {t('common.refresh')}
            </Button>
          }
        />
        <TableContainer>
          <Table size="small">
            <TableHead>
              <TableRow>
                <TableCell>#</TableCell>
                <TableCell>{t('starlink.started')}</TableCell>
                <TableCell>{t('starlink.duration')}</TableCell>
                <TableCell>EARFCN</TableCell>
                <TableCell>PLMN</TableCell>
                <TableCell>{t('starlink.satellitesEnb')}</TableCell>
                <TableCell>{t('starlink.pcis')}</TableCell>
                <TableCell>{t('starlink.bestRsrp')}</TableCell>
                <TableCell>{t('starlink.bestSinr')}</TableCell>
                <TableCell>{t('starlink.ip')}</TableCell>
                <TableCell>{t('starlink.attachMs')}</TableCell>
              </TableRow>
            </TableHead>
            <TableBody>
              {!passes.length ? (
                <TableRow>
                  <TableCell colSpan={11} align="center" sx={{ py: 2.5, color: 'text.secondary' }}>
                    {t('starlink.noPasses')}
                  </TableCell>
                </TableRow>
              ) : (
                passes.map((p) => (
                  <TableRow key={p.id}>
                    <TableCell>{p.id}</TableCell>
                    <TableCell>{new Date(p.started_at * 1000).toLocaleString()}</TableCell>
                    <TableCell>{p.ended_at ? `${Math.round(p.ended_at - p.started_at)}s` : t('common.active')}</TableCell>
                    <TableCell sx={{ fontFamily: theme.m3.monoFont }}>{p.earfcn}</TableCell>
                    <TableCell sx={{ fontFamily: theme.m3.monoFont }}>{p.plmn || '-'}</TableCell>
                    <TableCell sx={{ fontFamily: theme.m3.monoFont, fontWeight: 600 }}>
                      {(p.enb_ids || []).join(', ') || '-'}
                    </TableCell>
                    <TableCell sx={{ fontFamily: theme.m3.monoFont }}>{(p.pcis || []).join(', ') || '-'}</TableCell>
                    <TableCell sx={{ fontFamily: theme.m3.monoFont }}>{p.best_rsrp ?? '-'}</TableCell>
                    <TableCell sx={{ fontFamily: theme.m3.monoFont }}>{p.best_sinr ?? '-'}</TableCell>
                    <TableCell sx={{ fontFamily: theme.m3.monoFont }}>{p.got_ip ? p.ipv4 || 'OK' : '-'}</TableCell>
                    <TableCell sx={{ fontFamily: theme.m3.monoFont }}>{p.attach_ms ?? '-'}</TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        </TableContainer>
      </Card>
    </Stack>
  );
};
