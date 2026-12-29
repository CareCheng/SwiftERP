package com.swifterp.android

import android.graphics.Paint
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.PathEffect
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.nativeCanvas
import androidx.compose.ui.graphics.toArgb
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import org.json.JSONObject
import java.text.NumberFormat
import java.util.Locale
import kotlin.math.ceil
import kotlin.math.floor
import kotlin.math.log10
import kotlin.math.min
import kotlin.math.pow

private data class ChartSeries(val key: String, val label: String)
private val jobs = listOf(ChartSeries("receipts", "入库"), ChartSeries("shipments", "出库"), ChartSeries("reversals", "冲销"))
private val money = listOf(ChartSeries("receiptAmount", "入库净额"), ChartSeries("shipmentAmount", "出库净额"),
    ChartSeries("paymentAmount", "供应商净付款"))

@Composable
internal fun WorkbenchTrends(activity: List<JSONObject>, currency: String, open: (String) -> Unit) {
    var window by remember { mutableIntStateOf(7) }
    var date by remember { mutableStateOf("") }
    val days = activity.takeLast(window)
    val selected = days.indexOfFirst { it.getString("date") == date }.takeIf { it >= 0 } ?: days.lastIndex
    val current = days[selected]
    val dates = days.associate { val key = it.getString("date"); key to key }
    Card {
        SectionTitle("业务趋势")
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            listOf(7, 30).forEach { number ->
                Action("近 $number 日", primary = window == number, modifier = Modifier.weight(1f)) { window = number }
            }
        }
        MenuField("查看业务日", current.getString("date"), dates) { date = it }
    }
    TrendCard("仓库作业量", "仓库作业量柱状图", "按业务日统计单据张数", "张", days, jobs, selected, true) {
        date = days[it].getString("date")
    }
    TrendCard("金额走势", "金额走势折线图", "已计价净额，含冲销 · $currency", currency, days, money, selected, false,
        detail = { open(current.getString("date")) }) {
        date = days[it].getString("date")
    }
}

@Composable
private fun TrendCard(title: String, description: String, subtitle: String, unit: String, days: List<JSONObject>,
                      series: List<ChartSeries>, selected: Int, bars: Boolean, detail: (() -> Unit)? = null, choose: (Int) -> Unit) {
    val colors = MaterialTheme.colorScheme
    val shades = listOf(colors.primary, colors.tertiary, colors.secondary)
    Card {
        SectionTitle(title)
        ChartCaption(subtitle)
        TrendPlot(days, series, shades, selected, bars, description, choose)
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            series.forEachIndexed { index, entry ->
                Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                    Legend(entry.label, shades[index])
                    Text(days[selected].getString(entry.key), fontFamily = FontFamily.Monospace, fontWeight = FontWeight.SemiBold)
                    ChartCaption(unit)
                }
            }
        }
        if (detail != null) Action("查看当日明细", onClick = detail)
    }
}

private data class ChartScale(val first: Int, val last: Int, val interval: Double)

private fun chartScale(values: List<Double>, counts: Boolean): ChartScale {
    val low = minOf(0.0, values.min())
    val high = maxOf(0.0, values.max())
    val ideal = (if (high == low) 1.0 else high - low) / 4
    val magnitude = 10.0.pow(floor(log10(ideal)))
    val unit = listOf(1, 2, 5, 10).first { it * magnitude >= ideal } * magnitude
    val interval = if (counts) maxOf(1.0, unit) else unit
    return ChartScale(floor(low / interval).toInt(), maxOf(1, ceil(high / interval).toInt()), interval)
}

