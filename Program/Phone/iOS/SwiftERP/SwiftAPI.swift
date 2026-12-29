import Foundation
import Observation

struct APIFailure: LocalizedError, Decodable {
    var message: String
    var status: Int = 0
    var requestId: String?
    var code: String?

    enum CodingKeys: CodingKey { case message, requestId, code }

    var errorDescription: String? {
        if let requestId { return "\(message)\n请求编号 \(requestId)" }
        return message
    }
}

struct Session: Codable, Equatable {
    struct Member: Codable, Equatable {
        let id, username, name: String
        let version: Int
        let role: String
        let warehouseId: String
    }

    let user: Member
    let organizationName: String
    let timezone: String

    var administrator: Bool { user.role == "admin" }
    var canPost: Bool { user.role != "viewer" }
}

struct CustomEntry: Codable, Equatable {
    var name = ""
    var type = "text"
    var value = ""
    var options: [String]?
    var scan: Bool?

    var displayedValue: String {
        if type == "switch" && value == "true" { return "开启" }
        if type == "switch" && value == "false" { return "关闭" }
        return value
    }

    var payload: [String: Any] {
        var values: [String: Any] = ["name": name, "type": type, "value": value, "options": options ?? []]
        if scan == true { values["scan"] = true }
        return values
    }
}

struct ServerClock: Decodable {
    let serverTime: String
    let today: String
}

struct StockLine: Identifiable, Codable, Equatable {
    let batchId: String?
    let id, skuId, code, name, unit, quantity, balanceAfter, unitPrice, amount: String
    let sourceDocumentId, sourceNumber, sourceSupplier, serialLabel, serial: String
    let batchNumber: String?
    let customFields: [CustomEntry]
}

struct RelatedShipment: Identifiable, Codable, Equatable {
    let id, number, businessDate: String
    let reversed: Bool
}

struct DocumentAmendment: Codable, Equatable {
    let version: Int
    let actor, reason, amendedAt: String
}

struct FinancialAmounts: Decodable {
    let receipts, shipments, shipmentCost, grossProfit, payments: String
    let unpricedReceipts, incompleteShipments: Int
}

struct FinancialBucket: Identifiable, Decodable {
    let from, to: String
    let amounts: FinancialAmounts
    var id: String { from }

    private enum CodingKeys: String, CodingKey { case from, to }

    init(from decoder: Decoder) throws {
        let fields = try decoder.container(keyedBy: CodingKeys.self)
        from = try fields.decode(String.self, forKey: .from)
        to = try fields.decode(String.self, forKey: .to)
        amounts = try FinancialAmounts(from: decoder)
    }
}

struct FinancialReport: Decodable {
    let currency, from, to, timezone, stockValue, outstanding: String
    let unpricedBalances: Int
    let totals: FinancialAmounts
    let periods: [FinancialBucket]?
}

struct FinancialLedger<Row: Decodable>: Decodable {
    let items: [Row]
    let nextCursor: String?
    let from, to, timezone, currency: String
}

struct FinancialMovement: Identifiable, Decodable {
    let id, documentId, number, type, status, businessDate, warehouse, supplier: String
    let name, code, unit, serial, quantity, unitPrice, amount, shipmentCost: String
    let purpose: String?
}

struct FinancialPayment: Identifiable, Decodable {
    let id, documentId, number, settlementNumber, businessDate, supplier, warehouse: String
    let method, reference, amount, status: String
}

struct PrintableDocument: Identifiable, Decodable {
    let title, html: String
    var id: String { title }
}

struct ReceivingAccount: Codable, Identifiable {
    var id = UUID()
    var method = "bank"
    var name = ""
    var account = ""
    var bank = ""
    var qr = ""
    var preferred = false
    var disabled = false

    enum CodingKeys: String, CodingKey {
        case method, name, account, bank, qr, disabled
        case preferred = "default"
    }

