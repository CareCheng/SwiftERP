package com.swifterp.android

import android.app.Application
import android.content.Context
import android.print.PrintManager
import android.print.PrintAttributes
import android.webkit.WebView
import android.webkit.WebViewClient
import android.os.Bundle
import androidx.activity.ComponentActivity
import androidx.activity.compose.BackHandler
import androidx.activity.compose.setContent
import androidx.activity.enableEdgeToEdge
import androidx.activity.viewModels
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.interaction.MutableInteractionSource
import androidx.compose.foundation.interaction.collectIsFocusedAsState
import androidx.compose.foundation.selection.selectable
import androidx.compose.foundation.selection.selectableGroup
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.ColumnScope
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.ui.draw.clip
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.lifecycle.AndroidViewModel
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import org.json.JSONObject
import org.json.JSONArray
import java.time.LocalDate
import java.time.YearMonth
import java.time.ZoneId
import java.time.Instant
import java.time.format.DateTimeFormatter

class MainActivity : ComponentActivity() {
    private val model: WorkspaceModel by viewModels()

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        setContent { SwiftTheme { SwiftWorkspace(model) } }
    }
}

internal class WorkspaceModel(application: Application) : AndroidViewModel(application) {
    val api = SwiftApi(application)
    val updates = AppUpdates(application)
    var address by mutableStateOf(api.address)
    var session by mutableStateOf<Session?>(null)
    var configuring by mutableStateOf(address.isEmpty())

    fun signedOut() {
        session = null
        configuring = address.isEmpty()
    }
}

@Composable
internal fun Input(
    label: String,
    value: String,
    onChange: (String) -> Unit,
    type: KeyboardType = KeyboardType.Text,
    secret: Boolean = false,
    enabled: Boolean = true,
    scanLimit: Int? = null,
) {
    val colors = MaterialTheme.colorScheme
    val interaction = remember { MutableInteractionSource() }
    val focused by interaction.collectIsFocusedAsState()
    val shape = RoundedCornerShape(15.dp)
    Column(verticalArrangement = Arrangement.spacedBy(5.dp)) {
        Text(label, style = MaterialTheme.typography.labelLarge, color = colors.onSurfaceVariant)
        Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            BasicTextField(
                value, onChange,
                modifier = Modifier.weight(1f).semantics { contentDescription = label },
                enabled = enabled,
                textStyle = MaterialTheme.typography.bodyLarge.copy(color = colors.onSurface),
                singleLine = true,
                visualTransformation = if (secret) PasswordVisualTransformation() else VisualTransformation.None,
                keyboardOptions = KeyboardOptions(keyboardType = type),
                cursorBrush = SolidColor(colors.primary),
                interactionSource = interaction,
                decorationBox = { inner ->
                    Box(Modifier.fillMaxWidth().heightIn(min = 48.dp).background(colors.surfaceVariant, shape)
                        .border(if (focused) 2.dp else 1.dp, if (focused) colors.primary else colors.outlineVariant, shape)
                        .padding(horizontal = 13.dp, vertical = 10.dp), contentAlignment = Alignment.CenterStart) { inner() }
                },
            )
            if (scanLimit != null) ScanButton("扫码", scanLimit, enabled, onScan = onChange)
        }
    }
}

@Composable
internal fun Card(modifier: Modifier = Modifier, content: @Composable ColumnScope.() -> Unit) {
    Surface(modifier = modifier.fillMaxWidth(), shape = RoundedCornerShape(22.dp), color = MaterialTheme.colorScheme.surface,
        border = androidx.compose.foundation.BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant)) {
        Column(Modifier.padding(15.dp), verticalArrangement = Arrangement.spacedBy(10.dp), content = content)
    }
}

@Composable
private fun Title(content: String) {
    Text(content, modifier = Modifier.semantics { heading() }, style = MaterialTheme.typography.headlineMedium, fontWeight = FontWeight.Bold)
}

@Composable
internal fun ErrorBanner(message: String?) {
    if (message == null) return
    Surface(shape = RoundedCornerShape(10.dp), color = MaterialTheme.colorScheme.errorContainer) {
        Text(message, modifier = Modifier.fillMaxWidth().padding(11.dp), color = MaterialTheme.colorScheme.onErrorContainer)
    }
}

internal fun Throwable.displayMessage(): String {
    val error = this as? ApiFailure
    if (error != null && error.requestId.isNotBlank()) return "${error.message}\n请求编号 ${error.requestId}"
    return error?.message ?: "服务暂时无法处理请求"
}

@Composable
private fun SwiftWorkspace(model: WorkspaceModel) {
    LaunchedEffect(model.updates) {
        while (true) {
            model.updates.check()
            delay(6 * 60 * 60 * 1_000L)
        }
    }
    Box(Modifier.fillMaxSize().background(workspaceBackground()).safeDrawingPadding().imePadding()) {
        val session = model.session
        if (model.configuring || session == null) {
            Gateway(model)
        } else {
            Workbench(model, session)
        }
    }
}

