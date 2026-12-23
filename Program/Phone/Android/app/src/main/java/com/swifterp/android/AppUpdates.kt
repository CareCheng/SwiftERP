package com.swifterp.android

import android.content.Context
import android.os.SystemClock
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.Checkbox
import androidx.compose.material3.Text
import androidx.compose.foundation.layout.Row
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.net.URL
import javax.net.ssl.HttpsURLConnection

internal data class AppRelease(val version: String, val notes: String)

internal class AppUpdates(context: Context) {
    private val preferences = context.getSharedPreferences("app-updates", Context.MODE_PRIVATE)
    var candidates by mutableStateOf(preferences.getBoolean("candidates", false))
        private set
    var available by mutableStateOf<AppRelease?>(null)
        private set
    var checking by mutableStateOf(false)
        private set
    var message by mutableStateOf<String?>(null)
        private set
    private var lastAttempt: Long? = null

    suspend fun changeChannel(value: Boolean) {
        candidates = value
        preferences.edit().putBoolean("candidates", value).apply()
        available = null
        check(manual = true)
    }

    suspend fun check(manual: Boolean = false) {
        if (checking) return
        val now = SystemClock.elapsedRealtime()
        if (!manual && lastAttempt?.let { now - it < CHECK_INTERVAL } == true) return
        lastAttempt = now
        checking = true
        message = null
        try {
            available = withContext(Dispatchers.IO) { latest(candidates) }
            if (manual && available == null) message = "当前应用已是渠道内的最新版本"
        } catch (cancelled: CancellationException) {
            lastAttempt = null
            throw cancelled
        } catch (_: Exception) {
            if (manual) message = "暂时无法读取官方版本信息"
        } finally {
            checking = false
        }
    }

    private fun latest(includeCandidates: Boolean): AppRelease? {
        val root = "https://github.com/CareCheng/SwiftERP/releases"
        val tag = if (includeCandidates) {
            val releases = JSONArray(get("https://api.github.com/repos/CareCheng/SwiftERP/releases?per_page=20"))
            (0 until releases.length()).asSequence().map(releases::getJSONObject)
                .filter { !it.optBoolean("draft") && it.optBoolean("prerelease") }
                .map { it.getString("tag_name") }.firstOrNull { tagPattern.matches(it) }
        } else null
        val directory = if (tag == null) "$root/latest/download" else "$root/download/$tag"
        val manifest = JSONObject(get("$directory/client-updates.json"))
        val version = manifest.getString("version")
        kotlin.check(tagPattern.matches(version) && (tag == null && !version.contains("-") || tag == version))
        val build = manifest.getJSONObject("android").getInt("build")
        return if (build > BuildConfig.VERSION_CODE) AppRelease(version, manifest.optString("notes")) else null
    }

    private fun get(address: String): String {
        val connection = URL(address).openConnection() as HttpsURLConnection
        connection.connectTimeout = 8_000
        connection.readTimeout = 8_000
        connection.setRequestProperty("User-Agent", "SwiftERP")
        try {
            kotlin.check(connection.responseCode == 200)
            return connection.inputStream.use { input ->
                val buffer = ByteArray(8192)
                val output = ByteArrayOutputStream()
                while (true) {
                    val size = input.read(buffer)
                    if (size < 0) break
                    kotlin.check(output.size() + size <= 1_048_576)
                    output.write(buffer, 0, size)
                }
                output.toString("UTF-8")
            }
        } finally {
            connection.disconnect()
        }
    }

    private companion object {
        const val CHECK_INTERVAL = 6 * 60 * 60 * 1_000L
        val tagPattern = Regex("""v\d+\.\d+\.\d+(-rc\.[1-9]\d*)?""")
    }
}

@Composable
internal fun AboutPopup(updates: AppUpdates, close: () -> Unit) {
    val scope = rememberCoroutineScope()
    Popup("关于 SwiftERP", close) {
        Card {
            Text("当前版本 ${BuildConfig.VERSION_NAME}（${BuildConfig.VERSION_CODE}）")
            Row(verticalAlignment = Alignment.CenterVertically) {
                Checkbox(updates.candidates, { enabled -> scope.launch { updates.changeChannel(enabled) } },
                    enabled = !updates.checking)
                Text("检查发布候选")
            }
            updates.available?.let {
                Text("发现新版本 ${it.version}")
                if (it.notes.isNotBlank()) Text(it.notes)
            }
            updates.message?.let { Text(it) }
            Action(if (updates.checking) "正在检查…" else "检查更新", enabled = !updates.checking,
                modifier = Modifier.fillMaxWidth()) { scope.launch { updates.check(manual = true) } }
        }
    }
}
