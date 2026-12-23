import SwiftUI

@MainActor @Observable
final class AppUpdates {
    struct Available: Decodable {
        struct Build: Decodable { let build: Int }
        let version: String
        let notes: String
        let ios: Build
    }

    private struct Release: Decodable {
        let tag_name: String
        let draft: Bool
    }

    static let currentVersion = Bundle.main.object(forInfoDictionaryKey: "CFBundleShortVersionString") as? String ?? ""
    static let currentBuild = Int(Bundle.main.object(forInfoDictionaryKey: "CFBundleVersion") as? String ?? "") ?? 0
    private static let interval: TimeInterval = 6 * 60 * 60
    private static let tag = #/v[0-9]+\.[0-9]+\.[0-9]+(?:-rc\.[1-9][0-9]*)?/#
    private let network: URLSession = {
        let config = URLSessionConfiguration.ephemeral
        config.timeoutIntervalForRequest = 10
        return URLSession(configuration: config)
    }()
    private var lastAttempt: Date?

    private(set) var candidates = UserDefaults.standard.object(forKey: "updateCandidates") as? Bool
        ?? (Bundle.main.object(forInfoDictionaryKey: "SwiftERPUpdateChannel") as? String == "rc")
    private(set) var available: Available?
    private(set) var checking = false
    private(set) var message: String?

    func setCandidates(_ enabled: Bool) async {
        candidates = enabled
        UserDefaults.standard.set(enabled, forKey: "updateCandidates")
        available = nil
        await check(manual: true)
    }

    func check(manual: Bool = false) async {
        guard !checking else { return }
        if !manual, let lastAttempt, Date().timeIntervalSince(lastAttempt) < Self.interval { return }
        lastAttempt = Date()
        checking = true
        message = nil
        defer { checking = false }
        do {
            let next = try await latest()
            available = next.ios.build > Self.currentBuild ? next : nil
            if manual && available == nil { message = "当前应用已是渠道内的最新版本" }
        } catch {
            if Task.isCancelled { lastAttempt = nil }
            else if manual { message = "暂时无法读取官方版本信息" }
        }
    }

    private func latest() async throws -> Available {
        let root = "https://github.com/CareCheng/SwiftERP/releases"
        var candidate: String?
        if candidates {
            let history = try await get("https://api.github.com/repos/CareCheng/SwiftERP/releases?per_page=20")
            let releases = try JSONDecoder().decode([Release].self, from: history)
            candidate = releases.first {
                !$0.draft && $0.tag_name.wholeMatch(of: Self.tag) != nil
            }?.tag_name
        }
        let directory = candidate.map { "download/\($0)" } ?? "latest/download"
        let data = try await get("\(root)/\(directory)/client-updates.json")
        let result = try JSONDecoder().decode(Available.self, from: data)
        guard result.version.wholeMatch(of: Self.tag) != nil,
              candidate.map({ $0 == result.version }) ?? !result.version.contains("-") else {
            throw URLError(.cannotDecodeContentData)
        }
        return result
    }

    private func get(_ address: String) async throws -> Data {
        guard let url = URL(string: address) else { throw URLError(.badURL) }
        var request = URLRequest(url: url)
        request.setValue("SwiftERP", forHTTPHeaderField: "User-Agent")
        let (bytes, response) = try await network.bytes(for: request)
        guard (response as? HTTPURLResponse)?.statusCode == 200 else { throw URLError(.badServerResponse) }
        var data = Data()
        for try await byte in bytes {
            guard data.count < 1_048_576 else { throw URLError(.dataLengthExceedsMaximum) }
            data.append(byte)
        }
        return data
    }
}

struct AboutApp: View {
    @Environment(AppUpdates.self) private var updates
    let close: () -> Void

    var body: some View {
        SwiftSheet(title: "关于 SwiftERP", width: 450, close: close) {
            SwiftCard {
                Text("当前版本 \(AppUpdates.currentVersion)（\(AppUpdates.currentBuild)）")
                Toggle("检查发布候选", isOn: Binding(
                    get: { updates.candidates },
                    set: { enabled in Task { await updates.setCandidates(enabled) } }
                )).disabled(updates.checking)
                if let available = updates.available {
                    Text("发现新版本 \(available.version)").font(.headline)
                    if !available.notes.isEmpty { Text(verbatim: available.notes) }
                }
                if let message = updates.message { Text(message).foregroundStyle(.secondary) }
                Button(updates.checking ? "正在检查…" : "检查更新") {
                    Task { await updates.check(manual: true) }
                }.buttonStyle(SwiftAction()).disabled(updates.checking)
            }
        }
    }
}
