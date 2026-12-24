package com.swifterp.android

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.net.Uri
import androidx.activity.compose.rememberLauncherForActivityResult
import androidx.activity.result.PickVisualMediaRequest
import androidx.activity.result.contract.ActivityResultContracts
import androidx.compose.foundation.Image
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.size
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.material3.Text
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.TextButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asImageBitmap
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import com.google.zxing.BarcodeFormat
import com.google.zxing.BinaryBitmap
import com.google.zxing.DecodeHintType
import com.google.zxing.EncodeHintType
import com.google.zxing.RGBLuminanceSource
import com.google.zxing.common.HybridBinarizer
import com.google.zxing.qrcode.QRCodeReader
import com.google.zxing.qrcode.QRCodeWriter
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.math.BigDecimal
import java.util.UUID

internal val receivingMethods = linkedMapOf("bank" to "银行卡转账", "wechat" to "微信", "alipay" to "支付宝", "unionpay" to "云闪付")
internal val paymentMethods = receivingMethods + mapOf("cash" to "现金", "other" to "其他")

internal data class ReceivingAccount(
    val method: String = "bank", val name: String = "", val account: String = "", val bank: String = "",
    val qr: String = "", val preferred: Boolean = false, val disabled: Boolean = false, val key: UUID = UUID.randomUUID(),
) {
    fun payload() = json("method" to method, "name" to name, "account" to account, "bank" to bank, "qr" to qr, "default" to preferred, "disabled" to disabled)
}

internal fun JSONObject.accounts() = objects("accounts").map {
    ReceivingAccount(it.getString("method"), it.getString("name"), it.getString("account"), it.getString("bank"),
        it.getString("qr"), it.getBoolean("default"), it.getBoolean("disabled"))
}

internal data class ProductVariant(
    val id: String = "", val code: String = "", val specification: String = "", val barcode: String = "",
    val key: UUID = UUID.randomUUID(),
) {
    fun payload() = json("id" to id, "specification" to specification, "barcode" to barcode)
}

private fun readImageCode(context: Context, uri: Uri): String {
    val resolver = context.contentResolver
    val bounds = BitmapFactory.Options().apply { inJustDecodeBounds = true }
    resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, bounds) }
    require(bounds.outWidth > 0 && bounds.outHeight > 0)
    val options = BitmapFactory.Options().apply {
        inSampleSize = 1
        while (maxOf(bounds.outWidth, bounds.outHeight) / inSampleSize > 1800) inSampleSize *= 2
    }
    val image = resolver.openInputStream(uri)?.use { BitmapFactory.decodeStream(it, null, options) }
        ?: error("无法读取图片")
    try {
        val pixels = IntArray(image.width * image.height)
        image.getPixels(pixels, 0, image.width, 0, 0, image.width, image.height)
        val luminance = RGBLuminanceSource(image.width, image.height, pixels)
        val text = QRCodeReader().decode(BinaryBitmap(HybridBinarizer(luminance)), mapOf(DecodeHintType.TRY_HARDER to true)).text
        require(text.isNotBlank() && text.toByteArray().size <= 1024 && text == text.trim() && text.none(Char::isISOControl))
        return text
    } finally {
        image.recycle()
    }
}

@Composable
private fun PaymentCode(payload: String) {
    val image = remember(payload) {
        runCatching {
            val size = 472
            val matrix = QRCodeWriter().encode(payload, BarcodeFormat.QR_CODE, size, size, mapOf(EncodeHintType.CHARACTER_SET to "UTF-8"))
            val pixels = IntArray(size * size) { if (matrix[it % size, it / size]) android.graphics.Color.BLACK else android.graphics.Color.WHITE }
            Bitmap.createBitmap(pixels, size, size, Bitmap.Config.ARGB_8888).asImageBitmap()
        }.getOrNull()
    }
    if (image != null) Image(image, "供应商收款码", Modifier.size(220.dp))
    else Text("无法显示收款码，请重新导入")
}

