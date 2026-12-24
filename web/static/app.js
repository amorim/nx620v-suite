/* NX620v.SUITE v2 — NOC (IX.COA + CafeSC) + Wi-Fi 6 Eng + Cooler + Starlink D2D + Anatel */

let uiPin = localStorage.getItem('nx_ui_pin') || '';
let engMode = false;
let ws = null;
let lastTel = null;
let recordingId = null;
let wasSatConnected = false;
let mainChart = null;
let mainChartMode = 'rf';
let wifiSurveyChart = null;
let map = null, sitesLayer = null, sectorsLayer = null, antennaMarker = null, antennaCoords = null;
let pendingDangerFn = null, syncPollTimer = null;
let wifiRadioStacks = { ra0: '1,0,0,0,0,0', rai0: '2,0,0,0,0,0' };

const HIST_MAX = 40;
const histLabels = [], histRsrp = [], histSinr = [], histSoc = [], histPa5 = [], histPa4 = [], histW5 = [];
const histW2Util = [], histW5Util = [], histMbps = [];
const stripCell = [], stripSat = [], stripW2 = [], stripW5 = [];

const OP_COLORS = { VIVO: '#a855f7', TELEFONICA: '#a855f7', CLARO: '#ef4444', TIM: '#3b82f6', BRISANET: '#f97316', ALGAR: '#22c55e', UNIFIQUE: '#06b6d4' };

// Clock
setInterval(() => {
  const el = document.getElementById('topClock');
  if (el) el.textContent = new Date().toLocaleTimeString('pt-BR', { hour12: false });
}, 1000);

// Keyboard shortcut '/'for quick search
document.addEventListener('keydown', (e) => {
  if (e.key === '/' && document.activeElement.tagName !== 'INPUT' && document.activeElement.tagName !== 'TEXTAREA') {
    e.preventDefault();
    document.getElementById('quickSearch').focus();
  }
});

function handleQuickSearch(e) {
  if (e.key !== 'Enter') return;
  const q = e.target.value.trim().toLowerCase();
  if (!q) return;
  const mapTabs = [
    ['starlink', 'starlink'], ['3425', 'starlink'], ['sat', 'starlink'],
    ['wifi', 'wifi'], ['wi-fi', 'wifi'], ['txp', 'wifi'], ['canal', 'wifi'], ['bw', 'wifi'],
    ['anatel', 'anatel'], ['mapa', 'anatel'], ['erb', 'anatel'], ['torre', 'anatel'],
    ['lock', 'radio'], ['band', 'radio'], ['earfcn', 'radio'], ['rat', 'radio'],
    ['mimo', 'mimo'], ['antena', 'mimo'],
    ['fan', 'hardware'], ['cooler', 'hardware'], ['ventoinha', 'hardware'], ['temp', 'hardware'], ['led', 'hardware'], ['pcap', 'hardware'],
    ['sms', 'comms'], ['sim', 'comms'], ['voz', 'comms'], ['gnss', 'comms'],
    ['at', 'eng'], ['ubus', 'eng'], ['tr181', 'eng'], ['eng', 'eng'],
  ];
  for (const [k, tab] of mapTabs) {
    if (q.includes(k)) { switchTab(tab); e.target.value = ''; e.target.blur(); return; }
  }
  switchTab('anatel');
  document.getElementById('fltSearch').value = e.target.value.trim();
  loadMapSites();
}

function toast(msg, kind = '') {
  const box = document.getElementById('toastBox');
  const el = document.createElement('div');
  el.className = 'toast ' + kind;
  el.textContent = msg;
  box.appendChild(el);
  setTimeout(() => el.remove(), 4500);
}

async function apiFetch(url, opts = {}) {
  const headers = Object.assign({ 'Content-Type': 'application/json' }, opts.headers || {});
  if (uiPin) headers['X-UI-Pin'] = uiPin;
  const r = await fetch(url, { ...opts, headers });
  if (r.status === 401) { document.getElementById('pinModal').classList.add('open'); throw new Error('PIN necessário'); }
  if (!r.ok) { throw new Error((await r.text()) || `HTTP ${r.status}`); }
  return (r.headers.get('content-type') || '').includes('application/json') ? r.json() : r.text();
}

function submitPin() { uiPin = document.getElementById('pinInput').value.trim(); localStorage.setItem('nx_ui_pin', uiPin); closeModal('pinModal'); bootstrap(); }
function closeModal(id) { document.getElementById(id).classList.remove('open'); }
function confirmDanger(text, fn) { document.getElementById('confirmText').textContent = text; pendingDangerFn = fn; document.getElementById('confirmModal').classList.add('open'); }
document.getElementById('confirmOkBtn').onclick = async () => {
  closeModal('confirmModal');
  if (pendingDangerFn) { const f = pendingDangerFn; pendingDangerFn = null; try { await f(); } catch (e) { toast(e.message, 'err'); } }
};

function toggleTheme() {
  document.body.classList.toggle('light');
  localStorage.setItem('nx_theme', document.body.classList.contains('light') ? 'light' : 'dark');
}
if (localStorage.getItem('nx_theme') === 'light') document.body.classList.add('light');

function toggleEngMode() {
  engMode = document.getElementById('chkEngMode').checked;
  document.getElementById('tabBtnEng').classList.toggle('eng-locked', !engMode);
  if (!engMode && document.getElementById('tab-eng').classList.contains('active')) switchTab('live');
}

function switchTab(name) {
  if (name === 'eng' && !engMode) { toast('Ative "Eng"no topo para abrir a aba Engenharia.', 'err'); return; }
  document.querySelectorAll('.side-btn[data-tab]').forEach(b => b.classList.toggle('active', b.dataset.tab === name));
  document.querySelectorAll('.tab-panel').forEach(p => p.classList.toggle('active', p.id === 'tab-' + name));
  if (name === 'anatel') { initMapIfNeeded(); setTimeout(() => map && map.invalidateSize(), 120); }
  if (name === 'hardware') { loadLeds(); loadSuitesOverview(); loadPrivacyStatus(); }
  if (name === 'mimo') { loadSuitesOverview(); loadPdnStatus(); }
  if (name === 'starlink') loadStarlinkHistory();
  if (name === 'wifi') loadWifiFull();
  if (name === 'eng') { initRootTermIfNeeded(); setTimeout(() => { if (rootFit) try { rootFit.fit(); } catch {} }, 80); }
}
document.querySelectorAll('.side-btn[data-tab]').forEach(b => b.addEventListener('click', () => switchTab(b.dataset.tab)));

// --- SVG Health Ring & Sparkline Helpers (IX.COA visual) ---
function drawRing(svgId, score, color) {
  const svg = document.getElementById(svgId);
  if (!svg) return;
  const s = Math.max(0, Math.min(100, Math.round(score)));
  const r = 18, circ = 2 * Math.PI * r;
  const off = circ * (1 - s / 100);
  svg.innerHTML = `
    <circle cx="22"cy="22"r="${r}"fill="none"stroke="rgba(127,145,174,0.18)"stroke-width="4"/>
    <circle cx="22"cy="22"r="${r}"fill="none"stroke="${color}"stroke-width="4"stroke-linecap="round"
      stroke-dasharray="${circ.toFixed(1)}"stroke-dashoffset="${off.toFixed(1)}"transform="rotate(-90 22 22)"/>
    <text x="22"y="25.5"text-anchor="middle"fill="currentColor"font-size="11.5"font-weight="800"font-family="var(--mono)">${s}</text>`;
}

function drawSpark(svgId, arr, color, minV, maxV) {
  const svg = document.getElementById(svgId);
  if (!svg) return;
  const pts = arr.map((v, i) => {
    if (v == null) return null;
    const x = arr.length > 1 ? (i / (arr.length - 1)) * 200 : 200;
    const norm = Math.max(0, Math.min(1, (v - minV) / Math.max(1, maxV - minV)));
    const y = 30 - norm * 26;
    return `${x.toFixed(1)},${y.toFixed(1)}`;
  }).filter(Boolean);
  if (pts.length < 2) { svg.innerHTML = ''; return; }
  svg.innerHTML = `<polyline fill="none"stroke="${color}"stroke-width="1.8"points="${pts.join(' ')}"/>`;
}

function renderStrip(elId, arr) {
  const el = document.getElementById(elId);
  if (!el) return;
  const padded = Array(Math.max(0, 30 - arr.length)).fill('').concat(arr.slice(-30));
  el.innerHTML = padded.map(c => `<div class="sb ${c}"></div>`).join('');
}

function renderPulseBars() {
  const box = document.getElementById('pulseBars');
  if (!box) return;
  const vals = Array(Math.max(0, 24 - histMbps.length)).fill(0).concat(histMbps.slice(-24));
  const peak = Math.max(1, ...vals);
  box.innerHTML = vals.map(v => `<div class="pbar"style="height:${Math.max(6, Math.round((v / peak) * 100))}%;"title="${v} Mbps"></div>`).join('');
}

function playSatelliteChime() {
  if (!document.getElementById('chkSatAudio').checked) return;
  try {
    const ctx = new (window.AudioContext || window.webkitAudioContext)();
    [660, 880, 1320].forEach((freq, i) => {
      const osc = ctx.createOscillator(), gain = ctx.createGain();
      osc.frequency.value = freq;
      gain.gain.setValueAtTime(0.12, ctx.currentTime + i * 0.14);
      gain.gain.exponentialRampToValueAtTime(0.001, ctx.currentTime + i * 0.14 + 0.35);
      osc.connect(gain); gain.connect(ctx.destination);
      osc.start(ctx.currentTime + i * 0.14); osc.stop(ctx.currentTime + i * 0.14 + 0.36);
    });
  } catch {}
}

// --- Main Multi-Series Chart ---
function initCharts() {
  mainChart = new Chart(document.getElementById('mainChart'), {
    type: 'line',
    data: { labels: [], datasets: [] },
    options: {
      responsive: true, maintainAspectRatio: false, animation: false,
      scales: {
        x: { ticks: { color: '#7f91ae', maxTicksLimit: 7 }, grid: { color: 'rgba(127,145,174,0.08)' } },
        y: { ticks: { color: '#7f91ae' }, grid: { color: 'rgba(127,145,174,0.1)' } },
        y1: { position: 'right', ticks: { color: '#22c55e' }, grid: { display: false }, display: true },
      },
      plugins: { legend: { labels: { color: '#7f91ae', boxWidth: 10, font: { size: 11 } } } },
    },
  });
  setMainChart('rf');
}

function setMainChart(mode) {
  mainChartMode = mode;
  document.getElementById('chBtnRf').classList.toggle('active-gear', mode === 'rf');
  document.getElementById('chBtnTemp').classList.toggle('active-gear', mode === 'temp');
  updateMainChart();
}

function updateMainChart() {
  if (!mainChart) return;
  mainChart.data.labels = histLabels;
  if (mainChartMode === 'rf') {
    mainChart.options.scales.y1.display = true;
    mainChart.data.datasets = [
      { label: 'RSRP (dBm)', data: histRsrp, borderColor: '#a855f7', tension: 0.25, pointRadius: 1, yAxisID: 'y' },
      { label: 'SINR (dB)', data: histSinr, borderColor: '#22c55e', tension: 0.25, pointRadius: 1, yAxisID: 'y1' },
    ];
  } else {
    mainChart.options.scales.y1.display = false;
    mainChart.data.datasets = [
      { label: 'SoC Max (°C)', data: histSoc, borderColor: '#f59e0b', tension: 0.25, pointRadius: 1 },
      { label: 'PA 5G (°C)', data: histPa5, borderColor: '#a855f7', tension: 0.25, pointRadius: 1 },
      { label: 'PA 4G (°C)', data: histPa4, borderColor: '#06b6d4', tension: 0.25, pointRadius: 1 },
      { label: 'Wi-Fi 5G (°C)', data: histW5, borderColor: '#38bdf8', tension: 0.25, pointRadius: 1 },
    ];
  }
  mainChart.update();
}

function fmtBytes(b) {
  const n = Number(b || 0);
  if (n >= 1e12) return (n / 1e12).toFixed(2) + 'TB';
  if (n >= 1e9) return (n / 1e9).toFixed(2) + 'GB';
  if (n >= 1e6) return (n / 1e6).toFixed(1) + 'MB';
  return (n / 1e3).toFixed(0) + 'KB';
}
function fmtUptime(sec) {
  const s = Number(sec || 0);
  const d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60);
  return d > 0 ? `${d}d ${h}h ${m}m` : `${h}h ${m}m`;
}
function rsrpClass(v) { return v == null ? '' : (v >= -90 ? 'sig-good' : (v >= -108 ? 'sig-warn' : 'sig-bad')); }
function sinrClass(v) { return v == null ? '' : (v >= 13 ? 'sig-good' : (v >= 3 ? 'sig-warn' : 'sig-bad')); }

