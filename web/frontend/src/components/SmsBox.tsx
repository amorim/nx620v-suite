import React, { useCallback, useEffect, useState } from 'react';
import {
  Alert,
  Box,
  Button,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  MenuItem,
  Stack,
  TextField,
  Typography,
} from '@mui/material';
import { useTranslation } from 'react-i18next';
import { apiFetch } from '../api/client';
import { useApp } from '../context/AppContext';

type Via = 'modem' | 'vowifi';

interface Message {
  ids: string[];
  via: Via[];
  peer: string;
  text: string;
  time: string;
  unconfirmed?: boolean;
  delivery?: 'delivered' | 'failed';
}

interface Inbox {
  box: number;
  messages: Message[];
  sources: Record<Via, 'ok' | 'off' | 'error'>;
}

interface Sent {
  via: Via;
  state: 'sent' | 'delivered' | 'failed' | 'unknown';
  note?: 'unavailable' | 'doubt' | 'fallback_4g' | '';
}

// Over VoWiFi, "sent" only means that the carrier took the message.
const severity = (r: Sent) =>
  r.state === 'failed' ? 'error' : r.state === 'unknown' ? 'warning' : r.via === 'vowifi' && r.state === 'sent' ? 'info' : 'success';

// SmsBox joins the modem and VoWiFi messages. Without VoWiFi it is the plain modem box.
export const SmsBox: React.FC = () => {
  const { t, i18n } = useTranslation();
  const { notify } = useApp();
  const lang = i18n.language.startsWith('pt') ? 'pt' : 'en';
  const [inbox, setInbox] = useState<Inbox | null>(null);
  const [wifi, setWifi] = useState(false);
  const [via, setVia] = useState<'auto' | Via>('auto');
  const [number, setNumber] = useState('');
  const [text, setText] = useState('');
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<Sent | null>(null);
  const [resend, setResend] = useState(false);

  useEffect(() => {
    let alive = true;
    apiFetch<{ installed: string }>(`/api/vowifi/status?lang=${lang}`)
      .then((s) => alive && setWifi(!!s.installed))
      .catch(() => undefined); // the modem box works without VoWiFi
    return () => {
      alive = false;
    };
  }, [lang]);

  const read = useCallback(
    async (box: number) => {
      setBusy(true);
      try {
        setInbox(await apiFetch<Inbox>(`/api/sms/inbox?box=${box}`));
      } catch (e) {
        notify((e as Error).message, 'error');
      } finally {
        setBusy(false);
      }
    },
    [notify],
  );

  const send = async (by: 'auto' | Via) => {
    if (!number.trim() || !text.trim()) {
      notify(t('sms.fill'), 'warning');
      return;
    }
    setBusy(true);
    setResult(null);
    try {
      const r = await apiFetch<Sent>(`/api/sms/send?lang=${lang}`, {
        method: 'POST',
        body: JSON.stringify({ number: number.trim(), text: text.trim(), via: by }),
      });
      setResult(r);
      if (r.state === 'sent' || r.state === 'delivered') setText('');
      if (inbox?.box === 1) void read(1);
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const name = (v: Via) => (v === 'modem' ? 'Modem' : 'VoWiFi');

  return (
    <Stack spacing={1.5}>
      <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
        <TextField size="small" label={t('comms.number')} value={number} onChange={(e) => setNumber(e.target.value)} sx={{ width: 160 }} />
        <TextField
          size="small"
          multiline
          maxRows={4}
          label={t('comms.message')}
          value={text}
          onChange={(e) => setText(e.target.value)}
          sx={{ flex: 1, minWidth: 180 }}
        />
        {wifi && (
          <TextField select size="small" label={t('sms.sendBy')} value={via} onChange={(e) => setVia(e.target.value as typeof via)} sx={{ width: 130 }}>
            <MenuItem value="auto">{t('sms.auto')}</MenuItem>
            <MenuItem value="modem">Modem</MenuItem>
            <MenuItem value="vowifi">VoWiFi</MenuItem>
          </TextField>
        )}
        <Button size="small" variant="contained" disabled={busy} onClick={() => void send(wifi ? via : 'modem')}>
          {t('common.send')}
        </Button>
      </Stack>
      {wifi && (
        <Typography variant="caption" color="text.secondary">
          {t(`sms.hint_${via}`)}
        </Typography>
      )}

      {result && (
        <Alert severity={severity(result)} onClose={() => setResult(null)}>
          {t(`sms.${result.via}_${result.state}`)} {result.note && t(`sms.note_${result.note}`)}
          {result.via === 'vowifi' && (result.state === 'unknown' || result.state === 'failed') && (
            <Box sx={{ mt: 1 }}>
              <Button size="small" color="inherit" variant="outlined" disabled={busy} onClick={() => (result.state === 'failed' ? void send('modem') : setResend(true))}>
                {t('sms.resend')}
              </Button>
            </Box>
          )}
        </Alert>
      )}

      <Stack direction="row" spacing={1}>
        <Button size="small" variant={inbox?.box === 0 ? 'contained' : 'outlined'} disabled={busy} onClick={() => void read(0)}>
          {t('comms.inbox')}
        </Button>
        <Button size="small" variant={inbox?.box === 1 ? 'contained' : 'outlined'} disabled={busy} onClick={() => void read(1)}>
          {t('comms.outbox')}
        </Button>
      </Stack>

      {inbox && (
        <>
          {(['modem', 'vowifi'] as const)
            .filter((v) => inbox.sources[v] === 'error')
            .map((v) => (
              <Alert key={v} severity="warning">
                {t('sms.partial', { via: name(v) })}
              </Alert>
            ))}
          {inbox.messages.length === 0 && <Typography variant="body2">{t('sms.empty')}</Typography>}
          <Stack spacing={1.5} sx={{ maxHeight: 420, overflowY: 'auto' }}>
            {inbox.messages.map((m, i) => (
              <Box key={`${m.ids[0]}-${i}`}>
                <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                  <Typography variant="caption" color="text.secondary">
                    <strong>{m.peer || '—'}</strong> · {m.time}
                  </Typography>
                  {m.via.map((v) => (
                    <Chip key={v} size="small" variant="outlined" color={v === 'vowifi' ? 'info' : 'default'} label={name(v)} />
                  ))}
                  {m.unconfirmed && <Chip size="small" color="warning" variant="outlined" label={t('sms.unconfirmed')} />}
                  {m.delivery && (
                    <Chip size="small" color={m.delivery === 'failed' ? 'error' : 'success'} variant="outlined" label={t(`sms.${m.delivery}`)} />
                  )}
                </Stack>
                <Typography variant="body2" sx={{ whiteSpace: 'pre-wrap', overflowWrap: 'anywhere' }}>
                  {m.text}
                </Typography>
              </Box>
            ))}
          </Stack>
        </>
      )}

      <Dialog open={resend} onClose={() => setResend(false)}>
        <DialogTitle>{t('sms.resend')}</DialogTitle>
        <DialogContent>{t('sms.resendConfirm')}</DialogContent>
        <DialogActions>
          <Button onClick={() => setResend(false)}>{t('sms.cancel')}</Button>
          <Button
            color="warning"
            onClick={() => {
              setResend(false);
              void send('modem');
            }}
          >
            {t('sms.resendYes')}
          </Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
};
