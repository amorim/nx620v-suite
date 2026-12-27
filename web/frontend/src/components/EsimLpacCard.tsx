import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  Alert,
  Box,
  Button,
  Card,
  CardContent,
  CardHeader,
  Checkbox,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  LinearProgress,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  TextField,
  Typography,
} from '@mui/material';
import { useTranslation } from 'react-i18next';
import { apiFetch } from '../api/client';
import { useApp } from '../context/AppContext';
import type { EsimJob, EsimLpacReading, EsimNotification, LpacStatus } from '../types/api';
import { ConsoleBox } from './ConsoleBox';

const formatKb = (n: number, lang: string) => `${(n / 1024).toLocaleString(lang, { maximumFractionDigits: 1 })} KB`;

/** Lê o QR no próprio navegador; a imagem não sai deste computador. */
async function readQr(file: File): Promise<string | null> {
  const { default: jsQR } = await import('jsqr');
  const bitmap = await createImageBitmap(file);
  const scale = Math.min(1, 1600 / Math.max(bitmap.width, bitmap.height));
  const canvas = document.createElement('canvas');
  canvas.width = Math.max(1, Math.round(bitmap.width * scale));
  canvas.height = Math.max(1, Math.round(bitmap.height * scale));
  const ctx = canvas.getContext('2d');
  if (!ctx) {
    bitmap.close();
    return null;
  }
  ctx.fillStyle = '#fff';
  ctx.fillRect(0, 0, canvas.width, canvas.height);
  ctx.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
  bitmap.close();
  const { data, width, height } = ctx.getImageData(0, 0, canvas.width, canvas.height);
  return jsQR(data, width, height)?.data ?? null;
}

interface Props {
  disabled: boolean;
  onActiveChange: (active: boolean) => void;
  onProfilesChanged: () => void;
}

