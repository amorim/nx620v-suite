import React, { useCallback, useEffect, useMemo, useState } from 'react';
import {
  Alert,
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
  FormControlLabel,
  FormLabel,
  LinearProgress,
  Link,
  Radio,
  RadioGroup,
  Stack,
  Switch,
  Tab,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableRow,
  Tabs,
  TextField,
  Typography,
} from '@mui/material';
import PhoneInTalkRoundedIcon from '@mui/icons-material/PhoneInTalkRounded';
import { useTranslation } from 'react-i18next';
import { apiFetch } from '../api/client';
import { useApp } from '../context/AppContext';
import { HelpLabel } from '../components/HelpTip';

type LineState = 'off' | 'starting' | 'registering' | 'registered' | 'recovering' | 'failed' | 'blocked';

type Mode = 'vowifi' | 'volte';

interface Profile {
  id: string;
  tail: string;
  name: string;
  network: string;
  state: 'new' | 'allowed' | 'denied';
  active: boolean;
  server?: 'yes' | 'no' | 'unknown';
}

// the common Brazilian networks; any other shows its code
const CARRIERS: Record<string, string> = {
  '724-02': 'TIM', '724-03': 'TIM', '724-04': 'TIM', '724-05': 'Claro', '724-06': 'Vivo', '724-10': 'Vivo', '724-11': 'Vivo', '724-23': 'Vivo',
  '724-32': 'Algar', '724-33': 'Algar', '724-34': 'Algar',
};

const carrier = (network: string) => (CARRIERS[network] ? `${CARRIERS[network]} (${network})` : network);

interface VwStatus {
  profile: Profile | null;
  profiles: Profile[];
  mode: Mode;
  volte_ready: boolean;
  wifi_ready: boolean;
  outdated: boolean;
  ims_off: boolean;
  international: boolean;
  international_ready: boolean;
  ims_changed: boolean;
  installed: string;
  available: string;
  installing: boolean;
  got: number;
  total: number;
  install_error: string;
  enabled: boolean;
  area_code: string;
  user: string;
  port: number;
  max_call_minutes: number;
  restarts: number;
  next_attempt: number | null;
  info: { since: number; network: string; tunnel: string; memory_kb: number; alive_at: number | null } | null;
  source_url: string;
  line: {
    state: LineState;
    code: string;
    message: string;
    voice: boolean;
    sms: boolean;
    in_call: boolean;
    expires_at: number | null;
  };
}

interface Account {
  server: string;
  port: number;
  transport: string;
  user: string;
  password: string;
  codecs: string[];
}

interface LogEvent {
  at: number;
  kind: 'line' | 'call' | 'phone' | 'sms' | 'sim' | 'ims' | 'program';
  level: 'info' | 'ok' | 'warn' | 'error' | 'debug';
  text: string;
  raw: string;
  count: number;
}

interface Call {
  at: number;
  incoming: boolean;
  codec: string;
  carrier_codec: string;
  seconds: number;
  ended_by: string;
  received: number;
  sent: number;
  lost: number | null;
}

interface Journal {
  events: LogEvent[];
  calls: Call[];
  phones: { ip: string; at: number }[];
}

const LEVEL_COLOR = { info: 'text.secondary', ok: 'success.main', warn: 'warning.main', error: 'error.main', debug: 'text.disabled' } as const;

const KINDS = ['all', 'line', 'call', 'phone', 'sms', 'sim', 'ims'] as const;

const clock = (s: number) => new Date(s * 1000).toLocaleTimeString();
const stamp = (s: number) => new Date(s * 1000).toLocaleString();

const span = (s: number) => {
  const n = Math.max(0, Math.round(s));
  const h = Math.floor(n / 3600);
  const m = Math.floor((n % 3600) / 60);
  return h ? `${h} h ${m} min` : m ? `${m} min ${n % 60} s` : `${n} s`;
};

const COLORS: Record<LineState, 'default' | 'info' | 'success' | 'warning' | 'error'> = {
  off: 'default',
  starting: 'info',
  registering: 'info',
  registered: 'success',
  recovering: 'warning',
  failed: 'error',
  blocked: 'warning',
};

