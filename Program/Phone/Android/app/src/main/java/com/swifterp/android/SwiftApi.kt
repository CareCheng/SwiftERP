package com.swifterp.android

import android.content.Context
import android.net.ConnectivityManager
import android.net.Network
import android.net.NetworkCapabilities
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import java.time.Instant
import java.time.ZoneId
import org.json.JSONArray
import org.json.JSONObject
import java.io.IOException
import java.net.HttpURLConnection
import java.net.URI
import java.net.URLEncoder
import java.util.UUID

internal class ApiFailure(message: String, val status: Int = 0, val requestId: String = "", val code: String = "") : IOException(message)

internal data class Session(
    val name: String,
    val organization: String,
    val role: String,
    val warehouseId: String,
    val timezone: String,
) {
    val canPost get() = role != "viewer"
    val isAdmin get() = role == "admin"
}

internal data class Listing(val items: List<JSONObject>, val next: String, val period: JSONObject?)

internal fun json(vararg fields: Pair<String, Any>): JSONObject = JSONObject().apply {
    fields.forEach { (key, value) -> put(key, value) }
}

internal fun JSONArray.elements(): List<JSONObject> = List(length()) { getJSONObject(it) }

internal class SwiftApi private constructor(private val context: Context) {
    companion object {
        private var instance: SwiftApi? = null
        @Synchronized fun shared(context: Context): SwiftApi = instance ?: SwiftApi(context.applicationContext).also { instance = it }
    }

    private val preferences = context.getSharedPreferences("swifterp_settings", Context.MODE_PRIVATE)
    private val vault = DeviceVault(context)
    private val store = OfflineWorkspace(context)
    private val networks = context.getSystemService(ConnectivityManager::class.java)
    private var selectedNetwork: Network? = null
    private var device: DeviceLogin? = null
    private var token: String? = null
    private var accessUntil = 0L
    private val status = MutableStateFlow(SyncStatus())
    val syncStatus = status.asStateFlow()
    @Volatile var address: String = preferences.getString("server", null)?.let {
        runCatching { canonical(it) }.getOrNull()
    }.orEmpty()
        private set

    private fun canonical(raw: String): String {
        val parsed = runCatching { URI(raw.trim()) }.getOrNull()
            ?: throw ApiFailure("请输入完整的服务端地址")
        val host = parsed.host?.lowercase() ?: throw ApiFailure("请输入有效的主机名")
        val scheme = parsed.scheme?.lowercase()
        val port = parsed.port
        val development = BuildConfig.DEBUG && host in setOf("localhost", "127.0.0.1", "10.0.2.2")
        if ((scheme != "https" && !(development && scheme == "http")) ||
            parsed.rawUserInfo != null || parsed.rawQuery != null || parsed.rawFragment != null ||
            parsed.rawPath.orEmpty() !in listOf("", "/") || port == 0 || port > 65535
        ) throw ApiFailure("地址只包含 HTTPS 协议、主机和可选端口")
        val explicitPort = if (port == -1 || (scheme == "https" && port == 443) || (scheme == "http" && port == 80)) -1 else port
        return URI(scheme, null, host, explicitPort, null, null, null).toASCIIString()
    }

    suspend fun configure(raw: String): String = withContext(Dispatchers.IO) { synchronized(this@SwiftApi) {
        val checked = canonical(raw)
        validateHealth(health(checked))
        if (checked != address) {
            if (!preferences.edit().putString("server", checked).commit()) {
                throw ApiFailure("无法保存服务端地址")
            }
            forgetAccess()
            address = checked
        }
        checked
    } }

    private fun validateHealth(response: JSONObject) {
        if (response.optString("service") != "SwiftERP" || response.optInt("apiVersion") != 1) {
            throw ApiFailure("该地址未运行兼容的 SwiftERP 服务")
        }
        if (response.optInt("syncVersion") < 2) {
            throw ApiFailure("请先升级 SwiftERP 服务端以使用批次与生产作业", 409)
        }
    }

    suspend fun login(username: String, password: String): JSONObject = accountRequest(
        "/session", json("username" to username, "password" to password, "client" to "app"), authenticated = false,
    )

    @Synchronized
    fun acceptSession(response: JSONObject): Session {
        val access = response.getString("token").takeIf { it.length == 64 } ?: throw ApiFailure("服务端会话无效")
        val refresh = response.optString("refreshToken")
        if (refresh.isNotBlank()) {
            val login = DeviceLogin(address, persistentProfile(response), refresh)
            vault.save(login)
            device = login
            accessUntil = response.getLong("accessUntil")
            updateStatus(login, false)
        }
        token = access
        return sessionProfile(response)
    }

