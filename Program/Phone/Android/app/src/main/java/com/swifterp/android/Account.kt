package com.swifterp.android

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import androidx.activity.compose.LocalActivity
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.size
import androidx.compose.foundation.layout.ExperimentalLayoutApi
import androidx.compose.foundation.layout.FlowRow
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedCard
import androidx.compose.material3.SegmentedButton
import androidx.compose.material3.SegmentedButtonDefaults
import androidx.compose.material3.SingleChoiceSegmentedButtonRow
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.unit.dp
import androidx.credentials.CreatePublicKeyCredentialRequest
import androidx.credentials.CreatePublicKeyCredentialResponse
import androidx.credentials.CredentialManager
import androidx.credentials.GetCredentialRequest
import androidx.credentials.GetPublicKeyCredentialOption
import androidx.credentials.PublicKeyCredential
import com.google.zxing.BarcodeFormat
import com.google.zxing.qrcode.QRCodeWriter
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import org.json.JSONArray
import org.json.JSONObject
import java.security.MessageDigest
import java.security.SecureRandom

internal fun JSONArray.stringValues(): List<String> = List(length()) { getString(it) }

private fun factorLabel(mode: String) = when (mode) {
    "totp" -> "验证器验证码"
    "recovery" -> "恢复码"
    else -> "Passkey"
}

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun FactorChooser(methods: List<String>, method: String, select: (String) -> Unit, code: String, change: (String) -> Unit, enabled: Boolean) {
    FlowRow(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
        methods.forEach { choice ->
            Action(factorLabel(choice), primary = choice == method, enabled = enabled) { select(choice) }
        }
    }
    if (method != "passkey" && method.isNotEmpty())
        Input(factorLabel(method), code, change, if (method == "totp") KeyboardType.Number else KeyboardType.Text, enabled = enabled)
}

internal suspend fun runPasskey(
    api: SwiftApi, context: Context, mode: String, attempt: String = "", label: String = "", browser: Boolean = false,
): JSONObject {
    val authenticated = mode == "register" || mode == "reauth"
    if (!browser && Build.VERSION.SDK_INT >= 28) {
        val request = api.accountRequest("/passkeys/start",
            json("client" to "app", "mode" to mode, "attempt" to attempt, "label" to label), authenticated = authenticated)
        val options = request.getJSONObject("publicKey").toString()
        val manager = CredentialManager.create(context)
        val payload = if (mode == "register") {
            val result = manager.createCredential(context, CreatePublicKeyCredentialRequest(options))
            (result as? CreatePublicKeyCredentialResponse)?.registrationResponseJson
        } else {
            val result = manager.getCredential(context, GetCredentialRequest(listOf(GetPublicKeyCredentialOption(options))))
            (result.credential as? PublicKeyCredential)?.authenticationResponseJson
        } ?: throw ApiFailure("未取得有效的 Passkey 请求结果")
        return api.accountRequest("/passkeys/finish",
            json("client" to "app", "attempt" to request.getString("attempt"), "credential" to JSONObject(payload)),
            authenticated = authenticated)
    }
    val verifier = ByteArray(32).also(SecureRandom()::nextBytes).joinToString("") { "%02x".format(it) }
    val proof = MessageDigest.getInstance("SHA-256").digest(verifier.toByteArray()).joinToString("") { "%02x".format(it) }
    val origin = api.address
    val ticket = api.accountRequest("/passkeys/bridge",
        json("mode" to mode, "attempt" to attempt, "label" to label, "proof" to proof), authenticated = authenticated).getString("ticket")
    context.startActivity(Intent(Intent.ACTION_VIEW, Uri.parse("$origin/passkey#ticket=$ticket")))
    repeat(145) {
        delay(1_600)
        if (api.address != origin) throw ApiFailure("服务端地址已切换")
        val result = api.accountRequest("/passkeys/bridge/result", json("ticket" to ticket, "verifier" to verifier), authenticated = authenticated)
        if (!result.optBoolean("pending")) return result
    }
    throw ApiFailure("浏览器验证已超时")
}

private enum class AccountMethod(val label: String) {
    Authenticator("验证器"), Passkey("Passkey"),
}

private data class AccountOperation(val result: String, val perform: suspend () -> Unit)

