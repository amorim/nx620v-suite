import React, { useCallback, useState } from 'react';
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
  IconButton,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableContainer,
  TableHead,
  TableRow,
  TextField,
  Tooltip,
  Typography,
} from '@mui/material';
import EditRoundedIcon from '@mui/icons-material/EditRounded';
import SimCardRoundedIcon from '@mui/icons-material/SimCardRounded';
import { useTranslation } from 'react-i18next';
import { apiFetch } from '../api/client';
import { ConsoleBox } from '../components/ConsoleBox';
import { EsimLpacCard } from '../components/EsimLpacCard';
import { useApp } from '../context/AppContext';
import type { EsimInfo, EsimMemory, EsimProfile } from '../types/api';

const formatBytes = (n: number, lang: string) =>
  `${(n / 1024).toLocaleString(lang, { maximumFractionDigits: 1 })} KB`;

export const EsimPage: React.FC = () => {
  const { t, i18n } = useTranslation();
  const { notify, confirmDanger } = useApp();
  const [info, setInfo] = useState<EsimInfo | null>(null);
  const [loading, setLoading] = useState(false);
  const [log, setLog] = useState('');
  const [target, setTarget] = useState<EsimProfile | null>(null);
  const [confirmText, setConfirmText] = useState('');
  const [renaming, setRenaming] = useState<EsimProfile | null>(null);
  const [nickname, setNickname] = useState('');
  const nicknameTooLong = new TextEncoder().encode(nickname.trim()).length > 64;
  const [switching, setSwitching] = useState(false);
  const [jobActive, setJobActive] = useState(false);
  const busy = switching || jobActive;

  const load = useCallback(async () => {
    setLoading(true);
    try {
      setInfo(await apiFetch<EsimInfo>('/api/esim/info'));
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setLoading(false);
    }
  }, [notify]);

  const activate = (iccid: string, provider: string) => {
    confirmDanger(t('esim.confirmActivate', { provider, iccid }), async () => {
      setSwitching(true);
      setLog(t('esim.switching'));
      try {
        const r = await apiFetch<{ log?: string[]; verified?: boolean }>('/api/esim/enable', {
          method: 'POST',
          body: JSON.stringify({ iccid }),
        });
        setLog([...(r.log || []), r.verified ? t('esim.verified') : t('esim.notVerified')].join('\n'));
        notify(r.verified ? t('esim.activated') : t('esim.sent'), r.verified ? 'success' : 'warning');
        load();
      } catch (e) {
        setLog((e as Error).message);
        notify((e as Error).message, 'error');
      } finally {
        setSwitching(false);
      }
    });
  };

  const saveNickname = async () => {
    if (!renaming) return;
    setSwitching(true);
    try {
      await apiFetch('/api/esim/nickname', {
        method: 'POST',
        body: JSON.stringify({ iccid: renaming.iccid, nickname }),
      });
      notify(t('esim.nicknameSaved'), 'success');
      setRenaming(null);
      await load();
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setSwitching(false);
    }
  };

  const askDelete = (p: EsimProfile) => {
    setConfirmText('');
    setTarget(p);
  };

  const remove = async () => {
    if (!target) return;
    setSwitching(true);
    try {
      const r = await apiFetch<{ provider: string; memory: EsimMemory | null; freed: number | null }>(
        '/api/esim/delete',
        { method: 'POST', body: JSON.stringify({ iccid: target.iccid, confirm: confirmText }) },
      );
      const msg = t('esim.deleted', { provider: r.provider || target.iccid });
      setLog(
        r.freed != null ? `${msg}\n${t('esim.freed', { size: formatBytes(r.freed, i18n.language) })}` : msg,
      );
      notify(msg, 'success');
    } catch (e) {
      setLog((e as Error).message);
      notify((e as Error).message, 'error');
    } finally {
      setTarget(null);
      await load();
      setSwitching(false);
    }
  };

  return (
    <Stack spacing={2}>
      <Card>
        <CardHeader
          avatar={<SimCardRoundedIcon color="primary" />}
          title={t('esim.title')}
          action={
            <Button size="small" variant="contained" onClick={load} disabled={loading || busy}>
              {t('esim.read')}
            </Button>
          }
        />
        <CardContent>
          <Stack spacing={1.5}>
            <Typography variant="body2">
              <Box component="span" sx={{ color: 'text.secondary', mr: 1 }}>
                {t('esim.eid')}:
              </Box>
              <Box component="span" sx={{ fontFamily: 'monospace' }}>
                {info?.eid || '—'}
              </Box>
            </Typography>

            {info && (
              <Typography variant="body2">
                <Box component="span" sx={{ color: 'text.secondary', mr: 1 }}>
                  {t('esim.freeMemory')}:
                </Box>
                {info.memory ? formatBytes(info.memory.free_nvm, i18n.language) : t('esim.freeMemoryUnknown')}
              </Typography>
            )}

            <Alert severity="warning" variant="outlined" sx={{ py: 0 }}>
              {t('esim.hint')}
            </Alert>

            {loading && (
              <Typography variant="body2" color="text.secondary">
                {t('esim.reading')}
              </Typography>
            )}

            {info &&
              (info.profiles.length === 0 ? (
                <Typography variant="body2" color="text.secondary">
                  {t('esim.empty')}
                </Typography>
              ) : (
                <TableContainer>
                <Table size="small">
                  <TableHead>
                    <TableRow>
                      <TableCell>{t('esim.colProvider')}</TableCell>
                      <TableCell>{t('esim.colNickname')}</TableCell>
                      <TableCell>{t('esim.colIccid')}</TableCell>
                      <TableCell>{t('esim.colState')}</TableCell>
                      <TableCell />
                    </TableRow>
                  </TableHead>
                  <TableBody>
                    {info.profiles.map((p) => (
                      <TableRow key={p.iccid || p.iccid_raw}>
                        <TableCell>{p.provider || '—'}</TableCell>
                        <TableCell>
                          {p.nickname || '—'}
                          <Tooltip title={t('esim.editNickname')}>
                            <span>
                              <IconButton
                                size="small"
                                sx={{ ml: 0.5 }}
                                aria-label={`${t('esim.editNickname')}: ${p.provider || p.iccid}`}
                                disabled={busy || loading}
                                onClick={() => {
                                  setNickname(p.nickname);
                                  setRenaming(p);
                                }}
                              >
                                <EditRoundedIcon fontSize="inherit" />
                              </IconButton>
                            </span>
                          </Tooltip>
                        </TableCell>
                        <TableCell sx={{ fontFamily: 'monospace', fontSize: '0.8rem' }}>{p.iccid}</TableCell>
                        <TableCell>
                          {p.active ? (
                            <Chip size="small" color="success" label={t('esim.active')} />
                          ) : (
                            <Chip size="small" variant="outlined" label={t('esim.disabled')} />
                          )}
                        </TableCell>
                        <TableCell align="right">
                          {!p.active && (
                            <Stack direction="row" spacing={1} sx={{ justifyContent: 'flex-end' }}>
                              <Button
                                size="small"
                                variant="contained"
                                disabled={busy || loading}
                                onClick={() => activate(p.iccid, p.provider)}
                              >
                                {t('esim.activate')}
                              </Button>
                              <Button size="small" color="error" disabled={busy || loading} onClick={() => askDelete(p)}>
                                {t('esim.delete')}
                              </Button>
                            </Stack>
                          )}
                        </TableCell>
                      </TableRow>
                    ))}
                  </TableBody>
                </Table>
                </TableContainer>
              ))}

            {log && <ConsoleBox maxHeight={200}>{log}</ConsoleBox>}
          </Stack>
        </CardContent>

        <Dialog open={!!renaming} onClose={() => !busy && setRenaming(null)} maxWidth="xs" fullWidth>
          <DialogTitle>{t('esim.nicknameTitle')}</DialogTitle>
          <DialogContent>
            <Stack spacing={2}>
              <Typography variant="body2">
                {renaming?.provider || '—'}
                <Box component="span" sx={{ display: 'block', fontFamily: 'monospace' }}>
                  {renaming?.iccid}
                </Box>
              </Typography>
              <TextField
                size="small"
                autoFocus
                autoComplete="off"
                label={t('esim.colNickname')}
                value={nickname}
                disabled={busy}
                error={nicknameTooLong}
                helperText={nicknameTooLong ? t('esim.nicknameTooLong') : t('esim.nicknameHint')}
                onChange={(e) => setNickname(e.target.value)}
              />
            </Stack>
          </DialogContent>
          <DialogActions>
            <Button onClick={() => setRenaming(null)} disabled={busy}>
              {t('esim.cancel')}
            </Button>
            <Button
              variant="contained"
              onClick={saveNickname}
              disabled={busy || nicknameTooLong || nickname.trim() === renaming?.nickname}
            >
              {t('esim.save')}
            </Button>
          </DialogActions>
        </Dialog>

        <Dialog open={!!target} onClose={() => !busy && setTarget(null)} maxWidth="xs" fullWidth>
          <DialogTitle>{t('esim.deleteTitle')}</DialogTitle>
          <DialogContent>
            <Stack spacing={2}>
              <Typography variant="body2">
                {target?.provider || '—'}
                {target?.nickname ? ` · ${target.nickname}` : ''}
                <Box component="span" sx={{ display: 'block', fontFamily: 'monospace' }}>
                  {target?.iccid}
                </Box>
              </Typography>
              <Alert severity="error">{t('esim.deleteWarning')}</Alert>
              <Typography variant="body2" color="text.secondary">
                {t('esim.deleteNotice')}
              </Typography>
              <TextField
                size="small"
                autoComplete="off"
                label={t('esim.deleteConfirmLabel')}
                value={confirmText}
                disabled={busy}
                onChange={(e) => setConfirmText(e.target.value.trim())}
              />
            </Stack>
          </DialogContent>
          <DialogActions>
            <Button onClick={() => setTarget(null)} disabled={busy}>
              {t('esim.cancel')}
            </Button>
            <Button
              color="error"
              variant="contained"
              onClick={remove}
              disabled={busy || !target || confirmText !== target.iccid.slice(-4)}
            >
              {busy ? t('esim.deleting') : t('esim.delete')}
            </Button>
          </DialogActions>
        </Dialog>
      </Card>
      <EsimLpacCard disabled={switching || loading} onActiveChange={setJobActive} onProfilesChanged={load} />
    </Stack>
  );
};
