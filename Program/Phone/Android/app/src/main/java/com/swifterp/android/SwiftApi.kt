package com.swifterp.android

import android.content.Context
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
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

internal data class Listing(val items: List<JSONObject>, val next: String)

internal fun json(vararg fields: Pair<String, Any>): JSONObject = JSONObject().apply {
    fields.forEach { (key, value) -> put(key, value) }
}

internal fun JSONArray.elements(): List<JSONObject> = List(length()) { getJSONObject(it) }

internal class SwiftApi(context: Context) {
    private val preferences = context.getSharedPreferences("swifterp_settings", Context.MODE_PRIVATE)
    @Volatile private var token: String? = null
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

    suspend fun configure(raw: String): String = withContext(Dispatchers.IO) {
        val checked = canonical(raw)
        val response = request("/health", origin = checked, authenticated = false)
        if (response.optString("service") != "SwiftERP" || response.optInt("apiVersion") != 1) {
            throw ApiFailure("该地址未运行兼容的 SwiftERP 服务")
        }
        if (checked != address) {
            if (!preferences.edit().putString("server", checked).commit()) {
                throw ApiFailure("无法保存服务端地址")
            }
            token = null
            address = checked
        }
        checked
    }

    suspend fun login(username: String, password: String): JSONObject = accountRequest(
        "/session", json("username" to username, "password" to password, "client" to "app"), authenticated = false,
    )

    fun acceptSession(response: JSONObject): Session {
        token = response.getString("token").takeIf { it.length == 64 } ?: throw ApiFailure("服务端会话无效")
        return sessionProfile(response)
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
        request("/session", method = "DELETE")
        token = null
    }

    suspend fun summary(warehouse: String): JSONObject = withContext(Dispatchers.IO) {
        request("/summary" + if (warehouse.isBlank()) "" else "?warehouseId=${encoded(warehouse)}")
    }

    suspend fun list(
        path: String, search: String = "", cursor: String = "", warehouse: String = "", limit: Int = 25, filters: Map<String, String> = emptyMap(),
    ): Listing =
        withContext(Dispatchers.IO) {
            val query = (listOf("q" to search, "after" to cursor, "warehouseId" to warehouse) + filters.toList())
                .filter { it.second.isNotBlank() }.joinToString("") { "&${it.first}=${encoded(it.second)}" }
            val response = request("$path?limit=$limit$query")
            Listing(response.getJSONArray("items").elements(), response.optString("nextCursor"))
        }

    suspend fun clock(): JSONObject = withContext(Dispatchers.IO) { request("/clock") }

    suspend fun product(id: String): JSONObject = withContext(Dispatchers.IO) { request("/products/$id") }

    suspend fun receiving(id: String): JSONObject = withContext(Dispatchers.IO) { request("/suppliers/$id/receiving-accounts") }

    suspend fun document(id: String): JSONObject = withContext(Dispatchers.IO) { request("/documents/$id") }

    suspend fun finance(warehouse: String, from: String, to: String): JSONObject = withContext(Dispatchers.IO) {
        request("/finance?warehouseId=${encoded(warehouse)}&from=${encoded(from)}&to=${encoded(to)}")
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

    private fun request(
        path: String,
        method: String = "GET",
        body: JSONObject? = null,
        key: String? = null,
        version: Int? = null,
        origin: String = address,
        authenticated: Boolean = true,
    ): JSONObject {
        if (origin.isBlank()) throw ApiFailure("请先配置服务端")
        val session = if (authenticated) token ?: throw ApiFailure("请登录后继续", 401) else null
        val connection = URI("$origin/api/v1$path").toURL().openConnection() as HttpURLConnection
        try {
            connection.requestMethod = method
            connection.connectTimeout = 10_000
            connection.readTimeout = 15_000
            connection.instanceFollowRedirects = false
            connection.useCaches = false
            connection.setRequestProperty("Accept", "application/json")
            if (session != null) connection.setRequestProperty("Authorization", "Bearer $session")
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
                    if (content.length + count > 1_048_576) throw ApiFailure("服务端响应超出可处理大小", status)
                    content.append(buffer, 0, count)
                }
                runCatching { JSONObject(content.toString()) }.getOrNull()
            }
            if (status !in 200..299 || result == null) {
                if (status == 401 && authenticated && token == session) token = null
                throw ApiFailure(result?.optString("message")?.ifEmpty { null } ?: "服务端响应异常", status,
                    result?.optString("requestId").orEmpty(), result?.optString("code").orEmpty())
            }
            if (authenticated && (address != origin || token != session)) throw ApiFailure("当前会话已切换")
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