    var payload: [String: Any] {
        ["method": method, "name": name, "account": account, "bank": bank, "qr": qr, "default": preferred, "disabled": disabled]
    }
}

struct ReceivingDetails: Decodable {
    let version: Int
    let accounts: [ReceivingAccount]
}

struct ProductVariant: Decodable {
    var id: String?
    var code: String?
    var specification = ""
    var barcode = ""

    var payload: [String: Any] { ["id": id ?? "", "specification": specification, "barcode": barcode] }
}

struct ProductProfile: Decodable {
    let item: StockRecord
    let variants: [ProductVariant]
}

struct ProductionItem: Codable, Equatable {
    let id: String
    let name, code, unit, specification, serialLabel: String
    let receiptFields: [CustomEntry]

    var record: StockRecord {
        StockRecord(id: id, name: name, code: code, unit: unit, specification: specification,
                    serialLabel: serialLabel, receiptFields: receiptFields)
    }
}

enum ItemKind: String, CaseIterable {
    case goods, material, finished

    var label: String {
        switch self {
        case .goods: "普通商品"
        case .material: "原材料"
        case .finished: "成品"
        }
    }
}

struct StockRecord: Identifiable, Codable, Equatable {
    let id: String
    var name: String?
    var code: String?
    var unit: String?
    var address: String?
    var specification: String?
    var barcode: String?
    var productBarcode: String?
    var settlementNumber: String?
    var receivingName: String?
    var receivingTail: String?
    var quantity: String?
    var warehouse: String?
    var number: String?
    var type: String?
    var businessDate: String?
    var actor: String?
    var note: String?
    var reversesId: String?
    var reversedById: String?

    var postedAt: String?
    var postingSequence: Int64?
    var supplier: String?
    var supplierId: String?
    var contact: String?
    var phone: String?
    var outstanding: String?
    var paid: String?
    var amount: String?
    var stockValue: String?
    var dueDate: String?
    var reference: String?
    var customFields: [CustomEntry]?
    var version: Int?
    var lines: [StockLine]?
    var amendments: [DocumentAmendment]?
    var relatedShipments: [RelatedShipment]?
    var warehouseId: String?
    var receiptId: String?
    var receiptNumber: String?
    var priced: Bool?
    var skuId: String?
    var serialLabel: String?
    var serial: String?
    var receiptFields: [CustomEntry]?
    var method: String?
    var kind: String?
    var itemKind: String?
    var batchId: String?
    var batchNumber: String?
    var sourceCount: Int?
    var receiptCount: Int?
    var productionOutputSkuId: String?
    var productionItem: ProductionItem?
    var productionIssueId: String?
    var productionIssueNumber: String?
    var productionReceiptId: String?
    var productionReceiptNumber: String?
    var productionCost: String?
    var processingCost: String?

    var isProduction: Bool { productionOutputSkuId != nil || productionIssueId != nil }

    var catalogName: String {
        if let specification, !specification.isEmpty { return "\(name ?? "")（\(specification)）" }
        return name ?? ""
    }

    var nameAndCode: String { [name, code].compactMap { $0 }.joined(separator: " · ") }
}

struct RecordPage: Decodable {
    let items: [StockRecord]
    let nextCursor: String?
}

struct Summary: Decodable {
    struct Activity: Identifiable, Decodable {
        let date: String
        let receipts, shipments, reversals: Int
        let receiptAmount, shipmentAmount, paymentAmount: String
        var id: String { date }
    }

    struct Document: Identifiable, Decodable {
        let id, number, type, businessDate, warehouse, supplier, amount: String
        let reversed: Bool
    }

    let businessDate, currency, stockValue, outstanding: String
    let stocked, unpricedBalances, outstandingDocuments: Int
    let activity: [Activity]
    let recent: [Document]
}

struct WriteResult: Decodable {
    let id: String
    let number: String?
    let pending: Bool?
    let issue: String?