export const VowifiPage: React.FC = () => {
  const { t, i18n } = useTranslation();
  const { notify, setActiveTab } = useApp();
  const lang = i18n.language.startsWith('pt') ? 'pt' : 'en';

  const [status, setStatus] = useState<VwStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const [accepted, setAccepted] = useState(false);
  const [form, setForm] = useState({ user: '', port: '', max: '', area: '', password: '' });
  const [journal, setJournal] = useState<Journal | null>(null);
  const [kind, setKind] = useState<(typeof KINDS)[number]>('all');
  const [technical, setTechnical] = useState(false);
  const [account, setAccount] = useState<Account | null>(null);
  const [license, setLicense] = useState('');
  const [dialog, setDialog] = useState<'remove' | 'password' | 'ims' | 'intl' | 'mode' | 'wifi' | 'removeWifi' | null>(null);
  const [purge, setPurge] = useState(false);

  const load = useCallback(async () => {
    try {
      setStatus(await apiFetch<VwStatus>(`/api/vowifi/status?lang=${lang}`));
    } catch {
      // the shell already shows connection and PIN problems
    }
  }, [lang]);

  const isInstalled = !!status?.installed;
  const loadLog = useCallback(async () => {
    try {
      setJournal(await apiFetch<Journal>(`/api/vowifi/log?lang=${lang}`));
    } catch {
      // without a PIN the panel refuses the log; the rest of the page still works
    }
  }, [lang]);

  useEffect(() => {
    if (!isInstalled) return;
    void loadLog();
    const id = window.setInterval(() => void loadLog(), 5000);
    return () => window.clearInterval(id);
  }, [isInstalled, loadLog]);

  const installing = !!status?.installing;
  useEffect(() => {
    void load();
    const id = window.setInterval(() => void load(), installing ? 1000 : 5000);
    return () => window.clearInterval(id);
  }, [load, installing]);

  useEffect(() => {
    const onSync = (ev: Event) => {
      if (String((ev as CustomEvent).detail || '').includes('vowifi')) void load();
    };
    window.addEventListener('nx:state_sync', onSync);
    return () => window.removeEventListener('nx:state_sync', onSync);
  }, [load]);

  const saved = useMemo(
    () => ({
      user: status?.user ?? '',
      port: String(status?.port ?? ''),
      max: String(status?.max_call_minutes ?? ''),
      area: status?.area_code ?? '',
      password: '',
    }),
    [status?.user, status?.port, status?.max_call_minutes, status?.area_code],
  );
  useEffect(() => setForm(saved), [saved]);

  const run = async (path: string, method: string, body?: unknown, done?: string) => {
    setBusy(true);
    try {
      setStatus(
        await apiFetch<VwStatus>(`${path}${path.includes('?') ? '&' : '?'}lang=${lang}`, {
          method,
          body: body === undefined ? undefined : JSON.stringify(body),
        }),
      );
      if (done) notify(done, 'success');
      return true;
    } catch (e) {
      notify((e as Error).message, 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  const read = async <T,>(path: string, set: (v: T) => void) => {
    try {
      set(await apiFetch<T>(path));
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const showAccount = () => read<Account>('/api/vowifi/account', setAccount);

  const dirty = (Object.keys(saved) as (keyof typeof saved)[]).some((k) => form[k] !== saved[k]);

  const saveSettings = async () => {
    const q: Record<string, unknown> = {};
    if (form.user !== saved.user) q.user = form.user;
    if (form.port !== saved.port) q.port = Number(form.port);
    if (form.max !== saved.max) q.max_call_minutes = Number(form.max);
    if (form.area !== saved.area) q.area_code = form.area;
    if (form.password) q.password = form.password;
    if (await run('/api/vowifi/config', 'POST', q, t('vw.saved'))) {
      setForm((f) => ({ ...f, password: '' }));
      if (account) void showAccount();
    }
  };

  const events = (journal?.events ?? []).filter((e) => (technical || e.level !== 'debug') && (kind === 'all' || e.kind === kind));

  const logText = () =>
    [...(journal?.events ?? [])]
      .reverse()
      .map((e) => `${new Date(e.at * 1000).toISOString()} [${e.kind}/${e.level}] ${e.text || e.raw}${e.raw && e.text ? ` | ${e.raw}` : ''}${e.count > 1 ? ` (x${e.count})` : ''}`)
      .join('\n');

  const download = () => {
    const url = URL.createObjectURL(new Blob([logText()], { type: 'text/plain' }));
    const a = document.createElement('a');
    a.href = url;
    a.download = 'vowifi-log.txt';
    a.click();
    URL.revokeObjectURL(url);
  };

  const clearLog = async () => {
    try {
      await apiFetch('/api/vowifi/log', { method: 'DELETE' });
      await loadLog();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  if (!status) return null;

  const line = status.line;
  const volte = status.mode === 'volte';
  const other: Mode = volte ? 'vowifi' : 'volte';
  const installed = !!status.installed;
  const canUpdate = installed && status.outdated;
  const removingWifi = dialog === 'removeWifi';
  const approve = (id: string, allow: boolean | null, done: string) => void run('/api/vowifi/profile', 'POST', { id, allow }, done);
  const profile = status.profile;
  const label = (p: Profile) => `${p.name || carrier(p.network)} · …${p.tail}`;
  const now = Date.now() / 1000;
  const info = status.info;
  const phones = journal?.phones ?? [];
  const calls = journal?.calls ?? [];
  const percent = status.total > 0 ? Math.min(100, (status.got / status.total) * 100) : undefined;

  return (
    <Stack spacing={2} sx={{ maxWidth: 760 }}>
      <Card>
        <CardHeader
          avatar={<PhoneInTalkRoundedIcon color="primary" />}
          title={t('vw.title')}
          subheader={t('vw.intro')}
          action={
            <Chip
              size="small"
              label={installed ? t(`vw.state.${line.state}`) : t('vw.notInstalled')}
              color={installed ? COLORS[line.state] : 'default'}
            />
          }
        />
        <CardContent>
          <Stack spacing={2}>
            <Alert severity="warning">
              <strong>{t('vw.emergencyTitle')}</strong> {t('vw.emergency')}
            </Alert>
            {installed && (
              <>
                <FormControlLabel
                  control={
                    <Switch
                      checked={status.enabled}
                      disabled={busy || installing}
                      onChange={(e) => void run('/api/vowifi/config', 'POST', { enabled: e.target.checked })}
                    />
                  }
                  label={<HelpLabel label={t('vw.enabled')} tip={t('tips.vwEnabled')} />}
                />
                <Box>
                  <FormLabel id="vw-mode">{t('vw.mode')}</FormLabel>
                  <RadioGroup aria-labelledby="vw-mode" value={status.mode} onChange={() => setDialog('mode')}>
                    {(['volte', 'vowifi'] as const).map((m) => (
                      <FormControlLabel
                        key={m}
                        value={m}
                        sx={{ alignItems: 'flex-start', mt: 0.5 }}
                        disabled={busy || installing || (status.mode !== m && !(m === 'volte' ? status.volte_ready : status.wifi_ready))}
                        control={<Radio size="small" sx={{ py: 0.25 }} />}
                        label={
                          <>
                            <Typography variant="body2">{t(`vw.modes.${m}`)}</Typography>
                            <Typography variant="caption" color="text.secondary">
                              {t(m === 'volte' && !status.volte_ready ? 'vw.volteMissing' : `vw.modeHint.${m}`)}
                            </Typography>
                          </>
                        }
                      />
                    ))}
                  </RadioGroup>
                  {!canUpdate && !status.wifi_ready && (
                    <Button size="small" variant="outlined" sx={{ mt: 1 }} disabled={busy || installing} onClick={() => setDialog('wifi')}>
                      {t('vw.wifiInstall')}
                    </Button>
                  )}
                  {status.wifi_ready && volte && (
                    <Button size="small" color="inherit" sx={{ mt: 1 }} disabled={busy || installing} onClick={() => setDialog('removeWifi')}>
                      {t('vw.wifiRemove')}
                    </Button>
                  )}
                </Box>
                {profile && (
                  <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap" alignItems="center">
                    <Typography variant="body2">
                      {t('vw.profile')}: <strong>{label(profile)}</strong> · {carrier(profile.network)}
                    </Typography>
                    <Chip
                      size="small"
                      variant="outlined"
                      color={profile.state === 'allowed' ? 'success' : profile.state === 'denied' ? 'error' : 'warning'}
                      label={t(`vw.pstate.${profile.state}`)}
                    />
                  </Stack>
                )}
                {profile && profile.state !== 'allowed' && (
                  <Alert severity="warning">
                    {t(profile.state === 'new' ? 'vw.askProfile' : 'vw.deniedProfile')} {!volte && t(`vw.server_${profile.server ?? 'unknown'}`)}
                    <Stack direction="row" spacing={1} sx={{ mt: 1 }}>
                      <Button size="small" variant="contained" disabled={busy} onClick={() => approve(profile.id, true, t('vw.allowed'))}>
                        {t('vw.allow')}
                      </Button>
                      {profile.state === 'new' && (
                        <Button size="small" color="inherit" disabled={busy} onClick={() => approve(profile.id, false, t('vw.refused'))}>
                          {t('vw.refuse')}
                        </Button>
                      )}
                    </Stack>
                  </Alert>
                )}
                {status.next_attempt && (
                  <Alert severity="info">{t('vw.nextAttempt', { time: clock(status.next_attempt) })}</Alert>
                )}
                {line.message && line.state !== 'blocked' && <Alert severity={line.state === 'failed' ? 'error' : 'info'}>{line.message}</Alert>}
                {line.state !== 'off' && line.state !== 'blocked' && (
                  <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap">
                    <Chip size="small" variant="outlined" color={line.voice ? 'success' : 'default'} label={line.voice ? t('vw.voiceOk') : t('vw.voiceNo')} />
                    <Chip
                      size="small"
                      variant="outlined"
                      color={line.sms ? 'success' : 'default'}
                      label={t(line.sms ? 'vw.smsOk' : volte ? 'vw.smsModem' : 'vw.smsNo')}
                    />
                    {line.in_call && <Chip size="small" color="primary" label={t('vw.inCall')} />}
                    {line.expires_at && (
                      <Chip
                        size="small"
                        variant="outlined"
                        label={t('vw.validUntil', {
                          time: new Date(line.expires_at * 1000).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }),
                        })}
                      />
                    )}
                    {line.code && <Chip size="small" variant="outlined" label={line.code} />}
                  </Stack>
                )}
                {info && (
                  <Box sx={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(150px, 1fr))', gap: 1.5 }}>
                    {(
                      [
                        ['onFor', span(now - info.since)],
                        ['network', carrier(info.network)],
                        ...(volte ? [] : [['lastSignal', info.alive_at ? t('vw.ago', { time: span(now - info.alive_at) }) : '--'] as const]),
                        ['phones', phones.length ? phones.map((p) => p.ip).join(', ') : t('vw.none')],
                        ['callCount', String(calls.length)],
                        ['restarts', String(status.restarts)],
                        ['memory', info.memory_kb ? `${(info.memory_kb / 1024).toFixed(0)} MB` : '--'],
                      ] as const
                    ).map(([k, v]) => (
                      <div key={k}>
                        <Typography variant="caption" color="text.secondary">
                          {t(`vw.${k}`)}
                        </Typography>
                        <Typography variant="body2">{v}</Typography>
                      </div>
                    ))}
                  </Box>
                )}
                {info && phones.length === 0 && <Alert severity="info">{t('vw.noPhone')}</Alert>}
                {line.state !== 'off' && (
                  <div>
                    <Button variant="outlined" size="small" disabled={busy} onClick={() => void run('/api/vowifi/restart', 'POST', undefined, t('vw.restarting'))}>
                      {t('vw.restart')}
                    </Button>
                  </div>
                )}
              </>
            )}
          </Stack>
        </CardContent>
      </Card>

      {(!installed || canUpdate || installing || status.install_error) && (
        <Card>
          <CardHeader
            title={canUpdate ? t('vw.updateTitle', { version: status.available }) : t(installed ? 'vw.wifiTitle' : 'vw.installTitle')}
            subheader={t(status.wifi_ready ? 'vw.updateHint' : installed && !canUpdate ? 'vw.wifiHint' : 'vw.installHint')}
          />
          <CardContent>
            <Stack spacing={1.5} alignItems="flex-start">
              {status.install_error && <Alert severity="error">{status.install_error}</Alert>}
              <Typography variant="body2" component="ul" sx={{ m: 0, pl: 2.5 }}>
                <li>{t('vw.noticeCost')}</li>
                <li>{t('vw.noticeCarrier')}</li>
                <li>{t('vw.noticeRisk')}</li>
              </Typography>
              <Typography variant="body2">
                {t('vw.license')}{' '}
                <Link href={status.source_url} target="_blank" rel="noreferrer">
                  {t('vw.source')}
                </Link>
              </Typography>
              {(!installed || canUpdate) && (
                <FormControlLabel
                  control={<Checkbox checked={accepted} disabled={installing} onChange={(e) => setAccepted(e.target.checked)} />}
                  label={t('vw.accept')}
                />
              )}
              {installing ? (
                <Stack spacing={0.5} sx={{ width: '100%' }}>
                  <LinearProgress variant={percent === undefined ? 'indeterminate' : 'determinate'} value={percent} />
                  <Typography variant="caption">{t('vw.downloading', { mb: (status.got / 1e6).toFixed(1) })}</Typography>
                </Stack>
              ) : installed && !canUpdate ? null : (
                <Button
                  variant="contained"
                  disabled={busy || !accepted}
                  onClick={() => void run('/api/vowifi/install', 'POST', { accept: true })}
                >
                  {installed ? t('vw.update') : t('vw.install')}
                </Button>
              )}
            </Stack>
          </CardContent>
        </Card>
      )}

      {installed && (
        <Card>
          <CardHeader title={t('vw.accountTitle')} subheader={t('vw.accountHint')} />
          <CardContent>
            <Stack spacing={2} alignItems="flex-start">
              {account ? (
                <Table size="small">
                  <TableBody>
                    {(
                      [
                        ['server', `${account.server}:${account.port}`],
                        ['transport', account.transport],
                        ['user', account.user],
                        ['password', account.password],
                        ['codecs', account.codecs.join(', ')],
                      ] as const
                    ).map(([k, v]) => (
                      <TableRow key={k}>
                        <TableCell sx={{ pl: 0 }}>{t(`vw.${k}`)}</TableCell>
                        <TableCell sx={{ fontFamily: 'monospace', wordBreak: 'break-all', userSelect: 'all' }}>{v}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              ) : null}
              <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap">
                <Button variant="outlined" onClick={() => (account ? setAccount(null) : void showAccount())}>
                  {account ? t('vw.hide') : t('vw.show')}
                </Button>
                <Button disabled={busy} onClick={() => setDialog('password')}>
                  {t('vw.newPassword')}
                </Button>
              </Stack>
              <Typography variant="body2" color="text.secondary">
                {t('vw.phoneHint')}
              </Typography>
            </Stack>
          </CardContent>
        </Card>
      )}

      {installed && (
        <Card>
          <CardHeader title={t('vw.settingsTitle')} subheader={t('vw.settingsHint')} />
          <CardContent>
            <Stack spacing={2} alignItems="flex-start">
              <Box sx={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fit, minmax(210px, 1fr))', gap: 2, width: '100%' }}>
                {(
                  [
                    ['user', 'user', 'userHint', false],
                    ['password', 'ownPassword', 'ownPasswordHint', false],
                    ['port', 'port', 'portHint', true],
                    ['area', 'areaCode', 'areaHint', true],
                    ['max', 'maxCall', 'maxCallHint', true],
                  ] as const
                ).map(([k, label, hint, digits]) => (
                  <TextField
                    key={k}
                    size="small"
                    type={k === 'password' ? 'password' : 'text'}
                    autoComplete={k === 'password' ? 'new-password' : 'off'}
                    label={t(`vw.${label}`)}
                    helperText={t(`vw.${hint}`)}
                    value={form[k]}
                    disabled={busy}
                    slotProps={{ htmlInput: digits ? { inputMode: 'numeric', maxLength: 5 } : {} }}
                    onChange={(e) => {
                      const v = digits ? e.target.value.replace(/\D/g, '') : e.target.value;
                      setForm((f) => ({ ...f, [k]: v }));
                    }}
                  />
                ))}
              </Box>
              <Box>
                <FormControlLabel
                  control={
                    <Switch
                      checked={status.international && status.international_ready}
                      disabled={busy || !status.international_ready}
                      onChange={(e) =>
                        e.target.checked ? setDialog('intl') : void run('/api/vowifi/config', 'POST', { international: false }, t('vw.saved'))
                      }
                    />
                  }
                  label={<HelpLabel label={t('vw.intl')} tip={t('tips.vwIntl')} />}
                />
                {!status.international_ready && (
                  <Typography variant="body2" color="text.secondary">
                    {t('vw.intlOld')}
                  </Typography>
                )}
              </Box>
              <Box sx={volte ? { display: 'none' } : undefined}>
                <FormControlLabel
                  control={
                    <Switch
                      checked={status.ims_off}
                      disabled={busy}
                      onChange={(e) => (e.target.checked ? setDialog('ims') : void run('/api/vowifi/config', 'POST', { ims_off: false }, t('vw.saved')))}
                    />
                  }
                  label={<HelpLabel label={t('vw.imsOff')} tip={t('tips.vwIms')} />}
                />
                {status.ims_changed && <Alert severity="warning">{t('vw.imsChanged')}</Alert>}
              </Box>
              <Stack direction="row" spacing={1}>
                <Button variant="contained" disabled={busy || !dirty} onClick={() => void saveSettings()}>
                  {t('vw.save')}
                </Button>
                <Button disabled={busy || !dirty} onClick={() => setForm(saved)}>
                  {t('vw.discard')}
                </Button>
              </Stack>
            </Stack>
          </CardContent>
        </Card>
      )}

      {installed && status.profiles.length > 0 && (
        <Card>
          <CardHeader title={t('vw.profilesTitle')} subheader={t('vw.profilesHint')} />
          <CardContent>
            <Stack spacing={1}>
              {status.profiles.map((p) => (
                <Stack key={p.id} direction="row" spacing={1} useFlexGap flexWrap="wrap" alignItems="center">
                  <Typography variant="body2" sx={{ flexGrow: 1 }}>
                    {label(p)}
                    {p.active && ` · ${t('vw.inUse')}`}
                  </Typography>
                  <Chip size="small" variant="outlined" color={p.state === 'allowed' ? 'success' : 'error'} label={t(`vw.pstate.${p.state}`)} />
                  <Button
                    size="small"
                    disabled={busy}
                    onClick={() => approve(p.id, p.state !== 'allowed', t(p.state === 'allowed' ? 'vw.refused' : 'vw.allowed'))}
                  >
                    {t(p.state === 'allowed' ? 'vw.refuse' : 'vw.allow')}
                  </Button>
                  <Button size="small" color="error" disabled={busy} onClick={() => approve(p.id, null, t('vw.forgotten'))}>
                    {t('vw.forget')}
                  </Button>
                </Stack>
              ))}
            </Stack>
          </CardContent>
        </Card>
      )}

      {installed && (
        <Card>
          <CardHeader title={t('vw.callsTitle')} subheader={t('vw.callsHint')} />
          <CardContent>
            {calls.length === 0 ? (
              <Typography variant="body2">{t('vw.callsEmpty')}</Typography>
            ) : (
              <Box sx={{ overflowX: 'auto' }}>
                <Table size="small">
                  <TableHead>
                    <TableRow>
                      {(['when', 'direction', 'duration', 'codecs2', 'loss', 'endedBy'] as const).map((k) => (
                        <TableCell key={k}>{t(`vw.${k}`)}</TableCell>
                      ))}
                    </TableRow>
                  </TableHead>
                  <TableBody>
                    {calls.map((c, i) => (
                      <TableRow key={`${c.at}-${i}`}>
                        <TableCell>{stamp(c.at)}</TableCell>
                        <TableCell>{c.incoming ? t('vw.received') : t('vw.made')}</TableCell>
                        <TableCell>{span(c.seconds)}</TableCell>
                        <TableCell>{c.carrier_codec ? `${c.codec} / ${c.carrier_codec}` : c.codec}</TableCell>
                        <TableCell>{c.lost ?? '--'}</TableCell>
                        <TableCell>{t(`vw.end.${c.ended_by}`, { defaultValue: c.ended_by })}</TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
              </Box>
            )}
          </CardContent>
        </Card>
      )}

      {installed && (
        <Card>
          <CardHeader title={t('vw.logTitle')} subheader={t('vw.logHint')} />
          <CardContent>
            <Tabs value={kind} onChange={(_, v) => setKind(v)} variant="scrollable" scrollButtons="auto" sx={{ mb: 1 }}>
              {KINDS.map((k) => (
                <Tab key={k} value={k} label={t(`vw.kind.${k}`)} />
              ))}
            </Tabs>
            <Box sx={{ maxHeight: 360, overflowY: 'auto', pr: 1 }}>
              {events.length === 0 && <Typography variant="body2">{t('vw.logEmpty')}</Typography>}
              {events.map((e, i) => (
                <Stack key={`${e.at}-${i}`} direction="row" spacing={1.5} sx={{ py: 0.5 }}>
                  <Typography variant="caption" color="text.secondary" sx={{ whiteSpace: 'nowrap', pt: 0.25 }}>
                    {stamp(e.at)}
                  </Typography>
                  <Box sx={{ minWidth: 0 }}>
                    <Typography variant="body2" color={LEVEL_COLOR[e.level]} sx={{ overflowWrap: 'anywhere' }}>
                      {e.text || e.raw}
                      {e.count > 1 && ` (${e.count}x)`}
                    </Typography>
                    {technical && e.text && e.raw && (
                      <Typography variant="caption" color="text.disabled" sx={{ fontFamily: 'monospace', overflowWrap: 'anywhere' }}>
                        {e.raw}
                      </Typography>
                    )}
                  </Box>
                </Stack>
              ))}
            </Box>
            <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap" alignItems="center" sx={{ mt: 1 }}>
              <FormControlLabel
                control={<Switch size="small" checked={technical} onChange={(e) => setTechnical(e.target.checked)} />}
                label={t('vw.technical')}
              />
              <Button size="small" disabled={!journal?.events.length} onClick={download}>
                {t('vw.download')}
              </Button>
              <Button size="small" disabled={!journal?.events.length} onClick={() => void clearLog()}>
                {t('vw.clear')}
              </Button>
            </Stack>
          </CardContent>
        </Card>
      )}

      {installed && (
        <Card>
          <CardHeader
            title={t('vw.smsTitle')}
            subheader={t('vw.smsHint')}
            action={
              <Button size="small" onClick={() => setActiveTab('comms')}>
                {t('vw.smsOpen')}
              </Button>
            }
          />
        </Card>
      )}

      {installed && (
        <Card>
          <CardHeader title={t('vw.aboutTitle', { version: status.installed })} subheader={t('vw.license')} />
          <CardContent>
            <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap">
              <Button href={status.source_url} target="_blank" rel="noreferrer">
                {t('vw.source')}
              </Button>
              <Button onClick={() => void read<string>('/api/vowifi/license', setLicense)}>{t('vw.licenses')}</Button>
              <Button color="error" disabled={busy || installing} onClick={() => setDialog('remove')}>
                {t('vw.remove')}
              </Button>
            </Stack>
          </CardContent>
        </Card>
      )}

      <Dialog open={dialog === 'password'} onClose={() => setDialog(null)}>
        <DialogTitle>{t('vw.newPassword')}</DialogTitle>
        <DialogContent>{t('vw.newPasswordConfirm')}</DialogContent>
        <DialogActions>
          <Button onClick={() => setDialog(null)}>{t('vw.cancel')}</Button>
          <Button
            onClick={() => {
              setDialog(null);
              void run('/api/vowifi/config', 'POST', { new_password: true }, t('vw.saved')).then((ok) => (ok ? showAccount() : undefined));
            }}
          >
            {t('vw.newPassword')}
          </Button>
        </DialogActions>
      </Dialog>

      <Dialog open={dialog === 'mode'} onClose={() => setDialog(null)}>
        <DialogTitle>{t(`vw.modeTitle.${other}`)}</DialogTitle>
        <DialogContent>{t(`vw.modeConfirm.${other}`)}</DialogContent>
        <DialogActions>
          <Button onClick={() => setDialog(null)}>{t('vw.cancel')}</Button>
          <Button
            onClick={() => {
              setDialog(null);
              void run('/api/vowifi/config', 'POST', { mode: other }, t('vw.saved'));
            }}
          >
            {t('vw.change')}
          </Button>
        </DialogActions>
      </Dialog>

      <Dialog open={dialog === 'ims'} onClose={() => setDialog(null)}>
        <DialogTitle>{t('vw.imsOff')}</DialogTitle>
        <DialogContent>{t('vw.imsConfirm')}</DialogContent>
        <DialogActions>
          <Button onClick={() => setDialog(null)}>{t('vw.cancel')}</Button>
          <Button
            color="warning"
            onClick={() => {
              setDialog(null);
              void run('/api/vowifi/config', 'POST', { ims_off: true }, t('vw.saved'));
            }}
          >
            {t('vw.imsEnable')}
          </Button>
        </DialogActions>
      </Dialog>

      <Dialog open={dialog === 'intl'} onClose={() => setDialog(null)}>
        <DialogTitle>{t('vw.intl')}</DialogTitle>
        <DialogContent>{t('vw.intlConfirm')}</DialogContent>
        <DialogActions>
          <Button onClick={() => setDialog(null)}>{t('vw.cancel')}</Button>
          <Button
            color="warning"
            onClick={() => {
              setDialog(null);
              void run('/api/vowifi/config', 'POST', { international: true }, t('vw.saved'));
            }}
          >
            {t('vw.intlEnable')}
          </Button>
        </DialogActions>
      </Dialog>

      <Dialog open={dialog === 'wifi'} onClose={() => setDialog(null)}>
        <DialogTitle>{t('vw.wifiTitle')}</DialogTitle>
        <DialogContent>
          <Typography variant="body2" gutterBottom>
            {t('vw.wifiHint')}
          </Typography>
          <Typography variant="body2" component="ul" sx={{ m: 0, pl: 2.5 }}>
            <li>{t('vw.noticeWifi')}</li>
            <li>{t('vw.noticeSms')}</li>
          </Typography>
          <Typography variant="body2" sx={{ mt: 1 }}>
            {t('vw.license')}{' '}
            <Link href={status.source_url} target="_blank" rel="noreferrer">
              {t('vw.source')}
            </Link>
          </Typography>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setDialog(null)}>{t('vw.cancel')}</Button>
          <Button
            onClick={() => {
              setDialog(null);
              void run('/api/vowifi/install', 'POST', { accept: true, part: 'vowifi' });
            }}
          >
            {t('vw.wifiAccept')}
          </Button>
        </DialogActions>
      </Dialog>

      <Dialog open={dialog === 'remove' || removingWifi} onClose={() => setDialog(null)}>
        <DialogTitle>{t(removingWifi ? 'vw.wifiRemove' : 'vw.remove')}</DialogTitle>
        <DialogContent>
          <Typography variant="body2">{t(removingWifi ? 'vw.wifiRemoveConfirm' : 'vw.removeConfirm')}</Typography>
          <FormControlLabel control={<Checkbox checked={purge} onChange={(e) => setPurge(e.target.checked)} />} label={t('vw.purge')} />
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setDialog(null)}>{t('vw.cancel')}</Button>
          <Button
            color="error"
            onClick={() => {
              setDialog(null);
              if (!removingWifi) {
                setAccount(null);
                setAccepted(false);
              }
              void run(`/api/vowifi?purge=${purge}&part=${removingWifi ? 'vowifi' : 'phone'}`, 'DELETE', undefined, t('vw.removed'));
            }}
          >
            {t('vw.remove')}
          </Button>
        </DialogActions>
      </Dialog>

      <Dialog open={!!license} onClose={() => setLicense('')} maxWidth="md" fullWidth>
        <DialogTitle>{t('vw.licenses')}</DialogTitle>
        <DialogContent>
          <Typography component="pre" variant="caption" sx={{ whiteSpace: 'pre-wrap', fontFamily: 'monospace' }}>
            {license}
          </Typography>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setLicense('')}>{t('vw.close')}</Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
};
