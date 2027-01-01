import React, { useMemo } from 'react';
import {
  Box,
  Chip,
  Collapse,
  Divider,
  IconButton,
  Paper,
  Slide,
  Stack,
  Tooltip,
  Typography,
  useTheme,
} from '@mui/material';
import CloseRoundedIcon from '@mui/icons-material/CloseRounded';
import ContentCopyRoundedIcon from '@mui/icons-material/ContentCopyRounded';
import ExpandLessRoundedIcon from '@mui/icons-material/ExpandLessRounded';
import ExpandMoreRoundedIcon from '@mui/icons-material/ExpandMoreRounded';
import OpenInNewRoundedIcon from '@mui/icons-material/OpenInNewRounded';
import LocationOnRoundedIcon from '@mui/icons-material/LocationOnRounded';
import BusinessRoundedIcon from '@mui/icons-material/BusinessRounded';
import { useTranslation } from 'react-i18next';
import {
  AnatelSiteRecord,
  entityColorHex,
  formatBandTag,
  formatBw,
  formatCarriersSummary,
  SEI_ACCENT_HEX,
  siteDisplayId,
} from './anatelMapUtils';

interface Props {
  open: boolean;
  sites: AnatelSiteRecord[];
  selectedStationId: number | null;
  selectedTech: string | null;
  collapsed: boolean;
  onSelectSite: (site: AnatelSiteRecord) => void;
  onSelectTech: (techCode: string) => void;
  onToggleCollapsed: () => void;
  onClose: () => void;
  onCopy: (msg: string) => void;
}

const TECH_PRIORITY = ['NR', 'LTE', 'WCDMA', 'GSM', 'CDMA'];

export function defaultTechForSite(site: AnatelSiteRecord): string | null {
  const techs = site.techs || [];
  if (!techs.length) return null;
  for (const p of TECH_PRIORITY) {
    if (techs.some((t) => t.tech === p)) return p;
  }
  return techs[0].tech;
}