@Composable
internal fun ReceivingInputs(accounts: List<ReceivingAccount>, enabled: Boolean, change: (List<ReceivingAccount>) -> Unit) {
    Text("收款方式", fontWeight = FontWeight.Bold)
    accounts.forEach { account -> key(account.key) {
        ReceivingInput(account, enabled, change = { next ->
            change(accounts.map { if (it.key == next.key) next else if (next.preferred) it.copy(preferred = false) else it })
        }, remove = { change(accounts.filter { it.key != account.key }) })
    } }
    Action("添加收款方式", enabled = enabled && accounts.size < 12) {
        change(accounts + ReceivingAccount(preferred = accounts.isEmpty()))
    }
}

@Composable
private fun ReceivingInput(account: ReceivingAccount, enabled: Boolean, change: (ReceivingAccount) -> Unit, remove: () -> Unit) {
    val context = LocalContext.current
    val scope = rememberCoroutineScope()
    var error by remember { mutableStateOf<String?>(null) }
    var reading by remember { mutableStateOf(false) }
    var preview by remember { mutableStateOf(false) }
    val picker = rememberLauncherForActivityResult(ActivityResultContracts.PickVisualMedia()) { uri ->
        if (uri != null) scope.launch {
            reading = true
            error = null
            try {
                val content = withContext(Dispatchers.IO) { readImageCode(context, uri) }
                change(account.copy(qr = content))
                preview = true
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (_: Exception) { error = "未识别到可用的收款二维码" }
            finally { reading = false }
        }
    }
    val editable = enabled && !reading
    Card {
        MenuField("渠道", account.method, receivingMethods, editable) {
            change(account.copy(method = it, account = "", bank = "", qr = ""))
            preview = false
        }
        Input("收款人或户名", account.name, { change(account.copy(name = it)) }, enabled = editable)
        Input(if (account.method == "bank") "银行卡号" else "收款账号（可留空）", account.account,
            { change(account.copy(account = it)) }, enabled = editable)
        if (account.method == "bank") Input("开户行", account.bank, { change(account.copy(bank = it)) }, enabled = editable)
        else {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                ScanButton("扫描官方收款码", 1024, editable, qrOnly = true) {
                    change(account.copy(qr = it)); preview = true; error = null
                }
                Action("从相册导入", enabled = editable) { picker.launch(PickVisualMediaRequest(ActivityResultContracts.PickVisualMedia.ImageOnly)) }
            }
            if (account.qr.isNotEmpty()) {
                Action(if (preview) "收起二维码" else "查看二维码", enabled = editable) { preview = !preview }
                Action("移除二维码", enabled = editable) { change(account.copy(qr = "")); preview = false }
            }
            if (preview && account.qr.isNotEmpty()) PaymentCode(account.qr)
        }
        ErrorBanner(error)
        if (editable) {
            GlassToggle("启用收款方式", !account.disabled) { change(account.copy(disabled = !it, preferred = it && account.preferred)) }
            if (!account.disabled) GlassToggle("默认收款方式", account.preferred) { change(account.copy(preferred = it)) }
        }
        Action("移除此方式", enabled = editable, onClick = remove)
    }
}

internal data class SettlementScope(val supplier: Choice?, val from: String = "", val to: String = "")

