import React, { useCallback, useEffect, useRef, useState } from 'react';
import {
  Box,
  Button,
  Card,
  CardContent,
  CardHeader,
  Chip,
  FormControl,
  FormControlLabel,
  Grid2 as Grid,
  InputLabel,
  LinearProgress,
  MenuItem,
  Select,
  Stack,
  Switch,
  TextField,
  Typography,
  useTheme,
} from '@mui/material';
import SyncRoundedIcon from '@mui/icons-material/SyncRounded';
import MyLocationRoundedIcon from '@mui/icons-material/MyLocationRounded';
import FilterListRoundedIcon from '@mui/icons-material/FilterListRounded';
import L from 'leaflet';
import { useTranslation } from 'react-i18next';
import { apiFetch } from '../api/client';
import { CatalogAutocomplete } from '../components/CatalogAutocomplete';
import { HelpLabel, HelpTip } from '../components/HelpTip';
import { useApp } from '../context/AppContext';
import { AC_BANDS_FLT } from '../data/catalogs';
import { escHtml } from '../utils/format';

const OP_COLORS: Record<string, string> = {
  VIVO: '#9333ea',
  TELEFONICA: '#9333ea',
  CLARO: '#dc2626',
  TIM: '#2563eb',
  BRISANET: '#ea580c',
  ALGAR: '#16a34a',
  UNIFIQUE: '#0891b2',
  OI: '#eab308',
  SERCOMTEL: '#14b8a6',
  SURF: '#0284c7',
};

function opColor(entity: string): string {
  const u = (entity || '').toUpperCase();
  for (const [k, c] of Object.entries(OP_COLORS)) {
    if (u.includes(k)) return c;
  }
  return '#64748b';
}

function sectorPolygon(lat: number, lon: number, az: number, bw: number, r: number): [number, number][] {
  const pts: [number, number][] = [[lat, lon]];
  for (let a = az - bw / 2; a <= az + bw / 2; a += Math.max(5, bw / 8)) {
    const rad = (a * Math.PI) / 180;
    pts.push([lat + (r * Math.cos(rad)) / 111320, lon + (r * Math.sin(rad)) / (111320 * Math.cos((lat * Math.PI) / 180))]);
  }
  pts.push([lat, lon]);
  return pts;
}

