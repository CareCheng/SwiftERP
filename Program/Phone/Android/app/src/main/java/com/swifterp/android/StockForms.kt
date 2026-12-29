package com.swifterp.android

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.relocation.BringIntoViewRequester
import androidx.compose.foundation.relocation.bringIntoViewRequester
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.TextButton
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.snapshotFlow
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalFocusManager
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.launch
import org.json.JSONArray
import org.json.JSONObject
import java.util.UUID
import java.math.BigDecimal
import java.math.RoundingMode

internal data class CustomEntry(
    val name: String = "", val type: String = "text", val value: String = "", val options: List<String> = emptyList(), val scan: Boolean = false,
) {
    val displayValue: String get() = when {
        type == "switch" && value == "true" -> "开启"
        type == "switch" && value == "false" -> "关闭"
        else -> value
    }
}

internal fun JSONObject.objects(name: String) = optJSONArray(name)?.elements().orEmpty()

internal fun JSONObject.customFields(name: String = "customFields") = objects(name).map {
    val options = it.optJSONArray("options")
    CustomEntry(it.optString("name"), it.optString("type"), it.optString("value"),
        if (options == null) emptyList() else List(options.length()) { index -> options.getString(index) }, it.optBoolean("scan"))
}

internal fun List<CustomEntry>.payload() = JSONArray(map {
    json("name" to it.name, "type" to it.type, "value" to it.value, "options" to JSONArray(it.options)).apply {
        if (it.scan) put("scan", true)
    }
})

private val fieldKinds = mapOf("text" to "文本", "switch" to "开关", "select" to "下拉", "date" to "日期")

@Composable
internal fun MenuField(label: String, value: String, choices: Map<String, String>, enabled: Boolean = true, change: (String) -> Unit) {
    var open by remember { mutableStateOf(false) }
    Box {
        Action("$label · ${choices[value] ?: "请选择"}", enabled = enabled) { open = true }
        DropdownMenu(expanded = open, onDismissRequest = { open = false }) {
            choices.forEach { (id, text) ->
                DropdownMenuItem(text = { Text(text) }, onClick = { change(id); open = false })
            }
        }
    }
}

@Composable
internal fun CustomFieldInputs(
    fields: List<CustomEntry>, enabled: Boolean, title: String = "自定义字段", locked: Int = 0,
    change: (List<CustomEntry>) -> Unit,
) {
    Text(title, fontWeight = FontWeight.Bold)
    fields.forEachIndexed { index, field ->
        fun update(next: CustomEntry) = change(fields.mapIndexed { i, item -> if (i == index) next else item })
        Card {
            if (index < locked) {
                Text(field.name, fontWeight = FontWeight.SemiBold)
            } else {
                Input("字段名称", field.name, { update(field.copy(name = it)) }, enabled = enabled)
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    MenuField("类型", field.type, fieldKinds, enabled) {
                        update(field.copy(type = it, value = "", options = emptyList(), scan = false))
                    }
                    Action("移除", enabled = enabled) { change(fields.filterIndexed { i, _ -> i != index }) }
                }
                if (field.type == "select") Input("选项（逗号分隔）", field.options.joinToString(","),
                    { update(field.copy(options = it.split(","), value = "")) }, enabled = enabled)
                if (field.type == "text") GlassToggle("扫码录入", field.scan, enabled = enabled) { update(field.copy(scan = it)) }
            }
            val label = if (index < locked) field.name else "内容"
            when (field.type) {
                "switch" -> {
                    if (enabled) GlassToggle(label, checked = field.value == "true") { update(field.copy(value = it.toString())) }
                    else Text("$label · ${field.displayValue}")
                    Action(if (field.value.isBlank()) "设为关闭" else "留空", enabled = enabled) {
                        update(field.copy(value = if (field.value.isBlank()) "false" else ""))
                    }
                }
                "select" -> MenuField(label, field.value,
                    mapOf("" to "留空") + field.options.map(String::trim).filter(String::isNotEmpty).associateWith { it }, enabled) {
                    update(field.copy(value = it))
                }
                "date" -> DateField(label, field.value, enabled) { update(field.copy(value = it)) }
                else -> Input(label, field.value, { update(field.copy(value = it)) }, enabled = enabled,
                    scanLimit = if (field.scan) 600 else null)
            }
        }
    }
    Action("添加字段", enabled = enabled && fields.size < 16) { change(fields + CustomEntry()) }
}

