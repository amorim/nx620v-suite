import React, { useEffect, useState } from 'react';
import {
  Alert,
  Button,
  Checkbox,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  FormControlLabel,
  Snackbar,
  Stack,
  TextField,
  Typography,
} from '@mui/material';
import { useTranslation } from 'react-i18next';
import { apiFetch, setUiPin } from '../api/client';
import { useApp } from '../context/AppContext';

export const GlobalModals: React.FC = () => {
  const { t } = useTranslation();
  const {
    bootstrap,
    settingsOpen,
    setSettingsOpen,
    setAntennaCoords,
    pinOpen,
    submitPin,
    confirmReq,
    closeConfirm,
    rebootPrompt,
    applyBootProfile,
    dismissBootProfile,
    snackbar,
    closeSnackbar,
    notify,
    reloadBootstrap,
  } = useApp();

  // Settings form state
  const [host, setHost] = useState('192.168.1.1');
  const [adminPass, setAdminPass] = useState('');
  const [lat, setLat] = useState('');
  const [lon, setLon] = useState('');
  const [poll, setPoll] = useState('2.0');
  const [pinField, setPinField] = useState('');
  const [hasExistingPin, setHasExistingPin] = useState(false);
  const [removePin, setRemovePin] = useState(false);
  const [savingSettings, setSavingSettings] = useState(false);

  // PIN unlock state
  const [pinInput, setPinInput] = useState('');
  const [confirmBusy, setConfirmBusy] = useState(false);

  // Post-reboot confirmation state
  const [rebootSelected, setRebootSelected] = useState<string[]>([]);
  const [rebootBusy, setRebootBusy] = useState(false);

  const rebootItemKeysSig = (rebootPrompt?.items || []).map((it) => it.key).join('|');
  useEffect(() => {
    if (rebootPrompt?.pending && rebootPrompt.items?.length) {
      const validKeys = rebootPrompt.items.map((it) => it.key);
      setRebootSelected((prev) => {
        if (prev.length === 0) return validKeys;
        const kept = prev.filter((k) => validKeys.includes(k));
        return kept.length > 0 ? kept : validKeys;
      });
    } else {
      setRebootSelected([]);
    }
  }, [rebootPrompt?.pending, rebootPrompt?.boot_epoch, rebootItemKeysSig]);

  const toggleRebootKey = (key: string) => {
    setRebootSelected((prev) => (prev.includes(key) ? prev.filter((k) => k !== key) : [...prev, key]));
  };

  const handleApplyReboot = async () => {
    setRebootBusy(true);
    try {
      await applyBootProfile(rebootSelected);
    } finally {
      setRebootBusy(false);
    }
  };

  const handleDismissReboot = async () => {
    setRebootBusy(true);
    try {
      await dismissBootProfile();
    } finally {
      setRebootBusy(false);
    }
  };

  useEffect(() => {
    if (settingsOpen && bootstrap?.settings) {
      const s = bootstrap.settings;
      setHost(s.router_host || '192.168.1.1');
      setAdminPass('');
      setLat(s.antenna_lat || '');
      setLon(s.antenna_lon || '');
      setPoll(s.poll_interval_sec || '2.0');
      const existing = s.ui_pin === '••••' || Boolean(s.ui_pin);
      setHasExistingPin(existing);
      setPinField('');
      setRemovePin(false);
    }
  }, [settingsOpen, bootstrap]);

  const handleSaveSettings = async () => {
    const cleanHost = host.trim();
    if (!cleanHost) {
      notify('Router IP inválido.', 'warning');
      return;
    }
    const pollNum = parseFloat(poll);
    if (!Number.isFinite(pollNum) || pollNum < 2 || pollNum > 15) {
      notify('Intervalo de polling deve estar entre 2 e 15 segundos.', 'warning');
      return;
    }
    setSavingSettings(true);
    try {
      const body: Record<string, unknown> = {
        router_host: cleanHost,
        antenna_lat: lat.trim(),
        antenna_lon: lon.trim(),
        poll_interval_sec: pollNum,
      };
      if (adminPass) body.admin_pass = adminPass;
      if (removePin) {
        body.ui_pin = '';
      } else if (pinField.trim()) {
        body.ui_pin = pinField.trim();
      }
      await apiFetch('/api/settings', { method: 'POST', body: JSON.stringify(body) });
      if (removePin) {
        setUiPin('');
      } else if (pinField.trim()) {
        setUiPin(pinField.trim());
      }
      if (lat.trim() && lon.trim() && !Number.isNaN(Number(lat)) && !Number.isNaN(Number(lon))) {
        setAntennaCoords([parseFloat(lat), parseFloat(lon)]);
      } else if (!lat.trim() && !lon.trim()) {
        setAntennaCoords(null);
      }
      setSettingsOpen(false);
      notify(t('toast.settingsSaved'), 'success');
      reloadBootstrap();
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setSavingSettings(false);
    }
  };

  const handleConfirm = async () => {
    if (!confirmReq) return;
    setConfirmBusy(true);
    try {
      await confirmReq.onConfirm();
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setConfirmBusy(false);
      closeConfirm();
    }
  };

  return (
    <>
      {/* Settings Dialog */}
      <Dialog open={settingsOpen} onClose={() => setSettingsOpen(false)} maxWidth="xs" fullWidth>
        <DialogTitle>{t('dialogs.settingsTitle')}</DialogTitle>
        <DialogContent>
          <Stack spacing={2} sx={{ pt: 1 }}>
            <TextField
              label={t('dialogs.routerIp')}
              size="small"
              value={host}
              onChange={(e) => setHost(e.target.value)}
              fullWidth
            />
            <TextField
              label={t('dialogs.adminPass')}
              type="password"
              size="small"
              placeholder={t('dialogs.keepCurrent')}
              value={adminPass}
              onChange={(e) => setAdminPass(e.target.value)}
              fullWidth
            />
            <Stack direction="row" spacing={1.5}>
              <TextField
                label={t('dialogs.antennaLat')}
                size="small"
                value={lat}
                onChange={(e) => setLat(e.target.value)}
                fullWidth
              />
              <TextField
                label={t('dialogs.antennaLon')}
                size="small"
                value={lon}
                onChange={(e) => setLon(e.target.value)}
                fullWidth
              />
            </Stack>
            <Stack direction="row" spacing={1.5}>
              <TextField
                label={t('dialogs.pollSec')}
                type="number"
                size="small"
                value={poll}
                onChange={(e) => setPoll(e.target.value)}
                slotProps={{ htmlInput: { min: 2, max: 15, step: 0.5 } }}
                fullWidth
              />
              <TextField
                label={t('dialogs.uiPin')}
                type="password"
                size="small"
                placeholder={hasExistingPin ? t('dialogs.keepCurrent') : ''}
                disabled={removePin}
                value={pinField}
                onChange={(e) => setPinField(e.target.value)}
                fullWidth
              />
            </Stack>
            {hasExistingPin && (
              <FormControlLabel
                control={<Checkbox size="small" checked={removePin} onChange={(e) => setRemovePin(e.target.checked)} />}
                label={<Typography variant="caption">{t('dialogs.removePin')}</Typography>}
              />
            )}
          </Stack>
        </DialogContent>
        <DialogActions sx={{ px: 3, pb: 2 }}>
          <Button onClick={() => setSettingsOpen(false)}>{t('common.cancel')}</Button>
          <Button variant="contained" onClick={handleSaveSettings} disabled={savingSettings}>
            {t('common.save')}
          </Button>
        </DialogActions>
      </Dialog>

      {/* Confirm Critical Action Dialog */}
      <Dialog open={Boolean(confirmReq)} onClose={closeConfirm} maxWidth="xs" fullWidth>
        <DialogTitle>{t('dialogs.confirmTitle')}</DialogTitle>
        <DialogContent>
          <Typography variant="body2" color="text.secondary" sx={{ whiteSpace: 'pre-line' }}>
            {confirmReq?.message}
          </Typography>
        </DialogContent>
        <DialogActions sx={{ px: 3, pb: 2 }}>
          <Button onClick={closeConfirm} disabled={confirmBusy}>
            {t('common.cancel')}
          </Button>
          <Button variant="contained" color="error" onClick={handleConfirm} disabled={confirmBusy}>
            {t('common.confirm')}
          </Button>
        </DialogActions>
      </Dialog>

      {/* PIN Auth Dialog */}
      <Dialog open={pinOpen} maxWidth="xs" fullWidth>
        <DialogTitle>{t('dialogs.pinTitle')}</DialogTitle>
        <DialogContent>
          <TextField
            autoFocus
            type="password"
            size="small"
            fullWidth
            sx={{ mt: 1 }}
            label={t('dialogs.pinLabel')}
            value={pinInput}
            onChange={(e) => setPinInput(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && pinInput.trim()) {
                submitPin(pinInput);
                setPinInput('');
              }
            }}
          />
        </DialogContent>
        <DialogActions sx={{ px: 3, pb: 2 }}>
          <Button
            variant="contained"
            onClick={() => {
              submitPin(pinInput);
              setPinInput('');
            }}
          >
            {t('common.unlock')}
          </Button>
        </DialogActions>
      </Dialog>

      {/* Post-Reboot Confirmation Dialog */}
      <Dialog
        open={Boolean(rebootPrompt?.pending && rebootPrompt.items?.length)}
        onClose={(_e, reason) => {
          if (reason === 'backdropClick' || reason === 'escapeKeyDown') return;
          if (!rebootBusy) void handleDismissReboot();
        }}
        maxWidth="xs"
        fullWidth
      >
        <DialogTitle>{t('dialogs.rebootTitle')}</DialogTitle>
        <DialogContent>
          <Typography variant="body2" color="text.secondary" mb={1.5}>
            {t('dialogs.rebootSubtitle')}
          </Typography>
          <Stack spacing={0.5}>
            {(rebootPrompt?.items || []).map((item) => (
              <FormControlLabel
                key={item.key}
                sx={{ m: 0 }}
                control={
                  <Checkbox
                    size="small"
                    disabled={rebootBusy}
                    checked={rebootSelected.includes(item.key)}
                    onChange={() => toggleRebootKey(item.key)}
                  />
                }
                label={
                  <Typography variant="body2">
                    <strong>{item.label}</strong> — {item.detail}
                  </Typography>
                }
              />
            ))}
          </Stack>
        </DialogContent>
        <DialogActions sx={{ px: 3, pb: 2 }}>
          <Button onClick={() => void handleDismissReboot()} disabled={rebootBusy}>
            {t('dialogs.rebootIgnore')}
          </Button>
          <Button
            variant="contained"
            disabled={rebootBusy || rebootSelected.length === 0}
            onClick={() => void handleApplyReboot()}
          >
            {t('dialogs.rebootApplySelected')}
          </Button>
        </DialogActions>
      </Dialog>

      {/* Snackbar feedback */}
      <Snackbar
        open={snackbar.open}
        autoHideDuration={4200}
        onClose={closeSnackbar}
        anchorOrigin={{ vertical: 'bottom', horizontal: 'right' }}
      >
        <Alert onClose={closeSnackbar} severity={snackbar.severity} variant="filled" sx={{ width: '100%' }}>
          {snackbar.message}
        </Alert>
      </Snackbar>
    </>
  );
};
