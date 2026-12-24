import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  Box,
  Button,
  Card,
  CardContent,
  CardHeader,
  Chip,
  FormControl,
  Grid2 as Grid,
  InputLabel,
  MenuItem,
  Select,
  Stack,
  TextField,
  useTheme,
} from '@mui/material';
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { useTranslation } from 'react-i18next';
import { apiFetch, getUiPin } from '../api/client';
import { CatalogAutocomplete } from '../components/CatalogAutocomplete';
import { ConsoleBox } from '../components/ConsoleBox';
import { useApp } from '../context/AppContext';
import {
  AC_ESBP,
  AC_LOG_FILTERS,
  AC_SUITE_EXTRAS,
  CATALOG_AT_EXHAUSTIVE,
  CATALOG_HWNAT_ALL,
  CATALOG_IWPRIV_LAUNCHER,
  CATALOG_MIPC_ALL,
  CATALOG_MOBILE_CLI_ALL,
  CATALOG_SOC_SHELL_ALL,
  CATALOG_TR181_ALL,
  CATALOG_UBUS_ALL,
} from '../data/catalogs';

export const EngineeringPage: React.FC = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const { ubusEvents, clearUbusEvents, confirmDanger, notify } = useApp();

  // PTY Terminal
  const termBoxRef = useRef<HTMLDivElement | null>(null);
  const termRef = useRef<Terminal | null>(null);
  const fitRef = useRef<FitAddon | null>(null);
  const termWsRef = useRef<WebSocket | null>(null);
  const [termStatus, setTermStatus] = useState<string>('disconnected');
  const [termLabel, setTermLabel] = useState<string>('');
  const [termExpanded, setTermExpanded] = useState(false);

  // AT Console
  const [atCmd, setAtCmd] = useState('AT+EMMCHLCK?');
  const [atOut, setAtOut] = useState(t('common.ready'));

  // TR-181 & ESBP
  const [trOid, setTrOid] = useState('DEV2_WIFI_RADIO');
  const [trOp, setTrOp] = useState<'gl' | 'go' | 'so'>('gl');
  const [trData, setTrData] = useState('{"stack": "0,0,0,0,0,0"}');
  const [esbpName, setEsbpName] = useState('SBP_NR_SA_RX_DOWNGRADE');
  const [esbpVal, setEsbpVal] = useState('');
  const [trOut, setTrOut] = useState('--');

  // Suite Launcher
  const [suiteName, setSuiteName] = useState('mipc_wan_cli');
  const [suiteArgs, setSuiteArgs] = useState('');
  const [suiteOut, setSuiteOut] = useState(t('common.ready'));

  // Logs
  const [logSource, setLogSource] = useState('dmesg');
  const [logFilter, setLogFilter] = useState('');
  const [logOut, setLogOut] = useState('--');

  useEffect(() => {
    if (!termBoxRef.current || termRef.current) return;
    const term = new Terminal({
      cursorBlink: true,
      fontFamily: "'JetBrains Mono', 'Cascadia Code', Consolas, monospace",
      fontSize: 12.5,
      lineHeight: 1.25,
      scrollback: 3000,
      theme: {
        background: '#0c0e13',
        foreground: '#e2e2e9',
        cursor: '#adc6ff',
        selectionBackground: 'rgba(173, 198, 255, 0.28)',
      },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(termBoxRef.current);
    fit.fit();
    term.writeln('\x1b[36m[nx620v-suite]\x1b[0m Root SSH ready (BusyBox ash · no PTY).');

    term.onData((data) => {
      if (termWsRef.current && termWsRef.current.readyState === WebSocket.OPEN) {
        termWsRef.current.send(JSON.stringify({ type: 'input', data }));
      }
    });
    term.onResize(({ cols, rows }) => {
      if (termWsRef.current && termWsRef.current.readyState === WebSocket.OPEN) {
        termWsRef.current.send(JSON.stringify({ type: 'resize', cols, rows }));
      }
    });

    const ro = new ResizeObserver(() => {
      try {
        fit.fit();
      } catch {
        // ignore
      }
    });
    ro.observe(termBoxRef.current);

    termRef.current = term;
    fitRef.current = fit;

    return () => {
      ro.disconnect();
      termWsRef.current?.close();
      term.dispose();
      termRef.current = null;
      fitRef.current = null;
    };
  }, []);

  useEffect(() => {
    const id = window.setTimeout(() => {
      try {
        fitRef.current?.fit();
      } catch {
        // ignore
      }
    }, 150);
    return () => window.clearTimeout(id);
  }, [termExpanded]);

  const connectTerm = () => {
    const term = termRef.current;
    if (!term) return;
    if (termWsRef.current && termWsRef.current.readyState === WebSocket.OPEN) {
      term.focus();
      return;
    }
    try {
      fitRef.current?.fit();
    } catch {
      // ignore
    }
    const cols = term.cols || 120;
    const rows = term.rows || 28;
    const proto = window.location.protocol === 'https:' ? 'wss:' : 'ws:';
    const qs = new URLSearchParams({ cols: String(cols), rows: String(rows) });
    const pin = getUiPin();
    if (pin) qs.set('pin', pin);
    setTermStatus('connecting');
    setTermLabel('');

    const ws = new WebSocket(`${proto}//${window.location.host}/ws/terminal?${qs.toString()}`);
    termWsRef.current = ws;

    ws.onmessage = (ev) => {
      try {
        const msg = JSON.parse(ev.data);
        if (msg.type === 'ready') {
          setTermStatus('connected');
          setTermLabel(`${msg.user}@${msg.host}`);
          term.clear();
          term.focus();
          fitRef.current?.fit();
        } else if (msg.type === 'output') {
          term.write(msg.data || '');
        } else if (msg.type === 'error') {
          setTermStatus('disconnected');
          term.writeln(`\r\n\x1b[31m[error] ${msg.message}\x1b[0m`);
          notify(`SSH: ${msg.message}`, 'error');
        } else if (msg.type === 'closed') {
          setTermStatus('disconnected');
          term.writeln('\r\n\x1b[33m[SSH closed]\x1b[0m');
        }
      } catch {
        term.write(ev.data);
      }
    };
    ws.onclose = (ev) => {
      setTermStatus('disconnected');
      termWsRef.current = null;
      if (ev.code === 4401) {
        term.writeln('\r\n\x1b[31m[auth] PIN incorreto ou ausente (4401).\x1b[0m');
        notify(t('toast.pinRequired'), 'warning');
      }
    };
  };

  const disconnectTerm = () => {
    termWsRef.current?.close();
    termWsRef.current = null;
    setTermStatus('disconnected');
  };

  const sendCtrlC = () => {
    if (termWsRef.current && termWsRef.current.readyState === WebSocket.OPEN) {
      termWsRef.current.send(JSON.stringify({ type: 'input', data: '\x03' }));
      termRef.current?.focus();
    }
  };

  const sendAt = async (cmdOverride?: string) => {
    const cmd = (cmdOverride ?? atCmd).trim();
    if (!cmd) return;
    const exec = async () => {
      const r = await apiFetch('/api/eng/at', {
        method: 'POST',
        body: JSON.stringify({ cmd, via_mobile_cli: true }),
      });
      setAtOut(`> ${r.cmd}\n${r.output}`);
    };
    const isDangerousAt =
      /(AT\+ESBP=6|AT\+CFUN=(0|4|1,1)|AT\+EFUN=0|AT\+EBOOT|AT\+EPOC|AT\+ERFTX|AT\+EGMR=1|AT\+ESMLCK|AT\+ESIMPOWER|AT\+ECFGSET|AT\+EMODCFG|AT\+EDSBP|AT\+ECAL|AT\+CGLA|AT\+ESLBLOB|AT\+QBOOTMODE|AT\+QFOTAUPG|AT\+QPRTPARA|AT%(FACTORY|POWEROFF|REBOOT|RESTART)|AT&F)/i.test(
        cmd
      );
    if (isDangerousAt) {
      confirmDanger(`Execute sensitive AT command: ${cmd}?`, exec);
    } else {
      try {
        await exec();
      } catch (e) {
        notify((e as Error).message, 'error');
      }
    }
  };

  const sendTr181 = async () => {
    let parsedData: Record<string, unknown>;
    try {
      parsedData = JSON.parse(trData || '{}');
      if (!parsedData || typeof parsedData !== 'object' || Array.isArray(parsedData)) {
        throw new Error('JSON deve ser um objeto { ... }');
      }
    } catch (e) {
      notify(`JSON inválido: ${(e as Error).message}`, 'error');
      return;
    }
    const exec = async () => {
      const r = await apiFetch('/api/eng/tr181', {
        method: 'POST',
        body: JSON.stringify({ oid: trOid.trim(), operation: trOp, data: parsedData }),
      });
      setTrOut(JSON.stringify(r, null, 2));
    };
    if (trOp === 'so') {
      confirmDanger(`Write (SET) to TR-181 OID ${trOid}?`, exec);
    } else {
      try {
        await exec();
      } catch (e) {
        notify((e as Error).message, 'error');
      }
    }
  };

  const runEsbp = async (action: 'get' | 'set') => {
    const exec = async () => {
      const r = await apiFetch('/api/eng/esbp', {
        method: 'POST',
        body: JSON.stringify({ action, name: esbpName.trim(), value: esbpVal.trim() || null }),
      });
      setTrOut(r.output || '--');
    };
    if (action === 'set') {
      confirmDanger(`Write SBP parameter "${esbpName}" to NVRAM?`, exec);
    } else {
      try {
        await exec();
      } catch (e) {
        notify((e as Error).message, 'error');
      }
    }
  };

  const suiteOptions = useMemo(() => {
    switch (suiteName) {
      case 'mipc_wan_cli':
        return CATALOG_MIPC_ALL;
      case 'mobile_cli':
        return CATALOG_MOBILE_CLI_ALL;
      case 'ubus':
        return CATALOG_UBUS_ALL;
      case 'iwpriv':
        return CATALOG_IWPRIV_LAUNCHER;
      case 'hwnat':
        return CATALOG_HWNAT_ALL;
      case 'shell':
        return CATALOG_SOC_SHELL_ALL;
      default:
        return AC_SUITE_EXTRAS[suiteName] || [];
    }
  }, [suiteName]);

  const runSuite = async () => {
    const trimmedArgs = suiteArgs.trim();
    const exec = async () => {
      setSuiteOut(`${suiteName} ${trimmedArgs}...`);
      try {
        const r = await apiFetch('/api/suites/cli', {
          method: 'POST',
          body: JSON.stringify({ suite: suiteName, args: trimmedArgs }),
        });
        setSuiteOut(`$ ${r.cmd}\n\n${r.output}`);
      } catch (e) {
        setSuiteOut((e as Error).message);
      }
    };
    const isDangerousSuite =
      suiteName === 'nvram_test' ||
      /(reboot|poweroff|sysrq|devmem|--modem_poweroff|--at_cmd|--nw_radio_state_set|--nw_change_hw_radio|--sim_verify_pin|ATESTART|\bexit\b|enter_pin|enter_puk|lock_sim|ril_request|killall|\brm\s|\bdd\s|mkfs|-a\s|-b\s|-r\s)/i.test(
        trimmedArgs
      );
    if (isDangerousSuite) {
      confirmDanger(`Executar comando sensível: ${suiteName} ${trimmedArgs}?`, exec);
    } else {
      await exec();
    }
  };

  const loadLogs = async () => {
    try {
      const r = await apiFetch(
        `/api/suites/logs?source=${encodeURIComponent(logSource)}&lines=90&filt=${encodeURIComponent(logFilter.trim())}`
      );
      setLogOut(r.output || '(empty)');
    } catch (e) {
      setLogOut((e as Error).message);
    }
  };

  const ubusText = ubusEvents.length
    ? ubusEvents
        .map((e) => `[${new Date(e.ts * 1000).toLocaleTimeString(undefined, { hour12: false })}] ${e.raw}`)
        .join('\n')
    : '--';

  return (
    <Stack spacing={2}>
      {/* Root SSH PTY Terminal */}
      <Card>
        <CardHeader
          title={t('eng.terminalTitle')}
          action={
            <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
              <Chip
                size="small"
                label={
                  termStatus === 'connected'
                    ? termLabel || t('eng.connected')
                    : termStatus === 'connecting'
                      ? t('eng.connecting')
                      : t('eng.disconnected')
                }
                sx={{
                  bgcolor:
                    termStatus === 'connected'
                      ? theme.m3.successContainer
                      : termStatus === 'connecting'
                        ? theme.m3.warningContainer
                        : theme.m3.surfaceContainerHigh,
                  color:
                    termStatus === 'connected'
                      ? theme.m3.onSuccessContainer
                      : termStatus === 'connecting'
                        ? theme.m3.onWarningContainer
                        : theme.m3.onSurfaceVariant,
                }}
              />
              <Button size="small" variant="contained" onClick={connectTerm}>
                {t('eng.connect')}
              </Button>
              <Button size="small" variant="outlined" color="error" onClick={disconnectTerm}>
                {t('eng.disconnect')}
              </Button>
              <Button size="small" variant="outlined" onClick={sendCtrlC}>
                Ctrl+C
              </Button>
              <Button size="small" variant="outlined" onClick={() => termRef.current?.clear()}>
                {t('common.clear')}
              </Button>
              <Button size="small" variant="outlined" onClick={() => setTermExpanded(!termExpanded)}>
                {termExpanded ? t('eng.collapse') : t('eng.expand')}
              </Button>
            </Stack>
          }
        />
        <CardContent>
          <Box
            ref={termBoxRef}
            sx={{
              height: termExpanded ? 540 : 280,
              borderRadius: 3,
              overflow: 'hidden',
              bgcolor: '#0c0e13',
              p: 1,
              border: `1px solid ${theme.m3.outlineVariant}`,
            }}
          />
        </CardContent>
      </Card>

      {/* AT Console + TR-181 / ESBP */}
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, lg: 6 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader title={t('eng.atConsole')} />
            <CardContent>
              <Stack spacing={1.5}>
                <Stack direction="row" spacing={1} alignItems="center">
                  <CatalogAutocomplete
                    label={t('eng.atPlaceholder')}
                    value={atCmd}
                    onChange={(v) => setAtCmd(v)}
                    options={CATALOG_AT_EXHAUSTIVE}
                    onEnter={() => sendAt()}
                    sx={{ flex: 1 }}
                  />
                  <Button size="small" variant="contained" onClick={() => sendAt()}>
                    {t('common.send')}
                  </Button>
                </Stack>

                <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
                  {['AT+ECELL', 'AT+EPBSEH?', 'AT+ERAT?', 'AT+E5GOPT?', 'AT+ETHERMAL', 'AT+CLAC'].map((c) => (
                    <Chip
                      key={c}
                      size="small"
                      clickable
                      label={c.replace('AT+', '')}
                      onClick={() => {
                        setAtCmd(c);
                        sendAt(c);
                      }}
                    />
                  ))}
                </Stack>

                <ConsoleBox maxHeight={240}>{atOut}</ConsoleBox>
              </Stack>
            </CardContent>
          </Card>
        </Grid>

        <Grid size={{ xs: 12, lg: 6 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader title={t('eng.tr181Esbp')} />
            <CardContent>
              <Stack spacing={1.5}>
                <Stack direction="row" spacing={1} alignItems="center">
                  <CatalogAutocomplete
                    label={t('eng.oid')}
                    value={trOid}
                    onChange={(v) => setTrOid(v)}
                    options={CATALOG_TR181_ALL}
                    sx={{ flex: 1 }}
                  />
                  <FormControl size="small" sx={{ width: 85 }}>
                    <InputLabel>{t('eng.op')}</InputLabel>
                    <Select label={t('eng.op')} value={trOp} onChange={(e) => setTrOp(e.target.value as 'gl' | 'go' | 'so')}>
                      <MenuItem value="gl">gl</MenuItem>
                      <MenuItem value="go">go</MenuItem>
                      <MenuItem value="so">so</MenuItem>
                    </Select>
                  </FormControl>
                  <Button size="small" variant="contained" onClick={sendTr181}>
                    {t('common.run')}
                  </Button>
                </Stack>

                <TextField
                  size="small"
                  multiline
                  rows={2}
                  fullWidth
                  label={t('eng.jsonPayload')}
                  value={trData}
                  onChange={(e) => setTrData(e.target.value)}
                  slotProps={{ htmlInput: { style: { fontFamily: "'JetBrains Mono', Consolas, monospace", fontSize: '0.8rem' } } }}
                />

                <Stack direction="row" spacing={1} alignItems="center">
                  <CatalogAutocomplete
                    label={t('eng.esbpFlag')}
                    value={esbpName}
                    onChange={(v, item) => {
                      setEsbpName(v);
                      if (item?.val !== undefined) setEsbpVal(item.val);
                    }}
                    options={AC_ESBP}
                    sx={{ flex: 1 }}
                  />
                  <TextField
                    size="small"
                    label={t('wifi.value')}
                    value={esbpVal}
                    onChange={(e) => setEsbpVal(e.target.value)}
                    sx={{ width: 90 }}
                  />
                  <Button size="small" variant="outlined" onClick={() => runEsbp('get')}>
                    Get
                  </Button>
                  <Button size="small" variant="outlined" color="error" onClick={() => runEsbp('set')}>
                    Set
                  </Button>
                </Stack>

                <ConsoleBox maxHeight={180}>{trOut}</ConsoleBox>
              </Stack>
            </CardContent>
          </Card>
        </Grid>
      </Grid>

      {/* Suite Launcher + Kernel Logs */}
      <Grid container spacing={2}>
        <Grid size={{ xs: 12, lg: 6 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader title={t('eng.suiteLauncher')} />
            <CardContent>
              <Stack spacing={1.5}>
                <Stack direction={{ xs: 'column', sm: 'row' }} spacing={1}>
                  <FormControl size="small" sx={{ minWidth: 160 }}>
                    <InputLabel>{t('eng.suite')}</InputLabel>
                    <Select label={t('eng.suite')} value={suiteName} onChange={(e) => setSuiteName(e.target.value)}>
                      <MenuItem value="mipc_wan_cli">mipc_wan_cli (44)</MenuItem>
                      <MenuItem value="mobile_cli">mobile_cli (74)</MenuItem>
                      <MenuItem value="ubus">ubus</MenuItem>
                      <MenuItem value="iwpriv">iwpriv</MenuItem>
                      <MenuItem value="hwnat">hwnat</MenuItem>
                      <MenuItem value="shell">shell (root)</MenuItem>
                      <MenuItem value="ethtool">ethtool</MenuItem>
                      <MenuItem value="tc">tc</MenuItem>
                      <MenuItem value="iptables">iptables</MenuItem>
                      <MenuItem value="thermal_intf">thermal_intf</MenuItem>
                      <MenuItem value="nvram_test">nvram_test</MenuItem>
                    </Select>
                  </FormControl>
                  <CatalogAutocomplete
                    label={t('eng.args')}
                    value={suiteArgs}
                    onChange={(v) => setSuiteArgs(v)}
                    options={suiteOptions}
                    onEnter={runSuite}
                    sx={{ flex: 1 }}
                  />
                  <Button size="small" variant="contained" onClick={runSuite}>
                    {t('common.run')}
                  </Button>
                </Stack>
                <ConsoleBox maxHeight={240}>{suiteOut}</ConsoleBox>
              </Stack>
            </CardContent>
          </Card>
        </Grid>

        <Grid size={{ xs: 12, lg: 6 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader title={t('eng.logsTitle')} />
            <CardContent>
              <Stack spacing={1.5}>
                <Stack direction={{ xs: 'column', sm: 'row' }} spacing={1}>
                  <FormControl size="small" sx={{ minWidth: 140 }}>
                    <Select value={logSource} onChange={(e) => setLogSource(e.target.value)}>
                      <MenuItem value="dmesg">dmesg</MenuItem>
                      <MenuItem value="logread">logread</MenuItem>
                      <MenuItem value="ubus_log">ubus log</MenuItem>
                    </Select>
                  </FormControl>
                  <CatalogAutocomplete
                    label={t('eng.logFilter')}
                    value={logFilter}
                    onChange={(v) => setLogFilter(v)}
                    options={AC_LOG_FILTERS}
                    onEnter={loadLogs}
                    sx={{ flex: 1 }}
                  />
                  <Button size="small" variant="contained" onClick={loadLogs}>
                    {t('eng.readLogs')}
                  </Button>
                </Stack>
                <ConsoleBox maxHeight={240}>{logOut}</ConsoleBox>
              </Stack>
            </CardContent>
          </Card>
        </Grid>
      </Grid>

      {/* Live ubus stream */}
      <Card>
        <CardHeader
          title={t('eng.ubusStream')}
          action={
            <Button size="small" onClick={clearUbusEvents}>
              {t('common.clear')}
            </Button>
          }
        />
        <CardContent>
          <ConsoleBox maxHeight={210}>{ubusText}</ConsoleBox>
        </CardContent>
      </Card>
    </Stack>
  );
};