@Composable
private fun TrendPlot(days: List<JSONObject>, series: List<ChartSeries>, shades: List<Color>, selected: Int,
                      bars: Boolean, label: String, choose: (Int) -> Unit) {
    val colors = MaterialTheme.colorScheme
    val points = remember(days, series) { series.map { line -> days.map { it.optDouble(line.key, 0.0) } } }
    val scale = remember(points, bars) { chartScale(points.flatten(), bars) }
    val formatter = remember { NumberFormat.getNumberInstance(Locale.SIMPLIFIED_CHINESE).apply { maximumFractionDigits = 2 } }

    Canvas(Modifier.fillMaxWidth().height(158.dp).semantics { contentDescription = label }
        .pointerInput(days) {
            detectTapGestures { point ->
                val left = 42.dp.toPx()
                val right = 16.dp.toPx()
                val index = ((point.x - left) * days.size / (size.width - left - right)).toInt()
                choose(index.coerceIn(0, days.lastIndex))
            }
        }) {
        val left = 42.dp.toPx()
        val right = size.width - 16.dp.toPx()
        val top = 10.dp.toPx()
        val bottom = size.height - 22.dp.toPx()
        val spacing = (right - left) / days.size
        val plotHeight = bottom - top
        val paint = Paint(Paint.ANTI_ALIAS_FLAG).apply { color = colors.onSurfaceVariant.toArgb(); textSize = 10.sp.toPx() }
        fun x(index: Int) = left + spacing * (index + .5f)
        fun y(value: Double) = top + ((scale.last - value / scale.interval) * plotHeight / (scale.last - scale.first)).toFloat()
        fun axis(text: String, x: Float, y: Float, alignment: Paint.Align) {
            paint.textAlign = alignment
            drawContext.canvas.nativeCanvas.drawText(text, x, y, paint)
        }

        drawRect(colors.surfaceVariant, Offset(x(selected) - spacing / 2, top), Size(spacing, plotHeight))
        for (tick in scale.first..scale.last) {
            val value = tick * scale.interval
            val line = y(value)
            drawLine(if (tick == 0) colors.onSurfaceVariant else colors.outlineVariant,
                Offset(left, line), Offset(right, line), strokeWidth = 1.dp.toPx())
            val suffix = if (kotlin.math.abs(value) >= 10_000) "万" else ""
            axis(formatter.format(if (suffix.isEmpty()) value else value / 10_000) + suffix,
                left - 4.dp.toPx(), line + 3.dp.toPx(), Paint.Align.RIGHT)
        }
        val dateWidth = paint.measureText("00/00")
        val minimumGap = dateWidth + 8.dp.toPx()
        val stride = ceil(minimumGap / spacing).toInt().coerceAtLeast(1)
        days.forEachIndexed { index, day ->
            if (index == days.lastIndex || index % stride == 0 && (days.lastIndex - index) * spacing >= minimumGap) {
                val labelX = min(x(index), size.width - dateWidth / 2)
                axis(day.getString("date").takeLast(5).replace('-', '/'), labelX, bottom + 15.dp.toPx(), Paint.Align.CENTER)
            }
        }
        points.forEachIndexed { seriesIndex, values ->
            val color = shades[seriesIndex]
            if (bars) {
                val width = min(12.dp.toPx(), spacing * .24f)
                values.forEachIndexed { index, value ->
                    drawRect(color, Offset(x(index) + (seriesIndex - 1.5f) * width, y(value)),
                        Size(maxOf(1f, width - 1.dp.toPx()), y(0.0) - y(value)))
                }
            } else {
                val path = Path()
                values.forEachIndexed { index, value ->
                    if (index == 0) path.moveTo(x(index), y(value)) else path.lineTo(x(index), y(value))
                }
                val pattern = when (seriesIndex) {
                    1 -> floatArrayOf(6.dp.toPx(), 3.dp.toPx())
                    2 -> floatArrayOf(2.dp.toPx(), 3.dp.toPx())
                    else -> null
                }
                drawPath(path, color, style = Stroke(width = 2.dp.toPx(), pathEffect = pattern?.let { PathEffect.dashPathEffect(it) }))
                drawCircle(color, 3.dp.toPx(), Offset(x(selected), y(values[selected])))
            }
        }
    }
}

@Composable
internal fun ValuationChart(stocked: Int, unpriced: Int) {
    val priced = stocked - unpriced
    val colors = MaterialTheme.colorScheme
    val format = remember { NumberFormat.getPercentInstance(Locale.SIMPLIFIED_CHINESE).apply { maximumFractionDigits = 1 } }
    Card {
        SectionTitle("库存计价构成")
        if (stocked == 0) ChartCaption("暂无在库批次")
        else Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(18.dp)) {
            Box(Modifier.size(106.dp), contentAlignment = Alignment.Center) {
                Canvas(Modifier.size(106.dp).semantics { contentDescription = "库存计价构成环形图" }) {
                    val inset = 9.dp.toPx()
                    val area = Size(size.width - 2 * inset, size.height - 2 * inset)
                    val split = priced * 360f / stocked
                    val stroke = Stroke(width = 13.dp.toPx())
                    if (priced > 0) drawArc(colors.tertiary, -90f, split, false, Offset(inset, inset), area, style = stroke)
                    if (unpriced > 0) drawArc(colors.secondary, -90f + split, 360f - split, false, Offset(inset, inset), area, style = stroke)
                }
                Column(horizontalAlignment = Alignment.CenterHorizontally) {
                    Text(stocked.toString(), style = MaterialTheme.typography.headlineSmall)
                    ChartCaption("在库批次")
                }
            }
            Column(verticalArrangement = Arrangement.spacedBy(7.dp)) {
                Legend("已计价 $priced 批 · ${format.format(priced.toDouble() / stocked)}", colors.tertiary)
                Legend("待补价 $unpriced 批 · ${format.format(unpriced.toDouble() / stocked)}", colors.secondary)
            }
        }
    }
}

@Composable
private fun Legend(label: String, color: Color) {
    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(5.dp)) {
        Box(Modifier.size(8.dp).background(color, RoundedCornerShape(3.dp)))
        ChartCaption(label)
    }
}

@Composable
private fun ChartCaption(text: String) {
    Text(text, color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
}