    var postingLabel: String {
        if let issue, !issue.isEmpty { return "待处理" }
        return pending == true ? "已保存，等待过账" : "已过账"
    }
}

struct ResponseEmpty: Decodable {}

private final class RedirectPolicy: NSObject, URLSessionTaskDelegate {
    func urlSession(
        _ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
        newRequest request: URLRequest, completionHandler: @escaping @Sendable (URLRequest?) -> Void
    ) {
        completionHandler(nil)
    }
}

@MainActor @Observable
final class SwiftAPI {
    private(set) var address: String
    private(set) var session: Session?
    private let transport: URLSession
    private(set) var sync = WorkspaceSync()
    private(set) var unlockRequired = false
    private(set) var restoreMessage: String?
    @ObservationIgnored private var device: DeviceGrant?
    @ObservationIgnored private var access: String?
    @ObservationIgnored private var accessUntil: Int64 = 0
    @ObservationIgnored private var store: OfflineWorkspace?
    @ObservationIgnored private var renewing: Task<Void, Error>?
    @ObservationIgnored private var synchronizing: Task<Void, Never>?

    init() {
        self.address = UserDefaults.standard.string(forKey: "swifterp.server")
            .flatMap { try? Self.canonical($0) } ?? ""
        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = 15
        config.timeoutIntervalForResource = 65
        config.httpShouldSetCookies = false
        config.requestCachePolicy = .reloadIgnoringLocalCacheData
        transport = URLSession(configuration: config, delegate: RedirectPolicy(), delegateQueue: nil)
    }

    private static func canonical(_ raw: String) throws -> String {
        let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        guard var parts = URLComponents(string: trimmed),
              parts.scheme?.lowercased() == "https",
              let host = parts.host?.lowercased(), !host.isEmpty,
              parts.user == nil, parts.password == nil, parts.query == nil, parts.fragment == nil,
              parts.percentEncodedPath.isEmpty || parts.percentEncodedPath == "/",
              parts.port.map({ 1...65535 ~= $0 }) ?? true
        else {
            throw APIFailure(message: "请输入 HTTPS 服务端地址，仅包含主机名和可选端口")
        }
        parts.scheme = "https"
        parts.host = host
        parts.path = ""
        if parts.port == 443 { parts.port = nil }
        guard let result = parts.url?.absoluteString else {
            throw APIFailure(message: "服务端地址格式无效")
        }
        return result
    }

    func configure(_ raw: String) async throws {
        let checked = try Self.canonical(raw)
        let health = try decode(ServiceHealth.self, from: await exchange("/health", origin: checked, timeout: 3))
        try health.validate()
        if checked != address {
            clearAccess()
            address = checked
            UserDefaults.standard.set(checked, forKey: "swifterp.server")
        }
    }

    func signIn(_ username: String, password: String) async throws -> SignInReply {
        try await request("/session", method: "POST",
            fields: ["username": username, "password": password, "client": "app"], authenticated: false)
    }

    func accept(_ reply: SignInReply) throws {
        guard let token = reply.token, token.count == 64 else { throw APIFailure(message: "服务端会话无效") }
        let profile = try profile(from: reply)
        if let refresh = reply.refreshToken {
            let grant = try grant(from: reply, profile: profile, refresh: refresh)
            try DeviceVault.save(grant)
            device = grant
            accessUntil = reply.accessUntil ?? 0
            updateSync(grant, online: false)
        }
        access = token
        session = profile
        unlockRequired = false
        restoreMessage = nil
        Task { await synchronize() }
    }

    private func profile(from reply: SignInReply) throws -> Session {
        guard let user = reply.user, let organization = reply.organizationName, let timezone = reply.timezone else {
            throw APIFailure(message: "服务端会话无效")
        }
        return Session(user: user, organizationName: organization, timezone: timezone)
    }

