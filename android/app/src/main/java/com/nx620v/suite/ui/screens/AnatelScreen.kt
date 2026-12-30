package com.nx620v.suite.ui.screens

import android.content.Intent
import android.net.Uri
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.horizontalScroll
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.automirrored.filled.OpenInNew
import androidx.compose.material.icons.filled.FilterList
import androidx.compose.material.icons.filled.Map
import androidx.compose.material.icons.filled.MyLocation
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.filled.Sync
import androidx.compose.material3.Button
import androidx.compose.material3.FilterChip
import androidx.compose.material3.Icon
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Surface
import androidx.compose.material3.Switch
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import com.nx620v.suite.data.AnatelSite
import com.nx620v.suite.ui.AppUiState
import com.nx620v.suite.ui.MainViewModel
import com.nx620v.suite.ui.components.NxHelpLabel
import com.nx620v.suite.ui.components.SectionCard
import com.nx620v.suite.ui.components.StatusPill
import com.nx620v.suite.ui.theme.LocalNxSemanticColors
import com.nx620v.suite.ui.theme.SignalPoor
import java.util.Locale
import kotlin.math.cos
import kotlin.math.min
import kotlin.math.roundToInt
import kotlin.math.sin

private val BR_UFS = listOf(
    "", "AC", "AL", "AM", "AP", "BA", "CE", "DF", "ES", "GO", "MA", "MG",
    "MS", "MT", "PA", "PB", "PE", "PI", "PR", "RJ", "RN", "RO", "RR", "RS",
    "SC", "SE", "SP", "TO",
)

