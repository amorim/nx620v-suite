import type { StyleSpecification } from 'maplibre-gl';

export type MapStyleMode = 'vector' | 'satellite' | 'osm';

export interface AnatelCarrier {
  center_mhz: number;
  bw_mhz: number;
  low_mhz: number;
  high_mhz: number;
  rx_mhz?: number | null;
  nr_mode?: string | null;
}

export interface AnatelRruInfo {
  vendor?: string;
  mimo?: string | null;
  massive?: boolean;
  names?: string[];
}

export interface AnatelBandInfo {
  band: string;
  power_w?: number | null;
  rru?: string | null;
  rru_info?: AnatelRruInfo | null;
  antenna?: string | null;
  date?: string | null;
  nr_mode?: string | null;
  carriers?: AnatelCarrier[];
}

export interface AnatelSector {
  azimuth: number;
  beamwidth?: number | null;
  height_m?: number | null;
  tilt?: number | null;
  gain_dbi?: number | null;
  power_w?: number | null;
  rru?: string | null;
  antenna?: string | null;
  bands?: string[];
}

export interface AnatelTechInfo {
  tech: string;
  bands: AnatelBandInfo[];
  sectors: AnatelSector[];
}

export interface AnatelSiteRecord {
  station_id: number;
  uf: string;
  entity: string;
  city: string;
  address?: string;
  lat: number;
  lon: number;
  tech_mask?: number;
  has_massive_mimo?: boolean | number;
  bands_text?: string;
  vendors_text?: string;
  techs?: AnatelTechInfo[];
  is_sei?: boolean;
  sei_upgrade?: boolean;
  sei_upgraded_bands?: string[];
  indicative_name?: string;
  sei_protocol?: string;
  sei_date?: string;
}

export interface AnatelClusterRecord {
  lat: number;
  lon: number;
  count: number;
  min_lat?: number;
  max_lat?: number;
  min_lon?: number;
  max_lon?: number;
  station_id?: number;
  entity?: string;
  is_sei?: boolean;
  sei_upgrade?: boolean;
}

export const SEI_ACCENT_HEX = '#F59E0B';
export const SEI_SYNTHETIC_ID_BASE = 9_000_000_000;
const METRES_PER_DEGREE = 111_195.0;
const MIN_SECTOR_PX = 38.0;
const MAX_SECTOR_PX = 95.0;
const MAX_SECTOR_METERS = 1_500.0;

/** Exact Efira Anatel operator color palette. */
export const ALL_PIN_COLORS = [
  '#7B2CBF', // Vivo
  '#E11D48', // Claro
  '#0066CC', // TIM
  '#16A34A', // Algar
  '#EA580C', // Brisanet
  '#0891B2', // Unifique
  '#D97706', // Sercomtel
  '#C026D3', // Iez! Telecom
  '#4F46E5', // Ligga
  '#CA8A04', // Oi
  '#0F766E', // Globo
  '#0D9488', // Other
];

export function entityColorHex(entity: string): string {
  const u = (entity || '').toUpperCase();
  if (u.includes('VIVO') || u.includes('TELEFONICA')) return '#7B2CBF';
  if (u.includes('CLARO') || u.includes('NEXTEL')) return '#E11D48';
  if (/\bTIM\b/.test(u)) return '#0066CC';
  if (u.includes('ALGAR') || u.includes('CTBC')) return '#16A34A';
  if (u.includes('BRISANET')) return '#EA580C';
  if (u.includes('UNIFIQUE')) return '#0891B2';
  if (u.includes('SERCOMTEL')) return '#D97706';
  if (u.includes('IEZ')) return '#C026D3';
  if (u.includes('LIGGA') || u.includes('COPEL')) return '#4F46E5';
  if (/\b(?:OI|TNL)\b/.test(u)) return '#CA8A04';
  if (u.includes('GLOBO')) return '#0F766E';
  return '#0D9488';
}

