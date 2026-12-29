package com.swifterp.android

import android.content.ContentValues
import android.content.Context
import android.database.sqlite.SQLiteDatabase
import android.database.sqlite.SQLiteOpenHelper
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import org.json.JSONArray
import org.json.JSONObject
import java.security.KeyStore
import java.security.SecureRandom
import java.time.Instant
import java.util.UUID
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

internal data class DeviceLogin(
    val origin: String, val profile: JSONObject, val refresh: String, val next: String = "",
) {
    val instance get() = profile.getString("instanceId")
    val workspace get() = "$instance/${profile.getString("organizationId")}/${profile.getJSONObject("user").getString("id")}"
    val serverNow get() = profile.getLong("serverTime") + Instant.now().epochSecond - profile.getLong("receivedAt")
    val offlineValid get() = serverNow in profile.getLong("serverTime") - 60 until profile.getLong("offlineUntil")
}

internal class DeviceVault(context: Context) {
    private val prefs = context.getSharedPreferences("device-session", Context.MODE_PRIVATE)

    private fun key(): SecretKey {
        val keystore = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        val alias = "SwiftERP device sessions"
        return (keystore.getKey(alias, null) as? SecretKey) ?: KeyGenerator.getInstance("AES", "AndroidKeyStore").run {
            init(KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE).build())
            generateKey()
        }
    }

    fun load(origin: String): DeviceLogin? {
        val bytes = prefs.getString(origin, null)?.let { Base64.decode(it, Base64.NO_WRAP) } ?: return null
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, bytes.copyOfRange(0, 12)))
        cipher.updateAAD(origin.toByteArray())
        val data = JSONObject(cipher.doFinal(bytes, 12, bytes.size - 12).decodeToString())
        return DeviceLogin(origin, data.getJSONObject("profile"), data.getString("refresh"), data.optString("next"))
    }

    fun save(login: DeviceLogin) {
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, key())
        cipher.updateAAD(login.origin.toByteArray())
        val content = json("profile" to login.profile, "refresh" to login.refresh, "next" to login.next)
        val encoded = Base64.encodeToString(cipher.iv + cipher.doFinal(content.toString().toByteArray()), Base64.NO_WRAP)
        if (!prefs.edit().putString(login.origin, encoded).commit()) throw ApiFailure("无法保存设备会话")
    }

    fun clear(origin: String) {
        if (!prefs.edit().remove(origin).commit()) throw ApiFailure("无法移除设备会话")
    }
}

internal fun localDocumentId(): String = UUID.randomUUID().toString()
internal fun rotationSecret(): String = ByteArray(32).also(SecureRandom()::nextBytes).joinToString("") { "%02x".format(it.toInt() and 255) }
private fun localDocumentNumber(kind: String): String {
    val alphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"
    val random = SecureRandom()
    val groups = List(4) { (1..4).map { alphabet[random.nextInt(alphabet.length)] }.joinToString("") }
    return (if (kind == "receipt") "RK-" else "CK-") + groups.joinToString("-")
}

internal data class OfflineOrder(
    val id: String, val number: String, val state: String, val note: String,
    val payload: JSONObject, val draft: JSONObject, val request: String, val cursor: String,
)

internal data class SyncStatus(val time: String = "", val online: Boolean = false, val orders: List<OfflineOrder> = emptyList(), val issue: String = "", val cursor: String = "")

internal class OfflineWorkspace(context: Context) : SQLiteOpenHelper(context, "workspaces.sqlite3", null, 2) {
    init { setWriteAheadLoggingEnabled(true) }

    override fun onConfigure(db: SQLiteDatabase) {
        db.execSQL("PRAGMA synchronous=FULL")
    }

    override fun onCreate(db: SQLiteDatabase) {
        db.execSQL("CREATE TABLE checkpoint (workspace TEXT PRIMARY KEY, cursor TEXT NOT NULL, scope TEXT NOT NULL, synced TEXT NOT NULL)")
        db.execSQL("CREATE TABLE records (workspace TEXT, kind TEXT, id TEXT, data TEXT NOT NULL, PRIMARY KEY(workspace,kind,id))")
        db.execSQL("""CREATE TABLE orders (workspace TEXT, id TEXT, number TEXT NOT NULL, state TEXT NOT NULL, note TEXT NOT NULL,
            payload TEXT NOT NULL, draft TEXT NOT NULL, request TEXT NOT NULL, cursor TEXT NOT NULL, created INTEGER NOT NULL,
            PRIMARY KEY(workspace,id))""")
    }

    override fun onUpgrade(db: SQLiteDatabase, oldVersion: Int, newVersion: Int) {
        check(oldVersion == 1 && newVersion == 2)
        db.execSQL("DELETE FROM records")
        db.execSQL("DELETE FROM checkpoint")
    }

    fun checkpoint(workspace: String): Triple<String, String, String> =
        readableDatabase.rawQuery("SELECT cursor,scope,synced FROM checkpoint WHERE workspace=?", arrayOf(workspace)).use {
            if (it.moveToFirst()) Triple(it.getString(0), it.getString(1), it.getString(2)) else Triple("", "", "")
        }

