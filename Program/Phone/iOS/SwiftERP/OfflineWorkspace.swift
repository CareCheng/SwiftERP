import Foundation
import Security
import SQLite3

struct DeviceGrant: Codable {
    var origin: String
    var instanceId: String
    var deviceId: String
    var refreshToken: String
    var nextRefreshToken: String?
    var organizationId: String
    var profile: Session
    var offlineUntil: Int64
    var serverTime: Int64
    var receivedAt: Int64

    var workspace: String { "\(instanceId)/\(organizationId)/\(profile.user.id)" }
    var serverNow: Int64 { serverTime + Int64(Date().timeIntervalSince1970) - receivedAt }
    var allowsOffline: Bool { serverNow >= serverTime - 60 && serverNow < offlineUntil }
}

enum DeviceVault {
    private static func query(_ origin: String) -> [String: Any] {
        [kSecClass as String: kSecClassGenericPassword, kSecAttrService as String: "com.swifterp.device-session",
         kSecAttrAccount as String: origin, kSecAttrSynchronizable as String: false]
    }

    static func load(_ origin: String) throws -> DeviceGrant? {
        var request = query(origin)
        request[kSecReturnData as String] = true
        request[kSecMatchLimit as String] = kSecMatchLimitOne
        var result: CFTypeRef?
        let status = SecItemCopyMatching(request as CFDictionary, &result)
        if status == errSecItemNotFound { return nil }
        guard status == errSecSuccess, let data = result as? Data else {
            throw APIFailure(message: "设备凭据暂时不可用，请解锁设备。")
        }
        return try JSONDecoder().decode(DeviceGrant.self, from: data)
    }

    static func save(_ grant: DeviceGrant) throws {
        let data = try JSONEncoder().encode(grant)
        let request = query(grant.origin)
        let status = SecItemUpdate(request as CFDictionary, [kSecValueData as String: data] as CFDictionary)
        if status == errSecItemNotFound {
            var entry = request
            entry[kSecValueData as String] = data
            entry[kSecAttrAccessible as String] = kSecAttrAccessibleAfterFirstUnlockThisDeviceOnly
            guard SecItemAdd(entry as CFDictionary, nil) == errSecSuccess else {
                throw APIFailure(message: "无法保存设备会话")
            }
        } else if status != errSecSuccess {
            throw APIFailure(message: "无法保存设备会话")
        }
    }

    static func clear(_ origin: String) throws {
        let result = SecItemDelete(query(origin) as CFDictionary)
        guard result == errSecSuccess || result == errSecItemNotFound else {
            throw APIFailure(message: "无法移除设备会话")
        }
    }
}

func localDocumentID() -> String { UUID().uuidString.lowercased() }

func refreshSecret() -> String {
    (0..<32).map { _ in String(format: "%02x", UInt8.random(in: 0...255)) }.joined()
}

private func randomNumber(kind: String) -> String {
    let alphabet = Array("0123456789ABCDEFGHJKMNPQRSTVWXYZ")
    let groups = (0..<4).map { _ in String((0..<4).map { _ in alphabet[Int.random(in: alphabet.indices)] }) }
    return ([kind == "receipt" ? "RK" : "CK"] + groups).joined(separator: "-")
}

struct ProductionDraft: Codable, Equatable {
    var issueId: String? = nil
    var number: String? = nil
    var item: StockRecord? = nil
}

struct LocalDraft: Codable, Equatable {
    struct Line: Codable, Equatable {
        let item: StockRecord
        let quantity, price, serial: String
        let fields: [CustomEntry]
        let locked: Int
        var batchNumber: String? = nil
    }
    let type, date, dueDate, note: String
    let supplier, warehouse: StockRecord?
    let lines: [Line]
    var production: ProductionDraft? = nil
    var output: StockRecord? = nil
    var fee: String? = nil
    var outputBatch: String? = nil
}

struct LocalOrder: Identifiable {
    let id, number, state, note, payload, draft, request, cursor: String
    var form: LocalDraft? { try? JSONDecoder().decode(LocalDraft.self, from: Data(draft.utf8)) }
}

struct WorkspaceSync {
    var time = ""
    var online = false
    var orders: [LocalOrder] = []
    var issue = ""
    var cursor = ""
}

@MainActor
final class OfflineWorkspace {
    private let database: OpaquePointer