private fun operatorColor(entity: String): Color {
    val u = entity.uppercase(Locale.US)
    return when {
        "VIVO" in u || "TELEFONICA" in u -> Color(0xFF9333EA)
        "CLARO" in u -> Color(0xFFDC2626)
        "TIM" in u -> Color(0xFF2563EB)
        "BRISANET" in u -> Color(0xFFEA580C)
        "ALGAR" in u -> Color(0xFF16A34A)
        "UNIFIQUE" in u -> Color(0xFF0891B2)
        "OI" in u -> Color(0xFFEAB308)
        else -> Color(0xFF64748B)
    }
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
fun AnatelScreen(
    state: AppUiState,
    vm: MainViewModel,
) {
    val context = LocalContext.current
    val sem = LocalNxSemanticColors.current
    val st = state.anatelStatus

    var syncUf by remember { mutableStateOf("") }
    var latInput by remember(state.antennaLat) { mutableStateOf(state.antennaLat) }
    var lonInput by remember(state.antennaLon) { mutableStateOf(state.antennaLon) }
    var fltOp by remember { mutableStateOf("") }
    var fltTech by remember { mutableStateOf("") }
    var fltBand by remember { mutableStateOf("") }
    var fltSearch by remember { mutableStateOf("") }
    var fltMassive by remember { mutableStateOf(false) }
    var radiusKm by remember { mutableStateOf(10.0) }

    LaunchedEffect(state.connected) {
        if (state.connected) {
            vm.refreshAnatelAll()
        }
    }

    LazyColumn(
        modifier = Modifier.fillMaxSize(),
        contentPadding = PaddingValues(14.dp),
        verticalArrangement = Arrangement.spacedBy(12.dp),
    ) {
        // 1. Base Anatel & Sincronização
        item {
            SectionCard(
                title = "Base Anatel (ERBs no Roteador)",
                subtitle = "${st.totalSites} estações · ${st.ufs.size} UF(s) carregadas",
                icon = Icons.Filled.Sync,
                helpTip = "Baixa e indexa a base oficial de ERBs da Anatel localmente no roteador.",
                trailing = {
                    StatusPill(
                        text = if (st.sync.running) "${st.sync.progress}%" else if (st.totalSites > 0) "PRONTA" else "VAZIA",
                        color = if (st.sync.running) sem.info else if (st.totalSites > 0) sem.success else MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                },
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .horizontalScroll(rememberScrollState()),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    BR_UFS.forEach { uf ->
                        FilterChip(
                            selected = syncUf == uf,
                            onClick = { syncUf = uf },
                            label = { Text(if (uf.isEmpty()) "Brasil" else uf, style = MaterialTheme.typography.labelSmall) },
                        )
                    }
                }
                if (st.sync.running) {
                    LinearProgressIndicator(
                        progress = { (st.sync.progress / 100f).coerceIn(0f, 1f) },
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(6.dp)
                            .clip(RoundedCornerShape(3.dp)),
                    )
                    Text(
                        text = "${st.sync.phase} · ${st.sync.imported} estações importadas",
                        style = MaterialTheme.typography.labelSmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                    )
                }
                if (st.sync.error.isNotBlank()) {
                    Text(
                        text = st.sync.error,
                        style = MaterialTheme.typography.bodySmall,
                        color = SignalPoor,
                    )
                }
                Button(
                    onClick = { vm.startAnatelSync(syncUf) },
                    enabled = state.connected && !st.sync.running && !state.anatelBusy,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Icon(Icons.Filled.Sync, contentDescription = null, modifier = Modifier.size(16.dp))
                    Spacer(Modifier.width(8.dp))
                    Text(if (syncUf.isEmpty()) "Sincronizar Brasil completo" else "Sincronizar UF $syncUf")
                }
            }
        }

        // 2. Coordenadas da Antena
        item {
            SectionCard(
                title = "Localização da Antena",
                subtitle = "Usada para calcular distância, azimute e torre servidora",
                icon = Icons.Filled.MyLocation,
            ) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = latInput,
                        onValueChange = { latInput = it },
                        label = { Text("Latitude") },
                        placeholder = { Text("-27.5949") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                        modifier = Modifier.weight(1f),
                    )
                    OutlinedTextField(
                        value = lonInput,
                        onValueChange = { lonInput = it },
                        label = { Text("Longitude") },
                        placeholder = { Text("-48.5482") },
                        singleLine = true,
                        keyboardOptions = KeyboardOptions(keyboardType = KeyboardType.Decimal),
                        modifier = Modifier.weight(1f),
                    )
                }
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    listOf(5.0, 10.0, 25.0).forEach { r ->
                        FilterChip(
                            selected = radiusKm == r,
                            onClick = { radiusKm = r },
                            label = { Text("${r.toInt()} km", style = MaterialTheme.typography.labelSmall) },
                        )
                    }
                    Spacer(Modifier.weight(1f))
                    Button(
                        onClick = { vm.saveAntennaCoordsAndSearch(latInput, lonInput, radiusKm) },
                        enabled = state.connected && !state.anatelBusy && latInput.isNotBlank() && lonInput.isNotBlank(),
                    ) {
                        Text("Salvar")
                    }
                }
            }
        }

        // 3. Filtros & Busca
        item {
            SectionCard(
                title = "Filtros de Estações",
                icon = Icons.Filled.FilterList,
                trailing = {
                    if (state.anatelSites.isNotEmpty()) {
                        StatusPill("${state.anatelSites.size} torres", MaterialTheme.colorScheme.primary)
                    }
                },
            ) {
                Row(
                    modifier = Modifier
                        .fillMaxWidth()
                        .horizontalScroll(rememberScrollState()),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    listOf("" to "Todas", "VIVO" to "Vivo", "CLARO" to "Claro", "TIM" to "TIM", "BRISANET" to "Brisanet", "ALGAR" to "Algar", "UNIFIQUE" to "Unifique").forEach { (k, lbl) ->
                        FilterChip(
                            selected = fltOp == k,
                            onClick = { fltOp = k },
                            label = { Text(lbl, style = MaterialTheme.typography.labelSmall) },
                        )
                    }
                }
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    listOf("" to "Todas", "5G" to "5G", "4G" to "4G", "3G" to "3G").forEach { (k, lbl) ->
                        FilterChip(
                            selected = fltTech == k,
                            onClick = { fltTech = k },
                            label = { Text(lbl, style = MaterialTheme.typography.labelSmall) },
                        )
                    }
                }
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    OutlinedTextField(
                        value = fltBand,
                        onValueChange = { fltBand = it },
                        label = { Text("Banda (ex: n78, B3)") },
                        singleLine = true,
                        modifier = Modifier.weight(1f),
                    )
                    OutlinedTextField(
                        value = fltSearch,
                        onValueChange = { fltSearch = it },
                        label = { Text("Cidade / Estação") },
                        singleLine = true,
                        modifier = Modifier.weight(1.3f),
                    )
                }
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically,
                ) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Switch(checked = fltMassive, onCheckedChange = { fltMassive = it })
                        NxHelpLabel(
                            text = "Apenas Massive MIMO",
                            tip = "Filtra o mapa para mostrar somente estações cadastradas com antenas 5G Massive MIMO.",
                            style = MaterialTheme.typography.bodySmall,
                        )
                    }
                    Button(
                        onClick = {
                            vm.searchAnatelSites(
                                operator = fltOp,
                                tech = fltTech,
                                band = fltBand,
                                search = fltSearch,
                                massiveMimo = fltMassive,
                                radiusKm = radiusKm,
                            )
                        },
                        enabled = state.connected && !state.anatelBusy,
                    ) {
                        Icon(Icons.Filled.Search, contentDescription = null, modifier = Modifier.size(16.dp))
                        Spacer(Modifier.width(6.dp))
                        Text("Buscar")
                    }
                }
            }
        }

        // 4. Radar Azimutal Nativo (quando antena e torres disponíveis)
        val refLat = state.antennaLat.toDoubleOrNull()
        val refLon = state.antennaLon.toDoubleOrNull()
        if (refLat != null && refLon != null && state.anatelSites.isNotEmpty()) {
            item {
                SectionCard(
                    title = "Radar de Torres (Raio ${radiusKm.toInt()} km)",
                    subtitle = "Norte no topo · Antena no centro · Cores por operadora",
                    icon = Icons.Filled.Map,
                ) {
                    AnatelRadarCanvas(
                        sites = state.anatelSites,
                        radiusKm = radiusKm,
                        modifier = Modifier
                            .fillMaxWidth()
                            .height(220.dp),
                    )
                    FlowRow(
                        horizontalArrangement = Arrangement.spacedBy(8.dp),
                        verticalArrangement = Arrangement.spacedBy(4.dp),
                    ) {
                        listOf("Vivo", "Claro", "TIM", "Brisanet", "Algar", "Unifique").forEach { op ->
                            Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                                Box(
                                    modifier = Modifier
                                        .size(8.dp)
                                        .clip(RoundedCornerShape(4.dp))
                                        .background(operatorColor(op)),
                                )
                                Text(op, style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                            }
                        }
                    }
                }
            }
        }

        // 5. Lista de Torres Encontradas
        if (state.anatelSites.isEmpty() && !state.anatelBusy) {
            item {
                Surface(
                    shape = RoundedCornerShape(16.dp),
                    color = MaterialTheme.colorScheme.surfaceContainerLow,
                    modifier = Modifier.fillMaxWidth(),
                ) {
                    Text(
                        text = if (st.totalSites == 0) {
                            "Nenhuma estação no banco local ainda. Selecione sua UF acima e toque em Sincronizar."
                        } else {
                            "Informe sua localização ou uma cidade/estação e toque em Buscar para listar as torres."
                        },
                        style = MaterialTheme.typography.bodySmall,
                        color = MaterialTheme.colorScheme.onSurfaceVariant,
                        modifier = Modifier.padding(16.dp),
                    )
                }
            }
        } else {
            items(state.anatelSites.take(100), key = { it.stationId }) { site ->
                AnatelSiteCard(
                    site = site,
                    onOpenMap = {
                        val uri = Uri.parse(
                            "geo:${site.lat},${site.lon}?q=${site.lat},${site.lon}(${Uri.encode("${site.entity} #${site.stationId}")})",
                        )
                        runCatching { context.startActivity(Intent(Intent.ACTION_VIEW, uri)) }
                    },
                )
            }
        }
    }
}