    private func grant(from reply: SignInReply, profile: Session, refresh: String) throws -> DeviceGrant {
        guard let instance = reply.instanceId, let device = reply.deviceId, let organization = reply.organizationId,
              let offline = reply.offlineUntil, let server = reply.serverTime else { throw APIFailure(message: "设备会话格式无效") }
        return DeviceGrant(origin: address, instanceId: instance, deviceId: device, refreshToken: refresh,
            organizationId: organization, profile: profile, offlineUntil: offline, serverTime: server,
            receivedAt: Int64(Date().timeIntervalSince1970))
    }

    func refreshProfile(_ reply: SignInReply) throws {
        let next = try profile(from: reply)
        if var device, device.profile != next {
            if next.user.role != device.profile.user.role || next.user.warehouseId != device.profile.user.warehouseId {
                try localStore().reset(device.workspace)
            }
            device.profile = next
            try DeviceVault.save(device)
            self.device = device
        }
        session = next
    }

    private func localStore() throws -> OfflineWorkspace {
        if let store { return store }
        let database = try OfflineWorkspace()
        store = database
        return database
    }

    private func clearAccess() {
        renewing?.cancel()
        renewing = nil
        device = nil
        access = nil
        session = nil
        sync = WorkspaceSync()
    }

    func restore(offlineUnlocked: Bool = false) async {
        guard session == nil, !address.isEmpty else { return }
        do {
            guard let saved = try DeviceVault.load(address) else { return }
            device = saved
            do {
                try await ensureAccess()
                unlockRequired = false
                restoreMessage = nil
            } catch let failure as APIFailure where (failure.status == 0 || (502...504).contains(failure.status)) && saved.allowsOffline && address == saved.origin {
                if offlineUnlocked {
                    device = saved
                    session = saved.profile
                    unlockRequired = false
                    restoreMessage = nil
                    updateSync(saved, online: false, issue: "离线")
                } else {
                    device = nil
                    unlockRequired = true
                    restoreMessage = "请解锁设备以打开离线工作区。"
                }
            }
        } catch let failure as APIFailure where failure.status == 401 {
            restoreMessage = failure.message
        } catch {
            if !Task.isCancelled { restoreMessage = error.localizedDescription }
        }
    }

    private struct ServiceHealth: Decodable {
        let service: String
        let apiVersion: Int
        let syncVersion: Int?
        let instanceId: String?

        func validate() throws {
            guard service == "SwiftERP", apiVersion == 1 else {
                throw APIFailure(message: "该地址未运行兼容的 SwiftERP 服务")
            }
            guard (syncVersion ?? 0) >= 2 else {
                throw APIFailure(message: "请先升级 SwiftERP 服务端以使用批次与生产作业", status: 409)
            }
        }
    }

    private func probe(_ grant: DeviceGrant) async throws {
        let result = try decode(ServiceHealth.self, from: await exchange("/health", origin: grant.origin, timeout: 3))
        guard address == grant.origin, device?.deviceId == grant.deviceId else { throw CancellationError() }
        if result.instanceId != grant.instanceId {
            try DeviceVault.clear(grant.origin)
            clearAccess()
            throw APIFailure(message: "服务端实例已变化，原工作区已锁定", status: 401)
        }
        try result.validate()
    }

    private func ensureAccess(force: Bool = false) async throws {
        guard let device else {
            if access == nil { throw APIFailure(message: "请登录后继续", status: 401) }
            return
        }
        if !force, access != nil, device.serverNow < accessUntil - 5 { return }
        if let renewing { try await renewing.value; return }
        let job = Task { try await rotate(device) }
        renewing = job
        defer { renewing = nil }
        try await job.value
    }

