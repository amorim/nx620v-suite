import React, { useState } from 'react';
import {
  Alert,
  Box,
  Button,
  Card,
  CardContent,
  CardHeader,
  Chip,
  Stack,
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableRow,
  Typography,
} from '@mui/material';
import SimCardRoundedIcon from '@mui/icons-material/SimCardRounded';
import { useTranslation } from 'react-i18next';
import { apiFetch } from '../api/client';
import { ConsoleBox } from '../components/ConsoleBox';
import { useApp } from '../context/AppContext';
import type { EsimInfo } from '../types/api';

export const EsimPage: React.FC = () => {
  const { t } = useTranslation();
  const { notify, confirmDanger } = useApp();
  const [info, setInfo] = useState<EsimInfo | null>(null);
  const [loading, setLoading] = useState(false);
  const [log, setLog] = useState('');

  const load = async () => {
    setLoading(true);
    try {
      setInfo(await apiFetch<EsimInfo>('/api/esim/info'));
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setLoading(false);
    }
  };

  const activate = (iccid: string, provider: string) => {
    confirmDanger(t('esim.confirmActivate', { provider, iccid }), async () => {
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
      }
    });
  };

  return (
    <Card>
      <CardHeader
        avatar={<SimCardRoundedIcon color="primary" />}
        title={t('esim.title')}
        action={
          <Button size="small" variant="contained" onClick={load} disabled={loading}>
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
                      <TableCell>{p.nickname || '—'}</TableCell>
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
                          <Button size="small" variant="contained" onClick={() => activate(p.iccid, p.provider)}>
                            {t('esim.activate')}
                          </Button>
                        )}
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            ))}

          {log && <ConsoleBox maxHeight={200}>{log}</ConsoleBox>}
        </Stack>
      </CardContent>
    </Card>
  );
};