@Composable
private fun AnatelRadarCanvas(
    sites: List<AnatelSite>,
    radiusKm: Double,
    modifier: Modifier = Modifier,
) {
    val gridColor = MaterialTheme.colorScheme.outlineVariant.copy(alpha = 0.55f)
    val bgColor = MaterialTheme.colorScheme.surfaceContainer
    val centerColor = LocalNxSemanticColors.current.success

    Box(
        modifier = modifier
            .clip(RoundedCornerShape(12.dp))
            .background(bgColor),
    ) {
        Canvas(modifier = Modifier.fillMaxSize().padding(12.dp)) {
            val cx = size.width / 2f
            val cy = size.height / 2f
            val maxR = min(cx, cy)

            // Concentric distance rings (33%, 66%, 100%)
            listOf(0.33f, 0.66f, 1.0f).forEach { frac ->
                drawCircle(
                    color = gridColor,
                    radius = maxR * frac,
                    center = Offset(cx, cy),
                    style = Stroke(width = 1.5f),
                )
            }
            // Crosshair N-S / E-W
            drawLine(gridColor, Offset(cx, cy - maxR), Offset(cx, cy + maxR), strokeWidth = 1f)
            drawLine(gridColor, Offset(cx - maxR, cy), Offset(cx + maxR, cy), strokeWidth = 1f)

            // Plot towers
            sites.forEach { s ->
                val dist = s.distanceKm ?: return@forEach
                val brg = s.bearingDeg ?: return@forEach
                if (dist > radiusKm) return@forEach
                val r = ((dist / radiusKm) * maxR).toFloat()
                val rad = Math.toRadians(brg - 90.0)
                val x = cx + r * cos(rad).toFloat()
                val y = cy + r * sin(rad).toFloat()
                val col = operatorColor(s.entity)

                // Draw sector arcs for each azimuth
                s.sectorAzimuths.forEach { az ->
                    val arcR = 16f
                    drawArc(
                        color = col.copy(alpha = 0.25f),
                        startAngle = (az - 90.0 - 30.0).toFloat(),
                        sweepAngle = 60f,
                        useCenter = true,
                        topLeft = Offset(x - arcR, y - arcR),
                        size = Size(arcR * 2, arcR * 2),
                    )
                }

                drawCircle(
                    color = col,
                    radius = if (s.hasMassiveMimo) 6.5f else 4.5f,
                    center = Offset(x, y),
                )
            }

            // Antenna center marker
            drawCircle(color = Color.White, radius = 8f, center = Offset(cx, cy))
            drawCircle(color = centerColor, radius = 6f, center = Offset(cx, cy))
        }
        Text(
            text = "N",
            style = MaterialTheme.typography.labelSmall,
            fontWeight = FontWeight.Bold,
            color = MaterialTheme.colorScheme.onSurfaceVariant,
            modifier = Modifier
                .align(Alignment.TopCenter)
                .padding(top = 4.dp),
        )
    }
}