@Composable
private fun Gateway(model: WorkspaceModel) {
    val coroutine = rememberCoroutineScope()
    var address by remember(model.configuring) { mutableStateOf(model.address) }
    var username by remember { mutableStateOf("") }
    var secret by remember { mutableStateOf("") }
    var problem by remember(model.configuring) { mutableStateOf<String?>(null) }
    var busy by remember { mutableStateOf(false) }
    val context = androidx.activity.compose.LocalActivity.current ?: androidx.compose.ui.platform.LocalContext.current
    var attempt by remember { mutableStateOf<JSONObject?>(null) }
    var method by remember { mutableStateOf("") }
    var code by remember { mutableStateOf("") }
    var passkeys by remember(model.address) { mutableStateOf(false) }
    var authJob by remember { mutableStateOf<kotlinx.coroutines.Job?>(null) }
    LaunchedEffect(model.address) {
        if (model.address.isNotEmpty()) {
            try { passkeys = model.api.accountRequest("/passkeys", authenticated = false).optBoolean("available") }
            catch (cancelled: CancellationException) { throw cancelled }
            catch (_: Exception) { passkeys = false }
        }
    }
    fun signInWithPasskey(browser: Boolean) {
        authJob = coroutine.launch {
            busy = true
            problem = null
            try {
                val current = attempt
                val result = runPasskey(model.api, context, if (current == null) "login" else "second", current?.optString("attempt").orEmpty(), browser = browser)
                model.session = model.api.acceptSession(result)
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (failure: Exception) { problem = failure.displayMessage() }
            finally { busy = false }
        }
    }
    val configuring = model.configuring
    BackHandler(configuring && model.address.isNotBlank() && !busy) { model.configuring = false }
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(20.dp),
        verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally) {
        Card(Modifier.widthIn(max = 480.dp)) {
            BrandTitle()
            Title(if (configuring) "连接服务端" else if (attempt != null) "两步验证" else "登录工作台")
            Text(if (configuring) "使用管理员提供的 SwiftERP 服务端地址。" else model.address,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
            ErrorBanner(problem)
            if (configuring) {
                Input("服务端地址", address, { address = it }, KeyboardType.Uri, enabled = !busy)
            } else if (attempt != null) {
                FactorChooser(attempt!!.getJSONArray("methods").stringValues(), method, { method = it; code = "" }, code, { code = it }, !busy)
            } else {
                Input("用户", username, { username = it }, enabled = !busy)
                Input("密码", secret, { secret = it }, KeyboardType.Password, secret = true, enabled = !busy)
            }
            Action(if (busy) "正在连接…" else if (configuring) "验证并保存" else if (attempt != null) "验证并登录" else "登录",
                primary = true, modifier = Modifier.fillMaxWidth(), enabled = !busy &&
                    if (configuring) address.isNotBlank() else if (attempt != null) method == "passkey" || code.isNotBlank() else username.isNotBlank() && secret.isNotBlank()) {
                if (attempt != null && method == "passkey") signInWithPasskey(false)
                else coroutine.launch {
                    busy = true
                    problem = null
                    try {
                        if (configuring) {
                            val previous = model.address
                            model.address = model.api.configure(address)
                            if (previous != model.address) model.session = null
                            model.configuring = false
                        } else {
                            val pending = attempt
                            val result = if (pending == null) model.api.login(username, secret) else model.api.accountRequest(
                                "/session/verify", json("attempt" to pending.getString("attempt"), "client" to "app",
                                    "method" to method, "code" to code), authenticated = false,
                            )
                            if (result.has("attempt")) {
                                attempt = result
                                method = result.getJSONArray("methods").stringValues().firstOrNull().orEmpty()
                            } else model.session = model.api.acceptSession(result)
                            secret = ""
                        }
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (failure: Exception) {
                        problem = failure.displayMessage()
                    } finally {
                        busy = false
                    }
                }
            }
            if (!configuring && attempt == null && passkeys) Action("使用 Passkey", enabled = !busy) { signInWithPasskey(false) }
            if (!configuring && passkeys && (attempt == null || attempt!!.getJSONArray("methods").stringValues().contains("passkey"))) {
                Action("在浏览器中使用 Passkey", enabled = !busy) { signInWithPasskey(true) }
            }
            if (busy && authJob?.isActive == true) Action("取消验证") { authJob?.cancel() }
            if (attempt != null) Action("返回登录", enabled = !busy) { attempt = null; code = ""; problem = null }
            if (!configuring || model.address.isNotBlank()) {
                Action(if (configuring) "返回" else "连接设置", enabled = !busy, modifier = Modifier.fillMaxWidth()) {
                    model.configuring = !configuring
                }
            }
        }
    }
}

private enum class Preferences { Menu, Account, Connection, About }

private enum class Tab(val label: String, val path: String, val glyph: WorkspaceGlyph) {
    OVERVIEW("工作台", "", WorkspaceGlyph.Grid),
    INVENTORY("库存", "/inventory", WorkspaceGlyph.Stock),
    DOCUMENTS("单据", "/documents", WorkspaceGlyph.Document),
    FINANCE("财务", "", WorkspaceGlyph.Chart),
    CATALOG("档案", "/products", WorkspaceGlyph.Catalog),
}

internal data class Choice(val id: String, val label: String, val item: JSONObject)
internal data class Editor(val kind: String, val original: JSONObject? = null, val batch: List<JSONObject> = emptyList())
internal val types = mapOf("receipt" to "入库", "shipment" to "出库", "reversal" to "冲销")

@OptIn(ExperimentalLayoutApi::class)
@Composable
private fun Workbench(model: WorkspaceModel, session: Session) {
    val scope = rememberCoroutineScope()
    var tab by remember { mutableStateOf(Tab.OVERVIEW) }
    var filter by remember { mutableStateOf<Choice?>(null) }
    var selectWarehouse by remember { mutableStateOf(false) }
    var editor by remember { mutableStateOf<Editor?>(null) }
    var detail by remember { mutableStateOf<String?>(null) }
    var makingStatement by remember { mutableStateOf(false) }
    var settlementScope by remember { mutableStateOf<SettlementScope?>(null) }
    var payments by remember { mutableStateOf(false) }
    var revision by remember { mutableStateOf(0) }
    var notice by remember { mutableStateOf("") }
    var preferences by remember { mutableStateOf<Preferences?>(null) }
    var logoutError by remember { mutableStateOf<String?>(null) }
    var signingOut by remember { mutableStateOf(false) }
    var catalogs by remember { mutableStateOf("/products") }
    var productDetails by remember { mutableStateOf<JSONObject?>(null) }
    val effectiveWarehouse = session.warehouseId.ifEmpty { filter?.id.orEmpty() }
    var settlement by remember { mutableStateOf<Choice?>(null) }
    val expired: (Throwable) -> Unit = { if (it is ApiFailure && it.status == 401) model.signedOut() }
    LaunchedEffect(effectiveWarehouse) {
        if (session.warehouseId.isNotBlank()) {
            try {
                val result = model.api.list("/warehouses", warehouse = session.warehouseId).items.firstOrNull()
                if (result != null) filter = result.choice()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (error: Exception) {
                expired(error)
            }
        }
    }
    fun select(next: Tab) {
        tab = next
        settlement = null
        payments = false
        notice = ""
    }
    val page: @Composable ColumnScope.() -> Unit = {
        Title(tab.label)
        if (notice.isNotEmpty()) {
            Surface(color = MaterialTheme.colorScheme.primaryContainer, shape = RoundedCornerShape(11.dp)) {
                Text(notice, color = MaterialTheme.colorScheme.onPrimaryContainer, modifier = Modifier.fillMaxWidth().padding(10.dp))
            }
        }
        when (tab) {
            Tab.OVERVIEW -> {
                if (session.canPost) PostingActions { editor = Editor(it) }
                Overview(model.api, effectiveWarehouse, revision, expired)
                Text("近期库存单据", fontWeight = FontWeight.Bold)
                Records(model.api, "/documents", effectiveWarehouse, revision, expired, compact = true) { detail = it.getString("id") }
            }
            Tab.INVENTORY, Tab.DOCUMENTS -> {
                if (tab == Tab.DOCUMENTS && session.canPost) PostingActions { editor = Editor(it) }
                key(tab, settlement?.id) {
                    Records(model.api, tab.path, effectiveWarehouse, revision, expired,
                        ship = if (tab == Tab.INVENTORY && session.canPost) {
                            { items -> editor = Editor("shipment", batch = items) }
                        } else null) { row -> detail = if (tab == Tab.INVENTORY) row.getString("receiptId") else row.getString("id") }
                }
            }
            Tab.CATALOG -> {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Action("商品档案", primary = catalogs == "/products") { catalogs = "/products" }
                    Action("仓库档案", primary = catalogs == "/warehouses") { catalogs = "/warehouses" }
                    Action("供应商", primary = catalogs == "/suppliers") { catalogs = "/suppliers" }
                    if (session.isAdmin) {
                        val kind = when (catalogs) { "/products" -> "product"; "/suppliers" -> "supplier"; else -> "warehouse" }
                        Action(when (kind) { "product" -> "新建商品"; "supplier" -> "新增供应商"; else -> "新建仓库" }) {
                            editor = Editor(kind)
                        }
                    }
                }
                Records(model.api, catalogs, if (catalogs == "/products") "" else effectiveWarehouse, revision, expired,
                    editableSuppliers = session.isAdmin, settle = { row -> settlement = row.choice(); payments = true; tab = Tab.FINANCE }) { row ->
                    if (session.isAdmin) {
                        editor = Editor(when (catalogs) { "/products" -> "product"; "/suppliers" -> "supplier"; else -> "warehouse" }, row)
                    } else if (catalogs == "/products") productDetails = row
                }
            }
            Tab.FINANCE -> {
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(5.dp)) {
                    Action("财务概览", primary = !payments) { payments = false }
                    Action("供应商结算", primary = payments) { payments = true }
                    Action("制单 · 供应商入库汇总") { makingStatement = true }
                    if (session.isAdmin) Action("登记供应商付款") { settlementScope = SettlementScope(settlement) }
                }
                if (payments) key(settlement?.id) {
                    Records(model.api, "/documents", effectiveWarehouse, revision, expired, initialSupplier = settlement, finance = true) {
                        detail = it.getString("id")
                    }
                } else FinanceView(model.api, effectiveWarehouse, revision, expired)
            }
        }
    }
    when (preferences) {
        Preferences.Menu -> Popup("设置", close = { preferences = null }, locked = signingOut) {
            Card {
                Text(session.name, style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
                Text(when (session.role) { "admin" -> "系统管理员"; "operator" -> "仓库作业员"; else -> "只读成员" },
                    color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            SettingsRow("我的账户", "资料、密码和登录安全", WorkspaceGlyph.Profile, enabled = !signingOut) {
                preferences = Preferences.Account
            }
            SettingsRow("连接设置", model.address, WorkspaceGlyph.Server, enabled = !signingOut) {
                preferences = Preferences.Connection
            }
            SettingsRow("关于 SwiftERP", model.updates.available?.let { "发现新版本 ${it.version}" }
                ?: "版本与更新日志", WorkspaceGlyph.Grid, enabled = !signingOut) {
                preferences = Preferences.About
            }
            ErrorBanner(logoutError)
            Action(if (signingOut) "正在退出…" else "退出登录", enabled = !signingOut) {
                scope.launch {
                    signingOut = true
                    logoutError = null
                    try {
                        model.api.logout()
                        model.signedOut()
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (error: Exception) {
                        expired(error)
                        logoutError = error.displayMessage()
                    } finally {
                        signingOut = false
                    }
                }
            }
        }
        Preferences.About -> AboutPopup(model.updates) { preferences = Preferences.Menu }
        Preferences.Account -> AccountPopup(model.api, { preferences = Preferences.Menu }, { model.session = it }, expired)
        Preferences.Connection -> ConnectionPopup(model, close = { preferences = Preferences.Menu }, saved = { preferences = null })
        null -> Unit
    }
    BoxWithConstraints(Modifier.fillMaxSize().padding(horizontal = 10.dp)) {
        val wide = maxWidth >= 720.dp
        Row(Modifier.fillMaxSize(), horizontalArrangement = Arrangement.spacedBy(14.dp)) {
            if (wide) {
                Column(Modifier.padding(vertical = 8.dp).width(190.dp).fillMaxSize().glass().padding(9.dp),
                    verticalArrangement = Arrangement.spacedBy(8.dp)) {
                    Column(Modifier.weight(1f).verticalScroll(rememberScrollState()).selectableGroup(),
                        verticalArrangement = Arrangement.spacedBy(5.dp)) {
                        Tab.entries.forEach { next -> TabItem(next, next == tab, Modifier.fillMaxWidth(), wide = true) { select(next) } }
                    }
                    SettingsRow(session.name, "账户与设置", WorkspaceGlyph.Profile) { preferences = Preferences.Menu }
                }
            }
            Column(Modifier.weight(1f).fillMaxSize()) {
                Column(Modifier.fillMaxWidth().padding(vertical = 8.dp).glass().padding(horizontal = 10.dp, vertical = 7.dp),
                    verticalArrangement = Arrangement.spacedBy(5.dp)) {
                    Row(verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(9.dp)) {
                        Box(Modifier.weight(1f)) { BrandTitle(session.organization) }
                        if (!wide) Action("账户与设置", icon = WorkspaceGlyph.Profile) { preferences = Preferences.Menu }
                    }
                    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(7.dp)) {
                        Box(Modifier.weight(1f)) { BusinessClock(model.api, session.timezone) }
                        Action(filter?.label ?: if (effectiveWarehouse.isBlank()) "全部仓库" else "指定仓库",
                            modifier = Modifier.widthIn(max = 150.dp)) { selectWarehouse = true }
                    }
                }
                val scroll = key(tab) { rememberScrollState() }
                Column(Modifier.weight(1f).fillMaxWidth().verticalScroll(scroll).padding(horizontal = 4.dp, vertical = 8.dp)
                    .appear(tab), verticalArrangement = Arrangement.spacedBy(12.dp), content = page)
                if (!wide) {
                    Row(Modifier.fillMaxWidth().padding(vertical = 7.dp).glass().padding(4.dp).selectableGroup(),
                        horizontalArrangement = Arrangement.spacedBy(2.dp)) {
                        Tab.entries.forEach { next ->
                            TabItem(next, next == tab, Modifier.weight(1f)) { select(next) }
                        }
                    }
                }
            }
        }
    }

    if (selectWarehouse) {
        Popup("当前仓库", close = { selectWarehouse = false }) {
            ChoiceList(model.api, "/warehouses", session.warehouseId, expired) {
                filter = it
                selectWarehouse = false
            }
            if (session.warehouseId.isBlank()) Action("查看全部仓库") {
                filter = null
                selectWarehouse = false
            }
        }
    }
    productDetails?.let { row ->
        Popup(row.optString("name"), { productDetails = null }) {
            Text("${row.optString("code")} · ${row.optString("unit")}")
            row.showPresent("serialLabel" to "按件追踪")
            row.customFields().forEach { Text("${it.name} · ${it.displayValue}") }
        }
    }
    if (makingStatement) StatementPopup(model.api, effectiveWarehouse, settlement, expired,
        pay = if (session.isAdmin) { limits -> makingStatement = false; settlementScope = limits } else null) { makingStatement = false }
    settlementScope?.let { limits ->
        SettlementPopup(model.api, effectiveWarehouse, limits, expired, close = { settlementScope = null }) { result ->
            settlementScope = null
            notice = "付款已登记　${result.optString("number")}"
            revision++
        }
    }
    detail?.let { id ->
        DocumentPopup(model.api, id, session, { detail = null; revision++ }, { detail = it }, expired, finance = tab == Tab.FINANCE) { document ->
            detail = null
            editor = Editor("reversal", document)
        }
    }
    editor?.let { selected ->
        EditorPopup(model.api, selected, filter, effectiveWarehouse, { editor = null }, expired) { result ->
            editor = null
            revision++
            val label = if (selected.kind in types) "已过账" else "已保存"
            notice = result.optString("number").takeIf { it.isNotBlank() }?.let { "$label · $it" } ?: label
            tab = if (selected.kind in setOf("product", "warehouse", "supplier")) Tab.CATALOG else Tab.DOCUMENTS
        }
    }
}

@Composable
private fun SettingsRow(title: String, subtitle: String, glyph: WorkspaceGlyph, enabled: Boolean = true, select: () -> Unit) {
    val colors = MaterialTheme.colorScheme
    val shape = RoundedCornerShape(15.dp)
    Row(Modifier.fillMaxWidth().heightIn(min = 54.dp).clip(shape)
        .background(colors.surfaceVariant).clickable(enabled = enabled, role = Role.Button, onClick = select)
        .padding(horizontal = 11.dp, vertical = 7.dp),
        horizontalArrangement = Arrangement.spacedBy(10.dp), verticalAlignment = Alignment.CenterVertically) {
        WorkspaceIcon(glyph, colors.primary)
        Column(Modifier.weight(1f)) {
            Text(title, fontWeight = FontWeight.SemiBold, maxLines = 1, overflow = TextOverflow.Ellipsis)
            Text(subtitle, style = MaterialTheme.typography.bodySmall, color = colors.onSurfaceVariant,
                maxLines = 2, overflow = TextOverflow.Ellipsis)
        }
        WorkspaceIcon(WorkspaceGlyph.Chevron, colors.onSurfaceVariant)
    }
}

@Composable
private fun ConnectionPopup(model: WorkspaceModel, close: () -> Unit, saved: () -> Unit) {
    val scope = rememberCoroutineScope()
    var address by remember { mutableStateOf(model.address) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    Popup("连接设置", close, locked = busy, footer = {
        Action(if (busy) "正在验证…" else "验证并保存", primary = true,
            enabled = !busy && address.isNotBlank() && address.trim() != model.address) {
            scope.launch {
                busy = true
                error = null
                try {
                    val previous = model.address
                    model.address = model.api.configure(address)
                    if (previous != model.address) model.signedOut()
                    saved()
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (failure: Exception) {
                    error = failure.displayMessage()
                } finally {
                    busy = false
                }
            }
        }
    }) {
        ErrorBanner(error)
        Input("服务端地址", address, { address = it }, KeyboardType.Uri, enabled = !busy)
        Text("请输入完整地址。切换到其他服务端后，请重新登录。", color = MaterialTheme.colorScheme.onSurfaceVariant)
    }
}

@Composable
private fun TabItem(tab: Tab, selected: Boolean, modifier: Modifier, wide: Boolean = false, click: () -> Unit) {
    val colors = MaterialTheme.colorScheme
    val shape = RoundedCornerShape(17.dp)
    val foreground = if (selected) colors.onPrimaryContainer else colors.onSurfaceVariant
    val item = modifier.heightIn(min = 50.dp).clip(shape)
        .background(if (selected) colors.primaryContainer else Color.Transparent)
        .selectable(selected, role = Role.Tab, onClick = click)
    if (wide) {
        Row(item.padding(horizontal = 11.dp), verticalAlignment = Alignment.CenterVertically,
            horizontalArrangement = Arrangement.spacedBy(9.dp)) {
            WorkspaceIcon(tab.glyph, foreground)
            Text(tab.label, color = foreground, fontWeight = FontWeight.SemiBold)
        }
    } else {
        Column(item.padding(horizontal = 1.dp, vertical = 4.dp), horizontalAlignment = Alignment.CenterHorizontally,
            verticalArrangement = Arrangement.Center) {
            WorkspaceIcon(tab.glyph, foreground)
            Text(tab.label, color = foreground, style = MaterialTheme.typography.labelSmall, maxLines = 1, overflow = TextOverflow.Ellipsis)
        }
    }
}

@Composable
private fun PostingActions(open: (String) -> Unit) {
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Action("新建入库", primary = true, modifier = Modifier.weight(1f)) { open("receipt") }
        Action("新建出库", modifier = Modifier.weight(1f)) { open("shipment") }
    }
}

@Composable
private fun Overview(api: SwiftApi, warehouse: String, revision: Int, expired: (Throwable) -> Unit) {
    var data by remember { mutableStateOf<JSONObject?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var reload by remember { mutableStateOf(0) }
    LaunchedEffect(warehouse, revision, reload) {
        error = null
        data = null
        try {
            data = api.summary(warehouse)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            expired(failure)
            error = failure.displayMessage()
        }
    }
    Card {
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Text("库存概况", Modifier.weight(1f), fontWeight = FontWeight.Bold)
            Action("刷新") { reload++ }
        }
        ErrorBanner(error)
        if (data == null && error == null) Text("正在加载…")
        data?.let { result ->
            listOf("products" to "商品 SKU", "warehouses" to "仓库", "stocked" to "有库存记录", "today" to "今日过账")
                .chunked(2).forEach { group ->
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        group.forEach { (key, label) ->
                            Surface(Modifier.weight(1f), shape = RoundedCornerShape(11.dp), color = MaterialTheme.colorScheme.surfaceVariant) {
                                Column(Modifier.padding(11.dp)) {
                                    Text(label, color = MaterialTheme.colorScheme.onSurfaceVariant)
                                    Text(result.optInt(key).toString(), style = MaterialTheme.typography.headlineSmall, fontWeight = FontWeight.Bold)
                                }
                            }
                        }
                    }
                }
        }
    }
}

@Composable
private fun Records(
    api: SwiftApi, path: String, warehouse: String, revision: Int, expired: (Throwable) -> Unit,
    compact: Boolean = false, editableSuppliers: Boolean = false, initialSupplier: Choice? = null, finance: Boolean = false,
    ship: ((List<JSONObject>) -> Unit)? = null, settle: ((JSONObject) -> Unit)? = null, open: (JSONObject) -> Unit,
) {
    var search by remember(path, warehouse) { mutableStateOf("") }
    var cursors by remember(path, warehouse) { mutableStateOf(listOf("")) }
    var records by remember(path, warehouse) { mutableStateOf<Listing?>(null) }
    var problem by remember { mutableStateOf<String?>(null) }
    var reload by remember { mutableStateOf(0) }
    var from by remember(path, warehouse) { mutableStateOf("") }
    var to by remember(path, warehouse) { mutableStateOf("") }
    var type by remember(path, warehouse) { mutableStateOf(if (finance) "receipt" else "") }
    var supplier by remember(path, warehouse) { mutableStateOf(initialSupplier) }
    var sku by remember(path, warehouse) { mutableStateOf<Choice?>(null) }
    var chooseSku by remember { mutableStateOf(false) }
    var selected by remember { mutableStateOf(setOf<String>()) }
    var selecting by remember { mutableStateOf(false) }
    var selectionProblem by remember { mutableStateOf<String?>(null) }
    val scope = rememberCoroutineScope()
    fun startShipment(items: List<JSONObject>) {
        selectionProblem = when {
            items.isEmpty() -> "没有可用的库存批次"
            items.map { it.getString("warehouseId") }.distinct().size != 1 -> "请选择同一仓库的批次"
            else -> { ship?.invoke(items); null }
        }
    }
    var chooseSupplier by remember { mutableStateOf(false) }
    var unpaid by remember(path, warehouse) { mutableStateOf(finance || initialSupplier != null) }
    var filtersOpen by remember(path) { mutableStateOf(finance) }
    LaunchedEffect(path, warehouse, search, cursors, revision, reload, compact, from, to, type, supplier, sku, unpaid) {
        selected = emptySet()
        selectionProblem = null
        records = null
        problem = null
        delay(150)
        try {
            records = api.list(path, search, cursors.last(), warehouse, limit = if (compact) 5 else 25,
                filters = mapOf("from" to from, "to" to to, "type" to type,
                    "supplierId" to supplier?.id.orEmpty(), "skuId" to sku?.id.orEmpty(), "withSupplier" to if (finance) "true" else "", "outstanding" to if (unpaid) "true" else ""))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            expired(error)
            problem = error.displayMessage()
        }
    }
    if (!compact || records?.items.isNullOrEmpty()) Card {
        if (!compact) Input("搜索", search, { search = it; cursors = listOf("") },
            scanLimit = if (path == "/products" || path == "/inventory") 240 else null)
        if (!compact && path in setOf("/documents", "/suppliers", "/inventory")) {
            Action(if (filtersOpen) "收起筛选" else "筛选") { filtersOpen = !filtersOpen }
        }
        if (filtersOpen) {
            if (path != "/inventory") Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                DateField("开始", from) { from = it; cursors = listOf("") }
                DateField("结束", to) { to = it; cursors = listOf("") }
            }
            if (path == "/inventory") {
                Action(sku?.label ?: "全部商品") { chooseSku = true }
                Action(supplier?.label ?: "全部供应商") { chooseSupplier = true }
            }
            if (path == "/documents") {
                Action(supplier?.label ?: "全部供应商") { chooseSupplier = true }
                if (!finance) Row(horizontalArrangement = Arrangement.spacedBy(4.dp)) {
                    (mapOf("" to "全部") + types).forEach { (value, label) ->
                        Action(label, primary = type == value) { type = value; cursors = listOf("") }
                    }
                }
                GlassToggle("仅待付款", checked = unpaid) { unpaid = it; cursors = listOf("") }
            }
            Action("清除筛选") { search = ""; from = ""; to = ""; type = if (finance) "receipt" else ""; supplier = null; sku = null; unpaid = false; cursors = listOf("") }
        }
        if (problem != null) {
            ErrorBanner(problem)
            Action("重试") { reload++ }
        } else if (records == null) Text("正在加载…")
        else if (records?.items.isNullOrEmpty()) Text("暂无记录")
    }
    if (ship != null) {
        ErrorBanner(selectionProblem)
        Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            Action("出库所选（${selected.size}）", primary = true, enabled = selected.isNotEmpty()) {
                startShipment(records?.items.orEmpty().filter { it.getString("id") in selected })
            }
            Action("按筛选结果出库", enabled = !selecting && !records?.items.isNullOrEmpty()) {
                scope.launch {
                    selecting = true
                    try {
                        val result = api.list(path, search, warehouse = warehouse, limit = 50,
                            filters = mapOf("skuId" to sku?.id.orEmpty(), "supplierId" to supplier?.id.orEmpty()))
                        if (result.next.isNotEmpty()) selectionProblem = "单据最多 50 个批次，请缩小筛选范围"
                        else startShipment(result.items)
                    } catch (failure: Exception) {
                        if (failure is CancellationException) throw failure
                        expired(failure)
                        selectionProblem = failure.displayMessage()
                    } finally { selecting = false }
                }
            }
        }
    }
    if (chooseSku) Popup("选择商品", { chooseSku = false }) {
        ChoiceList(api, "/products", "", expired) { sku = it; cursors = listOf(""); chooseSku = false }
    }
    if (chooseSupplier) Popup("选择供应商", { chooseSupplier = false }) {
        ChoiceList(api, "/suppliers", warehouse, expired) { supplier = it; cursors = listOf(""); chooseSupplier = false }
    }
    records?.items?.forEach { row ->
        Card(if (path in setOf("/documents", "/products") || path in setOf("/suppliers", "/warehouses") && editableSuppliers)
            Modifier.clickable(role = Role.Button) { open(row) } else Modifier) {
            when (path) {
                "/documents" -> {
                    Text("${row.optString("number")} · ${types[row.optString("type")]}", fontWeight = FontWeight.Bold)
                    val lines = row.objects("lines")
                    Text(lines.firstOrNull()?.optString("name").orEmpty() + if (lines.size > 1) " · 共 ${lines.size} 项" else "")
                    Text("${row.optString("warehouse")}  ${row.optString("businessDate")}", color = MaterialTheme.colorScheme.onSurfaceVariant)
                    row.showPresent("supplier" to "供应商", "amount" to "金额（CNY）")
                    if (finance) row.showPresent("paid" to "已付", "outstanding" to "未付")
                }
                "/inventory" -> {
                    Text(row.optString("name"), fontWeight = FontWeight.Bold)
                    Text("${row.optString("code")} · ${row.optString("warehouse")}")
                    Text("实存 ${row.optString("quantity")} ${row.optString("unit")}", color = MaterialTheme.colorScheme.onPrimaryContainer)
                    row.showPresent("receiptNumber" to "入库批次", "supplier" to "供应商")
                    row.showPresent("serial" to row.optString("serialLabel"))
                    if (ship != null && row.optString("serial").isNotEmpty()) {
                        val related = records?.items.orEmpty().filter {
                            it.optString("skuId") == row.optString("skuId") && it.optString("warehouseId") == row.optString("warehouseId")
                        }
                        if (related.size > 1) Action("选同商品（${related.size}）") { selected = selected + related.map { it.getString("id") } }
                    }
                    Text(if (row.optBoolean("priced")) "库存金额 ${row.optString("stockValue")} CNY" else "待补价格")
                    Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                        if (ship != null) {
                            val id = row.getString("id")
                            GlassToggle("选择批次", checked = id in selected, modifier = Modifier.weight(1f)) {
                                selected = if (it) selected + id else selected - id
                            }
                            Action("出库") { startShipment(listOf(row)) }
                        }
                        Action("查看入库单") { open(row) }
                    }
                }
                "/suppliers" -> {
                    Text(row.optString("name"), fontWeight = FontWeight.Bold)
                    row.showPresent("code" to "编码", "contact" to "联系人", "phone" to "电话", "note" to "备注", "outstanding" to "当前未付（CNY）")
                    row.customFields().forEach { Text("${it.name} · ${it.displayValue}") }
                    if ((row.optString("outstanding").toBigDecimalOrNull()?.signum() ?: 0) > 0) Action("查看待付款") { settle?.invoke(row) }
                }
                else -> {
                    Text(row.optString("name"), fontWeight = FontWeight.Bold)
                    row.showPresent("specification" to "规格", "address" to "地址", "barcode" to "商品条码")
                    Text(listOf(row.optString("code"), row.optString("unit"))
                        .filter(String::isNotEmpty).joinToString(" · "))
                    row.customFields().forEach { Text("${it.name} · ${it.displayValue}") }
                }
            }
        }
    }
    if (!compact && (cursors.size > 1 || records?.next?.isNotEmpty() == true)) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Action("上一页", enabled = cursors.size > 1 && records != null) { cursors = cursors.dropLast(1) }
            Action("下一页", enabled = records?.next?.isNotEmpty() == true) { records?.next?.let { cursors += it } }
        }
    }
}