    private fun persistentProfile(response: JSONObject): JSONObject = JSONObject(response.toString()).apply {
        remove("token")
        remove("refreshToken")
        put("receivedAt", Instant.now().epochSecond)
    }

    @Synchronized fun requiresSignIn(): Boolean = token == null && device == null

    private fun forgetAccess() {
        token = null
        device = null
        accessUntil = 0
        status.value = SyncStatus()
    }

    suspend fun restore(offlineUnlocked: Boolean = false): Session? = withContext(Dispatchers.IO) {
        synchronized(this@SwiftApi) {
            if (address.isBlank()) return@synchronized null
            val saved = device ?: vault.load(address) ?: return@synchronized null
            try {
                device = saved
                ensureAccess()
                sessionProfile(requireNotNull(device).profile)
            } catch (failure: ApiFailure) {
                val opened = device?.workspace == saved.workspace && status.value.time.isNotEmpty()
                device = null
                if ((failure.status == 0 || failure.status in 502..504) && saved.offlineValid && (offlineUnlocked || opened)) {
                    device = saved
                    updateStatus(saved, false, "离线")
                    sessionProfile(saved.profile)
                } else if ((failure.status == 0 || failure.status in 502..504) && saved.offlineValid) {
                    throw ApiFailure("请解锁此设备以打开离线工作区", code = "offline_unlock")
                } else if (failure.status == 401) null else throw failure
            }
        }
    }

    private fun probe(login: DeviceLogin) {
        val health = health(login.origin, login.instance)
        if (health.optString("instanceId") != login.instance) {
            vault.clear(login.origin)
            forgetAccess()
            throw ApiFailure("服务器实例已变化，原工作区已锁定", 401, code = "instance_mismatch")
        }
        validateHealth(health)
    }