private data class DraftLine(
    val item: JSONObject, val quantity: String, val price: String, val fields: List<CustomEntry>, val locked: Int, val serial: String = "", val batchNumber: String = "", val key: UUID = UUID.randomUUID(),
) {
    val sku get() = item.optString("skuId").ifEmpty { item.getString("id") }
    val serialLabel get() = item.optString("serialLabel")
    val priceValue get() = price.replace(',', '.').toBigDecimalOrNull()
    val quantityValue get() = BigDecimal.valueOf(NativeQuantity.parse(quantity.replace(',', '.')), 3)
    val amount get() = priceValue?.multiply(quantityValue)?.setScale(2, RoundingMode.HALF_UP)
}

private fun JSONObject.draft(receipt: Boolean, full: Boolean = false): DraftLine {
    val template = if (receipt) customFields("receiptFields") else emptyList()
    return DraftLine(this, if (full) getString("quantity") else "1",
        "", template, template.size)
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun EditorPopup(
    api: SwiftApi, editor: Editor, initialWarehouse: Choice?, scope: String, close: () -> Unit,
    expired: (Throwable) -> Unit, saved: (JSONObject) -> Unit,
) {
    val coroutine = rememberCoroutineScope()
    val focus = LocalFocusManager.current
    val receipt = editor.kind == "receipt"
    val posting = receipt || editor.kind == "shipment"
    val reversing = editor.kind == "reversal"
    val product = editor.kind == "product"
    val supplierForm = editor.kind == "supplier"
    val original = editor.original
    val resumed = editor.offline?.draft
    val work = resumed?.optJSONObject("work")?.let {
        ProductionEditor(it.optString("issueId"), it.optString("number"), it.optJSONObject("item"))
    } ?: editor.production
    val draftId = remember { editor.offline?.id ?: localDocumentId() }
    fun restoredChoice(key: String) = resumed?.optJSONObject(key)?.let {
        Choice(it.getString("id"), it.getString("label"), it.getJSONObject("item"))
    }
    val editing = !posting && !reversing && original != null
    var output by remember { mutableStateOf(restoredChoice("output")) }
    var outputBatch by remember { mutableStateOf(resumed?.optString("outputBatch").orEmpty()) }
    var fee by remember { mutableStateOf(resumed?.optString("fee").orEmpty()) }
    var itemKind by remember { mutableStateOf(original?.optString("kind", "goods") ?: "goods") }
    var supplier by remember { mutableStateOf(restoredChoice("supplier")) }
    var businessDate by remember { mutableStateOf(resumed?.optString("businessDate").orEmpty()) }
    var dueDate by remember { mutableStateOf(resumed?.optString("dueDate").orEmpty()) }
    var customFields by remember { mutableStateOf(original?.customFields().orEmpty()) }
    var receiptFields by remember { mutableStateOf(original?.customFields("receiptFields").orEmpty()) }
    var serialLabel by remember { mutableStateOf(original?.optString("serialLabel").orEmpty()) }
    var serialTracking by remember { mutableStateOf(serialLabel.isNotEmpty()) }
    var contact by remember { mutableStateOf(original?.optString("contact").orEmpty()) }
    var phone by remember { mutableStateOf(original?.optString("phone").orEmpty()) }
    var warehouse by remember { mutableStateOf(restoredChoice("warehouse") ?: editor.batch.firstOrNull()?.let {
        Choice(it.getString("warehouseId"), it.getString("warehouse"), it)
    } ?: work?.warehouse ?: initialWarehouse) }
    var lines by remember {
        mutableStateOf(resumed?.optJSONArray("lines")?.elements()?.map { row ->
            DraftLine(row.getJSONObject("item"), row.getString("quantity"), row.getString("price"),
                row.customFields("fields"), row.getInt("locked"), row.optString("serial"), row.optString("batchNumber"))
        } ?: work?.item?.let { listOf(it.draft(receipt = true)) } ?: editor.batch.map { it.draft(receipt = false, full = true) })
    }
    var expanded by remember { mutableStateOf(lines.singleOrNull()?.key) }
    var note by remember { mutableStateOf(if (supplierForm) original?.optString("note").orEmpty() else resumed?.optString("note").orEmpty()) }
    var name by remember { mutableStateOf(original?.optString("name").orEmpty()) }
    val code = original?.optString("code").orEmpty()
    var address by remember { mutableStateOf(original?.optString("address").orEmpty()) }
    var variants by remember { mutableStateOf(listOf(ProductVariant())) }
    var productBarcode by remember { mutableStateOf("") }
    var accounts by remember { mutableStateOf(emptyList<ReceivingAccount>()) }
    var profileVersion by remember { mutableStateOf(original?.optInt("version")) }
    var profileReady by remember { mutableStateOf(!editing || (!product && !supplierForm)) }
    var barcodeFilter by remember { mutableStateOf("") }
    var unit by remember { mutableStateOf(original?.optString("unit") ?: "件") }
    var choosing by remember { mutableStateOf("") }
    var confirmed by remember { mutableStateOf(false) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    val pending = remember { PendingWrite() }

    fun draftSnapshot(): JSONObject {
        val data = json("type" to editor.kind, "businessDate" to businessDate, "dueDate" to dueDate, "note" to note,
            "lines" to JSONArray(lines.map { json("item" to it.item, "quantity" to it.quantity,
                "price" to it.price, "fields" to it.fields.payload(), "locked" to it.locked, "serial" to it.serial, "batchNumber" to it.batchNumber) }))
        if (work != null) {
            data.put("work", json("issueId" to work.issueId, "number" to work.number).apply { work.item?.let { put("item", it) } })
            data.put("outputBatch", outputBatch)
            data.put("fee", fee)
        }
        for ((key, choice) in listOf("supplier" to supplier, "warehouse" to warehouse, "output" to output)) {
            if (choice != null) data.put(key, json("id" to choice.id, "label" to choice.label, "item" to choice.item))
        }
        return data
    }

    LaunchedEffect(draftId) {
        if (posting) snapshotFlow {
            if (resumed != null || lines.isNotEmpty() || note.isNotBlank() || supplier != null || output != null) draftSnapshot().toString() else ""
        }.collect { if (it.isNotEmpty()) api.saveDraftAsync(draftId, JSONObject(it)) }
    }

    LaunchedEffect(posting) {
        if (posting) try {
            val today = api.clock().getString("today")
            if (businessDate.isEmpty()) businessDate = today
        }
        catch (failure: Exception) { if (failure is CancellationException) throw failure; expired(failure); error = failure.displayMessage() }
    }

    LaunchedEffect(original) {
        if (!editing) return@LaunchedEffect
        try {
            if (product) {
                val profile = api.product(original.getString("id"))
                val item = profile.getJSONObject("item")
                variants = profile.objects("variants").map {
                    ProductVariant(it.getString("id"), it.getString("code"), it.getString("specification"), it.getString("barcode"))
                }
                name = item.getString("name")
                unit = item.getString("unit")
                itemKind = item.optString("kind", "goods")
                productBarcode = item.getString("productBarcode")
                serialLabel = item.getString("serialLabel")
                serialTracking = serialLabel.isNotEmpty()
                customFields = item.customFields()
                receiptFields = item.customFields("receiptFields")
                profileVersion = item.getInt("version")
            } else if (supplierForm) {
                val profile = api.receiving(original.getString("id"))
                if (profile.getInt("version") != profileVersion) throw IllegalStateException("供应商档案已变更，请关闭并刷新列表")
                accounts = profile.accounts()
            }
            profileReady = true
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (failure: Exception) { expired(failure); error = failure.displayMessage() }
    }

    fun add(item: JSONObject) {
        if (lines.size >= 50) { error = "单据最多 50 个批次"; return }
        if (!receipt && lines.any { it.item.getString("id") == item.getString("id") }) { error = "该批次已在单据内"; return }
        if (!receipt && warehouse == null) warehouse = Choice(item.getString("warehouseId"), item.getString("warehouse"), item)
        if (!receipt && warehouse?.id != item.optString("warehouseId")) { error = "请选择同一仓库的批次"; return }
        val line = item.draft(receipt)
        lines = lines + line
        expanded = line.key
        error = null
    }

    fun addGroup(group: List<JSONObject>) {
        val ids = lines.map { it.item.getString("id") }.toSet()
        val fresh = group.filter { it.getString("id") !in ids }
        if (fresh.isEmpty()) { error = "这些批次已在单据内"; return }
        if (lines.size + fresh.size > 50) { error = "单据最多 50 条明细，请缩小筛选范围"; return }
        val first = fresh.first()
        if (warehouse != null && warehouse?.id != first.getString("warehouseId")) { error = "请选择同一仓库的批次"; return }
        if (warehouse == null) warehouse = Choice(first.getString("warehouseId"), first.getString("warehouse"), first)
        lines = lines + fresh.map { it.draft(receipt = false, full = true) }
        expanded = null
        error = null
    }

    fun submit() {
        error = null
        val selectedWarehouse = warehouse?.id ?: scope
        if (posting && (selectedWarehouse.isBlank() || lines.isEmpty() || lines.any {
                val qty = NativeQuantity.parse(it.quantity.replace(',', '.'))
                qty <= 0 || (!receipt && qty > NativeQuantity.parse(it.item.getString("quantity")))
            })) {
            error = "请选择仓库并检查商品数量与批次可用量"
            return
        }
        if (posting) {
            if (work != null && !receipt && output == null) { error = "请选择生产后的成品"; return }
            if (work != null && receipt && fee.isNotBlank() && !fee.replace(',', '.').matches(Regex("[0-9]+([.][0-9]{1,2})?"))) {
                error = "请输入有效的加工费"; return
            }
            val tagged = if (receipt) lines.filter { it.serialLabel.isNotEmpty() } else emptyList()
            if (tagged.any { it.serial.isBlank() }) { error = "请填写各件商品的 SN 或按件码"; return }
            if (tagged.distinctBy { it.serial.trim() }.size != tagged.size) { error = "按件码须唯一"; return }
            if (lines.any { it.price.isNotBlank() && !it.price.replace(',', '.').matches(Regex("[0-9]+(\\.[0-9]{1,2})?")) }) {
                error = "请输入有效的单价（最多两位小数）"; return
            }
        }
        if (product && serialTracking && serialLabel.isBlank()) { error = "请填写按件码名称"; return }
        if (posting && !confirmed) { confirmed = true; return }
        val version = if (editing) profileVersion else null
        val suffix = if (editing) "/${requireNotNull(original).getString("id")}" else ""
        val (path, payload) = when {
            posting -> "/documents" to json("type" to editor.kind, "warehouseId" to selectedWarehouse,
                "note" to note, "supplierId" to supplier?.id.orEmpty(), "businessDate" to businessDate, "dueDate" to dueDate,
                "lines" to JSONArray(lines.map {
                    json((if (receipt) "skuId" else "sourceLineId") to it.item.getString("id"),
                        "quantity" to requireNotNull(NativeQuantity.format(NativeQuantity.parse(it.quantity.replace(',', '.')))),
                        "unitPrice" to it.price.trim().replace(',', '.'), "customFields" to it.fields.payload()).apply {
                        if (receipt) {
                            put("batchNumber", (if (work != null) outputBatch else it.batchNumber).trim())
                            if (it.serialLabel.isNotEmpty()) put("serial", it.serial.trim())
                        }
                    }
                })).apply {
                    if (work != null) put("production", if (receipt) json("issueId" to work.issueId, "processingCost" to fee.trim().replace(',', '.'))
                        else json("outputSkuId" to requireNotNull(output).id))
                }
            reversing -> "/documents/${requireNotNull(original).getString("id")}/reverse" to json("note" to note)
            product -> "/products$suffix" to json("name" to name, "unit" to unit, "kind" to itemKind, "customFields" to customFields.payload(),
                "receiptFields" to receiptFields.payload(), "serialLabel" to if (serialTracking) serialLabel else "",
                "productBarcode" to productBarcode, "variants" to JSONArray(variants.map { it.payload() }))
            supplierForm -> "/suppliers$suffix" to json("name" to name, "contact" to contact, "phone" to phone,
                "note" to note, "customFields" to customFields.payload(), "receivingAccounts" to JSONArray(accounts.map { it.payload() }))
            else -> "/warehouses$suffix" to json("name" to name, "address" to address)
        }
        coroutine.launch {
            busy = true
            try {
                saved(if (posting) api.submitStock(draftId, payload, draftSnapshot())
                    else api.write(path, payload, pending.key(path, payload), version))
            }
            catch (failure: Exception) {
                if (failure is CancellationException) throw failure
                expired(failure)
                error = failure.displayMessage()
            } finally { busy = false }
        }
    }

    val title = when {
        choosing == "/warehouses" -> "选择仓库"
        choosing == "/finished-product" -> "选择成品 SKU"
        choosing == "/products" -> "选择商品"
        choosing == "/inventory" -> "选择库存批次"
        choosing == "/suppliers" -> "选择供应商"
        confirmed -> "确认提交"
        work != null -> if (receipt) "完工入库" else "生产领料"
        posting -> "新建${types[editor.kind]}"
        reversing -> "冲销库存单据"
        product -> if (editing) "编辑商品" else "新建商品"
        supplierForm -> if (editing) "编辑供应商" else "新建供应商"
        else -> if (editing) "编辑仓库" else "新建仓库"
    }
    val returning = choosing.isNotEmpty()
    val errorLocation = remember { BringIntoViewRequester() }
    LaunchedEffect(error) { if (error != null) errorLocation.bringIntoView() }
    Popup(title, close = {
        if (returning) { choosing = ""; barcodeFilter = "" } else close()
    }, locked = busy, page = posting, back = if (returning) "返回单据" to { choosing = ""; barcodeFilter = "" }
        else if (confirmed) "返回编辑" to { confirmed = false; error = null } else null, width = when {
            choosing.isNotEmpty() -> 490; confirmed -> 690; posting -> 780
            product -> 630; supplierForm -> 580; else -> 450
        }, footer = {
            if (choosing.isEmpty()) Action(when {
                busy -> "正在提交…"; confirmed -> "确认提交"; posting -> "核对单据"; reversing -> "确认冲销"; else -> "保存"
            }, enabled = !busy && profileReady, primary = true, modifier = Modifier.fillMaxWidth(), onClick = ::submit)
        }) {
        Box(Modifier.bringIntoViewRequester(errorLocation)) { ErrorBanner(error) }
        when {
            choosing.isNotEmpty() -> {
                if (choosing == "/suppliers") {
                    Text("供应商为选填项。", color = MaterialTheme.colorScheme.onSurfaceVariant)
                    Action("不指定供应商", modifier = Modifier.fillMaxWidth()) {
                        supplier = null; dueDate = ""; choosing = ""
                    }
                }
                ChoiceList(api, if (choosing == "/finished-product") "/products" else choosing, when (choosing) {
                    "/warehouses" -> scope; "/inventory" -> warehouse?.id ?: scope; else -> ""
                }, expired, barcode = barcodeFilter, itemKind = if (choosing == "/finished-product") "finished" else "", chooseGroup = if (choosing == "/inventory") { group -> addGroup(group); choosing = "" } else null) { choice ->
                    when (choosing) { "/warehouses" -> warehouse = choice; "/suppliers" -> supplier = choice; "/finished-product" -> output = choice; else -> add(choice.item) }
                    choosing = ""
                    barcodeFilter = ""
                }
            }
            confirmed -> {
                Card {
                    SectionTitle("单据信息")
                    Text("仓库 · ${warehouse?.label ?: "指定仓库"}")
                    Text("业务日期 · ${businessDate.ifBlank { "组织当天" }}")
                    if (receipt && work == null) Text("供应商 · ${supplier?.label ?: "未指定"}")
                    if (work == null) DraftTotals(lines)
                    else if (receipt) Text("生产单 ${work.number} · 加工费 ¥${fee.ifBlank { "0.00" }}")
                    else Text("成品 · ${output?.item?.catalogName().orEmpty()}")
                }
                lines.groupBy { it.sku to it.priceValue?.stripTrailingZeros() }.values.forEach { group ->
                    val first = group.first()
                    val quantity = group.sumOf(DraftLine::quantityValue).stripTrailingZeros().toPlainString()
                    Card {
                        Text("${first.item.catalogName()} · $quantity ${first.item.optString("unit")}", fontWeight = FontWeight.Bold)
                        if (work == null) Text(first.priceValue?.toPlainString()?.let { "单价 $it CNY" } ?: "待补价格")
                        val refs = group.mapNotNull {
                            val parts = if (receipt) listOf(if (work != null) outputBatch else it.batchNumber, it.serial)
                                else listOf(it.item.optString("batchNumber"), it.item.optString("receiptNumber"), it.item.optString("serial"))
                            parts.filter(String::isNotBlank).joinToString(" / ").takeIf(String::isNotBlank)
                        }
                        if (refs.isNotEmpty()) Text(refs.joinToString("、"))
                    }
                }
            }
            posting -> {
                Card {
                    SectionTitle("单据信息")
                    if (work != null && !receipt) SelectionRow("成品 SKU", output?.item?.catalogName() ?: "选择成品") { choosing = "/finished-product" }
                    if (work != null && receipt) {
                        Text("生产单 ${work.number}")
                        Input("成品批次号", outputBatch, { outputBatch = it }, scanLimit = 100)
                        Input("加工费（CNY）", fee, { fee = it }, KeyboardType.Decimal)
                    }
                    if (receipt && work == null) {
                        SelectionRow("供应商（选填）", supplier?.label ?: "未指定供应商", WorkspaceGlyph.Profile, !busy) { choosing = "/suppliers" }
                        HorizontalDivider()
                    }
                    SelectionRow(if (receipt) "入库仓库" else "出库仓库", warehouse?.label ?: if (scope.isNotBlank()) "指定仓库" else "选择仓库",
                        WorkspaceGlyph.Stock, enabled = !busy && (receipt || lines.isEmpty())) { choosing = "/warehouses" }
                    HorizontalDivider()
                    DateField("业务日期", businessDate, enabled = !busy, asRow = true) { businessDate = it }
                }
                SectionTitle(if (receipt) "商品明细" else "出库明细")
                if (lines.isNotEmpty() && work == null) DraftTotals(lines)
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    val outputItem = work?.item
                    Action(if (outputItem != null) "添加成品明细" else if (receipt) "添加商品" else "添加库存批次",
                        enabled = lines.size < 50 && !busy && (outputItem == null || lines.isEmpty() || outputItem.optString("serialLabel").isNotEmpty()),
                        modifier = Modifier.weight(1f), leadingIcon = WorkspaceGlyph.Plus) {
                        if (outputItem != null) add(outputItem) else {
                            barcodeFilter = ""; choosing = if (receipt) "/products" else "/inventory"
                        }
                    }
                    if (receipt && work == null) ScanButton("扫码匹配商品", 100, lines.size < 50 && !busy) { value ->
                        coroutine.launch {
                            busy = true
                            try {
                                val matches = api.list("/products", filters = mapOf("barcode" to value), limit = 2)
                                when {
                                    matches.items.isEmpty() -> error = "没有匹配的商品，请核对条码或手动选择"
                                    matches.items.size == 1 -> add(matches.items.first())
                                    else -> { barcodeFilter = value; choosing = "/products" }
                                }
                            } catch (failure: Exception) {
                                if (failure is CancellationException) throw failure
                                expired(failure); error = failure.displayMessage()
                            } finally { busy = false }
                        }
                    }
                }
                lines.forEach { line -> key(line.key) {
                    val visible = expanded == line.key
                    val bring = remember { BringIntoViewRequester() }
                    LaunchedEffect(visible) { if (visible) bring.bringIntoView() }
                    fun replace(next: DraftLine) { lines = lines.map { if (it.key == next.key) next else it } }
                    Box(Modifier.bringIntoViewRequester(bring)) { Card {
                        val serial = if (receipt) line.serial else line.item.optString("serial")
                        val description = listOf(
                            "${line.quantity} ${line.item.optString("unit")}",
                            if (work != null) "" else line.price.ifBlank { "待补价格" }.let { if (line.price.isBlank()) it else "¥$it" },
                            serial.ifEmpty { if (line.serialLabel.isEmpty()) "" else "待填${line.serialLabel}" },
                        ).filter(String::isNotEmpty).joinToString(" · ")
                        SelectionRow(line.item.catalogName(), description, enabled = !busy) {
                            expanded = if (visible) null else line.key
                        }
                        if (visible) {
                            line.item.showPresent("batchNumber" to "批次号", "receiptNumber" to "入库单号", "supplier" to "来源供应商", "quantity" to "可用量")
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(10.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                                if (line.serialLabel.isEmpty() || receipt) Column(Modifier.widthIn(max = 290.dp)) {
                                    if (line.serialLabel.isNotEmpty()) Input(line.serialLabel, line.serial, { replace(line.copy(serial = it)) },
                                        enabled = !busy, scanLimit = 120)
                                    else Input("数量（${line.item.optString("unit")}）", line.quantity, { replace(line.copy(quantity = it)) },
                                        KeyboardType.Decimal, enabled = !busy)
                                }
                                if (receipt && work == null) Column(Modifier.widthIn(max = 220.dp)) {
                                    Input("批次号", line.batchNumber, { replace(line.copy(batchNumber = it)) }, enabled = !busy, scanLimit = 100)
                                }
                                if (work == null) Column(Modifier.widthIn(max = 220.dp)) {
                                    Input(if (receipt) "入库单价（CNY）" else "出库单价（CNY）", line.price,
                                        { replace(line.copy(price = it)) }, KeyboardType.Decimal, enabled = !busy)
                                }
                            }
                            CustomFieldInputs(line.fields, !busy, if (receipt) "入库信息" else "附加信息", locked = line.locked) {
                                replace(line.copy(fields = it))
                            }
                            Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp),
                                verticalAlignment = Alignment.CenterVertically) {
                                TextButton(onClick = { lines = lines.filter { it.key != line.key }; expanded = null }, enabled = !busy) {
                                    Text("移除明细", color = MaterialTheme.colorScheme.error)
                                }
                                if (receipt) Action("确定", primary = true, modifier = Modifier.weight(1f), enabled = !busy) {
                                    focus.clearFocus()
                                    expanded = null
                                }
                            }
                        }
                    } }
                } }
                Card {
                    SectionTitle("附加信息")
                    if (supplier != null) DateField("付款到期日", dueDate, enabled = !busy, asRow = true) { dueDate = it }
                    Input("单据备注", note, { note = it }, enabled = !busy)
                }
            }
            reversing -> {
                Text("${original?.optString("number")} · ${original?.optString("warehouse")} · ${original?.objects("lines")?.size} 项商品")
                Input("冲销原因", note, { note = it }, enabled = !busy)
            }
            else -> {
                Card {
                    SectionTitle("基本资料")
                    Input(when { product -> "商品名称"; supplierForm -> "供应商名称"; else -> "仓库名称" }, name, { name = it }, enabled = !busy)
                    if (!product) Text(if (code.isNotEmpty()) "编码 $code" else "编码由系统生成", color = MaterialTheme.colorScheme.onSurfaceVariant)
                    if (!product && !supplierForm) Input("仓库地址", address, { address = it }, enabled = !busy)
                    if (supplierForm) {
                        Input("联系人", contact, { contact = it }, enabled = !busy)
                        Input("电话", phone, { phone = it }, KeyboardType.Phone, enabled = !busy)
                        Input("备注", note, { note = it }, enabled = !busy)
                    }
                    if (product) {
                        Input("基本单位", unit, { unit = it }, enabled = !busy)
                        MenuField("商品用途", itemKind, itemKinds) { itemKind = it }
                        GlassToggle("入库时录入每件 SN", serialTracking, enabled = !busy) {
                            serialTracking = it
                            if (it && serialLabel.isBlank()) serialLabel = "SN 码"
                        }
                        if (serialTracking) Input("按件码名称", serialLabel, { serialLabel = it }, enabled = !busy)
                    }
                }
                if (product) {
                    SectionTitle("商品规格")
                    if (!editing) Text("保存后自动生成 SKU", color = MaterialTheme.colorScheme.onSurfaceVariant)
                    if (variants.size > 1 || productBarcode.isNotEmpty()) Input("商品通用码", productBarcode, { productBarcode = it },
                        enabled = !busy, scanLimit = 100)
                    variants.forEach { variant -> key(variant.key) {
                        fun update(value: ProductVariant) { variants = variants.map { if (it.key == value.key) value else it } }
                        Card {
                            if (variant.code.isNotEmpty()) Text("SKU ${variant.code}")
                            if (variants.size > 1 || variant.specification.isNotEmpty()) Input("规格名称", variant.specification,
                                { update(variant.copy(specification = it)) }, enabled = !busy)
                            Input("商品条码", variant.barcode, { update(variant.copy(barcode = it)) }, enabled = !busy, scanLimit = 100)
                            if (variants.size > 1) Action("移除规格", enabled = !busy) { variants = variants.filter { it.key != variant.key } }
                        }
                    } }
                    Action("添加规格", enabled = !busy && variants.size < 50) { variants = variants + ProductVariant() }
                    CustomFieldInputs(customFields, !busy, "商品自定义字段") { customFields = it }
                    CustomFieldInputs(receiptFields, !busy, "入库信息模板") { receiptFields = it }
                }
                if (supplierForm) {
                    ReceivingInputs(accounts, !busy && profileReady) { accounts = it }
                    CustomFieldInputs(customFields, !busy) { customFields = it }
                }
            }
        }
    }
}