    fun reset(workspace: String) = writableDatabase.run {
        beginTransaction()
        try {
            delete("records", "workspace=?", arrayOf(workspace))
            delete("checkpoint", "workspace=?", arrayOf(workspace))
            setTransactionSuccessful()
        } finally { endTransaction() }
    }

    fun apply(workspace: String, page: JSONObject) = writableDatabase.run {
        beginTransaction()
        try {
            if (page.getBoolean("snapshot")) delete("records", "workspace=?", arrayOf(workspace))
            for (record in page.getJSONArray("records").elements()) {
                val kind = record.getString("kind")
                val id = record.getString("id")
                val data = record.optJSONObject("data")
                if (data == null) {
                    delete("records", "workspace=? AND kind=? AND id=?", arrayOf(workspace, kind, id))
                    continue
                }
                replaceOrThrow("records", null, values("workspace" to workspace, "kind" to kind, "id" to id, "data" to data.toString()))
                val localId = data.optString("clientDocumentId")
                if (kind == "documents" && localId.isNotBlank()) {
                    update("orders", values("state" to "confirmed", "payload" to "{}", "draft" to "{}",
                        "request" to "", "cursor" to "", "note" to ""),
                        "workspace=? AND id=? AND state IN ('pending','sending','accepted','review')", arrayOf(workspace, localId))
                }
            }
            replaceOrThrow("checkpoint", null, values("workspace" to workspace, "cursor" to page.getString("cursor"),
                "scope" to page.getString("scope"), "synced" to page.getString("serverTime")))
            setTransactionSuccessful()
        } finally { endTransaction() }
    }

    fun items(workspace: String, kind: String): List<JSONObject> =
        readableDatabase.rawQuery("SELECT data FROM records WHERE workspace=? AND kind=? ORDER BY id DESC", arrayOf(workspace, kind)).use {
            buildList { while (it.moveToNext()) add(JSONObject(it.getString(0))) }
        }

    fun orders(workspace: String, id: String? = null): List<OfflineOrder> {
        val filter = if (id == null) "state<>'confirmed'" else "id=?"
        val args = if (id == null) arrayOf(workspace) else arrayOf(workspace, id)
        return readableDatabase.rawQuery("""SELECT id,number,state,note,payload,draft,request,cursor FROM orders
            WHERE workspace=? AND $filter ORDER BY created,id""", args).use {
            buildList {
                while (it.moveToNext()) add(OfflineOrder(it.getString(0), it.getString(1), it.getString(2), it.getString(3),
                    JSONObject(it.getString(4)), JSONObject(it.getString(5)), it.getString(6), it.getString(7)))
            }
        }
    }

    @Synchronized
    fun saveDraft(workspace: String, id: String, draft: JSONObject) = writableDatabase.run {
        beginTransaction()
        try {
            execSQL("INSERT OR IGNORE INTO orders VALUES(?,?,'','draft','','{}',?,'','',?)",
                arrayOf<Any>(workspace, id, draft.toString(), System.currentTimeMillis()))
            update("orders", values("draft" to draft.toString()),
                "workspace=? AND id=? AND state IN ('draft','blocked','review')", arrayOf(workspace, id))
            setTransactionSuccessful()
        } finally { endTransaction() }
    }

    @Synchronized
    fun enqueue(workspace: String, id: String, payload: JSONObject, draft: JSONObject?): OfflineOrder {
        val previous = orders(workspace, id).firstOrNull()
        if (previous != null && previous.state !in setOf("draft", "blocked", "review")) return previous
        val number = previous?.number?.takeIf { it.isNotBlank() && previous.note != "此单号已被占用" }
            ?: localDocumentNumber(payload.getString("type"))
        val body = JSONObject(payload.toString()).apply {
            put("clientDocumentId", id)
            put("number", number)
            put("clientRecordedAt", previous?.payload?.optString("clientRecordedAt")?.takeIf { it.isNotBlank() } ?: Instant.now().toString())
        }
        val order = OfflineOrder(id, number, "pending", "", body, draft ?: previous?.draft ?: JSONObject(), localDocumentId(),
            checkpoint(workspace).first)
        val fields = values("workspace" to workspace, "id" to id, "number" to number, "state" to order.state,
            "note" to order.note, "payload" to body.toString(), "draft" to order.draft.toString(), "request" to order.request,
            "cursor" to order.cursor).apply { put("created", System.currentTimeMillis()) }
        writableDatabase.replaceOrThrow("orders", null, fields)
        return order
    }

    fun status(workspace: String, id: String, state: String, note: String = "") {
        writableDatabase.update("orders", values("state" to state, "note" to note), "workspace=? AND id=? AND state<>'confirmed'", arrayOf(workspace, id))
    }

    fun hold(workspace: String) {
        writableDatabase.execSQL("""UPDATE orders SET state='review',note='服务端历史已变更，请核对实物和原单再提交'
            WHERE workspace=? AND state IN ('pending','sending','accepted')""", arrayOf(workspace))
    }

    fun remove(workspace: String, id: String) {
        writableDatabase.delete("orders", "workspace=? AND id=? AND state IN ('draft','blocked','review')", arrayOf(workspace, id))
    }

