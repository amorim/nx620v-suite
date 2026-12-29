import React, { useEffect, useState } from 'react';
import {
  Alert,
  Button,
  Checkbox,
  Chip,
  Dialog,
  DialogActions,
  DialogContent,
  DialogTitle,
  Divider,
  FormControlLabel,
  Snackbar,
  Stack,
  Switch,
  TextField,
  Typography,
} from '@mui/material';
import { useTranslation } from 'react-i18next';
import { apiFetch, setUiPin } from '../api/client';
import { useApp } from '../context/AppContext';

const SELF_HOSTED_GUIDE_URL =
  'https://github.com/londresarthur/nx620v-suite/blob/main/docs/how-to/servidor-nx-acs-self-hosted.md';
const ACS_PROMPT_DISMISSED_KEY = 'nx_acs_prompt_dismissed';

const TelegramIcon: React.FC = () => (
  <svg width="16" height="16" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
    <path d="M9.78 18.65l.28-4.23 7.68-6.92c.34-.31-.07-.46-.52-.19L7.74 13.3 3.64 12c-.88-.25-.89-.86.2-1.3l15.97-6.16c.73-.33 1.43.18 1.15 1.3l-2.72 12.81c-.19.91-.74 1.13-1.5.71L12.6 16.3l-1.99 1.93c-.23.23-.42.42-.83.42z" />
  </svg>
);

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
    confirmDanger,
    closeConfirm,
    rebootPrompt,
    applyBootProfile,
    dismissBootProfile,
    updaterStatus,
    checkRouterUpdate,
    setRouterAutoUpdate,
    applyRouterUpdate,
    rollbackRouterUpdate,
    acsStatus,
    setAcsStatus,
    enrollTicketInitial,
    enrollOpen,
    openEnrollDialog,
    closeEnrollDialog,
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
  const [statusLedPhone, setStatusLedPhone] = useState(true);
  const [tlsForceHttps, setTlsForceHttps] = useState(false);
  const [savingSettings, setSavingSettings] = useState(false);
  const [updaterBusy, setUpdaterBusy] = useState(false);

  // ACS Invite Enroll dialog state
  const [enrollTicket, setEnrollTicket] = useState('');
  const [enrollName, setEnrollName] = useState('');
  const [enrollPass, setEnrollPass] = useState('');
  const [enrollPreview, setEnrollPreview] = useState<{
    enroll_url: string;
    label: string;
    expires_at: string;
    expired: boolean;
    has_saved_pass: boolean;
  } | null>(null);
  const [enrollBusy, setEnrollBusy] = useState(false);
  const [enrollErr, setEnrollErr] = useState('');
  const [enrollDone, setEnrollDone] = useState(false);
  const [acsSettingsBusy, setAcsSettingsBusy] = useState(false);
  const [acsPromptDismissedSession, setAcsPromptDismissedSession] = useState(false);
  const [acsPromptDismissedForever, setAcsPromptDismissedForever] = useState<boolean>(() => {
    try {
      return localStorage.getItem(ACS_PROMPT_DISMISSED_KEY) === '1';
    } catch {
      return false;
    }
  });
  const telegramInviteHref = `https://t.me/rfsystems?text=${encodeURIComponent(t('dialogs.acsTelegramPrefill'))}`;
  const showAcsWelcomePrompt =
    acsStatus !== null &&
    !acsStatus.enrolled &&
    !acsPromptDismissedSession &&
    !acsPromptDismissedForever &&
    !pinOpen &&
    !bootstrap?.pin_setup_pending &&
    !enrollOpen &&
    !settingsOpen &&
    !(rebootPrompt?.pending && rebootPrompt.items?.length);

  const dismissAcsPrompt = (forever: boolean) => {
    setAcsPromptDismissedSession(true);
    if (forever) {
      setAcsPromptDismissedForever(true);
      try {
        localStorage.setItem(ACS_PROMPT_DISMISSED_KEY, '1');
      } catch {
        // ignore storage errors
      }
    }
  };
  const isAndroidBrowser = typeof navigator !== 'undefined' && /Android/i.test(navigator.userAgent);
  const trimmedEnrollTicket = enrollTicket.trim();
  const androidAppEnrollHref =
    isAndroidBrowser && trimmedEnrollTicket.startsWith('nxinv1.')
      ? `nx620v://enroll?t=${encodeURIComponent(trimmedEnrollTicket)}&host=${encodeURIComponent(
          window.location.hostname || '192.168.1.1'
        )}`
      : '';

  useEffect(() => {
    if (!enrollOpen) return;
    setEnrollErr('');
    setEnrollPass('');
    setEnrollDone(false);
    const init = enrollTicketInitial.trim();
    setEnrollTicket(init);
    if (!init) {
      setEnrollPreview(null);
      setEnrollName('');
      return;
    }
    void (async () => {
      try {
        const res = await apiFetch<{
          enroll_url: string;
          label: string;
          expires_at: string;
          expired: boolean;
          has_saved_pass: boolean;
        }>('/api/acs/parse-ticket', { method: 'POST', body: JSON.stringify({ ticket: init }) });
        setEnrollPreview(res);
        setEnrollName(res.label || 'NX620v');
      } catch (e) {
        setEnrollPreview(null);
        setEnrollErr((e as Error).message);
      }
    })();
  }, [enrollOpen, enrollTicketInitial]);

  const handleParseEnrollTicket = async () => {
    setEnrollErr('');
    try {
      const res = await apiFetch<{
        enroll_url: string;
        label: string;
        expires_at: string;
        expired: boolean;
        has_saved_pass: boolean;
      }>('/api/acs/parse-ticket', { method: 'POST', body: JSON.stringify({ ticket: enrollTicket.trim() }) });
      setEnrollPreview(res);
      if (!enrollName) setEnrollName(res.label || 'NX620v');
    } catch (e) {
      setEnrollPreview(null);
      setEnrollErr((e as Error).message);
    }
  };

  const handleSubmitEnroll = async () => {
    setEnrollBusy(true);
    setEnrollErr('');
    try {
      const res = await apiFetch<{ ok: boolean; acs?: any }>('/api/acs/enroll', {
        method: 'POST',
        body: JSON.stringify({
          ticket: enrollTicket.trim(),
          name: enrollName.trim() || 'NX620v',
          admin_pass: enrollPass,
        }),
      });
      if (res.acs) setAcsStatus(res.acs);
      setEnrollDone(true);
      notify(t('dialogs.acsEnrollSuccess'), 'success');
    } catch (e) {
      setEnrollErr((e as Error).message);
    } finally {
      setEnrollBusy(false);
    }
  };

  const handleToggleAcsAutoReapply = async (enabled: boolean) => {
    setAcsSettingsBusy(true);
    try {
      const res = await apiFetch<{ ok: boolean; acs?: any }>('/api/acs/settings', {
        method: 'POST',
        body: JSON.stringify({ auto_reapply_on_boot: enabled }),
      });
      if (res.acs) setAcsStatus(res.acs);
      notify(enabled ? t('dialogs.acsAutoReapplyOn') : t('dialogs.acsAutoReapplyOff'), 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setAcsSettingsBusy(false);
    }
  };

  const handleRevokeAcs = async () => {
    try {
      const res = await apiFetch<{ ok: boolean; remote_revoked?: boolean; acs?: any }>('/api/acs/revoke', {
        method: 'POST',
        body: JSON.stringify({}),
      });
      if (res.acs) setAcsStatus(res.acs);
      notify(t('dialogs.acsRevokeSuccess'), 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  // First-access optional PIN wizard state
  const [wizardPin, setWizardPin] = useState('');
  const [wizardBusy, setWizardBusy] = useState(false);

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
      setHost(String(s.router_host || '192.168.1.1'));
      setAdminPass('');
      setLat(String(s.antenna_lat || ''));
      setLon(String(s.antenna_lon || ''));
      setPoll(String(s.poll_interval_sec || '2.0'));
      const existing = s.ui_pin === '••••' || Boolean(s.ui_pin);
      setHasExistingPin(existing);
      setPinField('');
      setRemovePin(false);
      setStatusLedPhone(s.status_led_phone !== '0');
      setTlsForceHttps(s.tls_force_https === '1');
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
      if (bootstrap?.tls !== undefined) {
        body.status_led_phone = statusLedPhone;
        body.tls_force_https = tlsForceHttps;
      }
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

  const handleWizardSubmit = async (skip: boolean) => {
    setWizardBusy(true);
    try {
      if (skip) {
        await apiFetch('/api/settings', { method: 'POST', body: JSON.stringify({ pin_setup_done: true }) });
      } else {
        const cleanPin = wizardPin.trim();
        await apiFetch('/api/settings', { method: 'POST', body: JSON.stringify({ ui_pin: cleanPin }) });
        setUiPin(cleanPin);
      }
      setWizardPin('');
      notify(t('toast.settingsSaved'), 'success');
      await reloadBootstrap();
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setWizardBusy(false);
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
            {bootstrap?.tls !== undefined && (
              <Stack spacing={0.5} sx={{ pt: 0.5 }}>
                <FormControlLabel
                  control={
                    <Checkbox
                      size="small"
                      checked={statusLedPhone}
                      onChange={(e) => setStatusLedPhone(e.target.checked)}
                    />
                  }
                  label={<Typography variant="caption">{t('dialogs.statusLedPhone')}</Typography>}
                />
                {bootstrap.tls.enabled && (
                  <>
                    <FormControlLabel
                      control={
                        <Checkbox
                          size="small"
                          checked={tlsForceHttps}
                          onChange={(e) => setTlsForceHttps(e.target.checked)}
                        />
                      }
                      label={<Typography variant="caption">{t('dialogs.tlsForceHttps')}</Typography>}
                    />
                    <Typography
                      variant="caption"
                      color="text.secondary"
                      sx={{ fontFamily: 'monospace', wordBreak: 'break-all', fontSize: '0.7rem', pl: 0.5 }}
                    >
                      {t('dialogs.tlsCertFingerprint')}: {bootstrap.tls.sha256_fingerprint}
                    </Typography>
                    <Button
                      size="small"
                      variant="text"
                      href="/api/tls/cert.pem"
                      download="nx-router-cert.pem"
                      sx={{ alignSelf: 'flex-start', textTransform: 'none', px: 0.5 }}
                    >
                      {t('dialogs.downloadCert')}
                    </Button>
                  </>
                )}
              </Stack>
            )}
            {updaterStatus && (
              <>
                <Divider sx={{ my: 0.5 }} />
                <Stack spacing={1}>
                  <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                    <Typography variant="subtitle2" fontWeight={600}>
                      {t('dialogs.updaterTitle')}
                    </Typography>
                    <Chip
                      size="small"
                      label={`v${updaterStatus.current_version}`}
                      color={updaterStatus.update_available ? 'primary' : 'default'}
                      variant={updaterStatus.update_available ? 'filled' : 'outlined'}
                    />
                  </Stack>
                  <Typography variant="caption" color="text.secondary">
                    {updaterStatus.applying
                      ? t('dialogs.updaterApplying')
                      : updaterStatus.checking
                        ? t('dialogs.updaterChecking')
                        : updaterStatus.update_available
                          ? t('dialogs.updaterAvailableDesc', { ver: updaterStatus.latest_version })
                          : t('dialogs.updaterUpToDate')}
                  </Typography>
                  {updaterStatus.error && (
                    <Typography variant="caption" color="error">
                      {updaterStatus.error}
                    </Typography>
                  )}
                  <FormControlLabel
                    sx={{ m: 0 }}
                    control={
                      <Switch
                        size="small"
                        checked={Boolean(updaterStatus.auto_update)}
                        disabled={updaterBusy || updaterStatus.applying}
                        onChange={async (e) => {
                          setUpdaterBusy(true);
                          try {
                            await setRouterAutoUpdate(e.target.checked);
                          } finally {
                            setUpdaterBusy(false);
                          }
                        }}
                      />
                    }
                    label={<Typography variant="caption">{t('dialogs.updaterAutoToggle')}</Typography>}
                  />
                  <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                    <Button
                      size="small"
                      variant="outlined"
                      disabled={updaterBusy || updaterStatus.checking || updaterStatus.applying}
                      onClick={async () => {
                        setUpdaterBusy(true);
                        try {
                          await checkRouterUpdate();
                        } finally {
                          setUpdaterBusy(false);
                        }
                      }}
                    >
                      {t('dialogs.updaterCheckNow')}
                    </Button>
                    {updaterStatus.update_available && (
                      <Button
                        size="small"
                        variant="contained"
                        disabled={updaterBusy || updaterStatus.applying}
                        onClick={() =>
                          confirmDanger(
                            t('dialogs.updaterApplyConfirm', { ver: updaterStatus.latest_version }),
                            async () => {
                              await applyRouterUpdate();
                            }
                          )
                        }
                      >
                        {t('dialogs.updaterApplyNow')}
                      </Button>
                    )}
                    {updaterStatus.has_rollback && (
                      <Button
                        size="small"
                        variant="text"
                        color="warning"
                        disabled={updaterBusy || updaterStatus.applying}
                        onClick={() =>
                          confirmDanger(t('dialogs.updaterRollbackConfirm'), async () => {
                            await rollbackRouterUpdate();
                          })
                        }
                      >
                        {t('dialogs.updaterRollback')}
                      </Button>
                    )}
                  </Stack>
                </Stack>
              </>
            )}
            {acsStatus !== null && (
              <>
                <Divider sx={{ my: 0.5 }} />
                <Stack spacing={1}>
                  <Stack direction="row" alignItems="center" justifyContent="space-between" spacing={1}>
                    <Typography variant="subtitle2" fontWeight={600}>
                      {t('dialogs.acsTitle')}
                    </Typography>
                    <Chip
                      size="small"
                      label={acsStatus.enrolled ? t('common.active') : t('common.inactive')}
                      color={acsStatus.enrolled ? 'success' : 'default'}
                      variant={acsStatus.enrolled ? 'filled' : 'outlined'}
                    />
                  </Stack>
                  {acsStatus.enrolled ? (
                    <>
                      <Typography variant="caption" color="text.secondary" sx={{ fontFamily: 'monospace' }}>
                        {acsStatus.name || acsStatus.device_uid} · {acsStatus.mgmt_ip || '-'}
                      </Typography>
                      <FormControlLabel
                        sx={{ m: 0 }}
                        control={
                          <Switch
                            size="small"
                            disabled={acsSettingsBusy}
                            checked={acsStatus.auto_reapply_on_boot !== false}
                            onChange={(e) => void handleToggleAcsAutoReapply(e.target.checked)}
                          />
                        }
                        label={<Typography variant="body2">{t('dialogs.acsAutoReapplyLabel')}</Typography>}
                      />
                      <Typography variant="caption" color="text.secondary">
                        {t('dialogs.acsAutoReapplyHint')}
                      </Typography>
                      <Button
                        size="small"
                        variant="outlined"
                        color="error"
                        sx={{ alignSelf: 'flex-start' }}
                        onClick={() =>
                          confirmDanger(t('dialogs.acsRevokeConfirm'), async () => {
                            await handleRevokeAcs();
                          })
                        }
                      >
                        {t('dialogs.acsRevokeBtn')}
                      </Button>
                    </>
                  ) : (
                    <>
                      <Typography variant="caption" color="text.secondary">
                        {t('dialogs.acsInactiveHint')}
                      </Typography>
                      <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                        <Button
                          size="small"
                          variant="outlined"
                          onClick={() => {
                            setSettingsOpen(false);
                            openEnrollDialog('');
                          }}
                        >
                          {t('dialogs.acsOpenEnrollBtn')}
                        </Button>
                        <Button
                          size="small"
                          variant="contained"
                          component="a"
                          href={telegramInviteHref}
                          target="_blank"
                          rel="noopener noreferrer"
                          startIcon={<TelegramIcon />}
                        >
                          {t('dialogs.acsRequestTelegramBtn')}
                        </Button>
                      </Stack>
                    </>
                  )}
                </Stack>
              </>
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

      {/* First-Access Optional PIN Wizard */}
      <Dialog
        open={Boolean(bootstrap?.pin_setup_pending && !pinOpen && !settingsOpen)}
        maxWidth="xs"
        fullWidth
      >
        <DialogTitle>{t('dialogs.firstAccessPinTitle')}</DialogTitle>
        <DialogContent>
          <Typography variant="body2" color="text.secondary" sx={{ mb: 2 }}>
            {t('dialogs.firstAccessPinBody')}
          </Typography>
          <TextField
            type="password"
            size="small"
            fullWidth
            label={t('dialogs.uiPin')}
            value={wizardPin}
            disabled={wizardBusy}
            onChange={(e) => setWizardPin(e.target.value)}
            onKeyDown={(e) => {
              if (e.key === 'Enter' && wizardPin.trim()) {
                void handleWizardSubmit(false);
              }
            }}
          />
        </DialogContent>
        <DialogActions sx={{ px: 3, pb: 2 }}>
          <Button onClick={() => void handleWizardSubmit(true)} disabled={wizardBusy}>
            {t('dialogs.firstAccessPinSkip')}
          </Button>
          <Button
            variant="contained"
            disabled={wizardBusy || wizardPin.trim().length < 4}
            onClick={() => void handleWizardSubmit(false)}
          >
            {t('dialogs.firstAccessPinSet')}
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

      {/* ACS Invite Enrollment Dialog */}
      <Dialog open={enrollOpen} onClose={() => !enrollBusy && closeEnrollDialog()} maxWidth="xs" fullWidth>
        <DialogTitle>{t('dialogs.acsEnrollTitle')}</DialogTitle>
        <DialogContent>
          {enrollDone ? (
            <Stack spacing={1.5} sx={{ pt: 1 }}>
              <Alert severity="success">{t('dialogs.acsEnrollSuccess')}</Alert>
              <FormControlLabel
                sx={{ m: 0 }}
                control={
                  <Switch
                    size="small"
                    disabled={acsSettingsBusy}
                    checked={acsStatus?.auto_reapply_on_boot !== false}
                    onChange={(e) => void handleToggleAcsAutoReapply(e.target.checked)}
                  />
                }
                label={<Typography variant="body2">{t('dialogs.acsAutoReapplyLabel')}</Typography>}
              />
              <Typography variant="caption" color="text.secondary">
                {t('dialogs.acsAutoReapplyHint')}
              </Typography>
            </Stack>
          ) : (
            <Stack spacing={1.5} sx={{ pt: 1 }}>
              <Typography variant="caption" color="text.secondary">
                {t('dialogs.acsEnrollPrivacy')}
              </Typography>
              <TextField
                label={t('dialogs.acsTicketLabel')}
                size="small"
                value={enrollTicket}
                disabled={enrollBusy}
                onChange={(e) => setEnrollTicket(e.target.value)}
                onBlur={() => {
                  if (enrollTicket.trim() && !enrollPreview) void handleParseEnrollTicket();
                }}
                placeholder="nxinv1...."
                fullWidth
              />
              {enrollPreview && (
                <Alert severity={enrollPreview.expired ? 'error' : 'info'} sx={{ py: 0.5 }}>
                  <Typography variant="caption" display="block">
                    <strong>{enrollPreview.enroll_url}</strong>
                  </Typography>
                  <Typography variant="caption" display="block">
                    {enrollPreview.expired
                      ? t('dialogs.acsInviteExpired')
                      : `${t('dialogs.acsInviteValidUntil')}: ${
                          Number.isNaN(Date.parse(enrollPreview.expires_at))
                            ? enrollPreview.expires_at
                            : new Date(enrollPreview.expires_at).toLocaleString()
                        }`}
                  </Typography>
                </Alert>
              )}
              <TextField
                label={t('dialogs.acsDeviceName')}
                size="small"
                value={enrollName}
                disabled={enrollBusy}
                onChange={(e) => setEnrollName(e.target.value)}
                placeholder="NX620v"
                fullWidth
              />
              <TextField
                label={t('dialogs.acsSuperadminPass')}
                type="password"
                size="small"
                value={enrollPass}
                disabled={enrollBusy}
                onChange={(e) => setEnrollPass(e.target.value)}
                placeholder={enrollPreview?.has_saved_pass ? t('dialogs.keepCurrent') : ''}
                fullWidth
              />
              {enrollErr && (
                <Typography variant="caption" color="error">
                  {enrollErr}
                </Typography>
              )}
              {androidAppEnrollHref && !enrollPreview?.expired && (
                <Button
                  component="a"
                  href={androidAppEnrollHref}
                  variant="outlined"
                  size="small"
                  fullWidth
                  disabled={enrollBusy}
                >
                  {t('dialogs.acsOpenInAndroidApp')}
                </Button>
              )}
            </Stack>
          )}
        </DialogContent>
        <DialogActions sx={{ px: 3, pb: 2 }}>
          {enrollDone ? (
            <Button
              variant="contained"
              onClick={() => {
                setEnrollDone(false);
                closeEnrollDialog();
              }}
            >
              {t('dialogs.acsDoneBtn')}
            </Button>
          ) : (
            <>
              <Button onClick={closeEnrollDialog} disabled={enrollBusy}>
                {t('common.cancel')}
              </Button>
              <Button
                variant="contained"
                disabled={enrollBusy || !enrollTicket.trim() || Boolean(enrollPreview?.expired)}
                onClick={() => void handleSubmitEnroll()}
              >
                {enrollBusy ? t('common.loading') : t('dialogs.acsEnrollConfirmBtn')}
              </Button>
            </>
          )}
        </DialogActions>
      </Dialog>

      {/* ACS Automatic Boot Welcome / Discovery Dialog */}
      <Dialog open={showAcsWelcomePrompt} onClose={() => dismissAcsPrompt(false)} maxWidth="xs" fullWidth>
        <DialogTitle>{t('dialogs.acsPromptTitle')}</DialogTitle>
        <DialogContent>
          <Stack spacing={1.5} sx={{ pt: 0.5 }}>
            <Typography variant="body2">{t('dialogs.acsPromptBody')}</Typography>
            <Typography variant="caption" color="text.secondary">
              {t('dialogs.acsPromptPrivacy')}
            </Typography>
            <Button
              variant="contained"
              fullWidth
              component="a"
              href={telegramInviteHref}
              target="_blank"
              rel="noopener noreferrer"
              startIcon={<TelegramIcon />}
            >
              {t('dialogs.acsRequestTelegramBtn')}
            </Button>
            <Button
              variant="outlined"
              fullWidth
              onClick={() => {
                dismissAcsPrompt(false);
                openEnrollDialog('');
              }}
            >
              {t('dialogs.acsPromptHaveInvite')}
            </Button>
            <Button
              size="small"
              variant="text"
              fullWidth
              component="a"
              href={SELF_HOSTED_GUIDE_URL}
              target="_blank"
              rel="noopener noreferrer"
            >
              {t('dialogs.acsPromptSelfHosted')}
            </Button>
          </Stack>
        </DialogContent>
        <DialogActions sx={{ px: 3, pb: 2, justifyContent: 'space-between' }}>
          <Button size="small" color="inherit" onClick={() => dismissAcsPrompt(true)}>
            {t('dialogs.acsPromptDontShow')}
          </Button>
          <Button size="small" onClick={() => dismissAcsPrompt(false)}>
            {t('dialogs.acsPromptRemindLater')}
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
