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
import EditRoundedIcon from '@mui/icons-material/EditRounded';
import CloudSyncRoundedIcon from '@mui/icons-material/CloudSyncRounded';
import QRCode from 'qrcode';
import { useTranslation } from 'react-i18next';
import { apiFetch } from '../api/client';
import { useApp } from '../context/AppContext';
import { HelpBadge, HelpLabel, HelpTip } from '../components/HelpTip';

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

interface WgClientProfile {
  id: string;
  name: string;
  active: boolean;
  selected: boolean;
  online: boolean;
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
  ipv4_only: boolean;
  block_ipv6_leak: boolean;
  force_tunnel_dns: boolean;
  kill_switch: boolean;
  require_tunnel_internet?: boolean;
  rx_bytes: number;
  tx_bytes: number;
  last_handshake_sec: number;
  created_at: number;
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
  active_client_id?: string;
  client_profiles?: WgClientProfile[];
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
    require_tunnel_internet?: boolean;
    tunnel_health?: 'disabled' | 'probing' | 'ok' | 'fallback' | string;
    tunnel_routing_active?: boolean;
    tunnel_health_failures?: number;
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

  // Client Profile Add/Edit Dialog state
  const [cliDialogOpen, setCliDialogOpen] = useState(false);
  const [cliEditId, setCliEditId] = useState<string | null>(null);
  const [cliConf, setCliConf] = useState('');
  const [cliName, setCliName] = useState('');
  const [cliMtu, setCliMtu] = useState('0');
  const [cliKeepalive, setCliKeepalive] = useState('25');
  const [cliBlockV6, setCliBlockV6] = useState(true);
  const [cliForceDns, setCliForceDns] = useState(true);
  const [cliKillSwitch, setCliKillSwitch] = useState(false);
  const [cliRequireInternet, setCliRequireInternet] = useState(false);

  // Cloudflare WARP pairing dialog state
  const [warpOpen, setWarpOpen] = useState(false);
  const [warpName, setWarpName] = useState('');
  const [warpLicense, setWarpLicense] = useState('');
  const [warpMtu, setWarpMtu] = useState('1280');
  const [warpEndpointMode, setWarpEndpointMode] = useState<'auto' | 'ipv6' | 'ipv4' | 'host'>('auto');
  const [warpIpv4Only, setWarpIpv4Only] = useState(false);
  const [warpConnect, setWarpConnect] = useState(true);
  const [warpBoot, setWarpBoot] = useState(false);
  const [warpResult, setWarpResult] = useState<{
    conf: string;
    profile_name: string;
    endpoint: string;
    mtu: number;
    account_type: string;
    license_warning?: string;
  } | null>(null);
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

  const openNewClientDialog = () => {
    setCliEditId(null);
    setCliName('');
    setCliConf('');
    setCliMtu('0');
    setCliKeepalive('25');
    setCliBlockV6(true);
    setCliForceDns(true);
    setCliKillSwitch(false);
    setCliRequireInternet(false);
    setCliDialogOpen(true);
  };

  const openEditClientDialog = (p: WgClientProfile) => {
    setCliEditId(p.id);
    setCliName(p.name || '');
    setCliConf('');
    setCliMtu(String(p.mtu || 0));
    setCliKeepalive(String(p.persistent_keepalive || 25));
    setCliBlockV6(p.block_ipv6_leak);
    setCliForceDns(p.force_tunnel_dns);
    setCliKillSwitch(p.kill_switch);
    setCliRequireInternet(Boolean(p.require_tunnel_internet));
    setCliDialogOpen(true);
  };