// --- Render Live Telemetry ---
function renderTelemetry(tel) {
  lastTel = tel;
  document.getElementById('dotUbus').className = 'dot ' + (tel.ubus_running ? 'ok' : 'warn');
  const lck = tel.lock || {};
  document.getElementById('pillLock').textContent = lck.enabled
    ? `Lock: ${lck.earfcn}${lck.pci != null ? 'P' + lck.pci : ' (sem PCI)'}`
    : 'Lock: Livre';

  const dev = tel.web?.device;
  if (dev?.X_TP_DeviceModel) {
    document.getElementById('hdrModel').textContent = `${dev.X_TP_DeviceModel} · FW ${dev.softwareVersion}`;
    document.getElementById('sysUptimeLbl').textContent = 'Uptime ' + fmtUptime(dev.upTime);
  }

  // 1) Neon Card: Cellular 5G/4G
  const srv = tel.serving;
  let cellScore = 0;
  if (srv) {
    const rScore = srv.rsrp != null ? Math.max(0, Math.min(100, ((srv.rsrp + 125) / 50) * 100)) : 50;
    const sScore = srv.sinr != null ? Math.max(0, Math.min(100, ((srv.sinr + 5) / 30) * 100)) : 50;
    cellScore = Math.round(rScore * 0.6 + sScore * 0.4);
    document.getElementById('ncCellChip').textContent = tel.ipv4 ? 'NO AR' : 'REGISTRADO';
    document.getElementById('ncCellChip').className = 'status-chip ' + (tel.ipv4 ? 'chip-ok' : 'chip-warn');
    document.getElementById('ncCellMain').textContent = `${srv.band} · ${srv.rat_name}`;
    document.getElementById('ncCellSub').textContent = `ARFCN ${srv.arfcn ?? '-'} · PCI ${srv.pci ?? '-'} · ${srv.operator}`;
    document.getElementById('ncRsrp').textContent = `RSRP: ${srv.rsrp ?? '--'}`;
    document.getElementById('ncSinr').textContent = `SINR: ${srv.sinr ?? '--'}`;
    document.getElementById('ncRsrq').textContent = `RSRQ: ${srv.rsrq ?? '--'}`;
    stripCell.push(cellScore >= 70 ? 'g' : (cellScore >= 40 ? 'w' : 'r'));
  } else {
    document.getElementById('ncCellChip').textContent = 'SEM SINAL';
    document.getElementById('ncCellChip').className = 'status-chip chip-bad';
    document.getElementById('ncCellMain').textContent = tel.rat_pref_name || 'Buscando';
    document.getElementById('ncCellSub').textContent = (tel.cereg_raw || '').split('\n')[0] || '--';
    document.getElementById('ncRsrp').textContent = 'RSRP: --';
    document.getElementById('ncSinr').textContent = 'SINR: --';
    document.getElementById('ncRsrq').textContent = 'RSRQ: --';
    stripCell.push('r');
  }
  drawRing('ringCell', cellScore, cellScore >= 70 ? '#22c55e' : (cellScore >= 40 ? '#f59e0b' : '#ef4444'));
  renderStrip('stripCell', stripCell);

  // 2) Neon Card: Starlink D2D
  const sl = tel.starlink || {};
  const satScore = sl.satellite_has_ip ? 100 : (sl.satellite_detected ? 75 : (sl.active ? 30 : 0));
  drawRing('ringSat', satScore, sl.satellite_detected ? '#22c55e' : (sl.active ? '#06b6d4' : '#475569'));
  document.getElementById('ncSatChip').textContent = sl.satellite_has_ip ? 'SAT + IP' : (sl.satellite_detected ? 'SATÉLITE!' : (sl.active ? 'CAÇANDO 1s' : 'STANDBY'));
  document.getElementById('ncSatChip').className = 'status-chip ' + (sl.satellite_detected ? 'chip-ok' : (sl.active ? 'chip-sat' : 'chip-warn'));
  document.getElementById('ncSatMain').textContent = `EARFCN ${sl.config?.earfcn || 3425}`;
  document.getElementById('ncSatSub').textContent = sl.satellite_detected ? `RSRP ${sl.best_rsrp ?? '--'} · SINR ${sl.best_sinr ?? '--'}` : `PLMN ${sl.config?.plmn || '72435'} · Sem PCI`;
  document.getElementById('ncSatPcis').textContent = 'PCIs: ' + ((sl.current_pcis || []).join(',') || '--');
  document.getElementById('ncSatIp').textContent = 'IP: ' + (sl.satellite_has_ip ? tel.ipv4 : '--');
  stripSat.push(sl.satellite_has_ip ? 'g' : (sl.satellite_detected ? 'c' : (sl.active ? 'w' : '')));
  renderStrip('stripSat', stripSat);
  renderStarlinkBanner(sl, tel);

  // 3 & 4) Neon Cards: Wi-Fi 2.4G & 5G
  const wRadios = tel.web?.wifi_radios || [];
  const r2 = wRadios.find(x => x.name === 'ra0') || {};
  const r5 = wRadios.find(x => x.name === 'rai0') || {};
  const wl2 = tel.wifi_live?.ra0 || {};
  const wl5 = tel.wifi_live?.rai0 || {};

  const s2 = r2.enable === '0' ? 0 : Math.max(10, 100 - (wl2.util_pct || 0) - Math.max(0, (wl2.temp_c || 50) - 65));
  drawRing('ringW2', s2, s2 >= 70 ? '#22c55e' : '#f59e0b');
  document.getElementById('ncW2Chip').textContent = r2.enable === '0' ? 'OFF' : (r2.status || 'UP');
  document.getElementById('ncW2Main').textContent = `CH ${r2.channel || '--'} · ${r2.currentOperatingChannelBandwidth || r2.operatingChannelBandwidth || '--'}`;
  document.getElementById('ncW2Sub').textContent = `TxP ${r2.transmitPower || '--'}% · Temp ${wl2.temp_c ?? '--'}°C`;
  document.getElementById('ncW2Util').textContent = `Util: ${wl2.util_pct ?? '--'}%`;
  document.getElementById('ncW2Per').textContent = `RxPER: ${wl2.rx_per ?? '--'}%`;
  stripW2.push(r2.enable === '0' ? '' : ((wl2.util_pct || 0) < 40 ? 'g' : 'w'));
  renderStrip('stripW2', stripW2);

  const s5 = r5.enable === '0' ? 0 : Math.max(10, 100 - (wl5.util_pct || 0) - Math.max(0, (wl5.temp_c || 50) - 65));
  drawRing('ringW5', s5, s5 >= 70 ? '#38bdf8' : '#f59e0b');
  document.getElementById('ncW5Chip').textContent = r5.enable === '0' ? 'OFF' : (r5.status || 'UP');
  document.getElementById('ncW5Main').textContent = `CH ${r5.channel || '--'} · ${r5.currentOperatingChannelBandwidth || r5.operatingChannelBandwidth || '--'}`;
  document.getElementById('ncW5Sub').textContent = `TxP ${r5.transmitPower || '--'}% · Temp ${wl5.temp_c ?? '--'}°C`;
  document.getElementById('ncW5Util').textContent = `Util: ${wl5.util_pct ?? '--'}%`;
  document.getElementById('ncW5Per').textContent = `RxPER: ${wl5.rx_per ?? '--'}%`;
  stripW5.push(r5.enable === '0' ? '' : ((wl5.util_pct || 0) < 40 ? 'g' : 'w'));
  renderStrip('stripW5', stripW5);

  // Atualiza cabeçalhos live da aba Wi-Fi 6 mesmo sem clicar em Ler Estado Completo
  const h2 = document.getElementById('wf2StatHdr');
  const h5 = document.getElementById('wf5StatHdr');
  if (h2 && wl2.temp_c != null) h2.textContent = `Temp ${wl2.temp_c}°C · Util ${wl2.util_pct ?? '--'}% · RxPER ${wl2.rx_per ?? '--'}%`;
  if (h5 && wl5.temp_c != null) h5.textContent = `Temp ${wl5.temp_c}°C · Util ${wl5.util_pct ?? '--'}% · RxPER ${wl5.rx_per ?? '--'}%`;
  if (tel.wifi_160_guard) renderWifi160Guard(tel.wifi_160_guard);
  if (tel.boot_reapply) renderBootReapply(tel.boot_reapply);
  if (tel.boot_all) renderBootAll(tel.boot_all);

  // Port strip + Traffic Pulse (CafeSC)
  const sys = tel.system || {};
  const ports = sys.ports || {};
  ['ccmni2', 'eth0', 'eth1', 'ra0', 'rai0'].forEach(p => {
    const el = document.getElementById('port_' + p);
    if (!el) return;
    const isUp = p === 'ccmni2' ? Boolean(tel.ipv4) : Boolean(ports[p]?.up);
    el.classList.toggle('up', isUp);
  });
  document.getElementById('wanIpLabel').textContent = tel.ipv4 ? `WAN: ${tel.ipv4}` : 'WAN: offline';
  document.getElementById('wanMbpsNow').textContent = `${(sys.dl_mbps ?? 0).toFixed(2)} Mbps`;
  document.getElementById('wanUlNow').textContent = `UL: ${(sys.ul_mbps ?? 0).toFixed(2)} Mbps`;
  const tr = tel.web?.traffic || {};
  document.getElementById('wanVolToday').textContent = tr.dailyFlow ? fmtBytes(tr.dailyFlow) : '--';
  document.getElementById('wanVolTotal').textContent = tr.totalStatistics ? fmtBytes(tr.totalStatistics) : '--';

  // Sistema 4 colored tiles (CafeSC)
  document.getElementById('tileCpu').textContent = sys.cpu_pct != null ? `${sys.cpu_pct}%` : '--%';
  const cpuSub = document.getElementById('tileCpuSub');
  if (cpuSub) {
    const mhzTxt = sys.cpu_mhz ? `${sys.cpu_mhz} MHz` : 'MT6890';
    const govTxt = sys.cpu_gov || '4-core';
    const ctTxt = sys.conntrack_count != null ? ` · NAT ${sys.conntrack_count}` : '';
    cpuSub.textContent = `${mhzTxt} · ${govTxt}${ctTxt}`;
  }
  document.getElementById('tileMem').textContent = sys.mem_pct != null ? `${sys.mem_pct}%` : '--%';
  document.getElementById('tileMemSub').textContent = sys.mem_total_mb ? `${Math.round(sys.mem_used_mb)} / ${Math.round(sys.mem_total_mb)} MB` : '--';

  const th = tel.thermals || {};
  document.getElementById('tileTemp').textContent = th.soc_max != null ? `${th.soc_max} °C` : '-- °C';
  document.getElementById('tileTempSub').textContent = `PA5G ${th.nrpa_ntc ?? '--'}° · PA4G ${th.ltepa_ntc ?? '--'}° · W5 ${th.wifi_5g ?? '--'}°`;
  renderThrottling(tel.throttling);

  // Cooler Tile & Hardware card
  const fan = tel.fan || {};
  const chkFanBoot = document.getElementById('chkFanBootReapply');
  if (chkFanBoot && typeof fan.boot_reapply === 'boolean') chkFanBoot.checked = fan.boot_reapply;
  document.getElementById('tileFanMode').textContent = (fan.mode || '--').toUpperCase();
  document.getElementById('tileFanVal').textContent = `${fan.pct ?? 0}%`;
  document.getElementById('tileFanSub').textContent = `${fan.gear_name || 'OFF'} · ${fan.rpm != null ? fan.rpm + 'RPM' : 'Pico ' + (fan.peak_temp ?? '--') + '°C'}`;
  document.getElementById('fanFullStatus').textContent = `Modo: ${(fan.mode || '--').toUpperCase()} | Marcha: ${fan.gear_name} (${fan.pct}%) | Pico: ${fan.peak_temp ?? '--'}°C (${fan.peak_sensor || '-'})`;
  ['qf0','qf1','qf2','qf3','qfc','qff'].forEach(id => document.getElementById(id)?.classList.remove('active-gear'));
  if (fan.mode === 'curve') document.getElementById('qfc')?.classList.add('active-gear');
  else if (fan.mode === 'factory') document.getElementById('qff')?.classList.add('active-gear');
  else document.getElementById('qf' + (fan.gear ?? 0))?.classList.add('active-gear');
  document.getElementById('mdogMini').textContent = 'mdog: ' + (tel.mobiledog_running ? 'ON' : 'OFF');

  // Cells table
  const tb = document.getElementById('cellsTbody');
  const wc = (tel.web?.serving_cells || [])[0];
  document.getElementById('webCellExtra').textContent = wc ? `BW ${wc.downBandWidth}/${wc.upBandWidth} kHz · CQI ${wc.CQI} · RI ${wc.RI} · ${wc.downlinkModType}/${wc.uplinkModType}` : '';
  if (!tel.cells?.length) {
    tb.innerHTML = '<tr><td colspan="13">Nenhuma célula detectada em AT+ECELL</td></tr>';
  } else {
    const slEarfcn = sl.config?.earfcn || 3425, slPlmn = sl.config?.plmn || '72435';
    tb.innerHTML = tel.cells.map(c => {
      const isSat = c.arfcn === slEarfcn || c.plmn === slPlmn;
      const cls = isSat ? 'sat-row' : (c.is_serving ? 'serving-row' : '');
      const badge = isSat ? '<span class="badge badge-sat">SAT</span>' : (c.is_serving ? '<span class="badge badge-serv">SERV</span>' : '<span class="badge">NEIGH</span>');
      return `<tr class="${cls}">
        <td>${badge}</td><td>${c.rat_name}</td><td>${c.operator} ${c.plmn ? '(' + c.plmn + ')' : ''}</td>
        <td><b>${c.band}</b></td><td>${c.arfcn ?? '-'}</td><td>${c.freq_mhz ?? '-'}</td>
        <td><b>${c.pci ?? '-'}</b></td><td>${c.enb_id ?? '-'}</td><td>${c.sector_id ?? '-'}</td>
        <td>${c.tac || '-'}</td><td class="${rsrpClass(c.rsrp)}">${c.rsrp ?? '-'}</td>
        <td>${c.rsrq ?? '-'}</td><td class="${sinrClass(c.sinr)}">${c.sinr ?? '-'}</td>
      </tr>`;
    }).join('');
  }

  // Extra RF & Thermals
  const rf = tel.extra_rf || {};
  if (Object.keys(rf).length) {
    document.getElementById('caAmbrBox').textContent = [
      `CA: ${rf.ca_band_info || '-'}`,
      `LTE AMBR: ${(rf.lte_ambr || '-').split('\n')[0]}  |  NR AMBR: ${(rf.nr_ambr || '-').split('\n')[0]}`,
      `LTE Tput: ${(rf.lte_throughput || '-').split('\n')[0]}  |  NR Tput: ${(rf.nr_throughput || '-').split('\n')[0]}`,
    ].join('\n');
    document.getElementById('stMimo4g').textContent = (rf.lte_mimo || '--').split('\n')[0];
    document.getElementById('stMimo5g').textContent = (rf.nr_mimo_downgrade || '--').split('\n')[0];
    document.getElementById('stFd').textContent = (rf.fast_dormancy || '--').split('\n')[0];
    document.getElementById('errcMeasBox').textContent = 'ERRC NR Meas: ' + (rf.errc_nr_meas || '--').replace(/\n/g, ' | ');
    renderRxAligner(rf);
  }
  document.getElementById('thermGrid').innerHTML = Object.entries(th).sort().map(([k, v]) => {
    const c = v == null ? '' : (v >= 80 ? 'sig-bad' : (v >= 68 ? 'sig-warn' : 'sig-good'));
    return `<div class="therm-item"><div class="therm-name">${k}</div><div class="therm-val ${c}">${v != null ? v + ' °C' : 'N/A'}</div></div>`;
  }).join('');

  if (tel.estimated_towers) renderEstimatedTowers(tel.estimated_towers);
  if (!window._bandsSynced && tel.bands?.lte) { window._bandsSynced = true; syncBandCheckboxes(tel.bands); }

  // Update sparklines & main chart
  const lbl = new Date(tel.ts * 1000).toLocaleTimeString('pt-BR', { hour12: false });
  histLabels.push(lbl); histRsrp.push(srv?.rsrp ?? null); histSinr.push(srv?.sinr ?? null);
  histSoc.push(th.soc_max ?? null); histPa5.push(th.nrpa_ntc ?? th.md_5g ?? null);
  histPa4.push(th.ltepa_ntc ?? th.md_4g ?? null); histW5.push(th.wifi_5g ?? null);
  histW2Util.push(wl2.util_pct ?? null); histW5Util.push(wl5.util_pct ?? null);
  histMbps.push((sys.dl_mbps || 0) + (sys.ul_mbps || 0));
  if (histLabels.length > HIST_MAX) {
    [histLabels, histRsrp, histSinr, histSoc, histPa5, histPa4, histW5, histW2Util, histW5Util, histMbps].forEach(a => a.shift());
  }
  drawSpark('sparkCell', histRsrp, '#a855f7', -125, -65);
  drawSpark('sparkW2', histW2Util, '#22c55e', 0, 100);
  drawSpark('sparkW5', histW5Util, '#38bdf8', 0, 100);
  renderPulseBars();
  updateMainChart();
}

function renderStarlinkBanner(sl, tel) {
  const banner = document.getElementById('starlinkBanner'), dot = document.getElementById('dotSat');
  const title = document.getElementById('slBannerTitle'), meta = document.getElementById('slBannerMeta'), badge = document.getElementById('slStateBadge');
  banner.classList.remove('connected', 'hunting');
  if (sl.satellite_detected) {
    banner.classList.add('connected'); dot.className = 'dot ok';
    title.textContent = sl.satellite_has_ip ? `SATÉLITE STARLINK CONECTADO COM IP (${tel.ipv4})!` : `SINAL SATÉLITE STARLINK DETECTADO NO EARFCN ${sl.config.earfcn}!`;
    meta.textContent = `Passagem #${sl.current_pass_id || '-'} · PCIs: [${(sl.current_pcis || []).join(', ')}] · Melhor RSRP: ${sl.best_rsrp ?? '--'} dBm · SINR: ${sl.best_sinr ?? '--'} dB`;
    badge.textContent = sl.satellite_has_ip ? 'SAT + IP' : 'SATÉLITE';
    if (!wasSatConnected) { wasSatConnected = true; playSatelliteChime(); toast('SATÉLITE STARLINK DETECTADO!', 'ok'); }
  } else if (sl.active) {
    wasSatConnected = false; banner.classList.add('hunting'); dot.className = 'dot sat';
    title.textContent = `CAÇANDO SATÉLITE STARLINK (EARFCN ${sl.config.earfcn} · SEM PCI · Polling 1s)`;
    meta.textContent = `Turbo Attach armado · mobiledog ${tel.mobiledog_running ? 'ON' : 'PAUSADO'} · ${(tel.cereg_raw || '').split('\n')[0]}`;
    badge.textContent = 'CAÇANDO (1s)';
  } else {
    wasSatConnected = false; dot.className = 'dot';
    title.textContent = `Starlink Direct-to-Cell (EARFCN ${sl.config?.earfcn || 3425} · B7 2687.5 MHz · Sem PCI)`;
    meta.textContent = 'Clique em "Lock Starlink (3425)"para ativar Modo Caçador + Turbo Attach';
    badge.textContent = 'INATIVO';
  }
  if (sl.actions_log?.length) {
    document.getElementById('slActionsLog').textContent = sl.actions_log.map(x => `[${new Date(x.ts * 1000).toLocaleTimeString('pt-BR', { hour12: false })}] ${x.msg}`).join('\n');
  }
}

function renderRxAligner(rf) {
  const box = document.getElementById('rxAlignerBox');
  const parseNums = s => (s || '').replace(/^[^,]*,/, '').split(',').map(x => parseFloat(x.trim())).filter(x => !Number.isNaN(x));
  const items = [];
  parseNums(rf.lte_rsrp_chains).forEach((v, i) => items.push({ label: `LTE RX${i}`, val: v }));
  parseNums(rf.nr_ssb_rsrp_chains).forEach((v, i) => items.push({ label: `5G NR SSB RX${i}`, val: v }));
  if (!items.length) { box.textContent = `LTE: ${rf.lte_rsrp_chains || '-'}\n5G : ${rf.nr_ssb_rsrp_chains || '-'}`; return; }
  box.innerHTML = items.map(it => {
    const pct = it.val === 0 ? 0 : Math.max(2, Math.min(100, ((it.val + 140) / 80) * 100));
    const col = it.val === 0 ? '#475569' : (it.val >= -90 ? '#22c55e' : (it.val >= -108 ? '#f59e0b' : '#ef4444'));
    return `<div class="rx-bar-wrap"><div class="row"style="justify-content:space-between;font-size:12px;"><span>${it.label}</span><b>${it.val === 0 ? 'sem sinal' : it.val + 'dBm'}</b></div><div class="rx-bar-track"><div class="rx-bar-fill"style="width:${pct}%;background:${col};"></div></div></div>`;
  }).join('');
}

// --- Fan / Cooler Actions ---
async function quickFan(mode, gear) {
  try {
    const body = { mode };
    if (gear !== null && gear !== undefined) body.manual_gear = gear;
    const r = await apiFetch('/api/fan/config', { method: 'POST', body: JSON.stringify(body) });
    toast(`Cooler → ${r.mode.toUpperCase()} (${r.gear_name} · ${r.pct}%)`, 'ok');
    refreshNow();
  } catch (e) { toast(e.message, 'err'); }
}

async function saveFanCurve() {
  try {
    const body = {
      mode: 'curve',
      temp_low: parseFloat(document.getElementById('fanLowT').value),
      temp_mid: parseFloat(document.getElementById('fanMidT').value),
      temp_turbo: parseFloat(document.getElementById('fanTurboT').value),
      hysteresis: parseFloat(document.getElementById('fanHyst').value),
    };
    const r = await apiFetch('/api/fan/config', { method: 'POST', body: JSON.stringify(body) });
    toast(`Curva térmica salva! Marcha atual: ${r.gear_name} (${r.pct}%)`, 'ok');
    refreshNow();
  } catch (e) { toast(e.message, 'err'); }
}

// --- Wi-Fi 6 Engineering Actions ---
async function loadWifiFull() {
  try {
    const d = await apiFetch('/api/wifi/state');
    const r2 = (d.radios || []).find(x => x.name === 'ra0');
    const r5 = (d.radios || []).find(x => x.name === 'rai0');
    if (r2) {
      wifiRadioStacks.ra0 = r2.stack;
      document.getElementById('w2En').value = r2.enable || '1';
      document.getElementById('w2AutoCh').value = r2.autoChannelEnable || '0';
      document.getElementById('w2Ch').value = r2.channel || '1';
      document.getElementById('w2Bw').value = r2.operatingChannelBandwidth || '20MHz';
      document.getElementById('w2Txp').value = r2.transmitPower || '100';
      document.getElementById('w2Slider').value = r2.transmitPower || '100';
      document.getElementById('w2SliderVal').textContent = (r2.transmitPower || '100') + '%';
      document.getElementById('w2Std').value = r2.operatingStandards || 'b,g,n,ax';
      document.getElementById('w2Reg').value = (r2.regulatoryDomain || 'BR').trim();
      document.getElementById('w2Beacon').value = r2.beaconPeriod || '100';
      document.getElementById('w2Dtim').value = r2.DTIMPeriod || '1';
      document.getElementById('w2Rts').value = r2.RTSThreshold || '2347';
      document.getElementById('w2Atf').value = r2.ATFEnable || '1';
    }
    if (r5) {
      wifiRadioStacks.rai0 = r5.stack;
      const d5 = d.driver_5g || {};
      document.getElementById('w5En').value = r5.enable || '1';
      document.getElementById('w5AutoCh').value = r5.autoChannelEnable || '0';
      document.getElementById('w5Ch').value = String(d5.is_160mhz && d5.channel ? d5.channel : (r5.channel || '48'));
      document.getElementById('w5Bw').value = d5.is_160mhz ? '160MHz' : (r5.operatingChannelBandwidth || '80MHz');
      document.getElementById('w5Txp').value = r5.transmitPower || '100';
      document.getElementById('w5Slider').value = r5.transmitPower || '100';
      document.getElementById('w5SliderVal').textContent = (r5.transmitPower || '100') + '%';
      document.getElementById('w5Std').value = r5.operatingStandards || 'a,n,ac,ax';
      document.getElementById('w5Reg').value = (r5.regulatoryDomain || 'BR').trim();
      document.getElementById('w5Beacon').value = r5.beaconPeriod || '100';
      document.getElementById('w5Dtim').value = r5.DTIMPeriod || '1';
      document.getElementById('w5Dfs').value = r5.IEEE80211hEnabled || '0';
      document.getElementById('w5Atf').value = r5.ATFEnable || '1';
      const b160 = document.getElementById('wf5BwBadge');
      if (b160) {
        if (d5.is_160mhz) {
          b160.style.display = 'inline-block';
          b160.textContent = `160 MHz LIVE (CH ${d5.channel || 36} · Centro ${d5.cen_ch || 50})`;
        } else {
          b160.style.display = 'none';
        }
      }
    }
    if (d.guard_160) renderWifi160Guard(d.guard_160);
    const pn2 = d.primary_networks?.ra0;
    if (pn2) {
      document.getElementById('w2Ssid').value = pn2.ssid || '';
      document.getElementById('w2Pass').value = pn2.password || '';
      document.getElementById('w2SecMode').value = pn2.mode_enabled || 'WPA2-WPA3-Personal';
      document.getElementById('w2Hidden').checked = Boolean(pn2.hidden);
      document.getElementById('w2Isolate').checked = Boolean(pn2.isolation);
    }
    const pn5 = d.primary_networks?.rai0;
    if (pn5) {
      document.getElementById('w5Ssid').value = pn5.ssid || '';
      document.getElementById('w5Pass').value = pn5.password || '';
      document.getElementById('w5SecMode').value = pn5.mode_enabled || 'WPA2-WPA3-Personal';
      document.getElementById('w5Hidden').checked = Boolean(pn5.hidden);
      document.getElementById('w5Isolate').checked = Boolean(pn5.isolation);
    }
    const s2 = d.stats?.ra0 || {}, s5 = d.stats?.rai0 || {};
    document.getElementById('wf2StatHdr').textContent = `Temp ${s2.temp_c ?? '--'}°C · Util ${s2.channel_util_pct ?? '--'}% · RxPER ${s2.rx_per_pct ?? '--'}%`;
    document.getElementById('wf5StatHdr').textContent = `Temp ${s5.temp_c ?? '--'}°C · Util ${s5.channel_util_pct ?? '--'}% · RxPER ${s5.rx_per_pct ?? '--'}%`;
    document.getElementById('wifiRawStat').textContent = `=== ra0 ===\n${s2.raw || ''}\n\n=== rai0 ===\n${s5.raw || ''}`;

    const ctb = document.getElementById('wifiClientsTbody');
    if (!d.clients?.length) {
      ctb.innerHTML = '<tr><td colspan="5">Nenhum cliente Wi-Fi associado no momento.</td></tr>';
    } else {
      ctb.innerHTML = d.clients.map(c => `<tr><td>${c.MACAddress || '-'}</td><td>${c.IPAddress || '-'}</td><td>${c.X_TP_Band || '-'}</td><td>${c.signalStrength || '-'}</td><td>${c.lastDataDownlinkRate || '-'}</td></tr>`).join('');
    }
  } catch (e) { toast('Wi-Fi: ' + e.message, 'err'); }
}

