import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  Alert,
  Box,
  Button,
  Card,
  CardContent,
  CardHeader,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControl,
  FormControlLabel,
  FormHelperText,
  InputLabel,
  MenuItem,
  Select,
  Stack,
  Switch,
  TextField,
  Typography,
} from '@mui/material';
import TelegramIcon from '@mui/icons-material/Telegram';
import QRCode from 'qrcode';
import { useTranslation } from 'react-i18next';
import { apiFetch } from '../api/client';
import { useApp } from '../context/AppContext';
import { HelpLabel } from '../components/HelpTip';

interface TgStatus {
  configured: boolean;
  enabled: boolean;
  running: boolean;
  online: boolean;
  busy: boolean;
  error: string;
  pairing: { link: string; code: string; expires_at: number } | null;
  lang: 'pt' | 'en';
  bot_username: string;
  owner_name: string;
  alerts: boolean;
  temp_max: number;
  sms_alert: boolean;
  sms_text: boolean;
  sms_push: boolean;
  importable: boolean;
}

type TgOptions = Partial<Pick<TgStatus, 'enabled' | 'lang' | 'alerts' | 'temp_max' | 'sms_alert' | 'sms_text' | 'sms_push'>>;

export const TelegramPage: React.FC = () => {
  const { t, i18n } = useTranslation();
  const { notify } = useApp();
  const lang = i18n.language.startsWith('pt') ? 'pt' : 'en';

  const [status, setStatus] = useState<TgStatus | null>(null);
  const [token, setToken] = useState('');
  const [temp, setTemp] = useState('');
  const [busy, setBusy] = useState(false);
  const [confirmUnlink, setConfirmUnlink] = useState(false);
  const [qr, setQr] = useState('');
  const [left, setLeft] = useState(0);
  const deadline = useRef(0);
  const wasPairing = useRef(false);

  const accept = useCallback(
    (d: TgStatus) => {
      if (wasPairing.current && !d.pairing && d.configured && d.running) notify(t('tg.linked'), 'success');
      wasPairing.current = !!d.pairing;
      setStatus(d);
    },
    [notify, t],
  );

  const load = useCallback(async () => {
    try {
      accept(await apiFetch<TgStatus>(`/api/telegram/status?lang=${lang}`));
    } catch {
      // the shell already shows connection and PIN problems
    }
  }, [accept, lang]);

  const pairing = status?.pairing ?? null;
  const link = pairing?.link ?? '';

  useEffect(() => {
    void load();
    const id = window.setInterval(() => void load(), pairing ? 2000 : 5000);
    return () => window.clearInterval(id);
  }, [load, !!pairing]);

  useEffect(() => {
    const onSync = (ev: Event) => {
      if (String((ev as CustomEvent).detail || '').includes('telegram')) void load();
    };
    window.addEventListener('nx:state_sync', onSync);
    return () => window.removeEventListener('nx:state_sync', onSync);
  }, [load]);

  useEffect(() => {
    setQr('');
    if (!link) return;
    let live = true;
    QRCode.toDataURL(link, { width: 240, margin: 2, errorCorrectionLevel: 'M' })
      .then((url) => live && setQr(url))
      .catch(() => undefined);
    // counts on this device: the router clock may be wrong
    deadline.current = Date.now() + 600_000;
    const tick = () => setLeft(Math.max(0, Math.round((deadline.current - Date.now()) / 1000)));
    tick();
    const id = window.setInterval(tick, 1000);
    return () => {
      live = false;
      window.clearInterval(id);
    };
  }, [link]);

  useEffect(() => {
    if (status) setTemp(String(status.temp_max));
  }, [status?.temp_max]);

  const run = async (path: string, method: string, body?: unknown, done?: string) => {
    setBusy(true);
    try {
      const d = await apiFetch<TgStatus & { ok?: boolean }>(`${path}?lang=${lang}`, {
        method,
        body: body === undefined ? undefined : JSON.stringify(body),
      });
      if (!d.ok) accept(d);
      if (done) notify(done, 'success');
      return true;
    } catch (e) {
      notify((e as Error).message, 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  const config = (q: TgOptions) => run('/api/telegram/config', 'POST', q, t('tg.saved'));

  const setup = async (tok: string) => {
    if (await run('/api/telegram/setup', 'POST', { token: tok })) setToken('');
  };

  const saveTemp = () => {
    const n = parseFloat(temp.replace(',', '.'));
    if (!status || n === status.temp_max) return;
    if (Number.isNaN(n)) {
      setTemp(String(status.temp_max));
      return;
    }
    void config({ temp_max: n }).then((ok) => !ok && setTemp(String(status.temp_max)));
  };

  if (!status) return null;

  const chip = !status.configured
    ? { label: t('tg.notLinked'), color: 'default' as const }
    : status.busy
      ? { label: t('tg.busy'), color: 'warning' as const }
      : !status.running
        ? { label: t('tg.off'), color: 'default' as const }
        : status.online
          ? { label: t('tg.online'), color: 'success' as const }
          : { label: t('tg.offline'), color: 'error' as const };

  return (
    <Stack spacing={2} sx={{ maxWidth: 760 }}>
      <Card>
        <CardHeader
          avatar={<TelegramIcon color="primary" />}
          title={t('tg.statusTitle')}
          subheader={t('tg.intro')}
          action={<Chip size="small" label={chip.label} color={chip.color} />}
        />
        <CardContent>
          <Stack spacing={2}>
            {status.error && <Alert severity="error">{status.error}</Alert>}
            {status.configured && !pairing && (
              <>
                <Typography variant="body2">
                  {t('tg.bot')}:{' '}
                  {status.bot_username ? (
                    <a href={`https://t.me/${status.bot_username}`} target="_blank" rel="noreferrer" style={{ color: 'inherit' }}>
                      @{status.bot_username}
                    </a>
                  ) : (
                    '--'
                  )}
                  <br />
                  {t('tg.owner')}: {status.owner_name || '--'}
                </Typography>
                <Stack direction="row" spacing={2} useFlexGap flexWrap="wrap" alignItems="center">
                  <FormControlLabel
                    control={
                      <Switch checked={status.enabled} disabled={busy} onChange={(e) => void config({ enabled: e.target.checked })} />
                    }
                    label={<HelpLabel label={t('tg.enabled')} tip={t('tips.tgEnabled')} />}
                  />
                  <FormControl size="small" sx={{ minWidth: 160 }}>
                    <InputLabel id="tg-lang">{t('tg.botLanguage')}</InputLabel>
                    <Select
                      labelId="tg-lang"
                      label={t('tg.botLanguage')}
                      value={status.lang}
                      disabled={busy}
                      onChange={(e) => void config({ lang: e.target.value as 'pt' | 'en' })}
                    >
                      <MenuItem value="pt">Português</MenuItem>
                      <MenuItem value="en">English</MenuItem>
                    </Select>
                  </FormControl>
                  <Button variant="outlined" disabled={busy} onClick={() => void run('/api/telegram/test', 'POST', undefined, t('tg.testSent'))}>
                    {t('tg.test')}
                  </Button>
                </Stack>
                <Typography variant="body2" color="text.secondary">
                  {t('tg.safetyNote')}
                </Typography>
              </>
            )}
            <Alert severity="warning">{t('tg.risk')}</Alert>
          </Stack>
        </CardContent>
      </Card>

      {status.importable && !pairing && (
        <Card>
          <CardHeader title={t('tg.importTitle')} subheader={t('tg.importHint')} />
          <CardContent>
            <Button variant="contained" disabled={busy} onClick={() => void run('/api/telegram/import', 'POST', undefined, t('tg.imported'))}>
              {t('tg.importAction')}
            </Button>
          </CardContent>
        </Card>
      )}

      {pairing && (
        <Card>
          <CardHeader title={t('tg.pairTitle')} subheader={t('tg.pairHint')} />
          <CardContent>
            <Stack spacing={2} alignItems="flex-start">
              {qr && <Box component="img" src={qr} alt={pairing.link} sx={{ width: 240, height: 240, borderRadius: 2 }} />}
              <Typography variant="body2">
                {t('tg.pairManual')} <code>{pairing.code}</code>
              </Typography>
              <Typography variant="body2" color="text.secondary">
                {t('tg.waiting', { time: `${Math.floor(left / 60)}:${String(left % 60).padStart(2, '0')}` })}
              </Typography>
              <Stack direction="row" spacing={1}>
                <Button variant="contained" href={pairing.link} target="_blank" rel="noreferrer">
                  {t('tg.openLink')}
                </Button>
                <Button disabled={busy} onClick={() => void run('/api/telegram/cancel', 'POST')}>
                  {t('tg.cancel')}
                </Button>
              </Stack>
            </Stack>
          </CardContent>
        </Card>
      )}

      {!status.configured && !pairing && (
        <Card>
          <CardHeader title={t('tg.setupTitle')} />
          <CardContent>
            <Stack
              spacing={2}
              alignItems="flex-start"
              component="form"
              onSubmit={(e: React.FormEvent) => {
                e.preventDefault();
                void setup(token);
              }}
            >
              <Typography variant="body2">1. {t('tg.step1')}</Typography>
              <Button size="small" href="https://t.me/BotFather" target="_blank" rel="noreferrer">
                {t('tg.openBotFather')}
              </Button>
              <Typography variant="body2">2. {t('tg.step2')}</Typography>
              <TextField
                fullWidth
                size="small"
                type="password"
                label={t('tg.token')}
                value={token}
                onChange={(e) => setToken(e.target.value)}
                autoComplete="off"
              />
              <Button type="submit" variant="contained" disabled={busy || !token.trim()}>
                {t('tg.continue')}
              </Button>
            </Stack>
          </CardContent>
        </Card>
      )}

      {status.configured && !pairing && (
        <Card>
          <CardHeader title={t('tg.alertsTitle')} />
          <CardContent>
            <Stack spacing={1.5} alignItems="flex-start">
              <FormControlLabel
                control={<Switch checked={status.alerts} disabled={busy} onChange={(e) => void config({ alerts: e.target.checked })} />}
                label={<HelpLabel label={t('tg.alerts')} tip={t('tips.tgAlerts')} />}
              />
              <TextField
                size="small"
                type="number"
                label={t('tg.tempMax')}
                value={temp}
                disabled={busy || !status.alerts}
                onChange={(e) => setTemp(e.target.value)}
                onBlur={saveTemp}
                onKeyDown={(e) => e.key === 'Enter' && (e.target as HTMLElement).blur()}
                sx={{ width: 200 }}
              />
              <FormControlLabel
                control={<Switch checked={status.sms_alert} disabled={busy} onChange={(e) => void config({ sms_alert: e.target.checked })} />}
                label={<HelpLabel label={t('tg.smsAlert')} tip={t('tips.tgSmsAlert')} />}
              />
              <FormControlLabel
                control={
                  <Switch
                    checked={status.sms_alert && status.sms_push}
                    disabled={busy || !status.sms_alert}
                    onChange={(e) => void config({ sms_push: e.target.checked })}
                  />
                }
                label={<HelpLabel label={t('tg.smsPush')} tip={t('tips.tgSmsPush')} />}
              />
              <Box>
                <FormControlLabel
                  control={<Switch checked={status.sms_text} disabled={busy} onChange={(e) => void config({ sms_text: e.target.checked })} />}
                  label={<HelpLabel label={t('tg.smsText')} tip={t('tips.tgSmsText')} />}
                />
                <FormHelperText>{t('tg.smsTextHint')}</FormHelperText>
              </Box>
              <FormHelperText>{t('tg.changeOwnerHint')}</FormHelperText>
              <Stack direction="row" spacing={1}>
                <Button disabled={busy} onClick={() => void setup('')}>
                  {t('tg.changeOwner')}
                </Button>
                <Button color="error" disabled={busy} onClick={() => setConfirmUnlink(true)}>
                  {t('tg.unlink')}
                </Button>
              </Stack>
            </Stack>
          </CardContent>
        </Card>
      )}

      <Dialog open={confirmUnlink} onClose={() => setConfirmUnlink(false)}>
        <DialogTitle>{t('tg.unlink')}</DialogTitle>
        <DialogContent>{t('tg.unlinkConfirm')}</DialogContent>
        <DialogActions>
          <Button onClick={() => setConfirmUnlink(false)}>{t('tg.cancel')}</Button>
          <Button
            color="error"
            onClick={() => {
              setConfirmUnlink(false);
              void run('/api/telegram', 'DELETE', undefined, t('tg.unlinked'));
            }}
          >
            {t('tg.unlink')}
          </Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
};