    init() throws {
        let support = try FileManager.default.url(for: .applicationSupportDirectory, in: .userDomainMask, appropriateFor: nil, create: true)
        var directory = support.appendingPathComponent("SwiftERP-Workspaces", isDirectory: true)
        try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true,
            attributes: [.protectionKey: FileProtectionType.completeUntilFirstUserAuthentication])
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try directory.setResourceValues(values)
        var connection: OpaquePointer?
        guard sqlite3_open_v2(directory.appendingPathComponent("workspace.sqlite3").path, &connection,
            SQLITE_OPEN_READWRITE | SQLITE_OPEN_CREATE | SQLITE_OPEN_FULLMUTEX, nil) == SQLITE_OK,
              let connection else {
            sqlite3_close(connection)
            throw APIFailure(message: "无法打开本地工作区")
        }
        database = connection
        try execute("""
            PRAGMA journal_mode=WAL;
            PRAGMA synchronous=FULL;
            PRAGMA busy_timeout=5000;
            CREATE TABLE IF NOT EXISTS checkpoint(workspace TEXT PRIMARY KEY,cursor TEXT NOT NULL,scope TEXT NOT NULL,synced TEXT NOT NULL);
            CREATE TABLE IF NOT EXISTS records(workspace TEXT,kind TEXT,id TEXT,data TEXT NOT NULL,PRIMARY KEY(workspace,kind,id));
            CREATE TABLE IF NOT EXISTS orders(workspace TEXT,id TEXT,number TEXT NOT NULL,state TEXT NOT NULL,note TEXT NOT NULL,
              payload TEXT NOT NULL,draft TEXT NOT NULL,request TEXT NOT NULL,cursor TEXT NOT NULL,created TEXT NOT NULL,PRIMARY KEY(workspace,id));
            """)
        if try rows("PRAGMA user_version", columns: 1).first?.first == "0" {
            try transaction {
                try execute("DELETE FROM records; DELETE FROM checkpoint; PRAGMA user_version=1;")
            }
        }
    }

    isolated deinit { sqlite3_close(database) }

    private func execute(_ sql: String) throws {
        guard sqlite3_exec(database, sql, nil, nil, nil) == SQLITE_OK else { throw databaseError() }
    }

    private func databaseError() -> APIFailure { APIFailure(message: "本地工作区读写失败，请检查设备存储。") }

    private func rows(_ sql: String, _ parameters: String..., columns: Int = 0) throws -> [[String]] {
        var statement: OpaquePointer?
        guard sqlite3_prepare_v2(database, sql, -1, &statement, nil) == SQLITE_OK, let statement else { throw databaseError() }
        defer { sqlite3_finalize(statement) }
        let transient = unsafeBitCast(-1, to: sqlite3_destructor_type.self)
        for (index, value) in parameters.enumerated() {
            guard sqlite3_bind_text(statement, Int32(index + 1), value, -1, transient) == SQLITE_OK else { throw databaseError() }
        }
        var result: [[String]] = []
        var status = sqlite3_step(statement)
        while status == SQLITE_ROW {
            result.append((0..<columns).map { index in
                sqlite3_column_text(statement, Int32(index)).map { String(cString: $0) } ?? ""
            })
            status = sqlite3_step(statement)
        }
        guard status == SQLITE_DONE else { throw databaseError() }
        return result
    }

    private func transaction(_ work: () throws -> Void) throws {
        try execute("BEGIN IMMEDIATE")
        do {
            try work()
            try execute("COMMIT")
        } catch {
            try? execute("ROLLBACK")
            throw error
        }
    }

    func checkpoint(_ workspace: String) throws -> (cursor: String, scope: String, time: String) {
        guard let value = try rows("SELECT cursor,scope,synced FROM checkpoint WHERE workspace=?", workspace, columns: 3).first
        else { return ("", "", "") }
        return (value[0], value[1], value[2])
    }

    func reset(_ workspace: String) throws {
        try transaction {
            _ = try rows("DELETE FROM records WHERE workspace=?", workspace)
            _ = try rows("DELETE FROM checkpoint WHERE workspace=?", workspace)
        }
    }

    func apply(_ page: [String: Any], workspace: String) throws {
        guard let cursor = page["cursor"] as? String, let scope = page["scope"] as? String,
              let time = page["serverTime"] as? String, let records = page["records"] as? [[String: Any]] else {
            throw APIFailure(message: "服务端同步数据格式异常")
        }
        try transaction {
            if page["snapshot"] as? Bool == true {
                _ = try rows("DELETE FROM records WHERE workspace=?", workspace)
            }
            for record in records {
                guard let kind = record["kind"] as? String, let id = record["id"] as? String else { throw databaseError() }
                if let data = record["data"] as? [String: Any] {
                    let raw = try JSONSerialization.data(withJSONObject: data)
                    _ = try rows("INSERT OR REPLACE INTO records VALUES(?,?,?,?)", workspace, kind, id, String(decoding: raw, as: UTF8.self))
                    if kind == "documents", let localID = data["clientDocumentId"] as? String {
                        _ = try rows("""
                            UPDATE orders SET state='confirmed',payload='{}',draft='{}',request='',cursor='',note=''
                            WHERE workspace=? AND id=? AND state IN ('pending','sending','accepted','review')
                            """, workspace, localID)
                    }
                } else {
                    _ = try rows("DELETE FROM records WHERE workspace=? AND kind=? AND id=?", workspace, kind, id)
                }
            }
            _ = try rows("INSERT OR REPLACE INTO checkpoint VALUES(?,?,?,?)", workspace, cursor, scope, time)
        }
    }

    func items(_ workspace: String, _ kind: String) throws -> [[String: Any]] {
        try rows("SELECT data FROM records WHERE workspace=? AND kind=? ORDER BY id DESC", workspace, kind, columns: 1).map {
            guard let item = try JSONSerialization.jsonObject(with: Data($0[0].utf8)) as? [String: Any] else { throw databaseError() }
            return item
        }
    }

    func orders(_ workspace: String, id: String? = nil) throws -> [LocalOrder] {
        let projection = "SELECT id,number,state,note,payload,draft,request,cursor FROM orders WHERE workspace=?"
        let result: [[String]]
        if let id { result = try rows(projection + " AND id=?", workspace, id, columns: 8) }
        else { result = try rows(projection + " AND state<>'confirmed' ORDER BY created,id", workspace, columns: 8) }
        return result.map { LocalOrder(id: $0[0], number: $0[1], state: $0[2], note: $0[3], payload: $0[4],
                draft: $0[5], request: $0[6], cursor: $0[7]) }
    }

    func saveDraft(_ workspace: String, id: String, draft: LocalDraft) throws {
        let data = String(decoding: try JSONEncoder().encode(draft), as: UTF8.self)
        _ = try rows("""
          INSERT INTO orders VALUES(?,?,'','draft','','{}',?,'','',?)
          ON CONFLICT(workspace,id) DO UPDATE SET draft=excluded.draft WHERE orders.state IN ('draft','blocked','review')
          """, workspace, id, data, Date().ISO8601Format())
    }

    func enqueue(_ workspace: String, id: String, fields: [String: Any], draft: LocalDraft) throws -> String {
        let previous = try orders(workspace, id: id).first
        if let previous, !["draft", "blocked", "review"].contains(previous.state) { return previous.number }
        let number: String
        if let previous, !previous.number.isEmpty, previous.note != "此单号已被占用" { number = previous.number }
        else { number = randomNumber(kind: draft.type) }
        var body = fields
        body["clientDocumentId"] = id
        body["number"] = number
        let previousBody = previous.flatMap { try? JSONSerialization.jsonObject(with: Data($0.payload.utf8)) as? [String: Any] }
        body["clientRecordedAt"] = previousBody?["clientRecordedAt"] ?? Date().ISO8601Format()
        let payload = String(decoding: try JSONSerialization.data(withJSONObject: body), as: UTF8.self)
        let form = String(decoding: try JSONEncoder().encode(draft), as: UTF8.self)
        _ = try rows("""
            INSERT INTO orders VALUES(?,?,?,'pending','',?,?,?,?,?)
            ON CONFLICT(workspace,id) DO UPDATE SET number=excluded.number,state='pending',note='',payload=excluded.payload,
              draft=excluded.draft,request=excluded.request,cursor=excluded.cursor
            WHERE orders.state IN ('draft','blocked','review')
            """, workspace, id, number, payload, form, localDocumentID(), try checkpoint(workspace).cursor, Date().ISO8601Format())
        return number
    }

    func status(_ workspace: String, id: String, state: String, note: String = "") throws {
        _ = try rows("UPDATE orders SET state=?,note=? WHERE workspace=? AND id=? AND state<>'confirmed'", state, note, workspace, id)
    }

    func hold(_ workspace: String) throws {
        _ = try rows("""
            UPDATE orders SET state='review',note='服务端历史已变更，请核对实物和原单再提交'
            WHERE workspace=? AND state IN ('pending','sending','accepted')
            """, workspace)
    }

    func remove(_ workspace: String, id: String) throws {
        _ = try rows("DELETE FROM orders WHERE workspace=? AND id=? AND state IN ('draft','blocked','review')", workspace, id)
    }
}