    private func rotate(_ original: DeviceGrant) async throws {
        try await probe(original)
        var pending = original
        let next = pending.nextRefreshToken ?? refreshSecret()
        pending.nextRefreshToken = next
        try DeviceVault.save(pending)
        device = pending
        let reply: SignInReply
        do {
            let payload = try JSONEncoder().encode(["deviceId": pending.deviceId,
                "refreshToken": pending.refreshToken, "nextRefreshToken": next])
            reply = try decode(SignInReply.self, from: await exchange("/session/refresh", method: "POST", body: payload, origin: pending.origin))
        } catch let failure as APIFailure where failure.status == 401 {
            if address == pending.origin, device?.deviceId == pending.deviceId {
                try DeviceVault.clear(pending.origin)
                clearAccess()
            }
            throw failure
        }
        guard address == pending.origin, device?.deviceId == pending.deviceId, !Task.isCancelled else { throw CancellationError() }
        guard reply.instanceId == pending.instanceId else { throw APIFailure(message: "服务端身份校验失败", status: 401) }
        let profile = try profile(from: reply)
        let grant = try grant(from: reply, profile: profile, refresh: next)
        if profile.user.warehouseId != original.profile.user.warehouseId || profile.user.role != original.profile.user.role {
            try localStore().reset(grant.workspace)
        }
        try DeviceVault.save(grant)
        device = grant
        access = reply.token
        accessUntil = reply.accessUntil ?? 0
        session = profile
        updateSync(grant, online: true)
    }

    func accountRequest<T: Decodable>(_ path: String, fields: [String: Any]? = nil,
                                      version: Int? = nil, authenticated: Bool = true) async throws -> T {
        let body = try fields.map { try JSONSerialization.data(withJSONObject: $0) }
        return try await request(path, method: version != nil ? "PUT" : body == nil ? "GET" : "POST",
            body: body, version: version, authenticated: authenticated)
    }

    func signOut() async throws {
        do {
            let _: ResponseEmpty = try await request("/session", method: "DELETE")
        } catch let failure as APIFailure where failure.status == 0 || failure.status == 401 {}
        try DeviceVault.clear(address)
        clearAccess()
    }

    func summary(warehouse: String) async throws -> Summary {
        try await request("/summary", query: businessQuery(["warehouseId": warehouse, "trendDays": "30"]))
    }

    func list(_ path: String, search: String = "", cursor: String = "", warehouse: String = "",
              filters: [String: String] = [:], limit: Int = 25) async throws -> RecordPage {
        let query = filters.merging(["q": search, "after": cursor, "warehouseId": warehouse, "limit": String(limit)]) { _, value in value }
        return try await request(path, query: businessQuery(query))
    }

    func product(_ id: String) async throws -> ProductProfile {
        try await request("/products/\(id)")
    }

    func receiving(_ id: String) async throws -> ReceivingDetails {
        try await request("/suppliers/\(id)/receiving-accounts")
    }

    func document(_ id: String) async throws -> StockRecord {
        try await request("/documents/\(id)")
    }

    func finance(warehouse: String, group: String, filters: [String: String]) async throws -> FinancialReport {
        let query = filters.merging(["warehouseId": warehouse, "groupBy": group]) { _, value in value }
        return try await request("/finance", query: businessQuery(query))
    }

    func ledger<Row: Decodable>(_ path: String, warehouse: String, search: String, cursor: String,
                                filters: [String: String]) async throws -> FinancialLedger<Row> {
        let query = filters.merging(["warehouseId": warehouse, "q": search, "after": cursor, "limit": "15"]) { _, value in value }
        return try await request(path, query: businessQuery(query))
    }

    private func businessQuery(_ values: [String: String]) -> [URLQueryItem] {
        values.filter { !$0.value.isEmpty }.map { URLQueryItem(name: $0.key, value: $0.value) }
    }

    func clock() async throws -> ServerClock { try await request("/clock") }

    func receiptStatement(warehouse: String, supplier: String, from: String, to: String, paper: String) async throws -> PrintableDocument {
        let query = ["warehouseId": warehouse, "supplierId": supplier, "from": from, "to": to, "paper": paper]
            .filter { !$0.value.isEmpty }.map { URLQueryItem(name: $0.key, value: $0.value) }
        return try await request("/finance/receipt-statement", query: query)
    }