internal fun JSONObject.choice() = Choice(getString("id"), optString("name"), this)

internal fun JSONObject.catalogName(): String =
    optString("specification").let { if (it.isEmpty()) getString("name") else "${getString("name")}（$it）" }

@Composable
internal fun Popup(
    title: String, close: () -> Unit, locked: Boolean = false, width: Int = 480,
    footer: (@Composable ColumnScope.() -> Unit)? = null,
    back: Pair<String, () -> Unit>? = null,
    content: @Composable ColumnScope.() -> Unit,
) {
    Dialog(onDismissRequest = {},
        properties = DialogProperties(usePlatformDefaultWidth = false, dismissOnBackPress = false, dismissOnClickOutside = false)) {
        Surface(Modifier.padding(horizontal = 12.dp, vertical = 16.dp).widthIn(max = width.dp).fillMaxWidth().imePadding().appear(Unit, dialog = true),
            shape = RoundedCornerShape(26.dp), color = MaterialTheme.colorScheme.surface,
            border = androidx.compose.foundation.BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant)) {
            Column(Modifier.padding(16.dp), verticalArrangement = Arrangement.spacedBy(11.dp)) {
                Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    if (back != null) {
                        IconButton(onClick = back.second, enabled = !locked, modifier = Modifier.semantics { contentDescription = back.first }) {
                            Box(Modifier.rotate(180f)) { WorkspaceIcon(WorkspaceGlyph.Chevron, MaterialTheme.colorScheme.onSurface) }
                        }
                    }
                    Text(title, Modifier.weight(1f).semantics { heading() }, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold)
                    Action("关闭", enabled = !locked, onClick = close)
                }
                Column(Modifier.weight(1f, fill = false).fillMaxWidth().verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(11.dp), content = content)
                footer?.invoke(this)
            }
        }
    }
}

