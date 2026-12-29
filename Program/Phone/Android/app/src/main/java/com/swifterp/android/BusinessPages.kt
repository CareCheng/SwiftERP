package com.swifterp.android

import androidx.compose.foundation.background
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.lazy.LazyRow
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.layout.PaddingValues
import androidx.compose.foundation.layout.heightIn
import androidx.compose.ui.draw.clip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import org.json.JSONObject

internal enum class FinanceScreen(val title: String) {
    Report("经营报表"),
    Statistics("数据统计"),
    Settlements("供应商结算"),
    Movements("出入库明细"),
    Statement("入库汇总制单"),
}

@Composable
internal fun FinanceTabs(selected: FinanceScreen, modifier: Modifier = Modifier, change: (FinanceScreen) -> Unit) {
    val list = rememberLazyListState()
    LaunchedEffect(selected) {
        if (list.layoutInfo.visibleItemsInfo.none { it.index == selected.ordinal }) list.scrollToItem(selected.ordinal)
    }
    val colors = MaterialTheme.colorScheme
    LazyRow(modifier.selectableGroup(), state = list, contentPadding = PaddingValues(4.dp),
        horizontalArrangement = Arrangement.spacedBy(4.dp)) {
        items(FinanceScreen.entries, key = { it.name }) { screen ->
            val active = screen == selected
            val shape = RoundedCornerShape(15.dp)
            Box(Modifier.heightIn(min = 48.dp).clip(shape)
                .background(if (active) colors.primary else colors.surface.copy(alpha = 0f))
                .selectable(active, role = Role.Tab) { change(screen) }
                .padding(horizontal = 13.dp, vertical = 6.dp), contentAlignment = Alignment.Center) {
                Text(screen.title, color = if (active) colors.onPrimary else colors.onSurface, style = MaterialTheme.typography.labelLarge)
            }
        }
    }
}

internal data class DateInterval(val from: String = "", val to: String = "") {
    val filters get() = mapOf("from" to from, "to" to to)
    val label get() = listOf(from, to).filter(String::isNotBlank).distinct().joinToString(" 至 ")
}

internal data class FinancePeriod(val preset: String = "month", val dates: DateInterval = DateInterval()) {
    val filters get() = if (preset.isEmpty()) dates.filters else mapOf("period" to preset)
}

internal data class FinanceSelection(
    val screen: FinanceScreen,
    val period: FinancePeriod = FinancePeriod(),
    val direction: String = "",
    val supplier: Choice? = null,
    val group: String = "day",
)

private val periodLabels = mapOf("today" to "今天", "month" to "本月", "year" to "本年")
private val groups = mapOf("day" to "按日", "month" to "按月", "year" to "按年")
private val directions = mapOf("" to "全部", "receipt" to "入库", "shipment" to "出库", "reversal" to "冲销")
private val reportFields = listOf(
    "receipts" to "入库金额", "shipments" to "出库金额", "shipmentCost" to "出库成本",
    "grossProfit" to "销售毛利", "payments" to "供应商净付款",
)

private data class BusinessResult<T>(val value: T?, val error: String?, val retry: () -> Unit)

@Composable
private fun <T> businessData(query: Any, expired: (Throwable) -> Unit, load: suspend () -> T): BusinessResult<T> {
    var revision by remember { mutableIntStateOf(0) }
    var data by remember(query, revision) { mutableStateOf<T?>(null) }
    var error by remember(query, revision) { mutableStateOf<String?>(null) }
    LaunchedEffect(query, revision) {
        try {
            data = load()
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            expired(failure)
            error = failure.displayMessage()
        }
    }
    return BusinessResult(data, error) { revision++ }
}

@Composable
private fun <T> BusinessResult<T>.Content(content: @Composable (T) -> Unit) {
    val data = value
    when {
        error != null -> Card {
            ErrorBanner(error)
            Action("重试", onClick = retry)
        }
        data != null -> content(data)
        else -> Card { SupportingText("正在加载…") }
    }
}

@Composable
private fun SupportingText(value: String) {
    Text(value, color = MaterialTheme.colorScheme.onSurfaceVariant, style = MaterialTheme.typography.bodySmall)
}

private data class OverviewMetric(
    val label: String,
    val value: String,
    val unit: String,
    val icon: WorkspaceGlyph,
    val action: (() -> Unit)? = null,
)