export const AnatelSiteCard: React.FC<Props> = ({
  open,
  sites,
  selectedStationId,
  selectedTech,
  collapsed,
  onSelectSite,
  onSelectTech,
  onToggleCollapsed,
  onClose,
  onCopy,
}) => {
  const { t } = useTranslation();
  const theme = useTheme();

  const site = useMemo(
    () => sites.find((s) => s.station_id === selectedStationId) || sites[0] || null,
    [sites, selectedStationId],
  );

  const upgradedSet = useMemo(
    () => new Set((site?.sei_upgraded_bands || []).map((b) => b.toUpperCase())),
    [site?.sei_upgraded_bands],
  );

  if (!site) return null;

  const opColor = entityColorHex(site.entity);
  const displayId = siteDisplayId(site);
  const activeTechObj =
    (site.techs || []).find((tc) => tc.tech === selectedTech) || (site.techs || [])[0] || null;

  const copyText = (text: string, msg?: string) => {
    navigator.clipboard?.writeText(text).catch(() => {});
    onCopy(msg || t('anatel.copied'));
  };

  const openInMaps = () => {
    const q = encodeURIComponent(`${site.lat},${site.lon} (${site.entity} ${displayId})`);
    window.open(`https://www.google.com/maps/search/?api=1&query=${q}`, '_blank', 'noopener,noreferrer');
  };

  return (
    <Slide
      direction="up"
      in={open && Boolean(site)}
      mountOnEnter
      unmountOnExit
      timeout={{ enter: 260, exit: 190 }}
      easing={{ enter: 'cubic-bezier(0.22, 1, 0.36, 1)', exit: 'cubic-bezier(0.4, 0, 1, 1)' }}
    >
      <Paper
        elevation={6}
        onClick={(e) => e.stopPropagation()}
        sx={{
          position: 'absolute',
          left: 12,
          right: 12,
          bottom: 12,
          maxWidth: 520,
          zIndex: 10,
          borderRadius: 3,
          overflow: 'hidden',
          bgcolor: theme.palette.mode === 'dark' ? 'rgba(18, 22, 28, 0.94)' : 'rgba(255, 255, 255, 0.95)',
          backdropFilter: 'blur(14px)',
          border: `1px solid ${site.is_sei ? `${SEI_ACCENT_HEX}66` : theme.m3.outlineVariant}`,
          willChange: 'transform',
        }}
      >
      {/* Header */}
      <Stack
        direction="row"
        alignItems="center"
        spacing={1.25}
        onClick={onToggleCollapsed}
        sx={{ px: 1.75, py: 1.25, cursor: 'pointer', userSelect: 'none' }}
      >
        <Box sx={{ width: 12, height: 12, borderRadius: '50%', bgcolor: opColor, flexShrink: 0 }} />
        <Box sx={{ flex: 1, minWidth: 0 }}>
          <Stack direction="row" spacing={0.75} alignItems="center">
            <Typography variant="subtitle2" fontWeight={700} noWrap>
              {site.entity}
            </Typography>
            {site.is_sei && (
              <Chip
                size="small"
                label={site.sei_upgrade ? 'SEI Upgrade' : 'SEI'}
                sx={{
                  height: 20,
                  fontSize: 11,
                  fontWeight: 700,
                  bgcolor: `${SEI_ACCENT_HEX}26`,
                  color: SEI_ACCENT_HEX,
                  border: `1px solid ${SEI_ACCENT_HEX}99`,
                }}
              />
            )}
            {Boolean(site.has_massive_mimo) && (
              <Chip size="small" label="mMIMO" sx={{ height: 20, fontSize: 11 }} color="secondary" />
            )}
          </Stack>
          <Typography variant="caption" color="text.secondary" noWrap display="block">
            {displayId} · {site.city}/{site.uf}
          </Typography>
        </Box>
        <Tooltip title={t('anatel.openInMaps')}>
          <IconButton
            size="small"
            onClick={(e) => {
              e.stopPropagation();
              openInMaps();
            }}
          >
            <OpenInNewRoundedIcon fontSize="small" />
          </IconButton>
        </Tooltip>
        <IconButton size="small">
          {collapsed ? <ExpandLessRoundedIcon fontSize="small" /> : <ExpandMoreRoundedIcon fontSize="small" />}
        </IconButton>
        <IconButton
          size="small"
          onClick={(e) => {
            e.stopPropagation();
            onClose();
          }}
        >
          <CloseRoundedIcon fontSize="small" />
        </IconButton>
      </Stack>

      {/* Collapsed compact tech summary */}
      {collapsed && (site.techs || []).length > 0 && (
        <Box sx={{ px: 1.75, pb: 1.25 }}>
          <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
            {(site.techs || []).map((tc) => (
              <Chip
                key={tc.tech}
                size="small"
                label={tc.tech}
                color={activeTechObj?.tech === tc.tech ? 'primary' : 'default'}
                variant={activeTechObj?.tech === tc.tech ? 'filled' : 'outlined'}
                onClick={(e) => {
                  e.stopPropagation();
                  onSelectTech(tc.tech);
                }}
              />
            ))}
            {activeTechObj && (
              <Typography variant="caption" color="text.secondary" sx={{ alignSelf: 'center', ml: 0.5 }}>
                {activeTechObj.bands
                  .map((b) => formatBandTag(b.band, activeTechObj.tech))
                  .join(' · ')}
              </Typography>
            )}
          </Stack>
        </Box>
      )}

      {/* Expanded body */}
      <Collapse in={!collapsed}>
        <Divider />
        <Box sx={{ px: 1.75, py: 1.25, maxHeight: { xs: '42vh', sm: 330 }, overflowY: 'auto' }}>
          <Stack spacing={1.25}>
            {/* Multi-station disambiguation switcher */}
            {sites.length > 1 && (
              <Stack direction="row" spacing={0.75} sx={{ overflowX: 'auto', pb: 0.5 }}>
                {sites.map((s) => {
                  const active = s.station_id === site.station_id;
                  return (
                    <Chip
                      key={s.station_id}
                      size="small"
                      label={s.is_sei ? `${s.entity} (SEI)` : s.entity}
                      variant={active ? 'filled' : 'outlined'}
                      onClick={() => onSelectSite(s)}
                      avatar={
                        <Box
                          sx={{
                            width: '10px !important',
                            height: '10px !important',
                            borderRadius: '50%',
                            bgcolor: entityColorHex(s.entity),
                            ml: '6px !important',
                          }}
                        />
                      }
                    />
                  );
                })}
              </Stack>
            )}

            {/* SEI Notice Box */}
            {site.is_sei && (
              <Box
                onClick={() =>
                  site.sei_protocol && copyText(site.sei_protocol, t('anatel.seiCopied'))
                }
                sx={{
                  p: 1,
                  borderRadius: 2,
                  bgcolor: `${SEI_ACCENT_HEX}1A`,
                  border: `1px solid ${SEI_ACCENT_HEX}66`,
                  cursor: site.sei_protocol ? 'pointer' : 'default',
                }}
              >
                <Stack direction="row" justifyContent="space-between" alignItems="center">
                  <Typography variant="caption" fontWeight={700} sx={{ color: SEI_ACCENT_HEX }}>
                    {site.sei_upgrade
                      ? `SEI Upgrade${site.sei_protocol ? ` · ${site.sei_protocol}` : ''}`
                      : `SEI${site.sei_protocol ? ` · ${site.sei_protocol}` : ''}`}
                    {site.sei_date ? ` (${site.sei_date})` : ''}
                  </Typography>
                  {site.sei_protocol && <ContentCopyRoundedIcon sx={{ fontSize: 13, color: SEI_ACCENT_HEX }} />}
                </Stack>
                <Typography variant="caption" color="text.secondary" display="block">
                  {site.sei_upgrade ? t('anatel.seiUpgradeDesc') : t('anatel.seiPending')}
                </Typography>
              </Box>
            )}

            {/* Address & Coords */}
            <Stack spacing={0.5}>
              {site.address && (
                <Stack
                  direction="row"
                  spacing={0.75}
                  alignItems="center"
                  onClick={() => copyText(site.address || '')}
                  sx={{ cursor: 'pointer' }}
                >
                  <BusinessRoundedIcon sx={{ fontSize: 14, color: 'text.secondary' }} />
                  <Typography variant="caption" color="text.secondary" sx={{ flex: 1 }}>
                    {site.address}
                  </Typography>
                  <ContentCopyRoundedIcon sx={{ fontSize: 12, color: 'text.disabled' }} />
                </Stack>
              )}
              <Stack
                direction="row"
                spacing={0.75}
                alignItems="center"
                onClick={() => copyText(`${site.lat.toFixed(5)}, ${site.lon.toFixed(5)}`)}
                sx={{ cursor: 'pointer' }}
              >
                <LocationOnRoundedIcon sx={{ fontSize: 14, color: 'text.secondary' }} />
                <Typography variant="caption" sx={{ fontFamily: theme.m3.monoFont, flex: 1 }}>
                  {site.lat.toFixed(5)}, {site.lon.toFixed(5)}
                </Typography>
                <ContentCopyRoundedIcon sx={{ fontSize: 12, color: 'text.disabled' }} />
              </Stack>
            </Stack>

            {/* Technology Tabs */}
            {(site.techs || []).length > 0 && (
              <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
                {(site.techs || []).map((tc) => {
                  const active = activeTechObj?.tech === tc.tech;
                  return (
                    <Chip
                      key={tc.tech}
                      size="small"
                      label={`${tc.tech} (${tc.bands.length})`}
                      color={active ? 'primary' : 'default'}
                      variant={active ? 'filled' : 'outlined'}
                      onClick={() => onSelectTech(tc.tech)}
                    />
                  );
                })}
              </Stack>
            )}

            {/* Bands & Equipment */}
            {activeTechObj && (
              <Stack spacing={0.75}>
                {activeTechObj.bands.map((b, i) => {
                  const tag = formatBandTag(b.band, activeTechObj.tech);
                  const isUpgraded =
                    site.sei_upgrade &&
                    (upgradedSet.has(`${activeTechObj.tech.toUpperCase()}:${b.band.toUpperCase()}`) ||
                      upgradedSet.has(b.band.toUpperCase()) ||
                      upgradedSet.has(tag.toUpperCase()));
                  const totalBw = (b.carriers || []).reduce((acc, c) => acc + (c.bw_mhz || 0), 0);
                  return (
                    <Box
                      key={`${b.band}-${i}`}
                      sx={{
                        p: 1,
                        borderRadius: 2,
                        bgcolor: isUpgraded ? `${SEI_ACCENT_HEX}18` : theme.m3.surfaceContainer,
                        border: `1px solid ${isUpgraded ? `${SEI_ACCENT_HEX}88` : theme.m3.outlineVariant}`,
                      }}
                    >
                      <Stack direction="row" justifyContent="space-between" alignItems="center">
                        <Stack direction="row" spacing={0.75} alignItems="center">
                          <Typography variant="body2" fontWeight={700}>
                            {tag}
                          </Typography>
                          {b.nr_mode && (
                            <Chip size="small" label={b.nr_mode} sx={{ height: 18, fontSize: 10 }} />
                          )}
                          {isUpgraded && (
                            <Chip
                              size="small"
                              label="SEI"
                              sx={{
                                height: 18,
                                fontSize: 10,
                                bgcolor: `${SEI_ACCENT_HEX}30`,
                                color: SEI_ACCENT_HEX,
                              }}
                            />
                          )}
                        </Stack>
                        <Typography variant="caption" sx={{ fontFamily: theme.m3.monoFont }} fontWeight={600}>
                          {totalBw > 0 ? `${formatBw(totalBw)} (${formatCarriersSummary(b.carriers)})` : '—'}
                        </Typography>
                      </Stack>
                      <Stack direction="row" spacing={1.25} flexWrap="wrap" useFlexGap sx={{ mt: 0.4 }}>
                        {b.power_w != null && (
                          <Typography variant="caption" color="text.secondary">
                            {b.power_w} W
                          </Typography>
                        )}
                        {b.rru_info?.vendor && (
                          <Typography variant="caption" color="text.secondary">
                            {b.rru_info.vendor}
                            {b.rru_info.mimo ? ` · ${b.rru_info.mimo}` : ''}
                            {b.rru_info.massive ? ' · mMIMO' : ''}
                          </Typography>
                        )}
                        {b.date && (
                          <Typography variant="caption" color="text.secondary">
                            {b.date}
                          </Typography>
                        )}
                      </Stack>
                    </Box>
                  );
                })}

                {/* Sectors */}
                {(activeTechObj.sectors || []).length > 0 && (
                  <Box>
                    <Typography variant="caption" fontWeight={600} color="text.secondary" display="block" mb={0.5}>
                      Setores ({activeTechObj.sectors.length})
                    </Typography>
                    <Stack direction="row" spacing={0.5} flexWrap="wrap" useFlexGap>
                      {activeTechObj.sectors.map((sec, idx) => {
                        const parts = [
                          `${sec.azimuth}°`,
                          sec.beamwidth != null ? `BW ${sec.beamwidth}°` : '',
                          sec.height_m != null ? `H ${sec.height_m}m` : '',
                          sec.tilt != null ? `T ${sec.tilt}°` : '',
                          sec.gain_dbi != null ? `${sec.gain_dbi}dBi` : '',
                        ].filter(Boolean);
                        return (
                          <Chip
                            key={`${sec.azimuth}-${idx}`}
                            size="small"
                            variant="outlined"
                            label={parts.join(' · ')}
                            sx={{ fontFamily: theme.m3.monoFont, fontSize: 11, height: 22 }}
                          />
                        );
                      })}
                    </Stack>
                  </Box>
                )}
              </Stack>
            )}
          </Stack>
        </Box>
      </Collapse>
      </Paper>
    </Slide>
  );
};
