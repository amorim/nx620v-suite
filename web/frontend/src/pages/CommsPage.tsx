import React, { useState } from 'react';
import { Button, Card, CardContent, CardHeader, Grid2 as Grid, Stack, TextField } from '@mui/material';
import { useTranslation } from 'react-i18next';
import { apiFetch, isModemError } from '../api/client';
import { CatalogAutocomplete } from '../components/CatalogAutocomplete';
import { ConsoleBox } from '../components/ConsoleBox';
import { useApp } from '../context/AppContext';
import { AC_SIM_EF, AC_USSD } from '../data/catalogs';

export const CommsPage: React.FC = () => {
  const { t } = useTranslation();
  const { notify } = useApp();

  const [ussdCode, setUssdCode] = useState('');
  const [smsNum, setSmsNum] = useState('');
  const [smsText, setSmsText] = useState('');
  const [smsOut, setSmsOut] = useState('--');

  const [simEfId, setSimEfId] = useState('6F7B');
  const [voiceNum, setVoiceNum] = useState('');
  const [simVoiceOut, setSimVoiceOut] = useState('--');

  const readSms = async (box: number) => {
    try {
      const r = await apiFetch(`/api/sms/list?box=${box}`);
      setSmsOut(r.raw || '--');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const sendSms = async () => {
    if (!smsNum.trim() || !smsText.trim()) {
      notify('Informe o número e a mensagem do SMS.', 'warning');
      return;
    }
    try {
      const r = await apiFetch('/api/sms/send', {
        method: 'POST',
        body: JSON.stringify({ number: smsNum.trim(), text: smsText.trim() }),
      });
      setSmsOut(r.raw || 'OK');
      notify(isModemError(r.raw) ? 'Erro ao enviar SMS' : 'SMS enviado', isModemError(r.raw) ? 'error' : 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const sendUssd = async () => {
    if (!ussdCode.trim()) {
      notify('Informe um código USSD (ex.: *8000#).', 'warning');
      return;
    }
    try {
      const r = await apiFetch(`/api/ussd/send?code=${encodeURIComponent(ussdCode.trim())}`, { method: 'POST' });
      setSmsOut(r.raw || '--');
      if (isModemError(r.raw)) notify('Erro USSD', 'error');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const loadSimInfo = async () => {
    try {
      const r = await apiFetch('/api/sim/info');
      setSimVoiceOut(JSON.stringify(r, null, 2));
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const readSimEf = async () => {
    if (!/^[0-9A-Fa-f]{4}$/.test(simEfId.trim().replace(/^0x/i, ''))) {
      notify('EF ID inválido (use 4 dígitos hex, ex.: 6F7B).', 'warning');
      return;
    }
    try {
      const r = await apiFetch(`/api/sim/ef?file_id=${encodeURIComponent(simEfId.trim())}`);
      setSimVoiceOut(r.raw || '--');
      if (isModemError(r.raw)) notify('Erro ao ler EF do SIM', 'error');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const testGnss = async () => {
    try {
      const r = await apiFetch('/api/gnss/test');
      setSimVoiceOut(r.raw || '--');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const voiceAct = async (action: string) => {
    if ((action === 'dial' || action === 'dtmf') && !voiceNum.trim()) {
      notify(action === 'dtmf' ? 'Informe um dígito DTMF (0-9, *, #, A-D).' : 'Informe o número para discar.', 'warning');
      return;
    }
    try {
      const r = await apiFetch('/api/voice', {
        method: 'POST',
        body: JSON.stringify({ action, param: voiceNum.trim() }),
      });
      setSimVoiceOut(r.raw || 'OK');
      if (isModemError(r.raw)) notify(`Voz (${action}): erro`, 'error');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  return (
    <Grid container spacing={2}>
      <Grid size={{ xs: 12, lg: 6 }}>
        <Card sx={{ height: '100%' }}>
          <CardHeader title={t('comms.smsUssd')} />
          <CardContent>
            <Stack spacing={1.5}>
              <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                <Button size="small" variant="outlined" onClick={() => readSms(0)}>
                  {t('comms.inbox')}
                </Button>
                <Button size="small" variant="outlined" onClick={() => readSms(1)}>
                  {t('comms.outbox')}
                </Button>
                <CatalogAutocomplete
                  label={t('comms.ussdCode')}
                  value={ussdCode}
                  onChange={(v) => setUssdCode(v)}
                  options={AC_USSD}
                  onEnter={sendUssd}
                  fullWidth={false}
                  sx={{ width: 150 }}
                />
                <Button size="small" variant="contained" onClick={sendUssd}>
                  USSD
                </Button>
              </Stack>

              <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                <TextField
                  size="small"
                  label={t('comms.number')}
                  value={smsNum}
                  onChange={(e) => setSmsNum(e.target.value)}
                  sx={{ width: 145 }}
                />
                <TextField
                  size="small"
                  label={t('comms.message')}
                  value={smsText}
                  onChange={(e) => setSmsText(e.target.value)}
                  sx={{ flex: 1, minWidth: 160 }}
                />
                <Button size="small" variant="contained" onClick={sendSms}>
                  {t('common.send')}
                </Button>
              </Stack>

              <ConsoleBox maxHeight={260}>{smsOut}</ConsoleBox>
            </Stack>
          </CardContent>
        </Card>
      </Grid>

      <Grid size={{ xs: 12, lg: 6 }}>
        <Card sx={{ height: '100%' }}>
          <CardHeader title={t('comms.simVoice')} />
          <CardContent>
            <Stack spacing={1.5}>
              <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                <Button size="small" variant="contained" onClick={loadSimInfo}>
                  {t('comms.readSim')}
                </Button>
                <CatalogAutocomplete
                  label={t('comms.efFile')}
                  value={simEfId}
                  onChange={(v) => setSimEfId(v)}
                  options={AC_SIM_EF}
                  onEnter={readSimEf}
                  fullWidth={false}
                  sx={{ width: 130 }}
                />
                <Button size="small" variant="outlined" onClick={readSimEf}>
                  {t('comms.readEf')}
                </Button>
                <Button size="small" variant="outlined" onClick={testGnss}>
                  {t('comms.gnss')}
                </Button>
              </Stack>

              <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                <Button size="small" variant="outlined" onClick={() => voiceAct('status')}>
                  {t('comms.imsVoice')}
                </Button>
                <Button size="small" variant="outlined" onClick={() => voiceAct('ims_on')}>
                  {t('comms.imsOn')}
                </Button>
                <Button size="small" variant="outlined" onClick={() => voiceAct('ims_off')}>
                  {t('comms.imsOff')}
                </Button>
                <TextField
                  size="small"
                  label={t('comms.dialNumber')}
                  value={voiceNum}
                  onChange={(e) => setVoiceNum(e.target.value)}
                  sx={{ width: 120 }}
                />
                <Button size="small" variant="contained" onClick={() => voiceAct('dial')}>
                  {t('comms.dial')}
                </Button>
                <Button size="small" variant="outlined" onClick={() => voiceAct('dtmf')}>
                  {t('comms.dtmf')}
                </Button>
                <Button size="small" variant="outlined" color="error" onClick={() => voiceAct('hangup')}>
                  {t('comms.hangup')}
                </Button>
              </Stack>

              <ConsoleBox maxHeight={260}>{simVoiceOut}</ConsoleBox>
            </Stack>
          </CardContent>
        </Card>
      </Grid>
    </Grid>
  );
};