@Composable
internal fun WorkbenchOverview(
    api: SwiftApi, warehouse: String, revision: Int, expired: (Throwable) -> Unit,
    finance: (FinanceSelection) -> Unit, inventory: () -> Unit, documents: () -> Unit, open: (String) -> Unit,
) {
    val summary = businessData(listOf(warehouse, revision), expired) {
        api.summary(warehouse).also {
            if (it.objects("activity").firstOrNull()?.has("receiptAmount") != true)
                throw ApiFailure("请升级服务端以读取工作台图表")
        }
    }
    summary.Content { data ->
        val activity = data.objects("activity")
        val today = activity.last()
        val currency = data.getString("currency")
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
            Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
                SectionTitle("今日作业")
                SupportingText(data.getString("businessDate"))
            }
            Action("刷新", onClick = summary.retry)
        }
        MetricGrid(listOf(
            OverviewMetric("入库单据", today.getString("receipts"), "张", WorkspaceGlyph.Receive) {
                finance(FinanceSelection(FinanceScreen.Movements, FinancePeriod("today"), "receipt"))
            },
            OverviewMetric("出库单据", today.getString("shipments"), "张", WorkspaceGlyph.Ship) {
                finance(FinanceSelection(FinanceScreen.Movements, FinancePeriod("today"), "shipment"))
            },
            OverviewMetric("冲销单据", today.getString("reversals"), "张", WorkspaceGlyph.Reverse),
            OverviewMetric("待付款单据", data.getString("outstandingDocuments"), "张", WorkspaceGlyph.Wallet) {
                finance(FinanceSelection(FinanceScreen.Settlements))
            },
        ))
        WorkbenchTrends(activity, currency) { date ->
            finance(FinanceSelection(FinanceScreen.Movements, FinancePeriod("", DateInterval(date, date))))
        }
        SectionTitle("库存与应付")
        ValuationChart(data.getInt("stocked"), data.getInt("unpricedBalances"))
        MetricGrid(listOf(
            OverviewMetric("库存已计价金额", data.getString("stockValue"), currency, WorkspaceGlyph.Stock, inventory),
            OverviewMetric("在库批次", data.getString("stocked"), "批", WorkspaceGlyph.Layers),
            OverviewMetric("库存待补价", data.getString("unpricedBalances"), "批", WorkspaceGlyph.Alert),
            OverviewMetric("当前供应商应付", data.getString("outstanding"), currency, WorkspaceGlyph.Wallet) {
                finance(FinanceSelection(FinanceScreen.Settlements))
            },
        ))
        Card {
            SectionTitle("常用入口")
            SelectionRow("库存余额", glyph = WorkspaceGlyph.Stock, onClick = inventory)
            SelectionRow("出入库单据", glyph = WorkspaceGlyph.Document, onClick = documents)
            SelectionRow("经营报表", glyph = WorkspaceGlyph.Chart) { finance(FinanceSelection(FinanceScreen.Report)) }
        }
        Card {
            SectionTitle("近期单据")
            val recent = data.objects("recent")
            if (recent.isEmpty()) SupportingText("暂无过账单据")
            recent.forEach { row ->
                val status = if (row.optBoolean("reversed")) " · 已冲销" else ""
                val heading = "${row.getString("number")} · ${directions[row.getString("type")]}$status"
                val info = listOf(row.getString("businessDate"), row.getString("warehouse"), row.optString("amount")
                    .takeIf(String::isNotBlank)?.let { "$it $currency" } ?: "待计价").joinToString(" · ")
                SelectionRow(heading, info, WorkspaceGlyph.Document) { open(row.getString("id")) }
            }
        }
    }
}