async function saveWifiRadio(iface) {
  try {
    const is2 = iface === 'ra0';
    const updates = is2 ? {
      enable: document.getElementById('w2En').value,
      autoChannelEnable: document.getElementById('w2AutoCh').value,
      channel: document.getElementById('w2Ch').value,
      operatingChannelBandwidth: document.getElementById('w2Bw').value,
      transmitPower: document.getElementById('w2Txp').value,
      operatingStandards: document.getElementById('w2Std').value,
      regulatoryDomain: document.getElementById('w2Reg').value.trim().toUpperCase().padEnd(3, ' '),
      beaconPeriod: document.getElementById('w2Beacon').value,
      DTIMPeriod: document.getElementById('w2Dtim').value,
      RTSThreshold: document.getElementById('w2Rts').value,
      ATFEnable: document.getElementById('w2Atf').value,
    } : {
      enable: document.getElementById('w5En').value,
      autoChannelEnable: document.getElementById('w5AutoCh').value,
      channel: document.getElementById('w5Ch').value,
      operatingChannelBandwidth: document.getElementById('w5Bw').value,
      transmitPower: document.getElementById('w5Txp').value,
      operatingStandards: document.getElementById('w5Std').value,
      regulatoryDomain: document.getElementById('w5Reg').value.trim().toUpperCase().padEnd(3, ' '),
      beaconPeriod: document.getElementById('w5Beacon').value,
      DTIMPeriod: document.getElementById('w5Dtim').value,
      IEEE80211hEnabled: document.getElementById('w5Dfs').value,
      ATFEnable: document.getElementById('w5Atf').value,
    };
    const r = await apiFetch('/api/wifi/radio', { method: 'POST', body: JSON.stringify({ stack: wifiRadioStacks[iface], updates }) });
    if (r.bypass_160mhz) {
      toast(`5G salvo + Bypass 160 MHz aplicado (CH ${r.channel_160} · Centro ${r.cen_ch_160})! Aguarde ~65s de CAC DFS.`, 'ok');
    } else {
      toast(`Wi-Fi ${iface} salvo (${r.success ? 'OK' : 'err ' + r.errorcode})`, r.success ? 'ok' : 'err');
    }
    setTimeout(loadWifiFull, 1500);
  } catch (e) { toast(e.message, 'err'); }
}

function togglePassVis(inputId, btn) {
  const inp = document.getElementById(inputId);
  if (!inp) return;
  const show = inp.type === 'password';
  inp.type = show ? 'text' : 'password';
  if (btn) btn.textContent = show ? 'Ocultar' : 'Ver';
}

async function saveWifiSsid(iface) {
  try {
    const p = iface === 'ra0' ? 'w2' : 'w5';
    const ssid = document.getElementById(p + 'Ssid').value.trim();
    const password = document.getElementById(p + 'Pass').value;
    const mode_enabled = document.getElementById(p + 'SecMode').value;
    const hidden = document.getElementById(p + 'Hidden').checked;
    const isolation = document.getElementById(p + 'Isolate').checked;
    if (!ssid) { toast('Informe o SSID da rede.', 'err'); return; }
    if (mode_enabled !== 'None' && password && password.length < 8) {
      toast('A senha Wi-Fi deve ter pelo menos 8 caracteres.', 'err');
      return;
    }
    const r = await apiFetch('/api/wifi/ssid', {
      method: 'POST',
      body: JSON.stringify({ iface, ssid, password: password || null, mode_enabled, hidden, isolation }),
    });
    const extra = r.reapplied_160mhz ? ' + 160 MHz mantido' : '';
    toast(`Wi-Fi ${iface} atualizado (${ssid}${extra})`, r.success ? 'ok' : 'err');
    setTimeout(loadWifiFull, 1500);
  } catch (e) { toast(e.message, 'err'); }
}

async function iwprivQuick(iface, param, value) {
  try {
    const r = await apiFetch('/api/wifi/iwpriv', { method: 'POST', body: JSON.stringify({ iface, param, value: String(value) }) });
    toast(`${r.cmd} → ${r.output}`, 'ok');
  } catch (e) { toast(e.message, 'err'); }
}
function iwprivBtn(param, value) { iwprivQuick(document.getElementById('iwIface').value, param, value); }
function iwprivCustom() { iwprivQuick(document.getElementById('iwIface').value, document.getElementById('iwParam').value.trim(), document.getElementById('iwVal').value.trim()); }

async function runWifiSurvey(iface) {
  const tb = document.getElementById('wifiSurveyTbody');
  tb.innerHTML = `<tr><td colspan="7">Escaneando espectro ${iface}...</td></tr>`;
  try {
    const r = await apiFetch(`/api/wifi/survey?iface=${iface}`, { method: 'POST' });
    tb.innerHTML = !r.networks.length
      ? '<tr><td colspan="7">Nenhuma rede encontrada.</td></tr>'
      : r.networks.map(n => `<tr><td><b>${n.channel}</b></td><td>${n.ssid || '(oculta)'}</td><td>${n.bssid}</td><td>${n.mode}</td><td>${n.ext_ch}</td><td>${n.security}</td><td>${n.signal}%</td></tr>`).join('');
    const chs = Object.keys(r.channel_counts).map(Number).sort((a, b) => a - b);
    const vals = chs.map(c => r.channel_counts[c]);
    if (wifiSurveyChart) wifiSurveyChart.destroy();
    wifiSurveyChart = new Chart(document.getElementById('wifiSurveyChart'), {
      type: 'bar',
      data: { labels: chs.map(c => 'CH ' + c), datasets: [{ label: `Redes por Canal (${iface})`, data: vals, backgroundColor: iface === 'ra0' ? '#22c55e' : '#38bdf8', borderRadius: 4 }] },
      options: { responsive: true, maintainAspectRatio: false, plugins: { legend: { labels: { color: '#7f91ae' } } }, scales: { x: { ticks: { color: '#7f91ae' } }, y: { ticks: { color: '#7f91ae', stepSize: 1 } } } },
    });
    toast(`Site Survey ${iface}: ${r.count} redes detectadas.`, 'ok');
  } catch (e) { tb.innerHTML = `<tr><td colspan="7">Erro: ${e.message}</td></tr>`; }
}

// --- WebSocket ---
function connectWs() {
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  ws = new WebSocket(`${proto}//${location.host}/ws/telemetry${uiPin ? '?pin=' + encodeURIComponent(uiPin) : ''}`);
  ws.onopen = () => { document.getElementById('dotWs').className = 'dot ok'; document.getElementById('txtWs').textContent = 'Ao vivo'; };
  ws.onmessage = (ev) => {
    const msg = JSON.parse(ev.data);
    if (msg.type === 'telemetry') renderTelemetry(msg.data);
    else if (msg.type === 'ubus') {
      const box = document.getElementById('ubusLog');
      box.textContent = (box.textContent + `[${new Date(msg.event.ts * 1000).toLocaleTimeString('pt-BR', { hour12: false })}] ${msg.event.raw}\n`).slice(-12000);
      box.scrollTop = box.scrollHeight;
    } else if (msg.type === 'error') { document.getElementById('dotWs').className = 'dot warn'; document.getElementById('txtWs').textContent = 'Erro Router'; }
  };
  ws.onclose = () => { document.getElementById('dotWs').className = 'dot bad'; document.getElementById('txtWs').textContent = 'Reconectando'; setTimeout(connectWs, 3000); };
}

// --- Starlink, Radio, Presets, Scanner, MIMO, HW, Comms, Eng, Sessions, Anatel ---
async function activateStarlinkQuick() { await activateStarlinkCustom(); }
async function activateStarlinkCustom() {
  try {
    toast('Armando Modo Starlink D2D + Turbo Attach...');
    const body = {
      earfcn: parseInt(document.getElementById('slEarfcn').value, 10) || 3425,
      plmn: document.getElementById('slPlmn').value.trim() || '72435',
      apn: document.getElementById('slApn').value.trim() || 'zap.vivo.com.br',
      ipv4_only: document.getElementById('slIpv4Only').checked,
      force_plmn: document.getElementById('slForcePlmn').checked,
      fast_pdn: document.getElementById('slFastPdn').checked,
      pause_mobiledog: document.getElementById('slPauseMdog').checked,
      keepalive: document.getElementById('slKeepalive').checked,
    };
    const r = await apiFetch('/api/starlink/activate', { method: 'POST', body: JSON.stringify(body) });
    toast(`Starlink armado no EARFCN ${body.earfcn} (sem PCI)!`, 'ok');
    renderStarlinkBanner(r, lastTel || {});
  } catch (e) { toast(e.message, 'err'); }
}
async function restoreNormalQuick(rat = '5g') {
  try { await apiFetch(`/api/starlink/restore?target_rat=${encodeURIComponent(rat)}`, { method: 'POST' }); toast('Rede normal restaurada!', 'ok'); refreshNow(); }
  catch (e) { toast(e.message, 'err'); }
}
async function triggerFastPdnNow() {
  try { const r = await apiFetch(`/api/starlink/trigger-pdn?apn=${encodeURIComponent(document.getElementById('slApn').value.trim() || 'zap.vivo.com.br')}`, { method: 'POST' }); toast('PDN: ' + (r.output || 'OK'), 'ok'); }
  catch (e) { toast(e.message, 'err'); }
}
async function loadStarlinkHistory() {
  try {
    const r = await apiFetch('/api/starlink/status');
    const tb = document.getElementById('slPassesTbody');
    tb.innerHTML = !r.passes.length ? '<tr><td colspan="10">Nenhuma passagem registrada ainda.</td></tr>'
      : r.passes.map(p => `<tr><td>${p.id}</td><td>${new Date(p.started_at * 1000).toLocaleString('pt-BR')}</td><td>${p.ended_at ? Math.round(p.ended_at - p.started_at) + 's' : 'ativa'}</td><td>${p.earfcn}</td><td>${p.plmn || '-'}</td><td>${(p.pcis || []).join(', ') || '-'}</td><td>${p.best_rsrp ?? '-'}</td><td>${p.best_sinr ?? '-'}</td><td>${p.got_ip ? ' ' + (p.ipv4 || '') : ''}</td><td>${p.attach_ms ?? '-'}</td></tr>`).join('');
  } catch (e) { toast(e.message, 'err'); }
}

async function calcLiveChannel() {
  const v = parseInt(document.getElementById('lckEarfcn').value, 10);
  if (Number.isNaN(v)) return;
  try {
    const r = await apiFetch(`/api/rf/calc?channel=${v}`);
    const p = [];
    if (r.lte) p.push(`4G: ${r.lte.name} (${r.lte.freq_mhz} MHz)`);
    if (r.nr?.bands?.length) p.push(`5G: ${r.nr.freq_mhz} MHz (${r.nr.bands.join(', ')})`);
    document.getElementById('calcLiveOut').textContent = p.join(' | ') || 'Fora das bandas';
  } catch {}
}
async function applyEarfcnLock() {
  try {
    const pciRaw = document.getElementById('lckPci').value.trim();
    const r = await apiFetch('/api/radio/lock-earfcn', { method: 'POST', body: JSON.stringify({ earfcn: parseInt(document.getElementById('lckEarfcn').value, 10), pci: pciRaw === '' ? null : parseInt(pciRaw, 10), rat: parseInt(document.getElementById('lckRat').value, 10), mode: parseInt(document.getElementById('lckMode').value, 10), rat_mode: document.getElementById('lckRatMode').value, cycle: true }) });
    toast(`Lock: ${r.verify}`, 'ok');
  } catch (e) { toast(e.message, 'err'); }
}
async function apply5gLock(enable) {
  try {
    const r = await apiFetch('/api/radio/lock-5g', { method: 'POST', body: JSON.stringify({ enable, nrarfcn: parseInt(document.getElementById('lck5gArfcn').value, 10), pci: parseInt(document.getElementById('lck5gPci').value, 10), band: parseInt(document.getElementById('lck5gBand').value, 10), scs: parseInt(document.getElementById('lck5gScs').value, 10) }) });
    toast('5G Lock: ' + JSON.stringify(r), r.success ? 'ok' : 'err');
  } catch (e) { toast(e.message, 'err'); }
}
async function unlockAll(rat) {
  try { await apiFetch('/api/radio/unlock', { method: 'POST', body: JSON.stringify({ target_rat: rat, restore_bands: true }) }); toast(`Destravado (${rat})!`, 'ok'); window._bandsSynced = false; }
  catch (e) { toast(e.message, 'err'); }
}
async function cycleRadio() { try { await apiFetch('/api/radio/cycle', { method: 'POST' }); toast('CFUN 4→1 OK', 'ok'); } catch (e) { toast(e.message, 'err'); } }
async function applyRat() { try { await apiFetch('/api/radio/rat', { method: 'POST', body: JSON.stringify({ mode: document.getElementById('selRat').value, persist_web: document.getElementById('chkPersistWeb').checked, cycle: true }) }); toast('RAT atualizado!', 'ok'); } catch (e) { toast(e.message, 'err'); } }
async function apply5gOpt() { try { const r = await apiFetch(`/api/radio/5g-opt?opt=${document.getElementById('sel5gOpt').value}`, { method: 'POST' }); toast('E5GOPT → ' + r.resp, 'ok'); } catch (e) { toast(e.message, 'err'); } }

function buildBandChips(sup) {
  const mk = (id, list, pref) => { document.getElementById(id).innerHTML = list.map(n => `<label class="band-chip"><input type="checkbox"value="${n}"onchange="this.parentElement.classList.toggle('checked',this.checked)"/>${pref}${n}</label>`).join(''); };
  mk('lteBandChips', sup.lte, 'B'); mk('nrBandChips', sup.nr, 'N'); mk('umtsBandChips', sup.umts, 'W');
}
function syncBandCheckboxes(bands) {
  const mark = (id, arr) => { const s = new Set((arr || []).map(x => parseInt(x.replace(/^[BNW]/i, ''), 10))); document.querySelectorAll(`#${id} input`).forEach(i => { i.checked = s.has(parseInt(i.value, 10)); i.parentElement.classList.toggle('checked', i.checked); }); };
  mark('lteBandChips', bands.lte); mark('nrBandChips', bands.nr); mark('umtsBandChips', bands.umts);
}
function selectAllBands(v) { document.querySelectorAll('.band-chip input').forEach(i => { i.checked = v; i.parentElement.classList.toggle('checked', v); }); }
async function applyBandLock() {
  const get = id => [...document.querySelectorAll(`#${id} input:checked`)].map(i => parseInt(i.value, 10));
  const lte = get('lteBandChips'), nr = get('nrBandChips'), umts = get('umtsBandChips');
  try { await apiFetch('/api/radio/lock-bands', { method: 'POST', body: JSON.stringify({ lte: lte.length ? lte : null, nr: nr.length ? nr : null, umts: umts.length ? umts : null, cycle: true }) }); toast('Bandas aplicadas!', 'ok'); }
  catch (e) { toast(e.message, 'err'); }
}

function renderPresets(list) {
  document.getElementById('presetsList').innerHTML = list.map(p => `<div class="row"style="justify-content:space-between;padding:7px;background:var(--surface-2);border-radius:8px;border:1px solid var(--border);"><div><b>${p.name}</b><div style="font-size:10.5px;color:var(--muted);">${p.description || ''}</div></div><div class="row"><button class="btn btn-xs btn-primary"onclick="applyPreset(${p.id})"></button><button class="btn btn-xs btn-danger"onclick="deletePreset(${p.id})">x</button></div></div>`).join('');
}
async function applyPreset(id) { try { await apiFetch(`/api/presets/${id}/apply`, { method: 'POST' }); toast('Preset aplicado!', 'ok'); } catch (e) { toast(e.message, 'err'); } }
async function deletePreset(id) { try { renderPresets((await apiFetch(`/api/presets/${id}`, { method: 'DELETE' })).presets); } catch (e) { toast(e.message, 'err'); } }
async function saveCurrentAsPreset() {
  const name = prompt('Nome do preset:'); if (!name) return;
  const earfcn = parseInt(document.getElementById('lckEarfcn').value, 10), pciRaw = document.getElementById('lckPci').value.trim();
  const cfg = { type: 'earfcn', earfcn, pci: pciRaw === '' ? null : parseInt(pciRaw, 10), rat: document.getElementById('lckRatMode').value, mode: parseInt(document.getElementById('lckMode').value, 10) };
  try { renderPresets((await apiFetch('/api/presets', { method: 'POST', body: JSON.stringify({ name, description: `EARFCN ${earfcn} PCI ${cfg.pci ?? 'livre'}`, config: cfg }) })).presets); toast('Preset salvo!', 'ok'); } catch (e) { toast(e.message, 'err'); }
}

async function runBandScan() {
  const out = document.getElementById('scanOut'); out.textContent = 'Varrendo...';
  try {
    const r = await apiFetch(`/api/radio/scan-bands?bands=${encodeURIComponent(document.getElementById('scanBandsIn').value)}&dwell=${document.getElementById('scanDwellIn').value}`, { method: 'POST' });
    let t = ''; for (const [b, cells] of Object.entries(r.results)) { t += `=== B${b} (${cells.length}) ===\n`; cells.forEach(c => { t += `  ${c.is_serving ? 'SERV ' : 'NEIGH'} EARFCN=${c.arfcn} PCI=${c.pci} RSRP=${c.rsrp} SINR=${c.sinr} PLMN=${c.plmn}\n`; }); }
    out.textContent = t || 'Nenhuma célula.';
  } catch (e) { out.textContent = 'Erro: ' + e.message; }
}
async function runOperatorScan() { const out = document.getElementById('scanOut'); out.textContent = 'AT+COPS=?...'; try { out.textContent = (await apiFetch('/api/radio/scan-operators')).raw; } catch (e) { out.textContent = e.message; } }
async function setMimo(tech, mode) { try { const r = await apiFetch('/api/radio/mimo', { method: 'POST', body: JSON.stringify({ tech, mode }) }); toast(`MIMO ${tech} → ${mode}: ${r.verify}`, 'ok'); } catch (e) { toast(e.message, 'err'); } }
async function applyFastDormancy() { try { const r = await apiFetch(`/api/radio/fast-dormancy?param=${encodeURIComponent(document.getElementById('inFdParam').value)}`, { method: 'POST' }); toast('EFD: ' + r.verify, 'ok'); } catch (e) { toast(e.message, 'err'); } }
async function applyPlmn(mode) { try { const r = await apiFetch('/api/radio/plmn', { method: 'POST', body: JSON.stringify({ mode, plmn: document.getElementById('inPlmnManual').value.trim(), rat: 7 }) }); toast('PLMN: ' + r.resp, 'ok'); } catch (e) { toast(e.message, 'err'); } }
async function readApnIa() { try { document.getElementById('apnIaOut').textContent = (await apiFetch('/api/radio/apn-ia')).raw; } catch (e) { toast(e.message, 'err'); } }
async function applyApnIa() { try { const p = parseInt(document.getElementById('selIaPdp').value, 10); document.getElementById('apnIaOut').textContent = (await apiFetch('/api/radio/apn-ia', { method: 'POST', body: JSON.stringify({ apn: document.getElementById('inIaApn').value.trim(), pdp_type: p, roaming_type: p }) })).raw || 'OK'; toast('IA APN salvo!', 'ok'); } catch (e) { toast(e.message, 'err'); } }