export function pinImageId(hex: string, isSei = false): string {
  const clean = hex.replace(/^#/, '').toLowerCase();
  return isSei ? `anatel-pin-sei-${clean}` : `anatel-pin-${clean}`;
}

export function siteDisplayId(site: {
  station_id: number;
  is_sei?: boolean;
  sei_upgrade?: boolean;
  indicative_name?: string;
  sei_protocol?: string;
}): string {
  if (site.is_sei && !site.sei_upgrade) {
    if (site.indicative_name?.trim()) return site.indicative_name.trim();
    if (site.sei_protocol?.trim()) return site.sei_protocol.trim();
    if (site.station_id >= SEI_SYNTHETIC_ID_BASE) return 'SEI';
  }
  return `#${site.station_id}`;
}

export function clusterColor(count: number): string {
  if (count >= 500) return '#DB2777';
  if (count >= 100) return '#7C3AED';
  if (count >= 25) return '#2563EB';
  return '#0284C7';
}

export function clusterRadius(count: number): number {
  if (count >= 2000) return 26;
  if (count >= 500) return 22;
  if (count >= 100) return 18;
  if (count >= 25) return 15;
  return 12;
}

export function abbreviateCount(n: number): string {
  if (n >= 10_000) return `${Math.floor(n / 1000)}K`;
  if (n >= 1000) return `${(n / 1000).toFixed(1)}K`;
  return String(n);
}

export function dotRadiusForZoom(zoom: number): number {
  if (zoom < 10.5) return 4.5;
  if (zoom < 12.0) return 5.5;
  if (zoom < 13.5) return 6.5;
  if (zoom < 15.0) return 8.0;
  return 8.5;
}

/**
 * Renders Efira's atomic composite tower pin bitmap (colored circle + crisp stroke + white cell-tower glyph).
 * Pending SEI pins carry a dashed amber border and upper-right indicator dot.
 */
export function renderCompositePinImageData(
  fillHex: string,
  strokeColor: string,
  sizePx = 64,
  isSei = false,
): ImageData {
  const canvas = document.createElement('canvas');
  canvas.width = sizePx;
  canvas.height = sizePx;
  const ctx = canvas.getContext('2d')!;
  const cx = sizePx / 2;
  const cy = sizePx / 2;
  const strokeW = sizePx * (isSei ? 0.1 : 0.08);
  const r = sizePx / 2 - strokeW / 2 - 1;

  // Fill operator dot
  ctx.beginPath();
  ctx.arc(cx, cy, r, 0, Math.PI * 2);
  ctx.fillStyle = fillHex;
  ctx.fill();

  // Outer stroke (dashed amber ring for SEI pending sites)
  if (isSei) {
    ctx.beginPath();
    ctx.arc(cx, cy, r, 0, Math.PI * 2);
    ctx.lineWidth = strokeW;
    ctx.strokeStyle = strokeColor;
    ctx.stroke();

    const dashLen = (2 * Math.PI * r) / 16;
    ctx.save();
    ctx.beginPath();
    ctx.arc(cx, cy, r, 0, Math.PI * 2);
    ctx.setLineDash([dashLen, dashLen * 0.65]);
    ctx.lineWidth = strokeW * 0.92;
    ctx.strokeStyle = SEI_ACCENT_HEX;
    ctx.stroke();
    ctx.restore();
  } else {
    ctx.beginPath();
    ctx.arc(cx, cy, r, 0, Math.PI * 2);
    ctx.lineWidth = strokeW;
    ctx.strokeStyle = strokeColor;
    ctx.stroke();
  }

  // Draw Efira's `ic_anatel_tower_glyph` (24x24 viewBox scaled inside ~62% of dot)
  const pad = sizePx * 0.19;
  const inner = sizePx - pad * 2;
  const scale = inner / 24;
  ctx.save();
  ctx.translate(pad, pad);
  ctx.scale(scale, scale);

  // Center antenna head
  ctx.fillStyle = '#FFFFFF';
  ctx.beginPath();
  ctx.arc(12, 10.95, 2.55, 0, Math.PI * 2);
  ctx.fill();

  // Tapered tower mast
  ctx.beginPath();
  ctx.moveTo(10.85, 12.2);
  ctx.lineTo(13.15, 12.2);
  ctx.lineTo(13.85, 19.4);
  ctx.lineTo(10.15, 19.4);
  ctx.closePath();
  ctx.fill();

  // Signal arcs (matching ic_anatel_tower_glyph.xml)
  ctx.strokeStyle = '#FFFFFF';
  ctx.lineCap = 'butt';
  const arcCenterY = 11.0;

  ctx.lineWidth = 1.55;
  ctx.beginPath();
  ctx.arc(12, arcCenterY, 5.2, Math.PI * 0.72, Math.PI * 1.28);
  ctx.stroke();
  ctx.beginPath();
  ctx.arc(12, arcCenterY, 5.2, -Math.PI * 0.28, Math.PI * 0.28);
  ctx.stroke();

  ctx.lineWidth = 1.65;
  ctx.beginPath();
  ctx.arc(12, arcCenterY, 8.1, Math.PI * 0.74, Math.PI * 1.26);
  ctx.stroke();
  ctx.beginPath();
  ctx.arc(12, arcCenterY, 8.1, -Math.PI * 0.26, Math.PI * 0.26);
  ctx.stroke();

  ctx.restore();

  // Upper-right amber badge dot for SEI sites
  if (isSei) {
    const badgeR = sizePx * 0.15;
    const bx = sizePx - badgeR - sizePx * 0.03;
    const by = badgeR + sizePx * 0.03;
    ctx.beginPath();
    ctx.arc(bx, by, badgeR, 0, Math.PI * 2);
    ctx.fillStyle = strokeColor;
    ctx.fill();
    ctx.beginPath();
    ctx.arc(bx, by, badgeR * 0.72, 0, Math.PI * 2);
    ctx.fillStyle = SEI_ACCENT_HEX;
    ctx.fill();
  }

  return ctx.getImageData(0, 0, sizePx, sizePx);
}

/** Returns OpenFreeMap vector style URL or MapLibre raster style specification matching Efira. */
export function resolveMapStyle(mode: MapStyleMode, dark: boolean): string | StyleSpecification {
  if (mode === 'vector') {
    return dark
      ? 'https://tiles.openfreemap.org/styles/dark'
      : 'https://tiles.openfreemap.org/styles/bright';
  }
  if (mode === 'satellite') {
    return {
      version: 8,
      glyphs: 'https://tiles.openfreemap.org/fonts/{fontstack}/{range}.pbf',
      sources: {
        esri: {
          type: 'raster',
          tiles: ['https://server.arcgisonline.com/ArcGIS/rest/services/World_Imagery/MapServer/tile/{z}/{y}/{x}'],
          tileSize: 256,
          maxzoom: 18,
          attribution: '© Esri · Maxar · Earthstar Geographics',
        },
        labels: {
          type: 'raster',
          tiles: [
            'https://server.arcgisonline.com/ArcGIS/rest/services/Reference/World_Boundaries_and_Places/MapServer/tile/{z}/{y}/{x}',
          ],
          tileSize: 256,
          maxzoom: 19,
        },
      },
      layers: [
        { id: 'esri-imagery', type: 'raster', source: 'esri' },
        { id: 'esri-labels', type: 'raster', source: 'labels', paint: { 'raster-opacity': 0.9 } },
      ],
    };
  }
  // OSM raster (darkened via MapLibre paint matching Efira's OSM_DARK_PAINT)
  return {
    version: 8,
    glyphs: 'https://tiles.openfreemap.org/fonts/{fontstack}/{range}.pbf',
    sources: {
      osm: {
        type: 'raster',
        tiles: ['https://tile.openstreetmap.org/{z}/{x}/{y}.png'],
        tileSize: 256,
        maxzoom: 19,
        attribution: '© OpenStreetMap contributors',
      },
    },
    layers: [
      {
        id: 'osm-tiles',
        type: 'raster',
        source: 'osm',
        paint: dark
          ? {
              'raster-brightness-min': 0.8,
              'raster-brightness-max': 0.05,
              'raster-hue-rotate': 180,
              'raster-saturation': -0.6,
              'raster-contrast': 0.15,
            }
          : {},
      },
    ],
  };
}

function bandApproxMhz(band: string): number | null {
  const num = (band || '').replace(/^[nNbBwW]/, '').toUpperCase();
  switch (num) {
    case '31': return 450;
    case '28': return 700;
    case '5': case 'BC0': return 850;
    case '8': return 900;
    case '3': return 1800;
    case '1': case 'BC1': return 2100;
    case '40': return 2300;
    case '7': case '7P': case '38': return 2600;
    case '78': return 3500;
    case '258': return 26000;
    default: return null;
  }
}

function sectorRadiusM(bands: string[] = []): number {
  let lowest = 1800;
  let found = false;
  for (const b of bands) {
    const f = bandApproxMhz(b);
    if (f !== null && (!found || f < lowest)) {
      lowest = f;
      found = true;
    }
  }
  if (lowest < 800) return 145;
  if (lowest < 1000) return 125;
  if (lowest < 2000) return 110;
  if (lowest < 2300) return 95;
  if (lowest < 3000) return 80;
  if (lowest < 7000) return 60;
  return 42;
}

export function buildFocusedSectorsGeoJson(
  site: AnatelSiteRecord | null,
  techCode: string | null,
  zoom: number,
): GeoJSON.FeatureCollection {
  if (!site || !techCode) return { type: 'FeatureCollection', features: [] };
  const techInfo = (site.techs || []).find((t) => t.tech === techCode);
  const sectors = techInfo?.sectors || [];
  if (!sectors.length) return { type: 'FeatureCollection', features: [] };

  const color = entityColorHex(site.entity);
  const cosLat = Math.max(0.2, Math.cos((site.lat * Math.PI) / 180));
  const metersPerPx = (78_271.52 * cosLat) / Math.pow(2, Math.max(2, Math.min(20, zoom)));
  const minScreenM = MIN_SECTOR_PX * metersPerPx;
  const maxScreenM = MAX_SECTOR_PX * metersPerPx;

  const features: GeoJSON.Feature[] = sectors.map((sec) => {
    const half = Math.max(10, Math.min(65, (sec.beamwidth || 60) / 2));
    const baseM = sectorRadiusM(sec.bands);
    const radiusM = Math.min(MAX_SECTOR_METERS, Math.max(minScreenM, Math.min(maxScreenM, baseM)));
    const coords: [number, number][] = [[site.lon, site.lat]];
    const steps = Math.max(4, Math.round((half * 2) / 5));
    for (let i = 0; i <= steps; i++) {
      const ang = ((sec.azimuth - half + (half * 2 * i) / steps) * Math.PI) / 180;
      const east = Math.sin(ang) * radiusM;
      const north = Math.cos(ang) * radiusM;
      coords.push([
        site.lon + east / (METRES_PER_DEGREE * cosLat),
        site.lat + north / METRES_PER_DEGREE,
      ]);
    }
    coords.push([site.lon, site.lat]);
    return {
      type: 'Feature',
      geometry: { type: 'Polygon', coordinates: [coords] },
      properties: { c: color, az: sec.azimuth },
    };
  });

  return { type: 'FeatureCollection', features };
}

export function buildCircleGeoJson(lat: number, lon: number, radiusM: number, steps = 72): GeoJSON.FeatureCollection {
  const tall = radiusM / METRES_PER_DEGREE;
  const wide = tall / Math.max(0.2, Math.cos((lat * Math.PI) / 180));
  const coords: [number, number][] = [];
  for (let i = 0; i <= steps; i++) {
    const angle = (2 * Math.PI * (i % steps)) / steps;
    coords.push([lon + wide * Math.sin(angle), lat + tall * Math.cos(angle)]);
  }
  return {
    type: 'FeatureCollection',
    features: [{ type: 'Feature', geometry: { type: 'Polygon', coordinates: [coords] }, properties: {} }],
  };
}

export function formatBw(bwMhz: number): string {
  if (bwMhz < 1.0) return `${Math.round(bwMhz * 1000)} kHz`;
  if (Math.abs(bwMhz - Math.round(bwMhz)) < 0.02) return `${Math.round(bwMhz)} MHz`;
  return `${(Math.round(bwMhz * 10) / 10).toFixed(1)} MHz`;
}

export function formatCarriersSummary(carriers?: AnatelCarrier[]): string {
  if (!carriers || !carriers.length) return '—';
  const sorted = [...carriers].map((c) => c.bw_mhz).filter((b) => b > 0).sort((a, b) => b - a);
  if (!sorted.length) return '—';
  const grouped = new Map<string, number>();
  for (const bw of sorted) {
    const label = formatBw(bw).replace(/ MHz$/, '');
    grouped.set(label, (grouped.get(label) || 0) + 1);
  }
  const allMhz = sorted.every((b) => b >= 1);
  const parts = Array.from(grouped.entries()).map(([bw, cnt]) => (cnt > 1 ? `${cnt}×${bw}` : bw));
  return allMhz ? `${parts.join(' + ')} MHz` : parts.join(' + ');
}

export function formatBandTag(band: string, techCode: string): string {
  const clean = band === '7P' ? '7' : band;
  if (/^BC/i.test(clean) || /^CDMA/i.test(clean) || /^[nNbBwW]\d/.test(clean)) return clean;
  return techCode === 'NR' ? `n${clean}` : `B${clean}`;
}
