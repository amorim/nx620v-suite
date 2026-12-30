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
  Divider,
  FormControl,
  FormControlLabel,
  Grid2 as Grid,
  IconButton,
  InputLabel,
  MenuItem,
  Select,
  Stack,
  Switch,
  Tab,
  Tabs,
  TextField,
  Tooltip,
  Typography,
  useTheme,
} from '@mui/material';
import VpnKeyRoundedIcon from '@mui/icons-material/VpnKeyRounded';
import RefreshRoundedIcon from '@mui/icons-material/RefreshRounded';
import AddRoundedIcon from '@mui/icons-material/AddRounded';
import QrCode2RoundedIcon from '@mui/icons-material/QrCode2Rounded';
import ContentCopyRoundedIcon from '@mui/icons-material/ContentCopyRounded';
import DownloadRoundedIcon from '@mui/icons-material/DownloadRounded';
import IosShareRoundedIcon from '@mui/icons-material/IosShareRounded';
import DeleteOutlineRoundedIcon from '@mui/icons-material/DeleteOutlineRounded';
import DeleteForeverRoundedIcon from '@mui/icons-material/DeleteForeverRounded';
import UploadFileRoundedIcon from '@mui/icons-material/UploadFileRounded';
import SpeedRoundedIcon from '@mui/icons-material/SpeedRounded';
import PowerSettingsNewRoundedIcon from '@mui/icons-material/PowerSettingsNewRounded';
import ShieldRoundedIcon from '@mui/icons-material/ShieldRounded';
import PublicRoundedIcon from '@mui/icons-material/PublicRounded';
import QRCode from 'qrcode';
import { useTranslation } from 'react-i18next';
import { apiFetch } from '../api/client';
import { useApp } from '../context/AppContext';

interface WgWanInfo {
  type: 'public_ipv4' | 'cgnat' | 'offline';
  ipv4: string;
  ipv6: string;
  ipv6_direct: boolean;
  iface: string;
  mtu: number;
  suggested_mtu: number;
  lan_cidr: string;
  lan_ip: string;
}

interface WgPeer {
  id: string;
  name: string;
  enabled: boolean;
  access_mode: 'split' | 'full';
  allow_panel_access: boolean;
  address_v4: string;
  address_v6?: string;
  public_key: string;
  has_preshared_key: boolean;
  privkey_wiped: boolean;
  exported_endpoint?: string;
  endpoint_outdated?: boolean;
  created_at: number;
  rx_bytes: number;
  tx_bytes: number;
  last_handshake_sec: number;
  endpoint: string;
  online: boolean;
}

interface WgStatus {
  active: boolean;
  mode: string;
  active_mode: string;
  engine: string;
  engine_available: boolean;
  engine_reason: string;
  iface: string;
  mtu: number;
  started_at: number;
  boot_reapply: boolean;
  error: string;
  wan: WgWanInfo;
  ddns?: {
    configured: boolean;
    active_profiles: number;
    domain: string;
    provider?: string;
    status: string;
    message?: string;
    last_ok_at?: number;
    last_ipv4?: string;
    last_ipv6?: string;
    dns_matches?: boolean;
  };
  effective_endpoint?: string;
  endpoint_source?: string;
  peers_outdated_endpoint?: number;
  total_rx_bytes: number;
  total_tx_bytes: number;
  active_peers: number;
  server: {
    enabled: boolean;
    listen_port: number;
    address_v4: string;
    address_v6: string;
    dns: string;
    mtu: number;
    endpoint: string;
    allow_panel_access: boolean;
    public_key: string;
    has_keypair: boolean;
    peers: WgPeer[];
  };
  client: {
    configured: boolean;
    enabled: boolean;
    name: string;
    public_key: string;
    address_v4: string;
    address_v6: string;
    dns: string;
    mtu: number;
    peer_public_key: string;
    has_preshared_key: boolean;
    endpoint: string;
    allowed_ips: string;
    persistent_keepalive: number;
    route_lan: boolean;
    rx_bytes: number;
    tx_bytes: number;
    last_handshake_sec: number;
    online: boolean;
  };
}

function formatBytes(n: number): string {
  if (!n || n <= 0) return '0 B';
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB'];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v >= 100 || i === 0 ? v.toFixed(0) : v.toFixed(1)} ${units[i]}`;
}

function formatHandshake(sec: number): string {
  if (!sec || sec <= 0) return '--';
  const diff = Math.max(0, Math.floor(Date.now() / 1000) - sec);
  if (diff < 60) return `${diff}s`;
  if (diff < 3600) return `${Math.floor(diff / 60)}m ${diff % 60}s`;
  return `${Math.floor(diff / 3600)}h ${Math.floor((diff % 3600) / 60)}m`;
}