@Composable
internal fun ChoiceList(
    api: SwiftApi, path: String, warehouse: String, expired: (Throwable) -> Unit,
    barcode: String = "", chooseGroup: ((List<JSONObject>) -> Unit)? = null, choose: (Choice) -> Unit,
) {
    var query by remember { mutableStateOf("") }
    var cursor by remember { mutableStateOf("") }
    var page by remember { mutableStateOf<Listing?>(null) }
    var problem by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(path, warehouse, query, cursor, barcode) {
        page = null
        problem = null
        delay(150)
        try {
            page = api.list(path, query, cursor, warehouse, filters = mapOf("barcode" to barcode))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            expired(error)
            problem = error.displayMessage()
        }
    }
    Input(when (path) { "/products" -> "搜索名称、SKU 或条码"; "/suppliers" -> "搜索名称、联系人或电话"; "/inventory" -> "搜索商品、供应商或入库单号"; else -> "搜索仓库名称或地址" }, query, { query = it; cursor = "" })
    ErrorBanner(problem)
    when {
        page == null && problem == null -> Text("正在加载…")
        page?.items?.isEmpty() == true -> Text("暂无选项")
    }
    if (chooseGroup != null) {
        page?.items.orEmpty().filter { it.optString("serial").isNotEmpty() }
            .groupBy { it.getString("warehouseId") to it.getString("skuId") }.values.filter { it.size > 1 }.forEach { group ->
                val first = group.first()
                Action("添加本页 ${first.getString("name")} · ${first.getString("warehouse")} · ${group.size} 件") { chooseGroup(group) }
            }
    }
    page?.items?.forEach { item ->
        val row = item.choice()
        val secondary = when (path) {
            "/products" -> listOf(item.optString("specification"), item.optString("barcode").ifEmpty { item.optString("productBarcode") }, item.optString("unit"))
            "/suppliers" -> listOf(item.optString("contact"), item.optString("phone"))
            "/inventory" -> listOf(item.optString("specification"), item.optString("serial").ifEmpty { item.optString("receiptNumber") },
                "可用 ${item.optString("quantity")} ${item.optString("unit")}")
            else -> listOf(item.optString("address"))
        }.filter(String::isNotEmpty).joinToString("　")
        androidx.compose.material3.TextButton(onClick = { choose(row) }, modifier = Modifier.fillMaxWidth().widthIn(max = 480.dp)) {
            Column(Modifier.fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(2.dp)) {
                Text(row.label, fontWeight = FontWeight.Bold)
                if (secondary.isNotEmpty()) Text(secondary, style = MaterialTheme.typography.bodySmall,
                    color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
            }
        }
    }
    if (cursor.isNotEmpty() || page?.next?.isNotEmpty() == true) {
        Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            Action("首页", enabled = cursor.isNotEmpty()) { cursor = "" }
            Action("下一页", enabled = page?.next?.isNotEmpty() == true) { cursor = page?.next.orEmpty() }
        }
    }
}