@OptIn(ExperimentalLayoutApi::class)
@Composable
internal fun AccountPopup(api: SwiftApi, close: () -> Unit, changed: (Session) -> Unit, expired: (Throwable) -> Unit) {
    val context = LocalActivity.current ?: LocalContext.current
    val scope = rememberCoroutineScope()
    var profile by remember { mutableStateOf<JSONObject?>(null) }
    var securityView by remember { mutableStateOf(false) }
    var securityMethod by remember { mutableStateOf(AccountMethod.Authenticator) }
    var name by remember { mutableStateOf("") }
    var username by remember { mutableStateOf("") }
    var password by remember { mutableStateOf("") }
    var secret by remember { mutableStateOf("") }
    var label by remember { mutableStateOf("") }
    var code by remember { mutableStateOf("") }
    var bindingCode by remember { mutableStateOf("") }
    var method by remember { mutableStateOf("") }
    var busy by remember { mutableStateOf(false) }
    var pending by remember { mutableStateOf<AccountOperation?>(null) }
    var browser by remember { mutableStateOf(false) }
    var passkeyPending by remember { mutableStateOf(false) }
    var error by remember { mutableStateOf<String?>(null) }
    var notice by remember { mutableStateOf("") }
    var enrollment by remember { mutableStateOf<JSONObject?>(null) }
    var recovery by remember { mutableStateOf(emptyList<String>()) }
    var operation by remember { mutableStateOf<kotlinx.coroutines.Job?>(null) }
    fun execute(message: String = "", requireVerification: Boolean = true, action: suspend () -> Unit) {
        operation = scope.launch {
            busy = true; error = null; notice = ""
            try { action(); if (message.isNotEmpty()) notice = message }
            catch (cancelled: CancellationException) { throw cancelled }
            catch (failure: Exception) {
                if (requireVerification && (failure as? ApiFailure)?.code == "verification_required") {
                    pending = AccountOperation(message, action)
                } else {
                    expired(failure)
                    error = failure.displayMessage()
                }
            } finally { busy = false; operation = null }
        }
    }
    suspend fun reload(resetDraft: Boolean = false) {
        val result = api.accountRequest("/account")
        profile = result
        if (resetDraft) result.getJSONObject("user").let { name = it.getString("name"); username = it.getString("username") }
    }
    suspend fun passkey(mode: String, title: String = "") {
        passkeyPending = true
        try { runPasskey(api, context, mode, label = title, browser = browser) }
        finally { passkeyPending = false }
    }
    fun clearVerification() {
        pending = null; password = ""; code = ""; error = null
    }
    fun security(action: String, id: String = "", title: String = "", enabled: Boolean = false) = execute("安全设置已保存") {
        val result = api.accountRequest("/account/security", json("action" to action, "id" to id, "label" to title, "enabled" to enabled))
        result.optJSONArray("recoveryCodes")?.let { recovery = it.stringValues() }
        if (action == "mfa" && !enabled) recovery = emptyList()
        reload()
    }
    LaunchedEffect(Unit) {
        try { reload(true) }
        catch (cancelled: CancellationException) { throw cancelled }
        catch (failure: Exception) { expired(failure); error = failure.displayMessage() }
    }

    Popup(if (securityView) "两步验证与 Passkey" else "我的账户", close, locked = busy, width = 570,
        back = if (securityView && pending == null) "返回账户资料" to { securityView = false; notice = ""; error = null } else null,
    ) {
        ErrorBanner(error)
        if (passkeyPending) Action("取消验证") { operation?.cancel() }
        if (notice.isNotEmpty()) Text(notice, color = MaterialTheme.colorScheme.primary)
        val item = profile
        if (item == null) {
            if (error == null) Text("正在读取账户资料…")
            else Action("重试", enabled = !busy) { execute { reload(true) } }
            return@Popup
        }
        val user = item.getJSONObject("user")
        val mfa = item.optBoolean("mfa")
        val totp = item.optBoolean("totp")
        val passkeys = item.getJSONArray("passkeys").elements()
        val available = item.optBoolean("passkeyAvailable")
        val usableKeys = passkeys.count { it.getBoolean("usable") }
        val remaining = item.optInt("recoveryRemaining")
        val task = pending
        if (task != null) {
            Card {
                Text("验证身份", style = MaterialTheme.typography.titleMedium)
                Text("验证后将继续执行刚才的操作。", color = MaterialTheme.colorScheme.onSurfaceVariant)
                val methods = buildList {
                    if (totp) add("totp")
                    if (usableKeys > 0) add("passkey")
                    if (remaining > 0) add("recovery")
                }
                val selected = if (method in methods) method else methods.firstOrNull().orEmpty()
                if (mfa) FactorChooser(methods, selected, { method = it; code = "" }, code, { code = it }, !busy)
                if (!mfa || selected != "passkey") Input("当前密码", password, { password = it }, KeyboardType.Password, secret = true, enabled = !busy)
                fun verify(withPasskey: Boolean) = execute(requireVerification = false) {
                    if (withPasskey || (mfa && selected == "passkey")) passkey("reauth")
                    else api.accountRequest("/account/verify", json("password" to password, "method" to if (mfa) selected else "", "code" to code))
                    clearVerification()
                    try { task.perform(); notice = task.result }
                    catch (failure: ApiFailure) {
                        if (failure.code == "verification_required") pending = task
                        else throw failure
                    }
                }
                FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Action("返回", enabled = !busy) { clearVerification() }
                    if (!mfa && usableKeys > 0) Action("用 Passkey 验证", enabled = !busy) { verify(true) }
                    Action("验证并继续", primary = true,
                        enabled = !busy && ((mfa && selected == "passkey") || (password.isNotEmpty() && (!mfa || code.isNotBlank())))) {
                        verify(false)
                    }
                }
            }
            return@Popup
        }
        fun save(passwordOnly: Boolean) = execute(if (passwordOnly) "密码已更新" else "账户资料已保存") {
            val response = api.accountRequest("/account", json(
                "name" to if (passwordOnly) user.getString("name") else name,
                "username" to if (passwordOnly) user.getString("username") else username,
                "password" to if (passwordOnly) secret else "",
            ), version = user.getInt("version"))
            changed(api.sessionProfile(response))
            if (passwordOnly) secret = ""
            reload(!passwordOnly)
        }

        if (!securityView) {
            Text(user.getString("name"), style = MaterialTheme.typography.titleLarge, fontWeight = FontWeight.Bold)
            OutlinedCard(onClick = {
                securityMethod = if (!totp && usableKeys > 0) AccountMethod.Passkey else AccountMethod.Authenticator
                securityView = true; notice = ""; error = null
            }, enabled = !busy, shape = RoundedCornerShape(18.dp), modifier = Modifier.fillMaxWidth()) {
                Row(Modifier.padding(14.dp), horizontalArrangement = Arrangement.spacedBy(12.dp), verticalAlignment = Alignment.CenterVertically) {
                    WorkspaceIcon(WorkspaceGlyph.Shield, MaterialTheme.colorScheme.primary)
                    Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(3.dp)) {
                        Text("两步验证与 Passkey", fontWeight = FontWeight.SemiBold)
                        Text("两步验证${if (mfa) "已开启" else "已关闭"} · $usableKeys 个可用 Passkey",
                            style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    }
                    WorkspaceIcon(WorkspaceGlyph.Chevron, MaterialTheme.colorScheme.onSurfaceVariant)
                }
            }
            Card {
                Text("账户资料", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
                Input("显示名称", name, { name = it }, enabled = !busy)
                Input("用户", username, { username = it }, enabled = !busy)
                val dirty = name.trim() != user.getString("name") || username.trim() != user.getString("username")
                Action("保存资料", primary = true, enabled = !busy && dirty && name.isNotBlank() && username.isNotBlank()) { save(false) }
            }
            Card {
                Text("修改密码", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
                Input("新密码", secret, { secret = it }, KeyboardType.Password, secret = true, enabled = !busy)
                Action("更新密码", primary = true, enabled = !busy && secret.isNotEmpty()) { save(true) }
            }
        } else {
            val canEnable = totp || usableKeys > 0
            Card {
                GlassToggle("两步验证", mfa, enabled = !busy && (canEnable || mfa)) { security("mfa", enabled = it) }
                Text(if (canEnable || mfa) "用密码登录后须再验证一次。Passkey 也可直接登录。"
                    else "先绑定验证器或添加 Passkey，再开启两步验证。", color = MaterialTheme.colorScheme.onSurfaceVariant)
                if (recovery.isNotEmpty()) {
                    Text("请保存恢复码，每枚只能使用一次。")
                    SelectionContainer { Column { recovery.forEach { Text(it) } } }
                }
            }
            SingleChoiceSegmentedButtonRow(Modifier.fillMaxWidth()) {
                AccountMethod.entries.forEachIndexed { index, option ->
                    SegmentedButton(selected = securityMethod == option, onClick = { securityMethod = option }, enabled = !busy,
                        shape = SegmentedButtonDefaults.itemShape(index, AccountMethod.entries.size), label = { Text(option.label) })
                }
            }
            if (securityMethod == AccountMethod.Authenticator) {
                Card {
                    Text("验证器验证码", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
                    Text(if (totp) "已绑定" else "未绑定", color = MaterialTheme.colorScheme.onSurfaceVariant)
                    FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                        Action(if (totp) "更换验证器" else "绑定验证器", enabled = !busy && enrollment == null) {
                            execute { enrollment = api.accountRequest("/account/totp", json()); bindingCode = "" }
                        }
                        if (totp) Action("移除验证器", enabled = !busy && enrollment == null) { security("totp.remove") }
                    }
                    enrollment?.let { binding ->
                        val matrix = remember(binding) { QRCodeWriter().encode(binding.getString("uri"), BarcodeFormat.QR_CODE, 180, 180) }
                        Canvas(Modifier.size(180.dp)) {
                            drawRect(Color.White)
                            val cell = size.width / matrix.width
                            for (y in 0 until matrix.height) for (x in 0 until matrix.width)
                                if (matrix[x, y]) drawRect(Color.Black, Offset(x * cell, y * cell), Size(cell, cell))
                        }
                        SelectionContainer { Text("手动密钥  ${binding.getString("secret")}") }
                        Input("新验证器的验证码", bindingCode, { bindingCode = it }, KeyboardType.Number, enabled = !busy)
                        FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                            Action("取消绑定", enabled = !busy) { enrollment = null; bindingCode = "" }
                            Action("确认绑定", primary = true, enabled = !busy && bindingCode.isNotBlank()) {
                                execute("验证器已绑定") {
                                    api.accountRequest("/account/totp", json("attempt" to binding.getString("attempt"), "code" to bindingCode))
                                    enrollment = null; bindingCode = ""; reload()
                                }
                            }
                        }
                    }
                }
            } else Card {
                Text("通行密钥", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
                if (available) Text("登录域名 ${item.getString("rpId")} · $usableKeys 个可用", color = MaterialTheme.colorScheme.onSurfaceVariant)
                if (passkeys.isEmpty()) Text("还没有添加 Passkey。", color = MaterialTheme.colorScheme.onSurfaceVariant)
                passkeys.forEach { key ->
                    androidx.compose.runtime.key(key.getString("id")) {
                        var draft by remember(key.optString("label")) { mutableStateOf(key.getString("label")) }
                        Card {
                            Input("Passkey 名称", draft, { draft = it }, enabled = !busy)
                            if (!key.getBoolean("usable")) Text("此 Passkey 在当前访问地址不可用。", color = MaterialTheme.colorScheme.onSurfaceVariant)
                            FlowRow(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                                Action("撤销", enabled = !busy) { security("passkey.remove", key.getString("id")) }
                                Action("保存名称", enabled = !busy && draft.isNotBlank() && draft.trim() != key.optString("label")) {
                                    security("passkey.rename", key.getString("id"), draft)
                                }
                            }
                        }
                    }
                }
                if (available) {
                    Input("新 Passkey 名称", label, { label = it }, enabled = !busy)
                    GlassToggle("使用系统浏览器", browser, enabled = !busy) { browser = it }
                    Action("添加 Passkey", primary = true, enabled = !busy && label.isNotBlank()) {
                        execute("Passkey 已添加") { passkey("register", label); label = ""; reload() }
                    }
                } else Text("当前服务端尚未配置 Passkey 登录域名。", color = MaterialTheme.colorScheme.onSurfaceVariant)
            }
            if (mfa) Card {
                Text("恢复码", style = MaterialTheme.typography.titleMedium, fontWeight = FontWeight.Bold)
                Text("剩余 $remaining 枚", color = MaterialTheme.colorScheme.onSurfaceVariant)
                Action("重新生成恢复码", enabled = !busy) { security("recovery") }
            }
        }
    }
}
