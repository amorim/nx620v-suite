import React, { useCallback, useEffect, useMemo, useState } from 'react';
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
  Divider,
  FormControl,
  FormControlLabel,
  IconButton,
  InputAdornment,
  InputLabel,
  Link,
  MenuItem,
  Select,
  Stack,
  Switch,
  TextField,
  Tooltip,
  Typography,
  useTheme,
} from '@mui/material';
import PublicRoundedIcon from '@mui/icons-material/PublicRounded';
import AddRoundedIcon from '@mui/icons-material/AddRounded';
import RefreshRoundedIcon from '@mui/icons-material/RefreshRounded';
import SyncRoundedIcon from '@mui/icons-material/SyncRounded';
import DnsRoundedIcon from '@mui/icons-material/DnsRounded';
import EditRoundedIcon from '@mui/icons-material/EditRounded';
import DeleteOutlineRoundedIcon from '@mui/icons-material/DeleteOutlineRounded';
import OpenInNewRoundedIcon from '@mui/icons-material/OpenInNewRounded';
import VpnKeyRoundedIcon from '@mui/icons-material/VpnKeyRounded';
import CheckCircleOutlineRoundedIcon from '@mui/icons-material/CheckCircleOutlineRounded';
import ErrorOutlineRoundedIcon from '@mui/icons-material/ErrorOutlineRounded';
import { useTranslation } from 'react-i18next';
import { apiFetch } from '../api/client';
import { useApp } from '../context/AppContext';
import { HelpBadge, HelpLabel, HelpTip } from '../components/HelpTip';

export interface DdnsProviderMeta {
  id: string;
  name: string;
  category: 'free' | 'opensource' | 'custom';
  recommended?: boolean;
  supports_ipv4: boolean;
  supports_ipv6: boolean;
  supports_clear_a: boolean;
  signup_url: string;
  domain_suffix?: string;
  needs_token: boolean;
  needs_user_pass: boolean;
  needs_server_url?: boolean;
  needs_custom_url?: boolean;
  optional_zone_id?: boolean;
  hint: string;
}

export interface DdnsRuntime {
  status: 'idle' | 'ok' | 'error' | 'disabled' | 'waiting_wan';
  message: string;
  last_update_at: number;
  last_ok_at: number;
  last_ipv4: string;
  last_ipv6: string;
  dns_ipv4: string[];
  dns_ipv6: string[];
  dns_checked_at: number;
  dns_matches: boolean;
  latency_ms: number;
  next_retry_at: number;
  fail_count: number;
}

export interface DdnsProfile {
  id: string;
  name: string;
  provider: string;
  enabled: boolean;
  use_for_wireguard: boolean;
  domain: string;
  ip_mode: 'auto' | 'ipv6' | 'ipv4' | 'dual';
  has_token: boolean;
  username: string;
  has_password: boolean;
  zone_id: string;
  server_url: string;
  custom_url: string;
  created_at: number;
  runtime: DdnsRuntime;
}

export interface DdnsStatusResp {
  wan: {
    type: 'public_ipv4' | 'cgnat' | 'offline';
    ipv4: string;
    ipv6: string;
    ipv6_direct: boolean;
    iface: string;
  };
  profiles: DdnsProfile[];
  active_count: number;
  default_wireguard_host: string;
  providers: DdnsProviderMeta[];
  profile_id?: string;
  test_error?: string;
  ok?: boolean;
  error?: string;
  dns_matches?: boolean;
  dns_ipv4?: string[];
  dns_ipv6?: string[];
  dns_error?: string;
}

function formatAgo(ts: number): string {
  if (!ts || ts <= 0) return '--';
  const diff = Math.max(0, Math.floor(Date.now() / 1000 - ts));
  if (diff < 60) return `${diff}s`;
  if (diff < 3600) return `${Math.floor(diff / 60)}m`;
  if (diff < 86400) return `${Math.floor(diff / 3600)}h`;
  return `${Math.floor(diff / 86400)}d`;
}