@Composable
internal fun SettlementPopup(api: SwiftApi, warehouse: String, limits: SettlementScope, expired: (Throwable) -> Unit,
                             close: () -> Unit, saved: (JSONObject) -> Unit) {
    val scope = rememberCoroutineScope()
    val context = LocalContext.current
    val pending = remember { PendingWrite() }
    var supplier by remember { mutableStateOf(limits.supplier) }
    var choosing by remember { mutableStateOf(false) }
    var accounts by remember { mutableStateOf(emptyList<ReceivingAccount>()) }
    var version by remember { mutableStateOf<Int?>(null) }
    var accountIndex by remember { mutableStateOf("") }
    var method by remember { mutableStateOf("bank") }
    var rows by remember { mutableStateOf(emptyList<JSONObject>()) }
    var cursor by remember { mutableStateOf("") }
    var ids by remember { mutableStateOf(emptySet<String>()) }
    var entered by remember { mutableStateOf<String?>(null) }
    var ready by remember { mutableStateOf(false) }
    var reference by remember { mutableStateOf("") }
    var note by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var copied by remember { mutableStateOf("") }
    val selected = rows.filter { it.getString("id") in ids }
        .sortedWith(compareBy({ it.optString("businessDate") }, { it.optString("number").substringAfter("ST-").toLongOrNull() ?: 0 }))
    val total = selected.fold(BigDecimal.ZERO.setScale(2)) { value, row -> value + row.getString("outstanding").toBigDecimal() }
    val amount = entered ?: total.toPlainString()
    val amountValue = amount.takeIf { it.matches(Regex("[0-9]{1,11}(\\.[0-9]{1,2})?")) }?.toBigDecimalOrNull() ?: BigDecimal.ZERO
    val valid = version != null && amountValue > BigDecimal.ZERO && amountValue <= total
    val account = accountIndex.toIntOrNull()?.let(accounts::getOrNull)
    suspend fun fetch(after: String): Listing {
        return api.list("/documents", cursor = after, warehouse = warehouse, limit = 50, filters = mapOf(
            "supplierId" to requireNotNull(supplier).id, "type" to "receipt", "outstanding" to "true", "from" to limits.from, "to" to limits.to))
    }
    LaunchedEffect(supplier?.id) {
        val current = supplier ?: return@LaunchedEffect
        busy = true
        error = null
        try {
            val data = api.receiving(current.id)
            val page = fetch("")
            version = data.getInt("version")
            accounts = data.accounts()
            val preferred = accounts.indexOfFirst { it.preferred && !it.disabled }
            accountIndex = (if (preferred >= 0) preferred else accounts.indexOfFirst { !it.disabled }).takeIf { it >= 0 }?.toString().orEmpty()
            rows = page.items
            cursor = page.next
        } catch (cancelled: CancellationException) { throw cancelled }
        catch (failure: Exception) { expired(failure); error = failure.displayMessage() }
        finally { busy = false }
    }
    fun copy(label: String, value: String) {
        val clipboard = context.getSystemService(Context.CLIPBOARD_SERVICE) as ClipboardManager
        clipboard.setPrimaryClip(ClipData.newPlainText(label, value))
        copied = "${label}已复制"
    }

    Popup(if (choosing) "选择供应商" else if (ready) "核对付款资料" else "供应商结算",
        { if (choosing) choosing = false else close() }, busy, width = 670,
        back = if (choosing) "返回结算" to { choosing = false } else if (ready) "返回核对" to { ready = false } else null,
        footer = {
            if (!choosing) {
                if (ready) {
                    Action("确认已付款并登记", primary = true, modifier = Modifier.fillMaxWidth(), enabled = valid && !busy) {
                        val path = "/finance/settlements"
                        val body = json("supplierId" to supplier?.id.orEmpty(), "warehouseId" to warehouse,
                            "documentIds" to JSONArray(ids.toList()), "amount" to amount, "method" to (account?.method ?: method),
                            "reference" to reference, "note" to note).apply {
                            if (account != null) { put("accountIndex", accountIndex.toInt()); put("supplierVersion", version) }
                        }
                        scope.launch {
                            busy = true; error = null
                            try { saved(api.write(path, body, pending.key(path, body))) }
                            catch (cancelled: CancellationException) { throw cancelled }
                            catch (failure: Exception) { expired(failure); error = failure.displayMessage() }
                            finally { busy = false }
                        }
                    }
                } else Action("查看付款资料", primary = true, modifier = Modifier.fillMaxWidth(), enabled = valid && !busy) { ready = true }
            }
        }) {
        ErrorBanner(error)
        if (choosing) ChoiceList(api, "/suppliers", warehouse, expired) {
            choosing = false
            if (supplier?.id != it.id) {
                supplier = it; version = null; rows = emptyList(); ids = emptySet(); entered = null; cursor = ""
            }
        } else if (!ready) {
            Card {
                SelectionRow("供应商", supplier?.label ?: "选择供应商", WorkspaceGlyph.Profile, !busy) { choosing = true }
            }
            if (supplier != null) {
                if (selected.isNotEmpty()) Card {
                    SectionTitle("已选 ${selected.size} 张入库单")
                    Input("本次付款金额（CNY）", amount, { entered = it }, KeyboardType.Decimal, enabled = !busy)
                }
                Card {
                    SectionTitle("待付款入库单")
                    if (rows.isEmpty() && error == null) Text(if (busy) "正在加载…" else "所选范围没有待付款入库单。")
                    if (rows.isNotEmpty()) TextButton(onClick = {
                        ids = rows.take(50).map { it.getString("id") }.toSet(); entered = null
                    }, enabled = !busy) { Text("选择前 ${minOf(rows.size, 50)} 张入库单") }
                    rows.forEach { row ->
                        val id = row.getString("id")
                        HorizontalDivider()
                        GlassToggle("${row.optString("number")} · ¥${row.optString("outstanding")}", id in ids,
                            enabled = !busy && (ids.size < 50 || id in ids)) {
                            ids = if (it) ids + id else ids - id
                            entered = null
                        }
                        Text("${row.optString("businessDate")} · ${row.optString("warehouse")}", style = MaterialTheme.typography.bodySmall)
                    }
                }
                if (cursor.isNotEmpty()) Action("加载更多", enabled = !busy) {
                    scope.launch {
                        busy = true
                        try {
                            val page = fetch(cursor)
                            rows = (rows + page.items).distinctBy { it.getString("id") }
                            cursor = page.next
                        } catch (cancelled: CancellationException) { throw cancelled }
                        catch (failure: Exception) { expired(failure); error = failure.displayMessage() }
                        finally { busy = false }
                    }
                }
            }
        } else {
            Card {
                SectionTitle("本次付款")
                Text("¥$amount", style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.Bold,
                    color = MaterialTheme.colorScheme.primary)
                TextButton(onClick = { copy("金额", amount) }, enabled = !busy) { Text("复制金额") }
                HorizontalDivider()
                SectionTitle("金额分摊")
                var remaining = amountValue
                selected.forEach { row ->
                    val allocation = minOf(remaining, row.getString("outstanding").toBigDecimal())
                    remaining -= allocation
                    if (allocation > BigDecimal.ZERO) Text("${row.getString("number")} · ¥${allocation.toPlainString()}")
                }
            }
            Card {
                SectionTitle("收款资料")
                MenuField("收款账户", accountIndex, mapOf("" to "手动选择付款方式") +
                    accounts.mapIndexedNotNull { i, row ->
                        if (row.disabled) null else i.toString() to "${receivingMethods[row.method]} · ${row.name}"
                    }.toMap(), !busy) { accountIndex = it }
                if (account != null) {
                    Text(account.name, fontWeight = FontWeight.Bold)
                    if (account.bank.isNotEmpty()) Text(account.bank)
                    if (account.account.isNotEmpty()) {
                        Text(account.account)
                        TextButton(onClick = { copy("账号", account.account) }, enabled = !busy) { Text("复制账号") }
                    }
                    if (account.qr.isNotEmpty()) PaymentCode(account.qr)
                } else MenuField("付款方式", method, paymentMethods, !busy) { method = it }
                if (copied.isNotEmpty()) Text(copied)
            }
            Card {
                SectionTitle("付款登记")
                Input("付款流水号", reference, { reference = it }, enabled = !busy)
                Input("备注", note, { note = it }, enabled = !busy)
                Text("在付款 App 核对收款人和金额。确认已付款后再登记。", style = MaterialTheme.typography.bodySmall)
            }
        }
    }
}