    func printable(_ id: String, paper: String, prices: Bool, fields: Bool, signature: Bool) async throws -> PrintableDocument {
        let query = ["paper": paper, "prices": String(prices), "fields": String(fields), "signature": String(signature)]
            .map { URLQueryItem(name: $0.key, value: $0.value) }
        return try await request("/documents/\(id)/print", query: query)
    }

    func write(_ path: String, _ fields: [String: Any], key: String, version: Int? = nil) async throws -> WriteResult {
        let body = try JSONSerialization.data(withJSONObject: fields)
        return try await request(path, method: version == nil ? "POST" : "PUT", body: body, key: key, version: version)
    }

    func saveDraft(id: String, draft: LocalDraft) throws {
        guard let device, device.allowsOffline || access != nil else { return }
        try localStore().saveDraft(device.workspace, id: id, draft: draft)
        updateSync(device, online: sync.online, issue: sync.issue)
    }

    func removeDraft(id: String) throws {
        guard let device else { return }
        try localStore().remove(device.workspace, id: id)
        updateSync(device, online: sync.online, issue: sync.issue)
    }

    func submitStock(id: String, fields: [String: Any], draft: LocalDraft) async throws -> WriteResult {
        guard let device else { return try await write("/documents", fields, key: id) }
        guard device.allowsOffline || access != nil else { throw APIFailure(message: "离线授权已到期，请连接服务器", status: 401) }
        let number = try localStore().enqueue(device.workspace, id: id, fields: fields, draft: draft)
        updateSync(device, online: sync.online)
        await synchronize()
        if let confirmed = try localStore().items(device.workspace, "documents").first(where: { $0["clientDocumentId"] as? String == id }),
           let posted = confirmed["id"] as? String {
            return WriteResult(id: posted, number: confirmed["number"] as? String, pending: false, issue: nil)
        }
        let issue = try localStore().orders(device.workspace).first { $0.id == id }?.note
        return WriteResult(id: id, number: number, pending: true, issue: issue)
    }

    func synchronize() async {
        if let synchronizing { await synchronizing.value; return }
        guard let device else { return }
        let job = Task { await syncWorkspace(device) }
        synchronizing = job
        await job.value
        synchronizing = nil
    }

    private func updateSync(_ device: DeviceGrant, online: Bool, issue: String = "") {
        do {
            let local = try localStore()
            let checkpoint = try local.checkpoint(device.workspace)
            sync = WorkspaceSync(time: checkpoint.time, online: online,
                orders: try local.orders(device.workspace), issue: issue, cursor: checkpoint.cursor)
        } catch { sync = WorkspaceSync(online: online, issue: error.localizedDescription) }
    }

    private func syncWorkspace(_ start: DeviceGrant) async {
        do {
            try await probe(start)
            try await ensureAccess()
            let current: SignInReply = try await request("/session")
            try refreshProfile(current)
            guard let device, device.deviceId == start.deviceId else { return }
            let local = try localStore()
            try await pull(device, local: local)
            let pending = try local.orders(device.workspace).filter { $0.state == "pending" || $0.state == "sending" }
            for order in pending.filter({ $0.form?.production?.issueId == nil }) + pending.filter({ $0.form?.production?.issueId != nil }) {
                guard self.device?.deviceId == device.deviceId, !Task.isCancelled else { return }
                let user = device.profile.user
                let payload = Data(order.payload.utf8)
                let fields = try JSONSerialization.jsonObject(with: payload) as? [String: Any]
                if user.role == "viewer" || !user.warehouseId.isEmpty && fields?["warehouseId"] as? String != user.warehouseId {
                    try local.status(device.workspace, id: order.id, state: "blocked", note: "当前账号没有此仓库的过账权限")
                    continue
                }
                try local.status(device.workspace, id: order.id, state: "sending")
                do {
                    let cursor = order.cursor.isEmpty ? try local.checkpoint(device.workspace).cursor : order.cursor
                    let _: WriteResult = try await request("/documents", method: "POST", body: payload, key: order.request, cursor: cursor)
                    try local.status(device.workspace, id: order.id, state: "accepted")
                } catch let failure as APIFailure where [400, 403, 404, 409, 412, 422].contains(failure.status) {
                    let message = failure.code == "document_number_taken" ? "此单号已被占用" : failure.localizedDescription
                    try local.status(device.workspace, id: order.id, state: failure.code == "sync_history_changed" ? "review" : "blocked", note: message)
                }
            }
            try await pull(device, local: local)
            if let active = self.device, active.deviceId == device.deviceId { updateSync(active, online: true) }
        } catch {
            guard let device, device.deviceId == start.deviceId, !Task.isCancelled else { return }
            if !device.allowsOffline || (error as? APIFailure)?.status == 401 { clearAccess() }
            else { updateSync(device, online: false, issue: error.localizedDescription) }
        }
    }

