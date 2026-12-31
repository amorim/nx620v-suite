import React, { useCallback, useEffect, useRef, useState } from 'react';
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
  MenuItem,
  Select,
  Stack,
  Switch,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  TextField,
  ToggleButton,
  ToggleButtonGroup,
  Typography,
  useTheme,
} from '@mui/material';
import RefreshRoundedIcon from '@mui/icons-material/RefreshRounded';
import DownloadRoundedIcon from '@mui/icons-material/DownloadRounded';
import { useTranslation } from 'react-i18next';
import { apiFetch, getUiPin, isApiSuccess } from '../api/client';
import { CatalogAutocomplete } from '../components/CatalogAutocomplete';
import { ConsoleBox } from '../components/ConsoleBox';
import { HelpBadge } from '../components/HelpTip';
import { useApp } from '../context/AppContext';
import { AC_DIAG_TARGETS, AC_PCAP_BPF, AC_PCAP_IFACE } from '../data/catalogs';

export const HardwarePage: React.FC = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const {
    bootstrap,
    telemetry,
    confirmDanger,
    confirmRevertAllMods,
    notify,
    refreshNow,
  } = useApp();

  // Fan curve inputs
  const [fanLow, setFanLow] = useState('55');
  const [fanMid, setFanMid] = useState('65');
  const [fanTurbo, setFanTurbo] = useState('72');
  const [fanHyst, setFanHyst] = useState('3');
  const fanCfgSyncedRef = useRef(false);
  const pcapIfaceTouchedRef = useRef(false);

  // Privacy
  const [privacy, setPrivacy] = useState<any>(null);

  // LEDs
  const [leds, setLeds] = useState<Array<{ name: string; brightness: number; max_brightness: number; trigger: string; triggers: string[] }>>([]);

  // PCAP & Net
  const [pcapIface, setPcapIface] = useState('ccmni2');
  const [pcapDur, setPcapDur] = useState('10');
  const [pcapBpf, setPcapBpf] = useState('');
  const [hwNetOut, setHwNetOut] = useState('--');

  // Suites overview
  const [overview, setOverview] = useState<any>(null);

  // Diagnostics
  const [diagTool, setDiagTool] = useState('ping');
  const [diagTarget, setDiagTarget] = useState('1.1.1.1');
  const [diagIface, setDiagIface] = useState('');
  const [diagOut, setDiagOut] = useState('--');
  const [diagBusy, setDiagBusy] = useState(false);

  // MediaTek Diag Stream (TCP)
  const [diagStream, setDiagStream] = useState<{
    running: boolean;
    listening: boolean;
    ip: string;
    port: number;
    endpoint: string;
  } | null>(null);
  const [diagStreamPort, setDiagStreamPort] = useState('10001');
  const [diagStreamBusy, setDiagStreamBusy] = useState(false);

  useEffect(() => {
    if (fanCfgSyncedRef.current) return;
    const fc = telemetry?.fan?.config || bootstrap?.fan?.config;
    if (!fc) return;
    fanCfgSyncedRef.current = true;
    setFanLow(String(fc.temp_low ?? 55));
    setFanMid(String(fc.temp_mid ?? 65));
    setFanTurbo(String(fc.temp_turbo ?? 72));
    setFanHyst(String(fc.hysteresis ?? 3));
  }, [bootstrap?.fan?.config, telemetry?.fan?.config]);

  useEffect(() => {
    if (!pcapIfaceTouchedRef.current && telemetry?.wan_iface) {
      setPcapIface(telemetry.wan_iface);
    }
  }, [telemetry?.wan_iface]);

  const loadLeds = useCallback(async () => {
    try {
      const r = await apiFetch('/api/hw/leds');
      setLeds(r.leds || []);
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [notify]);

  const loadPrivacy = useCallback(async () => {
    try {
      setPrivacy(await apiFetch('/api/suites/privacy'));
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [notify]);

  const loadSuitesOverview = useCallback(async () => {
    try {
      setOverview(await apiFetch('/api/suites/overview'));
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [notify]);

  const loadDiagStream = useCallback(async () => {
    try {
      const r = await apiFetch('/api/suites/diag-stream');
      setDiagStream(r);
      if (r?.port) setDiagStreamPort(String(r.port));
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [notify]);

  useEffect(() => {
    loadLeds();
    loadPrivacy();
    loadSuitesOverview();
    loadDiagStream();
  }, [loadLeds, loadPrivacy, loadSuitesOverview, loadDiagStream]);

  const fan = telemetry?.fan || bootstrap?.fan;
  const fanToggleVal = fan?.mode === 'curve' ? 'curve' : fan?.mode === 'factory' ? 'factory' : String(fan?.gear ?? 0);

  const setFanMode = async (val: string | null) => {
    if (!val) return;
    try {
      const body =
        val === 'curve' || val === 'factory'
          ? { mode: val }
          : { mode: 'manual', manual_gear: parseInt(val, 10) };
      const r = await apiFetch('/api/fan/config', { method: 'POST', body: JSON.stringify(body) });
      notify(`Cooler → ${r.mode.toUpperCase()} (${r.gear_name} ${r.pct}%)`, 'success');
      refreshNow();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const saveFanCurve = async () => {
    const low = parseFloat(fanLow);
    const mid = parseFloat(fanMid);
    const turbo = parseFloat(fanTurbo);
    const hyst = parseFloat(fanHyst);
    if (![low, mid, turbo, hyst].every(Number.isFinite) || low < 20 || turbo > 105 || !(low < mid && mid < turbo) || hyst < 0.5 || hyst > 15) {
      notify('Curva térmica inválida (exige 20 ≤ LOW < MID < TURBO ≤ 105 °C e histerese 0.5–15 °C)', 'warning');
      return;
    }
    try {
      const r = await apiFetch('/api/fan/config', {
        method: 'POST',
        body: JSON.stringify({
          mode: 'curve',
          temp_low: low,
          temp_mid: mid,
          temp_turbo: turbo,
          hysteresis: hyst,
        }),
      });
      notify(`Curve saved (${r.gear_name} ${r.pct}%)`, 'success');
      refreshNow();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const extractPrivErrors = (r: any): string => {
    const errs: string[] = [];
    if (Array.isArray(r?.errors)) errs.push(...r.errors.map(String));
    if (r?.tr181_results && typeof r.tr181_results === 'object') {
      for (const [k, v] of Object.entries<any>(r.tr181_results)) {
        if (v && (v.ok === false || v.success === false)) errs.push(`${k}: ${v.error || 'err'}`);
      }
    }
    return errs.join(', ');
  };

  const disablePrivacy = async () => {
    try {
      const r = await apiFetch('/api/suites/privacy/disable', { method: 'POST' });
      setPrivacy(r.status);
      const errTxt = extractPrivErrors(r);
      const ok = isApiSuccess(r) && !errTxt;
      notify(
        ok ? 'External telemetry & auto-updates disabled' : `Partial privacy lock (${errTxt || 'error'})`,
        ok ? 'success' : 'warning'
      );
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const revertPrivacy = async () => {
    try {
      const r = await apiFetch('/api/suites/privacy/revert', { method: 'POST' });
      setPrivacy(r.status);
      const errTxt = extractPrivErrors(r);
      const ok = isApiSuccess(r) && !errTxt;
      notify(
        ok ? 'Telemetry & daemons reverted' : `Partial revert (${errTxt || 'error'})`,
        ok ? 'success' : 'warning'
      );
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const setLed = async (name: string, brightness: number | null, trigger: string | null) => {
    try {
      await apiFetch('/api/hw/leds', { method: 'POST', body: JSON.stringify({ name, brightness, trigger }) });
      loadLeds();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const ctrlMobiledog = async (action: string) => {
    try {
      const r = await apiFetch(`/api/hw/mobiledog?action=${action}`, { method: 'POST' });
      const ok = isApiSuccess(r);
      notify(`mobiledog ${action}: ${r.output || (ok ? 'OK' : 'error')}`, ok ? 'success' : 'error');
      await refreshNow();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const renewSsh = async () => {
    try {
      await apiFetch('/api/hw/ssh-renew?restart=false', { method: 'POST' });
      notify('SSH renewed', 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const downloadPcap = () => {
    const pin = getUiPin();
    const rawDur = parseInt(pcapDur, 10);
    const durClamped = String(Number.isFinite(rawDur) ? Math.max(1, Math.min(60, rawDur)) : 10);
    const qs = new URLSearchParams({
      interface: pcapIface.trim() || telemetry?.wan_iface || 'ccmni2',
      duration: durClamped,
      bpf: pcapBpf.trim(),
    });
    if (pin) qs.set('pin', pin);
    notify('Capturing .pcap...', 'info');
    window.open(`/api/hw/pcap?${qs.toString()}`, '_blank');
  };

  const loadHwNet = async (view: 'binded' | 'unbinded' | 'ifaces') => {
    setHwNetOut(t('common.loading'));
    try {
      const r =
        view === 'ifaces'
          ? await apiFetch('/api/hw/interfaces')
          : await apiFetch(`/api/hw/hwnat?view=${view}`);
      setHwNetOut(r.raw || '--');
    } catch (e) {
      setHwNetOut((e as Error).message);
    }
  };

  const setCpuGov = async (governor: string) => {
    try {
      const r = await apiFetch('/api/suites/cpu-governor', { method: 'POST', body: JSON.stringify({ governor }) });
      const ok = isApiSuccess(r);
      notify(`CPU → ${r.governor} (${r.cur_mhz ?? '--'} MHz)`, ok ? 'success' : 'error');
      loadSuitesOverview();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const setHwnat = async (enabled: boolean) => {
    try {
      const r = await apiFetch('/api/suites/hwnat', { method: 'POST', body: JSON.stringify({ enabled }) });
      const ok = isApiSuccess(r);
      notify(`HWNAT → ${enabled ? 'ON' : 'OFF'}`, ok ? 'success' : 'error');
      loadSuitesOverview();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const setSwitchOpt = async (body: { hw_led?: number; port_mirror?: number }) => {
    try {
      const r = await apiFetch('/api/suites/switch', { method: 'POST', body: JSON.stringify(body) });
      const ok = isApiSuccess(r);
      notify(ok ? 'Switch updated' : 'Switch update failed', ok ? 'success' : 'error');
      loadSuitesOverview();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const runPowerAction = async (action: string) => {
    try {
      const r = await apiFetch('/api/suites/power', { method: 'POST', body: JSON.stringify({ action }) });
      notify(`${action}: OK`, 'success');
      if (r.output) setHwNetOut(typeof r.output === 'string' ? r.output : JSON.stringify(r.output, null, 2));
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const runDiag = async () => {
    setDiagBusy(true);
    setDiagOut(t('common.loading'));
    try {
      const r = await apiFetch('/api/suites/diag', {
        method: 'POST',
        body: JSON.stringify({ tool: diagTool, target: diagTarget.trim(), iface: diagIface.trim(), count: 4 }),
      });
      setDiagOut(`$ ${r.cmd}\n\n${r.output}`);
    } catch (e) {
      setDiagOut((e as Error).message);
    } finally {
      setDiagBusy(false);
    }
  };

  const toggleDiagStream = async (enabled: boolean) => {
    setDiagStreamBusy(true);
    try {
      const portNum = parseInt(diagStreamPort, 10) || 10001;
      const r = await apiFetch('/api/suites/diag-stream', {
        method: 'POST',
        body: JSON.stringify({ enabled, port: portNum }),
      });
      setDiagStream(r);
      if (r?.port) setDiagStreamPort(String(r.port));
      notify(
        r.listening
          ? `Diag TCP → ${r.endpoint}`
          : enabled
            ? 'Diag stream started (waiting for port)'
            : 'Diag stream stopped',
        'success'
      );
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setDiagStreamBusy(false);
    }
  };

  const throt = telemetry?.throttling;
  const thermals = telemetry?.thermals || {};
  const tr181Priv = privacy?.tr181 || {};
  const privItems: [string, unknown][] = [
    ['CWMP', tr181Priv.enableCWMP],
    ['PeriodicInform', tr181Priv.periodicInformEnable],
    ['FwCheck', tr181Priv.fwCheckEnable],
    ['FwAuto', tr181Priv.fwAutoUpgradeEnable],
    ['FwForce', tr181Priv.fwForceUpgradeEnable],
    ['BulkData', tr181Priv.bulkDataEnable],
  ];

  const cpu = overview?.cpufreq || {};
  const ethPorts: Array<any> = overview?.ethernet_ports || telemetry?.system?.eth_ports || [];
  const ct = overview?.conntrack || {};
  const sw = overview?.switch_rtl8367s || {};

  const lanRows: Array<{ ip: string; mac: string; info: string; tag: string }> = [];
  (overview?.dhcp_clients || []).forEach((cl: any) =>
    lanRows.push({
      ip: cl.IPAddress || cl.ipAddress || '-',
      mac: cl.chaddr || cl.MACAddress || '-',
      info: cl.hostName || 'DHCP',
      tag: 'DHCP',
    })
  );
  (overview?.arp || []).forEach((a: any) =>
    lanRows.push({ ip: a.ip, mac: a.mac, info: a.dev, tag: `ARP ${a.flags}` })
  );

  const storageText = overview
    ? `=== Storage ===\n${(overview.storage || [])
        .map((s: any) => `${String(s.mount).padEnd(7)} ${s.used_mb}/${s.total_mb} MB (${s.use_pct}) free: ${s.avail_mb} MB`)
        .join('\n')}\n\n=== MTD A/B ===\n${overview.mtd_slots || '--'}`
    : '--';

  return (
    <Stack spacing={2}>
      {/* Fan / Cooler */}
      <Card>
        <CardHeader
          title={
            <Stack direction="row" alignItems="center" spacing={0.5}>
              <span>{t('hardware.coolerTitle')}</span>
              <HelpBadge tip={t('tips.hwFanMode')} />
            </Stack>
          }
          subheader={
            fan
              ? `${(fan.mode || '--').toUpperCase()} · ${fan.gear_name} (${fan.pct}%) · Peak ${fan.peak_temp ?? '--'} °C (${fan.peak_sensor || '-'})`
              : undefined
          }
        />
        <CardContent>
          <Stack spacing={2}>
            <Box sx={{ maxWidth: '100%' }}>
              <ToggleButtonGroup
                size="small"
                exclusive
                value={fanToggleVal}
                onChange={(_e, v) => setFanMode(v)}
                sx={{
                  flexWrap: 'wrap',
                  gap: 0.75,
                  '& .MuiToggleButtonGroup-grouped': {
                    border: '1px solid',
                    borderColor: 'divider',
                    borderRadius: '8px !important',
                    px: 1.25,
                    whiteSpace: 'nowrap',
                  },
                }}
              >
                <ToggleButton value="0">{t('hardware.gearOff')} (0%)</ToggleButton>
                <ToggleButton value="1">{t('hardware.gearLow')} (35%)</ToggleButton>
                <ToggleButton value="2">{t('hardware.gearMid')} (70%)</ToggleButton>
                <ToggleButton value="3">{t('hardware.gearTurbo')} (100%)</ToggleButton>
                <ToggleButton value="curve">{t('hardware.curve')}</ToggleButton>
                <ToggleButton value="factory">{t('hardware.factory')}</ToggleButton>
              </ToggleButtonGroup>
            </Box>

            <Stack direction="row" spacing={1.5} alignItems="center" flexWrap="wrap" useFlexGap>
              <TextField size="small" type="number" label="LOW ≥ (°C)" value={fanLow} onChange={(e) => setFanLow(e.target.value)} sx={{ width: 110 }} />
              <TextField size="small" type="number" label="MID ≥ (°C)" value={fanMid} onChange={(e) => setFanMid(e.target.value)} sx={{ width: 110 }} />
              <TextField size="small" type="number" label="TURBO ≥ (°C)" value={fanTurbo} onChange={(e) => setFanTurbo(e.target.value)} sx={{ width: 115 }} />
              <TextField
                size="small"
                type="number"
                label={t('hardware.hysteresis')}
                value={fanHyst}
                onChange={(e) => setFanHyst(e.target.value)}
                slotProps={{ htmlInput: { step: 0.5 } }}
                sx={{ width: 120 }}
              />
              <Button size="small" variant="contained" onClick={saveFanCurve}>
                {t('hardware.saveCurve')}
              </Button>
            </Stack>
          </Stack>
        </CardContent>
      </Card>

      {/* Privacy & Auto-Updates */}
      <Card>
        <CardHeader
          title={
            <Stack direction="row" alignItems="center" spacing={0.5}>
              <span>{t('hardware.privacyTitle')}</span>
              <HelpBadge tip={t('tips.hwPrivacy')} />
            </Stack>
          }
          action={
            <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
              {privacy && (
                <Chip
                  size="small"
                  label={privacy.locked ? t('hardware.privacyBlocked') : t('hardware.privacyDefault')}
                  sx={{
                    bgcolor: privacy.locked ? theme.m3.successContainer : theme.m3.surfaceContainerHigh,
                    color: privacy.locked ? theme.m3.onSuccessContainer : theme.m3.onSurfaceVariant,
                  }}
                />
              )}
              <Button size="small" variant="contained" color="error" onClick={disablePrivacy}>
                {t('hardware.disableTelemetry')}
              </Button>
              <Button size="small" variant="outlined" color="success" onClick={revertPrivacy}>
                {t('hardware.revertTelemetry')}
              </Button>
              <Button size="small" onClick={loadPrivacy}>
                {t('common.read')}
              </Button>
            </Stack>
          }
        />
        <CardContent>
          <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap mb={1}>
            {privItems.map(([k, v]) => {
              const s = v == null ? '-' : String(v);
              const off = s === '0';
              const labelVal = off ? 'OFF' : s === '1' ? 'ON' : s;
              return (
                <Chip
                  key={k}
                  size="small"
                  label={`${k}: ${labelVal}`}
                  sx={{
                    bgcolor: off ? theme.m3.successContainer : theme.m3.surfaceContainerHigh,
                    color: off ? theme.m3.onSuccessContainer : theme.m3.onSurfaceVariant,
                  }}
                />
              );
            })}
          </Stack>
          <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
            {(privacy?.daemons || []).map((dm: any) => {
              const pausedOrOff = !dm.running || dm.paused;
              return (
                <Chip
                  key={dm.name}
                  size="small"
                  variant="outlined"
                  label={`${dm.name}: ${!dm.running ? 'OFF' : dm.paused ? 'PAUSED' : 'ON'}`}
                  color={pausedOrOff ? 'success' : 'default'}
                />
              );
            })}
          </Stack>
        </CardContent>
      </Card>

      {/* Thermal Throttling & Sensors */}
      <Card>
        <CardHeader
          title={
            <Stack direction="row" alignItems="center" spacing={0.5}>
              <span>{t('hardware.throttlingTitle')}</span>
              <HelpBadge tip={t('tips.throttleStatus')} />
            </Stack>
          }
          subheader={
            throt
              ? (() => {
                  const tr = throt.trips || {};
                  const pickTrip = (k: string, fb: string) => {
                    const list = tr[k];
                    if (Array.isArray(list) && list.length) {
                      const t0 = Math.min(...list.map((x) => x.temp_c));
                      return `${Math.round(t0)}°C`;
                    }
                    return fb;
                  };
                  return `CPU Cap: ${throt.cpu_scaling_max_mhz ?? '--'}/${throt.cpu_hw_max_mhz ?? '--'} MHz${throt.cpu_capped ? ' [CAPPED]' : ''} · Trips: SoC ${pickTrip('soc_max', '95°C')} · PA ${pickTrip('nrpa_ntc', '97°C')} · MD ${pickTrip('md_5g', '110°C')}`;
                })()
              : undefined
          }
          action={
            throt && (
              <Chip
                size="small"
                label={
                  throt.state === 'throttling'
                    ? `ACTIVE (${throt.active_count}/${throt.total_devices})`
                    : throt.state === 'warning'
                      ? 'TRM WARN'
                      : throt.state === 'unknown' || !throt.total_devices
                        ? 'N/A (0)'
                        : `OK (0/${throt.total_devices})`
                }
                sx={{
                  bgcolor:
                    throt.state === 'throttling'
                      ? theme.m3.errorContainer
                      : throt.state === 'warning'
                        ? theme.m3.warningContainer
                        : throt.state === 'unknown' || !throt.total_devices
                          ? theme.m3.surfaceContainerHigh
                          : theme.m3.successContainer,
                  color:
                    throt.state === 'throttling'
                      ? theme.m3.onErrorContainer
                      : throt.state === 'warning'
                        ? theme.m3.onWarningContainer
                        : throt.state === 'unknown' || !throt.total_devices
                          ? theme.m3.onSurfaceVariant
                          : theme.m3.onSuccessContainer,
                }}
              />
            )
          }
        />
        <CardContent>
          {throt?.devices && throt.devices.length > 0 && (
            <Grid container spacing={1} mb={2}>
              {throt.devices.map((d) => (
                <Grid key={d.id} size={{ xs: 6, sm: 4, md: 3, lg: 2 }}>
                  <Box
                    sx={{
                      p: 1,
                      borderRadius: 2.5,
                      bgcolor: d.active ? theme.m3.errorContainer : theme.m3.surfaceContainer,
                      color: d.active ? theme.m3.onErrorContainer : theme.m3.onSurface,
                    }}
                  >
                    <Typography variant="caption" color={d.active ? 'inherit' : 'text.secondary'} display="block" noWrap>
                      {d.label}
                    </Typography>
                    <Typography variant="body2" fontWeight={700} sx={{ fontFamily: theme.m3.monoFont }}>
                      {d.cur_state ?? '-'}/{d.max_state ?? '-'}
                    </Typography>
                    <Typography variant="caption" sx={{ opacity: 0.8, fontSize: '0.68rem' }} noWrap display="block">
                      {d.trip || d.type}
                    </Typography>
                  </Box>
                </Grid>
              ))}
            </Grid>
          )}

          <Divider sx={{ my: 1.5 }} />
          <Typography variant="subtitle2" mb={1}>
            {t('hardware.sensorsTitle')} ({Object.keys(thermals).length})
          </Typography>
          <Grid container spacing={1}>
            {Object.entries(thermals)
              .sort(([a], [b]) => a.localeCompare(b))
              .map(([k, v]) => (
                <Grid key={k} size={{ xs: 6, sm: 4, md: 3, lg: 2 }}>
                  <Box sx={{ p: 1, borderRadius: 2.5, bgcolor: theme.m3.surfaceContainer }}>
                    <Typography variant="caption" color="text.secondary" noWrap display="block">
                      {k}
                    </Typography>
                    <Typography
                      variant="body2"
                      fontWeight={700}
                      sx={{
                        fontFamily: theme.m3.monoFont,
                        color: v == null ? 'text.secondary' : v >= 80 ? 'error.main' : v >= 68 ? 'warning.main' : 'success.main',
                      }}
                    >
                      {v != null ? `${v} °C` : 'N/A'}
                    </Typography>
                  </Box>
                </Grid>
              ))}
          </Grid>
        </CardContent>
      </Card>

      {/* PMIC & Live Voltages (only when real hardware sensors are available) */}
      {(() => {
        const pwr = telemetry?.power || overview?.power;
        const rails = Array.isArray(pwr?.rails) ? pwr.rails : [];
        if (!pwr?.available || rails.length === 0) return null;
        const groupLabel: Record<string, string> = {
          input: t('hardware.powerGroupInput'),
          cpu: t('hardware.powerGroupCpu'),
          modem: t('hardware.powerGroupModem'),
          memory: t('hardware.powerGroupMemory'),
          pmic: t('hardware.powerGroupPmic'),
          sim: t('hardware.powerGroupSim'),
        };
        return (
          <Card>
            <CardHeader
              title={
                <Stack direction="row" alignItems="center" spacing={0.5}>
                  <span>{t('hardware.powerTitle')}</span>
                  <HelpBadge tip={t('tips.hwPowerRails')} />
                </Stack>
              }
              subheader={t('hardware.powerSubtitle')}
              action={
                pwr.vsys_mv != null ? (
                  <Chip
                    size="small"
                    label={`VSYS ${(Number(pwr.vsys_mv) / 1000).toFixed(3)} V`}
                    sx={{
                      fontFamily: theme.m3.monoFont,
                      fontWeight: 700,
                      bgcolor: theme.m3.primaryContainer,
                      color: theme.m3.onPrimaryContainer,
                    }}
                  />
                ) : undefined
              }
            />
            <CardContent>
              <Grid container spacing={1}>
                {rails.map((rail: any) => {
                  const isInput = rail.group === 'input';
                  const vTxt = rail.mv >= 1000 ? `${Number(rail.v).toFixed(3)} V` : `${Math.round(Number(rail.mv))} mV`;
                  return (
                    <Grid key={rail.id || rail.name} size={{ xs: 6, sm: 4, md: 3, lg: 2 }}>
                      <Box
                        sx={{
                          p: 1,
                          borderRadius: 2.5,
                          bgcolor: isInput ? theme.m3.primaryContainer : theme.m3.surfaceContainer,
                          color: isInput ? theme.m3.onPrimaryContainer : theme.m3.onSurface,
                        }}
                      >
                        <Typography variant="caption" color={isInput ? 'inherit' : 'text.secondary'} noWrap display="block">
                          {rail.label || rail.name}
                        </Typography>
                        <Typography variant="body2" fontWeight={700} sx={{ fontFamily: theme.m3.monoFont }}>
                          {vTxt}
                        </Typography>
                        <Typography variant="caption" sx={{ opacity: 0.75, fontSize: '0.66rem' }} noWrap display="block">
                          {groupLabel[rail.group] || rail.group} · {rail.name}
                        </Typography>
                      </Box>
                    </Grid>
                  );
                })}
              </Grid>
            </CardContent>
          </Card>
        );
      })()}

      {/* CPU Governor, HWNAT, Switch & Power + Diagnostics */}
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, lg: 7 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader
              title={t('hardware.cpuSwitchTitle')}
              action={
                <Button size="small" variant="outlined" startIcon={<RefreshRoundedIcon />} onClick={loadSuitesOverview}>
                  {t('common.refresh')}
                </Button>
              }
            />
            <CardContent>
              <Stack spacing={1.5}>
                <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                  <Stack direction="row" alignItems="center" spacing={0.25}>
                    <Typography variant="body2" fontWeight={500}>
                      {t('hardware.cpuFreq')}:{' '}
                      <Box component="span" sx={{ fontFamily: theme.m3.monoFont, color: 'success.main' }}>
                        {cpu.cur_mhz ?? '--'} MHz ({cpu.governor || '--'})
                      </Box>
                    </Typography>
                    <HelpBadge tip={t('tips.hwCpuGov')} />
                  </Stack>
                  <Box sx={{ overflowX: 'auto', maxWidth: '100%' }}>
                    <ToggleButtonGroup
                      size="small"
                      exclusive
                      value={cpu.governor || ''}
                      onChange={(_e, v) => v && setCpuGov(v)}
                    >
                      <ToggleButton value="performance">performance</ToggleButton>
                      <ToggleButton value="schedutil">schedutil</ToggleButton>
                      <ToggleButton value="ondemand">ondemand</ToggleButton>
                      <ToggleButton value="powersave">powersave</ToggleButton>
                    </ToggleButtonGroup>
                  </Box>
                </Stack>

                <Stack direction="row" spacing={2} alignItems="center" flexWrap="wrap" useFlexGap>
                  <Stack direction="row" spacing={0.5} alignItems="center">
                    <Typography variant="caption" fontWeight={600}>
                      {t('hardware.hwnatOffload')}: {overview?.hwnat?.enabled === true ? 'ON' : overview?.hwnat?.enabled === false ? 'OFF' : '--'}
                    </Typography>
                    <HelpBadge tip={t('tips.hwHwnat')} />
                    <Button size="small" variant="outlined" color="success" onClick={() => setHwnat(true)}>
                      ON
                    </Button>
                    <Button size="small" variant="outlined" color="warning" onClick={() => setHwnat(false)}>
                      OFF
                    </Button>
                  </Stack>

                  <Stack direction="row" spacing={0.5} alignItems="center">
                    <Typography variant="caption" fontWeight={600}>
                      {t('hardware.ethLeds')}:
                    </Typography>
                    <HelpBadge tip={t('tips.hwEthLed')} />
                    <Button size="small" variant="outlined" onClick={() => setSwitchOpt({ hw_led: 1 })}>
                      ON
                    </Button>
                    <Button size="small" variant="outlined" onClick={() => setSwitchOpt({ hw_led: 0 })}>
                      OFF
                    </Button>
                  </Stack>

                  <Stack direction="row" spacing={0.5} alignItems="center">
                    <Typography variant="caption" fontWeight={600}>
                      {t('hardware.portMirror')}:
                    </Typography>
                    <Button size="small" variant="outlined" onClick={() => setSwitchOpt({ port_mirror: 1 })}>
                      ON
                    </Button>
                    <Button size="small" variant="outlined" onClick={() => setSwitchOpt({ port_mirror: 0 })}>
                      OFF
                    </Button>
                  </Stack>
                </Stack>

                <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
                  {ethPorts.length > 0 ? (
                    ethPorts.map((ep: any) => (
                      <Chip
                        key={ep.id}
                        size="small"
                        label={`${ep.label}: ${ep.up ? `${ep.speed || ep.speed_short || 'UP'} ${ep.duplex || ''}`.trim() : 'DOWN'}`}
                        sx={{
                          fontFamily: theme.m3.monoFont,
                          bgcolor: ep.up ? theme.m3.successContainer : theme.m3.surfaceContainerHigh,
                          color: ep.up ? theme.m3.onSuccessContainer : theme.m3.onSurfaceVariant,
                        }}
                      />
                    ))
                  ) : (
                    <Chip size="small" label="LAN 1 / LAN 2 / 2.5G: --" sx={{ fontFamily: theme.m3.monoFont }} />
                  )}
                </Stack>

                <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                  Conntrack: {ct.count ?? '--'}/{ct.max ?? '--'} ({ct.pct ?? '--'}%) · ETH LED: {sw.hw_led ?? '-'} · Mirror: {sw.port_mirror ?? '-'}
                </Typography>

                <Divider />

                <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
                  <Typography variant="caption" fontWeight={600}>
                    {t('hardware.powerRadio')}:
                  </Typography>
                  <Button size="small" variant="outlined" color="warning" onClick={() => runPowerAction('rf_cycle')}>
                    {t('hardware.rfCycle')}
                  </Button>
                  <Button
                    size="small"
                    variant="outlined"
                    color="warning"
                    onClick={() =>
                      confirmDanger('Ativar Modo Avião (AT+CFUN=4)? A conexão WAN celular cairá imediatamente.', () =>
                        runPowerAction('airplane_on')
                      )
                    }
                  >
                    {t('hardware.airplaneOn')}
                  </Button>
                  <Button size="small" variant="outlined" color="success" onClick={() => runPowerAction('airplane_off')}>
                    {t('hardware.airplaneOff')}
                  </Button>
                  <Button size="small" variant="outlined" onClick={() => runPowerAction('clean_ubus')}>
                    {t('hardware.cleanUbus')}
                  </Button>
                  <Button
                    size="small"
                    variant="outlined"
                    color="error"
                    onClick={() => confirmDanger('Reboot modem baseband (AT+CFUN=1,1)?', () => runPowerAction('modem_reboot'))}
                  >
                    {t('hardware.rebootModem')}
                  </Button>
                  <Button
                    size="small"
                    variant="contained"
                    color="error"
                    onClick={() => confirmDanger('Reboot NX620v router now? Connection will drop for ~60s.', () => runPowerAction('router_reboot'))}
                  >
                    {t('hardware.rebootRouter')}
                  </Button>
                  <Button size="small" variant="outlined" color="error" onClick={confirmRevertAllMods}>
                    {t('hardware.revertAllMods')}
                  </Button>
                </Stack>
              </Stack>
            </CardContent>
          </Card>
        </Grid>

        <Grid size={{ xs: 12, lg: 5 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader title={t('hardware.diagTitle')} />
            <CardContent>
              <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap mb={1.5}>
                <FormControl size="small" sx={{ width: 125 }}>
                  <Select value={diagTool} onChange={(e) => setDiagTool(e.target.value)}>
                    <MenuItem value="ping">ping</MenuItem>
                    <MenuItem value="traceroute">traceroute</MenuItem>
                    <MenuItem value="nslookup">nslookup</MenuItem>
                  </Select>
                </FormControl>
                <CatalogAutocomplete
                  label={t('hardware.target')}
                  value={diagTarget}
                  onChange={(v) => setDiagTarget(v)}
                  options={AC_DIAG_TARGETS}
                  onEnter={runDiag}
                  fullWidth={false}
                  sx={{ flex: 1, minWidth: 140 }}
                />
                <CatalogAutocomplete
                  label={t('hardware.ifaceOpt')}
                  value={diagIface}
                  onChange={(v) => setDiagIface(v)}
                  options={AC_PCAP_IFACE}
                  fullWidth={false}
                  sx={{ width: 130 }}
                />
                <Button size="small" variant="contained" onClick={runDiag} disabled={diagBusy}>
                  {t('common.run')}
                </Button>
              </Stack>
              <ConsoleBox maxHeight={200}>{diagOut}</ConsoleBox>
            </CardContent>
          </Card>
        </Grid>
      </Grid>

      {/* LEDs + mobiledog / PCAP / HWNAT */}
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, lg: 6 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader
              title={
                <Stack direction="row" alignItems="center" spacing={0.5}>
                  <span>{t('hardware.ledsTitle')}</span>
                  <HelpBadge tip={t('tips.hwMasterLed')} />
                </Stack>
              }
              action={
                <Button size="small" onClick={loadLeds}>
                  {t('common.read')}
                </Button>
              }
            />
            <CardContent sx={{ maxHeight: 300, overflowY: 'auto' }}>
              <Stack spacing={0.75}>
                {leds.map((l) => (
                  <Stack
                    key={l.name}
                    direction="row"
                    justifyContent="space-between"
                    alignItems="center"
                    spacing={1}
                    sx={{ py: 0.5, borderBottom: `1px solid ${theme.m3.outlineVariant}` }}
                  >
                    <Typography variant="caption" sx={{ fontFamily: theme.m3.monoFont }}>
                      {l.name}
                    </Typography>
                    <Stack direction="row" spacing={1} alignItems="center">
                      <Select
                        size="small"
                        value={l.trigger}
                        onChange={(e) => setLed(l.name, null, e.target.value)}
                        sx={{ fontSize: '0.75rem', height: 28 }}
                      >
                        {l.triggers.map((tr) => (
                          <MenuItem key={tr} value={tr}>
                            {tr}
                          </MenuItem>
                        ))}
                      </Select>
                      <Button
                        size="small"
                        variant={l.brightness > 0 ? 'contained' : 'outlined'}
                        onClick={() => setLed(l.name, l.brightness > 0 ? 0 : l.max_brightness, null)}
                      >
                        {l.brightness > 0 ? 'ON' : 'OFF'}
                      </Button>
                    </Stack>
                  </Stack>
                ))}
              </Stack>
            </CardContent>
          </Card>
        </Grid>

        <Grid size={{ xs: 12, lg: 6 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader title={t('hardware.netToolsTitle')} />
            <CardContent>
              <Stack spacing={1.5}>
                <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
                  <Typography variant="caption" fontWeight={600}>
                    {t('hardware.diagStreamTitle')}:
                  </Typography>
                  <Switch
                    size="small"
                    disabled={diagStreamBusy}
                    checked={Boolean(diagStream?.running)}
                    onChange={(e) => toggleDiagStream(e.target.checked)}
                  />
                  <TextField
                    size="small"
                    type="number"
                    label={t('hardware.diagStreamPort')}
                    value={diagStreamPort}
                    disabled={diagStreamBusy || Boolean(diagStream?.running)}
                    onChange={(e) => setDiagStreamPort(e.target.value)}
                    slotProps={{ htmlInput: { min: 1024, max: 65535 } }}
                    sx={{ width: 96 }}
                  />
                  <Chip
                    size="small"
                    label={diagStream?.listening ? diagStream.endpoint : t('common.off')}
                    sx={{
                      fontFamily: theme.m3.monoFont,
                      bgcolor: diagStream?.listening
                        ? theme.m3.successContainer
                        : theme.m3.surfaceContainerHigh,
                      color: diagStream?.listening
                        ? theme.m3.onSuccessContainer
                        : theme.m3.onSurfaceVariant,
                    }}
                  />
                  <Button size="small" onClick={loadDiagStream} disabled={diagStreamBusy}>
                    {t('common.read')}
                  </Button>
                </Stack>

                <Divider />

                <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
                  <Typography variant="caption" fontWeight={600}>
                    mobiledog:
                  </Typography>
                  <Button size="small" variant="outlined" color="warning" onClick={() => ctrlMobiledog('pause')}>
                    {t('hardware.pause')}
                  </Button>
                  <Button size="small" variant="outlined" color="success" onClick={() => ctrlMobiledog('resume')}>
                    {t('hardware.resume')}
                  </Button>
                  <Button
                    size="small"
                    variant="outlined"
                    color="error"
                    onClick={() => confirmDanger('Stop mobiledog?', () => ctrlMobiledog('stop'))}
                  >
                    {t('hardware.stop')}
                  </Button>
                  <Button size="small" variant="outlined" onClick={() => ctrlMobiledog('start')}>
                    {t('hardware.start')}
                  </Button>
                  <Button size="small" variant="outlined" onClick={renewSsh}>
                    {t('hardware.renewSsh')}
                  </Button>
                </Stack>

                <Divider />

                <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                  <CatalogAutocomplete
                    label={t('wifi.iface')}
                    value={pcapIface}
                    onChange={(v) => {
                      pcapIfaceTouchedRef.current = true;
                      setPcapIface(v);
                    }}
                    options={AC_PCAP_IFACE}
                    fullWidth={false}
                    sx={{ width: 120 }}
                  />
                  <TextField
                    size="small"
                    type="number"
                    label={t('hardware.durationSec')}
                    value={pcapDur}
                    onChange={(e) => setPcapDur(e.target.value)}
                    slotProps={{ htmlInput: { min: 1, max: 60 } }}
                    sx={{ width: 75 }}
                  />
                  <CatalogAutocomplete
                    label={t('hardware.bpfFilter')}
                    value={pcapBpf}
                    onChange={(v) => setPcapBpf(v)}
                    options={AC_PCAP_BPF}
                    fullWidth={false}
                    sx={{ flex: 1, minWidth: 140 }}
                  />
                  <Button size="small" variant="contained" startIcon={<DownloadRoundedIcon />} onClick={downloadPcap}>
                    .pcap
                  </Button>
                </Stack>

                <Stack direction="row" spacing={0.75}>
                  <Button size="small" variant="outlined" onClick={() => loadHwNet('binded')}>
                    HWNAT Binded
                  </Button>
                  <Button size="small" variant="outlined" onClick={() => loadHwNet('unbinded')}>
                    HWNAT Unbinded
                  </Button>
                  <Button size="small" variant="outlined" onClick={() => loadHwNet('ifaces')}>
                    ifconfig
                  </Button>
                </Stack>
                <ConsoleBox maxHeight={150}>{hwNetOut}</ConsoleBox>
              </Stack>
            </CardContent>
          </Card>
        </Grid>
      </Grid>

      {/* LAN Clients + Storage / MTD / Daemons */}
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, lg: 6 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader title={t('hardware.lanClientsTitle')} />
            <CardContent>
              <TableContainer sx={{ maxHeight: 190, mb: 1.5 }}>
                <Table size="small" stickyHeader>
                  <TableHead>
                    <TableRow>
                      <TableCell>IP</TableCell>
                      <TableCell>MAC</TableCell>
                      <TableCell>Host / Dev</TableCell>
                      <TableCell>Type</TableCell>
                    </TableRow>
                  </TableHead>
                  <TableBody>
                    {!lanRows.length ? (
                      <TableRow>
                        <TableCell colSpan={4} align="center" sx={{ color: 'text.secondary' }}>
                          {t('common.noData')}
                        </TableCell>
                      </TableRow>
                    ) : (
                      lanRows.map((r, i) => (
                        <TableRow key={`${r.ip}-${r.mac}-${i}`}>
                          <TableCell sx={{ fontFamily: theme.m3.monoFont }}>{r.ip}</TableCell>
                          <TableCell sx={{ fontFamily: theme.m3.monoFont }}>{r.mac}</TableCell>
                          <TableCell>{r.info}</TableCell>
                          <TableCell>
                            <Chip size="small" label={r.tag} />
                          </TableCell>
                        </TableRow>
                      ))
                    )}
                  </TableBody>
                </Table>
              </TableContainer>
              <ConsoleBox maxHeight={120}>{overview?.routes || '--'}</ConsoleBox>
            </CardContent>
          </Card>
        </Grid>

        <Grid size={{ xs: 12, lg: 6 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader title={t('hardware.storageTitle')} />
            <CardContent>
              <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap mb={1.5}>
                {(overview?.daemons || []).map((dm: any) => {
                  const isPaused = Boolean(dm.paused) || String(dm.state || '').startsWith('T');
                  return (
                    <Chip
                      key={dm.name}
                      size="small"
                      label={`${dm.name}: ${dm.running ? (isPaused ? 'PAUSED' : 'ON') : 'OFF'}`}
                      sx={{
                        bgcolor: !dm.running
                          ? theme.m3.surfaceContainerHigh
                          : isPaused
                            ? theme.m3.warningContainer
                            : theme.m3.successContainer,
                        color: !dm.running
                          ? theme.m3.onSurfaceVariant
                          : isPaused
                            ? theme.m3.onWarningContainer
                            : theme.m3.onSuccessContainer,
                      }}
                    />
                  );
                })}
              </Stack>
              <ConsoleBox maxHeight={220}>{storageText}</ConsoleBox>
            </CardContent>
          </Card>
        </Grid>
      </Grid>
    </Stack>
  );
};