export const DdnsPage: React.FC = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const { notify, setActiveTab } = useApp();

  const [data, setData] = useState<DdnsStatusResp | null>(null);
  const [busy, setBusy] = useState(false);

  // Dialog state
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editId, setEditId] = useState<string | null>(null);
  const [provider, setProvider] = useState('duckdns');
  const [name, setName] = useState('');
  const [domain, setDomain] = useState('');
  const [ipMode, setIpMode] = useState<'auto' | 'ipv6' | 'ipv4' | 'dual'>('auto');
  const [token, setToken] = useState('');
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [zoneId, setZoneId] = useState('');
  const [serverUrl, setServerUrl] = useState('');
  const [customUrl, setCustomUrl] = useState('');
  const [useForWg, setUseForWg] = useState(true);
  const [hasExistingToken, setHasExistingToken] = useState(false);
  const [hasExistingPassword, setHasExistingPassword] = useState(false);

  const load = useCallback(async () => {
    try {
      const res = await apiFetch<DdnsStatusResp>('/api/ddns/status');
      setData(res);
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [notify]);

  useEffect(() => {
    load();
    const id = window.setInterval(load, 10000);
    return () => window.clearInterval(id);
  }, [load]);

  const providers = useMemo(() => data?.providers ?? [], [data]);
  const selectedMeta = useMemo(
    () => providers.find((p) => p.id === provider) ?? providers[0] ?? null,
    [providers, provider]
  );

  const openCreate = (presetProvider = 'duckdns') => {
    setEditId(null);
    setProvider(presetProvider);
    setName('');
    setDomain('');
    setIpMode('auto');
    setToken('');
    setUsername('');
    setPassword('');
    setZoneId('');
    setServerUrl('');
    setCustomUrl('');
    setUseForWg((data?.profiles.length ?? 0) === 0);
    setHasExistingToken(false);
    setHasExistingPassword(false);
    setDialogOpen(true);
  };

  const openEdit = (p: DdnsProfile) => {
    setEditId(p.id);
    setProvider(p.provider);
    setName(p.name);
    setDomain(
      p.provider === 'duckdns' ? p.domain.replace(/\.duckdns\.org$/i, '') : p.domain
    );
    setIpMode(p.ip_mode);
    setToken('');
    setUsername(p.username || '');
    setPassword('');
    setZoneId(p.zone_id || '');
    setServerUrl(p.server_url || '');
    setCustomUrl(p.custom_url || '');
    setUseForWg(p.use_for_wireguard);
    setHasExistingToken(p.has_token);
    setHasExistingPassword(p.has_password);
    setDialogOpen(true);
  };

  const saveProfile = async (runTest: boolean) => {
    setBusy(true);
    try {
      const body: Record<string, unknown> = {
        provider,
        name: name.trim() || undefined,
        domain: domain.trim(),
        ip_mode: ipMode,
        use_for_wireguard: useForWg,
        test: runTest,
      };
      if (token.trim()) body.token = token.trim();
      if (username.trim()) body.username = username.trim();
      if (password.trim()) body.password = password.trim();
      if (zoneId.trim() || editId) body.zone_id = zoneId.trim();
      if (serverUrl.trim() || editId) body.server_url = serverUrl.trim();
      if (customUrl.trim() || editId) body.custom_url = customUrl.trim();

      const res = editId
        ? await apiFetch<DdnsStatusResp>(`/api/ddns/profiles/${editId}`, {
            method: 'PUT',
            body: JSON.stringify(body),
          })
        : await apiFetch<DdnsStatusResp>('/api/ddns/profiles', {
            method: 'POST',
            body: JSON.stringify(body),
          });
      setData(res);
      setDialogOpen(false);
      if (res.test_error) {
        notify(`${t('ddns.savedWithTestError')}: ${res.test_error}`, 'warning');
      } else if (runTest) {
        notify(t('ddns.savedAndTested'), 'success');
      } else {
        notify(t('ddns.saved'), 'success');
      }
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const toggleEnabled = async (p: DdnsProfile, enabled: boolean) => {
    setBusy(true);
    try {
      const res = await apiFetch<DdnsStatusResp>(`/api/ddns/profiles/${p.id}`, {
        method: 'PUT',
        body: JSON.stringify({ enabled }),
      });
      setData(res);
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const forceUpdate = async (p: DdnsProfile) => {
    setBusy(true);
    try {
      const res = await apiFetch<DdnsStatusResp>(`/api/ddns/profiles/${p.id}/update`, {
        method: 'POST',
      });
      setData(res);
      if (res.ok) {
        notify(t('ddns.updateSuccess', { domain: p.domain || p.name }), 'success');
      } else {
        notify(res.error || t('ddns.updateError'), 'error');
      }
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const testDns = async (p: DdnsProfile) => {
    setBusy(true);
    try {
      const res = await apiFetch<DdnsStatusResp>(`/api/ddns/profiles/${p.id}/test`, {
        method: 'POST',
      });
      setData(res);
      if (res.dns_error) {
        notify(`${t('ddns.dnsLookupError')}: ${res.dns_error}`, 'warning');
      } else if (res.dns_matches) {
        notify(t('ddns.dnsMatches'), 'success');
      } else {
        notify(t('ddns.dnsMismatch'), 'warning');
      }
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const setDefaultWg = async (p: DdnsProfile) => {
    setBusy(true);
    try {
      const res = await apiFetch<DdnsStatusResp>(`/api/ddns/profiles/${p.id}/default`, {
        method: 'POST',
      });
      setData(res);
      notify(t('ddns.wgDefaultUpdated', { domain: p.domain }), 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const deleteProfile = async (p: DdnsProfile) => {
    setBusy(true);
    try {
      const res = await apiFetch<DdnsStatusResp>(`/api/ddns/profiles/${p.id}`, {
        method: 'DELETE',
      });
      setData(res);
      notify(t('ddns.deleted'), 'info');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const wan = data?.wan;
  const wanColor = wan?.type === 'public_ipv4' ? 'success' : wan?.type === 'cgnat' ? 'warning' : 'default';
  const wanLabel =
    wan?.type === 'public_ipv4'
      ? t('wg.wanPublicV4')
      : wan?.type === 'cgnat'
      ? t('wg.wanCgnat')
      : t('wg.wanOffline');

  const statusChip = (rt: DdnsRuntime) => {
    switch (rt.status) {
      case 'ok':
        return <Chip size="small" color="success" icon={<CheckCircleOutlineRoundedIcon />} label={t('ddns.statusOk')} />;
      case 'error':
        return <Chip size="small" color="error" icon={<ErrorOutlineRoundedIcon />} label={t('ddns.statusError')} />;
      case 'waiting_wan':
        return <Chip size="small" color="warning" label={t('ddns.statusWaitingWan')} />;
      case 'disabled':
        return <Chip size="small" variant="outlined" label={t('ddns.statusDisabled')} />;
      default:
        return <Chip size="small" variant="outlined" label={t('ddns.statusIdle')} />;
    }
  };

  const ipModeLabel = (m: DdnsProfile['ip_mode']) => {
    switch (m) {
      case 'ipv6':
        return t('ddns.ipModeV6');
      case 'ipv4':
        return t('ddns.ipModeV4');
      case 'dual':
        return t('ddns.ipModeDual');
      default:
        return t('ddns.ipModeAuto');
    }
  };

  const providerLabel = (id: string) => providers.find((x) => x.id === id)?.name || id;

  return (
    <Stack spacing={2}>
      {/* Header & Live WAN */}
      <Card>
        <CardContent>
          <Stack
            direction={{ xs: 'column', md: 'row' }}
            justifyContent="space-between"
            alignItems={{ xs: 'flex-start', md: 'center' }}
            spacing={1.5}
          >
            <Stack spacing={0.75}>
              <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                <PublicRoundedIcon color="primary" />
                <Typography variant="h6" fontWeight={700}>
                  {t('ddns.title')}
                </Typography>
                <Chip size="small" variant="outlined" color={wanColor} label={wanLabel} />
                {wan?.ipv6_direct && <Chip size="small" variant="outlined" color="info" label={t('wg.wanIpv6Direct')} />}
                {data?.default_wireguard_host && (
                  <Chip
                    size="small"
                    color="primary"
                    variant="outlined"
                    icon={<VpnKeyRoundedIcon />}
                    label={`VPN: ${data.default_wireguard_host}`}
                    onClick={() => setActiveTab('wireguard')}
                  />
                )}
              </Stack>
              <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                {wan?.iface ? `WAN ${wan.iface}` : 'WAN --'}
                {wan?.ipv4 ? ` · IPv4 ${wan.ipv4}` : ''}
                {wan?.ipv6 ? ` · IPv6 ${wan.ipv6}` : ''}
              </Typography>
            </Stack>

            <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
              <Button
                size="small"
                variant="contained"
                startIcon={<AddRoundedIcon />}
                onClick={() => openCreate('duckdns')}
                disabled={busy}
              >
                {t('ddns.addProfile')}
              </Button>
              <IconButton size="small" onClick={load} disabled={busy}>
                <RefreshRoundedIcon fontSize="small" />
              </IconButton>
            </Stack>
          </Stack>

          <Alert severity="info" sx={{ mt: 1.5 }}>
            {t('ddns.autoMonitorHint')}
          </Alert>
        </CardContent>
      </Card>

      {/* Profiles List */}
      <Card>
        <CardHeader
          title={`${t('ddns.profilesTitle')} (${data?.profiles.length || 0})`}
          subheader={t('ddns.profilesSubtitle')}
        />
        <CardContent>
          {!data?.profiles.length ? (
            <Stack spacing={2}>
              <Typography variant="body2" color="text.secondary">
                {t('ddns.emptyHint')}
              </Typography>
              <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                {providers.slice(0, 5).map((prov) => (
                  <Button
                    key={prov.id}
                    size="small"
                    variant={prov.recommended ? 'contained' : 'outlined'}
                    onClick={() => openCreate(prov.id)}
                  >
                    {prov.name}
                    {prov.recommended ? ` · ${t('ddns.recommended')}` : ''}
                  </Button>
                ))}
              </Stack>
            </Stack>
          ) : (
            <Stack spacing={1.5} divider={<Divider />}>
              {data.profiles.map((p) => (
                <Stack
                  key={p.id}
                  direction={{ xs: 'column', md: 'row' }}
                  justifyContent="space-between"
                  alignItems={{ xs: 'flex-start', md: 'center' }}
                  spacing={1.5}
                >
                  <Stack spacing={0.5} sx={{ minWidth: 0, flex: 1 }}>
                    <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
                      <Typography variant="subtitle1" fontWeight={700} sx={{ fontFamily: theme.m3.monoFont }}>
                        {p.domain || p.name}
                      </Typography>
                      <Chip size="small" variant="outlined" label={providerLabel(p.provider)} />
                      {statusChip(p.runtime)}
                      <Chip size="small" variant="outlined" label={ipModeLabel(p.ip_mode)} />
                      {p.use_for_wireguard ? (
                        <Chip
                          size="small"
                          color="primary"
                          icon={<VpnKeyRoundedIcon />}
                          label={t('ddns.wgDefaultBadge')}
                        />
                      ) : (
                        p.domain && (
                          <Tooltip title={t('ddns.setWgDefaultHint')}>
                            <Chip
                              size="small"
                              variant="outlined"
                              clickable
                              icon={<VpnKeyRoundedIcon />}
                              label={t('ddns.setWgDefault')}
                              onClick={() => setDefaultWg(p)}
                              disabled={busy}
                            />
                          </Tooltip>
                        )
                      )}
                    </Stack>

                    <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                      {p.runtime.last_ipv4 ? `A: ${p.runtime.last_ipv4}` : 'A: --'}
                      {' · '}
                      {p.runtime.last_ipv6 ? `AAAA: ${p.runtime.last_ipv6}` : 'AAAA: --'}
                      {p.runtime.last_ok_at > 0 ? ` · OK há ${formatAgo(p.runtime.last_ok_at)}` : ''}
                      {p.runtime.latency_ms > 0 ? ` (${p.runtime.latency_ms} ms)` : ''}
                    </Typography>

                    {p.runtime.message && (
                      <Typography
                        variant="caption"
                        color={p.runtime.status === 'error' ? 'error' : 'text.secondary'}
                      >
                        {p.runtime.message}
                      </Typography>
                    )}

                    {p.runtime.dns_checked_at > 0 && (
                      <Typography
                        variant="caption"
                        color={p.runtime.dns_matches ? 'success.main' : 'warning.main'}
                        sx={{ fontFamily: theme.m3.monoFont }}
                      >
                        DNS ({p.runtime.dns_matches ? 'OK' : t('ddns.dnsMismatchShort')}):{' '}
                        {[...(p.runtime.dns_ipv4 || []), ...(p.runtime.dns_ipv6 || [])].join(', ') || '--'}
                      </Typography>
                    )}
                  </Stack>

                  <Stack direction="row" spacing={0.5} alignItems="center" flexWrap="wrap" useFlexGap>
                    <Tooltip title={t('ddns.updateNow')}>
                      <span>
                        <IconButton size="small" onClick={() => forceUpdate(p)} disabled={busy || !p.enabled}>
                          <SyncRoundedIcon fontSize="small" />
                        </IconButton>
                      </span>
                    </Tooltip>
                    {p.domain && (
                      <Tooltip title={t('ddns.testDns')}>
                        <span>
                          <IconButton size="small" onClick={() => testDns(p)} disabled={busy}>
                            <DnsRoundedIcon fontSize="small" />
                          </IconButton>
                        </span>
                      </Tooltip>
                    )}
                    <Tooltip title={t('common.edit')}>
                      <span>
                        <IconButton size="small" onClick={() => openEdit(p)} disabled={busy}>
                          <EditRoundedIcon fontSize="small" />
                        </IconButton>
                      </span>
                    </Tooltip>
                    <Switch
                      size="small"
                      checked={p.enabled}
                      disabled={busy}
                      onChange={(e) => toggleEnabled(p, e.target.checked)}
                    />
                    <Tooltip title={t('common.delete')}>
                      <span>
                        <IconButton size="small" color="error" onClick={() => deleteProfile(p)} disabled={busy}>
                          <DeleteOutlineRoundedIcon fontSize="small" />
                        </IconButton>
                      </span>
                    </Tooltip>
                  </Stack>
                </Stack>
              ))}
            </Stack>
          )}
        </CardContent>
      </Card>

      {/* Add / Edit Guided Dialog */}
      <Dialog open={dialogOpen} onClose={() => !busy && setDialogOpen(false)} maxWidth="sm" fullWidth>
        <DialogTitle>{editId ? t('ddns.editProfile') : t('ddns.addProfile')}</DialogTitle>
        <DialogContent>
          <Stack spacing={2} sx={{ mt: 1 }}>
            <FormControl size="small" fullWidth>
              <InputLabel>{t('ddns.providerLabel')}</InputLabel>
              <Select
                label={t('ddns.providerLabel')}
                value={provider}
                onChange={(e) => setProvider(e.target.value)}
              >
                {providers.map((prov) => (
                  <MenuItem key={prov.id} value={prov.id}>
                    <Stack direction="row" spacing={1} alignItems="center">
                      <span>{prov.name}</span>
                      {prov.recommended && (
                        <Chip size="small" color="primary" label={t('ddns.recommended')} sx={{ height: 20 }} />
                      )}
                      {prov.category === 'opensource' && (
                        <Chip size="small" color="success" variant="outlined" label="Open-Source" sx={{ height: 20 }} />
                      )}
                    </Stack>
                  </MenuItem>
                ))}
              </Select>
            </FormControl>

            {selectedMeta && (
              <Alert
                severity="info"
                action={
                  selectedMeta.signup_url ? (
                    <Link
                      href={selectedMeta.signup_url}
                      target="_blank"
                      rel="noopener noreferrer"
                      underline="none"
                    >
                      <Button size="small" endIcon={<OpenInNewRoundedIcon fontSize="inherit" />}>
                        {t('ddns.openProvider')}
                      </Button>
                    </Link>
                  ) : undefined
                }
              >
                {selectedMeta.hint}
              </Alert>
            )}

            <TextField
              size="small"
              label={
                provider === 'duckdns'
                  ? t('ddns.subdomainLabel')
                  : provider === 'custom'
                  ? t('ddns.domainOptionalLabel')
                  : t('ddns.domainLabel')
              }
              placeholder={
                provider === 'duckdns'
                  ? 'meu-nx'
                  : provider === 'desec'
                  ? 'meu-nx.dedyn.io'
                  : 'vpn.seudominio.com'
              }
              value={domain}
              onChange={(e) => setDomain(e.target.value)}
              InputProps={
                provider === 'duckdns'
                  ? { endAdornment: <InputAdornment position="end">.duckdns.org</InputAdornment> }
                  : undefined
              }
              fullWidth
            />

            {selectedMeta?.needs_token && (
              <TextField
                size="small"
                type="password"
                label={provider === 'freedns' ? t('ddns.freednsTokenLabel') : t('ddns.tokenLabel')}
                placeholder={hasExistingToken ? t('ddns.keepCurrentSecret') : ''}
                value={token}
                onChange={(e) => setToken(e.target.value)}
                fullWidth
              />
            )}

            {selectedMeta?.optional_zone_id && (
              <TextField
                size="small"
                label={t('ddns.zoneIdLabel')}
                placeholder={t('ddns.zoneIdPlaceholder')}
                value={zoneId}
                onChange={(e) => setZoneId(e.target.value)}
                fullWidth
              />
            )}

            {selectedMeta?.needs_server_url && (
              <TextField
                size="small"
                label={t('ddns.serverUrlLabel')}
                placeholder="https://members.dyndns.org/nic/update"
                value={serverUrl}
                onChange={(e) => setServerUrl(e.target.value)}
                fullWidth
              />
            )}

            {selectedMeta?.needs_custom_url && (
              <TextField
                size="small"
                label={t('ddns.customUrlLabel')}
                placeholder="https://exemplo.com/update?host={domain}&v4={ipv4}&v6={ipv6}"
                value={customUrl}
                onChange={(e) => setCustomUrl(e.target.value)}
                helperText={t('ddns.customUrlHint')}
                fullWidth
              />
            )}

            {(selectedMeta?.needs_user_pass || provider === 'custom') && (
              <Stack direction={{ xs: 'column', sm: 'row' }} spacing={1.5}>
                <TextField
                  size="small"
                  label={provider === 'custom' ? t('ddns.usernameOptional') : t('ddns.usernameLabel')}
                  value={username}
                  onChange={(e) => setUsername(e.target.value)}
                  fullWidth
                />
                <TextField
                  size="small"
                  type="password"
                  label={provider === 'custom' ? t('ddns.passwordOptional') : t('ddns.passwordLabel')}
                  placeholder={hasExistingPassword ? t('ddns.keepCurrentSecret') : ''}
                  value={password}
                  onChange={(e) => setPassword(e.target.value)}
                  fullWidth
                />
              </Stack>
            )}

            {provider === 'custom' && (
              <TextField
                size="small"
                type="password"
                label={t('ddns.bearerOptional')}
                placeholder={hasExistingToken ? t('ddns.keepCurrentSecret') : ''}
                value={token}
                onChange={(e) => setToken(e.target.value)}
                fullWidth
              />
            )}

            <Stack direction="row" alignItems="center" spacing={0.5}>
              <FormControl size="small" fullWidth>
                <InputLabel>{t('ddns.ipModeLabel')}</InputLabel>
                <Select
                  label={t('ddns.ipModeLabel')}
                  value={ipMode}
                  onChange={(e) => setIpMode(e.target.value as 'auto' | 'ipv6' | 'ipv4' | 'dual')}
                >
                  <MenuItem value="auto">{t('ddns.ipModeAutoDesc')}</MenuItem>
                  <MenuItem value="ipv6">{t('ddns.ipModeV6Desc')}</MenuItem>
                  <MenuItem value="ipv4">{t('ddns.ipModeV4Desc')}</MenuItem>
                  <MenuItem value="dual">{t('ddns.ipModeDualDesc')}</MenuItem>
                </Select>
              </FormControl>
              <HelpBadge tip={t('tips.ddnsIpMode')} />
            </Stack>

            <Box>
              <FormControlLabel
                control={<Switch checked={useForWg} onChange={(e) => setUseForWg(e.target.checked)} />}
                label={
                  <HelpLabel
                    label={t('ddns.useForWgLabel')}
                    subtitle={t('ddns.useForWgHint')}
                    tip={t('tips.ddnsUseForWg')}
                  />
                }
              />
            </Box>
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setDialogOpen(false)} disabled={busy}>
            {t('common.cancel')}
          </Button>
          <Button variant="outlined" onClick={() => saveProfile(false)} disabled={busy}>
            {t('common.save')}
          </Button>
          <Button variant="contained" onClick={() => saveProfile(true)} disabled={busy}>
            {t('ddns.saveAndTest')}
          </Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
};