@Composable
private fun DraftTotals(lines: List<DraftLine>) {
    val count = lines.distinctBy(DraftLine::sku).size
    val total = lines.mapNotNull(DraftLine::amount).fold(BigDecimal.ZERO.setScale(2), BigDecimal::add)
    val unpriced = lines.count { it.priceValue == null }
    val pending = if (unpriced > 0) " · $unpriced 条待补价" else ""
    Text("$count 种商品 · ${lines.size} 条明细 · 已计价 ¥${total.toPlainString()}$pending", fontWeight = FontWeight.SemiBold)
}

private data class CorrectionLine(val id: String, val name: String, val price: String, val fields: List<CustomEntry>)

@Composable
internal fun DocumentAmendment(
    api: SwiftApi, document: JSONObject, expired: (Throwable) -> Unit, close: () -> Unit,
    lock: (Boolean) -> Unit, saved: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    val pending = remember { PendingWrite() }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var reason by remember { mutableStateOf("") }
    var note by remember { mutableStateOf(document.optString("note")) }
    var due by remember { mutableStateOf(document.optString("dueDate")) }
    var lines by remember { mutableStateOf(document.objects("lines").map {
        CorrectionLine(it.getString("id"), it.getString("name"), it.optString("unitPrice"), it.customFields())
    }) }
    ErrorBanner(error)
    Input("修改原因", reason, { reason = it }, enabled = !busy)
    Input("单据备注", note, { note = it }, enabled = !busy)
    if (document.optString("supplierId").isNotBlank()) DateField("付款到期日", due, !busy) { due = it }
    lines.forEach { line -> key(line.id) {
        Card {
            Text(line.name, fontWeight = FontWeight.Bold)
            Input("更正单价（CNY）", line.price, { value -> lines = lines.map { if (it.id == line.id) it.copy(price = value) else it } },
                KeyboardType.Decimal, enabled = !busy && document.optString("paid") == "0.00" && !document.isProduction())
            CustomFieldInputs(line.fields, !busy) { fields -> lines = lines.map { if (it.id == line.id) it.copy(fields = fields) else it } }
        }
    } }
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Action("取消修改", enabled = !busy, onClick = close)
        Action("保存修改", primary = true, enabled = !busy) {
            val path = "/documents/${document.getString("id")}"
            val payload = json("reason" to reason, "note" to note, "dueDate" to due,
                "lines" to JSONArray(lines.map { json("id" to it.id, "unitPrice" to it.price.replace(',', '.'), "customFields" to it.fields.payload()) }))
            scope.launch {
                busy = true; lock(true)
                try { api.write(path, payload, pending.key(path, payload), document.getInt("version")); saved() }
                catch (failure: Exception) {
                    if (failure is CancellationException) throw failure
                    expired(failure); error = failure.displayMessage()
                } finally { busy = false; lock(false) }
            }
        }
    }
}