    private func pull(_ device: DeviceGrant, local: OfflineWorkspace) async throws {
        while !Task.isCancelled {
            let cursor = try local.checkpoint(device.workspace)
            let query = cursor.cursor.isEmpty ? [] : businessQuery(["after": cursor.cursor, "scope": cursor.scope])
            var data: Data
            do {
                data = try await network("/sync", query: query)
            } catch let failure as APIFailure where ["sync_history_changed", "sync_scope_changed"].contains(failure.code ?? "") {
                if failure.code == "sync_history_changed" { try local.hold(device.workspace) }
                try local.reset(device.workspace)
                data = try await network("/sync")
            }
            guard self.device?.deviceId == device.deviceId else { throw CancellationError() }
            guard let page = try JSONSerialization.jsonObject(with: data) as? [String: Any],
                  page["instanceId"] as? String == device.instanceId else { throw APIFailure(message: "同步实例不一致") }
            try local.apply(page, workspace: device.workspace)
            if page["more"] as? Bool != true { return }
        }
    }

    private func cached(_ path: String, query: [URLQueryItem], grant: DeviceGrant) throws -> Data? {
        if path == "/clock" {
            var calendar = Calendar(identifier: .gregorian)
            calendar.timeZone = TimeZone(identifier: grant.profile.timezone) ?? .gmt
            let date = Date(timeIntervalSince1970: TimeInterval(grant.serverNow))
            let day = calendar.dateComponents([.year, .month, .day], from: date)
            let businessDate = String(format: "%04d-%02d-%02d", day.year ?? 0, day.month ?? 0, day.day ?? 0)
            return try JSONSerialization.data(withJSONObject: ["serverTime": date.ISO8601Format(), "timezone": grant.profile.timezone, "today": businessDate])
        }
        let parts = path.split(separator: "/").map(String.init)
        guard let kind = parts.first, ["warehouses","products","suppliers","inventory","documents"].contains(kind), parts.count <= 2
        else { return nil }
        let local = try localStore()
        guard try !local.checkpoint(grant.workspace).cursor.isEmpty else { return nil }
        let items = try local.items(grant.workspace, kind)
        if parts.count == 2 {
            guard kind == "documents", let row = items.first(where: { $0["id"] as? String == parts[1] }) else { return nil }
            return try JSONSerialization.data(withJSONObject: row)
        }
        let params = Dictionary(query.map { ($0.name, $0.value ?? "") }, uniquingKeysWith: { _, value in value })
        return try JSONSerialization.data(withJSONObject: localListing(items, kind: kind, params: params))
    }

    private func decode<T: Decodable>(_ type: T.Type, from data: Data) throws -> T {
        do { return try JSONDecoder().decode(T.self, from: data) }
        catch { throw APIFailure(message: "服务端响应格式异常") }
    }