    private fun values(vararg fields: Pair<String, String>) = ContentValues().apply { fields.forEach { (k, v) -> put(k, v) } }
}

private fun matchesDocument(row: JSONObject, query: Map<String, String>): Boolean {
    val production = row.isProduction()
    val register = query["register"].orEmpty()
    if (register.isNotEmpty() && !(if (register == "production") production else row.optString("type") == register && !production)) return false
    val status = query["status"].orEmpty()
    if (status.isNotEmpty() && row.optString("reversedById").isEmpty() != (status == "posted")) return false
    val batch = query["batchId"].orEmpty()
    val number = query["batchNumber"].orEmpty()
    if (batch.isEmpty() && number.isEmpty()) return true
    val lines = row.optJSONArray("lines") ?: return false
    return (0 until lines.length()).any {
        val line = lines.getJSONObject(it)
        val id = line.optString("batchId")
        if (batch.isNotEmpty() && id.isNotEmpty()) id == batch
        else number.isNotEmpty() && line.optString("skuId") == query["skuId"] && line.optString("batchNumber") == number
    }
}

internal fun offlineList(items: List<JSONObject>, rawPath: String): JSONObject {
    val query = java.net.URI("https://local$rawPath").rawQuery.orEmpty().split('&').mapNotNull { entry ->
        val pair = entry.split('=', limit = 2)
        if (pair.size == 2) pair[0] to java.net.URLDecoder.decode(pair[1], "UTF-8") else null
    }.toMap()
    val kind = rawPath.substringBefore('?').trimStart('/')
    val limit = query["limit"]?.toIntOrNull()?.coerceIn(1, 100) ?: 25
    fun matching(item: JSONObject, key: String) = query[key].isNullOrBlank() || item.optString(key) == query[key]
    val grouped = kind == "inventory" && query["view"] == "batches"
    val filtered = items.asSequence().filter {
        val id = it.getString("id")
        val day = it.optString("businessDate")
        val warehouse = query["warehouseId"].orEmpty()
        val barcode = query["barcode"].orEmpty()
        (grouped || query["after"].isNullOrEmpty() || id < query.getValue("after")) &&
            (warehouse.isEmpty() || kind in setOf("products", "suppliers") || (if (kind == "warehouses") id else it.optString("warehouseId")) == warehouse) &&
            (barcode.isEmpty() || it.optString("barcode") == barcode || it.optString("productBarcode") == barcode) &&
            matching(it, "supplierId") && matching(it, "type") &&
            (if (kind == "documents") matchesDocument(it, query) else matching(it, "skuId") && matching(it, "batchId")) &&
            (kind != "inventory" || query["valuation"].isNullOrEmpty() || it.optBoolean("priced") == (query["valuation"] == "priced")) &&
            (query["itemKind"].isNullOrBlank() || it.optString(if (kind == "products") "kind" else "itemKind") == query["itemKind"]) &&
            (query["from"].isNullOrBlank() || day >= query.getValue("from")) &&
            (query["to"].isNullOrBlank() || day <= query.getValue("to")) &&
            (query["withSupplier"] != "true" || it.optString("supplierId").isNotBlank()) &&
            (query["outstanding"] != "true" || (it.optString("outstanding").toBigDecimalOrNull()?.signum() ?: 0) > 0) &&
            it.toString().contains(query["q"].orEmpty(), ignoreCase = true)
    }
    val rows = if (grouped) inventoryBatches(filtered).asSequence()
        .filter { query["after"].isNullOrEmpty() || it.getString("id") < query.getValue("after") } else filtered
    val page = rows.take(limit + 1).toList()
    return json("items" to JSONArray(page.take(limit)),
        "nextCursor" to if (page.size > limit) page[limit - 1].getString("id") else "")
}

private fun inventoryBatches(rows: Sequence<JSONObject>): List<JSONObject> =
    rows.filter { it.optString("batchId").isNotEmpty() }.groupBy { it.getString("batchId") + it.getString("warehouseId") }
        .toSortedMap(compareByDescending { it }).map { (id, members) ->
            val first = members.first()
            val receipts = members.map { it.getString("receiptId") }.distinct()
            JSONObject(first.toString()).apply {
                put("id", id)
                put("quantity", members.sumOf { it.getString("quantity").toBigDecimal() }.stripTrailingZeros().toPlainString())
                put("stockValue", members.sumOf { it.getString("stockValue").toBigDecimal() }.setScale(2).toPlainString())
                put("priced", members.all { it.optBoolean("priced") })
                put("sourceCount", members.size)
                put("receiptCount", receipts.size)
                put("businessDate", members.maxOf { it.optString("businessDate") })
                put("supplierId", "")
                put("serial", "")
                put("serialLabel", "")
                if (receipts.size != 1) {
                    put("receiptId", "")
                    put("receiptNumber", "")
                }
                if (members.map { it.optString("supplier") }.distinct().size != 1) put("supplier", "")
                if (members.map { it.optString("productionIssueId") }.distinct().size != 1) {
                    remove("productionIssueId")
                    remove("productionIssueNumber")
                }
            }
        }
