import React, { useCallback, useEffect, useState } from 'react';
import {
  Alert,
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
  LinearProgress,
  Link,
  Stack,
  Switch,
  Table,
  TableBody,
  TableCell,
  TableRow,
  TextField,
  Typography,
} from '@mui/material';
import PhoneInTalkRoundedIcon from '@mui/icons-material/PhoneInTalkRounded';
import { useTranslation } from 'react-i18next';
import { apiFetch } from '../api/client';
import { useApp } from '../context/AppContext';
import { HelpLabel } from '../components/HelpTip';

type LineState = 'off' | 'starting' | 'registering' | 'registered' | 'recovering' | 'failed';

interface VwStatus {
  installed: string;
  available: string;
  installing: boolean;
  got: number;
  total: number;
  install_error: string;
  enabled: boolean;
  area_code: string;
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

interface Sms {
  id: string;
  at: string;
  from: string;
  text: string;
}

const COLORS: Record<LineState, 'default' | 'info' | 'success' | 'warning' | 'error'> = {
  off: 'default',
  starting: 'info',
  registering: 'info',
  registered: 'success',
  recovering: 'warning',
  failed: 'error',
};

export const VowifiPage: React.FC = () => {
  const { t, i18n } = useTranslation();
  const { notify } = useApp();
  const lang = i18n.language.startsWith('pt') ? 'pt' : 'en';

  const [status, setStatus] = useState<VwStatus | null>(null);
  const [busy, setBusy] = useState(false);
  const [accepted, setAccepted] = useState(false);
  const [area, setArea] = useState('');
  const [account, setAccount] = useState<Account | null>(null);
  const [sms, setSms] = useState<Sms[] | null>(null);
  const [license, setLicense] = useState('');
  const [dialog, setDialog] = useState<'remove' | 'password' | null>(null);
  const [purge, setPurge] = useState(false);

  const load = useCallback(async () => {
    try {
      setStatus(await apiFetch<VwStatus>(`/api/vowifi/status?lang=${lang}`));
    } catch {
      // the shell already shows connection and PIN problems
    }
  }, [lang]);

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

  useEffect(() => {
    if (status) setArea(status.area_code);
  }, [status?.area_code]);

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

  const saveArea = () => {
    if (!status || area.trim() === status.area_code) return;
    void run('/api/vowifi/config', 'POST', { area_code: area }, t('vw.saved')).then((ok) => !ok && setArea(status.area_code));
  };

  if (!status) return null;

  const line = status.line;
  const installed = !!status.installed;
  const canUpdate = installed && status.installed !== status.available;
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
                {line.message && <Alert severity={line.state === 'failed' ? 'error' : 'info'}>{line.message}</Alert>}
                {line.state !== 'off' && (
                  <Stack direction="row" spacing={1} useFlexGap flexWrap="wrap">
                    <Chip size="small" variant="outlined" color={line.voice ? 'success' : 'default'} label={line.voice ? t('vw.voiceOk') : t('vw.voiceNo')} />
                    <Chip size="small" variant="outlined" color={line.sms ? 'success' : 'default'} label={line.sms ? t('vw.smsOk') : t('vw.smsNo')} />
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
              </>
            )}
          </Stack>
        </CardContent>
      </Card>

      {(!installed || canUpdate || installing || status.install_error) && (
        <Card>
          <CardHeader
            title={installed ? t('vw.updateTitle', { version: status.available }) : t('vw.installTitle')}
            subheader={t('vw.installHint')}
          />
          <CardContent>
            <Stack spacing={1.5} alignItems="flex-start">
              {status.install_error && <Alert severity="error">{status.install_error}</Alert>}
              <Typography variant="body2" component="ul" sx={{ m: 0, pl: 2.5 }}>
                <li>{t('vw.noticeCost')}</li>
                <li>{t('vw.noticeSms')}</li>
                <li>{t('vw.noticeCarrier')}</li>
                <li>{t('vw.noticeRisk')}</li>
              </Typography>
              <Typography variant="body2">
                {t('vw.license')}{' '}
                <Link href={status.source_url} target="_blank" rel="noreferrer">
                  {t('vw.source')}
                </Link>
              </Typography>
              <FormControlLabel
                control={<Checkbox checked={accepted} disabled={installing} onChange={(e) => setAccepted(e.target.checked)} />}
                label={t('vw.accept')}
              />
              {installing ? (
                <Stack spacing={0.5} sx={{ width: '100%' }}>
                  <LinearProgress variant={percent === undefined ? 'indeterminate' : 'determinate'} value={percent} />
                  <Typography variant="caption">{t('vw.downloading', { mb: (status.got / 1e6).toFixed(1) })}</Typography>
                </Stack>
              ) : (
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
              <TextField
                size="small"
                label={t('vw.areaCode')}
                helperText={t('vw.areaHint')}
                value={area}
                disabled={busy}
                slotProps={{ htmlInput: { inputMode: 'numeric', maxLength: 2 } }}
                onChange={(e) => setArea(e.target.value.replace(/\D/g, ''))}
                onBlur={saveArea}
                onKeyDown={(e) => e.key === 'Enter' && (e.target as HTMLElement).blur()}
              />
              <Typography variant="body2" color="text.secondary">
                {t('vw.phoneHint')}
              </Typography>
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
              <Button size="small" onClick={() => void read<{ messages: Sms[] }>('/api/vowifi/sms', (d) => setSms(d.messages))}>
                {sms ? t('vw.refresh') : t('vw.show')}
              </Button>
            }
          />
          {sms && (
            <CardContent>
              {sms.length === 0 && <Typography variant="body2">{t('vw.smsEmpty')}</Typography>}
              <Stack spacing={1.5}>
                {sms.map((m) => (
                  <div key={m.id}>
                    <Typography variant="caption" color="text.secondary">
                      {m.from} · {new Date(m.at).toLocaleString()}
                    </Typography>
                    <Typography variant="body2" sx={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>
                      {m.text}
                    </Typography>
                  </div>
                ))}
              </Stack>
            </CardContent>
          )}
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

      <Dialog open={dialog === 'remove'} onClose={() => setDialog(null)}>
        <DialogTitle>{t('vw.remove')}</DialogTitle>
        <DialogContent>
          <Typography variant="body2">{t('vw.removeConfirm')}</Typography>
          <FormControlLabel control={<Checkbox checked={purge} onChange={(e) => setPurge(e.target.checked)} />} label={t('vw.purge')} />
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setDialog(null)}>{t('vw.cancel')}</Button>
          <Button
            color="error"
            onClick={() => {
              setDialog(null);
              setAccount(null);
              setSms(null);
              setAccepted(false);
              void run(`/api/vowifi?purge=${purge}`, 'DELETE', undefined, t('vw.removed'));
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