@Composable
private fun DocumentPopup(
    api: SwiftApi, id: String, session: Session, close: () -> Unit, jump: (String) -> Unit,
    expired: (Throwable) -> Unit, finance: Boolean, reverse: (JSONObject) -> Unit,
) {
    var document by remember(id) { mutableStateOf<JSONObject?>(null) }
    var error by remember(id) { mutableStateOf<String?>(null) }
    val coroutine = rememberCoroutineScope()
    var printBusy by remember(id) { mutableStateOf(false) }
    var preview by remember(id) { mutableStateOf<JSONObject?>(null) }
    var refresh by remember(id) { mutableStateOf(0) }
    var paper by remember { mutableStateOf("continuous") }
    var prices by remember { mutableStateOf(true) }
    var fields by remember { mutableStateOf(true) }
    var signature by remember { mutableStateOf(true) }
    var edit by remember(id) { mutableStateOf(false) }
    var paying by remember(id) { mutableStateOf(false) }
    var saving by remember(id) { mutableStateOf(false) }
    LaunchedEffect(id, refresh) {
        try {
            document = api.document(id)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            expired(failure)
            error = failure.displayMessage()
        }
    }
    val printable = preview
    if (printable != null) {
        PrintPreview(printable, paper) { preview = null }
        return
    }
    Popup(document?.optString("number") ?: "库存单据", close, locked = printBusy || saving || paying, width = 860) {
        ErrorBanner(error)
        if (document == null && error == null) Text("正在加载…")
        document?.let { row ->
            val reversing = row.optString("reversesId")
            val reversed = row.optString("reversedById")
            Card {
                Text("${types[row.optString("type")]} · ${if (reversed.isNotEmpty()) "已冲销" else "已过账"}", fontWeight = FontWeight.Bold)
                Text("${row.optString("businessDate")} · ${row.optString("warehouse")} · 经办 ${row.optString("actor")}")
                row.showPresent("supplier" to "供应商", "dueDate" to "付款到期日", "amount" to "单据金额（CNY）", "note" to "备注")
            }
            if (edit) {
                DocumentAmendment(api, row, expired, close = { edit = false }, lock = { saving = it }) {
                    edit = false
                    refresh++
                }
            } else {
                if (finance && row.optString("type") == "receipt" && row.optString("supplierId").isNotEmpty()) Card {
                    PaymentView(api, row, session.isAdmin, refresh, expired, lock = { paying = it }) { refresh++ }
                }
                row.objects("lines").forEach { line -> Card {
                    Text("${line.optString("name")} · ${line.optString("code")}", fontWeight = FontWeight.Bold)
                    Text("${line.optString("quantity")} ${line.optString("unit")} · 单价 ${line.optString("unitPrice").ifBlank { "待补" }}")
                    line.showPresent("serial" to line.optString("serialLabel"), "amount" to "金额（CNY）", "balanceAfter" to "过账后批次余量", "sourceSupplier" to "来源供应商")
                    line.customFields().filter { it.value.isNotEmpty() }.forEach { Text("${it.name} · ${it.displayValue}") }
                    val source = line.optString("sourceDocumentId")
                    if (source.isNotBlank()) Action("查看来源 ${line.optString("sourceNumber")}") { jump(source) }
                } }
                row.objects("relatedShipments").forEach {
                    Action("${it.optString("number")} · 关联出库${if (it.optBoolean("reversed")) "（已冲销）" else ""}") { jump(it.getString("id")) }
                }
                if (reversing.isNotEmpty()) Action("查看原单") { jump(reversing) }
                if (reversed.isNotEmpty()) Action("查看冲销单") { jump(reversed) }
                if (session.canPost && reversing.isEmpty() && reversed.isEmpty()) {
                    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Action("更正资料 / 价格", enabled = !paying) { edit = true }
                        Action("冲销", enabled = !paying) { reverse(row) }
                    }
                }
                row.objects("amendments").forEach {
                    Text("版本 ${it.optInt("version")} · ${it.optString("actor")} · ${it.optString("reason")}")
                }
                Card {
                    Text("打印设置", fontWeight = FontWeight.Bold)
                    MenuField("纸张", paper, mapOf("continuous" to "241 × 93 mm 连续纸", "a4" to "A4")) { paper = it }
                    GlassToggle("显示价格", prices) { prices = it }
                    GlassToggle("显示自定义字段", fields) { fields = it }
                    GlassToggle("显示签字栏", signature) { signature = it }
                }
                Action("预览打印", enabled = !printBusy) {
                    coroutine.launch {
                        printBusy = true
                        error = null
                        try {
                            preview = api.printDocument(id, paper, prices, fields, signature)
                        } catch (cancelled: CancellationException) {
                            throw cancelled
                        } catch (failure: Exception) {
                            expired(failure)
                            error = failure.displayMessage()
                        } finally { printBusy = false }
                    }
                }
            }
        }
    }
}

