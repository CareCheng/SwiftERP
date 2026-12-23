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

struct Session: Decodable {
    struct Member: Decodable {
        let id, username, name: String
        let version: Int
        let role: String
        let warehouseId: String
    }

    let token: String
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

    var displayedValue: String {
        if type == "switch" && value == "true" { return "开启" }
        if type == "switch" && value == "false" { return "关闭" }
        return value
    }

    var payload: [String: Any] { ["name": name, "type": type, "value": value, "options": options ?? []] }
}

struct ServerClock: Decodable {
    let serverTime: String
    let today: String
}

struct StockLine: Identifiable, Decodable {
    let id, skuId, code, name, unit, quantity, balanceAfter, unitPrice, amount: String
    let sourceDocumentId, sourceNumber, sourceSupplier, serialLabel, serial: String
    let customFields: [CustomEntry]
}

struct RelatedShipment: Identifiable, Decodable {
    let id, number, businessDate: String
    let reversed: Bool
}

struct DocumentAmendment: Decodable {
    let version: Int
    let actor, reason, amendedAt: String
}

struct FinancialDay: Decodable {
    let date, receipts, shipments, shipmentCost, grossProfit, payments: String
    let unpricedReceipts, incompleteShipments: Int
}

struct FinancialReport: Decodable {
    let currency, from, to, today, timezone, updatedAt, stockValue, outstanding: String
    let unpricedBalances: Int
    let totals: FinancialDay
    let days: [FinancialDay]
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

struct StockRecord: Identifiable, Decodable {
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
    let products: Int
    let warehouses: Int
    let stocked: Int
    let today: Int
}

struct WriteResult: Decodable {
    let id: String
    let number: String?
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

    init() {
        self.address = UserDefaults.standard.string(forKey: "swifterp.server")
            .flatMap { try? Self.canonical($0) } ?? ""
        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = 15
        config.timeoutIntervalForResource = 20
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
        struct Health: Decodable { let service: String; let apiVersion: Int }
        let checked = try Self.canonical(raw)
        let health: Health = try await request("/health", origin: checked, authenticated: false)
        guard health.service == "SwiftERP", health.apiVersion == 1 else {
            throw APIFailure(message: "该地址未运行兼容的 SwiftERP 服务")
        }
        if checked != address {
            session = nil
            address = checked
            UserDefaults.standard.set(checked, forKey: "swifterp.server")
        }
    }

    func signIn(_ username: String, password: String) async throws -> SignInReply {
        try await request("/session", method: "POST",
            fields: ["username": username, "password": password, "client": "app"], authenticated: false)
    }

    func accept(_ reply: SignInReply) throws {
        guard let token = reply.token, token.count == 64, let user = reply.user,
              let organization = reply.organizationName, let timezone = reply.timezone
        else { throw APIFailure(message: "服务端会话无效") }
        session = Session(token: token, user: user, organizationName: organization, timezone: timezone)
    }

    func refreshProfile(_ reply: SignInReply) throws {
        guard let current = session, let user = reply.user else { throw APIFailure(message: "账户资料无效") }
        session = Session(token: current.token, user: user, organizationName: current.organizationName, timezone: current.timezone)
    }

    func accountRequest<T: Decodable>(_ path: String, fields: [String: Any]? = nil,
                                      version: Int? = nil, authenticated: Bool = true) async throws -> T {
        let body = try fields.map { try JSONSerialization.data(withJSONObject: $0) }
        return try await request(path, method: version != nil ? "PUT" : body == nil ? "GET" : "POST",
            body: body, version: version, authenticated: authenticated)
    }

    func signOut() async throws {
        let _: ResponseEmpty = try await request("/session", method: "DELETE")
        session = nil
    }

    func summary(warehouse: String) async throws -> Summary {
        try await request("/summary", query: warehouse.isEmpty ? [] : [.init(name: "warehouseId", value: warehouse)])
    }

    func list(_ path: String, search: String = "", cursor: String = "", warehouse: String = "",
              filters: [String: String] = [:], limit: Int = 25) async throws -> RecordPage {
        let query = filters.merging(["q": search, "after": cursor, "warehouseId": warehouse, "limit": String(limit)]) { _, value in value }
            .filter { !$0.value.isEmpty }
            .map { URLQueryItem(name: $0.key, value: $0.value) }
        return try await request(path, query: query)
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

    func finance(warehouse: String, from: String, to: String) async throws -> FinancialReport {
        let query = ["warehouseId": warehouse, "from": from, "to": to]
            .filter { !$0.value.isEmpty }.map { URLQueryItem(name: $0.key, value: $0.value) }
        return try await request("/finance", query: query)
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

    private func request<T: Decodable>(
        _ path: String, method: String = "GET", query: [URLQueryItem] = [], fields: [String: String]? = nil,
        body: Data? = nil, key: String? = nil, version: Int? = nil, origin: String? = nil, authenticated: Bool = true
    ) async throws -> T {
        let endpoint = origin ?? address
        guard !endpoint.isEmpty, var components = URLComponents(string: endpoint) else {
            throw APIFailure(message: "请先配置服务端")
        }
        let token = authenticated ? session?.token : nil
        if authenticated && token == nil { throw APIFailure(message: "请登录后继续", status: 401) }

        components.path = "/api/v1" + path
        components.queryItems = query.isEmpty ? nil : query
        guard let url = components.url else { throw APIFailure(message: "请求地址无效") }
        var request = URLRequest(url: url)
        request.httpMethod = method
        request.setValue("application/json", forHTTPHeaderField: "Accept")
        if let token { request.setValue("Bearer \(token)", forHTTPHeaderField: "Authorization") }
        if let key { request.setValue(key, forHTTPHeaderField: "Idempotency-Key") }
        if let version { request.setValue("\"\(version)\"", forHTTPHeaderField: "If-Match") }
        let content = try body ?? fields.map { try JSONEncoder().encode($0) }
        if let content {
            request.setValue("application/json", forHTTPHeaderField: "Content-Type")
            request.httpBody = content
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
        if authenticated && (session?.token != token || address != endpoint) {
            throw APIFailure(message: "当前会话已切换")
        }

        if http.statusCode == 401 && authenticated { session = nil }
        guard (200..<300).contains(http.statusCode) else {
            var failure = (try? JSONDecoder().decode(APIFailure.self, from: data)) ?? APIFailure(message: "服务端响应异常")
            failure.status = http.statusCode
            throw failure
        }
        do {
            return try JSONDecoder().decode(T.self, from: http.statusCode == 204 ? Data("{}".utf8) : data)
        } catch {
            throw APIFailure(message: "服务端响应格式异常")
        }
    }
}