@Composable
private fun MetricGrid(metrics: List<OverviewMetric>) {
    val colors = MaterialTheme.colorScheme
    BoxWithConstraints {
        val columns = if (maxWidth >= 660.dp) 4 else 2
        Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            metrics.chunked(columns).forEach { row ->
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    row.forEach { metric ->
                        val action = metric.action
                        Surface(Modifier.weight(1f), shape = RoundedCornerShape(16.dp), color = colors.surface) {
                            val touch = if (action != null) Modifier.clickable(role = Role.Button, onClick = action) else Modifier
                            Column(touch.fillMaxWidth().padding(12.dp), verticalArrangement = Arrangement.spacedBy(5.dp)) {
                                Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
                                    Surface(shape = RoundedCornerShape(9.dp), color = colors.primaryContainer) {
                                        Box(Modifier.padding(6.dp)) { WorkspaceIcon(metric.icon, colors.onPrimaryContainer) }
                                    }
                                    if (action != null) WorkspaceIcon(WorkspaceGlyph.Chevron, colors.onSurfaceVariant)
                                }
                                SupportingText(metric.label)
                                Text(metric.value, fontWeight = FontWeight.Bold, fontFamily = FontFamily.Monospace,
                                    style = MaterialTheme.typography.titleLarge)
                                SupportingText(metric.unit)
                            }
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun FinanceWorkspace(
    api: SwiftApi, warehouse: String, revision: Int, expired: (Throwable) -> Unit, selection: FinanceSelection,
    change: (FinanceSelection) -> Unit, pay: ((SettlementScope) -> Unit)?,
    rememberFilters: (FinanceSelection) -> Unit, open: (String, Boolean) -> Unit,
) {
    when (selection.screen) {
        FinanceScreen.Report, FinanceScreen.Statistics ->
            FinanceReportPage(api, warehouse, revision, expired, selection, change, rememberFilters)
        FinanceScreen.Movements -> MovementPage(api, warehouse, revision, expired, selection) { open(it, false) }
        FinanceScreen.Settlements -> SettlementPage(api, warehouse, revision, expired, selection.supplier, pay) { open(it, true) }
        FinanceScreen.Statement -> StatementPage(api, warehouse, expired, pay)
    }
}

@Composable
private fun FinanceReportPage(api: SwiftApi, warehouse: String, revision: Int, expired: (Throwable) -> Unit,
                              route: FinanceSelection, change: (FinanceSelection) -> Unit, rememberFilters: (FinanceSelection) -> Unit) {
    val statistical = route.screen == FinanceScreen.Statistics
    var period by remember { mutableStateOf(route.period) }
    var group by remember { mutableStateOf(route.group) }
    val result = businessData(listOf(warehouse, revision, period, group, statistical), expired) {
        api.finance(warehouse, if (statistical) group else "total", period.filters).also {
            if (statistical && !it.has("periods")) throw ApiFailure("请升级服务端以使用分期统计")
        }
    }
    PeriodPicker(period, result.value) { selected ->
        period = selected
        if (selected.preset.isNotEmpty()) group = if (selected.preset == "year") "month" else "day"
        rememberFilters(route.copy(period = period, group = group))
    }
    if (statistical) Card { MenuField("汇总粒度", group, groups) {
        group = it
        rememberFilters(route.copy(period = period, group = group))
    } }
    result.Content { report ->
        val currency = report.getString("currency")
        if (statistical) {
            val entries = report.objects("periods")
            val pages = remember(report) { entries.chunked(14) }
            var page by remember(report) { mutableIntStateOf(0) }
            SectionTitle("分期统计")
            SupportingText("金额单位 $currency · 共 ${entries.size} 个期间")
            pages.getOrNull(page).orEmpty().forEach { entry ->
                val dates = DateInterval(entry.getString("from"), entry.getString("to"))
                val label = when (group) {
                    "year" -> dates.from.take(4)
                    "month" -> dates.from.take(7)
                    else -> dates.from
                }
                Card {
                    SelectionRow(label, glyph = WorkspaceGlyph.Transfer) {
                        change(FinanceSelection(FinanceScreen.Movements, FinancePeriod("", dates)))
                    }
                    ReportAmounts(entry)
                }
            }
            if (pages.size > 1) Paging(page + 1, page > 0, page < pages.lastIndex, { page-- }, { page++ })
        } else {
            Card {
                SectionTitle("期间汇总")
                SupportingText("金额单位 $currency · 按业务日累计，含关联冲销")
                ReportAmounts(report.getJSONObject("totals"))
            }
            Card {
                SectionTitle("当前余额")
                Amount("库存已计价金额", "${report.getString("stockValue")} $currency")
                Amount("供应商应付余额", "${report.getString("outstanding")} $currency")
                Amount("库存待补价", "${report.getString("unpricedBalances")} 批")
            }
        }
    }
}

@Composable
private fun ReportAmounts(values: JSONObject) {
    reportFields.forEach { (key, label) ->
        Amount(label, values.optString(key).ifEmpty { "待核算" }, key == "grossProfit")
    }
    val receipts = values.optInt("unpricedReceipts")
    val shipments = values.optInt("incompleteShipments")
    if (receipts > 0 || shipments > 0) {
        HorizontalDivider()
        SupportingText("待补价入库 $receipts 行 · 售价或成本不全的出库 $shipments 行")
    }
}

@Composable
private fun Amount(label: String, value: String, primary: Boolean = false) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.Top) {
        Text(label, Modifier.weight(1f), color = MaterialTheme.colorScheme.onSurfaceVariant)
        Text(value, fontFamily = FontFamily.Monospace, fontWeight = FontWeight.SemiBold,
            color = if (primary) MaterialTheme.colorScheme.primary else MaterialTheme.colorScheme.onSurface)
    }
}

@Composable
private fun PeriodPicker(period: FinancePeriod, result: JSONObject?, choose: (FinancePeriod) -> Unit) {
    var open by remember { mutableStateOf(false) }
    val resolved = result?.let { DateInterval(it.getString("from"), it.getString("to")) }
    val name = resolved?.label ?: periodLabels[period.preset] ?: period.dates.label
    Surface(shape = RoundedCornerShape(16.dp), color = MaterialTheme.colorScheme.surface) {
        SelectionRow("统计期间", name, WorkspaceGlyph.Calendar) { open = true }
    }
    if (open) {
        var draft by remember { mutableStateOf(resolved ?: period.dates) }
        Popup("选择统计期间", close = { open = false }) {
            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(7.dp)) {
                periodLabels.forEach { (value, title) ->
                    Action(title, primary = value == period.preset, modifier = Modifier.weight(1f)) {
                        choose(FinancePeriod(value))
                        open = false
                    }
                }
            }
            SectionTitle("自定义日期")
            DateField("开始日期", draft.from, asRow = true) { draft = draft.copy(from = it) }
            DateField("结束日期", draft.to, asRow = true) { draft = draft.copy(to = it) }
            Action("应用日期", primary = true, modifier = Modifier.fillMaxWidth(),
                enabled = draft.from.isNotEmpty() && draft.to >= draft.from) {
                choose(FinancePeriod("", draft))
                open = false
            }
        }
    }
    if (result != null) SupportingText("${result.getString("timezone")} · ${result.getString("currency")}")
}

@Composable
private fun MovementPage(api: SwiftApi, warehouse: String, revision: Int, expired: (Throwable) -> Unit,
                         route: FinanceSelection, open: (String) -> Unit) {
    var period by remember { mutableStateOf(route.period) }
    var direction by remember { mutableStateOf(route.direction) }
    Ledger(api, "/finance/movements", warehouse, revision, expired, period.filters + ("type" to direction),
        searchLabel = "搜索单号、商品、SKU 或 SN", filtersContent = { result ->
            PeriodPicker(period, result) { period = it }
            Card { MenuField("出入库类型", direction, directions - "reversal") { direction = it } }
        }) { row ->
        Card {
            SelectionRow(row.getString("name"), row.getString("number"), WorkspaceGlyph.Transfer) { open(row.getString("documentId")) }
            SupportingText("${row.getString("businessDate")} · ${row.getString("warehouse")} · ${row.documentLabel()} · ${entryStatus(row)}")
            SupportingText(listOf(row.getString("code"), row.optString("serial"), row.optString("supplier"))
                .filter(String::isNotBlank).joinToString(" · "))
            val qty = row.getString("quantity")
            Amount("库存增减", "${if (qty.startsWith('-')) qty else "+$qty"} ${row.getString("unit")}")
            Amount("单价（CNY）", row.optString("unitPrice").ifEmpty { "待补价" })
            Amount("金额（CNY）", row.optString("amount").ifEmpty { "待补价" })
            if (row.getString("type") == "shipment") Amount(if (row.optString("purpose") == "production_issue") "原料领用成本（CNY）" else "出库成本（CNY）", row.optString("shipmentCost").ifEmpty { "待核算" })
        }
    }
}

private fun entryStatus(row: JSONObject, payment: Boolean = false) = when (row.optString("status")) {
    "reversal" -> "冲销"
    "reversed" -> "已冲销"
    else -> if (payment) "已登记" else "已过账"
}

@Composable
private fun SettlementPage(api: SwiftApi, warehouse: String, revision: Int, expired: (Throwable) -> Unit,
                           initial: Choice?, pay: ((SettlementScope) -> Unit)?, open: (String) -> Unit) {
    var history by remember { mutableStateOf(false) }
    var supplier by remember { mutableStateOf(initial) }
    var choosing by remember { mutableStateOf(false) }
    var interval by remember { mutableStateOf(DateInterval()) }
    var period by remember { mutableStateOf(FinancePeriod()) }
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Action("待付款", primary = !history, modifier = Modifier.weight(1f)) { history = false }
        Action("付款流水", primary = history, modifier = Modifier.weight(1f)) { history = true }
    }
    if (!history && pay != null) {
        Action("登记供应商付款", primary = true, modifier = Modifier.fillMaxWidth(), leadingIcon = WorkspaceGlyph.Plus) {
            pay(SettlementScope(supplier, interval.from, interval.to))
        }
    }
    Card {
        SelectionRow("供应商", supplier?.label ?: "全部供应商", WorkspaceGlyph.Profile) { choosing = true }
        if (supplier != null) Action("清除供应商") { supplier = null }
    }
    if (choosing) Popup("选择供应商", close = { choosing = false }) {
        ChoiceList(api, "/suppliers", warehouse, expired) { supplier = it; choosing = false }
    }
    val supplierFilter = "supplierId" to supplier?.id.orEmpty()
    if (history) {
        Ledger(api, "/finance/payments", warehouse, revision, expired, period.filters + supplierFilter,
            "搜索结算单号、供应商或参考号", filtersContent = { result ->
                PeriodPicker(period, result) { period = it }
            }) { row ->
            Card {
                SelectionRow(row.getString("settlementNumber"), row.getString("number"), WorkspaceGlyph.Wallet) { open(row.getString("documentId")) }
                SupportingText("${row.getString("businessDate")} · ${row.getString("supplier")} · ${row.getString("warehouse")}")
                SupportingText("${paymentMethods[row.getString("method")].orEmpty()} · ${entryStatus(row, true)}")
                row.showPresent("reference" to "付款参考号")
                Amount("分摊金额（CNY）", row.getString("amount"), true)
            }
        }
    } else {
        PendingInterval(interval) { interval = it }
        Ledger(api, "/documents", warehouse, revision, expired,
            interval.filters + supplierFilter + mapOf("type" to "receipt", "outstanding" to "true"),
            "搜索入库单号、供应商或商品", "没有符合条件的待付款单据") { row ->
            Card {
                SelectionRow(row.getString("number"), row.getString("supplier"), WorkspaceGlyph.Document) { open(row.getString("id")) }
                SupportingText("${row.getString("businessDate")} · ${row.getString("warehouse")}")
                Amount("应付（CNY）", row.getString("amount"))
                Amount("已付（CNY）", row.getString("paid"))
                Amount("未付（CNY）", row.getString("outstanding"), true)
            }
        }
    }
}

