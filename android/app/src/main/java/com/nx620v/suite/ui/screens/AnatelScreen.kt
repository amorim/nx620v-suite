package com.nx620v.suite.ui.screens

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.Intent
import android.graphics.Color as AndroidColor
import android.graphics.RectF
import android.net.Uri
import android.widget.Toast
import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.expandVertically
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.animation.shrinkVertically
import androidx.compose.foundation.BorderStroke
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.OpenInNew
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.ContentCopy
import androidx.compose.material.icons.filled.ExpandLess
import androidx.compose.material.icons.filled.ExpandMore
import androidx.compose.material.icons.filled.FilterList
import androidx.compose.material.icons.filled.Layers
import androidx.compose.material.icons.filled.MyLocation
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Sync
import androidx.compose.material3.Button
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.FilterChip
import androidx.compose.material3.FloatingActionButtonDefaults
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.ModalBottomSheet
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.SmallFloatingActionButton
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableDoubleStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.rememberUpdatedState
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.luminance
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.viewinterop.AndroidView
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
import androidx.lifecycle.compose.LocalLifecycleOwner
import com.nx620v.suite.data.AnatelSite
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.LocalNxSemanticColors
import com.nx620v.suite.ui.theme.SignalPoor
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import org.maplibre.android.MapLibre
import org.maplibre.android.camera.CameraPosition
import org.maplibre.android.camera.CameraUpdateFactory
import org.maplibre.android.geometry.LatLng
import org.maplibre.android.maps.MapLibreMap
import org.maplibre.android.maps.MapView
import org.maplibre.android.maps.Style
import java.util.Locale

private val BR_UFS = listOf(
    "", "AC", "AL", "AM", "AP", "BA", "CE", "DF", "ES", "GO", "MA", "MG",
    "MS", "MT", "PA", "PB", "PE", "PI", "PR", "RJ", "RN", "RO", "RR", "RS",
    "SC", "SE", "SP", "TO",
)
private val TECH_PRIORITY = listOf("NR", "LTE", "WCDMA", "GSM", "CDMA")
private val SEI_AMBER = Color(0xFFF59E0B)

private fun defaultTechFor(site: AnatelSite): String? {
    for (p in TECH_PRIORITY) {
        if (site.techs.any { it.tech == p }) return p
    }
    return site.techs.firstOrNull()?.tech
}

private fun copyToClipboard(context: Context, label: String, text: String, msg: String) {
    val cm = context.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
    cm?.setPrimaryClip(ClipData.newPlainText(label, text))
    Toast.makeText(context, msg, Toast.LENGTH_SHORT).show()
}