async function loadLeds() {
  try {
    const r = await apiFetch('/api/hw/leds');
    document.getElementById('ledsBox').innerHTML = r.leds.map(l => `<div class="row"style="justify-content:space-between;padding:5px 0;border-bottom:1px solid var(--border);"><span class="mono"style="font-size:11.5px;">${l.name}</span><div class="row"><select onchange="setLed('${l.name}',null,this.value)">${l.triggers.map(t => `<option value="${t}" ${t === l.trigger ? 'selected' : ''}>${t}</option>`).join('')}</select><button class="btn btn-xs"onclick="setLed('${l.name}',${l.brightness > 0 ? 0 : l.max_brightness},null)">${l.brightness > 0 ? 'ON' : 'OFF'}</button></div></div>`).join('');
  } catch (e) { toast(e.message, 'err'); }
}
async function setLed(name, brightness, trigger) { try { await apiFetch('/api/hw/leds', { method: 'POST', body: JSON.stringify({ name, brightness, trigger }) }); loadLeds(); } catch (e) { toast(e.message, 'err'); } }
async function ctrlMobiledog(action) { try { const r = await apiFetch(`/api/hw/mobiledog?action=${action}`, { method: 'POST' }); toast(`mobiledog ${action}: ${r.output || 'OK'}`, 'ok'); } catch (e) { toast(e.message, 'err'); } }
async function renewSsh() { try { await apiFetch('/api/hw/ssh-renew?restart=false', { method: 'POST' }); toast('SSH renovado!', 'ok'); } catch (e) { toast(e.message, 'err'); } }
function downloadPcap() {
  const q = `interface=${encodeURIComponent(document.getElementById('pcapIface').value.trim() || 'ccmni2')}&duration=${document.getElementById('pcapDur').value || 10}&bpf=${encodeURIComponent(document.getElementById('pcapBpf').value.trim())}${uiPin ? '&pin=' + encodeURIComponent(uiPin) : ''}`;
  toast('Capturando pacotes .pcap...'); window.open('/api/hw/pcap?' + q, '_blank');
}
async function loadHwNet(k) {
  const o = document.getElementById('hwNetOut'); o.textContent = 'Carregando...';
  try {
    if (k === 'hwnat-binded') o.textContent = (await apiFetch('/api/hw/hwnat?view=binded')).raw;
    else if (k === 'hwnat-unbinded') o.textContent = (await apiFetch('/api/hw/hwnat?view=unbinded')).raw;
    else if (k === 'ifaces') o.textContent = (await apiFetch('/api/hw/interfaces')).raw;
  } catch (e) { o.textContent = e.message; }
}

async function readSms(b) { try { document.getElementById('smsOut').textContent = (await apiFetch(`/api/sms/list?box=${b}`)).raw; } catch (e) { toast(e.message, 'err'); } }
async function sendSms() { try { document.getElementById('smsOut').textContent = (await apiFetch('/api/sms/send', { method: 'POST', body: JSON.stringify({ number: document.getElementById('smsNum').value, text: document.getElementById('smsText').value }) })).raw; } catch (e) { toast(e.message, 'err'); } }
async function sendUssd() { try { document.getElementById('smsOut').textContent = (await apiFetch(`/api/ussd/send?code=${encodeURIComponent(document.getElementById('ussdCode').value)}`, { method: 'POST' })).raw; } catch (e) { toast(e.message, 'err'); } }
async function loadSimInfo() { try { document.getElementById('simVoiceOut').textContent = JSON.stringify(await apiFetch('/api/sim/info'), null, 2); } catch (e) { toast(e.message, 'err'); } }
async function readSimEf() { try { document.getElementById('simVoiceOut').textContent = (await apiFetch(`/api/sim/ef?file_id=${encodeURIComponent(document.getElementById('simEfId').value)}`)).raw; } catch (e) { toast(e.message, 'err'); } }
async function testGnss() { try { document.getElementById('simVoiceOut').textContent = (await apiFetch('/api/gnss/test')).raw; } catch (e) { toast(e.message, 'err'); } }
async function voiceAct(a) { try { document.getElementById('simVoiceOut').textContent = (await apiFetch('/api/voice', { method: 'POST', body: JSON.stringify({ action: a, param: document.getElementById('voiceNum').value }) })).raw; } catch (e) { toast(e.message, 'err'); } }

function quickAt(c) { document.getElementById('engAtCmd').value = c; sendEngAt(); }
async function sendEngAt() {
  const cmd = document.getElementById('engAtCmd').value.trim();
  const run = async () => { const r = await apiFetch('/api/eng/at', { method: 'POST', body: JSON.stringify({ cmd, via_mobile_cli: document.getElementById('engAtViaMobile').checked }) }); document.getElementById('engAtOut').textContent = `> ${r.cmd}\n${r.output}`; };
  if (/(AT\+ESBP=6|AT\+CFUN=0|AT%FACTORY|AT\+EGMR=1|AT\+ESMLCK)/i.test(cmd)) confirmDanger(`Executar AT sensível: ${cmd}?`, run);
  else try { await run(); } catch (e) { toast(e.message, 'err'); }
}
async function sendTr181() {
  const op = document.getElementById('trOp').value, oid = document.getElementById('trOid').value.trim();
  const run = async () => { const r = await apiFetch('/api/eng/tr181', { method: 'POST', body: JSON.stringify({ oid, operation: op, data: JSON.parse(document.getElementById('trData').value || '{}') }) }); document.getElementById('trOut').textContent = JSON.stringify(r, null, 2); };
  if (op === 'so') confirmDanger(`Escrever (SET) em ${oid}?`, run); else try { await run(); } catch (e) { toast(e.message, 'err'); }
}
async function runEsbp(action) { try { document.getElementById('trOut').textContent = (await apiFetch('/api/eng/esbp', { method: 'POST', body: JSON.stringify({ action, name: document.getElementById('esbpName').value.trim(), value: document.getElementById('esbpVal').value.trim() || null }) })).output; } catch (e) { toast(e.message, 'err'); } }

function renderSessions(list) {
  const pinQ = uiPin ? `&pin=${encodeURIComponent(uiPin)}` : '';
  document.getElementById('sessionsTbody').innerHTML = (list || []).slice(0, 8).map(s => `<tr><td>${s.id}</td><td>${s.name}</td><td>${s.sample_count}</td><td><a class="btn btn-xs"href="/api/sessions/${s.id}/export?fmt=csv${pinQ}">CSV</a> <a class="btn btn-xs"href="/api/sessions/${s.id}/export?fmt=jsonl${pinQ}">JSONL</a></td></tr>`).join('');
}
async function toggleRecording() {
  try {
    if (recordingId) { const r = await apiFetch('/api/sessions/stop', { method: 'POST' }); recordingId = null; document.getElementById('btnRec').textContent = 'Gravar'; document.getElementById('btnRec').classList.remove('btn-danger'); renderSessions(r.sessions); toast('Sessão salva!', 'ok'); }
    else { const name = prompt('Nome da sessão:', 'Sessão ' + new Date().toLocaleTimeString('pt-BR')) || 'Sessão RF'; const r = await apiFetch(`/api/sessions/start?name=${encodeURIComponent(name)}`, { method: 'POST' }); recordingId = r.session_id; document.getElementById('btnRec').textContent = ' #' + recordingId; document.getElementById('btnRec').classList.add('btn-danger'); renderSessions(r.sessions); }
  } catch (e) { toast(e.message, 'err'); }
}

// --- Anatel Map ---
function initMapIfNeeded() {
  if (map) return;
  map = L.map('anatelMap').setView(antennaCoords || [-29.68, -53.80], antennaCoords ? 13 : 6);
  L.tileLayer('https://{s}.tile.openstreetmap.org/{z}/{x}/{y}.png', { maxZoom: 19, attribution: '&copy; OSM · Anatel' }).addTo(map);
  sectorsLayer = L.layerGroup().addTo(map); sitesLayer = L.layerGroup().addTo(map);
  if (antennaCoords) placeAntennaMarker(antennaCoords[0], antennaCoords[1]);
  map.on('contextmenu', async (e) => {
    const lat = e.latlng.lat.toFixed(6), lon = e.latlng.lng.toFixed(6);
    placeAntennaMarker(parseFloat(lat), parseFloat(lon));
    await apiFetch('/api/settings', { method: 'POST', body: JSON.stringify({ antenna_lat: lat, antenna_lon: lon }) });
    toast(`Antena definida em ${lat}, ${lon}`, 'ok'); loadMapSites();
  });
  map.on('moveend', () => { if (map.getZoom() >= 11) loadMapSites(); });
  loadMapSites();
}
function placeAntennaMarker(lat, lon) {
  antennaCoords = [lat, lon]; if (!map) return;
  if (antennaMarker) map.removeLayer(antennaMarker);
  antennaMarker = L.circleMarker([lat, lon], { radius: 9, color: '#fff', fillColor: '#22c55e', fillOpacity: 0.95, weight: 2 }).bindPopup(`<b>Minha Antena NX620v</b><br>${lat}, ${lon}`).addTo(map);
}
function centerOnAntenna() { if (!antennaCoords) { toast('Defina a antena em  ou clique direito no mapa.', 'err'); return; } initMapIfNeeded(); map.setView(antennaCoords, 13); loadMapSites(); }
function opColor(e) { const u = (e || '').toUpperCase(); for (const [k, c] of Object.entries(OP_COLORS)) if (u.includes(k)) return c; return '#94a3b8'; }
function sectorPolygon(lat, lon, az, bw, r) {
  const pts = [[lat, lon]];
  for (let a = az - bw / 2; a <= az + bw / 2; a += Math.max(5, bw / 8)) {
    const rad = (a * Math.PI) / 180;
    pts.push([lat + (r * Math.cos(rad)) / 111320, lon + (r * Math.sin(rad)) / (111320 * Math.cos((lat * Math.PI) / 180))]);
  }
  pts.push([lat, lon]); return pts;
}
async function loadMapSites() {
  if (!map) return;
  const b = map.getBounds(), p = new URLSearchParams({ south: b.getSouth().toFixed(5), north: b.getNorth().toFixed(5), west: b.getWest().toFixed(5), east: b.getEast().toFixed(5), limit: '700' });
  const op = document.getElementById('fltOp').value, tech = document.getElementById('fltTech').value, band = document.getElementById('fltBand').value.trim(), search = document.getElementById('fltSearch').value.trim();
  if (op) p.set('operator', op); if (tech) p.set('tech', tech); if (band) p.set('band', band);
  if (search) { ['south','north','west','east'].forEach(k => p.delete(k)); p.set('search', search); }
  if (document.getElementById('fltMassive').checked) p.set('massive_mimo', 'true');
  try {
    const r = await apiFetch('/api/anatel/sites?' + p.toString());
    sitesLayer.clearLayers(); sectorsLayer.clearLayers();
    const bounds = [];
    r.sites.forEach(s => {
      const col = opColor(s.entity);
      const hb = s.techs.map(t => `<b>${t.tech}</b>: ${t.bands.map(x => `${x.band}${x.nr_mode ? '(' + x.nr_mode + ')' : ''}`).join(', ')}`).join('<br>');
      const m = L.circleMarker([s.lat, s.lon], { radius: s.has_massive_mimo ? 7 : 5, color: '#060911', fillColor: col, fillOpacity: 0.92, weight: 1.5 });
      m.bindPopup(`<b>${s.entity}</b> (#${s.station_id}) ${s.has_massive_mimo ? '<span style="color:#22c55e;">[mMIMO]</span>' : ''}<br>${s.city}/${s.uf}<br><small>${s.address || ''}</small><br>${hb}`);
      m.on('click', () => {
        sectorsLayer.clearLayers();
        s.techs.forEach(t => (t.sectors || []).forEach(sec => L.polygon(sectorPolygon(s.lat, s.lon, sec.azimuth, sec.beamwidth || 65, 900), { color: col, weight: 1, fillOpacity: 0.18 }).bindTooltip(`${t.tech} Az ${sec.azimuth}°`).addTo(sectorsLayer)));
      });
      m.addTo(sitesLayer); bounds.push([s.lat, s.lon]);
    });
    if (search && bounds.length) map.fitBounds(bounds.slice(0, 50), { maxZoom: 14 });
  } catch (e) { toast(e.message, 'err'); }
}
function renderEstimatedTowers(towers) {
  const html = !towers.length ? '<span style="color:var(--muted);">Nenhuma ERB compatível encontrada em 15 km.</span>'
    : towers.map((t, i) => `<div style="padding:5px 0;border-bottom:1px solid var(--border);"><b>#${i + 1} ${t.entity}</b> (#${t.station_id}) · <span class="badge">${t.distance_km} km</span> · Az ${t.bearing_from_user}° ${t.has_massive_mimo ? '<span class="badge badge-5g">mMIMO</span>' : ''}<div class="mono"style="font-size:10.5px;color:var(--muted);">${t.city}/${t.uf} · Bandas: ${t.bands_text} · Score ${t.score}</div></div>`).join('');
  document.getElementById('estTowerBox').innerHTML = html; document.getElementById('mapEstimateList').innerHTML = html;
}
async function syncAnatel() {
  const uf = document.getElementById('anatelSyncUf').value;
  try { await apiFetch('/api/anatel/sync', { method: 'POST', body: JSON.stringify({ ufs: uf ? [uf] : null }) }); toast('Sync Anatel iniciado...', 'ok'); pollAnatelSync(); }
  catch (e) { toast(e.message, 'err'); }
}
function pollAnatelSync() {
  clearInterval(syncPollTimer);
  syncPollTimer = setInterval(async () => {
    try {
      const r = await apiFetch('/api/anatel/status');
      document.getElementById('anatelStats').textContent = `${r.db.total_sites.toLocaleString('pt-BR')} ERBs (${r.db.ufs.length} UFs)`;
      document.getElementById('anatelSyncPhase').textContent = r.sync.running ? `${r.sync.phase} (${Math.round(r.sync.progress * 100)}%)` : (r.sync.error ? 'Erro: ' + r.sync.error : r.sync.phase);
      if (!r.sync.running) { clearInterval(syncPollTimer); if (!r.sync.error && map) loadMapSites(); }
    } catch { clearInterval(syncPollTimer); }
  }, 1200);
}

function openSettingsModal() { document.getElementById('settingsModal').classList.add('open'); }
async function saveSettings() {
  const body = { router_host: document.getElementById('cfgHost').value.trim(), antenna_lat: document.getElementById('cfgLat').value.trim(), antenna_lon: document.getElementById('cfgLon').value.trim(), poll_interval_sec: parseFloat(document.getElementById('cfgPoll').value) || 2.0 };
  const ap = document.getElementById('cfgAdminPass').value; if (ap) body.admin_pass = ap;
  const pn = document.getElementById('cfgPin').value; if (pn !== '••••') body.ui_pin = pn;
  try { await apiFetch('/api/settings', { method: 'POST', body: JSON.stringify(body) }); if (body.antenna_lat && body.antenna_lon) placeAntennaMarker(parseFloat(body.antenna_lat), parseFloat(body.antenna_lon)); closeModal('settingsModal'); toast('Configurações salvas!', 'ok'); }
  catch (e) { toast(e.message, 'err'); }
}
async function refreshNow() { try { renderTelemetry(await apiFetch('/api/telemetry?fresh=true')); } catch (e) { toast(e.message, 'err'); } }

// --- Bootstrap ---
async function bootstrap() {
  try {
    const data = await apiFetch('/api/bootstrap');
    const s = data.settings || {};
    document.getElementById('cfgHost').value = s.router_host || '192.168.1.1';
    document.getElementById('cfgLat').value = s.antenna_lat || '';
    document.getElementById('cfgLon').value = s.antenna_lon || '';
    document.getElementById('cfgPoll').value = s.poll_interval_sec || '2.0';
    if (s.antenna_lat && s.antenna_lon) antennaCoords = [parseFloat(s.antenna_lat), parseFloat(s.antenna_lon)];

    document.getElementById('slEarfcn').value = s.starlink_earfcn || '3425';
    document.getElementById('slPlmn').value = s.starlink_plmn || '72435';
    document.getElementById('slApn').value = s.starlink_apn || 'zap.vivo.com.br';
    document.getElementById('slIpv4Only').checked = s.starlink_ipv4_only !== '0';
    document.getElementById('slForcePlmn').checked = s.starlink_force_plmn === '1';
    document.getElementById('slFastPdn').checked = s.starlink_fast_pdn !== '0';
    document.getElementById('slPauseMdog').checked = s.starlink_pause_mobiledog !== '0';
    document.getElementById('slKeepalive').checked = s.starlink_keepalive !== '0';

    const fc = data.fan?.config || {};
    document.getElementById('fanLowT').value = fc.temp_low ?? 55;
    document.getElementById('fanMidT').value = fc.temp_mid ?? 65;
    document.getElementById('fanTurboT').value = fc.temp_turbo ?? 72;
    document.getElementById('fanHyst').value = fc.hysteresis ?? 3;

    document.getElementById('anatelSyncUf').innerHTML = '<option value="">BRASIL TODO (~118k ERBs)</option>' + data.ufs.map(u => `<option value="${u}">${u}</option>`).join('');
    document.getElementById('anatelStats').textContent = `${data.anatel.total_sites.toLocaleString('pt-BR')} ERBs (${data.anatel.ufs.length} UFs)`;

    buildBandChips(data.supported_bands);
    renderPresets(data.presets);
    renderSessions(data.sessions);
    recordingId = data.recording_session_id;
    if (recordingId) { document.getElementById('btnRec').textContent = ' #' + recordingId; document.getElementById('btnRec').classList.add('btn-danger'); }
    if (data.wifi_160_guard) renderWifi160Guard(data.wifi_160_guard);
    if (data.boot_reapply) renderBootReapply(data.boot_reapply);
    if (data.boot_all) renderBootAll(data.boot_all);
    if (data.fan && typeof data.fan.boot_reapply === 'boolean') {
      const cf = document.getElementById('chkFanBootReapply');
      if (cf) cf.checked = data.fan.boot_reapply;
    }
    if (data.telemetry?.ts) renderTelemetry(data.telemetry);
    connectWs();
  } catch (e) { if (!e.message.includes('PIN')) toast('Bootstrap: ' + e.message, 'err'); }
}

// --- Force 160 MHz + Persistent Auto-Enforce Guard (MT7915) ---
let lastGuard160 = { enabled: false, channel: 36 };

function renderWifi160Guard(g) {
  if (!g) return;
  lastGuard160 = g;
  const b = document.getElementById('wf5GuardBadge');
  const btn = document.getElementById('btnToggleGuard160');
  const cntTxt = g.reapplied_count ? ` · Reaplicado ${g.reapplied_count}x` : '';
  if (b) {
    b.textContent = g.enabled ? `Guard 160M: ON (CH ${g.channel}${cntTxt})` : 'Guard 160M: OFF';
    b.className = 'badge ' + (g.enabled ? 'badge-sat' : '');
  }
  if (btn) {
    btn.textContent = g.enabled ? 'Desativar Guard 160M' : 'Ativar Guard 160M';
    btn.className = 'btn btn-xs ' + (g.enabled ? 'btn-good' : '');
  }
  const d5 = g.driver_5g || {};
  if (d5.is_160mhz) {
    const nc5 = document.getElementById('ncW5Main');
    if (nc5) nc5.textContent = `CH ${d5.channel || g.channel} · 160MHz`;
  }
}

async function forceWifi160(ch = 36) {
  try {
    document.getElementById('iwIface').value = 'rai0';
    const r = await apiFetch('/api/wifi/force-160', { method: 'POST', body: JSON.stringify({ channel: ch, enable_guard: true }) });
    renderWifi160Guard(r.guard);
    apiFetch('/api/suites/boot-all').then(ba => { if (ba.boot_all) renderBootAll(ba.boot_all); }).catch(() => {});
    toast(`160 MHz (2x2 2402 Mbps) ativado em rai0 CH ${r.channel} (Centro ${r.cen_ch}) + Auto-Reenforco ATIVO! Aguarde ~65s de CAC DFS.`, 'ok');
    setTimeout(loadWifiFull, 1200);
  } catch (e) { toast(e.message, 'err'); }
}

async function toggleWifi160Guard() {
  try {
    const chVal = parseInt(document.getElementById('w5Ch').value, 10);
    const ch = (chVal >= 100 && chVal <= 128) ? 100 : 36;
    const g = await apiFetch('/api/wifi/guard-160', { method: 'POST', body: JSON.stringify({ enabled: !lastGuard160.enabled, channel: ch }) });
    renderWifi160Guard(g);
    const ba = await apiFetch('/api/suites/boot-all');
    if (ba.boot_all) renderBootAll(ba.boot_all);
    toast(`Auto-Reenforco 160 MHz: ${g.enabled ? 'ATIVADO (CH ' + g.channel + ')' : 'DESATIVADO'}`, 'ok');
  } catch (e) { toast(e.message, 'err'); }
}