@Composable
private fun AnatelSiteCard(
    site: AnatelSite,
    onOpenMap: () -> Unit,
) {
    val opCol = operatorColor(site.entity)
    Surface(
        shape = RoundedCornerShape(14.dp),
        color = MaterialTheme.colorScheme.surfaceContainerLow,
        border = androidx.compose.foundation.BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant),
        modifier = Modifier
            .fillMaxWidth()
            .clickable(onClick = onOpenMap),
    ) {
        Column(
            modifier = Modifier.padding(12.dp),
            verticalArrangement = Arrangement.spacedBy(6.dp),
        ) {
            Row(
                modifier = Modifier.fillMaxWidth(),
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween,
            ) {
                Row(
                    modifier = Modifier.weight(1f),
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(6.dp),
                ) {
                    Box(
                        modifier = Modifier
                            .size(10.dp)
                            .clip(RoundedCornerShape(5.dp))
                            .background(opCol),
                    )
                    Text(
                        text = "${site.entity} (#${site.stationId})",
                        style = MaterialTheme.typography.titleSmall,
                        fontWeight = FontWeight.SemiBold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis,
                    )
                }
                Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    if (site.hasMassiveMimo) StatusPill("mMIMO", MaterialTheme.colorScheme.tertiary)
                    site.distanceKm?.let {
                        StatusPill("${String.format(Locale.US, "%.2f", it)} km", MaterialTheme.colorScheme.primary)
                    }
                    site.bearingDeg?.let {
                        StatusPill("${it.roundToInt()}°", MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                }
            }
            Text(
                text = "${site.city}/${site.uf}${if (site.address.isNotBlank()) " · ${site.address}" else ""}",
                style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis,
            )
            if (site.bandsText.isNotBlank() || site.vendors.isNotBlank()) {
                Text(
                    text = listOfNotNull(
                        site.bandsText.takeIf { it.isNotBlank() },
                        site.vendors.takeIf { it.isNotBlank() }?.let { "RRU: $it" },
                    ).joinToString(" · "),
                    style = MaterialTheme.typography.labelSmall,
                    fontFamily = FontFamily.Monospace,
                    color = MaterialTheme.colorScheme.onSurfaceVariant,
                )
            }
            Row(modifier = Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.End) {
                OutlinedButton(onClick = onOpenMap) {
                    Icon(Icons.AutoMirrored.Filled.OpenInNew, contentDescription = null, modifier = Modifier.size(14.dp))
                    Spacer(Modifier.width(6.dp))
                    Text("Abrir no Maps", style = MaterialTheme.typography.labelSmall)
                }
            }
        }
    }
}