private func matchesDocument(_ item: [String: Any], _ params: [String: String]) -> Bool {
    func value(_ key: String) -> String { item[key] as? String ?? "" }
    let production = !value("productionOutputSkuId").isEmpty || !value("productionIssueId").isEmpty
    let register = params["register"] ?? ""
    if !register.isEmpty && !(register == "production" ? production : value("type") == register && !production) { return false }
    if let status = params["status"], !status.isEmpty, value("reversedById").isEmpty != (status == "posted") { return false }
    let batch = params["batchId"] ?? ""
    let number = params["batchNumber"] ?? ""
    guard !batch.isEmpty || !number.isEmpty else { return true }
    return (item["lines"] as? [[String: Any]] ?? []).contains { line in
        let id = line["batchId"] as? String ?? ""
        if !batch.isEmpty && !id.isEmpty { return id == batch }
        return !number.isEmpty && line["skuId"] as? String == params["skuId"] && line["batchNumber"] as? String == number
    }
}

func localListing(_ items: [[String: Any]], kind: String, params: [String: String]) -> [String: Any] {
    let limit = min(max(Int(params["limit"] ?? "") ?? 25, 1), 100)
    let grouped = kind == "inventory" && params["view"] == "batches"
    let filtered = items.lazy.filter { item in
        func value(_ key: String) -> String { item[key] as? String ?? "" }
        func matches(_ key: String) -> Bool { (params[key] ?? "").isEmpty || value(key) == params[key] }
        let warehouse = params["warehouseId"] ?? ""
        let barcode = params["barcode"] ?? ""
        let day = value("businessDate")
        return (grouped || (params["after"] ?? "").isEmpty || value("id") < (params["after"] ?? "")) &&
            (warehouse.isEmpty || ["products", "suppliers"].contains(kind) || value(kind == "warehouses" ? "id" : "warehouseId") == warehouse) &&
            (barcode.isEmpty || value("barcode") == barcode || value("productBarcode") == barcode) &&
            matches("supplierId") && matches("type") &&
            (kind == "documents" ? matchesDocument(item, params) : matches("skuId") && matches("batchId")) &&
            (kind != "inventory" || (params["valuation"] ?? "").isEmpty || (item["priced"] as? Bool == true) == (params["valuation"] == "priced")) &&
            ((params["itemKind"] ?? "").isEmpty || value(kind == "products" ? "kind" : "itemKind") == params["itemKind"]) &&
            ((params["from"] ?? "").isEmpty || day >= (params["from"] ?? "")) &&
            ((params["to"] ?? "").isEmpty || day <= (params["to"] ?? "")) &&
            (params["withSupplier"] != "true" || !value("supplierId").isEmpty) &&
            (params["outstanding"] != "true" || (Decimal(string: value("outstanding")) ?? 0) > 0) &&
            ((params["q"] ?? "").isEmpty || String(describing: item).localizedCaseInsensitiveContains(params["q"] ?? ""))
    }
    let after = params["after"] ?? ""
    let rows = grouped ? inventoryBatches(Array(filtered)).filter { after.isEmpty || ($0["id"] as? String ?? "") < after } : Array(filtered.prefix(limit + 1))
    let page = Array(rows.prefix(limit))
    var result: [String: Any] = ["items": page]
    if rows.count > limit { result["nextCursor"] = page.last?["id"] }
    return result
}