// --- Privacidade: Desativar / Reverter Telemetria Externa & Auto-Upgrade ---
function renderPrivacyStatus(st) {
  if (!st) return;
  const badge = document.getElementById('privStateBadge');
  if (badge) {
    badge.textContent = st.locked ? 'TELEMETRIA BLOQUEADA' : 'PADRAO DE FABRICA';
    badge.className = 'badge ' + (st.locked ? 'badge-sat' : 'badge-5g');
  }
  const tr = st.tr181 || {};
  const trBox = document.getElementById('privTr181Badges');
  if (trBox) {
    const items = [
      ['CWMP (TR-069)', tr.enableCWMP],
      ['PeriodicInform', tr.periodicInformEnable],
      ['FwCheck', tr.fwCheckEnable],
      ['FwAutoUpgrade', tr.fwAutoUpgradeEnable],
      ['FwForceUpgrade', tr.fwForceUpgradeEnable],
      ['BulkData', tr.bulkDataEnable],
    ];
    trBox.innerHTML = items.map(([k, v]) => {
      const off = String(v) === '0';
      return `<span class="badge ${off ? 'badge-sat' : 'badge-5g'}">${k}: ${off ? 'OFF' : (v ?? '-')}</span>`;
    }).join('');
  }
  const dBox = document.getElementById('privDaemonsBadges');
  if (dBox) {
    dBox.innerHTML = (st.daemons || []).map(dm => {
      const cls = (!dm.running || dm.paused) ? 'badge badge-sat' : 'badge badge-5g';
      const lbl = !dm.running ? 'OFF' : (dm.paused ? 'PAUSED' : 'ON');
      return `<span class="${cls}">${dm.name}: ${lbl}</span>`;
    }).join('');
  }
}

async function loadPrivacyStatus() {
  try {
    renderPrivacyStatus(await apiFetch('/api/suites/privacy'));
  } catch (e) { toast('Privacidade: ' + e.message, 'err'); }
}

async function disableExternalTelemetry() {
  try {
    toast('Desativando telemetria TP-Link Cloud / CWMP / TR-369 e auto-updates...');
    const r = await apiFetch('/api/suites/privacy/disable', { method: 'POST' });
    renderPrivacyStatus(r.status);
    toast('Telemetria externa e atualizacoes automaticas DESATIVADAS (snapshot salvo para reversao).', 'ok');
  } catch (e) { toast(e.message, 'err'); }
}

async function revertExternalTelemetry() {
  try {
    toast('Revertendo telemetria e auto-updates para o estado salvo...');
    const r = await apiFetch('/api/suites/privacy/revert', { method: 'POST' });
    renderPrivacyStatus(r.status);
    toast('Telemetria externa e daemons restaurados com sucesso.', 'ok');
  } catch (e) { toast(e.message, 'err'); }
}

// --- Auto-Reaplicação Pós-Reboot (CPU Governor, HWNAT, LEDs ETH, Pausa Telemetria) ---
function renderThrottling(tr) {
  if (!tr) return;
  const pill = document.getElementById('pillThrottle');
  const sub = document.getElementById('tileThrotSub');
  const badge = document.getElementById('hwThrotBadge');
  const cap = document.getElementById('hwThrotCpuCap');
  const grid = document.getElementById('throtGrid');

  const st = tr.state || 'normal';
  const activeCnt = tr.active_count ?? 0;
  const tot = tr.total_devices ?? 0;
  const activeTxt = (tr.active_labels || []).join(', ');
  const warnTxt = (tr.trm_warnings || []).join(' · ');

  if (pill) {
    if (st === 'throttling') {
      pill.textContent = `Throt: ATIVO (${activeCnt}/${tot})`;
      pill.style.borderColor = 'var(--bad)';
      pill.style.color = 'var(--bad)';
      pill.title = 'Thermal throttling ativo no kernel: ' + activeTxt;
    } else if (st === 'warning') {
      pill.textContent = 'Throt: TRM ALERTA';
      pill.style.borderColor = 'var(--warn)';
      pill.style.color = 'var(--warn)';
      pill.title = 'Alerta TRM (/etc/thermal.conf): ' + warnTxt;
    } else {
      pill.textContent = `Throt: OK (0/${tot})`;
      pill.style.borderColor = '';
      pill.style.color = 'var(--good)';
      pill.title = 'Sem thermal throttling ativo nos 9 cooling_devices nativos do kernel';
    }
  }

  if (sub) {
    if (st === 'throttling') {
      sub.textContent = 'THROTTLE: ' + activeTxt;
      sub.style.color = 'var(--bad)';
    } else if (st === 'warning') {
      sub.textContent = 'TRM Alerta: ' + warnTxt;
      sub.style.color = 'var(--warn)';
    } else {
      sub.textContent = `Throttling: OK (0/${tot})`;
      sub.style.color = 'var(--good)';
    }
  }

  if (badge) {
    if (st === 'throttling') {
      badge.textContent = `THROTTLING ATIVO (${activeCnt}/${tot})`;
      badge.className = 'badge badge-bad';
    } else if (st === 'warning') {
      badge.textContent = 'TRM ALERTA';
      badge.className = 'badge badge-warn';
    } else {
      badge.textContent = `OK · SEM THROTTLING (0/${tot})`;
      badge.className = 'badge badge-serv';
    }
  }

  if (cap) {
    const curM = tr.cpu_scaling_max_mhz ?? '--';
    const hwM = tr.cpu_hw_max_mhz ?? '--';
    const capTag = tr.cpu_capped ? ' [LIMITADO]' : '';
    cap.textContent = `CPU Teto: ${curM}/${hwM} MHz${capTag} · Trips: CPU 95°C · PA TX 97°C · MD 5G 110°C · HW Reboot 122°C`;
    cap.style.color = tr.cpu_capped ? 'var(--bad)' : 'var(--muted)';
  }

  if (grid && Array.isArray(tr.devices)) {
    grid.innerHTML = tr.devices.map(d => {
      const cls = d.active ? 'sig-bad' : 'sig-good';
      const stLbl = d.active ? `ATIVO ${d.cur_state}/${d.max_state}` : `0/${d.max_state}`;
      const bdr = d.active ? 'border-color:var(--bad);' : '';
      return `<div class="therm-item" style="${bdr}" title="${d.id} (${d.type}) · Trip: ${d.trip || '-'}">`
        + `<div class="therm-name">${d.label}</div>`
        + `<div class="therm-val ${cls}" style="font-size:13px;">${stLbl}</div>`
        + `<div style="font-size:9.5px;color:var(--muted);margin-top:2px;">${d.trip || d.type}</div>`
        + `</div>`;
    }).join('');
  }
}

function renderBootReapply(br) {
  if (!br) return;
  const chk = document.getElementById('chkBootReapply');
  if (chk) chk.checked = Boolean(br.enabled);
  const st = document.getElementById('stBootReapply');
  if (st) {
    const sv = br.saved || {};
    const parts = [];
    if (sv.cpu_governor) parts.push(`CPU=${sv.cpu_governor}`);
    if (sv.hwnat_enabled) parts.push(`HWNAT=${sv.hwnat_enabled === '1' ? 'ON' : 'OFF'}`);
    if (sv.eth_led) parts.push(`ETH_LED=${sv.eth_led === '1' ? 'ON' : 'OFF'}`);
    if (sv.privacy_locked) parts.push('Telemetria=PAUSED');
    const prof = parts.length ? parts.join(' · ') : 'nenhum ajuste salvo ainda';
    const cnt = br.reapply_count ? ` | Reaplicado ${br.reapply_count}x` : '';
    st.textContent = `Auto-reaplicacao pos-reboot: ${br.enabled ? 'ON' : 'OFF'} (${prof}${cnt})`;
    st.style.color = br.enabled ? 'var(--good)' : 'var(--muted)';
  }
}

async function toggleBootReapply() {
  try {
    const enabled = document.getElementById('chkBootReapply').checked;
    const br = await apiFetch('/api/suites/boot-reapply', { method: 'POST', body: JSON.stringify({ enabled }) });
    renderBootReapply(br);
    if (br.boot_all) renderBootAll(br.boot_all);
    toast(`Reaplicar no Boot: ${br.enabled ? 'ATIVADO' : 'DESATIVADO'}`, 'ok');
  } catch (e) { toast(e.message, 'err'); }
}

async function toggleFanBootReapply() {
  try {
    const enabled = document.getElementById('chkFanBootReapply').checked;
    const r = await apiFetch('/api/fan/boot-reapply', { method: 'POST', body: JSON.stringify({ enabled }) });
    if (r.boot_all) renderBootAll(r.boot_all);
    toast(`Cooler pos-boot: ${enabled ? 'ATIVADO' : 'DESATIVADO'}`, 'ok');
  } catch (e) { toast(e.message, 'err'); }
}

let lastBootAll = { all_enabled: false, any_enabled: false, active_count: 0, total: 3, items: {} };

function renderBootAll(ba) {
  if (!ba) return;
  lastBootAll = ba;
  const btn = document.getElementById('btnBootAll');
  if (!btn) return;
  const cnt = ba.active_count ?? 0;
  const tot = ba.total ?? 3;
  btn.classList.remove('btn-good', 'btn-warn');
  if (ba.all_enabled) {
    btn.textContent = `Boot: ON (${cnt}/${tot})`;
    btn.classList.add('btn-good');
  } else if (ba.any_enabled) {
    btn.textContent = `Boot: ${cnt}/${tot}`;
    btn.classList.add('btn-warn');
  } else {
    btn.textContent = `Boot: OFF (0/${tot})`;
  }
  const it = ba.items || {};
  btn.title = `Toggle mestre Aplicar no Boot (clique para ${ba.all_enabled ? 'DESATIVAR todos' : 'ATIVAR todos'}): Sistema=${it.system ? 'ON' : 'OFF'} | Wi-Fi 160M=${it.wifi_160 ? 'ON' : 'OFF'} | Cooler=${it.fan ? 'ON' : 'OFF'}`;
}

async function toggleAllBootReapply() {
  try {
    const target = !lastBootAll.all_enabled;
    const r = await apiFetch('/api/suites/boot-all', { method: 'POST', body: JSON.stringify({ enabled: target }) });
    if (r.boot_reapply) renderBootReapply(r.boot_reapply);
    if (r.wifi_160_guard) renderWifi160Guard(r.wifi_160_guard);
    if (r.fan && typeof r.fan.boot_reapply === 'boolean') {
      const cf = document.getElementById('chkFanBootReapply');
      if (cf) cf.checked = r.fan.boot_reapply;
    }
    if (r.boot_all) renderBootAll(r.boot_all);
    toast(`Todos os toggles pos-boot (Sistema, 160 MHz, Cooler): ${target ? 'ATIVADOS (3/3)' : 'DESATIVADOS (0/3)'}`, 'ok');
  } catch (e) { toast(e.message, 'err'); }
}

function confirmRevertAllMods() {
  const msg = 'REVERTER TODOS OS MODS para o padrao original?\n\n'
    + '- Remove locks RF (EARFCN, PCI 4G/5G, bandas, PLMN, EPRATL)\n'
    + '- Restaura 5G Preferred (Auto), 5G SA+NSA, MIMO 4x4, CEMODE=2, mobiledog e ciclo RF\n'
    + '- Volta Wi-Fi 5G para 80 MHz padrao e religa 2.4G/5G (preserva seu SSID e senha)\n'
    + '- Devolve cooler ao thermal_engine de fabrica\n'
    + '- Restaura CPU schedutil, HWNAT ON, LEDs ETH ON e telemetria/daemons originais\n'
    + '- Desativa todos os toggles de reaplicacao no boot (0/3)';
  confirmDanger(msg, executeRevertAllMods);
}

async function executeRevertAllMods() {
  try {
    toast('Revertendo todos os mods de RF, Wi-Fi, cooler, kernel e telemetria...');
    const r = await apiFetch('/api/suites/revert-all', { method: 'POST' });
    if (r.boot_reapply) renderBootReapply(r.boot_reapply);
    if (r.wifi_160_guard) renderWifi160Guard(r.wifi_160_guard);
    if (r.boot_all) renderBootAll(r.boot_all);
    if (r.fan && typeof r.fan.boot_reapply === 'boolean') {
      const cf = document.getElementById('chkFanBootReapply');
      if (cf) cf.checked = r.fan.boot_reapply;
    }
    const fails = Object.entries(r.steps || {}).filter(([, v]) => !v.ok).map(([k]) => k);
    if (fails.length) {
      toast('Reversao parcial concluida (falhas em: ' + fails.join(', ') + ')', 'err');
    } else {
      toast('Todos os mods revertidos para o padrao original com sucesso!', 'ok');
    }
    refreshNow();
    loadWifiFull();
    loadSuitesOverview();
    loadPrivacyStatus();
  } catch (e) { toast('Erro ao reverter mods: ' + e.message, 'err'); }
}

async function runBootReapplyNow() {
  try {
    const br = await apiFetch('/api/suites/boot-reapply/run', { method: 'POST' });
    renderBootReapply(br);
    toast('Perfil salvo reaplicado: ' + ((br.last_actions || []).join(', ') || 'nenhum item pendente'), 'ok');
    loadSuitesOverview();
  } catch (e) { toast(e.message, 'err'); }
}

// --- Google-style Autocomplete Engine ---
const AC_IWPRIV = [
  { cmd: 'VhtBw', val: '2', hint: '0|1|2|3', cat: 'BW/160M', desc: 'Largura VHT/HE: 0=20/40MHz, 1=80MHz (4×4), 2=160MHz (2×2 MT7915!), 3=80+80MHz', values: [
    { cmd: '2', cat: '160M', desc: '160 MHz contíguo (2×2 = 2402 Mbps em clientes 2×2; usa DFS CAC 65s)' },
    { cmd: '1', cat: '80M', desc: '80 MHz padrão (4×4 = 2402 Mbps / 2×2 = 1201 Mbps)' },
    { cmd: '0', cat: '20/40', desc: '20/40 MHz apenas' },
    { cmd: '3', cat: '80+80', desc: '80+80 MHz não-contíguo' },
  ]},
  { cmd: 'HtBw', val: '1', hint: '0 | 1', cat: 'BW', desc: 'Largura HT base: 0=20 MHz fixo, 1=20/40 MHz (obrigatório=1 para 80/160 MHz)', values: [
    { cmd: '1', cat: '40M', desc: 'Habilita 20/40 MHz (necessário para 80/160 MHz)' },
    { cmd: '0', cat: '20M', desc: 'Força 20 MHz' },
  ]},
  { cmd: 'Channel', val: '36', hint: '1-13 / 36-165', cat: 'RF', desc: 'Troca canal instantaneamente (160 MHz: use 36 [36–64] ou 100 [100–128])', values: [
    { cmd: '36', cat: '5G', desc: 'Canal 36 UNII-1 (bloco 160 MHz: 36–64, centro 50)' },
    { cmd: '48', cat: '5G', desc: 'Canal 48 UNII-1 (80 MHz sem DFS)' },
    { cmd: '100', cat: '5G DFS', desc: 'Canal 100 UNII-2e (bloco 160 MHz: 100–128, centro 114)' },
    { cmd: '149', cat: '5G', desc: 'Canal 149 UNII-3 (alta potência sem DFS)' },
    { cmd: '1', cat: '2.4G', desc: 'Canal 1 (2412 MHz)' },
    { cmd: '6', cat: '2.4G', desc: 'Canal 6 (2437 MHz)' },
    { cmd: '11', cat: '2.4G', desc: 'Canal 11 (2462 MHz)' },
  ]},
  { cmd: 'TxPower', val: '100', hint: '1..100', cat: 'RF', desc: 'Potência TX em percentual ao vivo (1% a 100%, sem reiniciar rádio)', values: [
    { cmd: '100', cat: 'MAX', desc: '100% — potência máxima da tabela SKU' },
    { cmd: '75', cat: 'ALTO', desc: '75% — reduz calor e mantém bom alcance' },
    { cmd: '50', cat: 'MÉDIO', desc: '50% — ambientes pequenos / testes próximos' },
    { cmd: '25', cat: 'BAIXO', desc: '25% — configuração padrão de fábrica atual' },
  ]},
  { cmd: 'CountryCode', val: 'US', hint: 'BR|US|DE|JP', cat: 'Reg', desc: 'Código regulatório ao vivo (altera limites EIRP e canais disponíveis)', values: [
    { cmd: 'BR', cat: 'ANATEL', desc: 'Brasil — canais 1–13, 36–64, 100–144, 149–165' },
    { cmd: 'US', cat: 'FCC', desc: 'Estados Unidos — alta potência UNII-1/UNII-3' },
    { cmd: 'DE', cat: 'ETSI', desc: 'Alemanha / União Europeia (CE)' },
    { cmd: 'JP', cat: 'TELEC', desc: 'Japão' },
  ]},
  { cmd: 'WirelessMode', val: '17', hint: '9|14|16|17', cat: '802.11ax', desc: 'Modo PHY: 9=bgn, 14=a/n/ac, 16=b/g/n/ax (2.4G), 17=a/n/ac/ax (5G)', values: [
    { cmd: '17', cat: '5G AX', desc: '802.11a/n/ac/ax (Wi-Fi 6 5 GHz)' },
    { cmd: '16', cat: '2.4G AX', desc: '802.11b/g/n/ax (Wi-Fi 6 2.4 GHz)' },
    { cmd: '14', cat: '5G AC', desc: '802.11a/n/ac (sem AX)' },
    { cmd: '9', cat: '2.4G N', desc: '802.11b/g/n (sem AX)' },
  ]},
  { cmd: 'MuOfdma', val: '1', hint: '0 | 1', cat: 'Wi-Fi 6', desc: 'Habilita/desabilita MU-OFDMA (múltiplos usuários simultâneos por subportadora)' },
  { cmd: 'twtsupport', val: '1', hint: '0 | 1', cat: 'Wi-Fi 6', desc: 'Target Wake Time (economia de bateria Wi-Fi 6)' },
  { cmd: 'bsscolor', val: '1', hint: '1..63', cat: 'Wi-Fi 6', desc: 'BSS Coloring (1–63) para reutilização espacial e menos interferência co-canal' },
  { cmd: 'ETxBfEnCond', val: '1', hint: '0 | 1', cat: 'Beamform', desc: 'Explicit Tx Beamforming (melhora alcance/throughput em 5 GHz)' },
  { cmd: 'ITxBfEn', val: '1', hint: '0 | 1', cat: 'Beamform', desc: 'Implicit Tx Beamforming (para clientes legados sem feedback explícito)' },
  { cmd: 'HtTxStream', val: '4', hint: '1..4', cat: 'MIMO', desc: 'Número de streams TX (MT7915: até 4 em 80 MHz, 2 em 160 MHz)' },
  { cmd: 'HtRxStream', val: '4', hint: '1..4', cat: 'MIMO', desc: 'Número de streams RX (MT7915: até 4 em 80 MHz, 2 em 160 MHz)' },
  { cmd: 'HtMcs', val: '33', hint: '0..31|33', cat: 'PHY', desc: 'Índice MCS fixo ou 33=Auto (Rate Control automático)' },
  { cmd: 'HtGi', val: '1', hint: '0 | 1', cat: 'PHY', desc: 'Guard Interval: 0=Long (800ns), 1=Short (400ns)' },
  { cmd: 'HtLdpc', val: '1', hint: '0 | 1', cat: 'PHY', desc: 'LDPC em HT (correção de erro avançada)' },
  { cmd: 'VhtLdpc', val: '1', hint: '0 | 1', cat: 'PHY', desc: 'LDPC em VHT/HE (recomendado=1)' },
  { cmd: 'HtStbc', val: '1', hint: '0 | 1', cat: 'PHY', desc: 'STBC (Space-Time Block Coding) em HT' },
  { cmd: 'VhtStbc', val: '1', hint: '0 | 1', cat: 'PHY', desc: 'STBC em VHT' },
  { cmd: 'HtAmsdu', val: '1', hint: '0 | 1', cat: 'MAC', desc: 'Agregação A-MSDU (aumenta throughput de pacotes pequenos)' },
  { cmd: 'HtBssCoex', val: '0', hint: '0 | 1', cat: '2.4G', desc: 'Coexistência 20/40 MHz: 0=força 40 MHz mesmo com vizinhos, 1=recua para 20 MHz' },
  { cmd: 'TxBurst', val: '1', hint: '0 | 1', cat: 'MAC', desc: 'Frame Bursting (reduz overhead entre quadros consecutivos)' },
  { cmd: 'IEEE80211H', val: '1', hint: '0 | 1', cat: 'DFS', desc: 'Habilita 802.11h (DFS + TPC — necessário para canais 52–144 e 160 MHz)' },
  { cmd: 'DfsZeroWaitEnable', val: '1', hint: '0 | 1', cat: 'DFS', desc: 'Zero-Wait DFS (se suportado pelo front-end)' },
  { cmd: 'DfsNOPClean', val: '1', hint: '1', cat: 'DFS', desc: 'Limpa lista de canais bloqueados por radar (Non-Occupancy Period)' },
  { cmd: 'AutoChannelSel', val: '3', hint: '0|1|2|3', cat: 'ACS', desc: 'Seleção automática de canal (0=Off, 2=Old, 3=New ACS inteligente)' },
  { cmd: 'QuickChannelSwitch', val: '1', hint: '0 | 1', cat: 'RF', desc: 'Troca rápida de canal sem derrubar clientes' },
  { cmd: 'BeaconPeriod', val: '100', hint: '20..1000', cat: 'MAC', desc: 'Intervalo de Beacon em ms (padrão 100 ms)' },
  { cmd: 'DtimPeriod', val: '1', hint: '1..255', cat: 'MAC', desc: 'Período DTIM (1=menor latência, 3=mais economia de bateria)' },
  { cmd: 'RTSThreshold', val: '2347', hint: '1..2347', cat: 'MAC', desc: 'Limiar RTS/CTS em bytes (2347=desligado)' },
  { cmd: 'FragThreshold', val: '2346', hint: '256..2346', cat: 'MAC', desc: 'Limiar de fragmentação em bytes (2346=desligado)' },
  { cmd: 'ShortSlot', val: '1', hint: '0 | 1', cat: '2.4G', desc: 'Short Slot Time (9 µs em vez de 20 µs em 2.4 GHz)' },
  { cmd: 'WmmCapable', val: '1', hint: '0 | 1', cat: 'QoS', desc: 'WMM / QoS (obrigatório=1 para velocidades 11n/ac/ax!)' },
  { cmd: 'HideSSID', val: '0', hint: '0 | 1', cat: 'AP', desc: 'Ocultar broadcast do SSID (0=visível, 1=oculto)' },
  { cmd: 'NoForwarding', val: '0', hint: '0 | 1', cat: 'AP', desc: 'Isolamento de clientes Wi-Fi (AP Isolation: 1=bloqueia tráfego entre clientes)' },
  { cmd: 'FixedTxMode', val: '0', hint: '0|CCK|OFDM|HT', cat: 'Debug', desc: 'Força modo TX fixo (0=automático)' },
  { cmd: 'CountryRegion', val: '1', hint: '0..7', cat: 'Reg', desc: 'Região de canais 2.4 GHz (0=1–11, 1=1–13, 5=1–14)' },
  { cmd: 'CountryRegionABand', val: '13', hint: '0..22', cat: 'Reg', desc: 'Região de canais 5 GHz (13=BR/CE completo)' },
];