    private func request<T: Decodable>(
        _ path: String, method: String = "GET", query: [URLQueryItem] = [], fields: [String: String]? = nil,
        body: Data? = nil, key: String? = nil, version: Int? = nil, authenticated: Bool = true,
        cursor: String? = nil
    ) async throws -> T {
        let payload = try body ?? fields.map { try JSONEncoder().encode($0) }
        do {
            let data: Data
            if authenticated { data = try await network(path, method: method, query: query, body: payload, key: key, version: version, cursor: cursor) }
            else { data = try await exchange(path, method: method, query: query, body: payload) }
            return try decode(T.self, from: data)
        } catch let failure as APIFailure where authenticated && method == "GET" && (failure.status == 0 || (502...504).contains(failure.status)) {
            if let device {
                guard device.allowsOffline else {
                    clearAccess()
                    throw APIFailure(message: "离线授权已到期，请连接服务器重新验证", status: 401)
                }
                if let data = try cached(path, query: query, grant: device) { return try decode(T.self, from: data) }
            }
            throw failure
        }
    }

    private func network(
        _ path: String, method: String = "GET", query: [URLQueryItem] = [], body: Data? = nil, key: String? = nil,
        version: Int? = nil, cursor: String? = nil
    ) async throws -> Data {
        try await ensureAccess()
        let origin = address
        let active = device?.deviceId
        let initial = access
        let deadline: TimeInterval = path == "/sync" ? 60 : 8
        do {
            let result = try await exchange(path, method: method, query: query, body: body, key: key, version: version,
                origin: origin, access: initial, cursor: cursor, timeout: deadline)
            guard origin == address, active == device?.deviceId else { throw CancellationError() }
            return result
        } catch let failure as APIFailure where failure.status == 401 && origin == address && active == device?.deviceId {
            guard device != nil else { clearAccess(); throw failure }
            if initial == access { try await ensureAccess(force: true) }
            let result = try await exchange(path, method: method, query: query, body: body, key: key, version: version,
                origin: origin, access: access, cursor: cursor, timeout: deadline)
            guard origin == address, active == device?.deviceId else { throw CancellationError() }
            return result
        }
    }

    private func exchange(
        _ path: String, method: String = "GET", query: [URLQueryItem] = [], body: Data? = nil, key: String? = nil,
        version: Int? = nil, origin: String? = nil, access: String? = nil, cursor: String? = nil, timeout: TimeInterval = 8
    ) async throws -> Data {
        let endpoint = origin ?? address
        guard !endpoint.isEmpty, var components = URLComponents(string: endpoint) else {
            throw APIFailure(message: "请先配置服务端")
        }
        components.path = "/api/v1" + path
        components.queryItems = query.isEmpty ? nil : query
        guard let url = components.url else { throw APIFailure(message: "请求地址无效") }
        var request = URLRequest(url: url, timeoutInterval: timeout)
        request.httpMethod = method
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        request.setValue("1", forHTTPHeaderField: "X-SwiftERP-Device-Session")
        if let access { request.setValue("Bearer \(access)", forHTTPHeaderField: "Authorization") }
        if let key { request.setValue(key, forHTTPHeaderField: "Idempotency-Key") }
        if let cursor { request.setValue(cursor, forHTTPHeaderField: "X-SwiftERP-Sync-Cursor") }
        if let version { request.setValue("\"\(version)\"", forHTTPHeaderField: "If-Match") }
        if let body {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = body
        }
        let data: Data
        let response: URLResponse
        do {
            (data, response) = try await transport.data(for: request)
        } catch {
            if Task.isCancelled { throw CancellationError() }
            throw APIFailure(message: "无法连接服务端，请核对地址、证书及网络")
        }
        guard let http = response as? HTTPURLResponse else { throw APIFailure(message: "服务端响应无效") }
        guard (200..<300).contains(http.statusCode) else {
            var failure = (try? JSONDecoder().decode(APIFailure.self, from: data)) ?? APIFailure(message: "服务端响应异常")
            failure.status = http.statusCode
            throw failure
        }
        return http.statusCode == 204 ? Data("{}".utf8) : data
    }
}