@OptIn(ExperimentalMaterial3Api::class, ExperimentalLayoutApi::class)
@Composable
fun AnatelScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    val context = LocalContext.current
    val lifecycleOwner = LocalLifecycleOwner.current
    val scope = rememberCoroutineScope()
    val sem = LocalNxSemanticColors.current
    val isDark = MaterialTheme.colorScheme.background.luminance() < 0.5f
    val st = state.anatelStatus

    // Filters
    var syncUf by remember { mutableStateOf("") }
    var fltOp by remember { mutableStateOf("") }
    var fltTech by remember { mutableStateOf("") }
    var fltBand by remember { mutableStateOf("") }
    var fltSearch by remember { mutableStateOf("") }
    var fltMassive by remember { mutableStateOf(false) }
    var fltShowSei by remember { mutableStateOf(true) }
    var fltSeiOnly by remember { mutableStateOf(false) }
    var mapStyle by remember { mutableStateOf(AnatelMapStyle.VECTOR) }

    // Sheets
    var showFilterSheet by remember { mutableStateOf(false) }
    var showSyncSheet by remember { mutableStateOf(false) }

    // Selected site card
    var openedSites by remember { mutableStateOf<List<AnatelSite>>(emptyList()) }
    var selectedStationId by remember { mutableStateOf<Long?>(null) }
    var selectedTech by remember { mutableStateOf<String?>(null) }
    var cardCollapsed by remember { mutableStateOf(false) }

    // MapLibre refs
    val layer = remember { AnatelMapLayer() }
    var mapRef by remember { mutableStateOf<MapLibreMap?>(null) }
    var styleRef by remember { mutableStateOf<Style?>(null) }
    var currentZoom by remember { mutableDoubleStateOf(13.0) }
    var reloadTrigger by remember { mutableStateOf(0) }

    val latestSites by rememberUpdatedState(state.anatelSites)
    val latestFltOp by rememberUpdatedState(fltOp)
    val latestFltTech by rememberUpdatedState(fltTech)
    val latestFltBand by rememberUpdatedState(fltBand)
    val latestFltMassive by rememberUpdatedState(fltMassive)
    val latestFltShowSei by rememberUpdatedState(fltShowSei)
    val latestFltSeiOnly by rememberUpdatedState(fltSeiOnly)
    val latestIsDark by rememberUpdatedState(isDark)
    val latestSelectedSite by rememberUpdatedState(
        openedSites.firstOrNull { it.stationId == selectedStationId } ?: openedSites.firstOrNull(),
    )
    val latestSelectedTech by rememberUpdatedState(selectedTech)

    val mapView = remember {
        MapLibre.getInstance(context)
        MapView(context).apply { onCreate(null) }
    }

    LaunchedEffect(state.connected) {
        if (state.connected) vm.refreshAnatelAll()
    }

    // MapView lifecycle
    DisposableEffect(lifecycleOwner, mapView) {
        val observer = LifecycleEventObserver { _, event ->
            when (event) {
                Lifecycle.Event.ON_START -> mapView.onStart()
                Lifecycle.Event.ON_RESUME -> mapView.onResume()
                Lifecycle.Event.ON_PAUSE -> mapView.onPause()
                Lifecycle.Event.ON_STOP -> mapView.onStop()
                Lifecycle.Event.ON_DESTROY -> mapView.onDestroy()
                else -> {}
            }
        }
        lifecycleOwner.lifecycle.addObserver(observer)
        onDispose {
            lifecycleOwner.lifecycle.removeObserver(observer)
            mapView.onStop()
            mapView.onDestroy()
        }
    }

    fun fetchViewport() {
        val map = mapRef ?: return
        val bounds = map.projection.visibleRegion.latLngBounds
        val z = map.cameraPosition.zoom
        currentZoom = z
        vm.loadAnatelViewport(
            south = bounds.latitudeSouth,
            north = bounds.latitudeNorth,
            west = bounds.longitudeWest,
            east = bounds.longitudeEast,
            zoom = z,
            operator = latestFltOp,
            tech = latestFltTech,
            band = latestFltBand.trim(),
            massiveMimo = latestFltMassive,
            showSei = latestFltShowSei,
            seiOnly = latestFltSeiOnly,
        )
    }

    // Initialize MapLibreMap once
    LaunchedEffect(mapView) {
        mapView.getMapAsync { map ->
            mapRef = map
            val initLat = state.antennaLat.toDoubleOrNull()
            val initLon = state.antennaLon.toDoubleOrNull()
            val startPos = CameraPosition.Builder()
                .target(LatLng(initLat ?: -14.235, initLon ?: -51.925))
                .zoom(if (initLat != null && initLon != null) 13.0 else 4.0)
                .build()
            map.cameraPosition = startPos
            map.uiSettings.isLogoEnabled = false
            map.uiSettings.isAttributionEnabled = false
            map.uiSettings.isCompassEnabled = false

            map.addOnCameraIdleListener {
                reloadTrigger++
            }

            map.addOnCameraMoveListener {
                val sel = latestSelectedSite
                val tech = latestSelectedTech
                if (sel != null && tech != null) {
                    layer.setFocus(styleRef, sel, tech, map.cameraPosition.zoom)
                }
            }

            map.addOnMapClickListener { latLng ->
                val pt = map.projection.toScreenLocation(latLng)
                val pad = 18f * context.resources.displayMetrics.density
                val box = RectF(pt.x - pad, pt.y - pad, pt.x + pad, pt.y + pad)
                when (val hit = layer.handleTap(map, box)) {
                    is AnatelTapHit.Cluster -> {
                        map.animateCamera(
                            CameraUpdateFactory.newLatLngZoom(LatLng(hit.lat, hit.lon), hit.zoom),
                            500,
                        )
                        true
                    }
                    is AnatelTapHit.Site -> {
                        scope.launch {
                            val ids = if (hit.nearbyIds.isNotEmpty()) hit.nearbyIds else listOf(hit.stationId)
                            val resolved = vm.getAnatelSitesByIds(ids)
                            if (resolved.isNotEmpty()) {
                                val ordered = resolved.sortedBy { if (it.stationId == hit.stationId) 0 else 1 }
                                openedSites = ordered
                                selectedStationId = hit.stationId
                                selectedTech = defaultTechFor(ordered.first())
                                cardCollapsed = false
                            }
                        }
                        true
                    }
                    null -> false
                }
            }

            map.addOnMapLongClickListener { latLng ->
                val latStr = String.format(Locale.US, "%.6f", latLng.latitude)
                val lonStr = String.format(Locale.US, "%.6f", latLng.longitude)
                vm.saveAntennaCoords(latStr, lonStr)
                true
            }

            map.setStyle(AnatelMapLayer.buildStyle(mapStyle, latestIsDark)) { loaded ->
                styleRef = loaded
                layer.install(context, loaded, latestIsDark)
                layer.setAntenna(loaded, state.antennaLat.toDoubleOrNull(), state.antennaLon.toDoubleOrNull())
                fetchViewport()
            }
        }
    }

    // Re-apply style when theme or style mode changes
    LaunchedEffect(mapStyle, isDark) {
        val map = mapRef ?: return@LaunchedEffect
        styleRef = null
        map.setStyle(AnatelMapLayer.buildStyle(mapStyle, isDark)) { loaded ->
            styleRef = loaded
            layer.install(context, loaded, isDark)
            layer.setAntenna(loaded, state.antennaLat.toDoubleOrNull(), state.antennaLon.toDoubleOrNull())
            layer.setFocus(loaded, latestSelectedSite, latestSelectedTech, map.cameraPosition.zoom)
            if (state.anatelClusters.isNotEmpty()) {
                layer.setClusters(loaded, state.anatelClusters, map.cameraPosition.zoom)
            } else {
                layer.setSites(loaded, state.anatelSites, map.cameraPosition.zoom)
            }
        }
    }

    // Debounced viewport reload (purely local phone RAM, works offline too)
    LaunchedEffect(reloadTrigger, fltOp, fltTech, fltBand, fltMassive, fltShowSei, fltSeiOnly, st.totalSites) {
        if (styleRef == null) return@LaunchedEffect
        delay(80L)
        fetchViewport()
    }

    // Push clusters / sites to MapLibre
    LaunchedEffect(styleRef, state.anatelClusters, state.anatelSites, currentZoom) {
        val s = styleRef ?: return@LaunchedEffect
        if (state.anatelClusters.isNotEmpty()) {
            layer.setClusters(s, state.anatelClusters, currentZoom)
        } else {
            layer.setSites(s, state.anatelSites, currentZoom)
        }
    }

    // Push antenna marker & estimated serving tower link
    LaunchedEffect(styleRef, state.antennaLat, state.antennaLon, state.telemetry.estimatedTowers) {
        val s = styleRef ?: return@LaunchedEffect
        val aLat = state.antennaLat.toDoubleOrNull()
        val aLon = state.antennaLon.toDoubleOrNull()
        layer.setAntenna(s, aLat, aLon)
        val topTw = state.telemetry.estimatedTowers.firstOrNull()
        layer.setEstimatedLink(s, aLat, aLon, topTw?.lat, topTw?.lon)
    }

    // Push focused site highlight & sector petals
    LaunchedEffect(styleRef, latestSelectedSite, selectedTech, currentZoom) {
        layer.setFocus(styleRef, latestSelectedSite, selectedTech, currentZoom)
    }

    val activeFilterCount = listOf(
        fltOp.isNotBlank(),
        fltTech.isNotBlank(),
        fltBand.isNotBlank(),
        fltMassive,
        !fltShowSei,
        fltSeiOnly,
    ).count { it }

    Box(modifier = Modifier.fillMaxSize()) {
        // Full-bleed MapLibre vector map
        AndroidView(
            factory = { mapView },
            modifier = Modifier.fillMaxSize(),
        )

        // Top floating status + quick controls bar
        Surface(
            shape = RoundedCornerShape(16.dp),
            color = MaterialTheme.colorScheme.surface.copy(alpha = 0.92f),
            tonalElevation = 4.dp,
            border = BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.6f)),
            modifier = Modifier
                .align(Alignment.TopCenter)
                .fillMaxWidth()
                .padding(horizontal = 12.dp, vertical = 10.dp),
        ) {
            Column(
                modifier = Modifier.padding(horizontal = 12.dp, vertical = 8.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp),
            ) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.SpaceBetween,
                ) {
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(6.dp),
                        modifier = Modifier.weight(1f),
                    ) {
                        StatusPill("${st.totalSites} ERBs", MaterialTheme.colorScheme.primary)
                        if (st.seiSites > 0) {
                            StatusPill("${st.seiSites} SEI", SEI_AMBER)
                        }
                        if (state.anatelInViewCount > 0) {
                            Text(
                                text = "${state.anatelInViewCount} na área",
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                                maxLines = 1,
                                overflow = TextOverflow.Ellipsis,
                            )
                        }
                    }
                    Row(horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                        IconButton(onClick = { showFilterSheet = true }, modifier = Modifier.size(34.dp)) {
                            Icon(
                                Icons.Filled.FilterList,
                                contentDescription = "Filtros",
                                tint = if (activeFilterCount > 0) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurfaceVariant,
                                modifier = Modifier.size(20.dp),
                            )
                        }
                        IconButton(onClick = { showSyncSheet = true }, modifier = Modifier.size(34.dp)) {
                            Icon(
                                Icons.Filled.Sync,
                                contentDescription = "Sincronizar",
                                tint = if (st.sync.running) sem.info else MaterialTheme.colorScheme.onSurfaceVariant,
                                modifier = Modifier.size(20.dp),
                            )
                        }
                    }
                }
                if (st.sync.running) {
                    LinearProgressIndicator(
                        progress = { (st.sync.progress / 100f).coerceIn(0f, 1f) },
                        modifier = Modifier.fillMaxWidth().height(4.dp).clip(RoundedCornerShape(2.dp)),
                    )
                    Text(
                        text = "${st.sync.phase} (${st.sync.progress}%)",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
            }
        }

        // Right-side floating action buttons (style switcher & center on antenna)
        Column(
            modifier = Modifier
                .align(Alignment.CenterEnd)
                .padding(end = 12.dp),
            verticalArrangement = Arrangement.spacedBy(8.dp),
        ) {
            SmallFloatingActionButton(
                onClick = {
                    val styles = AnatelMapStyle.entries
                    mapStyle = styles[(styles.indexOf(mapStyle) + 1) % styles.size]
                    Toast.makeText(context, "Mapa: ${mapStyle.label}", Toast.LENGTH_SHORT).show()
                },
                containerColor = MaterialTheme.colorScheme.surface.copy(alpha = 0.94f),
                elevation = FloatingActionButtonDefaults.elevation(defaultElevation = 3.dp),
            ) {
                Icon(Icons.Filled.Layers, contentDescription = "Estilo do mapa", modifier = Modifier.size(18.dp))
            }
            SmallFloatingActionButton(
                onClick = {
                    val lat = state.antennaLat.toDoubleOrNull()
                    val lon = state.antennaLon.toDoubleOrNull()
                    if (lat != null && lon != null && mapRef != null) {
                        mapRef?.animateCamera(CameraUpdateFactory.newLatLngZoom(LatLng(lat, lon), 13.5), 500)
                    } else {
                        Toast.makeText(context, "Segure no mapa para definir a antena", Toast.LENGTH_SHORT).show()
                    }
                },
                containerColor = MaterialTheme.colorScheme.surface.copy(alpha = 0.94f),
                elevation = FloatingActionButtonDefaults.elevation(defaultElevation = 3.dp),
            ) {
                Icon(Icons.Filled.MyLocation, contentDescription = "Minha antena", modifier = Modifier.size(18.dp))
            }
        }

        // Floating collapsible AnatelSiteCard (ported from Efira)
        if (openedSites.isNotEmpty()) {
            Box(
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .fillMaxWidth()
                    .padding(horizontal = 12.dp, vertical = 12.dp),
            ) {
                EfiraStyleSiteCard(
                    sites = openedSites,
                    selectedStationId = selectedStationId,
                    selectedTech = selectedTech,
                    collapsed = cardCollapsed,
                    onSelectSite = { s ->
                        selectedStationId = s.stationId
                        selectedTech = defaultTechFor(s)
                    },
                    onSelectTech = { selectedTech = it },
                    onToggleCollapsed = { cardCollapsed = !cardCollapsed },
                    onClose = {
                        openedSites = emptyList()
                        selectedStationId = null
                        selectedTech = null
                    },
                )
            }
        }
    }

    // Filter & Search Bottom Sheet
    if (showFilterSheet) {
        ModalBottomSheet(onDismissRequest = { showFilterSheet = false }) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 18.dp)
                    .padding(bottom = 24.dp)
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Text("Filtros e Busca Anatel", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)

                OutlinedTextField(
                    value = fltSearch,
                    onValueChange = { fltSearch = it },
                    label = { Text("Cidade, ID, indicativo SEI ou protocolo") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )
                Button(
                    onClick = {
                        val q = fltSearch.trim()
                        if (q.isNotEmpty()) {
                            scope.launch {
                                val hits = vm.searchAnatelSitesSuspend(
                                    operator = fltOp, tech = fltTech, band = fltBand.trim(),
                                    search = q, massiveMimo = fltMassive, showSei = fltShowSei, seiOnly = fltSeiOnly,
                                )
                                if (hits.isNotEmpty()) {
                                    val first = hits.first()
                                    mapRef?.animateCamera(CameraUpdateFactory.newLatLngZoom(LatLng(first.lat, first.lon), 15.0), 500)
                                    openedSites = listOf(first)
                                    selectedStationId = first.stationId
                                    selectedTech = defaultTechFor(first)
                                    cardCollapsed = false
                                    showFilterSheet = false
                                } else {
                                    Toast.makeText(context, "Nenhuma estação encontrada", Toast.LENGTH_SHORT).show()
                                }
                            }
                        } else {
                            showFilterSheet = false
                            fetchViewport()
                        }
                    },
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Icon(Icons.Filled.Search, contentDescription = null, modifier = Modifier.size(16.dp))
                    Spacer(Modifier.width(6.dp))
                    Text("Buscar e ir até o local")
                }

                HorizontalDivider()

                Text("Operadora", style = MaterialTheme.typography.labelMedium)
                Row(
                    modifier = Modifier.horizontalScroll(rememberScrollState()),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    listOf("" to "Todas", "VIVO" to "Vivo", "CLARO" to "Claro", "TIM" to "TIM", "BRISANET" to "Brisanet", "ALGAR" to "Algar", "UNIFIQUE" to "Unifique", "LIGGA" to "Ligga", "IEZ" to "Iez!").forEach { (k, lbl) ->
                        FilterChip(selected = fltOp == k, onClick = { fltOp = k }, label = { Text(lbl) })
                    }
                }

                Text("Tecnologia", style = MaterialTheme.typography.labelMedium)
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    listOf("" to "Todas", "NR" to "5G NR", "LTE" to "4G LTE", "WCDMA" to "3G", "GSM" to "2G").forEach { (k, lbl) ->
                        FilterChip(selected = fltTech == k, onClick = { fltTech = k }, label = { Text(lbl) })
                    }
                }

                OutlinedTextField(
                    value = fltBand,
                    onValueChange = { fltBand = it },
                    label = { Text("Banda (ex: n78, B3)") },
                    singleLine = true,
                    modifier = Modifier.fillMaxWidth(),
                )

                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                    Text("Apenas Massive MIMO", style = MaterialTheme.typography.bodyMedium)
                    Switch(checked = fltMassive, onCheckedChange = { fltMassive = it })
                }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                    Text("Mostrar estações SEI (pendentes)", style = MaterialTheme.typography.bodyMedium)
                    Switch(checked = fltShowSei, enabled = !fltSeiOnly, onCheckedChange = { fltShowSei = it })
                }
                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                    Text("Somente SEI", style = MaterialTheme.typography.bodyMedium, color = SEI_AMBER)
                    Switch(
                        checked = fltSeiOnly,
                        onCheckedChange = {
                            fltSeiOnly = it
                            if (it) fltShowSei = true
                        },
                    )
                }
            }
        }
    }

    // Sync & Antenna Coords Bottom Sheet
    if (showSyncSheet) {
        var latIn by remember(state.antennaLat) { mutableStateOf(state.antennaLat) }
        var lonIn by remember(state.antennaLon) { mutableStateOf(state.antennaLon) }
        ModalBottomSheet(onDismissRequest = { showSyncSheet = false }) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .padding(horizontal = 18.dp)
                    .padding(bottom = 24.dp)
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(12.dp),
            ) {
                Text("Base Anatel & Antena", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
                Text(
                    "${st.totalSites} estações licenciadas · ${st.seiSites} SEI · ${st.ufs.size} UF(s)",
                    style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )

                Row(
                    modifier = Modifier.horizontalScroll(rememberScrollState()),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    BR_UFS.forEach { uf ->
                        FilterChip(
                            selected = syncUf == uf,
                            onClick = { syncUf = uf },
                            label = { Text(if (uf.isEmpty()) "Brasil" else uf) },
                        )
                    }
                }
                Button(
                    onClick = { vm.startAnatelSync(syncUf) },
                    enabled = !st.sync.running && !state.anatelBusy,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Icon(Icons.Filled.Sync, contentDescription = null, modifier = Modifier.size(16.dp))
                    Spacer(Modifier.width(8.dp))
                    Text(if (syncUf.isEmpty()) "Baixar Brasil completo (local)" else "Baixar UF $syncUf (local)")
                }
                if (st.totalSites > 0) {
                    androidx.compose.material3.OutlinedButton(
                        onClick = { vm.clearLocalAnatel() },
                        enabled = !st.sync.running,
                        modifier = Modifier.fillMaxWidth(),
                    ) {
                        Text("Limpar cache local")
                    }
                }

                HorizontalDivider()

                Text("Coordenadas da Antena (ou segure no mapa)", style = MaterialTheme.typography.labelMedium)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = latIn,
                        onValueChange = { latIn = it },
                        label = { Text("Latitude") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                        modifier = Modifier.weight(1f),
                    )
                    OutlinedTextField(
                        value = lonIn,
                        onValueChange = { lonIn = it },
                        label = { Text("Longitude") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                        modifier = Modifier.weight(1f),
                    )
                }
                Button(
                    onClick = {
                        vm.saveAntennaCoords(latIn, lonIn)
                        val la = latIn.toDoubleOrNull()
                        val lo = lonIn.toDoubleOrNull()
                        if (la != null && lo != null) {
                            mapRef?.animateCamera(CameraUpdateFactory.newLatLngZoom(LatLng(la, lo), 13.5), 500)
                        }
                        showSyncSheet = false
                    },
                    enabled = state.connected && latIn.isNotBlank() && lonIn.isNotBlank(),
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text("Salvar e centralizar")
                }
            }
        }
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun EfiraStyleSiteCard(
    sites: List<AnatelSite>,
    selectedStationId: Long?,
    selectedTech: String?,
    collapsed: Boolean,
    onSelectSite: (AnatelSite) -> Unit,
    onSelectTech: (String) -> Unit,
    onToggleCollapsed: () -> Unit,
    onClose: () -> Unit,
) {
    val context = LocalContext.current
    val site = sites.firstOrNull { it.stationId == selectedStationId } ?: sites.first()
    val opCol = remember(site.entity) { Color(AndroidColor.parseColor(AnatelMapLayer.entityColorHex(site.entity))) }
    val activeTech = site.techs.firstOrNull { it.tech == selectedTech } ?: site.techs.firstOrNull()

    Surface(
        shape = RoundedCornerShape(18.dp),
        color = MaterialTheme.colorScheme.surface.copy(alpha = 0.96f),
        tonalElevation = 6.dp,
        border = BorderStroke(
            1.dp,
            if (site.isSei) SEI_AMBER.copy(alpha = 0.6f) else MaterialTheme.colorScheme.outlineVariant,
        ),
        modifier = Modifier.fillMaxWidth(),
    ) {
        Column(modifier = Modifier.fillMaxWidth()) {
            // Header
            Row(
                modifier = Modifier
                    .fillMaxWidth()
                    .clickable(onClick = onToggleCollapsed)
                    .padding(start = 14.dp, end = 6.dp, top = 10.dp, bottom = 10.dp),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(10.dp),
            ) {
                Box(Modifier.size(12.dp).clip(CircleShape).background(opCol))
                Column(Modifier.weight(1f)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        Text(
                            text = site.entity,
                            style = MaterialTheme.typography.titleSmall,
                            fontWeight = FontWeight.Bold,
                            maxLines = 1,
                            overflow = TextOverflow.Ellipsis,
                        )
                        if (site.isSei) {
                            StatusPill(if (site.seiUpgrade) "SEI Upgrade" else "SEI", SEI_AMBER)
                        }
                        if (site.hasMassiveMimo) {
                            StatusPill("mMIMO", MaterialTheme.colorScheme.tertiary)
                        }
                    }
                    Text(
                        text = "${site.displayId} · ${site.city}/${site.uf}",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                IconButton(
                    onClick = {
                        val uri = Uri.parse("geo:${site.lat},${site.lon}?q=${site.lat},${site.lon}(${Uri.encode("${site.entity} ${site.displayId}")})")
                        runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, uri)) }
                    },
                    modifier = Modifier.size(32.dp),
                ) {
                    Icon(Icons.AutoMirrored.Filled.OpenInNew, contentDescription = "Maps", modifier = Modifier.size(16.dp))
                }
                IconButton(onClick = onToggleCollapsed, modifier = Modifier.size(32.dp)) {
                    Icon(if (collapsed) Icons.Filled.ExpandLess else Icons.Filled.ExpandMore, contentDescription = null, modifier = Modifier.size(18.dp))
                }
                IconButton(onClick = onClose, modifier = Modifier.size(32.dp)) {
                    Icon(Icons.Filled.Close, contentDescription = "Fechar", modifier = Modifier.size(18.dp))
                }
            }

            AnimatedVisibility(
                visible = !collapsed,
                enter = expandVertically() + fadeIn(),
                exit = shrinkVertically() + fadeOut(),
            ) {
                Column(
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(max = 280.dp)
                        .verticalScroll(rememberScrollState())
                        .padding(horizontal = 14.dp)
                        .padding(bottom = 14.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp),
                ) {
                    // Multi-station switcher
                    if (sites.size > 1) {
                        Row(
                            modifier = Modifier.horizontalScroll(rememberScrollState()),
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            sites.forEach { s ->
                                FilterChip(
                                    selected = s.stationId == site.stationId,
                                    onClick = { onSelectSite(s) },
                                    label = { Text(if (s.isSei) "${s.entity} (SEI)" else s.entity, style = MaterialTheme.typography.labelSmall) },
                                )
                            }
                        }
                    }

                    // SEI notice banner
                    if (site.isSei) {
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(RoundedCornerShape(10.dp))
                                .background(SEI_AMBER.copy(alpha = 0.14f))
                                .border(1.dp, SEI_AMBER.copy(alpha = 0.45f), RoundedCornerShape(10.dp))
                                .clickable(enabled = site.seiProtocol.isNotBlank()) {
                                    copyToClipboard(context, "SEI", site.seiProtocol, "Protocolo SEI copiado")
                                }
                                .padding(horizontal = 10.dp, vertical = 7.dp),
                        ) {
                            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
                                Text(
                                    text = buildString {
                                        append(if (site.seiUpgrade) "SEI Upgrade" else "Processo SEI")
                                        if (site.seiProtocol.isNotBlank()) append(" · ${site.seiProtocol}")
                                        if (site.seiDate.isNotBlank()) append(" (${site.seiDate})")
                                    },
                                    style = MaterialTheme.typography.labelSmall,
                                    fontWeight = FontWeight.Bold,
                                    color = SEI_AMBER,
                                    modifier = Modifier.weight(1f),
                                )
                                if (site.seiProtocol.isNotBlank()) {
                                    Icon(Icons.Filled.ContentCopy, contentDescription = null, tint = SEI_AMBER, modifier = Modifier.size(13.dp))
                                }
                            }
                            Text(
                                text = if (site.seiUpgrade) {
                                    "Upgrade pendente no SEI — bandas destacadas em âmbar."
                                } else {
                                    "Licenciamento pendente no SEI (pode já estar ativa no ar)."
                                },
                                style = MaterialTheme.typography.labelSmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant,
                            )
                        }
                    }

                    if (site.address.isNotBlank()) {
                        Text(
                            text = site.address,
                            style = MaterialTheme.typography.bodySmall,
                            color = MaterialTheme.colorScheme.onSurfaceVariant,
                            modifier = Modifier.clickable {
                                copyToClipboard(context, "Endereço", site.address, "Endereço copiado")
                            },
                        )
                    }
                    Text(
                        text = String.format(Locale.US, "%.5f, %.5f", site.lat, site.lon),
                        style = MaterialTheme.typography.labelSmall,
                        fontFamily = FontFamily.Monospace,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.clickable {
                            copyToClipboard(context, "Coords", String.format(Locale.US, "%.5f, %.5f", site.lat, site.lon), "Coordenadas copiadas")
                        },
                    )

                    // Tech tabs
                    if (site.techs.isNotEmpty()) {
                        Row(
                            modifier = Modifier.horizontalScroll(rememberScrollState()),
                            horizontalArrangement = Arrangement.spacedBy(6.dp),
                        ) {
                            site.techs.forEach { tc ->
                                FilterChip(
                                    selected = activeTech?.tech == tc.tech,
                                    onClick = { onSelectTech(tc.tech) },
                                    label = { Text("${tc.tech} (${tc.bands.size})", style = MaterialTheme.typography.labelSmall) },
                                )
                            }
                        }
                    }

                    // Active tech bands
                    activeTech?.bands?.forEach { b ->
                        val tag = AnatelMapLayer.formatBandTag(b.band, activeTech.tech)
                        val isUpgraded = site.seiUpgrade && (
                            "${activeTech.tech.uppercase(Locale.US)}:${b.band.uppercase(Locale.US)}" in site.seiUpgradedBands ||
                                b.band.uppercase(Locale.US) in site.seiUpgradedBands ||
                                tag.uppercase(Locale.US) in site.seiUpgradedBands
                            )
                        Column(
                            modifier = Modifier
                                .fillMaxWidth()
                                .clip(RoundedCornerShape(10.dp))
                                .background(
                                    if (isUpgraded) SEI_AMBER.copy(alpha = 0.14f)
                                    else MaterialTheme.colorScheme.surfaceContainer,
                                )
                                .border(
                                    1.dp,
                                    if (isUpgraded) SEI_AMBER.copy(alpha = 0.55f)
                                    else MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.5f),
                                    RoundedCornerShape(10.dp),
                                )
                                .padding(horizontal = 10.dp, vertical = 7.dp),
                            verticalArrangement = Arrangement.spacedBy(2.dp),
                        ) {
                            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                                Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                                    Text(tag, style = MaterialTheme.typography.bodySmall, fontWeight = FontWeight.Bold)
                                    b.nrMode?.let { StatusPill(it, MaterialTheme.colorScheme.primary) }
                                    if (isUpgraded) StatusPill("SEI", SEI_AMBER)
                                }
                                if (b.totalBwMhz > 0.0) {
                                    Text(
                                        text = AnatelMapLayer.formatBw(b.totalBwMhz),
                                        style = MaterialTheme.typography.labelSmall,
                                        fontFamily = FontFamily.Monospace,
                                        fontWeight = FontWeight.SemiBold,
                                    )
                                }
                            }
                            val meta = listOfNotNull(
                                b.powerW?.let { "${it} W" },
                                b.rruInfo?.let { ri ->
                                    listOfNotNull(
                                        ri.vendor.takeIf { it.isNotBlank() },
                                        ri.mimo,
                                        if (ri.massive) "mMIMO" else null,
                                    ).joinToString(" · ")
                                },
                                b.date,
                            ).joinToString(" · ")
                            if (meta.isNotBlank()) {
                                Text(meta, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                        }
                    }

                    // Active tech sectors
                    if (activeTech != null && activeTech.sectors.isNotEmpty()) {
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp), verticalArrangement = Arrangement.spacedBy(4.dp)) {
                            activeTech.sectors.forEach { sec ->
                                val txt = listOfNotNull(
                                    "${sec.azimuthDeg}°",
                                    sec.beamwidthDeg?.let { "BW ${it}°" },
                                    sec.heightM?.let { "H ${it}m" },
                                    sec.tiltDeg?.let { "T ${it}°" },
                                ).joinToString(" · ")
                                StatusPill(txt, MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                        }
                    }
                }
            }
        }
    }
}