const AC_AT_CMDS = [
  { cmd: 'AT+EMMCHLCK?', hint: 'Query', cat: 'Lock 4G', desc: 'Consulta lock atual de EARFCN / PCI 4G/3G/2G (MTK)' },
  { cmd: 'AT+EMMCHLCK=1,7,0,3425,,3', hint: 'Starlink', cat: 'Lock 4G', desc: 'Trava EARFCN 3425 (Vivo Starlink D2D B7) SEM PCI (modo idle+connected)' },
  { cmd: 'AT+EMMCHLCK=1,7,0,1850,,3', hint: 'LTE B3', cat: 'Lock 4G', desc: 'Trava EARFCN 1850 (Exemplo B3 LTE) SEM PCI' },
  { cmd: 'AT+EMMCHLCK=0', hint: 'Unlock', cat: 'Lock 4G', desc: 'Remove completamente o lock EARFCN/PCI (limpa NVRAM)' },
  { cmd: 'AT+EGCELLLOCK?', hint: 'Query', cat: 'Lock 5G', desc: 'Consulta lock de célula 5G SA (NR-ARFCN + PCI)' },
  { cmd: 'AT+EGCELLLOCK=0', hint: 'Unlock', cat: 'Lock 5G', desc: 'Remove lock de célula 5G SA' },
  { cmd: 'AT+EPBSEH?', hint: 'Query', cat: 'Bandas', desc: 'Consulta máscaras hexadecimais de bandas 2G/3G/4G/5G' },
  { cmd: 'AT+ERAT?', hint: 'Query', cat: 'RAT', desc: 'Consulta modo de rede (3=4G Only, 15=5G Only, 19=4G+5G, 22=Auto)' },
  { cmd: 'AT+ERAT=3', hint: '4G Only', cat: 'RAT', desc: 'Força 4G LTE Only (necessário antes de AT+EMMCHLCK)' },
  { cmd: 'AT+ERAT=15', hint: '5G Only', cat: 'RAT', desc: 'Força 5G NR SA Only' },
  { cmd: 'AT+ERAT=19', hint: '4G+5G', cat: 'RAT', desc: 'Modo 4G LTE + 5G NR (SA/NSA)' },
  { cmd: 'AT+ERAT=22', hint: 'Auto', cat: 'RAT', desc: 'Modo automático completo (3G + 4G + 5G)' },
  { cmd: 'AT+E5GOPT?', hint: 'Query', cat: '5G', desc: 'Consulta modo 5G SA/NSA (1=Off, 3=NSA, 5=SA, 7=SA+NSA)' },
  { cmd: 'AT+E5GOPT=7', hint: 'SA+NSA', cat: '5G', desc: 'Habilita 5G SA + NSA' },
  { cmd: 'AT+QENG="servingcell"', hint: 'RF', cat: 'Telemetria', desc: 'Célula servidora completa (RSRP, RSRQ, SINR, PCI, EARFCN, banda, BW)' },
  { cmd: 'AT+QENG="neighbourcell"', hint: 'RF', cat: 'Telemetria', desc: 'Lista todas as células vizinhas medidas (intra/inter-freq)' },
  { cmd: 'AT+QCAINFO', hint: 'CA', cat: 'Telemetria', desc: 'Carrier Aggregation ativo (PCC + SCCs, largura e PCI)' },
  { cmd: 'AT+QNWCFG="lte_signal_strength"', hint: '4×RX', cat: 'Antena', desc: 'RSRP/SINR individual por cadeia de antena RX0..RX3 em 4G' },
  { cmd: 'AT+QNWCFG="nr5g_signal_strength"', hint: '4×RX', cat: 'Antena', desc: 'RSRP/SINR individual por cadeia de antena RX0..RX3 em 5G' },
  { cmd: 'AT+QNWCFG="lte_ambr"', hint: 'AMBR', cat: 'Telemetria', desc: 'Velocidade máxima negociada (AMBR DL/UL) no core da operadora' },
  { cmd: 'AT+QTEMP', hint: 'Temp', cat: 'Hardware', desc: 'Sensores de temperatura internos do módulo Quectel RG500L' },
  { cmd: 'AT+COPS?', hint: 'PLMN', cat: 'Rede', desc: 'Operadora atual, modo de seleção e RAT' },
  { cmd: 'AT+COPS=?', hint: 'Scan', cat: 'Rede', desc: 'Escaneia todas as operadoras visíveis (demora ~20–40s)' },
  { cmd: 'AT+COPS=1,2,"72435",7', hint: 'Starlink', cat: 'Rede', desc: 'Força seleção manual do PLMN 72435 (Vivo Starlink D2D) em LTE' },
  { cmd: 'AT+COPS=0', hint: 'Auto', cat: 'Rede', desc: 'Retorna seleção de operadora para automático' },
  { cmd: 'AT+CGDCONT?', hint: 'APN', cat: 'Dados', desc: 'Lista perfis PDP/APN configurados no modem' },
  { cmd: 'AT+CGPADDR', hint: 'IP', cat: 'Dados', desc: 'Mostra endereços IPv4/IPv6 atribuídos às sessões PDN ativas' },
  { cmd: 'AT+CGACT?', hint: 'PDN', cat: 'Dados', desc: 'Estado de ativação de cada contexto PDP/PDN' },
  { cmd: 'AT+CEMODE?', hint: 'EPS', cat: 'IMS/PS', desc: 'Modo EPS (0=PS-only, 1=CS/PS voice, 2=CS/PS data)' },
  { cmd: 'AT+EIMS?', hint: 'IMS', cat: 'IMS/PS', desc: 'Estado do subsistema IMS / VoLTE' },
  { cmd: 'AT+EFD?', hint: 'FD', cat: 'Energia', desc: 'Fast Dormancy (0=Off, 1=On — desligar reduz drops de RRC)' },
  { cmd: 'AT+ESBP=7,"SBP_NR_SA_RX_DOWNGRADE"', hint: 'MIMO 5G', cat: 'SBP', desc: 'Consulta downgrade 4×4→2×2 RX em 5G SA' },
  { cmd: 'AT+CSQ', hint: 'RSSI', cat: 'Telemetria', desc: 'Qualidade de sinal básica (RSSI / BER)' },
  { cmd: 'AT+CESQ', hint: 'RSRP', cat: 'Telemetria', desc: 'Qualidade de sinal estendida (RSRP / RSRQ / RSCP)' },
  { cmd: 'AT+CIMI', hint: 'IMSI', cat: 'SIM', desc: 'Lê IMSI do chip SIM' },
  { cmd: 'AT+QCCID', hint: 'ICCID', cat: 'SIM', desc: 'Lê ICCID do chip SIM' },
  { cmd: 'AT+CGSN', hint: 'IMEI', cat: 'Modem', desc: 'Lê IMEI do módulo RG500L-EU' },
  { cmd: 'AT+CGMR', hint: 'FW', cat: 'Modem', desc: 'Versão de firmware do módulo baseband' },
  { cmd: 'AT+CFUN?', hint: 'RF', cat: 'Modem', desc: 'Estado de rádio (1=Online, 0=Min, 4=Modo Avião)' },
  { cmd: 'AT+CFUN=0', hint: 'Off', cat: 'Modem', desc: 'Desliga rádio celular (cuidado: derruba WAN)' },
  { cmd: 'AT+CFUN=1', hint: 'On', cat: 'Modem', desc: 'Liga rádio celular (força re-attach na rede)' },
  { cmd: 'AT+CRSM=176,28539,0,0,12', hint: 'FPLMN', cat: 'SIM', desc: 'Lê EF_FPLMN (6F7B) — operadoras proibidas no SIM' },
  { cmd: 'AT+CLAC', hint: 'Lista', cat: 'Modem', desc: 'Lista todos os 235+ comandos AT suportados pelo modem' },
];

const AC_TR181 = [
  { cmd: 'DEV2_WIFI_RADIO', cat: 'Wi-Fi', desc: 'Configuração completa dos rádios 2.4G (ra0) e 5G (rai0): canal, BW, TxPower, país' },
  { cmd: 'DEV2_WIFI_SSID', cat: 'Wi-Fi', desc: 'SSIDs configurados (principal, convidado, backhaul)' },
  { cmd: 'DEV2_WIFI_AP', cat: 'Wi-Fi', desc: 'Instâncias de Access Point (isolamento, WPS, limite clientes)' },
  { cmd: 'DEV2_WIFI_AP_SECURITY', cat: 'Wi-Fi', desc: 'Modo de segurança WPA2/WPA3 e parâmetros de criptografia' },
  { cmd: 'DEV2_WIFI_ASSOC_DEV', cat: 'Wi-Fi', desc: 'Clientes Wi-Fi conectados (MAC, RSSI, taxa PHY)' },
  { cmd: 'DEV2_LTE_SERVING_CELL_INFO', cat: 'Celular', desc: 'Informações da célula servidora 4G/5G reportadas pela Web UI' },
  { cmd: 'DEV2_LTE_LINK_CFG', cat: 'Celular', desc: 'Estado do link LTE/5G, conexão de dados, roaming e modo rede' },
  { cmd: 'DEV2_LTE_PROF_STAT', cat: 'Celular', desc: 'Perfil APN ativo e estatísticas de conexão móvel' },
  { cmd: 'DEV2_LTE_4G_CELL_LOCK', cat: 'Celular', desc: 'Cell Lock 4G da Web UI (exige PCI no firmware oficial)' },
  { cmd: 'DEV2_LTE_5G_CELL_LOCK', cat: 'Celular', desc: 'Cell Lock 5G SA da Web UI' },
  { cmd: 'DEV2_LTE_BAND_LOCK', cat: 'Celular', desc: 'Seleção de bandas 4G/5G persistente na Web UI' },
  { cmd: 'DEV2_LTE_NET_CFG', cat: 'Celular', desc: 'Preferência de tecnologia (Auto / 4G Only / 5G)' },
  { cmd: 'DEV2_XTP_LTE_INTF_CFG', cat: 'Tráfego', desc: 'Contadores de dados diário/total (rxFlow, txFlow, velocidade)' },
  { cmd: 'DEV2_DEV_INFO', cat: 'Sistema', desc: 'Modelo, versão firmware, hardware, uptime e serial do NX620v' },
  { cmd: 'DEV2_SSH_CFG', cat: 'Acesso', desc: 'Configuração do servidor Dropbear SSH (enable, sessionLifeTime)' },
  { cmd: 'DEV2_TELNET_CFG', cat: 'Acesso', desc: 'Configuração do servidor Telnet local' },
  { cmd: 'DEV2_ETH_INTF', cat: 'Rede', desc: 'Interfaces Ethernet (eth0/eth1, link, velocidade, duplex)' },
  { cmd: 'DEV2_IP_INTF', cat: 'Rede', desc: 'Interfaces IP (LAN br0, WAN ccmni, endereços e status)' },
  { cmd: 'DEV2_DHCPV4_SRV_POOL_CLIENT', cat: 'Rede', desc: 'Dispositivos na LAN com lease DHCP ativo' },
  { cmd: 'DEV2_NAT_PORTMAPPING', cat: 'Rede', desc: 'Regras de redirecionamento de portas (Port Forwarding)' },
  { cmd: 'DEV2_EASYMESH_CFG', cat: 'Mesh', desc: 'Configuração TP-Link EasyMesh' },
  { cmd: 'DEV2_SYS_MODE', cat: 'Sistema', desc: 'Modo de operação (5G/4G Router vs Wireless Router)' },
  { cmd: 'DEV2_LED_CTRL', cat: 'Hardware', desc: 'Modo noturno e controle global dos LEDs' },
];

const AC_ESBP = [
  { cmd: 'SBP_NR_SA_RX_DOWNGRADE', val: '0', hint: '0=4×4 | 1=2×2', cat: 'MIMO 5G', desc: 'Controla downgrade 4×4→2×2 MIMO em 5G SA' },
  { cmd: 'SBP_LTE_RX_DOWNGRADE', val: '0', hint: '0=4×4 | 1=2×2', cat: 'MIMO 4G', desc: 'Controla downgrade 4×4→2×2 MIMO em 4G LTE' },
  { cmd: 'SBP_DISABLE_4G_256QAM', val: '0', hint: '0=256QAM | 1=64', cat: 'Modulação', desc: 'Desabilita 256-QAM em 4G (0=habilitado)' },
  { cmd: 'SBP_DISABLE_5G_256QAM', val: '0', hint: '0=256QAM | 1=64', cat: 'Modulação', desc: 'Desabilita 256-QAM em 5G NR (0=habilitado)' },
  { cmd: 'SBP_CA_COMB_DISABLE', val: '0', hint: '0=CA On | 1=Off', cat: 'CA', desc: 'Desabilita combinações de Carrier Aggregation' },
  { cmd: 'SBP_NR_SA_SUPPORT', val: '1', hint: '0 | 1', cat: '5G', desc: 'Suporte a 5G Standalone (SA)' },
  { cmd: 'SBP_VOLTE_SUPPORT', val: '1', hint: '0 | 1', cat: 'IMS', desc: 'Suporte a VoLTE (voz sobre 4G)' },
  { cmd: 'SBP_VONR_SUPPORT', val: '1', hint: '0 | 1', cat: 'IMS', desc: 'Suporte a VoNR (voz sobre 5G SA)' },
  { cmd: 'SBP_FAST_DORMANCY', val: '0', hint: '0 | 1', cat: 'RRC', desc: 'Fast Dormancy a nível de SBP' },
  { cmd: 'SBP_ROAMING_DATA_ENABLE', val: '1', hint: '0 | 1', cat: 'Roaming', desc: 'Permite dados em roaming nacional/satélite' },
];

const AC_PCAP_IFACE = [
  { cmd: 'ccmni2', cat: 'WAN', desc: 'Interface principal de dados 4G/5G (PDN internet)' },
  { cmd: 'ccmni0', cat: 'PDN', desc: 'Interface PDN secundária / IMS' },
  { cmd: 'ccmni1', cat: 'PDN', desc: 'Interface PDN auxiliar' },
  { cmd: 'br0', cat: 'LAN', desc: 'Bridge LAN completo (Ethernet + Wi-Fi)' },
  { cmd: 'eth0', cat: 'ETH', desc: 'Porta Ethernet LAN/WAN 2.5G / 1G' },
  { cmd: 'eth1', cat: 'ETH', desc: 'Segunda porta Ethernet' },
  { cmd: 'ra0', cat: 'Wi-Fi', desc: 'Interface Wi-Fi 2.4 GHz (MT7915)' },
  { cmd: 'rai0', cat: 'Wi-Fi', desc: 'Interface Wi-Fi 5 GHz (MT7915)' },
  { cmd: 'any', cat: 'ALL', desc: 'Todas as interfaces simultaneamente' },
];

const AC_PCAP_BPF = [
  { cmd: 'port 53', cat: 'DNS', desc: 'Apenas consultas e respostas DNS' },
  { cmd: 'icmp or icmp6', cat: 'Ping', desc: 'Tráfego ICMPv4 e ICMPv6' },
  { cmd: 'tcp port 443', cat: 'HTTPS', desc: 'Tráfego HTTPS/TLS' },
  { cmd: 'udp port 5060', cat: 'SIP', desc: 'Sinalização VoLTE/SIP' },
  { cmd: 'arp or rarp', cat: 'L2', desc: 'Resolução ARP na LAN' },
  { cmd: 'port 67 or port 68', cat: 'DHCP', desc: 'Negociação DHCPv4' },
  { cmd: 'not port 22', cat: 'Filtro', desc: 'Tudo exceto tráfego SSH (evita ruído da própria suíte)' },
];

const AC_SIM_EF = [
  { cmd: '6F7B', cat: 'FPLMN', desc: 'Forbidden PLMNs — operadoras bloqueadas no SIM (útil para Starlink!)' },
  { cmd: '6F07', cat: 'IMSI', desc: 'IMSI do assinante' },
  { cmd: '2FE2', cat: 'ICCID', desc: 'Número serial ICCID do chip SIM' },
  { cmd: '6F46', cat: 'SPN', desc: 'Service Provider Name (nome da operadora exibido)' },
  { cmd: '6FAD', cat: 'AD', desc: 'Administrative Data (inclui tamanho do MNC: 2 ou 3 dígitos)' },
  { cmd: '6F7E', cat: 'LOCI', desc: 'Location Information (último TMSI/LAI registrado)' },
  { cmd: '6F60', cat: 'PLMN', desc: 'User Controlled PLMN Selector with Access Tech' },
  { cmd: '6F62', cat: 'HPLMN', desc: 'HPLMN Selector with Access Tech' },
  { cmd: '6F40', cat: 'MSISDN', desc: 'Número de telefone gravado no SIM' },
];

const AC_PLMN = [
  { cmd: '72435', cat: 'Starlink', desc: 'Vivo Starlink Direct-to-Cell (EARFCN 3425 B7)' },
  { cmd: '72406', cat: 'Vivo', desc: 'Vivo Brasil (MNC 06)' },
  { cmd: '72410', cat: 'Vivo', desc: 'Vivo Brasil (MNC 10)' },
  { cmd: '72411', cat: 'Vivo', desc: 'Vivo Brasil (MNC 11)' },
  { cmd: '72423', cat: 'Vivo', desc: 'Vivo Brasil (MNC 23)' },
  { cmd: '72405', cat: 'Claro', desc: 'Claro Brasil' },
  { cmd: '72402', cat: 'TIM', desc: 'TIM Brasil (MNC 02)' },
  { cmd: '72403', cat: 'TIM', desc: 'TIM Brasil (MNC 03)' },
  { cmd: '72404', cat: 'TIM', desc: 'TIM Brasil (MNC 04)' },
  { cmd: '72439', cat: 'Brisanet', desc: 'Brisanet 5G/4G' },
  { cmd: '72454', cat: 'Unifique', desc: 'Unifique 5G' },
];

