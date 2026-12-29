package com.swifterp.android

import android.app.Application
import android.app.KeyguardManager
import android.content.pm.PackageManager
import android.net.ConnectivityManager
import android.net.Network
import android.os.Build
import androidx.activity.result.contract.ActivityResultContracts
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
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.heightIn
import androidx.compose.foundation.layout.imePadding
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.safeDrawingPadding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.drawWithContent
import androidx.compose.foundation.text.BasicTextField
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material3.Checkbox
import androidx.compose.material3.DrawerValue
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.IconButton
import androidx.compose.material3.ModalDrawerSheet
import androidx.compose.material3.ModalNavigationDrawer
import androidx.compose.material3.NavigationDrawerItem
import androidx.compose.material3.PermanentDrawerSheet
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.TextButton
import androidx.compose.material3.rememberDrawerState
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.rotate
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.layer.drawLayer
import androidx.compose.ui.graphics.rememberGraphicsLayer
import androidx.compose.ui.layout.onGloballyPositioned
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.layout.positionInRoot
import androidx.compose.ui.graphics.SolidColor
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.viewinterop.AndroidView
import androidx.compose.ui.semantics.Role
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.heading
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.unit.dp
import androidx.compose.ui.window.Dialog
import androidx.compose.ui.window.DialogProperties
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import kotlinx.coroutines.Job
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

    private val unlock = registerForActivityResult(ActivityResultContracts.StartActivityForResult()) { result ->
        if (result.resultCode == RESULT_OK) model.restore(offlineUnlocked = true)
    }
    private val localNetwork = registerForActivityResult(ActivityResultContracts.RequestPermission()) { granted ->
        if (granted) model.connectionChanged()
    }
    private val networks by lazy { getSystemService(ConnectivityManager::class.java) }
    private val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) { runOnUiThread { model.connectionChanged() } }
    }

    override fun onCreate(savedInstanceState: Bundle?) {
        super.onCreate(savedInstanceState)
        enableEdgeToEdge()
        model.openOffline = {
            val manager = getSystemService(KeyguardManager::class.java)
            @Suppress("DEPRECATION")
            val intent = manager.createConfirmDeviceCredentialIntent("解锁 SwiftERP", "使用设备锁屏凭据访问离线工作区")
            if (intent != null) unlock.launch(intent)
            else model.restoreIssue = "请先设置设备锁屏密码，再解锁离线工作区。"
        }
        model.enableNetwork = { localNetwork.launch("android.permission.ACCESS_LOCAL_NETWORK") }
        setContent { SwiftTheme { SwiftWorkspace(model) } }
        if (Build.VERSION.SDK_INT >= 37 && checkSelfPermission("android.permission.ACCESS_LOCAL_NETWORK") != PackageManager.PERMISSION_GRANTED &&
            !shouldShowRequestPermissionRationale("android.permission.ACCESS_LOCAL_NETWORK")) model.enableNetwork()
    }

    override fun onStart() {
        super.onStart()
        networks.registerDefaultNetworkCallback(callback)
        model.start()
    }

    override fun onStop() {
        networks.unregisterNetworkCallback(callback)
        model.stop()
        super.onStop()
    }
}

internal class WorkspaceModel(application: Application) : AndroidViewModel(application) {
    val api = SwiftApi.shared(application)
    val updates = AppUpdates(application)
    var address by mutableStateOf(api.address)
    var session by mutableStateOf<Session?>(null)
    var configuring by mutableStateOf(address.isEmpty())
    var restoreIssue by mutableStateOf("")
    var unlockRequired by mutableStateOf(false)
    var openOffline: () -> Unit = {}
    var enableNetwork: () -> Unit = {}
    private var polling: Job? = null
    private var updating: Job? = null

    fun accept(response: JSONObject) {
        session = api.acceptSession(response)
        connectionChanged()
    }

    fun signedOut() {
        session = null
        configuring = address.isEmpty()
        unlockRequired = false
    }

    fun restore(offlineUnlocked: Boolean = false) {
        if (session != null || configuring || updating?.isActive == true) return
        updating = viewModelScope.launch {
            try {
                session = api.restore(offlineUnlocked)
                restoreIssue = ""
                unlockRequired = false
            } catch (failure: ApiFailure) {
                restoreIssue = failure.displayMessage()
                unlockRequired = failure.code == "offline_unlock"
            } catch (_: java.security.GeneralSecurityException) {
                restoreIssue = "设备凭据已失效，请重新登录。"
            }
        }
    }

    fun connectionChanged() {
        if (session == null) { restore(); return }
        if (updating?.isActive == true) return
        updating = viewModelScope.launch {
            try {
                val current = api.synchronize()
                if (current != null) session = current
                else if (api.requiresSignIn()) signedOut()
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (failure: Exception) {
                restoreIssue = failure.displayMessage()
            }
        }
    }

    fun start() {
        if (polling?.isActive == true) return
        polling = viewModelScope.launch {
            var interval = 15_000L
            while (true) {
                connectionChanged()
                delay(interval)
                interval = if (api.syncStatus.value.online) 15_000 else (interval * 2).coerceAtMost(120_000)
            }
        }
    }

    fun stop() { polling?.cancel() }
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
                model.accept(result)
            } catch (cancelled: CancellationException) { throw cancelled }
            catch (failure: Exception) { problem = failure.displayMessage() }
            finally { busy = false }
        }
    }
    val configuring = model.configuring
    BackHandler(configuring && model.address.isNotBlank() && !busy) { model.configuring = false }
    Column(Modifier.fillMaxSize().verticalScroll(rememberScrollState()).padding(horizontal = 24.dp, vertical = 28.dp),
        verticalArrangement = Arrangement.Center, horizontalAlignment = Alignment.CenterHorizontally) {
        Column(Modifier.widthIn(max = 440.dp).fillMaxWidth(), verticalArrangement = Arrangement.spacedBy(16.dp)) {
            Box(Modifier.padding(start = 4.dp)) { BrandTitle() }
            Card {
                Title(if (configuring) "连接服务端" else if (attempt != null) "两步验证" else "登录工作台")
                if (configuring) Text("输入管理员提供的服务端地址。", color = MaterialTheme.colorScheme.onSurfaceVariant)
                ErrorBanner(problem)
                if (configuring) {
                    Input("服务端地址", address, { address = it }, KeyboardType.Uri, enabled = !busy)
                } else if (attempt != null) {
                    FactorChooser(attempt!!.getJSONArray("methods").stringValues(), method, { method = it; code = "" }, code, { code = it }, !busy)
                } else {
                    Input("用户", username, { username = it }, enabled = !busy)
                    Input("密码", secret, { secret = it }, KeyboardType.Password, secret = true, enabled = !busy)
                }
                Action(if (busy) { if (configuring) "正在验证地址…" else "正在验证身份…" }
                    else if (configuring) "验证并保存" else if (attempt != null) "验证并登录" else "登录",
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
                                } else model.accept(result)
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
                if (!configuring && attempt == null && passkeys) {
                    Action("使用 Passkey", enabled = !busy, modifier = Modifier.fillMaxWidth(), leadingIcon = WorkspaceGlyph.Shield) {
                        signInWithPasskey(false)
                    }
                }
                if (!configuring && passkeys && (attempt == null || attempt!!.getJSONArray("methods").stringValues().contains("passkey"))) {
                    TextButton(onClick = { signInWithPasskey(true) }, enabled = !busy, modifier = Modifier.fillMaxWidth()) {
                        Text("在浏览器中使用 Passkey")
                    }
                }
                if (busy && authJob?.isActive == true) TextButton(onClick = { authJob?.cancel() }, modifier = Modifier.fillMaxWidth()) {
                    Text("取消验证")
                }
                if (attempt != null && !configuring) TextButton(onClick = { attempt = null; code = ""; problem = null },
                    enabled = !busy, modifier = Modifier.fillMaxWidth()) { Text("返回登录") }
            }
            if (model.restoreIssue.isNotBlank() && !configuring) Text(model.restoreIssue)
            if (model.unlockRequired && !busy) Action("解锁离线工作区", modifier = Modifier.fillMaxWidth()) { model.openOffline() }
            if (Build.VERSION.SDK_INT >= 37 && !busy && (configuring || model.restoreIssue.isNotBlank())) {
                Action("允许访问局域网", modifier = Modifier.fillMaxWidth()) { model.enableNetwork() }
            }
            if (model.address.isNotBlank() && attempt == null) {
                Surface(shape = RoundedCornerShape(16.dp), color = MaterialTheme.colorScheme.surface) {
                    SelectionRow(if (configuring) "返回登录" else "连接设置", model.address, WorkspaceGlyph.Server, enabled = !busy) {
                        model.configuring = !configuring
                    }
                }
            }
        }
    }
}