    private fun health(origin: String, instance: String? = null): JSONObject {
        val default = networks.getNetworkCapabilities(networks.activeNetwork)
        val local = if (default?.hasTransport(NetworkCapabilities.TRANSPORT_VPN) == true) emptyList() else {
            @Suppress("DEPRECATION")
            val available = networks.allNetworks
            available.filter { candidate ->
                networks.getNetworkCapabilities(candidate)?.let {
                    it.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) || it.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET)
                } == true
            }
        }
        val routes = (listOf(selectedNetwork, null) + local).distinct().take(5)
        var failure: ApiFailure? = null
        var other: JSONObject? = null
        for (route in routes) {
            try {
                val reply = exchange("/health", origin = origin, timeout = 2500, network = route)
                if (reply.optString("service") == "SwiftERP" && (instance == null || reply.optString("instanceId") == instance)) {
                    selectedNetwork = route
                    return reply
                }
                other = reply
            } catch (error: ApiFailure) {
                failure = error
            }
        }
        if (other != null) return other
        throw failure ?: ApiFailure("无法访问 SwiftERP")
    }

    private fun ensureAccess(force: Boolean = false) {
        val login = device ?: if (token != null) return else throw ApiFailure("请登录后继续", 401)
        val estimate = login.serverNow
        if (!force && token != null && estimate < accessUntil - 5) return
        probe(login)
        val pending = if (login.next.isEmpty()) login.copy(next = rotationSecret()) else login
        vault.save(pending)
        device = pending
        val result = try {
            exchange("/session/refresh", "POST", json("deviceId" to pending.profile.getString("deviceId"),
                "refreshToken" to pending.refresh, "nextRefreshToken" to pending.next), origin = pending.origin, timeout = 5000)
        } catch (failure: ApiFailure) {
            if (failure.status == 401) {
                vault.clear(login.origin)
                forgetAccess()
            }
            throw failure
        }
        if (result.getString("instanceId") != login.instance) throw ApiFailure("服务端身份校验失败", 401)
        val updated = DeviceLogin(login.origin, persistentProfile(result), pending.next)
        vault.save(updated)
        device = updated
        token = result.getString("token")
        accessUntil = result.getLong("accessUntil")
    }

    fun sessionProfile(response: JSONObject): Session {
        val user = response.getJSONObject("user")
        return Session(user.getString("name"), response.getString("organizationName"),
            user.getString("role"), user.optString("warehouseId"), response.optString("timezone", "UTC"))
    }

    suspend fun accountRequest(
        path: String, body: JSONObject? = null, version: Int? = null, authenticated: Boolean = true,
    ): JSONObject = withContext(Dispatchers.IO) {
        request(path, method = when { version != null -> "PUT"; body != null -> "POST"; else -> "GET" },
            body = body, version = version, authenticated = authenticated)
    }

    suspend fun logout() = withContext(Dispatchers.IO) {
        synchronized(this@SwiftApi) {
            try { request("/session", method = "DELETE") }
            catch (failure: ApiFailure) { if (failure.status != 0 && failure.status != 401) throw failure }
            vault.clear(address)
            forgetAccess()
        }
    }

    suspend fun summary(warehouse: String): JSONObject = withContext(Dispatchers.IO) {
        request("/summary?trendDays=30" + if (warehouse.isBlank()) "" else "&warehouseId=${encoded(warehouse)}")
    }

    suspend fun list(
        path: String, search: String = "", cursor: String = "", warehouse: String = "", limit: Int = 25, filters: Map<String, String> = emptyMap(),
    ): Listing =
        withContext(Dispatchers.IO) {
            val query = (listOf("q" to search, "after" to cursor, "warehouseId" to warehouse) + filters.toList())
                .filter { it.second.isNotBlank() }.joinToString("") { "&${it.first}=${encoded(it.second)}" }
            val response = request("$path?limit=$limit$query")
            Listing(response.getJSONArray("items").elements(), response.optString("nextCursor"), response.takeIf { it.has("from") })
        }

    suspend fun clock(): JSONObject = withContext(Dispatchers.IO) { request("/clock") }

    suspend fun product(id: String): JSONObject = withContext(Dispatchers.IO) { request("/products/$id") }

    suspend fun receiving(id: String): JSONObject = withContext(Dispatchers.IO) { request("/suppliers/$id/receiving-accounts") }

    suspend fun document(id: String): JSONObject = withContext(Dispatchers.IO) { request("/documents/$id") }

    suspend fun finance(warehouse: String, group: String, filters: Map<String, String>): JSONObject = withContext(Dispatchers.IO) {
        val query = (filters + mapOf("warehouseId" to warehouse, "groupBy" to group))
            .filterValues(String::isNotBlank).entries.joinToString("&") { "${it.key}=${encoded(it.value)}" }
        request("/finance?$query")
    }

    suspend fun receiptStatement(warehouse: String, supplier: String, from: String, to: String, paper: String): JSONObject =
        withContext(Dispatchers.IO) {
            val query = listOf("warehouseId" to warehouse, "supplierId" to supplier, "from" to from, "to" to to, "paper" to paper)
                .joinToString("&") { "${it.first}=${encoded(it.second)}" }
            request("/finance/receipt-statement?$query")
        }

    suspend fun printDocument(id: String, paper: String, prices: Boolean, fields: Boolean, signature: Boolean): JSONObject = withContext(Dispatchers.IO) {
        request("/documents/$id/print?paper=${encoded(paper)}&prices=$prices&fields=$fields&signature=$signature")
    }

    suspend fun write(path: String, input: JSONObject, key: String, version: Int? = null): JSONObject =
        withContext(Dispatchers.IO) { request(path, method = if (version == null) "POST" else "PUT", body = input, key = key, version = version) }

    @Synchronized
    private fun request(
        path: String, method: String = "GET", body: JSONObject? = null, key: String? = null,
        version: Int? = null, authenticated: Boolean = true, cursor: String? = null,
    ): JSONObject {
        try {
            if (authenticated) ensureAccess()
            return try {
                exchange(path, method, body, key, version, access = if (authenticated) token else null, cursor = cursor)
            } catch (failure: ApiFailure) {
                if (!authenticated || failure.status != 401 || device == null) throw failure
                ensureAccess(force = true)
                exchange(path, method, body, key, version, access = token, cursor = cursor)
            }
        } catch (failure: ApiFailure) {
            val current = device
            if (failure.status == 0 && current?.offlineValid == false) {
                forgetAccess()
                throw ApiFailure("离线授权已到期，请连接服务器重新验证", 401)
            }
            if (method == "GET" && authenticated && current?.offlineValid == true &&
                (failure.status == 0 || failure.status in 502..504)) {
                cached(current, path)?.let { return it }
            }
            throw failure
        }
    }

    private fun cached(login: DeviceLogin, path: String): JSONObject? {
        val parts = path.substringBefore('?').trimStart('/').split('/')
        val kind = parts.first()
        if (kind == "clock") {
            val zone = login.profile.optString("timezone", "UTC")
            val estimate = Instant.ofEpochSecond(login.serverNow)
            return json("serverTime" to estimate.toString(), "timezone" to zone, "today" to estimate.atZone(ZoneId.of(zone)).toLocalDate().toString())
        }
        if (kind !in setOf("products", "warehouses", "suppliers", "inventory", "documents") || parts.size > 2) return null
        if (store.checkpoint(login.workspace).first.isBlank()) return null
        val items = store.items(login.workspace, kind)
        return if (parts.size == 2) items.firstOrNull { kind == "documents" && it.optString("id") == parts[1] } else offlineList(items, path)
    }

    suspend fun saveDraftAsync(id: String, draft: JSONObject) = withContext(Dispatchers.IO) { saveDraft(id, draft) }

    @Synchronized
    private fun saveDraft(id: String, draft: JSONObject) {
        val login = device ?: return
        if (!login.offlineValid && !status.value.online) return
        store.saveDraft(login.workspace, id, draft)
        updateStatus(login, status.value.online, status.value.issue)
    }

    suspend fun deleteDraftAsync(id: String) = withContext(Dispatchers.IO) { deleteDraft(id) }

    private fun deleteDraft(id: String) = synchronized(this) {
        val login = device ?: return@synchronized
        store.remove(login.workspace, id)
        updateStatus(login, status.value.online, status.value.issue)
    }

    suspend fun submitStock(id: String, body: JSONObject, draft: JSONObject): JSONObject = withContext(Dispatchers.IO) {
        synchronized(this@SwiftApi) {
            val login = device ?: return@synchronized request("/documents", "POST", body, id)
            if (!login.offlineValid && !status.value.online) throw ApiFailure("离线授权已到期，请重新验证", 401)
            val order = store.enqueue(login.workspace, id, body, draft)
            synchronizeLocked()
            if (status.value.orders.any { it.state in setOf("pending", "sending", "accepted") }) scheduleWorkspaceSync(context)
            val posted = store.items(login.workspace, "documents").firstOrNull { it.optString("clientDocumentId") == id }
            val next = store.orders(login.workspace).firstOrNull { it.id == id }
            posted ?: json("id" to id, "number" to order.number, "pending" to true,
                "issue" to next?.note.orEmpty())
        }
    }

    suspend fun backgroundSync(): Boolean {
        val session = synchronize() ?: run {
            restore() ?: return false
            synchronize() ?: return false
        }
        return session.canPost && syncStatus.value.orders.any { it.state in setOf("pending", "sending", "accepted") }
    }

    suspend fun synchronize(): Session? = withContext(Dispatchers.IO) { synchronized(this@SwiftApi) { synchronizeLocked() } }

    private fun updateStatus(login: DeviceLogin, online: Boolean, issue: String = "") {
        val checkpoint = store.checkpoint(login.workspace)
        status.value = SyncStatus(checkpoint.third, online, store.orders(login.workspace), issue, checkpoint.first)
    }

    private fun synchronizeLocked(): Session? {
        val login = device ?: return null
        try {
            probe(login)
            ensureAccess()
            val profile = request("/session")
            val current = requireNotNull(device)
            val previous = current.profile.getJSONObject("user")
            val user = profile.getJSONObject("user")
            if (previous.optString("role") != user.optString("role") || previous.optString("warehouseId") != user.optString("warehouseId")) {
                store.reset(login.workspace)
            }
            if (previous.toString() != user.toString()) {
                current.profile.put("user", user)
                vault.save(current)
            }
            pull(current)
            for (order in store.orders(current.workspace).filter { it.state == "pending" || it.state == "sending" }
                .sortedBy { if (it.payload.optJSONObject("production")?.optString("issueId").isNullOrEmpty()) 0 else 1 }) {
                if (user.optString("role") == "viewer" || user.optString("warehouseId").let { it.isNotBlank() && it != order.payload.optString("warehouseId") }) {
                    store.status(current.workspace, order.id, "blocked", "当前账号没有此仓库的过账权限")
                    continue
                }
                store.status(current.workspace, order.id, "sending")
                try {
                    request("/documents", "POST", order.payload, order.request, cursor = order.cursor.ifEmpty { store.checkpoint(current.workspace).first })
                    store.status(current.workspace, order.id, "accepted")
                } catch (failure: ApiFailure) {
                    when {
                        failure.code == "sync_history_changed" -> store.status(current.workspace, order.id, "review", failure.displayMessage())
                        failure.status in setOf(400, 403, 404, 409, 412, 422) -> store.status(current.workspace, order.id, "blocked",
                            if (failure.code == "document_number_taken") "此单号已被占用" else failure.displayMessage())
                        else -> throw failure
                    }
                }
            }
            pull(current)
            val active = requireNotNull(device)
            updateStatus(active, true)
            return sessionProfile(active.profile)
        } catch (failure: ApiFailure) {
            if (failure.status == 401) {
                forgetAccess()
                return null
            }
            if (!login.offlineValid) {
                forgetAccess()
                return null
            }
            updateStatus(login, false, failure.displayMessage())
            return sessionProfile(login.profile)
        }
    }

    private fun pull(login: DeviceLogin) {
        var checkpoint = store.checkpoint(login.workspace)
        do {
            val query = if (checkpoint.first.isEmpty()) "" else "?after=${encoded(checkpoint.first)}&scope=${encoded(checkpoint.second)}"
            val page = try { request("/sync$query") }
            catch (failure: ApiFailure) {
                if (failure.code !in setOf("sync_scope_changed", "sync_history_changed")) throw failure
                if (failure.code == "sync_history_changed") store.hold(login.workspace)
                store.reset(login.workspace)
                request("/sync")
            }
            if (page.getString("instanceId") != login.instance) throw ApiFailure("服务端实例已变化", 401)
            store.apply(login.workspace, page)
            checkpoint = store.checkpoint(login.workspace)
        } while (page.getBoolean("more"))
    }

    private fun exchange(
        path: String,
        method: String = "GET",
        body: JSONObject? = null,
        key: String? = null,
        version: Int? = null,
        origin: String = address,
        access: String? = null,
        cursor: String? = null,
        timeout: Int = 6000,
        network: Network? = selectedNetwork,
    ): JSONObject {
        if (origin.isBlank()) throw ApiFailure("请先配置服务端")
        val url = URI("$origin/api/v1$path").toURL()
        val connection = try {
            (network?.openConnection(url) ?: url.openConnection()) as HttpURLConnection
        } catch (_: IOException) {
            throw ApiFailure("无法连接服务端，请核对地址、证书及网络")
        }
        try {
            connection.requestMethod = method
            connection.connectTimeout = timeout
            connection.readTimeout = if (path.startsWith("/sync")) 60_000 else timeout
            connection.instanceFollowRedirects = false
            connection.useCaches = false
            connection.setRequestProperty("Accept", "application/json")
            connection.setRequestProperty("X-SwiftERP-Device-Session", "1")
            if (access != null) connection.setRequestProperty("Authorization", "Bearer $access")
            if (cursor != null) connection.setRequestProperty("X-SwiftERP-Sync-Cursor", cursor)
            if (key != null) connection.setRequestProperty("Idempotency-Key", key)
            if (version != null) connection.setRequestProperty("If-Match", "\"$version\"")
            if (body != null) {
                val content = body.toString().toByteArray(Charsets.UTF_8)
                connection.doOutput = true
                connection.setRequestProperty("Content-Type", "application/json")
                connection.setFixedLengthStreamingMode(content.size)
                connection.outputStream.use { it.write(content) }
            }
            val status = connection.responseCode
            if (status == 204) return JSONObject()
            val stream = if (status in 200..299) connection.inputStream else connection.errorStream
            val result = stream?.bufferedReader()?.use { reader ->
                val content = StringBuilder()
                val buffer = CharArray(4096)
                while (true) {
                    val count = reader.read(buffer)
                    if (count < 0) break
                    if (content.length + count > if (path.startsWith("/sync")) 67_108_864 else 1_048_576) throw ApiFailure("服务端响应超出可处理大小", status)
                    content.append(buffer, 0, count)
                }
                runCatching { JSONObject(content.toString()) }.getOrNull()
            }
            if (status !in 200..299 || result == null) {
                throw ApiFailure(result?.optString("message")?.ifEmpty { null } ?: "服务端响应异常", status,
                    result?.optString("requestId").orEmpty(), result?.optString("code").orEmpty())
            }
            return result
        } catch (error: ApiFailure) {
            throw error
        } catch (_: IOException) {
            throw ApiFailure("无法连接服务端，请核对地址、证书及网络")
        } finally {
            connection.disconnect()
        }
    }

    private fun encoded(value: String): String = URLEncoder.encode(value, "UTF-8")
}

internal class PendingWrite {
    private var fingerprint: String? = null
    private var key = ""

    fun key(path: String, body: JSONObject): String {
        val current = "$path\n$body"
        if (current != fingerprint) {
            fingerprint = current
            key = UUID.randomUUID().toString()
        }
        return key
    }
}