const AC_APN = [
  { cmd: 'zap.vivo.com.br', cat: 'Vivo', desc: 'APN padrão dados Vivo Brasil (também usado no Starlink D2D)' },
  { cmd: 'java.claro.com.br', cat: 'Claro', desc: 'APN padrão dados Claro Brasil' },
  { cmd: 'timbrasil.br', cat: 'TIM', desc: 'APN padrão dados TIM Brasil' },
  { cmd: 'gprs.oi.com.br', cat: 'Oi', desc: 'APN dados Oi' },
  { cmd: 'ims', cat: 'VoLTE', desc: 'APN dedicado para IMS / VoLTE' },
];

const AC_USSD = [
  { cmd: '*8486#', cat: 'Vivo', desc: 'Menu interativo Vivo' },
  { cmd: '*8000#', cat: 'Vivo', desc: 'Saldo e consumo Vivo' },
  { cmd: '*1052#', cat: 'Claro', desc: 'Menu interativo Claro' },
  { cmd: '*144#', cat: 'TIM', desc: 'Menu interativo TIM' },
  { cmd: '*#21#', cat: 'GSM', desc: 'Consultar encaminhamento de chamadas' },
];

const AC_REGDOMAIN = [
  { cmd: 'BR', cat: 'ANATEL', desc: 'Brasil — 2.4G CH 1–13, 5G CH 36–165' },
  { cmd: 'US', cat: 'FCC', desc: 'EUA — maior potência permitida em UNII-1 e UNII-3' },
  { cmd: 'DE', cat: 'ETSI', desc: 'Alemanha / Europa (CE)' },
  { cmd: 'GB', cat: 'UK', desc: 'Reino Unido' },
  { cmd: 'JP', cat: 'TELEC', desc: 'Japão' },
  { cmd: 'AU', cat: 'ACMA', desc: 'Austrália' },
];

const AC_BANDS_FLT = [
  { cmd: 'n78', cat: '5G', desc: '3500 MHz — principal banda 5G SA/NSA no Brasil' },
  { cmd: 'B7', cat: '4G', desc: '2600 MHz — alta capacidade + Starlink D2D (EARFCN 3425)' },
  { cmd: 'B3', cat: '4G', desc: '1800 MHz — principal banda urbana LTE' },
  { cmd: 'B1', cat: '4G', desc: '2100 MHz — capacidade LTE / DSS' },
  { cmd: 'B28', cat: '4G/5G', desc: '700 MHz — longo alcance / cobertura rural' },
  { cmd: 'B5', cat: '4G', desc: '850 MHz — cobertura' },
  { cmd: 'B8', cat: '4G', desc: '900 MHz — cobertura' },
  { cmd: 'B40', cat: '4G/5G', desc: '2300 MHz TDD (Claro / Brisanet / Vivo)' },
];

const AC_QUICK_ACTIONS = [
  { cmd: 'Ativar 160 MHz no Wi-Fi 5G (CH 36)', cat: 'Ação', desc: 'Força 160 MHz contíguo (2402 Mbps 2×2) no MT7915 via iwpriv', run: () => { switchTab('wifi'); forceWifi160(36); } },
  { cmd: 'Caçador Starlink D2D (EARFCN 3425)', cat: 'Aba', desc: 'Abre controle Starlink D2D Turbo Attach + histórico de passagens', run: () => switchTab('starlink') },
  { cmd: 'Wi-Fi 6 Engenharia (BW / TxPower / Survey)', cat: 'Aba', desc: 'Controles TR-181 + iwpriv MT7915 + scanner de espectro', run: () => switchTab('wifi') },
  { cmd: 'Cooler TURBO (Marcha 3 — 100%)', cat: 'Ação', desc: 'Liga ventoinha no máximo imediatamente', run: () => setFanGear(3) },
  { cmd: 'Cooler Curva Térmica Automática', cat: 'Ação', desc: 'Ativa curva personalizada por temperatura de pico', run: () => { switchTab('hardware'); setFanMode('curve'); } },
  { cmd: 'Mapa Anatel Licenciamento', cat: 'Aba', desc: 'ERBs por operadora, tecnologia, banda e setores no mapa', run: () => switchTab('anatel') },
  { cmd: 'Rádio & Locks (EARFCN / PCI / Bandas)', cat: 'Aba', desc: 'Lock 4G sem PCI, 5G SA, Band Lock AT+EPBSEH e scanner', run: () => switchTab('radio') },
  { cmd: 'Antena & MIMO (Alinhador 4×RX)', cat: 'Aba', desc: 'Medidor por cadeia RX0..RX3, MIMO 4×4↔2×2, PLMN e APN', run: () => switchTab('mimo') },
  { cmd: 'Hardware, Sensores, LEDs & PCAP', cat: 'Aba', desc: '24 sensores térmicos, cooler, LEDs e captura tcpdump', run: () => switchTab('hardware') },
  { cmd: 'SMS / USSD / Voz / SIM / GNSS', cat: 'Aba', desc: 'Comunicação, leitura EF do SIM e sondagem GNSS', run: () => switchTab('comms') },
  { cmd: 'Engenharia (Console AT / TR-181 / ESBP / ubus)', cat: 'Aba', desc: 'Ativa modo Eng automaticamente e abre console avançado', run: () => { document.getElementById('chkEngMode').checked = true; toggleEngMode(); switchTab('eng'); } },
  { cmd: 'NOC Visão Geral', cat: 'Aba', desc: 'Dashboard principal estilo IX.COA + CafeSC', run: () => switchTab('live') },
];

window._acConsumedEnter = false;
let _acMenuEl = null;
let _acActiveSession = null;

function _ensureAcMenu() {
  if (_acMenuEl) return _acMenuEl;
  _acMenuEl = document.createElement('div');
  _acMenuEl.className = 'ac-menu';
  _acMenuEl.innerHTML = '<div class="ac-list"></div><div class="ac-footer"><span class="ac-count"></span><span>↑↓ navegar · Enter/Tab escolher · Esc fechar</span></div>';
  document.body.appendChild(_acMenuEl);
  document.addEventListener('mousedown', (e) => {
    if (!_acActiveSession) return;
    if (_acMenuEl.contains(e.target) || _acActiveSession.input === e.target) return;
    closeAutocomplete();
  });
  window.addEventListener('scroll', () => { if (_acActiveSession) _positionAcMenu(_acActiveSession.input); }, true);
  window.addEventListener('resize', () => { if (_acActiveSession) _positionAcMenu(_acActiveSession.input); });
  return _acMenuEl;
}

function closeAutocomplete() {
  if (_acMenuEl) _acMenuEl.classList.remove('open');
  _acActiveSession = null;
}

function _positionAcMenu(input) {
  if (!_acMenuEl || !input) return;
  const r = input.getBoundingClientRect();
  const minW = Math.max(r.width, 320);
  const maxW = Math.min(620, window.innerWidth - 16);
  const width = Math.min(Math.max(r.width, minW), maxW);
  let left = r.left;
  if (left + width > window.innerWidth - 8) left = Math.max(8, window.innerWidth - width - 8);
  const spaceBelow = window.innerHeight - r.bottom - 12;
  const openUp = spaceBelow < 190 && r.top > 220;
  _acMenuEl.style.width = width + 'px';
  _acMenuEl.style.left = left + 'px';
  if (openUp) {
    _acMenuEl.style.top = 'auto';
    _acMenuEl.style.bottom = (window.innerHeight - r.top + 5) + 'px';
  } else {
    _acMenuEl.style.bottom = 'auto';
    _acMenuEl.style.top = (r.bottom + 5) + 'px';
  }
}

function _acEsc(s) {
  return String(s || '').replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;');
}

function _acHighlight(text, q) {
  const safe = _acEsc(text);
  if (!q) return safe;
  const tokens = q.trim().split(/\s+/).filter(Boolean).map(t => t.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
  if (!tokens.length) return safe;
  return safe.replace(new RegExp('(' + tokens.join('|') + ')', 'ig'), '<mark>$1</mark>');
}

function attachAutocomplete(inputId, getItems, opts = {}) {
  const input = document.getElementById(inputId);
  if (!input) return;
  input.setAttribute('autocomplete', 'off');
  input.classList.add('ac-has-ac');

  const render = (forceAll = false) => {
    const items = typeof getItems === 'function' ? getItems() : getItems;
    if (!items || !items.length) { closeAutocomplete(); return; }
    const rawQ = forceAll ? '' : input.value.trim();
    const tokens = rawQ.toLowerCase().split(/\s+/).filter(Boolean);
    const filtered = tokens.length ? items.filter(it => {
      const hay = `${it.cmd} ${it.desc || ''} ${it.cat || ''} ${it.hint || ''}`.toLowerCase();
      return tokens.every(t => hay.includes(t));
    }) : items;

    const menu = _ensureAcMenu();
    const list = menu.querySelector('.ac-list');
    const countEl = menu.querySelector('.ac-count');
    _acActiveSession = { input, items: filtered, idx: filtered.length ? 0 : -1, opts };

    if (!filtered.length) {
      list.innerHTML = `<div class="ac-empty">Nenhum comando encontrado para "${_acEsc(rawQ)}" — pressione Enter para enviar manualmente</div>`;
      countEl.textContent = '0 sugestões';
    } else {
      list.innerHTML = filtered.slice(0, 120).map((it, i) => `
        <div class="ac-item${i === 0 ? ' active' : ''}" data-idx="${i}">
          <div class="ac-top">
            <span class="ac-cmd">${_acHighlight(it.cmd, rawQ)}</span>
            <span class="ac-right">
              ${it.hint ? `<span class="ac-val">${_acEsc(it.hint)}</span>` : ''}
              ${it.cat ? `<span class="ac-cat${/PERIGO|NVRAM/i.test(it.cat) ? ' ac-danger' : ''}">${_acEsc(it.cat)}</span>` : ''}
            </span>
          </div>
          ${it.desc ? `<div class="ac-desc">${_acHighlight(it.desc, rawQ)}</div>` : ''}
        </div>
      `).join('');
      countEl.textContent = `${filtered.length} ${filtered.length === 1 ? 'comando' : 'comandos'}${filtered.length > 120 ? ' (digite para filtrar)' : ''}`;
      list.querySelectorAll('.ac-item').forEach(el => {
        el.addEventListener('mousedown', (e) => {
          e.preventDefault();
          selectItem(parseInt(el.dataset.idx, 10));
        });
      });
    }
    _positionAcMenu(input);
    menu.classList.add('open');
  };

  const selectItem = (idx) => {
    if (!_acActiveSession || idx < 0 || idx >= _acActiveSession.items.length) return;
    const it = _acActiveSession.items[idx];
    closeAutocomplete();
    if (opts.onSelect) {
      opts.onSelect(it, input);
    } else {
      input.value = it.cmd;
      input.dispatchEvent(new Event('input', { bubbles: true }));
      if (opts.linkedValId && it.val !== undefined) {
        const valEl = document.getElementById(opts.linkedValId);
        if (valEl) {
          valEl.value = it.val;
          if (it.values && it.values.length) {
            setTimeout(() => valEl.focus(), 20);
          }
        }
      }
    }
  };

  input.addEventListener('focus', () => render(true));
  input.addEventListener('click', () => { if (!_acActiveSession || _acActiveSession.input !== input) render(false); });
  input.addEventListener('input', () => render(false));
  input.addEventListener('keydown', (e) => {
    if (!_acActiveSession || _acActiveSession.input !== input) {
      if (e.key === 'ArrowDown') { e.preventDefault(); render(false); }
      return;
    }
    const { items } = _acActiveSession;
    const list = _acMenuEl.querySelector('.ac-list');
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (!items.length) return;
      _acActiveSession.idx = (_acActiveSession.idx + 1) % Math.min(items.length, 40);
      _updateAcHighlight(list, _acActiveSession.idx);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (!items.length) return;
      const n = Math.min(items.length, 40);
      _acActiveSession.idx = (_acActiveSession.idx - 1 + n) % n;
      _updateAcHighlight(list, _acActiveSession.idx);
    } else if (e.key === 'Escape') {
      e.preventDefault();
      closeAutocomplete();
    } else if (e.key === 'Tab' && items.length && _acActiveSession.idx >= 0) {
      e.preventDefault();
      selectItem(_acActiveSession.idx);
    } else if (e.key === 'Enter' && items.length && _acActiveSession.idx >= 0) {
      // Only intercept Enter if user typed something or actively selected an item different from current value
      const cur = items[_acActiveSession.idx];
      if (opts.selectOnEnter !== false && (cur.run || input.value.trim() !== cur.cmd)) {
        e.preventDefault();
        window._acConsumedEnter = true;
        setTimeout(() => { window._acConsumedEnter = false; }, 50);
        selectItem(_acActiveSession.idx);
      } else {
        closeAutocomplete();
      }
    }
  });
}

function _updateAcHighlight(list, idx) {
  list.querySelectorAll('.ac-item').forEach((el, i) => {
    const active = i === idx;
    el.classList.toggle('active', active);
    if (active) el.scrollIntoView({ block: 'nearest' });
  });
}

const AC_MIPC_CLI = [
  { cmd: '--check_nw_status', cat: 'Rede', desc: 'Status geral da rede celular no baseband' },
  { cmd: '--show_register_status', cat: 'Rede', desc: 'Estado de registro CS/PS/5G' },
  { cmd: '--nw_get_rat', cat: 'RAT', desc: 'RAT atual e preferencial via MIPC' },
  { cmd: '--nw_radio_state_get', cat: 'RF', desc: 'Estado de energia do rádio celular' },
  { cmd: '--get_imei', cat: 'ID', desc: 'Lê IMEI do modem' },
  { cmd: '--get_imeisv', cat: 'ID', desc: 'Lê IMEISV (versão de software)' },
  { cmd: '--data_call_get', cat: 'PDN', desc: 'Lista sessões de dados/PDN ativas no baseband' },
  { cmd: '--data_call_act', cat: 'PDN', desc: 'Ativa sessão de dados principal' },
  { cmd: '--data_call_deact', cat: 'PDN', desc: 'Desativa sessão de dados principal' },
  { cmd: '--apn_ia_get', cat: 'APN', desc: 'Lê Initial Attach APN (usado no LTE Attach / Starlink!)' },
  { cmd: '--apn_profile_get', cat: 'APN', desc: 'Lê perfis APN gravados no modem' },
  { cmd: '--check_ia', cat: 'APN', desc: 'Verifica status do Initial Attach' },
  { cmd: '--sim_get_state', cat: 'SIM', desc: 'Estado atual do cartão SIM' },
  { cmd: '--show_sim_status', cat: 'SIM', desc: 'Resumo completo do SIM' },
  { cmd: '--sim_pin_info_get', cat: 'SIM', desc: 'Tentativas restantes de PIN/PUK' },
  { cmd: '--ims_get_status', cat: 'IMS', desc: 'Estado de registro IMS / VoLTE / VoNR' },
  { cmd: '--ims_get_config', cat: 'IMS', desc: 'Configuração IMS ativa' },
  { cmd: '--get_call_status', cat: 'Voz', desc: 'Status de chamadas ativas' },
  { cmd: '--help', cat: 'Ajuda', desc: 'Lista todos os 44 comandos do mipc_wan_cli' },
];

const AC_MOBILE_CLI = [
  { cmd: 'get_all_stat', cat: 'Status', desc: 'Todos os status consolidados do daemon mobile' },
  { cmd: 'get_modem_ca_band_info', cat: 'CA', desc: 'Informações de Carrier Aggregation (PCC + SCCs)' },
  { cmd: 'get_modem_rf_band_info', cat: 'RF', desc: 'Bandas RF suportadas e ativas no modem' },
  { cmd: 'get_cell', cat: 'RF', desc: 'Informações da célula servidora via daemon mobile' },
  { cmd: 'get_sig_lvl', cat: 'RF', desc: 'Nível de sinal em barras e dBm' },
  { cmd: 'get_rt_param', cat: 'RF', desc: 'Parâmetros de rede em tempo real' },
  { cmd: 'get_pkt_stat', cat: 'Dados', desc: 'Estatísticas de pacotes TX/RX do baseband' },
  { cmd: 'get_conn_stat', cat: 'Dados', desc: 'Estado da conexão de dados WAN' },
  { cmd: 'get_reg_stat', cat: 'Rede', desc: 'Estado de registro na operadora' },
  { cmd: 'get_fail_reason', cat: 'Debug', desc: 'Último motivo de falha de conexão / attach (útil no Starlink!)' },
  { cmd: 'get_data_switch', cat: 'Dados', desc: 'Status da chave de dados móveis' },
  { cmd: 'get_roam_switch', cat: 'Roaming', desc: 'Status da chave de roaming' },
  { cmd: 'get_roam_stat', cat: 'Roaming', desc: 'Se está atualmente em roaming' },
  { cmd: 'get_ims_switch', cat: 'IMS', desc: 'Status da chave IMS/VoLTE' },
  { cmd: 'get_band_select', cat: 'Bandas', desc: 'Bandas selecionadas na camada mobile' },
  { cmd: 'get_opr_name', cat: 'Rede', desc: 'Nome da operadora (SPN/ISP)' },
  { cmd: 'get_net_type', cat: 'RAT', desc: 'Tipo de rede ativa (LTE/5G SA/NSA)' },
  { cmd: 'get_pref_net', cat: 'RAT', desc: 'Tecnologia preferida configurada' },
  { cmd: 'get_modem_version', cat: 'Modem', desc: 'Versão de firmware do módulo Quectel' },
  { cmd: 'sim get_sim_stat', cat: 'SIM', desc: 'Status do cartão SIM' },
  { cmd: 'sim get_imsi', cat: 'SIM', desc: 'IMSI do SIM' },
  { cmd: 'sms read_sms 0', cat: 'SMS', desc: 'Lê caixa de entrada SMS (0=inbox, 1=outbox)' },
  { cmd: 'comm --help', cat: 'Ajuda', desc: 'Lista todos os 50 comandos comm do mobile_cli' },
];

const AC_UBUS_CLI = [
  { cmd: '-v list', cat: 'Lista', desc: 'Lista todos os objetos e métodos RPC no barramento ubus' },
  { cmd: 'call modem_pdn status \'{"apn":"zap.vivo.com.br"}\'', cat: 'PDN', desc: 'Consulta status PDN da APN Vivo/Starlink' },
  { cmd: 'call modem_pdn start \'{"apn":"zap.vivo.com.br","pincode":"","user":"","password":"","auth_type":0,"ip_type":1}\'', cat: 'PDN', desc: 'Dispara Fast PDN IPv4 imediato (<200ms)' },
  { cmd: 'call modem_pdn stop \'{"apn":"zap.vivo.com.br"}\'', cat: 'PDN', desc: 'Encerra contexto PDN da APN' },
  { cmd: 'call log read \'{"lines":50,"stream":false,"oneshot":true}\'', cat: 'Log', desc: 'Lê últimas 50 linhas do logd via ubus' },
];

const AC_LOG_FILTERS = [
  { cmd: 'mt7915|mt_wifi|MtCmdChannelSwitch|bw', cat: 'Wi-Fi 6', desc: 'Eventos do driver MT7915, trocas de canal e 160 MHz' },
  { cmd: 'dfs|cac|radar', cat: 'DFS', desc: 'Detecção de radar e contagem CAC DFS 5 GHz' },
  { cmd: 'ccmni|ril|mipc|modem', cat: 'Modem', desc: 'Eventos da interface celular ccmni e baseband' },
  { cmd: 'thermal|fan|temp', cat: 'Térmica', desc: 'Eventos térmicos e ventoinha' },
  { cmd: 'rtl8367|rtl822|eth|link', cat: 'Ethernet', desc: 'Switch Realtek RTL8367S, PHY 2.5G e links Ethernet' },
  { cmd: 'hnat|warp|oom|error|warn', cat: 'Sistema', desc: 'HWNAT, WARP, erros e alertas do kernel' },
];