private enum class Preferences { Account, Connection, About }

private enum class Tab(val label: String, val path: String, val glyph: WorkspaceGlyph) {
    OVERVIEW("工作台", "", WorkspaceGlyph.Grid),
    INVENTORY("库存", "/inventory", WorkspaceGlyph.Stock),
    DOCUMENTS("单据", "/documents", WorkspaceGlyph.Document),
    FINANCE("财务", "", WorkspaceGlyph.Chart),
    CATALOG("档案", "/products", WorkspaceGlyph.Catalog),
}

private enum class Catalog(val label: String, val path: String, val kind: String, val create: String) {
    PRODUCTS("商品", "/products", "product", "新建商品"),
    SUPPLIERS("供应商", "/suppliers", "supplier", "新建供应商"),
    WAREHOUSES("仓库", "/warehouses", "warehouse", "新建仓库"),
}

internal data class Choice(val id: String, val label: String, val item: JSONObject)
internal data class ProductionEditor(val issueId: String = "", val number: String = "", val item: JSONObject? = null, val warehouse: Choice? = null)
internal data class Editor(val kind: String, val original: JSONObject? = null, val batch: List<JSONObject> = emptyList(),
    val offline: OfflineOrder? = null, val production: ProductionEditor? = null)
internal val itemKinds = mapOf("goods" to "普通商品", "material" to "原材料", "finished" to "成品")
internal fun JSONObject.isProduction() = optString("productionOutputSkuId").isNotBlank() || optString("productionIssueId").isNotBlank()
internal fun JSONObject.documentLabel() = when {
    optString("productionOutputSkuId").isNotBlank() || optString("purpose") == "production_issue" -> "生产领料"
    optString("productionIssueId").isNotBlank() || optString("purpose") == "production_output" -> "完工入库"
    else -> types[optString("type")].orEmpty()
}
internal val types = mapOf("receipt" to "入库", "shipment" to "出库", "reversal" to "冲销")

private data class DocumentTarget(val id: String, val payments: Boolean = false)