@Composable
private fun PendingInterval(interval: DateInterval, change: (DateInterval) -> Unit) {
    var open by remember { mutableStateOf(false) }
    Surface(shape = RoundedCornerShape(16.dp), color = MaterialTheme.colorScheme.surface) {
        SelectionRow("入库日期", interval.label.ifEmpty { "全部日期" }, WorkspaceGlyph.Calendar) { open = true }
    }
    if (open) {
        var draft by remember { mutableStateOf(interval) }
        Popup("筛选入库日期", close = { open = false }) {
            DateField("开始日期", draft.from, asRow = true) { draft = draft.copy(from = it) }
            DateField("结束日期", draft.to, asRow = true) { draft = draft.copy(to = it) }
            Action("全部日期") { change(DateInterval()); open = false }
            Action("应用日期", primary = true, enabled = draft.from.isEmpty() || draft.to.isEmpty() || draft.from <= draft.to) {
                change(draft)
                open = false
            }
        }
    }
}

@Composable
private fun Ledger(api: SwiftApi, path: String, warehouse: String, revision: Int, expired: (Throwable) -> Unit,
                   filters: Map<String, String>, searchLabel: String, empty: String = "该范围内暂无记录",
                   filtersContent: @Composable (JSONObject?) -> Unit = {}, rowContent: @Composable (JSONObject) -> Unit) {
    var query by remember(path) { mutableStateOf("") }
    var cursors by remember(path, filters, warehouse, query) { mutableStateOf(listOf("")) }
    val result = businessData(listOf(path, warehouse, revision, filters, query, cursors), expired) {
        delay(150)
        api.list(path, search = query, cursor = cursors.last(), warehouse = warehouse, limit = 15, filters = filters)
    }
    filtersContent(result.value?.period)
    Input(searchLabel, query, { query = it })
    result.Content { listing ->
        if (listing.items.isEmpty()) Card { SupportingText(empty) }
        listing.items.forEach { row -> key(row.getString("id")) { rowContent(row) } }
        if (cursors.size > 1 || listing.next.isNotEmpty()) {
            Paging(cursors.size, cursors.size > 1, listing.next.isNotEmpty(),
                { cursors = cursors.dropLast(1) }, { cursors = cursors + listing.next })
        }
    }
}

@Composable
private fun Paging(page: Int, previous: Boolean, next: Boolean, back: () -> Unit, forward: () -> Unit) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween, verticalAlignment = Alignment.CenterVertically) {
        Action("上一页", enabled = previous, onClick = back)
        SupportingText("第 $page 页")
        Action("下一页", enabled = next, onClick = forward)
    }
}