export const WireguardPage: React.FC = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const { notify, setActiveTab } = useApp();

  const [status, setStatus] = useState<WgStatus | null>(null);
  const [subTab, setSubTab] = useState<0 | 1>(0);
  const [busy, setBusy] = useState(false);

  // Server form state
  const [srvPort, setSrvPort] = useState('51820');
  const [srvAddr4, setSrvAddr4] = useState('10.66.66.1/24');
  const [srvAddr6, setSrvAddr6] = useState('fd42:62:62::1/64');
  const [srvDns, setSrvDns] = useState('1.1.1.1, 8.8.8.8');
  const [srvMtu, setSrvMtu] = useState('0');
  const [srvEndpoint, setSrvEndpoint] = useState('');
  const [srvAllowPanel, setSrvAllowPanel] = useState(false);
  const srvSynced = useRef(false);

  // New Peer dialog
  const [addPeerOpen, setAddPeerOpen] = useState(false);
  const [peerName, setPeerName] = useState('');
  const [peerMode, setPeerMode] = useState<'split' | 'full'>('split');
  const [peerPsk, setPeerPsk] = useState(true);
  const [peerAllowPanel, setPeerAllowPanel] = useState(false);

  // Pairing / Export modal
  const [exportModal, setExportModal] = useState<{
    peerId: string;
    name: string;
    filename: string;
    conf: string;
    qrDataUrl: string;
  } | null>(null);

  // Client form state
  const [cliConf, setCliConf] = useState('');
  const [cliName, setCliName] = useState('');
  const [cliMtu, setCliMtu] = useState('0');
  const [cliKeepalive, setCliKeepalive] = useState('25');
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const loadStatus = useCallback(async (syncForms = false) => {
    try {
      const d = await apiFetch<WgStatus>('/api/wireguard/status');
      setStatus(d);
      if (syncForms || !srvSynced.current) {
        setSrvPort(String(d.server.listen_port || 51820));
        setSrvAddr4(d.server.address_v4 || '10.66.66.1/24');
        setSrvAddr6(d.server.address_v6 || '');
        setSrvDns(d.server.dns || '1.1.1.1, 8.8.8.8');
        setSrvMtu(String(d.server.mtu || 0));
        setSrvEndpoint(d.server.endpoint || '');
        setSrvAllowPanel(!!d.server.allow_panel_access);
        setCliName(d.client.name || '');
        setCliMtu(String(d.client.mtu || 0));
        setCliKeepalive(String(d.client.persistent_keepalive || 25));
        srvSynced.current = true;
      }
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  }, [notify]);

  useEffect(() => {
    loadStatus(false);
    const id = window.setInterval(() => loadStatus(false), 5000);
    return () => window.clearInterval(id);
  }, [loadStatus]);

  useEffect(() => {
    const onSync = (ev: Event) => {
      const reason = String((ev as CustomEvent).detail || '');
      if (!reason || reason.includes('wireguard') || reason.includes('boot')) {
        void loadStatus(false);
      }
    };
    window.addEventListener('nx:state_sync', onSync);
    return () => window.removeEventListener('nx:state_sync', onSync);
  }, [loadStatus]);

  const openPairingModal = async (peerId: string, name: string, confText?: string, filename?: string) => {
    try {
      let conf = confText || '';
      let fname = filename || `wg-${name.toLowerCase().replace(/[^a-z0-9_-]+/g, '-')}.conf`;
      if (!conf) {
        const exp = await apiFetch<{ conf: string; filename: string; name: string }>(`/api/wireguard/server/peers/${peerId}/export`);
        conf = exp.conf;
        fname = exp.filename;
      }
      const qrDataUrl = await QRCode.toDataURL(conf, { width: 260, margin: 2, errorCorrectionLevel: 'M' });
      setExportModal({ peerId, name, filename: fname, conf, qrDataUrl });
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const saveServerConfig = async (enabledOverride?: boolean) => {
    setBusy(true);
    try {
      const payload = {
        enabled: enabledOverride ?? status?.server.enabled ?? false,
        listen_port: parseInt(srvPort, 10) || 51820,
        address_v4: srvAddr4.trim(),
        address_v6: srvAddr6.trim(),
        dns: srvDns.trim(),
        mtu: parseInt(srvMtu, 10) || 0,
        endpoint: srvEndpoint.trim(),
        allow_panel_access: srvAllowPanel,
      };
      const st = await apiFetch<WgStatus>('/api/wireguard/server/config', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      setStatus(st);
      notify(t('wg.serverSaved'), 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const createPeer = async () => {
    setBusy(true);
    try {
      const r = await apiFetch<{ peer_id: string; conf: string; status: WgStatus }>('/api/wireguard/server/peers', {
        method: 'POST',
        body: JSON.stringify({
          name: peerName.trim() || `Peer ${(status?.server.peers.length || 0) + 1}`,
          access_mode: peerMode,
          use_psk: peerPsk,
          allow_panel_access: peerAllowPanel,
        }),
      });
      setStatus(r.status);
      const createdName = peerName.trim() || `Peer ${r.status.server.peers.length}`;
      setAddPeerOpen(false);
      setPeerName('');
      notify(t('wg.peerCreated'), 'success');
      if (r.conf) {
        await openPairingModal(r.peer_id, createdName, r.conf);
      }
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const togglePeer = async (peer: WgPeer, enabled: boolean) => {
    setBusy(true);
    try {
      const st = await apiFetch<WgStatus>(`/api/wireguard/server/peers/${peer.id}`, {
        method: 'PUT',
        body: JSON.stringify({ enabled }),
      });
      setStatus(st);
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const togglePeerPanelAccess = async (peer: WgPeer, allow: boolean) => {
    setBusy(true);
    try {
      const st = await apiFetch<WgStatus>(`/api/wireguard/server/peers/${peer.id}`, {
        method: 'PUT',
        body: JSON.stringify({ allow_panel_access: allow }),
      });
      setStatus(st);
      notify(allow ? t('wg.peerPanelAllowed', { name: peer.name }) : t('wg.peerPanelBlocked', { name: peer.name }), 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const deletePeer = async (peer: WgPeer) => {
    setBusy(true);
    try {
      const st = await apiFetch<WgStatus>(`/api/wireguard/server/peers/${peer.id}`, { method: 'DELETE' });
      setStatus(st);
      notify(t('wg.peerDeleted'), 'info');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const wipePeerKey = async (peerId: string) => {
    setBusy(true);
    try {
      const st = await apiFetch<WgStatus>(`/api/wireguard/server/peers/${peerId}/wipe-key`, { method: 'POST' });
      setStatus(st);
      setExportModal(null);
      notify(t('wg.privKeyWiped'), 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const saveClientConfig = async (enabled: boolean) => {
    setBusy(true);
    try {
      const body: Record<string, unknown> = {
        enabled,
        name: cliName.trim(),
        mtu: parseInt(cliMtu, 10) || 0,
        persistent_keepalive: parseInt(cliKeepalive, 10) || 25,
      };
      if (cliConf.trim()) body.conf = cliConf.trim();
      const st = await apiFetch<WgStatus>('/api/wireguard/client/config', {
        method: 'POST',
        body: JSON.stringify(body),
      });
      setStatus(st);
      setCliConf('');
      notify(enabled ? t('wg.clientConnected') : t('wg.clientDisconnected'), 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const deleteClient = async () => {
    setBusy(true);
    try {
      const st = await apiFetch<WgStatus>('/api/wireguard/client/config', { method: 'DELETE' });
      setStatus(st);
      setCliConf('');
      notify(t('wg.clientRemoved'), 'info');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const toggleBoot = async (enabled: boolean) => {
    setBusy(true);
    try {
      const st = await apiFetch<WgStatus>('/api/wireguard/boot-reapply', {
        method: 'POST',
        body: JSON.stringify({ enabled }),
      });
      setStatus(st);
      notify(enabled ? t('wg.bootOn') : t('wg.bootOff'), 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const copyText = async (txt: string, label: string) => {
    try {
      if (navigator.clipboard && window.isSecureContext) {
        await navigator.clipboard.writeText(txt);
      } else {
        const ta = document.createElement('textarea');
        ta.value = txt;
        ta.style.position = 'fixed';
        ta.style.opacity = '0';
        document.body.appendChild(ta);
        ta.select();
        document.execCommand('copy');
        document.body.removeChild(ta);
      }
      notify(label, 'success');
    } catch {
      notify(t('wg.copyFailed'), 'error');
    }
  };

  const sanitizeWgFilename = (filename: string) => {
    const base = filename
      .replace(/\.conf$/i, '')
      .toLowerCase()
      .replace(/\s+/g, '-')
      .replace(/[^a-z0-9_.-]/g, '')
      .replace(/^[-_.]+|[-_.]+$/g, '');
    const stem = (base || 'nx-wg').slice(0, 15).replace(/[-_.]+$/g, '') || 'nx-wg';
    return `${stem}.conf`;
  };

  const downloadConf = (filename: string, conf: string) => {
    const safeName = sanitizeWgFilename(filename);
    const blob = new Blob([conf], { type: 'text/plain;charset=utf-8' });
    const url = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = url;
    a.download = safeName;
    document.body.appendChild(a);
    a.click();
    document.body.removeChild(a);
    URL.revokeObjectURL(url);
    notify(t('wg.downloadedHint', { file: safeName }), 'info');
  };

  const canShareConfFile = (() => {
    if (typeof navigator === 'undefined' || typeof File === 'undefined' || typeof navigator.share !== 'function') {
      return false;
    }
    try {
      const probe = new File(['[Interface]\n'], 'nx-wg.conf', { type: 'text/plain' });
      return typeof navigator.canShare === 'function' ? navigator.canShare({ files: [probe] }) : false;
    } catch {
      return false;
    }
  })();

  const shareConfFile = async (filename: string, conf: string) => {
    const safeName = sanitizeWgFilename(filename);
    try {
      const file = new File([conf], safeName, { type: 'text/plain' });
      await navigator.share({ files: [file], title: safeName });
    } catch (e) {
      if ((e as DOMException)?.name !== 'AbortError') {
        downloadConf(safeName, conf);
      }
    }
  };

  const wan = status?.wan;
  const wanBadgeLabel =
    wan?.type === 'public_ipv4'
      ? t('wg.wanPublicV4')
      : wan?.type === 'cgnat'
      ? t('wg.wanCgnat')
      : t('wg.wanOffline');
  const wanBadgeColor = wan?.type === 'public_ipv4' ? 'success' : wan?.type === 'cgnat' ? 'warning' : 'default';

  return (
    <Stack spacing={2}>
      {/* Unified Header */}
      <Card>
        <CardContent>
          <Stack direction={{ xs: 'column', md: 'row' }} justifyContent="space-between" alignItems={{ xs: 'flex-start', md: 'center' }} spacing={1.5}>
            <Stack spacing={0.75}>
              <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                <VpnKeyRoundedIcon color="primary" />
                <Typography variant="h6" fontWeight={700}>
                  WireGuard VPN
                </Typography>
                <Chip
                  size="small"
                  label={status?.active ? `${t('common.active')} · ${status.active_mode.toUpperCase()}` : t('wg.stopped')}
                  color={status?.active ? 'success' : 'default'}
                />
                <Chip size="small" variant="outlined" label={wanBadgeLabel} color={wanBadgeColor} />
                {wan?.ipv6_direct && <Chip size="small" variant="outlined" color="info" label={t('wg.wanIpv6Direct')} />}
                {status?.active && status.mtu > 0 && (
                  <Chip size="small" variant="outlined" label={`MTU ${status.mtu}`} />
                )}
              </Stack>
              <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                {status?.engine || 'wireguard-go'} · {status?.iface || 'wg0'}
                {wan?.iface ? ` · WAN ${wan.iface}` : ''}
                {status?.active ? ` · RX ${formatBytes(status.total_rx_bytes)} / TX ${formatBytes(status.total_tx_bytes)}` : ''}
              </Typography>
            </Stack>

            <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
              <FormControlLabel
                control={
                  <Switch
                    size="small"
                    checked={!!status?.boot_reapply}
                    onChange={(e) => toggleBoot(e.target.checked)}
                    disabled={busy}
                  />
                }
                label={<Typography variant="caption">{t('wg.bootReapply')}</Typography>}
              />
              <Button
                size="small"
                variant="outlined"
                startIcon={<SpeedRoundedIcon />}
                onClick={() => setActiveTab('speedtest')}
              >
                Speedtest
              </Button>
              <IconButton size="small" onClick={() => loadStatus(true)} disabled={busy}>
                <RefreshRoundedIcon fontSize="small" />
              </IconButton>
            </Stack>
          </Stack>

          {status?.error && (
            <Alert severity="error" sx={{ mt: 1.5 }}>
              {status.error}
            </Alert>
          )}
        </CardContent>
      </Card>

      {/* Sub-tabs: Server | Client */}
      <Card>
        <Tabs value={subTab} onChange={(_, v) => setSubTab(v)} sx={{ px: 2, borderBottom: 1, borderColor: 'divider' }}>
          <Tab label={t('wg.tabServer')} />
          <Tab label={t('wg.tabClient')} />
        </Tabs>

        <CardContent>
          {subTab === 0 ? (
            <Stack spacing={2}>
              {wan?.type === 'cgnat' && (
                <Alert severity={wan.ipv6_direct ? 'info' : 'warning'}>
                  {wan.ipv6_direct ? t('wg.cgnatWithIpv6') : t('wg.cgnatNoIpv6')}
                </Alert>
              )}

              <Alert
                severity={status?.ddns?.domain ? (status.ddns.status === 'error' ? 'warning' : 'success') : 'info'}
                icon={<PublicRoundedIcon fontSize="inherit" />}
                action={
                  <Button size="small" color="inherit" onClick={() => setActiveTab('ddns')}>
                    {status?.ddns?.domain ? t('wg.manageDdns') : t('wg.configureDdns')}
                  </Button>
                }
              >
                {status?.ddns?.domain
                  ? t('wg.ddnsActiveBanner', {
                      domain: status.ddns.domain,
                      endpoint: status.effective_endpoint || status.ddns.domain,
                    })
                  : t('wg.ddnsMissingBanner')}
              </Alert>

              {(status?.peers_outdated_endpoint ?? 0) > 0 && (
                <Alert severity="warning">
                  {t('wg.peersOutdatedBanner', {
                    count: status?.peers_outdated_endpoint ?? 0,
                    endpoint: status?.effective_endpoint || '',
                  })}
                </Alert>
              )}

              <Grid container spacing={2}>
                <Grid size={{ xs: 12, lg: 5 }}>
                  <Card variant="outlined">
                    <CardHeader
                      title={t('wg.serverConfig')}
                      action={
                        <Button
                          size="small"
                          variant={status?.active && status.active_mode === 'server' ? 'outlined' : 'contained'}
                          color={status?.active && status.active_mode === 'server' ? 'error' : 'primary'}
                          startIcon={<PowerSettingsNewRoundedIcon />}
                          disabled={busy}
                          onClick={() => saveServerConfig(!(status?.active && status.active_mode === 'server'))}
                        >
                          {status?.active && status.active_mode === 'server' ? t('wg.stopServer') : t('wg.startServer')}
                        </Button>
                      }
                    />
                    <CardContent>
                      <Stack spacing={1.5}>
                        <Stack direction="row" spacing={1.5}>
                          <TextField
                            size="small"
                            label={t('wg.listenPort')}
                            value={srvPort}
                            onChange={(e) => setSrvPort(e.target.value.replace(/\D/g, ''))}
                            fullWidth
                          />
                          <TextField
                            size="small"
                            label={t('wg.mtuLabel')}
                            value={srvMtu}
                            onChange={(e) => setSrvMtu(e.target.value.replace(/\D/g, ''))}
                            helperText={`0 = auto (${wan?.suggested_mtu || 1360})`}
                            fullWidth
                          />
                        </Stack>
                        <TextField
                          size="small"
                          label={t('wg.endpointLabel')}
                          placeholder={
                            status?.ddns?.domain ||
                            (wan?.type === 'public_ipv4' ? wan.ipv4 : wan?.ipv6_direct ? wan.ipv6 : 'ddns.exemplo.com')
                          }
                          helperText={
                            !srvEndpoint.trim() && status?.ddns?.domain
                              ? t('wg.endpointUsingDdns', { domain: status.ddns.domain })
                              : undefined
                          }
                          value={srvEndpoint}
                          onChange={(e) => setSrvEndpoint(e.target.value)}
                          fullWidth
                        />
                        <Stack direction="row" spacing={1.5}>
                          <TextField
                            size="small"
                            label={t('wg.subnetV4')}
                            value={srvAddr4}
                            onChange={(e) => setSrvAddr4(e.target.value)}
                            fullWidth
                          />
                          <TextField
                            size="small"
                            label={t('wg.subnetV6')}
                            value={srvAddr6}
                            onChange={(e) => setSrvAddr6(e.target.value)}
                            fullWidth
                          />
                        </Stack>
                        <TextField
                          size="small"
                          label="DNS"
                          value={srvDns}
                          onChange={(e) => setSrvDns(e.target.value)}
                          fullWidth
                        />
                        <FormControlLabel
                          control={
                            <Switch
                              checked={srvAllowPanel}
                              onChange={(e) => setSrvAllowPanel(e.target.checked)}
                            />
                          }
                          label={
                            <Stack>
                              <Typography variant="body2">{t('wg.allowPanel')}</Typography>
                              <Typography variant="caption" color="text.secondary">
                                {t('wg.allowPanelHint')}
                              </Typography>
                            </Stack>
                          }
                        />
                        {status?.server.public_key && (
                          <Stack direction="row" alignItems="center" spacing={1}>
                            <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont, overflow: 'hidden', textOverflow: 'ellipsis' }}>
                              PubKey: {status.server.public_key}
                            </Typography>
                            <IconButton size="small" onClick={() => copyText(status.server.public_key, t('wg.copied'))}>
                              <ContentCopyRoundedIcon fontSize="inherit" />
                            </IconButton>
                          </Stack>
                        )}
                        <Button variant="contained" disabled={busy} onClick={() => saveServerConfig()}>
                          {t('common.save')}
                        </Button>
                      </Stack>
                    </CardContent>
                  </Card>
                </Grid>

                <Grid size={{ xs: 12, lg: 7 }}>
                  <Card variant="outlined" sx={{ height: '100%' }}>
                    <CardHeader
                      title={`${t('wg.peersTitle')} (${status?.server.peers.length || 0})`}
                      action={
                        <Button
                          size="small"
                          variant="contained"
                          startIcon={<AddRoundedIcon />}
                          disabled={busy}
                          onClick={() => {
                            setPeerAllowPanel(Boolean(status?.server.allow_panel_access));
                            setAddPeerOpen(true);
                          }}
                        >
                          {t('wg.addPeer')}
                        </Button>
                      }
                    />
                    <CardContent>
                      {!status?.server.peers.length ? (
                        <Typography variant="body2" color="text.secondary">
                          {t('wg.noPeers')}
                        </Typography>
                      ) : (
                        <Stack spacing={1.25} divider={<Divider />}>
                          {status.server.peers.map((p) => (
                            <Stack key={p.id} direction={{ xs: 'column', sm: 'row' }} justifyContent="space-between" alignItems={{ xs: 'flex-start', sm: 'center' }} spacing={1}>
                              <Stack spacing={0.25}>
                                <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
                                  <Typography variant="subtitle2" fontWeight={600}>
                                    {p.name}
                                  </Typography>
                                  <Chip
                                    size="small"
                                    label={p.online ? 'Online' : t('wg.idle')}
                                    color={p.online ? 'success' : 'default'}
                                  />
                                  <Chip
                                    size="small"
                                    variant="outlined"
                                    label={p.access_mode === 'full' ? t('wg.modeFull') : t('wg.modeSplit')}
                                  />
                                  <Tooltip
                                    title={
                                      status?.server.allow_panel_access
                                        ? p.allow_panel_access
                                          ? t('wg.peerPanelToggleRevoke')
                                          : t('wg.peerPanelToggleGrant')
                                        : t('wg.peerPanelServerOffHint')
                                    }
                                  >
                                    <span>
                                      <Chip
                                        size="small"
                                        clickable={Boolean(status?.server.allow_panel_access && !busy)}
                                        disabled={busy || !status?.server.allow_panel_access}
                                        color={status?.server.allow_panel_access && p.allow_panel_access ? 'success' : 'default'}
                                        variant={status?.server.allow_panel_access && p.allow_panel_access ? 'filled' : 'outlined'}
                                        label={p.allow_panel_access ? t('wg.peerPanelOn') : t('wg.peerPanelOff')}
                                        onClick={() => {
                                          if (status?.server.allow_panel_access && !busy) {
                                            void togglePeerPanelAccess(p, !p.allow_panel_access);
                                          }
                                        }}
                                      />
                                    </span>
                                  </Tooltip>
                                  {p.privkey_wiped && (
                                    <Chip size="small" variant="outlined" icon={<ShieldRoundedIcon />} label={t('wg.keyWipedBadge')} />
                                  )}
                                  {p.endpoint_outdated && (
                                    <Chip
                                      size="small"
                                      color="warning"
                                      variant="outlined"
                                      clickable={!p.privkey_wiped && !busy}
                                      label={t('wg.peerReexportBadge')}
                                      onClick={() => {
                                        if (!p.privkey_wiped && !busy) {
                                          void openPairingModal(p.id, p.name);
                                        }
                                      }}
                                    />
                                  )}
                                </Stack>
                                <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                                  {p.address_v4} · RX {formatBytes(p.rx_bytes)} · TX {formatBytes(p.tx_bytes)} · HS {formatHandshake(p.last_handshake_sec)}
                                  {p.endpoint ? ` · ${p.endpoint}` : ''}
                                </Typography>
                              </Stack>

                              <Stack direction="row" spacing={0.5} alignItems="center">
                                <Tooltip title={p.privkey_wiped ? t('wg.keyWipedHint') : t('wg.showQrConf')}>
                                  <span>
                                    <IconButton
                                      size="small"
                                      disabled={busy || p.privkey_wiped}
                                      onClick={() => openPairingModal(p.id, p.name)}
                                    >
                                      <QrCode2RoundedIcon fontSize="small" />
                                    </IconButton>
                                  </span>
                                </Tooltip>
                                <Switch
                                  size="small"
                                  checked={p.enabled}
                                  disabled={busy}
                                  onChange={(e) => togglePeer(p, e.target.checked)}
                                />
                                <IconButton size="small" color="error" disabled={busy} onClick={() => deletePeer(p)}>
                                  <DeleteOutlineRoundedIcon fontSize="small" />
                                </IconButton>
                              </Stack>
                            </Stack>
                          ))}
                        </Stack>
                      )}
                    </CardContent>
                  </Card>
                </Grid>
              </Grid>
            </Stack>
          ) : (
            /* Client Sub-tab */
            <Grid container spacing={2}>
              <Grid size={{ xs: 12, lg: 6 }}>
                <Card variant="outlined">
                  <CardHeader
                    title={t('wg.clientImportTitle')}
                    action={
                      <>
                        <input
                          ref={fileInputRef}
                          type="file"
                          accept=".conf,.txt"
                          style={{ display: 'none' }}
                          onChange={(e) => {
                            const file = e.target.files?.[0];
                            if (!file) return;
                            const reader = new FileReader();
                            reader.onload = () => {
                              setCliConf(String(reader.result || ''));
                              if (!cliName) setCliName(file.name.replace(/\.conf$/i, ''));
                            };
                            reader.readAsText(file);
                            e.target.value = '';
                          }}
                        />
                        <Button size="small" variant="outlined" startIcon={<UploadFileRoundedIcon />} onClick={() => fileInputRef.current?.click()}>
                          {t('wg.loadFile')}
                        </Button>
                      </>
                    }
                  />
                  <CardContent>
                    <Stack spacing={1.5}>
                      <TextField
                        size="small"
                        label={t('wg.profileName')}
                        value={cliName}
                        onChange={(e) => setCliName(e.target.value)}
                        fullWidth
                      />
                      <TextField
                        multiline
                        minRows={7}
                        maxRows={14}
                        size="small"
                        label={t('wg.pasteConfLabel')}
                        placeholder={'[Interface]\nPrivateKey = ...\nAddress = 10.66.66.2/32\n\n[Peer]\nPublicKey = ...\nEndpoint = vpn.exemplo.com:51820\nAllowedIPs = 0.0.0.0/0'}
                        value={cliConf}
                        onChange={(e) => setCliConf(e.target.value)}
                        slotProps={{ htmlInput: { style: { fontFamily: theme.m3.monoFont, fontSize: 12 } } }}
                        fullWidth
                      />
                      <Stack direction="row" spacing={1.5}>
                        <TextField
                          size="small"
                          label={t('wg.mtuLabel')}
                          value={cliMtu}
                          onChange={(e) => setCliMtu(e.target.value.replace(/\D/g, ''))}
                          helperText={`0 = auto (${wan?.suggested_mtu || 1360})`}
                          fullWidth
                        />
                        <TextField
                          size="small"
                          label="Keepalive (s)"
                          value={cliKeepalive}
                          onChange={(e) => setCliKeepalive(e.target.value.replace(/\D/g, ''))}
                          fullWidth
                        />
                      </Stack>
                      <Stack direction="row" spacing={1}>
                        <Button
                          variant="contained"
                          disabled={busy || (!cliConf.trim() && !status?.client.configured)}
                          onClick={() => saveClientConfig(true)}
                          fullWidth
                        >
                          {t('wg.connectClient')}
                        </Button>
                        {status?.active && status.active_mode === 'client' && (
                          <Button variant="outlined" color="error" disabled={busy} onClick={() => saveClientConfig(false)}>
                            {t('wg.disconnectClient')}
                          </Button>
                        )}
                      </Stack>
                    </Stack>
                  </CardContent>
                </Card>
              </Grid>

              <Grid size={{ xs: 12, lg: 6 }}>
                <Card variant="outlined" sx={{ height: '100%' }}>
                  <CardHeader
                    title={t('wg.clientStatusTitle')}
                    action={
                      status?.client.configured && (
                        <Button size="small" color="error" variant="outlined" disabled={busy} onClick={deleteClient}>
                          {t('wg.removeClient')}
                        </Button>
                      )
                    }
                  />
                  <CardContent>
                    {!status?.client.configured ? (
                      <Typography variant="body2" color="text.secondary">
                        {t('wg.noClientProfile')}
                      </Typography>
                    ) : (
                      <Stack spacing={1} sx={{ fontFamily: theme.m3.monoFont, fontSize: 13 }}>
                        <Stack direction="row" spacing={1} alignItems="center">
                          <Chip
                            size="small"
                            label={status.client.online ? 'Handshake OK' : status.active && status.active_mode === 'client' ? t('wg.waitingHandshake') : t('wg.stopped')}
                            color={status.client.online ? 'success' : status.active && status.active_mode === 'client' ? 'warning' : 'default'}
                          />
                          {status.client.name && <Typography variant="subtitle2">{status.client.name}</Typography>}
                        </Stack>
                        <Typography variant="caption">Endpoint: {status.client.endpoint}</Typography>
                        <Typography variant="caption">Address: {status.client.address_v4}{status.client.address_v6 ? `, ${status.client.address_v6}` : ''}</Typography>
                        <Typography variant="caption">AllowedIPs: {status.client.allowed_ips}</Typography>
                        <Typography variant="caption">Keepalive: {status.client.persistent_keepalive}s</Typography>
                        <Typography variant="caption">
                          RX: {formatBytes(status.client.rx_bytes)} · TX: {formatBytes(status.client.tx_bytes)} · HS: {formatHandshake(status.client.last_handshake_sec)}
                        </Typography>
                      </Stack>
                    )}
                  </CardContent>
                </Card>
              </Grid>
            </Grid>
          )}
        </CardContent>
      </Card>

      {/* Add Peer Dialog */}
      <Dialog open={addPeerOpen} onClose={() => setAddPeerOpen(false)} maxWidth="xs" fullWidth>
        <DialogTitle>{t('wg.addPeer')}</DialogTitle>
        <DialogContent>
          <Stack spacing={2} sx={{ mt: 1 }}>
            <TextField
              size="small"
              label={t('wg.peerNameLabel')}
              placeholder="Celular / Notebook"
              value={peerName}
              onChange={(e) => setPeerName(e.target.value)}
              fullWidth
            />
            <FormControl size="small" fullWidth>
              <InputLabel>{t('wg.accessModeLabel')}</InputLabel>
              <Select
                label={t('wg.accessModeLabel')}
                value={peerMode}
                onChange={(e) => setPeerMode(e.target.value as 'split' | 'full')}
              >
                <MenuItem value="split">{t('wg.modeSplitDesc')}</MenuItem>
                <MenuItem value="full">{t('wg.modeFullDesc')}</MenuItem>
              </Select>
            </FormControl>
            <FormControlLabel
              control={<Switch checked={peerPsk} onChange={(e) => setPeerPsk(e.target.checked)} />}
              label={t('wg.usePsk')}
            />
            <FormControlLabel
              control={
                <Switch
                  checked={peerAllowPanel}
                  disabled={!status?.server.allow_panel_access}
                  onChange={(e) => setPeerAllowPanel(e.target.checked)}
                />
              }
              label={t('wg.peerPanelLabel')}
            />
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setAddPeerOpen(false)}>{t('common.cancel')}</Button>
          <Button variant="contained" disabled={busy} onClick={createPeer}>
            {t('wg.createPeer')}
          </Button>
        </DialogActions>
      </Dialog>

      {/* Pairing / Export Dialog (Local QR + .conf + Wipe Key) */}
      <Dialog open={!!exportModal} onClose={() => setExportModal(null)} maxWidth="sm" fullWidth>
        <DialogTitle>{exportModal?.name} · WireGuard</DialogTitle>
        <DialogContent>
          {exportModal && (
            <Stack spacing={2} alignItems="center" sx={{ mt: 1 }}>
              {exportModal.qrDataUrl && (
                <Box
                  component="img"
                  src={exportModal.qrDataUrl}
                  alt="WireGuard QR Code"
                  sx={{ width: 240, height: 240, borderRadius: 2, bgcolor: '#fff', p: 1 }}
                />
              )}
              <TextField
                multiline
                minRows={8}
                maxRows={14}
                fullWidth
                value={exportModal.conf}
                slotProps={{ input: { readOnly: true }, htmlInput: { style: { fontFamily: theme.m3.monoFont, fontSize: 12 } } }}
              />
              <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap justifyContent="center">
                {canShareConfFile && (
                  <Button
                    variant="contained"
                    startIcon={<IosShareRoundedIcon />}
                    onClick={() => void shareConfFile(exportModal.filename, exportModal.conf)}
                  >
                    {t('wg.shareToWireguard')}
                  </Button>
                )}
                <Button
                  variant={canShareConfFile ? 'outlined' : 'contained'}
                  startIcon={<DownloadRoundedIcon />}
                  onClick={() => downloadConf(exportModal.filename, exportModal.conf)}
                >
                  {t('wg.downloadConf')}
                </Button>
                <Button variant="outlined" startIcon={<ContentCopyRoundedIcon />} onClick={() => copyText(exportModal.conf, t('wg.copied'))}>
                  {t('wg.copyConf')}
                </Button>
                <Button
                  variant="outlined"
                  color="warning"
                  startIcon={<DeleteForeverRoundedIcon />}
                  disabled={busy}
                  onClick={() => wipePeerKey(exportModal.peerId)}
                >
                  {t('wg.wipePrivateKey')}
                </Button>
              </Stack>
              <Typography variant="caption" color="text.secondary" textAlign="center">
                {t('wg.importHint')}
              </Typography>
            </Stack>
          )}
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setExportModal(null)}>{t('common.close')}</Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
};