  const saveClientProfile = async (connectNow: boolean) => {
    setBusy(true);
    try {
      const body: Record<string, unknown> = {
        name: cliName.trim(),
        mtu: parseInt(cliMtu, 10) || 0,
        persistent_keepalive: parseInt(cliKeepalive, 10) || 25,
        block_ipv6_leak: cliBlockV6,
        force_tunnel_dns: cliForceDns,
        kill_switch: cliKillSwitch,
        require_tunnel_internet: cliRequireInternet,
      };
      if (cliConf.trim()) body.conf = cliConf.trim();
      if (!cliEditId) body.connect = connectNow;

      const st = cliEditId
        ? await apiFetch<WgStatus>(`/api/wireguard/client/profiles/${cliEditId}`, {
            method: 'PUT',
            body: JSON.stringify(body),
          })
        : await apiFetch<WgStatus>('/api/wireguard/client/profiles', {
            method: 'POST',
            body: JSON.stringify(body),
          });
      setStatus(st);
      setCliDialogOpen(false);
      setCliConf('');
      notify(connectNow ? t('wg.clientConnected') : t('wg.clientProfileSaved'), 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const connectClientProfile = async (p: WgClientProfile) => {
    setBusy(true);
    try {
      const st = await apiFetch<WgStatus>(`/api/wireguard/client/profiles/${p.id}/connect`, {
        method: 'POST',
      });
      setStatus(st);
      notify(t('wg.clientConnected'), 'success');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const disconnectClient = async () => {
    setBusy(true);
    try {
      const st = await apiFetch<WgStatus>('/api/wireguard/client/disconnect', { method: 'POST' });
      setStatus(st);
      notify(t('wg.clientDisconnected'), 'info');
    } catch (e) {
      notify((e as Error).message, 'error');
    } finally {
      setBusy(false);
    }
  };

  const deleteClientProfile = async (p: WgClientProfile) => {
    setBusy(true);
    try {
      const st = await apiFetch<WgStatus>(`/api/wireguard/client/profiles/${p.id}`, { method: 'DELETE' });
      setStatus(st);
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

  const enrollWarp = async () => {
    setBusy(true);
    try {
      const mtuNum = parseInt(warpMtu, 10) || 1280;
      const body: Record<string, unknown> = {
        name: warpName.trim(),
        license_key: warpLicense.trim(),
        mtu: mtuNum,
        endpoint_mode: warpEndpointMode,
        ipv4_only: warpIpv4Only,
        connect: warpConnect,
      };
      if (warpBoot) body.boot_reapply = true;
      const resp = await apiFetch<WgStatus & { warp?: { conf: string; profile_name: string; endpoint: string; mtu: number; account_type: string; license_warning?: string } }>(
        '/api/wireguard/client/warp',
        { method: 'POST', body: JSON.stringify(body) }
      );
      setStatus(resp);
      if (resp.warp) {
        setWarpResult(resp.warp);
        notify(t('wg.warpSuccess', { endpoint: resp.warp.endpoint, mtu: resp.warp.mtu }), 'success');
      }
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
        notify(label, 'success');
        return;
      }
      // Inside MUI Dialog, FocusTrap blocks focus on elements attached to document.body.
      // Attach the temporary textarea inside the topmost dialog (if any) and verify execCommand('copy').
      const dialogs = document.querySelectorAll('[role="dialog"]');
      const host: HTMLElement = (dialogs.length > 0 ? (dialogs[dialogs.length - 1] as HTMLElement) : null) || document.body;
      const ta = document.createElement('textarea');
      ta.value = txt;
      ta.setAttribute('readonly', '');
      ta.style.position = 'fixed';
      ta.style.top = '0';
      ta.style.left = '0';
      ta.style.width = '2em';
      ta.style.height = '2em';
      ta.style.opacity = '0';
      ta.style.fontSize = '16px';
      host.appendChild(ta);
      ta.focus({ preventScroll: true });
      ta.select();
      ta.setSelectionRange(0, txt.length);
      const ok = document.execCommand('copy');
      host.removeChild(ta);
      if (!ok) {
        throw new Error('execCommand returned false');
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
                label={<HelpLabel label={t('wg.bootReapply')} tip={t('tips.wgBoot')} variant="caption" />}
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

          {status?.active && !status?.boot_reapply && (
            <Alert severity="warning" sx={{ mt: 1.5 }}>
              {t('wg.bootOffWarning')}
            </Alert>
          )}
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
                            <HelpLabel
                              label={t('wg.allowPanel')}
                              subtitle={t('wg.allowPanelHint')}
                              tip={t('tips.wgAllowPanel')}
                            />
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
            /* Client Sub-tab (Multi-profile saved VPN list + Anti-Leak) */
            <Stack spacing={2}>
              <Alert severity="info" icon={<ShieldRoundedIcon fontSize="inherit" />}>
                {t('wg.clientAntiLeakHint')}
              </Alert>

              <Card variant="outlined">
                <CardHeader
                  title={`${t('wg.clientProfilesTitle')} (${status?.client_profiles?.length || 0})`}
                  subheader={t('wg.clientProfilesSubtitle')}
                  action={
                    <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                      {status?.active && status.active_mode === 'client' && (
                        <Button size="small" color="error" variant="outlined" disabled={busy} onClick={disconnectClient}>
                          {t('wg.disconnectClient')}
                        </Button>
                      )}
                      <Button
                        size="small"
                        variant="outlined"
                        startIcon={<CloudSyncRoundedIcon />}
                        disabled={busy}
                        onClick={() => {
                          setWarpResult(null);
                          setWarpBoot(Boolean(status?.boot_reapply));
                          setWarpOpen(true);
                        }}
                      >
                        {t('wg.warpBtn')}
                      </Button>
                      <Button
                        size="small"
                        variant="contained"
                        startIcon={<AddRoundedIcon />}
                        disabled={busy}
                        onClick={openNewClientDialog}
                      >
                        {t('wg.addClientProfile')}
                      </Button>
                    </Stack>
                  }
                />
                <CardContent>
                  {!status?.client_profiles?.length ? (
                    <Typography variant="body2" color="text.secondary">
                      {t('wg.noClientProfile')}
                    </Typography>
                  ) : (
                    <Stack spacing={1.5} divider={<Divider />}>
                      {status.client_profiles.map((cp) => (
                        <Stack
                          key={cp.id}
                          direction={{ xs: 'column', md: 'row' }}
                          justifyContent="space-between"
                          alignItems={{ xs: 'flex-start', md: 'center' }}
                          spacing={1.25}
                        >
                          <Stack spacing={0.5} sx={{ minWidth: 0, flex: 1 }}>
                            <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
                              <Typography variant="subtitle1" fontWeight={700}>
                                {cp.name}
                              </Typography>
                              <Chip
                                size="small"
                                label={
                                  cp.online
                                    ? 'Handshake OK'
                                    : cp.active
                                    ? t('wg.waitingHandshake')
                                    : t('wg.stopped')
                                }
                                color={cp.online ? 'success' : cp.active ? 'warning' : 'default'}
                              />
                              <Chip
                                size="small"
                                variant="outlined"
                                label={cp.ipv4_only ? 'IPv4-only' : 'Dual-stack'}
                              />
                              {cp.ipv4_only && cp.block_ipv6_leak && (
                                <Chip size="small" color="info" variant="outlined" label={t('wg.badgeAntiV6')} />
                              )}
                              {cp.force_tunnel_dns && cp.dns && (
                                <Chip size="small" color="info" variant="outlined" label={t('wg.badgeDnsVpn')} />
                              )}
                              {cp.kill_switch && (
                                <Chip size="small" color="warning" variant="outlined" label={t('wg.badgeKillSwitch')} />
                              )}
                              {cp.require_tunnel_internet && !cp.active && (
                                <Chip size="small" color="info" variant="outlined" label={t('wg.badgeTunnelHealth')} />
                              )}
                              {cp.active && cp.require_tunnel_internet && status?.client?.tunnel_health && status.client.tunnel_health !== 'disabled' && (
                                <Chip
                                  size="small"
                                  color={
                                    status.client.tunnel_health === 'ok'
                                      ? 'success'
                                      : status.client.tunnel_health === 'fallback'
                                        ? 'warning'
                                        : 'info'
                                  }
                                  label={
                                    status.client.tunnel_health === 'ok'
                                      ? t('wg.healthOk')
                                      : status.client.tunnel_health === 'fallback'
                                        ? t('wg.healthFallback')
                                        : t('wg.healthProbing')
                                  }
                                />
                              )}
                            </Stack>
                            <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                              {cp.endpoint} · {cp.address_v4}
                              {cp.address_v6 ? `, ${cp.address_v6}` : ''}
                              {cp.dns ? ` · DNS ${cp.dns}` : ''}
                            </Typography>
                            <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont }}>
                              AllowedIPs: {cp.allowed_ips}
                              {cp.active
                                ? ` · RX ${formatBytes(cp.rx_bytes)} · TX ${formatBytes(cp.tx_bytes)} · HS ${formatHandshake(cp.last_handshake_sec)}`
                                : ''}
                            </Typography>
                          </Stack>

                          <Stack direction="row" spacing={0.75} alignItems="center" flexWrap="wrap" useFlexGap>
                            {cp.active ? (
                              <Button
                                size="small"
                                variant="outlined"
                                color="error"
                                startIcon={<PowerSettingsNewRoundedIcon />}
                                disabled={busy}
                                onClick={disconnectClient}
                              >
                                {t('wg.disconnectClient')}
                              </Button>
                            ) : (
                              <Button
                                size="small"
                                variant="contained"
                                startIcon={<PowerSettingsNewRoundedIcon />}
                                disabled={busy}
                                onClick={() => connectClientProfile(cp)}
                              >
                                {t('wg.connectClient')}
                              </Button>
                            )}
                            <Tooltip title={t('common.edit')}>
                              <span>
                                <IconButton size="small" disabled={busy} onClick={() => openEditClientDialog(cp)}>
                                  <EditRoundedIcon fontSize="small" />
                                </IconButton>
                              </span>
                            </Tooltip>
                            <Tooltip title={t('common.delete')}>
                              <span>
                                <IconButton size="small" color="error" disabled={busy} onClick={() => deleteClientProfile(cp)}>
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
            </Stack>
          )}
        </CardContent>
      </Card>

      {/* Add / Edit Client Profile Dialog */}
      <Dialog open={cliDialogOpen} onClose={() => !busy && setCliDialogOpen(false)} maxWidth="sm" fullWidth>
        <DialogTitle>{cliEditId ? t('wg.editClientProfile') : t('wg.addClientProfile')}</DialogTitle>
        <DialogContent>
          <Stack spacing={1.75} sx={{ mt: 1 }}>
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
            <Stack direction="row" spacing={1} alignItems="center">
              <TextField
                size="small"
                label={t('wg.profileName')}
                placeholder="Proton BR / Mullvad / Casa"
                value={cliName}
                onChange={(e) => setCliName(e.target.value)}
                fullWidth
              />
              <Button size="small" variant="outlined" startIcon={<UploadFileRoundedIcon />} onClick={() => fileInputRef.current?.click()} sx={{ whiteSpace: 'nowrap' }}>
                {t('wg.loadFile')}
              </Button>
            </Stack>
            <TextField
              multiline
              minRows={6}
              maxRows={12}
              size="small"
              label={cliEditId ? t('wg.replaceConfOptional') : t('wg.pasteConfLabel')}
              placeholder={'[Interface]\nPrivateKey = ...\nAddress = 10.66.66.2/32\nDNS = 1.1.1.1\n\n[Peer]\nPublicKey = ...\nEndpoint = vpn.exemplo.com:51820\nAllowedIPs = 0.0.0.0/0'}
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
            <Divider />
            <FormControlLabel
              control={<Switch checked={cliBlockV6} onChange={(e) => setCliBlockV6(e.target.checked)} />}
              label={
                <HelpLabel
                  label={t('wg.blockIpv6LeakLabel')}
                  subtitle={t('wg.blockIpv6LeakHint')}
                  tip={t('tips.wgBlockIpv6Leak')}
                />
              }
            />
            <FormControlLabel
              control={<Switch checked={cliForceDns} onChange={(e) => setCliForceDns(e.target.checked)} />}
              label={
                <HelpLabel
                  label={t('wg.forceTunnelDnsLabel')}
                  subtitle={t('wg.forceTunnelDnsHint')}
                  tip={t('tips.wgForceTunnelDns')}
                />
              }
            />
            <FormControlLabel
              control={
                <Switch
                  checked={cliKillSwitch}
                  onChange={(e) => {
                    setCliKillSwitch(e.target.checked);
                    if (e.target.checked) setCliRequireInternet(false);
                  }}
                />
              }
              label={
                <HelpLabel
                  label={t('wg.killSwitchLabel')}
                  subtitle={t('wg.killSwitchHint')}
                  tip={t('tips.wgKillSwitch')}
                />
              }
            />
            <FormControlLabel
              control={
                <Switch
                  checked={cliRequireInternet}
                  onChange={(e) => {
                    setCliRequireInternet(e.target.checked);
                    if (e.target.checked) setCliKillSwitch(false);
                  }}
                />
              }
              label={
                <HelpLabel
                  label={t('wg.requireTunnelInternetLabel')}
                  subtitle={t('wg.requireTunnelInternetHint')}
                  tip={t('tips.wgRequireTunnelInternet')}
                />
              }
            />
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setCliDialogOpen(false)} disabled={busy}>{t('common.cancel')}</Button>
          {!cliEditId ? (
            <>
              <Button variant="outlined" disabled={busy || !cliConf.trim()} onClick={() => saveClientProfile(false)}>
                {t('common.save')}
              </Button>
              <Button variant="contained" disabled={busy || !cliConf.trim()} onClick={() => saveClientProfile(true)}>
                {t('wg.saveAndConnect')}
              </Button>
            </>
          ) : (
            <Button variant="contained" disabled={busy} onClick={() => saveClientProfile(false)}>
              {t('common.save')}
            </Button>
          )}
        </DialogActions>
      </Dialog>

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
              label={<HelpLabel label={t('wg.usePsk')} tip={t('tips.wgPeerPsk')} />}
            />
            <FormControlLabel
              control={
                <Switch
                  checked={peerAllowPanel}
                  disabled={!status?.server.allow_panel_access}
                  onChange={(e) => setPeerAllowPanel(e.target.checked)}
                />
              }
              label={<HelpLabel label={t('wg.peerPanelLabel')} tip={t('tips.wgPeerPanel')} />}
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

      {/* Cloudflare WARP Pairing Dialog */}
      <Dialog open={warpOpen} onClose={() => !busy && setWarpOpen(false)} maxWidth="sm" fullWidth>
        <DialogTitle>{warpResult ? t('wg.warpResultTitle') : t('wg.warpTitle')}</DialogTitle>
        <DialogContent>
          {warpResult ? (
            <Stack spacing={1.75} sx={{ mt: 1 }}>
              {warpResult.license_warning && <Alert severity="warning">{warpResult.license_warning}</Alert>}
              <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                <Chip size="small" color="success" label={warpResult.account_type.toUpperCase()} />
                <Chip size="small" variant="outlined" label={warpResult.endpoint} sx={{ fontFamily: theme.m3.monoFont }} />
                <Chip size="small" variant="outlined" label={`MTU ${warpResult.mtu}`} sx={{ fontFamily: theme.m3.monoFont }} />
              </Stack>
              <TextField
                multiline
                minRows={8}
                maxRows={14}
                fullWidth
                value={warpResult.conf}
                slotProps={{ input: { readOnly: true }, htmlInput: { style: { fontFamily: theme.m3.monoFont, fontSize: 12 } } }}
              />
              <Stack direction="row" spacing={1} flexWrap="wrap" useFlexGap>
                <Button
                  variant="outlined"
                  startIcon={<ContentCopyRoundedIcon />}
                  onClick={() => void copyText(warpResult.conf, t('wg.copied'))}
                >
                  {t('wg.copyConf')}
                </Button>
                <Button
                  variant="outlined"
                  startIcon={<DownloadRoundedIcon />}
                  onClick={() => downloadConf(warpResult.profile_name || 'warp', warpResult.conf)}
                >
                  {t('wg.downloadConf')}
                </Button>
              </Stack>
            </Stack>
          ) : (
            <Stack spacing={1.75} sx={{ mt: 1 }}>
              <Alert severity="info" variant="outlined">
                {t('wg.warpHint')}
              </Alert>
              <TextField
                size="small"
                label={t('wg.warpNameLabel')}
                placeholder="Cloudflare WARP"
                value={warpName}
                onChange={(e) => setWarpName(e.target.value)}
                fullWidth
              />
              <TextField
                size="small"
                label={t('wg.warpLicenseLabel')}
                placeholder="XXXXXXXX-XXXXXXXX-XXXXXXXX"
                helperText={t('wg.warpLicenseHint')}
                value={warpLicense}
                onChange={(e) => setWarpLicense(e.target.value)}
                fullWidth
              />
              <Stack direction={{ xs: 'column', sm: 'row' }} spacing={1.5}>
                <FormControl size="small" fullWidth>
                  <InputLabel>{t('wg.warpMtuLabel')}</InputLabel>
                  <Select
                    label={t('wg.warpMtuLabel')}
                    value={warpMtu}
                    onChange={(e) => setWarpMtu(String(e.target.value))}
                  >
                    <MenuItem value="1280">1280 (Máxima compatibilidade)</MenuItem>
                    <MenuItem value="1360">1360 (Celular balanceado)</MenuItem>
                    <MenuItem value="1420">1420 (Máximo throughput)</MenuItem>
                  </Select>
                </FormControl>
                <FormControl size="small" fullWidth>
                  <InputLabel>{t('wg.warpEndpointLabel')}</InputLabel>
                  <Select
                    label={t('wg.warpEndpointLabel')}
                    value={warpEndpointMode}
                    onChange={(e) => setWarpEndpointMode(e.target.value as 'auto' | 'ipv6' | 'ipv4' | 'host')}
                  >
                    <MenuItem value="auto">{t('wg.warpEndpointAuto')}</MenuItem>
                    <MenuItem value="ipv6">{t('wg.warpEndpointV6')}</MenuItem>
                    <MenuItem value="ipv4">{t('wg.warpEndpointV4')}</MenuItem>
                    <MenuItem value="host">{t('wg.warpEndpointHost')}</MenuItem>
                  </Select>
                </FormControl>
              </Stack>
              <FormControlLabel
                control={<Switch checked={warpIpv4Only} onChange={(e) => setWarpIpv4Only(e.target.checked)} />}
                label={t('wg.warpIpv4Only')}
              />
              <FormControlLabel
                control={<Switch checked={warpConnect} onChange={(e) => setWarpConnect(e.target.checked)} />}
                label={t('wg.warpConnectNow')}
              />
              <FormControlLabel
                control={<Switch checked={warpBoot} onChange={(e) => setWarpBoot(e.target.checked)} />}
                label={t('wg.warpBootReapply')}
              />
            </Stack>
          )}
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setWarpOpen(false)} disabled={busy}>
            {warpResult ? t('common.close') : t('common.cancel')}
          </Button>
          {!warpResult && (
            <Button variant="contained" disabled={busy} onClick={() => void enrollWarp()}>
              {busy ? t('wg.warpBusy') : t('wg.warpSubmit')}
            </Button>
          )}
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