export const EsimLpacCard: React.FC<Props> = ({ disabled, onActiveChange, onProfilesChanged }) => {
  const { t, i18n } = useTranslation();
  const { notify, confirmDanger } = useApp();
  const [status, setStatus] = useState<LpacStatus | null>(null);
  const [reading, setReading] = useState<EsimLpacReading | null>(null);
  const [busy, setBusy] = useState(false);
  const [job, setJob] = useState<EsimJob | null>(null);
  const [code, setCode] = useState('');
  const [confirmCode, setConfirmCode] = useState('');
  const [sendImei, setSendImei] = useState(false);
  const wasActive = useRef(false);

  const active = job?.state === 'running' || job?.state === 'preview';

  const pollJob = useCallback(async () => {
    setJob((await apiFetch<{ job: EsimJob | null }>('/api/esim/job')).job);
  }, []);

  useEffect(() => {
    apiFetch<LpacStatus>('/api/esim/lpac')
      .then(setStatus)
      .catch((e) => notify((e as Error).message, 'error'));
    pollJob().catch(() => undefined);
  }, [notify, pollJob]);

  useEffect(() => {
    if (!active) return undefined;
    // Uma falha isolada de rede não interrompe o acompanhamento.
    const id = window.setInterval(() => pollJob().catch(() => undefined), 1000);
    return () => window.clearInterval(id);
  }, [active, pollJob]);

  useEffect(() => {
    onActiveChange(active);
    if (wasActive.current && !active && job) {
      setReading(null);
      if (job.state === 'error') notify(job.error, 'error');
      else if (job.kind === 'download') notify(t('esim.installed'), 'success');
      else {
        const failed = job.result?.notifications?.some((n) => !n.ok);
        notify(t(failed ? 'esim.sendPartial' : 'esim.sendDone'), failed ? 'warning' : 'success');
      }
      if (job.kind === 'download') onProfilesChanged();
    }
    wasActive.current = active;
  }, [active, job, notify, onActiveChange, onProfilesChanged, t]);

  const run = async (action: () => Promise<void>): Promise<boolean> => {
    setBusy(true);
    try {
      await action();
      return true;
    } catch (e) {
      notify((e as Error).message, 'error');
      return false;
    } finally {
      setBusy(false);
    }
  };

  const start = (url: string, body: unknown) =>
    run(async () => {
      setJob((await apiFetch<{ job: EsimJob }>(url, { method: 'POST', body: JSON.stringify(body) })).job);
    });

  const install = () =>
    run(async () => {
      setStatus(await apiFetch<LpacStatus>('/api/esim/lpac/install', { method: 'POST' }));
      notify(t('esim.lpacInstalled'), 'success');
    });

  const read = () =>
    run(async () => {
      setReading(null);
      setReading(await apiFetch<EsimLpacReading>('/api/esim/notifications'));
    });

  const send = (items: EsimNotification[]) =>
    confirmDanger(
      t('esim.confirmSend', { count: items.length, servers: [...new Set(items.map((n) => n.address))].join(', ') }),
      async () => {
        await start('/api/esim/notifications/send', { seqs: items.map((n) => n.seq) });
      },
    );

  const download = async () => {
    const ok = await start('/api/esim/download', { code, confirm: confirmCode, send_imei: sendImei });
    if (ok) setConfirmCode('');
  };

  const pickQr = async (file: File | undefined) => {
    if (!file) return;
    try {
      const text = await readQr(file);
      if (text) setCode(text);
      else notify(t('esim.qrNotFound'), 'warning');
    } catch {
      notify(t('esim.qrNotFound'), 'warning');
    }
  };

  const matches = reading?.eid_match && reading?.profiles_match;
  const locked = busy || disabled || active;
  const preview = job?.state === 'preview' ? job.preview : null;

  if (!status?.installed) {
    return (
      <Card>
        <CardHeader
          title={t('esim.lpacTitle')}
          action={
            status?.supported && (
              <Button size="small" variant="contained" onClick={install} disabled={busy}>
                {busy ? t('esim.lpacInstalling') : t('esim.lpacInstall', { version: status.version })}
              </Button>
            )
          }
        />
        <CardContent>
          <Typography variant="body2" color="text.secondary">
            {status && !status.supported ? t('esim.lpacUnsupported') : t('esim.lpacHint')}
          </Typography>
        </CardContent>
      </Card>
    );
  }

  return (
    <>
      <Card>
        <CardHeader title={t('esim.downloadTitle')} />
        <CardContent>
          <Stack spacing={1.5}>
            <TextField
              size="small"
              fullWidth
              autoComplete="off"
              label={t('esim.activationCode')}
              placeholder="LPA:1$…$…"
              value={code}
              disabled={locked}
              onChange={(e) => setCode(e.target.value)}
            />
            <Stack direction="row" spacing={1.5} sx={{ alignItems: 'center', flexWrap: 'wrap' }} useFlexGap>
              <TextField
                size="small"
                autoComplete="off"
                label={t('esim.confirmationCode')}
                value={confirmCode}
                disabled={locked}
                onChange={(e) => setConfirmCode(e.target.value)}
              />
              <FormControlLabel
                control={
                  <Checkbox
                    size="small"
                    checked={sendImei}
                    disabled={locked}
                    onChange={(e) => setSendImei(e.target.checked)}
                  />
                }
                label={<Typography variant="body2">{t('esim.sendImei')}</Typography>}
              />
              <Box sx={{ flexGrow: 1 }} />
              <Button size="small" component="label" disabled={locked}>
                {t('esim.readQr')}
                <input
                  type="file"
                  accept="image/*"
                  hidden
                  onChange={(e) => {
                    pickQr(e.target.files?.[0]);
                    e.target.value = '';
                  }}
                />
              </Button>
              <Button size="small" variant="contained" onClick={download} disabled={locked || !code.trim()}>
                {t('esim.download')}
              </Button>
            </Stack>
            <Typography variant="body2" color="text.secondary">
              {t('esim.downloadHint')}
            </Typography>
            {job && (
              <>
                {active && (
                  <Box>
                    <Typography variant="body2" sx={{ mb: 0.5 }}>
                      {t(`esim.phase_${job.phase}`)}
                    </Typography>
                    <LinearProgress variant="determinate" value={job.pct} />
                  </Box>
                )}
                {active && job.kind === 'download' && (
                  <Alert severity="warning" variant="outlined" sx={{ py: 0 }}>
                    {t('esim.doNotClose')}
                  </Alert>
                )}
                {job.state === 'error' && <Alert severity="error">{job.error}</Alert>}
                {job.state === 'done' && job.kind === 'download' && (
                  <Alert severity={job.result?.unconfirmed ? 'warning' : 'success'}>
                    {t(job.result?.unconfirmed ? 'esim.installedUnconfirmed' : 'esim.installedHint')}
                  </Alert>
                )}
                {job.log.length > 0 && <ConsoleBox maxHeight={180}>{job.log.join('\n')}</ConsoleBox>}
              </>
            )}
          </Stack>
        </CardContent>
      </Card>

      <Card>
        <CardHeader
          title={t('esim.lpacTitle')}
          action={
            <Stack direction="row" spacing={1}>
              {!!reading?.notifications.length && (
                <Button size="small" onClick={() => send(reading.notifications)} disabled={locked || !matches}>
                  {t('esim.sendAll')}
                </Button>
              )}
              <Button size="small" variant="contained" onClick={read} disabled={locked}>
                {t('esim.lpacRead')}
              </Button>
            </Stack>
          }
        />
        <CardContent>
          <Stack spacing={1.5}>
            <Typography variant="body2" color="text.secondary">
              {busy ? t('esim.lpacReading') : t('esim.notificationsHint')}
            </Typography>
            {reading && (
              <Alert severity={matches ? 'success' : 'error'} variant="outlined" sx={{ py: 0 }}>
                {matches ? t('esim.lpacMatch') : t('esim.lpacMismatch')}
              </Alert>
            )}
            {reading &&
              (reading.notifications.length === 0 ? (
                <Typography variant="body2">{t('esim.noNotifications')}</Typography>
              ) : (
                <TableContainer>
                <Table size="small">
                  <TableHead>
                    <TableRow>
                      <TableCell>{t('esim.colOperation')}</TableCell>
                      <TableCell>{t('esim.colProvider')}</TableCell>
                      <TableCell>{t('esim.colIccid')}</TableCell>
                      <TableCell>{t('esim.colServer')}</TableCell>
                      <TableCell />
                    </TableRow>
                  </TableHead>
                  <TableBody>
                    {reading.notifications.map((n) => (
                      <TableRow key={n.seq}>
                        <TableCell>{t(`esim.op_${n.operation}`, { defaultValue: n.operation })}</TableCell>
                        <TableCell>{n.provider || '—'}</TableCell>
                        <TableCell sx={{ fontFamily: 'monospace', fontSize: '0.8rem' }}>{n.iccid || '—'}</TableCell>
                        <TableCell>{n.address}</TableCell>
                        <TableCell align="right">
                          <Button size="small" onClick={() => send([n])} disabled={locked || !matches}>
                            {t('esim.send')}
                          </Button>
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
                </TableContainer>
              ))}
          </Stack>
        </CardContent>
      </Card>

      <Dialog open={!!preview} maxWidth="xs" fullWidth>
        <DialogTitle>{t('esim.previewTitle')}</DialogTitle>
        <DialogContent>
          <Stack spacing={1.5}>
            <Typography variant="subtitle1">{[preview?.provider, preview?.name].filter(Boolean).join(' · ') || '—'}</Typography>
            <Typography variant="body2" sx={{ fontFamily: 'monospace' }}>
              {preview?.iccid}
            </Typography>
            <Typography variant="body2" color="text.secondary">
              {t('esim.colServer')}: {preview?.server}
              {preview?.free_nvm != null &&
                ` · ${t('esim.freeMemory')}: ${formatKb(preview.free_nvm, i18n.language)}`}
            </Typography>
            <Alert severity="warning">{t('esim.previewWarning')}</Alert>
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button disabled={busy} onClick={() => start('/api/esim/download/decision', { accept: false })}>
            {t('esim.cancel')}
          </Button>
          <Button
            variant="contained"
            disabled={busy}
            onClick={() => start('/api/esim/download/decision', { accept: true })}
          >
            {t('esim.installProfile')}
          </Button>
        </DialogActions>
      </Dialog>
    </>
  );
};