@Composable
internal fun JSONObject.showPresent(vararg fields: Pair<String, String>) {
    fields.forEach { (key, label) ->
        optString(key).takeIf(String::isNotBlank)?.let { Text("$label · $it") }
    }
}

@Composable
internal fun DateField(label: String, value: String, enabled: Boolean = true, change: (String) -> Unit) {
    val selected = remember(value) { runCatching { LocalDate.parse(value) }.getOrNull() }
    var open by remember { mutableStateOf(false) }
    Action(if (value.isEmpty()) label else "$label $value", enabled = enabled) { open = true }
    if (open) {
        var month by remember { mutableStateOf(YearMonth.from(selected ?: LocalDate.now())) }
        Popup(label, close = { open = false }) {
            Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.SpaceBetween) {
                Action("上月") { month = month.minusMonths(1) }
                Text("${month.year}年${month.monthValue}月", fontWeight = FontWeight.Bold)
                Action("下月") { month = month.plusMonths(1) }
            }
            Row(Modifier.fillMaxWidth()) {
                listOf("一", "二", "三", "四", "五", "六", "日").forEach {
                    Box(Modifier.weight(1f), contentAlignment = Alignment.Center) { Text(it, color = MaterialTheme.colorScheme.onSurfaceVariant) }
                }
            }
            val first = month.atDay(1).dayOfWeek.value - 1
            val weeks = (first + month.lengthOfMonth() + 6) / 7
            repeat(weeks) { week ->
                Row(Modifier.fillMaxWidth().selectableGroup()) {
                    repeat(7) { column ->
                        val day = 7 * week + column - first + 1
                        val date = if (day in 1..month.lengthOfMonth()) month.atDay(day) else null
                        val colors = MaterialTheme.colorScheme
                        val isSelected = date != null && date == selected
                        val cell = Modifier.weight(1f).heightIn(min = 46.dp)
                        if (date == null) {
                            Spacer(cell)
                        } else {
                            Box(cell.clip(RoundedCornerShape(14.dp))
                                .background(if (isSelected) colors.primaryContainer else Color.Transparent)
                                .semantics { contentDescription = date.toString() }
                                .selectable(isSelected, role = Role.Button) { change(date.toString()); open = false },
                                contentAlignment = Alignment.Center) {
                                Text(day.toString(), color = if (isSelected) colors.onPrimaryContainer else colors.onSurface)
                            }
                        }
                    }
                }
            }
            if (selected != null) Action("清除日期") { change(""); open = false }
        }
    }
}