export const AnatelPage: React.FC = () => {
  const { t } = useTranslation();
  const theme = useTheme();
  const {
    bootstrap,
    telemetry,
    antennaCoords,
    setAntennaCoords,
    anatelSearchOverride,
    setAnatelSearchOverride,
    notify,
  } = useApp();

  const [syncUf, setSyncUf] = useState('');
  const [totalSites, setTotalSites] = useState(bootstrap?.anatel?.total_sites ?? 0);
  const [ufCount, setUfCount] = useState(bootstrap?.anatel?.ufs?.length ?? 0);
  const [syncState, setSyncState] = useState(bootstrap?.anatel_sync || { running: false, phase: '', progress: 0 });

  const [fltOp, setFltOp] = useState('');
  const [fltTech, setFltTech] = useState('');
  const [fltBand, setFltBand] = useState('');
  const [fltSearch, setFltSearch] = useState('');
  const [fltMassive, setFltMassive] = useState(false);
  const [shownSitesCount, setShownSitesCount] = useState(0);

  const mapContainerRef = useRef<HTMLDivElement | null>(null);
  const mapRef = useRef<L.Map | null>(null);
  const sitesLayerRef = useRef<L.LayerGroup | null>(null);
  const sectorsLayerRef = useRef<L.LayerGroup | null>(null);
  const antennaMarkerRef = useRef<L.CircleMarker | null>(null);
  const syncTimerRef = useRef<number | null>(null);
  const moveDebounceRef = useRef<number | null>(null);
  const fetchAbortRef = useRef<AbortController | null>(null);
  const loadMapSitesRef = useRef<(overrideSearch?: string) => Promise<void>>(async () => {});

  useEffect(() => {
    if (bootstrap?.anatel) {
      setTotalSites(bootstrap.anatel.total_sites);
      setUfCount(bootstrap.anatel.ufs.length);
    }
    if (bootstrap?.anatel_sync) {
      setSyncState(bootstrap.anatel_sync);
    }
  }, [bootstrap]);

  const placeAntennaMarker = useCallback((lat: number, lon: number) => {
    if (!mapRef.current) return;
    if (antennaMarkerRef.current) mapRef.current.removeLayer(antennaMarkerRef.current);
    antennaMarkerRef.current = L.circleMarker([lat, lon], {
      radius: 9,
      color: '#ffffff',
      fillColor: '#16a34a',
      fillOpacity: 0.95,
      weight: 2,
    })
      .bindPopup(`<b>NX620v Antenna</b><br>${escHtml(lat)}, ${escHtml(lon)}`)
      .addTo(mapRef.current);
  }, []);

  const loadMapSites = useCallback(
    async (overrideSearch?: string) => {
      const map = mapRef.current;
      const sitesLayer = sitesLayerRef.current;
      const sectorsLayer = sectorsLayerRef.current;
      if (!map || !sitesLayer || !sectorsLayer) return;

      fetchAbortRef.current?.abort();
      const ctrl = new AbortController();
      fetchAbortRef.current = ctrl;

      const b = map.getBounds();
      const p = new URLSearchParams({
        south: b.getSouth().toFixed(5),
        north: b.getNorth().toFixed(5),
        west: b.getWest().toFixed(5),
        east: b.getEast().toFixed(5),
        limit: '700',
      });
      const searchVal = (overrideSearch !== undefined ? overrideSearch : fltSearch).trim();
      if (fltOp) p.set('operator', fltOp);
      if (fltTech) p.set('tech', fltTech);
      if (fltBand.trim()) p.set('band', fltBand.trim());
      if (searchVal) {
        ['south', 'north', 'west', 'east'].forEach((k) => p.delete(k));
        p.set('search', searchVal);
      }
      if (fltMassive) p.set('massive_mimo', 'true');

      try {
        const r = await apiFetch<{ sites: any[] }>(`/api/anatel/sites?${p.toString()}`, { signal: ctrl.signal });
        if (ctrl.signal.aborted) return;
        sitesLayer.clearLayers();
        sectorsLayer.clearLayers();
        const sitesList = r.sites || [];
        setShownSitesCount(sitesList.length);
        const bounds: [number, number][] = [];
        sitesList.forEach((s) => {
          const col = opColor(s.entity);
          const hb = (s.techs || [])
            .map((tc: any) => {
              const bandStr = (tc.bands || [])
                .map((x: any) => {
                  const vendor = x.rru_info?.vendor ? ` [${escHtml(x.rru_info.vendor)}${x.rru_info.mimo ? ' ' + escHtml(x.rru_info.mimo) : ''}]` : '';
                  const pw = x.power_w != null ? ` ${escHtml(x.power_w)}W` : '';
                  return `${escHtml(x.band)}${x.nr_mode ? `(${escHtml(x.nr_mode)})` : ''}${pw}${vendor}`;
                })
                .join(', ');
              return `<b>${escHtml(tc.tech)}</b>: ${bandStr}`;
            })
            .join('<br>');
          const m = L.circleMarker([s.lat, s.lon], {
            radius: s.has_massive_mimo ? 7 : 5,
            color: '#0f172a',
            fillColor: col,
            fillOpacity: 0.9,
            weight: 1.5,
          });
          m.bindPopup(
            `<b>${escHtml(s.entity)}</b> (#${escHtml(s.station_id)}) ${s.has_massive_mimo ? '[mMIMO]' : ''}` +
              `<br>${escHtml(s.city)}/${escHtml(s.uf)}` +
              `<br><small>${escHtml(s.address || '')}</small><br>${hb}`
          );
          m.on('click', () => {
            sectorsLayer.clearLayers();
            (s.techs || []).forEach((tc: any) =>
              (tc.sectors || []).forEach((sec: any) => {
                const metaParts = [
                  `${escHtml(tc.tech)} Az ${escHtml(sec.azimuth)}°`,
                  sec.height_m != null ? `H ${escHtml(sec.height_m)}m` : '',
                  sec.tilt != null ? `Tilt ${escHtml(sec.tilt)}°` : '',
                  sec.gain_dbi != null ? `${escHtml(sec.gain_dbi)} dBi` : '',
                  sec.power_w != null ? `${escHtml(sec.power_w)}W` : '',
                ].filter(Boolean);
                L.polygon(sectorPolygon(s.lat, s.lon, sec.azimuth, sec.beamwidth || 65, 900), {
                  color: col,
                  weight: 1,
                  fillOpacity: 0.18,
                })
                  .bindTooltip(metaParts.join(' · '))
                  .addTo(sectorsLayer);
              })
            );
          });
          m.addTo(sitesLayer);
          bounds.push([s.lat, s.lon]);
        });
        if (searchVal && bounds.length) {
          map.fitBounds(bounds.slice(0, 50), { maxZoom: 14 });
        }
      } catch (e) {
        if ((e as Error).name !== 'AbortError') {
          notify((e as Error).message, 'error');
        }
      }
    },
    [fltBand, fltMassive, fltOp, fltSearch, fltTech, notify]
  );

  loadMapSitesRef.current = loadMapSites;

  const pollSync = useCallback(() => {
    if (syncTimerRef.current) window.clearInterval(syncTimerRef.current);
    syncTimerRef.current = window.setInterval(async () => {
      try {
        const r = await apiFetch<any>('/api/anatel/status');
        setTotalSites(r.db.total_sites);
        setUfCount(r.db.ufs.length);
        setSyncState(r.sync);
        if (!r.sync.running) {
          if (syncTimerRef.current) {
            window.clearInterval(syncTimerRef.current);
            syncTimerRef.current = null;
          }
          if (!r.sync.error) loadMapSitesRef.current();
        }
      } catch {
        if (syncTimerRef.current) {
          window.clearInterval(syncTimerRef.current);
          syncTimerRef.current = null;
        }
      }
    }, 1200);
  }, []);

  // Retoma polling caso uma sincronização já esteja em andamento ao abrir a aba
  useEffect(() => {
    if (bootstrap?.anatel_sync?.running && !syncTimerRef.current) {
      pollSync();
    }
  }, [bootstrap?.anatel_sync?.running, pollSync]);

  // Initialize Leaflet map once
  useEffect(() => {
    if (!mapContainerRef.current || mapRef.current) return;
    const map = L.map(mapContainerRef.current).setView(antennaCoords || [-14.235, -51.925], antennaCoords ? 13 : 4);
    L.tileLayer('https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png', {
      maxZoom: 19,
      attribution: '&copy; OSM · Anatel',
    }).addTo(map);
    sectorsLayerRef.current = L.layerGroup().addTo(map);
    sitesLayerRef.current = L.layerGroup().addTo(map);
    mapRef.current = map;

    if (antennaCoords) placeAntennaMarker(antennaCoords[0], antennaCoords[1]);

    map.on('contextmenu', async (e: L.LeafletMouseEvent) => {
      const lat = e.latlng.lat.toFixed(6);
      const lon = e.latlng.lng.toFixed(6);
      const pair: [number, number] = [parseFloat(lat), parseFloat(lon)];
      setAntennaCoords(pair);
      placeAntennaMarker(pair[0], pair[1]);
      try {
        await apiFetch('/api/settings', { method: 'POST', body: JSON.stringify({ antenna_lat: lat, antenna_lon: lon }) });
        notify(`Antenna: ${lat}, ${lon}`, 'success');
      } catch (err) {
        notify((err as Error).message, 'error');
      }
    });

    map.on('moveend', () => {
      if (map.getZoom() >= 11) {
        if (moveDebounceRef.current) window.clearTimeout(moveDebounceRef.current);
        moveDebounceRef.current = window.setTimeout(() => {
          loadMapSitesRef.current();
        }, 350);
      }
    });

    setTimeout(() => map.invalidateSize(), 150);

    return () => {
      if (syncTimerRef.current) window.clearInterval(syncTimerRef.current);
      if (moveDebounceRef.current) window.clearTimeout(moveDebounceRef.current);
      fetchAbortRef.current?.abort();
      map.remove();
      mapRef.current = null;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);

  useEffect(() => {
    if (antennaCoords) placeAntennaMarker(antennaCoords[0], antennaCoords[1]);
  }, [antennaCoords, placeAntennaMarker]);

  useEffect(() => {
    if (anatelSearchOverride) {
      setFltSearch(anatelSearchOverride);
      loadMapSites(anatelSearchOverride);
      setAnatelSearchOverride('');
    }
  }, [anatelSearchOverride, loadMapSites, setAnatelSearchOverride]);

  const handleSync = async () => {
    try {
      await apiFetch('/api/anatel/sync', { method: 'POST', body: JSON.stringify({ ufs: syncUf ? [syncUf] : null }) });
      notify('Anatel sync started', 'info');
      pollSync();
    } catch (e) {
      notify((e as Error).message, 'error');
    }
  };

  const centerOnAntenna = () => {
    if (!antennaCoords || !mapRef.current) {
      notify(t('anatel.mapHint'), 'warning');
      return;
    }
    mapRef.current.setView(antennaCoords, 13);
    loadMapSites();
  };

  const towers = telemetry?.estimated_towers || [];

  return (
    <Stack spacing={2}>
      <Card>
        <CardHeader
          title={t('anatel.title')}
          action={
            <Stack direction="row" spacing={1} alignItems="center">
              {shownSitesCount >= 700 && (
                <Chip
                  size="small"
                  label="700+ (aproxime o zoom ou filtre)"
                  sx={{ bgcolor: theme.m3.warningContainer, color: theme.m3.onWarningContainer }}
                />
              )}
              <Chip
                size="small"
                label={`${totalSites.toLocaleString()} ERBs (${ufCount} UFs)`}
                sx={{ bgcolor: theme.m3.secondaryContainer, color: theme.m3.onSecondaryContainer }}
              />
            </Stack>
          }
        />
        <CardContent>
          <Stack direction={{ xs: 'column', md: 'row' }} spacing={1.5} alignItems={{ md: 'center' }} mb={2}>
            <FormControl size="small" sx={{ minWidth: 190 }}>
              <InputLabel>{t('anatel.syncUf')}</InputLabel>
              <Select label={t('anatel.syncUf')} value={syncUf} onChange={(e) => setSyncUf(e.target.value)}>
                <MenuItem value="">{t('anatel.allBrazil')}</MenuItem>
                {(bootstrap?.ufs || []).map((u) => (
                  <MenuItem key={u} value={u}>
                    {u}
                  </MenuItem>
                ))}
              </Select>
            </FormControl>
            <HelpTip tip={t('tips.anatelSync')}>
              <span>
                <Button variant="contained" startIcon={<SyncRoundedIcon />} onClick={handleSync} disabled={syncState.running}>
                  {t('anatel.sync')}
                </Button>
              </span>
            </HelpTip>
            {syncState.phase && (
              <Box sx={{ flex: 1, minWidth: 160 }}>
                <Typography variant="caption" color="text.secondary">
                  {syncState.error || `${syncState.phase} (${Math.round((syncState.progress || 0) * 100)}%)`}
                </Typography>
                {syncState.running && (
                  <LinearProgress variant="determinate" value={Math.round((syncState.progress || 0) * 100)} sx={{ mt: 0.5 }} />
                )}
              </Box>
            )}
          </Stack>

          <Grid container spacing={1.5} alignItems="center">
            <Grid size={{ xs: 6, sm: 3, md: 2 }}>
              <FormControl size="small" fullWidth>
                <InputLabel>{t('anatel.operator')}</InputLabel>
                <Select label={t('anatel.operator')} value={fltOp} onChange={(e) => setFltOp(e.target.value)}>
                  <MenuItem value="">{t('common.all')}</MenuItem>
                  <MenuItem value="VIVO">Vivo</MenuItem>
                  <MenuItem value="CLARO">Claro</MenuItem>
                  <MenuItem value="TIM">TIM</MenuItem>
                  <MenuItem value="BRISANET">Brisanet</MenuItem>
                  <MenuItem value="ALGAR">Algar</MenuItem>
                  <MenuItem value="UNIFIQUE">Unifique</MenuItem>
                  <MenuItem value="OI">Oi</MenuItem>
                  <MenuItem value="SERCOMTEL">Sercomtel</MenuItem>
                  <MenuItem value="SURF">Surf</MenuItem>
                </Select>
              </FormControl>
            </Grid>
            <Grid size={{ xs: 6, sm: 3, md: 2 }}>
              <FormControl size="small" fullWidth>
                <InputLabel>{t('anatel.tech')}</InputLabel>
                <Select label={t('anatel.tech')} value={fltTech} onChange={(e) => setFltTech(e.target.value)}>
                  <MenuItem value="">{t('common.all')}</MenuItem>
                  <MenuItem value="NR">5G NR</MenuItem>
                  <MenuItem value="LTE">4G LTE</MenuItem>
                  <MenuItem value="WCDMA">3G</MenuItem>
                  <MenuItem value="GSM">2G</MenuItem>
                </Select>
              </FormControl>
            </Grid>
            <Grid size={{ xs: 6, sm: 3, md: 2 }}>
              <CatalogAutocomplete
                label={t('anatel.band')}
                value={fltBand}
                onChange={(v) => setFltBand(v)}
                options={AC_BANDS_FLT}
              />
            </Grid>
            <Grid size={{ xs: 6, sm: 3, md: 2.5 }}>
              <TextField
                size="small"
                fullWidth
                label={t('anatel.search')}
                value={fltSearch}
                onChange={(e) => setFltSearch(e.target.value)}
                onKeyDown={(e) => e.key === 'Enter' && loadMapSites()}
              />
            </Grid>
            <Grid size={{ xs: 12, md: 3.5 }}>
              <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap" useFlexGap>
                <FormControlLabel
                  sx={{ m: 0 }}
                  control={<Switch size="small" checked={fltMassive} onChange={(e) => setFltMassive(e.target.checked)} />}
                  label={<HelpLabel variant="caption" label={t('anatel.massiveMimo')} tip={t('tips.anatelMassiveMimo')} />}
                />
                <Button size="small" variant="contained" startIcon={<FilterListRoundedIcon />} onClick={() => loadMapSites()}>
                  {t('anatel.filter')}
                </Button>
                <Button size="small" variant="outlined" startIcon={<MyLocationRoundedIcon />} onClick={centerOnAntenna}>
                  {t('anatel.myAntenna')}
                </Button>
              </Stack>
            </Grid>
          </Grid>
        </CardContent>
      </Card>

      <Grid container spacing={2}>
        <Grid size={{ xs: 12, lg: 8 }}>
          <Card>
            <CardContent sx={{ p: '12px !important' }}>
              <Box
                ref={mapContainerRef}
                sx={{ height: 520, borderRadius: 3, overflow: 'hidden', border: `1px solid ${theme.m3.outlineVariant}` }}
              />
              <Typography variant="caption" color="text.secondary" sx={{ display: 'block', mt: 1 }}>
                {t('anatel.mapHint')}
              </Typography>
            </CardContent>
          </Card>
        </Grid>

        <Grid size={{ xs: 12, lg: 4 }}>
          <Card sx={{ height: '100%' }}>
            <CardHeader title={t('anatel.estimated')} />
            <CardContent sx={{ maxHeight: 510, overflowY: 'auto' }}>
              {!towers.length ? (
                <Typography variant="body2" color="text.secondary">
                  {t('anatel.noTowers')}
                </Typography>
              ) : (
                <Stack spacing={1}>
                  {towers.map((tw, i) => (
                    <Box key={`${tw.station_id}-${i}`} sx={{ p: 1.25, borderRadius: 3, bgcolor: theme.m3.surfaceContainer }}>
                      <Stack direction="row" justifyContent="space-between" alignItems="center">
                        <Typography variant="body2" fontWeight={600}>
                          #{i + 1} {tw.entity}
                        </Typography>
                        <Stack direction="row" spacing={0.5}>
                          <Chip size="small" label={`${tw.distance_km} km`} />
                          <Chip size="small" variant="outlined" label={`${tw.bearing_from_user}°`} />
                        </Stack>
                      </Stack>
                      <Typography variant="caption" color="text.secondary" sx={{ fontFamily: theme.m3.monoFont, display: 'block', mt: 0.5 }}>
                        #{tw.station_id} · {tw.city}/{tw.uf} · {tw.bands_text}
                      </Typography>
                    </Box>
                  ))}
                </Stack>
              )}
            </CardContent>
          </Card>
        </Grid>
      </Grid>
    </Stack>
  );
};