private func inventoryBatches(_ rows: [[String: Any]]) -> [[String: Any]] {
    let groups = Dictionary(grouping: rows.filter { ($0["batchId"] as? String ?? "") != "" }) {
        ($0["batchId"] as? String ?? "") + ($0["warehouseId"] as? String ?? "")
    }
    return groups.keys.sorted(by: >).compactMap { id in
        guard let members = groups[id], var row = members.first else { return nil }
        func sum(_ field: String) -> Decimal {
            members.reduce(0) { $0 + (Decimal(string: $1[field] as? String ?? "", locale: Locale(identifier: "en_US_POSIX")) ?? 0) }
        }
        let receipts = Set(members.compactMap { $0["receiptId"] as? String })
        row["id"] = id
        row["quantity"] = NSDecimalNumber(decimal: sum("quantity")).stringValue
        let money = NSDecimalNumber(decimal: sum("stockValue")).stringValue.split(separator: ".", maxSplits: 1)
        let fraction = money.count > 1 ? String(money[1]) : ""
        row["stockValue"] = "\(money[0]).\(fraction.padding(toLength: 2, withPad: "0", startingAt: 0))"
        row["priced"] = members.allSatisfy { $0["priced"] as? Bool == true }
        row["sourceCount"] = members.count
        row["receiptCount"] = receipts.count
        row["businessDate"] = members.compactMap { $0["businessDate"] as? String }.max()
        row["supplierId"] = ""
        row["serial"] = ""
        row["serialLabel"] = ""
        if receipts.count != 1 {
            row["receiptId"] = ""
            row["receiptNumber"] = ""
        }
        if Set(members.map { $0["supplier"] as? String ?? "" }).count != 1 {
            row["supplier"] = ""
        }
        if Set(members.map { $0["productionIssueId"] as? String ?? "" }).count != 1 {
            row.removeValue(forKey: "productionIssueId")
            row.removeValue(forKey: "productionIssueNumber")
        }
        return row
    }
}