@Composable
private fun BusinessClock(api: SwiftApi, timezone: String) {
    val zone = remember(timezone) { ZoneId.of(timezone) }
    val format = remember { DateTimeFormatter.ofPattern("yyyy年MM月dd日 HH:mm:ss") }
    var time by remember(zone) { mutableStateOf("同步服务器时间…") }
    LaunchedEffect(api, zone) {
        var serverStart: Instant? = null
        var elapsedAtSync = 0L
        while (true) {
            val elapsed = android.os.SystemClock.elapsedRealtime()
            if (serverStart == null || elapsed - elapsedAtSync >= 60_000L) {
                try {
                    serverStart = Instant.parse(api.clock().getString("serverTime"))
                    elapsedAtSync = android.os.SystemClock.elapsedRealtime()
                } catch (failure: Exception) { if (failure is CancellationException) throw failure }
            }
            serverStart?.let { time = it.plusMillis(android.os.SystemClock.elapsedRealtime() - elapsedAtSync).atZone(zone).format(format) }
            delay(1000)
        }
    }
    Text(time, color = MaterialTheme.colorScheme.onSurfaceVariant,
        style = MaterialTheme.typography.labelSmall.copy(fontFeatureSettings = "tnum"))
}

@Composable
private fun StatementPopup(api: SwiftApi, warehouse: String, initial: Choice?, expired: (Throwable) -> Unit,
                           pay: ((SettlementScope) -> Unit)?, close: () -> Unit) {
    val scope = rememberCoroutineScope()
    var supplier by remember { mutableStateOf(initial) }
    var choosing by remember { mutableStateOf(false) }
    var today by remember { mutableStateOf("") }
    var from by remember { mutableStateOf("") }
    var to by remember { mutableStateOf("") }
    var paper by remember { mutableStateOf("continuous") }
    var preview by remember { mutableStateOf<JSONObject?>(null) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(Unit) {
        try {
            today = api.clock().getString("today")
            if (from.isEmpty()) from = today
            if (to.isEmpty()) to = today
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            expired(failure)
            error = failure.displayMessage()
        }
    }
    val document = preview
    if (document != null) PrintPreview(document, paper, "修改范围", settle = pay?.let { callback ->
        { callback(SettlementScope(supplier, from, to)) }
    }) { preview = null }
    else Popup(if (choosing) "选择供应商" else "制单 · 供应商入库汇总", { if (choosing) choosing = false else close() },
        locked = busy, width = 530) {
        ErrorBanner(error)
        if (choosing) ChoiceList(api, "/suppliers", warehouse, expired) { supplier = it; choosing = false }
        else {
            Action(supplier?.label ?: "选择供应商", enabled = !busy) { choosing = true }
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                DateField("开始日期", from, !busy) { from = it }
                DateField("结束日期", to, !busy) { to = it }
            }
            MenuField("纸张", paper, mapOf("continuous" to "241 × 93 mm 连续纸", "a4" to "A4"), !busy) { paper = it }
            Action(if (busy) "生成中…" else "生成预览", primary = true, enabled = !busy && supplier != null && from.isNotBlank() && to.isNotBlank()) {
                val chosen = supplier ?: return@Action
                scope.launch {
                    busy = true
                    error = null
                    try {
                        preview = api.receiptStatement(warehouse, chosen.id, from, to, paper)
                    } catch (cancelled: CancellationException) {
                        throw cancelled
                    } catch (failure: Exception) {
                        expired(failure)
                        error = failure.displayMessage()
                    } finally { busy = false }
                }
            }
        }
    }
}