const AC_DIAG_TARGETS = [
  { cmd: '1.1.1.1', cat: 'Cloudflare', desc: 'DNS Cloudflare (teste rápido de latência WAN)' },
  { cmd: '8.8.8.8', cat: 'Google', desc: 'DNS Google' },
  { cmd: '200.160.2.3', cat: 'Registro.br', desc: 'Servidor DNS raiz no Brasil (IX.br)' },
  { cmd: 'google.com', cat: 'DNS/HTTP', desc: 'Valida resolução DNS + rota IPv4/IPv6' },
  { cmd: '192.168.1.100', cat: 'LAN', desc: 'Ping reverso do roteador para um host na LAN' },
];

// --- New Suites Actions ---
async function loadSuitesOverview() {
  try {
    const d = await apiFetch('/api/suites/overview');
    const c = d.cpufreq || {};
    const stCpu = document.getElementById('stCpuFreq');
    if (stCpu) stCpu.textContent = `${c.cur_mhz ?? '--'} MHz (${c.governor || '--'})`;
    const stHn = document.getElementById('stHwnat');
    if (stHn) stHn.textContent = d.hwnat?.enabled === true ? 'ATIVO' : (d.hwnat?.enabled === false ? 'DESLIGADO' : '--');

    const e0 = d.ethernet?.eth0 || {}, e1 = d.ethernet?.eth1 || {};
    const ct = d.conntrack || {};
    const sw = d.switch_rtl8367s || {};
    const stEth = document.getElementById('stEthSwitch');
    if (stEth) {
      stEth.textContent = `eth0: ${e0.speed || '--'} ${e0.duplex || ''} | eth1: ${e1.speed || '--'} ${e1.duplex || ''} | Conntrack: ${ct.count ?? '--'}/${ct.max ?? '--'} (${ct.pct ?? '--'}%) | ETH LED: ${sw.hw_led ?? '-'} | Mirror: ${sw.port_mirror ?? '-'}`;
    }

    // Antena & WAN cfg
    const ant = d.antenna || {}, wc = d.wan_cfg || {};
    const stAnt = document.getElementById('stAntGpio');
    if (stAnt) stAnt.textContent = `TR-181: ${ant.tr181_type === '1' ? 'EXTERNA' : 'INTERNA'} | MAIN(207)=${ant.main_gpio ?? '-'} DIV(208)=${ant.div_gpio ?? '-'}`;
    const stWf = document.getElementById('stWanFlags');
    if (stWf) stWf.textContent = `Dados=${wc.dataSwitchStatus ?? '-'} · Roaming=${wc.roamingEnabled ?? '-'} · IMS=${wc.imsSwitch ?? '-'} · NAT=${wc.NATEnabled ?? '-'} · Bridge=${wc.bridgeModeSwitch ?? '-'} · Pref=${wc.networkPreferredModeSelected || '-'}`;

    // LAN Clients (DHCP + ARP)
    const tb = document.getElementById('lanClientsTbody');
    if (tb) {
      const rows = [];
      (d.dhcp_clients || []).forEach(cl => rows.push(`<tr><td>${cl.IPAddress || cl.ipAddress || '-'}</td><td>${cl.chaddr || cl.MACAddress || '-'}</td><td>${cl.hostName || 'DHCP'}</td><td><span class="badge badge-serv">DHCP</span></td></tr>`));
      (d.arp || []).forEach(a => rows.push(`<tr><td>${a.ip}</td><td>${a.mac}</td><td>${a.dev}</td><td><span class="badge">ARP ${a.flags}</span></td></tr>`));
      tb.innerHTML = rows.length ? rows.join('') : '<tr><td colspan="4">Nenhum cliente LAN encontrado.</td></tr>';
    }
    const rOut = document.getElementById('routesOut');
    if (rOut) rOut.textContent = d.routes || '--';

    // Daemons + Storage/MTD
    const dBox = document.getElementById('daemonsBadges');
    if (dBox) {
      dBox.innerHTML = (d.daemons || []).map(dm => {
        const cls = !dm.running ? 'badge' : (dm.state === 'T' ? 'badge badge-5g' : 'badge badge-sat');
        return `<span class="${cls}"title="PID ${dm.pid || '-'} · State ${dm.state}">${dm.name}: ${dm.running ? (dm.state === 'T' ? 'PAUSED' : 'ON') : 'OFF'}</span>`;
      }).join('');
    }
    const sOut = document.getElementById('storageMtdOut');
    if (sOut) {
      const dfLines = (d.storage || []).map(s => `${s.mount.padEnd(7)} ${s.used_mb}/${s.total_mb} MB (${s.use_pct}) livre: ${s.avail_mb} MB`).join('\n');
      sOut.textContent = `=== Armazenamento ===\n${dfLines}\n\n=== Partições Dual-Slot MTD A/B ===\n${d.mtd_slots || '--'}`;
    }
  } catch (e) { toast('Suítes: ' + e.message, 'err'); }
}

async function setCpuGov(governor) {
  try {
    const r = await apiFetch('/api/suites/cpu-governor', { method: 'POST', body: JSON.stringify({ governor }) });
    toast(`CPU Governor → ${r.governor} (${r.cur_mhz ?? '--'} MHz)`, 'ok');
    loadSuitesOverview();
  } catch (e) { toast(e.message, 'err'); }
}

async function toggleHwnat(enabled) {
  try {
    await apiFetch('/api/suites/hwnat', { method: 'POST', body: JSON.stringify({ enabled }) });
    toast(`Hardware NAT Offload → ${enabled ? 'ATIVADO' : 'DESATIVADO'}`, 'ok');
    loadSuitesOverview();
  } catch (e) { toast(e.message, 'err'); }
}

async function setSwitchOpt(body) {
  try {
    await apiFetch('/api/suites/switch', { method: 'POST', body: JSON.stringify(body) });
    toast('Switch RTL8367S atualizado!', 'ok');
    loadSuitesOverview();
  } catch (e) { toast(e.message, 'err'); }
}

async function setWanOpt(updates) {
  try {
    const r = await apiFetch('/api/suites/wan-cfg', { method: 'POST', body: JSON.stringify({ updates }) });
    toast(`WAN LTE atualizada (${r.success ? 'OK' : 'err ' + r.errorcode})`, r.success ? 'ok' : 'err');
    setTimeout(loadSuitesOverview, 800);
  } catch (e) { toast(e.message, 'err'); }
}

async function setCemode(mode) {
  try {
    const r = await apiFetch(`/api/suites/cemode?mode=${mode}`, { method: 'POST' });
    toast(`AT+CEMODE=${mode} → ${r.output}`, 'ok');
    loadPdnStatus();
  } catch (e) { toast(e.message, 'err'); }
}

async function loadPdnStatus() {
  try {
    const d = await apiFetch('/api/suites/pdn');
    const b = document.getElementById('rrcBadge');
    if (b) {
      b.textContent = 'RRC ' + (d.rrc_state || '--');
      b.className = 'badge ' + (d.rrc_state === 'CONNECTED' ? 'badge-sat' : 'badge-serv');
    }
    const out = document.getElementById('pdnStatusOut');
    if (out) {
      out.textContent = `RRC: ${d.cscon}\nCEMODE: ${d.cemode}\nCGDCONT:\n${d.cgdcont}\nCGACT: ${d.cgact}\nCGPADDR: ${d.cgpaddr}\nIMS: ${d.ims}\nMIPC Data: ${d.data_call}\nubus PDN: ${d.ubus_pdn}`;
    }
  } catch (e) { toast(e.message, 'err'); }
}

async function runPdnAction(action) {
  try {
    const apn = document.getElementById('pdnApnIn').value.trim() || 'zap.vivo.com.br';
    const ip_type = parseInt(document.getElementById('pdnIpType').value, 10) || 1;
    const r = await apiFetch('/api/suites/pdn', { method: 'POST', body: JSON.stringify({ action, apn, ip_type }) });
    document.getElementById('pdnStatusOut').textContent = `$ ${r.cmd}\n${r.output}`;
    toast(`PDN ${action} executado!`, 'ok');
  } catch (e) { toast(e.message, 'err'); }
}

async function runSuiteCli() {
  try {
    const suite = document.getElementById('suiteCliName').value;
    const args = document.getElementById('suiteCliArgs').value.trim();
    document.getElementById('suiteCliOut').textContent = `Executando ${suite} ${args}...`;
    const r = await apiFetch('/api/suites/cli', { method: 'POST', body: JSON.stringify({ suite, args }) });
    document.getElementById('suiteCliOut').textContent = `$ ${r.cmd}\n\n${r.output}`;
  } catch (e) { document.getElementById('suiteCliOut').textContent = 'Erro: ' + e.message; }
}

async function runRouterDiag() {
  try {
    const tool = document.getElementById('diagTool').value;
    const target = document.getElementById('diagTarget').value.trim();
    const iface = document.getElementById('diagIface').value.trim();
    document.getElementById('diagOut').textContent = `Executando ${tool} ${target} no roteador...`;
    const r = await apiFetch('/api/suites/diag', { method: 'POST', body: JSON.stringify({ tool, target, iface, count: 4 }) });
    document.getElementById('diagOut').textContent = `$ ${r.cmd}\n\n${r.output}`;
  } catch (e) { document.getElementById('diagOut').textContent = 'Erro: ' + e.message; }
}

async function loadRouterLogs() {
  try {
    const source = document.getElementById('logSource').value;
    const filt = document.getElementById('logFilter').value.trim();
    const r = await apiFetch(`/api/suites/logs?source=${encodeURIComponent(source)}&lines=90&filt=${encodeURIComponent(filt)}`);
    document.getElementById('routerLogsOut').textContent = r.output || '(sem linhas)';
  } catch (e) { document.getElementById('routerLogsOut').textContent = 'Erro: ' + e.message; }
}

async function runPowerAction(action) {
  try {
    const r = await apiFetch('/api/suites/power', { method: 'POST', body: JSON.stringify({ action }) });
    toast(`Ação ${action}: OK`, 'ok');
    if (r.output) document.getElementById('hwNetOut').textContent = typeof r.output === 'string' ? r.output : JSON.stringify(r.output, null, 2);
  } catch (e) { toast(e.message, 'err'); }
}

function initAllAutocompletes() {
  attachAutocomplete('quickSearch', AC_QUICK_ACTIONS, {
    onSelect: (it, inp) => { inp.value = ''; inp.blur(); if (it.run) it.run(); }
  });
  attachAutocomplete('iwParam', AC_IWPRIV, { linkedValId: 'iwVal' });
  attachAutocomplete('iwVal', () => {
    const p = (document.getElementById('iwParam')?.value || '').trim().toLowerCase();
    const found = AC_IWPRIV.find(x => x.cmd.toLowerCase() === p);
    if (found?.values) return found.values;
    if (found?.val !== undefined) return [{ cmd: found.val, cat: 'Sugerido', desc: `Valor sugerido para ${found.cmd} (${found.hint || ''})` }];
    return [{ cmd: '1', cat: 'ON', desc: 'Habilitar / Ativar' }, { cmd: '0', cat: 'OFF', desc: 'Desabilitar / Desativar' }];
  });
  attachAutocomplete('engAtCmd', () => window.CATALOG_AT_EXHAUSTIVE || AC_AT_CMDS);
  attachAutocomplete('trOid', () => window.CATALOG_TR181_ALL || AC_TR181);
  attachAutocomplete('esbpName', AC_ESBP, { linkedValId: 'esbpVal' });
  attachAutocomplete('esbpVal', [
    { cmd: '0', cat: '0', desc: 'Desabilitado / Padrão (ex.: 0 = 4×4 MIMO ativo)' },
    { cmd: '1', cat: '1', desc: 'Habilitado / Ativo (ex.: 1 = downgrade 2×2 ou feature ON)' },
  ]);
  attachAutocomplete('suiteCliArgs', () => {
    const s = document.getElementById('suiteCliName')?.value;
    if (s === 'mobile_cli') return window.CATALOG_MOBILE_CLI_ALL || AC_MOBILE_CLI;
    if (s === 'ubus') return window.CATALOG_UBUS_ALL || AC_UBUS_CLI;
    if (s === 'iwpriv') return window.CATALOG_IWPRIV_LAUNCHER || [];
    if (s === 'hwnat') return window.CATALOG_HWNAT_ALL || [];
    if (s === 'shell') return window.CATALOG_SOC_SHELL_ALL || [];
    if (s === 'ethtool') return [
      { cmd: 'eth0', cat: 'ETH', desc: 'Velocidade, duplex e autonegociação de eth0' },
      { cmd: 'eth1', cat: 'ETH 2.5G', desc: 'Velocidade, duplex e autonegociação de eth1' },
      { cmd: '-S eth0', cat: 'ETH', desc: 'Contadores detalhados de estatísticas da NIC eth0' },
      { cmd: '-r eth0', cat: 'PERIGO [ETH]', desc: 'Força renegociação de link em eth0' },
    ];
    if (s === 'tc') return [
      { cmd: '-s qdisc show', cat: 'QoS', desc: 'Exibe disciplinas de fila (qdisc) e drops' },
      { cmd: '-s class show dev ccmni2', cat: 'QoS', desc: 'Classes de QoS na WAN celular' },
    ];
    if (s === 'iptables') return [
      { cmd: '-L -n -v', cat: 'FW', desc: 'Regras da tabela filter com contadores' },
      { cmd: '-t nat -L -n -v', cat: 'NAT', desc: 'Regras da tabela NAT (MASQUERADE / Port Forwarding)' },
      { cmd: '-t mangle -L -n -v', cat: 'Mangle', desc: 'Regras de marcação TTL/DSCP/MSS' },
      { cmd: '-t mangle -A POSTROUTING -o ccmni2 -j TTL --ttl-set 65', cat: 'PERIGO [TTL]', desc: 'Fixa TTL de saída na WAN celular em 65' },
    ];
    if (s === 'thermal_intf') return [
      { cmd: '--help', cat: 'Térmica', desc: 'Ajuda do utilitário thermal_intf do SoC' },
    ];
    if (s === 'nvram_test') return [
      { cmd: '', cat: 'PERIGO [NVRAM]', desc: '[PERIGO] Executa utilitário nvram_test (inspeção/escrita NVRAM)' },
    ];
    return window.CATALOG_MIPC_ALL || AC_MIPC_CLI;
  });
  attachAutocomplete('logFilter', AC_LOG_FILTERS);
  attachAutocomplete('diagTarget', AC_DIAG_TARGETS);
  attachAutocomplete('diagIface', AC_PCAP_IFACE);
  attachAutocomplete('pdnApnIn', AC_APN);
  attachAutocomplete('pcapIface', AC_PCAP_IFACE);
  attachAutocomplete('pcapBpf', AC_PCAP_BPF);
  attachAutocomplete('simEfId', AC_SIM_EF);
  attachAutocomplete('ussdCode', AC_USSD);
  attachAutocomplete('inPlmnManual', AC_PLMN);
  attachAutocomplete('slPlmn', AC_PLMN);
  attachAutocomplete('inIaApn', AC_APN);
  attachAutocomplete('slApn', AC_APN);
  attachAutocomplete('w2Reg', AC_REGDOMAIN);
  attachAutocomplete('w5Reg', AC_REGDOMAIN);
  attachAutocomplete('fltBand', AC_BANDS_FLT);
}



// --- Root SSH PTY Terminal (xterm.js + /ws/terminal) ---
let rootTerm = null;
let rootFit = null;
let termWs = null;
let termResizeObs = null;

function _setTermBadge(text, cls) {
  const b = document.getElementById('termStateBadge');
  if (!b) return;
  b.textContent = text;
  b.className = 'badge ' + (cls || '');
}

function initRootTermIfNeeded() {
  if (rootTerm || typeof Terminal === 'undefined') return;
  rootTerm = new Terminal({
    cursorBlink: true,
    fontFamily: "'Cascadia Code', 'JetBrains Mono', Consolas, monospace",
    fontSize: 12.5,
    lineHeight: 1.25,
    scrollback: 3000,
    theme: {
      background: '#05080f',
      foreground: '#e2e8f0',
      cursor: '#38bdf8',
      selectionBackground: 'rgba(56,189,248,0.28)',
      black: '#0f172a',
      red: '#ef4444',
      green: '#22c55e',
      yellow: '#f59e0b',
      blue: '#38bdf8',
      magenta: '#a855f7',
      cyan: '#06b6d4',
      white: '#e2e8f0',
    },
  });
  if (typeof FitAddon !== 'undefined' && FitAddon.FitAddon) {
    rootFit = new FitAddon.FitAddon();
    rootTerm.loadAddon(rootFit);
  }
  const el = document.getElementById('rootTerminal');
  if (!el) return;
  rootTerm.open(el);
  if (rootFit) rootFit.fit();
  rootTerm.writeln('\x1b[36m[nx620v-suite]\x1b[0m Terminal Root SSH PTY pronto. Clique em "Conectar" para abrir sessao em admin@roteador (UID 0).');

  rootTerm.onData((data) => {
    if (termWs && termWs.readyState === WebSocket.OPEN) {
      termWs.send(JSON.stringify({ type: 'input', data }));
    }
  });
  rootTerm.onResize(({ cols, rows }) => {
    if (termWs && termWs.readyState === WebSocket.OPEN) {
      termWs.send(JSON.stringify({ type: 'resize', cols, rows }));
    }
  });

  if (typeof ResizeObserver !== 'undefined') {
    termResizeObs = new ResizeObserver(() => {
      if (rootFit && document.getElementById('tab-eng')?.classList.contains('active')) {
        try { rootFit.fit(); } catch {}
      }
    });
    termResizeObs.observe(document.getElementById('termShellWrap'));
  }
}

function connectRootTerm() {
  initRootTermIfNeeded();
  if (!rootTerm) { toast('xterm.js nao carregado.', 'err'); return; }
  if (termWs && termWs.readyState === WebSocket.OPEN) {
    rootTerm.focus();
    return;
  }
  if (rootFit) try { rootFit.fit(); } catch {}
  const cols = rootTerm.cols || 120;
  const rows = rootTerm.rows || 28;
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  const qs = new URLSearchParams({ cols: String(cols), rows: String(rows) });
  if (uiPin) qs.set('pin', uiPin);
  _setTermBadge('CONECTANDO...', 'badge-serv');
  termWs = new WebSocket(`${proto}//${location.host}/ws/terminal?${qs.toString()}`);

  termWs.onmessage = (ev) => {
    try {
      const msg = JSON.parse(ev.data);
      if (msg.type === 'ready') {
        _setTermBadge(`CONECTADO (${msg.user}@${msg.host})`, 'badge-sat');
        rootTerm.clear();
        rootTerm.focus();
        if (rootFit) try { rootFit.fit(); } catch {}
      } else if (msg.type === 'output') {
        rootTerm.write(msg.data || '');
      } else if (msg.type === 'error') {
        _setTermBadge('ERRO', 'badge');
        rootTerm.writeln(`\r\n\x1b[31m[erro] ${msg.message}\x1b[0m`);
        toast('Terminal SSH: ' + msg.message, 'err');
      } else if (msg.type === 'closed') {
        _setTermBadge('ENCERRADO', 'badge');
        rootTerm.writeln('\r\n\x1b[33m[sessao SSH encerrada]\x1b[0m');
      }
    } catch {
      rootTerm.write(ev.data);
    }
  };
  termWs.onclose = () => {
    _setTermBadge('DESCONECTADO', 'badge');
    termWs = null;
  };
}

function disconnectRootTerm() {
  if (termWs) {
    try { termWs.close(); } catch {}
    termWs = null;
  }
  _setTermBadge('DESCONECTADO', 'badge');
}

function sendTermCtrlC() {
  if (termWs && termWs.readyState === WebSocket.OPEN) {
    termWs.send(JSON.stringify({ type: 'input', data: '\x03' }));
    if (rootTerm) rootTerm.focus();
  }
}

function clearRootTerm() {
  if (rootTerm) rootTerm.clear();
}

function toggleTermExpand() {
  const w = document.getElementById('termShellWrap');
  if (!w) return;
  w.classList.toggle('expanded');
  setTimeout(() => { if (rootFit) try { rootFit.fit(); } catch {} }, 220);
}

initCharts();
initAllAutocompletes();
bootstrap();