@Composable
private fun Workbench(model: WorkspaceModel, session: Session) {
    val sync by model.api.syncStatus.collectAsState()
    var syncOpen by remember { mutableStateOf(false) }
    val scope = rememberCoroutineScope()
    var tab by remember { mutableStateOf(Tab.OVERVIEW) }
    var filter by remember { mutableStateOf<Choice?>(null) }
    var selectWarehouse by remember { mutableStateOf(false) }
    var editor by remember { mutableStateOf<Editor?>(null) }
    var detail by remember { mutableStateOf<DocumentTarget?>(null) }
    var settlementScope by remember { mutableStateOf<SettlementScope?>(null) }
    var finance by remember { mutableStateOf(FinanceSelection(FinanceScreen.Report)) }
    val financeFilters = remember { mutableMapOf<FinanceScreen, FinanceSelection>() }
    var revision by remember { mutableStateOf(0) }
    var notice by remember { mutableStateOf("") }
    var preferences by remember { mutableStateOf<Preferences?>(null) }
    var logoutError by remember { mutableStateOf<String?>(null) }
    var signingOut by remember { mutableStateOf(false) }
    var catalog by remember { mutableStateOf(Catalog.PRODUCTS) }
    val drawer = rememberDrawerState(DrawerValue.Closed)
    var productDetails by remember { mutableStateOf<JSONObject?>(null) }
    val effectiveWarehouse = session.warehouseId.ifEmpty { filter?.id.orEmpty() }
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
    LaunchedEffect(sync.cursor) { if (sync.cursor.isNotEmpty()) revision++ }
    fun select(next: Tab) {
        tab = next
        notice = ""
    }
    fun openFinance(selection: FinanceSelection) {
        tab = Tab.FINANCE
        finance = selection
        notice = ""
    }
    fun selectFinance(screen: FinanceScreen) {
        if (screen != finance.screen) openFinance(financeFilters[screen] ?: FinanceSelection(screen))
    }
    val page: @Composable ColumnScope.() -> Unit = {
        if (tab != Tab.CATALOG) {
            Surface(shape = RoundedCornerShape(16.dp), color = MaterialTheme.colorScheme.surface) {
                SelectionRow("仓库范围", filter?.label ?: if (effectiveWarehouse.isBlank()) "全部仓库" else "指定仓库",
                    WorkspaceGlyph.Stock, enabled = session.warehouseId.isBlank()) { selectWarehouse = true }
            }
        }
        if (notice.isNotEmpty()) {
            Surface(color = MaterialTheme.colorScheme.primaryContainer, shape = RoundedCornerShape(11.dp)) {
                Text(notice, color = MaterialTheme.colorScheme.onPrimaryContainer, modifier = Modifier.fillMaxWidth().padding(10.dp))
            }
        }
        when (tab) {
            Tab.OVERVIEW -> {
                if (session.canPost) PostingActions { editor = it }
                WorkbenchOverview(model.api, effectiveWarehouse, revision, expired, ::openFinance,
                    inventory = { select(Tab.INVENTORY) }, documents = { select(Tab.DOCUMENTS) }) { detail = DocumentTarget(it) }
            }
            Tab.INVENTORY -> Records(model.api, "/inventory", effectiveWarehouse, revision, expired,
                newShipment = if (session.canPost) { { editor = Editor("shipment") } } else null,
                ship = if (session.canPost) { { items -> editor = Editor("shipment", batch = items) } } else null,
                openDocument = { detail = DocumentTarget(it) }) {}
            Tab.DOCUMENTS -> DocumentRegister(model.api, effectiveWarehouse, revision, expired,
                create = if (session.canPost) { { editor = it } } else null,
                open = { detail = DocumentTarget(it) })
            Tab.CATALOG -> {
                SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth()) {
                    Catalog.entries.forEachIndexed { index, next ->
                        SegmentedButton(
                            selected = catalog == next, onClick = { catalog = next },
                            shape = SegmentedButtonDefaults.itemShape(index, Catalog.entries.size),
                            icon = {},
                        ) { Text(next.label) }
                    }
                }
                if (session.isAdmin) {
                    Action(catalog.create, primary = true, modifier = Modifier.fillMaxWidth(), leadingIcon = WorkspaceGlyph.Plus) {
                        editor = Editor(catalog.kind)
                    }
                }
                if (catalog != Catalog.PRODUCTS) {
                    SelectionRow("仓库范围", filter?.label ?: if (effectiveWarehouse.isBlank()) "全部仓库" else "指定仓库", WorkspaceGlyph.Stock, enabled = session.warehouseId.isBlank()) {
                        selectWarehouse = true
                    }
                }
                key(catalog) {
                    Records(model.api, catalog.path, if (catalog == Catalog.PRODUCTS) "" else effectiveWarehouse, revision, expired,
                        editableSuppliers = session.isAdmin, settle = { row -> openFinance(FinanceSelection(FinanceScreen.Settlements, supplier = row.choice())) }) { row ->
                        if (session.isAdmin) editor = Editor(catalog.kind, row)
                        else if (catalog == Catalog.PRODUCTS) productDetails = row
                    }
                }
            }
            Tab.FINANCE -> key(finance, effectiveWarehouse) {
                val pay: ((SettlementScope) -> Unit)? = if (session.isAdmin) { { settlementScope = it } } else null
                FinanceWorkspace(model.api, effectiveWarehouse, revision, expired, finance, ::openFinance, pay,
                    rememberFilters = { financeFilters[it.screen] = it },
                    open = { id, settlement -> detail = DocumentTarget(id, settlement) })
            }
        }
    }
    when (preferences) {
        Preferences.About -> AboutPopup(model.updates) { preferences = null }
        Preferences.Account -> AccountPopup(model.api, { preferences = null }, { model.session = it }, expired)
        Preferences.Connection -> ConnectionPopup(model, close = { preferences = null }, saved = { preferences = null })
        null -> Unit
    }
    fun openSettings(destination: Preferences) {
        if (drawer.isOpen) scope.launch { drawer.close(); preferences = destination }
        else preferences = destination
    }
    val signOut: () -> Unit = {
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
    BoxWithConstraints(Modifier.fillMaxSize()) {
        val wide = maxWidth >= 720.dp
        val menu: @Composable () -> Unit = {
            WorkspaceMenu(session, model.address, model.updates.available?.version, tab, wide,
                wide || drawer.isOpen, model.api, signingOut, logoutError, ::select, ::openSettings, signOut)
        }
        val workspace: @Composable () -> Unit = {
            val backdrop = if (supportsGlassBackdrop()) rememberGraphicsLayer() else null
            var origin by remember { mutableStateOf(Offset.Zero) }
            var headerHeight by remember { mutableStateOf(70.dp) }
            var tabsHeight by remember { mutableStateOf(74.dp) }
            val density = LocalDensity.current
            val scroll = key(tab, finance.screen) { rememberScrollState() }
            val scrollLayer = if (backdrop != null) Modifier.drawWithContent {
                backdrop.record { this@drawWithContent.drawContent() }
                drawLayer(backdrop)
            } else Modifier
            Box(Modifier.fillMaxSize().background(MaterialTheme.colorScheme.background)
                .onGloballyPositioned { origin = it.positionInRoot() }) {
                Box(Modifier.fillMaxSize().then(scrollLayer).background(MaterialTheme.colorScheme.background),
                    contentAlignment = Alignment.TopCenter) {
                    Column(Modifier.widthIn(max = 820.dp).fillMaxWidth().verticalScroll(scroll)
                        .padding(start = 16.dp, end = 16.dp, top = headerHeight + 7.dp, bottom = if (wide) 16.dp else tabsHeight + 7.dp),
                        verticalArrangement = Arrangement.spacedBy(12.dp), content = page)
                }
                Box(Modifier.align(Alignment.TopCenter).widthIn(max = 820.dp).fillMaxWidth()
                    .onSizeChanged { headerHeight = with(density) { it.height.toDp() } }
                    .padding(horizontal = 12.dp, vertical = 7.dp)) {
                    Column(verticalArrangement = Arrangement.spacedBy(7.dp)) {
                        Row(Modifier.fillMaxWidth().glass(backdrop) { origin }.heightIn(min = 56.dp)
                            .padding(horizontal = 10.dp, vertical = 3.dp),
                            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            if (!wide) IconButton(onClick = { scope.launch { drawer.open() } },
                                modifier = Modifier.semantics { contentDescription = "打开工作区菜单" }) {
                                WorkspaceIcon(WorkspaceGlyph.Menu, MaterialTheme.colorScheme.onSurface)
                            }
                            if (model.updates.available != null) {
                                IconButton(onClick = { preferences = Preferences.About },
                                    modifier = Modifier.semantics { contentDescription = "查看应用更新" }) {
                                    Box {
                                        WorkspaceIcon(WorkspaceGlyph.Bell, MaterialTheme.colorScheme.primary)
                                        Box(Modifier.align(Alignment.TopEnd).size(8.dp).clip(RoundedCornerShape(50)).background(MaterialTheme.colorScheme.error))
                                    }
                                }
                            }
                            TextButton(onClick = { syncOpen = true }) {
                                Text(if (sync.orders.isNotEmpty()) "同步 ${sync.orders.size}" else if (sync.online) "同步" else "离线")
                            }
                            Column(Modifier.weight(1f).padding(start = if (wide) 8.dp else 0.dp)) {
                                Text(tab.label, Modifier.semantics { heading() }, style = MaterialTheme.typography.titleLarge,
                                    fontWeight = FontWeight.Bold)
                                Text(session.organization, style = MaterialTheme.typography.bodySmall,
                                    color = MaterialTheme.colorScheme.onSurfaceVariant, maxLines = 1, overflow = TextOverflow.Ellipsis)
                            }
                        }
                        if (tab == Tab.FINANCE) {
                            FinanceTabs(finance.screen, Modifier.fillMaxWidth().glass(backdrop) { origin }, ::selectFinance)
                        }
                    }
                }
                if (!wide) {
                    Box(Modifier.align(Alignment.BottomCenter).widthIn(max = 680.dp).fillMaxWidth()
                        .onSizeChanged { tabsHeight = with(density) { it.height.toDp() } }
                        .padding(horizontal = 12.dp, vertical = 7.dp)) {
                        FloatingTabs(tab, Modifier.fillMaxWidth().glass(backdrop) { origin }) { if (it != tab) select(it) }
                    }
                }
            }
        }
        if (wide) {
            Row(Modifier.fillMaxSize()) {
                PermanentDrawerSheet(Modifier.width(236.dp), drawerContainerColor = MaterialTheme.colorScheme.surface) { menu() }
                Box(Modifier.weight(1f)) { workspace() }
            }
        } else {
            ModalNavigationDrawer(
                drawerState = drawer, gesturesEnabled = drawer.isOpen && !signingOut,
                drawerContent = {
                    ModalDrawerSheet(drawer, modifier = Modifier.widthIn(max = 320.dp),
                        drawerContainerColor = MaterialTheme.colorScheme.surface) { menu() }
                },
                content = workspace,
            )
        }
    }

    if (syncOpen) Popup("数据同步", close = { syncOpen = false }) {
        Text(if (sync.time.isEmpty()) "尚未下载工作区" else "上次同步 ${sync.time}")
        if (sync.issue.isNotEmpty()) Text(sync.issue)
        Action("立即同步") { model.connectionChanged() }
        sync.orders.forEach { order ->
            val label = order.number.ifEmpty { types[order.draft.optString("type")].orEmpty() + "草稿" }
            val state = when (order.state) { "draft" -> "草稿"; "blocked", "review" -> "待处理"; "accepted" -> "已接收"; else -> "待同步" }
            Text("$label · $state", fontWeight = FontWeight.SemiBold)
            if (order.note.isNotEmpty()) Text(order.note)
            val product = order.draft.optJSONObject("output")?.optJSONObject("item")
            if (order.state in setOf("pending", "sending", "accepted") && order.draft.optString("type") == "shipment" &&
                order.draft.has("work") && product != null) {
                Action("登记完工") {
                    val selected = order.draft.optJSONObject("warehouse")?.let { Choice(it.getString("id"), it.getString("label"), it.getJSONObject("item")) }
                    editor = Editor("receipt", production = ProductionEditor(order.id, order.number, product, selected))
                    syncOpen = false
                }
            }
            if (order.state in setOf("draft", "blocked", "review")) {
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    Action("继续编辑") {
                        editor = Editor(order.draft.optString("type", order.payload.optString("type")), offline = order)
                        syncOpen = false
                    }
                    Action("移除本机记录") { scope.launch { model.api.deleteDraftAsync(order.id) } }
                }
            }
        }
    }

    if (selectWarehouse) {
        Popup("当前仓库", close = { selectWarehouse = false }) {
            if (session.warehouseId.isBlank()) SelectionRow("查看全部仓库", glyph = WorkspaceGlyph.Stock) {
                filter = null
                selectWarehouse = false
            }
            ChoiceList(model.api, "/warehouses", session.warehouseId, expired) {
                filter = it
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
    settlementScope?.let { limits ->
        SettlementPopup(model.api, effectiveWarehouse, limits, expired, close = { settlementScope = null }) { result ->
            settlementScope = null
            notice = "付款已登记　${result.optString("number")}"
            revision++
        }
    }
    detail?.let { target ->
        DocumentPopup(model.api, target.id, session, { detail = null; revision++ }, { detail = target.copy(id = it) }, expired,
            finance = target.payments, finish = { document ->
                detail = null
                editor = Editor("receipt", production = ProductionEditor(document.getString("id"), document.getString("number"),
                    document.getJSONObject("productionItem"), Choice(document.getString("warehouseId"), document.getString("warehouse"), document)))
            }) { document ->
            detail = null
            editor = Editor("reversal", document)
        }
    }
    editor?.let { selected ->
        EditorPopup(model.api, selected, filter, effectiveWarehouse, { editor = null }, expired) { result ->
            editor = null
            revision++
            val label = when {
                result.optString("issue").isNotBlank() -> "待处理"
                result.optBoolean("pending") -> "已保存，等待过账"
                selected.kind in types -> "已过账"
                else -> "已保存"
            }
            notice = result.optString("number").takeIf { it.isNotBlank() }?.let { "$label · $it" } ?: label
            tab = if (selected.kind in setOf("product", "warehouse", "supplier")) Tab.CATALOG else Tab.DOCUMENTS
        }
    }
}

@Composable
private fun FloatingTabs(active: Tab, modifier: Modifier, select: (Tab) -> Unit) {
    val colors = MaterialTheme.colorScheme
    Row(modifier.padding(4.dp).selectableGroup(), horizontalArrangement = Arrangement.spacedBy(2.dp)) {
        Tab.entries.forEach { item ->
            val selected = active == item
            val foreground = if (selected) colors.onPrimaryContainer else colors.onSurfaceVariant
            Column(Modifier.weight(1f).heightIn(min = 52.dp).clip(RoundedCornerShape(22.dp))
                .background(if (selected) colors.primaryContainer else Color.Transparent)
                .selectable(selected, role = Role.Tab) { select(item) }.padding(vertical = 4.dp),
                horizontalAlignment = Alignment.CenterHorizontally, verticalArrangement = Arrangement.Center) {
                WorkspaceIcon(item.glyph, foreground)
                Text(item.label, style = MaterialTheme.typography.labelSmall, color = foreground, textAlign = androidx.compose.ui.text.style.TextAlign.Center)
            }
        }
    }
}

@Composable
private fun WorkspaceMenu(
    session: Session, address: String, version: String?, tab: Tab, wide: Boolean,
    showClock: Boolean, api: SwiftApi, signingOut: Boolean, error: String?, select: (Tab) -> Unit,
    open: (Preferences) -> Unit, signOut: () -> Unit,
) {
    val role = when (session.role) { "admin" -> "系统管理员"; "operator" -> "仓库作业员"; else -> "只读成员" }
    Column(Modifier.fillMaxSize().padding(horizontal = 12.dp, vertical = 14.dp)) {
        Column(Modifier.weight(1f).verticalScroll(rememberScrollState()), verticalArrangement = Arrangement.spacedBy(6.dp)) {
            Box(Modifier.padding(horizontal = 10.dp, vertical = 8.dp)) { BrandTitle(session.organization) }
            if (wide) {
                Tab.entries.forEach { next ->
                    NavigationDrawerItem(label = { Text(next.label) }, selected = next == tab, onClick = { if (next != tab) select(next) },
                        icon = { WorkspaceIcon(next.glyph, MaterialTheme.colorScheme.primary) })
                }
                HorizontalDivider()
            }
            SelectionRow("连接设置", address, WorkspaceGlyph.Server, enabled = !signingOut) { open(Preferences.Connection) }
            SelectionRow("关于 SwiftERP", version?.let { "发现新版本 $it" }, WorkspaceGlyph.Grid, enabled = !signingOut) { open(Preferences.About) }
            ErrorBanner(error)
            if (showClock) Card {
                Text("服务器时间", style = MaterialTheme.typography.labelLarge, color = MaterialTheme.colorScheme.onSurfaceVariant)
                BusinessClock(api, session.timezone)
            }
        }
        HorizontalDivider()
        SelectionRow("我的账户", session.name, WorkspaceGlyph.Profile, enabled = !signingOut) { open(Preferences.Account) }
        if (role != session.name) {
            Text(role, Modifier.padding(horizontal = 12.dp), style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        TextButton(onClick = signOut, enabled = !signingOut) {
            Text(if (signingOut) "正在退出…" else "退出登录", color = MaterialTheme.colorScheme.error)
        }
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
private fun PostingActions(open: (Editor) -> Unit) {
    Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
        Action("新建入库", primary = true, modifier = Modifier.weight(1f), leadingIcon = WorkspaceGlyph.Receive) { open(Editor("receipt")) }
        Action("新建出库", modifier = Modifier.weight(1f), leadingIcon = WorkspaceGlyph.Ship) { open(Editor("shipment")) }
        Action("生产领料", modifier = Modifier.weight(1f)) { open(Editor("shipment", production = ProductionEditor())) }
    }
}

private val documentRegisters = mapOf("" to "全部", "receipt" to "入库", "shipment" to "出库", "production" to "生产", "reversal" to "冲销")

@Composable
private fun DocumentRegister(api: SwiftApi, warehouse: String, revision: Int, expired: (Throwable) -> Unit,
    create: ((Editor) -> Unit)?, open: (String) -> Unit) {
    var register by remember { mutableStateOf("") }
    SectionTitle("出入库单据")
    SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth()) {
        documentRegisters.entries.forEachIndexed { index, (id, label) ->
            SegmentedButton(selected = register == id, onClick = { register = id },
                shape = SegmentedButtonDefaults.itemShape(index, documentRegisters.size), icon = {}) {
                Text(label)
            }
        }
    }
    if (create != null) when (register) {
        "" -> PostingActions(create)
        "receipt" -> Action("新建入库", primary = true, modifier = Modifier.fillMaxWidth()) { create(Editor("receipt")) }
        "shipment" -> Action("新建出库", primary = true, modifier = Modifier.fillMaxWidth()) { create(Editor("shipment")) }
        "production" -> Action("生产领料", primary = true, modifier = Modifier.fillMaxWidth()) { create(Editor("shipment", production = ProductionEditor())) }
    }
    key(register) {
        Records(api, "/documents", warehouse, revision, expired, register = register) { open(it.getString("id")) }
    }
}

@Composable
private fun DocumentRecord(row: JSONObject, batch: JSONObject? = null, open: () -> Unit) {
    Card(Modifier.clickable(role = Role.Button, onClick = open)) {
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalAlignment = Alignment.CenterVertically) {
            Text("${row.optString("number")} · ${row.documentLabel()}", Modifier.weight(1f), fontWeight = FontWeight.Bold)
            Text(if (row.optString("reversedById").isEmpty()) "已过账" else "已冲销",
                style = MaterialTheme.typography.labelMedium, color = MaterialTheme.colorScheme.primary)
        }
        val lines = row.objects("lines").filter { line ->
            if (batch == null) true
            else if (line.optString("batchId").isNotEmpty()) line.optString("batchId") == batch.optString("batchId")
            else line.optString("skuId") == batch.optString("skuId") && line.optString("batchNumber") == batch.optString("batchNumber")
        }
        lines.firstOrNull()?.let { line ->
            val quantity = if (batch == null) "" else " · ${line.optString("quantity")} ${line.optString("unit")}"
            Text(line.optString("name") + if (lines.size > 1) " · 共 ${lines.size} 项" else quantity)
        }
        Text(listOf(row.optString("businessDate"), row.optString("warehouse"), row.optString("supplier"))
            .filter(String::isNotEmpty).joinToString(" · "), color = MaterialTheme.colorScheme.onSurfaceVariant)
        row.showPresent(if (row.isProduction()) "productionCost" to "生产成本（CNY）" else "amount" to "金额（CNY）")
    }
}

@Composable
private fun Records(
    api: SwiftApi, path: String, warehouse: String, revision: Int, expired: (Throwable) -> Unit,
    editableSuppliers: Boolean = false, register: String = "", newShipment: (() -> Unit)? = null,
    ship: ((List<JSONObject>) -> Unit)? = null, settle: ((JSONObject) -> Unit)? = null, openDocument: ((String) -> Unit)? = null, open: (JSONObject) -> Unit,
) {
    var search by remember(path, warehouse) { mutableStateOf("") }
    var cursors by remember(path, warehouse) { mutableStateOf(listOf("")) }
    var records by remember(path, warehouse) { mutableStateOf<Listing?>(null) }
    var problem by remember { mutableStateOf<String?>(null) }
    var reload by remember { mutableStateOf(0) }
    var from by remember(path, warehouse) { mutableStateOf("") }
    var to by remember(path, warehouse) { mutableStateOf("") }
    var status by remember(path, warehouse) { mutableStateOf("") }
    var valuation by remember(path, warehouse) { mutableStateOf("") }
    var supplier by remember(path, warehouse) { mutableStateOf<Choice?>(null) }
    var sku by remember(path, warehouse) { mutableStateOf<Choice?>(null) }
    var itemKind by remember(path, warehouse) { mutableStateOf("") }
    var chooseSku by remember { mutableStateOf(false) }
    var selected by remember { mutableStateOf(setOf<String>()) }
    var selecting by remember { mutableStateOf(false) }
    var batchMode by remember(path, warehouse) { mutableStateOf(false) }
    var stockDetail by remember(path, warehouse) { mutableStateOf<JSONObject?>(null) }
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
    var unpaid by remember(path, warehouse) { mutableStateOf(false) }
    val inventoryFilters = mapOf("skuId" to sku?.id.orEmpty(), "supplierId" to supplier?.id.orEmpty(), "itemKind" to itemKind, "valuation" to valuation)
    fun shipBatches(batches: List<JSONObject>?) {
        scope.launch {
            selecting = true
            try {
                if (batches != null && batches.map { it.getString("warehouseId") }.distinct().size != 1) {
                    selectionProblem = "请选择同一仓库的批次"
                    return@launch
                }
                val sources = mutableListOf<JSONObject>()
                for (batch in batches ?: listOf(null)) {
                    val result = api.list(path, search, warehouse = batch?.getString("warehouseId") ?: warehouse, limit = 50,
                        filters = inventoryFilters + ("batchId" to batch?.getString("batchId").orEmpty()))
                    if (result.next.isNotEmpty() || sources.size + result.items.size > 50) {
                        selectionProblem = "单据最多 50 条入库来源，请缩小筛选范围"
                        return@launch
                    }
                    sources.addAll(result.items)
                }
                startShipment(sources)
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (failure: Exception) {
                expired(failure)
                selectionProblem = failure.displayMessage()
            } finally { selecting = false }
        }
    }
    var filtersOpen by remember(path) { mutableStateOf(false) }
    LaunchedEffect(path, warehouse, search, cursors, revision, reload, from, to, register, status, supplier, sku, unpaid, itemKind, valuation) {
        selected = emptySet()
        selectionProblem = null
        records = null
        problem = null
        delay(150)
        try {
            records = api.list(path, search, cursors.last(), warehouse,
                filters = inventoryFilters + mapOf("from" to from, "to" to to, "register" to register, "status" to status,
                    "view" to if (path == "/inventory") "batches" else "", "outstanding" to if (unpaid) "true" else ""))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (error: Exception) {
            expired(error)
            problem = error.displayMessage()
        }
    }
    if (path == "/inventory") SectionTitle(if (batchMode) "选择出库批次" else "库存余额")
    if (newShipment != null && !batchMode) {
        Action("新建出库", primary = true, modifier = Modifier.fillMaxWidth(), onClick = newShipment)
    }
    Input(when (path) {
        "/inventory" -> "搜索商品、批号、SN 或入库单号"
        "/documents" -> "搜索单据"
        "/products" -> "搜索商品、SKU 或条码"
        "/suppliers" -> "搜索供应商"
        else -> "搜索仓库"
    }, search, { search = it; cursors = listOf("") },
        scanLimit = if (path == "/products" || path == "/inventory") 240 else null)
    if (path in setOf("/documents", "/suppliers", "/inventory")) {
        val filtered = from.isNotEmpty() || to.isNotEmpty() || status.isNotEmpty() || valuation.isNotEmpty() || supplier != null || sku != null || itemKind.isNotEmpty() || unpaid
        Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Action(if (filtersOpen) "收起筛选" else if (filtered) "筛选 · 已启用" else "筛选",
                modifier = Modifier.weight(1f), leadingIcon = WorkspaceGlyph.Filter) { filtersOpen = !filtersOpen }
            if (ship != null) Action(if (batchMode) "返回库存余额" else "批量出库", modifier = Modifier.weight(1f)) {
                batchMode = !batchMode
                selected = emptySet()
                selectionProblem = null
            }
        }
    }
    if (filtersOpen) Card {
        if (path != "/inventory") {
            DateField("开始日期", from, asRow = true) { from = it; cursors = listOf("") }
            DateField("结束日期", to, asRow = true) { to = it; cursors = listOf("") }
        }
        if (path == "/inventory") {
            SelectionRow("商品", sku?.label ?: "全部商品") { chooseSku = true }
            MenuField("商品用途", itemKind, mapOf("" to "全部") + itemKinds) { itemKind = it; cursors = listOf("") }
            MenuField("来源计价", valuation, mapOf("" to "全部来源", "priced" to "已计价来源", "pending" to "待核算来源")) {
                valuation = it; cursors = listOf("")
            }
        }
        if (path == "/inventory" || path == "/documents" && register in setOf("", "receipt")) {
            SelectionRow("供应商", supplier?.label ?: "全部供应商") { chooseSupplier = true }
        }
        if (path == "/documents" && register != "reversal") {
            MenuField("状态", status, mapOf("" to "全部状态", "posted" to "已过账", "reversed" to "已冲销")) {
                status = it; cursors = listOf("")
            }
            if (register.isEmpty() || register == "receipt") {
                GlassToggle("仅待付款", checked = unpaid) { unpaid = it; cursors = listOf("") }
            }
        }
        TextButton(onClick = {
            search = ""; from = ""; to = ""; status = ""; valuation = ""
            supplier = null; sku = null; itemKind = ""; unpaid = false; cursors = listOf("")
        }) { Text("清除筛选") }
    }
    if (problem != null) {
        ErrorBanner(problem)
        Action("重试") { reload++ }
    } else if (records == null) {
        Text("正在加载…", color = MaterialTheme.colorScheme.onSurfaceVariant)
    } else if (records?.items.isNullOrEmpty()) {
        Card { Text(if (path == "/inventory") "暂无库存批次" else "暂无记录", color = MaterialTheme.colorScheme.onSurfaceVariant) }
    }
    if (ship != null && batchMode) {
        ErrorBanner(selectionProblem)
        Card {
            SectionTitle("批量出库")
            Action("出库所选（${selected.size}）", primary = true, modifier = Modifier.fillMaxWidth(),
                enabled = selected.isNotEmpty() && !selecting) {
                shipBatches(records?.items.orEmpty().filter { it.getString("id") in selected })
            }
            TextButton(enabled = !selecting && !records?.items.isNullOrEmpty(), onClick = { shipBatches(null) }) {
                Text(if (selecting) "正在读取库存…" else "按筛选结果出库")
            }
        }
    }
    if (chooseSku) Popup("选择商品", { chooseSku = false }) {
        ChoiceList(api, "/products", "", expired) { sku = it; cursors = listOf(""); chooseSku = false }
    }
    if (chooseSupplier) Popup("选择供应商", { chooseSupplier = false }) {
        ChoiceList(api, "/suppliers", warehouse, expired) { supplier = it; cursors = listOf(""); chooseSupplier = false }
    }
    if (path == "/inventory") {
        val items = records?.items.orEmpty()
        if (items.isNotEmpty()) Card {
            items.forEachIndexed { index, row ->
                if (index > 0) HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                val id = row.getString("id")
                fun toggle() { selected = if (id in selected) selected - id else selected + id }
                val interaction = if (batchMode) Modifier.selectable(id in selected, role = Role.Checkbox, onClick = ::toggle)
                    else Modifier.clickable(role = Role.Button) { stockDetail = row }
                Row(Modifier.fillMaxWidth().clip(RoundedCornerShape(10.dp)).then(interaction)
                    .heightIn(min = 60.dp).padding(vertical = 6.dp),
                    horizontalArrangement = Arrangement.spacedBy(8.dp), verticalAlignment = Alignment.CenterVertically) {
                    if (batchMode) Checkbox(checked = id in selected, onCheckedChange = null)
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                        Text(row.catalogName(), fontWeight = FontWeight.SemiBold)
                        Text(row.inventorySubtitle(), style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    Column(horizontalAlignment = Alignment.End) {
                        Text(listOf(row.optString("quantity"), row.optString("unit")).joinToString(" ").trim(),
                            fontWeight = FontWeight.Bold, color = MaterialTheme.colorScheme.primary)
                        Text("可用", style = MaterialTheme.typography.labelSmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    if (!batchMode) WorkspaceIcon(WorkspaceGlyph.Chevron, MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
        }
        stockDetail?.let { row ->
            InventoryBatch(api, row, revision, expired, { stockDetail = null },
                open = { id -> stockDetail = null; openDocument?.invoke(id) },
                ship = if (ship != null) { source -> stockDetail = null; startShipment(listOf(source)) } else null)
        }
    } else if (path == "/documents") records?.items?.forEach { row ->
        DocumentRecord(row) { open(row) }
    } else records?.items?.forEach { row ->
        Card(if (path == "/products" || path in setOf("/suppliers", "/warehouses") && editableSuppliers)
            Modifier.clickable(role = Role.Button) { open(row) } else Modifier) {
            when (path) {
                "/suppliers" -> {
                    Text(row.optString("name"), fontWeight = FontWeight.Bold)
                    row.showPresent("code" to "编码", "contact" to "联系人", "phone" to "电话", "note" to "备注", "outstanding" to "当前未付（CNY）")
                    row.customFields().forEach { Text("${it.name} · ${it.displayValue}") }
                    if ((row.optString("outstanding").toBigDecimalOrNull()?.signum() ?: 0) > 0) Action("查看待付款") { settle?.invoke(row) }
                }
                else -> {
                    Text(row.optString("name"), fontWeight = FontWeight.Bold)
                    if (path == "/products") itemKinds[row.optString("kind")]?.let { Text(it) }
                    row.showPresent("specification" to "规格", "address" to "地址", "barcode" to "商品条码")
                    Text(listOf(row.optString("code"), row.optString("unit"))
                        .filter(String::isNotEmpty).joinToString(" · "))
                    row.customFields().forEach { Text("${it.name} · ${it.displayValue}") }
                }
            }
        }
    }
    if (cursors.size > 1 || records?.next?.isNotEmpty() == true) {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            Action("上一页", enabled = cursors.size > 1 && records != null) { cursors = cursors.dropLast(1) }
            Action("下一页", enabled = records?.next?.isNotEmpty() == true) { records?.next?.let { cursors += it } }
        }
    }
}

private fun JSONObject.inventorySubtitle() =
    listOf(optString("warehouse"), optString("batchNumber"),
        optString("receiptNumber").ifEmpty { "${optInt("receiptCount")} 张入库单" })
        .filter(String::isNotBlank).joinToString(" · ")

internal fun JSONObject.choice() = Choice(getString("id"), optString("name"), this)

internal fun JSONObject.catalogName(): String =
    optString("specification").let { if (it.isEmpty()) getString("name") else "${getString("name")}（$it）" }

@Composable
private fun InventoryBatch(api: SwiftApi, batch: JSONObject, revision: Int, expired: (Throwable) -> Unit,
    close: () -> Unit, open: (String) -> Unit, ship: ((JSONObject) -> Unit)?) {
    var history by remember { mutableStateOf(false) }
    var cursors by remember { mutableStateOf(listOf("")) }
    var page by remember { mutableStateOf<Listing?>(null) }
    var balance by remember { mutableStateOf<JSONObject?>(null) }
    var error by remember { mutableStateOf<String?>(null) }
    var retry by remember { mutableIntStateOf(0) }
    val warehouse = batch.getString("warehouseId")
    val batchId = batch.getString("batchId")
    LaunchedEffect(revision, retry) {
        try {
            balance = api.list("/inventory", warehouse = warehouse, filters = mapOf("batchId" to batchId, "view" to "batches"))
                .items.firstOrNull() ?: JSONObject().put("quantity", "0").put("stockValue", "0.00")
        } catch (failure: Exception) {
            if (failure is CancellationException) throw failure
            expired(failure)
        }
    }
    LaunchedEffect(history, cursors, revision, retry) {
        error = null
        page = null
        try {
            val filters = if (history) mapOf("batchId" to batchId, "skuId" to batch.getString("skuId"), "batchNumber" to batch.getString("batchNumber"))
                else mapOf("batchId" to batchId)
            page = api.list(if (history) "/documents" else "/inventory", cursor = cursors.last(), warehouse = warehouse, filters = filters)
        } catch (failure: Exception) {
            if (failure is CancellationException) throw failure
            expired(failure)
            error = failure.displayMessage()
        }
    }
    Popup(batch.catalogName() + " · " + batch.getString("batchNumber"), close, width = 780, page = true) {
        Card {
            Text(batch.getString("warehouse"), fontWeight = FontWeight.SemiBold)
            balance?.let {
                Text("可用 ${it.getString("quantity")} ${batch.optString("unit")}")
                Text("已计价金额 ¥${it.getString("stockValue")}")
            }
        }
        SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth()) {
            listOf("入库来源", "出入库记录").forEachIndexed { index, label ->
                SegmentedButton(selected = history == (index == 1), onClick = { history = index == 1; cursors = listOf("") },
                    shape = SegmentedButtonDefaults.itemShape(index, 2), icon = {}) { Text(label) }
            }
        }
        if (error != null) {
            ErrorBanner(error)
            Action("重试") { retry++ }
        } else if (page == null) Text("正在加载…")
        else if (page?.items.isNullOrEmpty()) Text(if (history) "暂无出入库记录" else "此批次暂无可用来源")
        page?.items?.forEach { row ->
            if (history) DocumentRecord(row, batch) { open(row.getString("id")) }
            else Card {
                SelectionRow("入库单 ${row.optString("receiptNumber")}", row.optString("businessDate"), WorkspaceGlyph.Document) { open(row.getString("receiptId")) }
                row.showPresent("supplier" to "供应商", "serial" to row.optString("serialLabel"), "quantity" to "可用量")
                Text(if (row.optBoolean("priced")) "库存金额 ¥${row.optString("stockValue")}" else "待核算成本")
                if (row.optString("productionIssueId").isNotEmpty()) {
                    Action("生产单 ${row.optString("productionIssueNumber")}") { open(row.getString("productionIssueId")) }
                }
                ship?.let { action -> Action("出库此来源") { action(row) } }
            }
        }
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            if (cursors.size > 1) Action("上一页", enabled = page != null) { cursors = cursors.dropLast(1) }
            page?.next?.takeIf(String::isNotEmpty)?.let { next -> Action("下一页") { cursors += next } }
        }
    }
}

@Composable
internal fun Popup(
    title: String, close: () -> Unit, locked: Boolean = false, width: Int = 480,
    footer: (@Composable ColumnScope.() -> Unit)? = null,
    back: Pair<String, () -> Unit>? = null,
    page: Boolean = false,
    content: @Composable ColumnScope.() -> Unit,
) {
    // Each dialog step owns its window and scroll state. The caller keeps the draft.
    key(title) {
        Dialog(onDismissRequest = {},
            properties = DialogProperties(usePlatformDefaultWidth = false, dismissOnBackPress = false, dismissOnClickOutside = false)) {
            val frame = if (page) Modifier.fillMaxSize() else Modifier.padding(horizontal = 12.dp, vertical = 16.dp)
                .widthIn(max = width.dp).fillMaxWidth().appear(Unit, dialog = true)
            Surface(frame.imePadding(), shape = RoundedCornerShape(if (page) 0.dp else 26.dp),
                color = MaterialTheme.colorScheme.surface,
                border = if (page) null else androidx.compose.foundation.BorderStroke(1.dp, MaterialTheme.colorScheme.outlineVariant)) {
                Box(Modifier.fillMaxWidth(), contentAlignment = Alignment.TopCenter) {
                    Column(Modifier.widthIn(max = width.dp).fillMaxWidth().padding(16.dp), verticalArrangement = Arrangement.spacedBy(11.dp)) {
                        Row(Modifier.fillMaxWidth().glass().padding(horizontal = 9.dp, vertical = 3.dp),
                            verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                            if (back != null) {
                                IconButton(onClick = back.second, enabled = !locked, modifier = Modifier.semantics { contentDescription = back.first }) {
                                    Box(Modifier.rotate(180f)) { WorkspaceIcon(WorkspaceGlyph.Chevron, MaterialTheme.colorScheme.onSurface) }
                                }
                            }
                            Text(title, Modifier.weight(1f).semantics { heading() }, style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold)
                            TextButton(onClick = close, enabled = !locked) { Text(if (page) "返回" else "关闭") }
                        }
                        Column(Modifier.weight(1f, fill = page).fillMaxWidth().verticalScroll(rememberScrollState()),
                            verticalArrangement = Arrangement.spacedBy(11.dp), content = content)
                        if (footer != null) {
                            HorizontalDivider(color = MaterialTheme.colorScheme.outlineVariant)
                            footer(this)
                        }
                    }
                }
            }
        }
    }
}

@Composable
internal fun ChoiceList(
    api: SwiftApi, path: String, warehouse: String, expired: (Throwable) -> Unit,
    barcode: String = "", itemKind: String = "", chooseGroup: ((List<JSONObject>) -> Unit)? = null, choose: (Choice) -> Unit,
) {
    var query by remember { mutableStateOf("") }
    var cursor by remember { mutableStateOf("") }
    var page by remember { mutableStateOf<Listing?>(null) }
    var problem by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(path, warehouse, query, cursor, barcode, itemKind) {
        page = null
        problem = null
        delay(150)
        try {
            page = api.list(path, query, cursor, warehouse, filters = mapOf("barcode" to barcode, "itemKind" to itemKind))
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
            .groupBy { it.getString("warehouseId") to it.getString("batchId") }.values.filter { it.size > 1 }.forEach { group ->
                val first = group.first()
                Action("添加本页 ${first.getString("name")} · ${first.getString("batchNumber")} · ${group.size} 件") { chooseGroup(group) }
            }
    }
    page?.items?.forEach { item ->
        val row = item.choice()
        val secondary = when (path) {
            "/products" -> listOf(item.optString("specification"), item.optString("barcode").ifEmpty { item.optString("productBarcode") }, item.optString("unit"))
            "/suppliers" -> listOf(item.optString("contact"), item.optString("phone"))
            "/inventory" -> listOf(item.optString("specification"), item.optString("batchNumber"), item.optString("receiptNumber"), item.optString("serial"),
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
    expired: (Throwable) -> Unit, finance: Boolean, finish: (JSONObject) -> Unit, reverse: (JSONObject) -> Unit,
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
    Popup(document?.optString("number") ?: "库存单据", close, locked = printBusy || saving || paying, width = 860, page = true) {
        ErrorBanner(error)
        if (document == null && error == null) Text("正在加载…")
        document?.let { row ->
            val reversing = row.optString("reversesId")
            val reversed = row.optString("reversedById")
            Card {
                Text("${row.documentLabel()} · ${if (reversed.isNotEmpty()) "已冲销" else "已过账"}", fontWeight = FontWeight.Bold)
                Text("${row.optString("businessDate")} · ${row.optString("warehouse")} · 经办 ${row.optString("actor")}")
                row.showPresent("supplier" to "供应商", "dueDate" to "付款到期日", "amount" to "单据金额（CNY）", "note" to "备注", "processingCost" to "加工费（CNY）")
                if (row.isProduction()) Text("生产成本 · ${row.optString("productionCost").ifBlank { "待核算" }}")
                row.optJSONObject("productionItem")?.let { Text("成品 · ${it.catalogName()}") }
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
                    Text("${line.optString("quantity")} ${line.optString("unit")}" +
                        if (row.isProduction()) "" else " · 单价 ${line.optString("unitPrice").ifBlank { "待补" }}")
                    line.showPresent("batchNumber" to "批次号", "serial" to line.optString("serialLabel"), "amount" to "金额（CNY）", "balanceAfter" to "过账后来源余量", "sourceSupplier" to "来源供应商")
                    line.customFields().filter { it.value.isNotEmpty() }.forEach { Text("${it.name} · ${it.displayValue}") }
                    val source = line.optString("sourceDocumentId")
                    if (source.isNotBlank()) Action("查看来源 ${line.optString("sourceNumber")}") { jump(source) }
                } }
                row.objects("relatedShipments").forEach {
                    Action("${it.optString("number")} · 关联出库${if (it.optBoolean("reversed")) "（已冲销）" else ""}") { jump(it.getString("id")) }
                }
                for ((idField, label) in listOf("productionIssueId" to "生产单", "productionReceiptId" to "完工入库")) {
                    val id = row.optString(idField)
                    if (id.isNotEmpty()) Action("$label ${row.optString(idField.removeSuffix("Id") + "Number")}") { jump(id) }
                }
                if (session.canPost && reversed.isEmpty() && row.has("productionItem") && row.optString("productionReceiptId").isEmpty()) {
                    Action("完工入库", primary = true) { finish(row) }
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
internal fun DateField(label: String, value: String, enabled: Boolean = true, asRow: Boolean = false, change: (String) -> Unit) {
    val selected = remember(value) { runCatching { LocalDate.parse(value) }.getOrNull() }
    var open by remember { mutableStateOf(false) }
    if (asRow) SelectionRow(label, value.ifEmpty { "选择日期" }, WorkspaceGlyph.Calendar, enabled) { open = true }
    else Action(if (value.isEmpty()) label else "$label $value", enabled = enabled) { open = true }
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
internal fun StatementPage(api: SwiftApi, warehouse: String, expired: (Throwable) -> Unit, pay: ((SettlementScope) -> Unit)?) {
    val scope = rememberCoroutineScope()
    var supplier by remember { mutableStateOf<Choice?>(null) }
    var choosing by remember { mutableStateOf(false) }
    var from by remember { mutableStateOf("") }
    var to by remember { mutableStateOf("") }
    var paper by remember { mutableStateOf("continuous") }
    var preview by remember { mutableStateOf<JSONObject?>(null) }
    var busy by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    LaunchedEffect(Unit) {
        try {
            val today = api.clock().getString("today")
            if (from.isEmpty()) from = today
            if (to.isEmpty()) to = today
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            expired(failure)
            error = failure.displayMessage()
        }
    }
    Card {
        SectionTitle("制单范围")
        SelectionRow("供应商", supplier?.label ?: "选择供应商", WorkspaceGlyph.Profile, !busy) { choosing = true }
        DateField("开始日期", from, !busy, asRow = true) { from = it }
        DateField("结束日期", to, !busy, asRow = true) { to = it }
        MenuField("纸张", paper, mapOf("continuous" to "241 × 93 mm 连续纸", "a4" to "A4"), !busy) { paper = it }
        ErrorBanner(error)
        Action(if (busy) "生成中…" else "生成预览", primary = true, modifier = Modifier.fillMaxWidth(),
            enabled = !busy && supplier != null && from.isNotBlank() && to >= from) {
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
    if (choosing) Popup("选择供应商", close = { choosing = false }) {
        ChoiceList(api, "/suppliers", warehouse, expired) { supplier = it; choosing = false }
    }
    preview?.let { document ->
        PrintPreview(document, paper, "修改范围", settle = pay?.let { callback ->
            { preview = null; callback(SettlementScope(supplier, from, to)) }
        }) { preview = null }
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