@Composable
private fun PrintPreview(document: JSONObject, paper: String, closeLabel: String = "返回单据", settle: (() -> Unit)? = null, close: () -> Unit) {
    val title = document.getString("title")
    val context = LocalContext.current
    var ready by remember(document) { mutableStateOf<WebView?>(null) }
    val height = (LocalConfiguration.current.screenHeightDp * .58f).dp.coerceAtLeast(140.dp)
    Popup("预览 · $title", close, width = 900, footer = {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Action(closeLabel, onClick = close)
            if (settle != null) Action("去结算", onClick = settle)
            Action("打印", primary = true, enabled = ready != null) {
                val view = ready ?: return@Action
                val manager = context.getSystemService(Context.PRINT_SERVICE) as PrintManager
                val media = if (paper == "a4") PrintAttributes.MediaSize.ISO_A4 else
                    PrintAttributes.MediaSize("continuous-241x93", "241 × 93 mm 连续纸", 9488, 3661)
                manager.print(title, view.createPrintDocumentAdapter(title), PrintAttributes.Builder().setMediaSize(media).build())
            }
        }
    }) {
        AndroidView(
            modifier = Modifier.fillMaxWidth().height(height),
            factory = { owner ->
                WebView(owner).apply {
                    webViewClient = object : WebViewClient() {
                        override fun onPageFinished(view: WebView, url: String) { ready = view }
                    }
                    loadDataWithBaseURL(null, document.getString("html"), "text/html", "UTF-8", null)
                }
            },
            onRelease = { it.destroy() },
        )
    }
}

@Composable
private fun FinanceView(api: SwiftApi, warehouse: String, revision: Int, expired: (Throwable) -> Unit) {
    var from by remember { mutableStateOf("") }
    var to by remember { mutableStateOf("") }
    var filter by remember { mutableStateOf("" to "") }
    var reload by remember { mutableStateOf(0) }
    var report by remember { mutableStateOf<JSONObject?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(warehouse, revision, filter, reload) {
        error = null
        report = null
        try {
            report = api.finance(warehouse, filter.first, filter.second)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            expired(failure)
            error = failure.displayMessage()
        }
    }
    val amounts = arrayOf("receipts" to "入库金额", "shipments" to "出库金额", "shipmentCost" to "已计价出库成本",
        "grossProfit" to "销售毛利", "payments" to "供应商净付款")
    Card {
        Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            DateField("开始", from) { from = it }
            DateField("结束", to) { to = it }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
            Action("查询") { filter = from to to; reload++ }
            Action("今天") { from = ""; to = ""; filter = "" to ""; reload++ }
        }
        ErrorBanner(error)
        if (report == null && error == null) Text("正在加载…")
        report?.let {
            Text("${it.optString("from")} 至 ${it.optString("to")} · CNY", fontWeight = FontWeight.Bold)
            Text("组织时区 ${it.optString("timezone")}")
            it.showPresent("stockValue" to "当前已计价库存", "outstanding" to "当前供应商欠款", "unpricedBalances" to "未计价库存项")
            val totals = it.getJSONObject("totals")
            totals.showPresent(*amounts, "unpricedReceipts" to "未定价入库笔数", "incompleteShipments" to "金额或成本不全的出库笔数")
            if (totals.optString("grossProfit").isEmpty()) Text("销售毛利 · 成本或售价缺失")
        }
    }
    val days = report?.optJSONArray("days")?.elements().orEmpty()
    if (days.size > 1) days.forEach { day ->
        Card {
            Text(day.optString("date"), fontWeight = FontWeight.Bold)
            day.showPresent(*amounts)
            if (day.optString("grossProfit").isEmpty()) Text("销售毛利 · 成本或售价缺失")
        }
    }
}

@Composable
private fun PaymentView(
    api: SwiftApi, document: JSONObject, admin: Boolean, revision: Int,
    expired: (Throwable) -> Unit, lock: (Boolean) -> Unit, changed: () -> Unit,
) {
    val scope = rememberCoroutineScope()
    val path = "/documents/${document.getString("id")}/payments"
    val outstanding = document.optString("outstanding")
    val pending = remember(path) { PendingWrite() }
    var page by remember(path) { mutableStateOf<Listing?>(null) }
    var cursor by remember(path) { mutableStateOf("") }
    var edit by remember(path) { mutableStateOf("") }
    var amount by remember(path) { mutableStateOf("") }
    var date by remember(path) { mutableStateOf("") }
    var reference by remember(path) { mutableStateOf("") }
    var method by remember(path) { mutableStateOf("bank") }
    var today by remember(path) { mutableStateOf("") }
    var note by remember(path) { mutableStateOf("") }
    var busy by remember(path) { mutableStateOf(false) }
    var error by remember(path) { mutableStateOf<String?>(null) }
    LaunchedEffect(path, revision, cursor) {
        try {
            page = api.list(path, cursor = cursor, limit = 10)
            today = api.clock().getString("today")
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            expired(failure)
            error = failure.displayMessage()
        }
    }
    Text("供应商结算", fontWeight = FontWeight.Bold)
    Text(when {
        document.optString("reversedById").isNotEmpty() -> "入库单已冲销"
        document.optString("amount").isBlank() -> "补齐入库商品价格后可登记付款"
        else -> "应付 ${document.optString("amount")} CNY · 已付 ${document.optString("paid")} CNY · 未付 $outstanding CNY"
    })
    ErrorBanner(error)
    page?.items?.forEach { row ->
        val reversed = row.optString("reversedById").isNotEmpty()
        Text("${row.optString("businessDate")} · ${row.optString("amount")} CNY · ${if (row.optString("reversesId").isNotBlank()) "付款冲销" else paymentMethods[row.optString("method")].orEmpty()} · ${row.optString("settlementNumber")} ${row.optString("receivingName")} ${row.optString("receivingTail").let { if (it.isNotEmpty()) "尾号 $it" else "" }} ${row.optString("reference")} ${row.optString("note")}")
        if (reversed) Text("已冲销")
        if (admin && edit.isEmpty() && !reversed && row.optString("reversesId").isEmpty()) {
            Action("冲销付款") { edit = row.getString("id"); note = ""; error = null }
        }
    }
    if (cursor.isNotEmpty()) Action("最新付款") { cursor = "" }
    page?.next?.takeIf { it.isNotEmpty() }?.let { next -> Action("更早付款") { cursor = next } }
    if (admin && edit.isEmpty() && (outstanding.toDoubleOrNull() ?: 0.0) > 0) {
        Action("登记付款") { edit = "new"; amount = outstanding; note = ""; date = today; reference = ""; method = "bank"; error = null }
    }
    if (edit.isNotEmpty()) {
        val newPayment = edit == "new"
        if (newPayment) {
            Input("付款金额（CNY）", amount, { amount = it }, KeyboardType.Decimal, enabled = !busy)
            MenuField("付款方式", method, paymentMethods, !busy) { method = it }
            Input("付款参考号（可选）", reference, { reference = it }, enabled = !busy)
            DateField("付款日期", date, !busy) { date = it }
        }
        Input(if (newPayment) "付款备注" else "付款冲销原因", note, { note = it }, enabled = !busy)
        Action(if (newPayment) "确认付款" else "确认冲销付款", primary = true, enabled = !busy) {
            val target = if (newPayment) path else "$path/$edit/reverse"
            val fields = if (newPayment) json("amount" to amount.trim().replace(',', '.'), "method" to method, "reference" to reference, "businessDate" to date, "note" to note)
                else json("note" to note)
            scope.launch {
                busy = true
                lock(true)
                error = null
                try {
                    api.write(target, fields, pending.key(target, fields))
                    edit = ""
                    cursor = ""
                    changed()
                } catch (cancelled: CancellationException) {
                    throw cancelled
                } catch (failure: Exception) {
                    expired(failure)
                    error = failure.displayMessage()
                } finally {
                    busy = false
                    lock(false)
                }
            }
        }
        Action("取消", enabled = !busy) { edit = "" }
    }
}
