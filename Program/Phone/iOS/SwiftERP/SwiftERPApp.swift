import SwiftUI
import BackgroundTasks
import LocalAuthentication
import UIKit

@main
struct SwiftERPApp: App {
    @State private var api = SwiftAPI()
    @State private var updates = AppUpdates()
    @Environment(\.scenePhase) private var scenePhase
    private let syncTask = "com.swifterp.ios.sync"

    var body: some Scene {
        WindowGroup {
            RootView(api: api)
                .environment(updates)
                .task(id: scenePhase) {
                    if scenePhase == .background {
                        let request = BGAppRefreshTaskRequest(identifier: syncTask)
                        request.earliestBeginDate = Date().addingTimeInterval(15 * 60)
                        try? BGTaskScheduler.shared.submit(request)
                    }
                    guard scenePhase == .active else { return }
                    await api.restore()
                    while !Task.isCancelled {
                        await api.synchronize()
                        try? await Task.sleep(for: .seconds(api.sync.online ? 15 : 25))
                    }
                }
                .task(id: scenePhase) {
                    guard scenePhase == .active else { return }
                    while !Task.isCancelled {
                        await updates.check()
                        try? await Task.sleep(for: .seconds(6 * 60 * 60))
                    }
                }
        }
        .backgroundTask(.appRefresh(syncTask)) {
            await api.restore()
            await api.synchronize()
        }
    }
}

enum Palette {
    static let accent = Color(uiColor: UIColor { $0.userInterfaceStyle == .dark
        ? UIColor(red: 0.61, green: 0.71, blue: 1, alpha: 1)
        : UIColor(red: 0.14, green: 0.34, blue: 0.83, alpha: 1) })
    static let accentInk = Color(uiColor: UIColor { $0.userInterfaceStyle == .dark
        ? UIColor(red: 0.06, green: 0.15, blue: 0.31, alpha: 1) : .white })
    static let canvas = Color(uiColor: UIColor { $0.userInterfaceStyle == .dark
        ? UIColor(red: 0.078, green: 0.106, blue: 0.157, alpha: 1)
        : UIColor(red: 0.956, green: 0.965, blue: 0.98, alpha: 1) })
    static let surface = Color(uiColor: .secondarySystemGroupedBackground)
    static let field = Color(uiColor: .tertiarySystemFill)
    static let border = Color(uiColor: UIColor { $0.accessibilityContrast == .high ? .secondaryLabel : .separator })
}

struct SwiftAction: ButtonStyle {
    var primary = false
    @Environment(\.isEnabled) private var enabled
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency
    @Environment(\.colorSchemeContrast) private var contrast

    func makeBody(configuration: Configuration) -> some View {
        configuration.label
            .font(.subheadline.weight(.semibold))
            .padding(.horizontal, 15).padding(.vertical, 5)
            .frame(minWidth: 44, minHeight: 44)
            .foregroundStyle(primary ? Palette.accentInk : Color.primary)
            .modifier(ActionMaterial(primary: primary, solid: reduceTransparency || contrast == .increased))
            .opacity(enabled ? (configuration.isPressed ? 0.85 : 1) : 0.52)
            .scaleEffect(configuration.isPressed && !reduceMotion ? 0.965 : 1)
            .animation(reduceMotion ? nil : .spring(response: 0.26, dampingFraction: 0.78), value: configuration.isPressed)
            .contentShape(.rect(cornerRadius: 14))
    }
}

private struct ActionMaterial: ViewModifier {
    let primary: Bool
    let solid: Bool

    func body(content: Content) -> some View {
        if primary {
            content.background(Palette.accent, in: RoundedRectangle(cornerRadius: 14))
        } else if solid {
            content.background(Palette.surface, in: RoundedRectangle(cornerRadius: 14))
                .overlay { RoundedRectangle(cornerRadius: 14).strokeBorder(Palette.border) }
        } else if #available(iOS 26.0, *) {
            content.glassEffect(.regular, in: .rect(cornerRadius: 14))
        } else {
            content.background(Palette.field, in: RoundedRectangle(cornerRadius: 14))
                .overlay { RoundedRectangle(cornerRadius: 14).strokeBorder(Palette.border.opacity(0.35)) }
        }
    }
}

struct SwiftCard<Content: View>: View {
    @ViewBuilder var content: Content
    var body: some View {
        VStack(alignment: .leading, spacing: 11) { content }
            .frame(maxWidth: .infinity, alignment: .leading)
            .padding(17)
            .background(Palette.surface, in: RoundedRectangle(cornerRadius: 22))
            .overlay { RoundedRectangle(cornerRadius: 22).strokeBorder(Palette.border.opacity(0.42)) }
    }
}

struct SectionHeading: View {
    let title: String

    init(_ title: String) { self.title = title }

    var body: some View {
        Text(title).font(.headline).accessibilityAddTraits(.isHeader)
    }
}

struct WorkspaceRow: View {
    let title: String
    var value: String? = nil
    var icon: String? = nil
    var action: (() -> Void)? = nil

    var body: some View {
        if let action {
            Button(action: action) { label }
                .buttonStyle(.plain)
        } else {
            label
        }
    }

    private var label: some View {
        HStack(spacing: 10) {
            if let icon {
                Image(systemName: icon).foregroundStyle(Palette.accent).frame(width: 24)
                    .accessibilityHidden(true)
            }
            VStack(alignment: .leading, spacing: 3) {
                Text(title).font(value == nil ? .body.weight(.semibold) : .subheadline)
                    .foregroundStyle(value == nil ? Color.primary : Color.secondary)
                if let value { Text(value).font(.body.weight(.semibold)).foregroundStyle(.primary) }
            }
            Spacer(minLength: 0)
            if action != nil {
                Image(systemName: "chevron.right").font(.caption.weight(.semibold))
                    .foregroundStyle(.secondary).accessibilityHidden(true)
            }
        }
        .frame(minHeight: 44)
        .padding(.horizontal, 8).padding(.vertical, 3)
        .contentShape(.rect)
        .accessibilityElement(children: .combine)
    }
}

struct SwiftField: View {
    var label: String
    @Binding var value: String
    var keyboard: UIKeyboardType = .default
    var secret = false
    var scanLimit: Int? = nil

    var body: some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(label).font(.subheadline.weight(.medium)).foregroundStyle(.secondary)
            HStack(spacing: 8) {
                Group {
                    if secret {
                        SecureField(label, text: $value).textContentType(.password)
                    } else {
                        TextField(label, text: $value)
                            .keyboardType(keyboard)
                            .textInputAutocapitalization(.never)
                            .autocorrectionDisabled()
                    }
                }
                .textFieldStyle(.plain)
                .padding(.horizontal, 12)
                .frame(minHeight: 44)
                .background(Palette.field, in: RoundedRectangle(cornerRadius: 12))
                .overlay { RoundedRectangle(cornerRadius: 12).strokeBorder(Palette.border.opacity(0.45)).allowsHitTesting(false) }
                if let scanLimit {
                    ScanButton(maxBytes: scanLimit) { value = $0 }
                }
            }
        }
    }
}

struct ErrorMessage: View {
    var message: String?
    var body: some View {
        if let message {
            Label(message, systemImage: "exclamationmark.circle")
                .font(.subheadline).foregroundStyle(.red)
                .padding(10).frame(maxWidth: .infinity, alignment: .leading)
                .background(Color.red.opacity(0.10), in: RoundedRectangle(cornerRadius: 10))
        }
    }
}

struct GlassBar: ViewModifier {
    @Environment(\.accessibilityReduceTransparency) private var reduced
    @Environment(\.colorSchemeContrast) private var contrast
    func body(content: Content) -> some View {
        if reduced || contrast == .increased {
            content.background(Palette.surface, in: RoundedRectangle(cornerRadius: 23))
                .overlay { RoundedRectangle(cornerRadius: 23).strokeBorder(Palette.border) }
        } else if #available(iOS 26.0, *) {
            content.glassEffect(.regular, in: .rect(cornerRadius: 23))
        } else {
            content.background(.regularMaterial, in: RoundedRectangle(cornerRadius: 23))
        }
    }
}

struct SwiftSheet<Content: View>: View {
    let title: String
    var locked = false
    var width: CGFloat = 480
    var scrolls = true
    var page = false
    let close: () -> Void
    var primaryTitle: String? = nil
    var primaryDisabled = false
    var primaryAction: (() -> Void)? = nil
    var back: (label: String, action: () -> Void)? = nil
    var scrollTarget: UUID? = nil
    @ViewBuilder var content: Content

    var body: some View {
        VStack(spacing: 0) {
            HStack(alignment: .center, spacing: 12) {
                if let back {
                    Button(action: back.action) {
                        Image(systemName: "chevron.left").frame(width: 44, height: 44).contentShape(.rect).accessibilityHidden(true)
                    }
                    .accessibilityLabel(back.label).buttonStyle(.plain).disabled(locked)
                }
                Text(title).font(.title3.weight(.semibold)).accessibilityAddTraits(.isHeader)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Button(action: close) {
                    Image(systemName: page ? "chevron.left" : "xmark").frame(width: 44, height: 44).contentShape(.rect).accessibilityHidden(true)
                }
                .accessibilityLabel(page ? "返回" : "关闭").buttonStyle(.plain).disabled(locked)
            }
            .padding(.leading, 16).padding(.trailing, 5).padding(.vertical, 4)
            .modifier(GlassBar()).frame(maxWidth: width).padding(.horizontal, 12).padding(.vertical, 9)
            if scrolls {
                ScrollViewReader { proxy in
                    ScrollView {
                        VStack(alignment: .leading, spacing: 13) { content }
                            .frame(maxWidth: width, alignment: .leading)
                            .padding(.horizontal, 17).padding(.vertical, 12).frame(maxWidth: .infinity)
                    }
                    .scrollDismissesKeyboard(.interactively)
                    .task(id: scrollTarget) {
                        if let scrollTarget { proxy.scrollTo(scrollTarget, anchor: .top) }
                    }
                }.id(title)
            } else {
                content.frame(maxWidth: width, maxHeight: .infinity)
            }
            if let primaryTitle, let primaryAction {
                Divider()
                Button(action: primaryAction) { Text(primaryTitle).frame(maxWidth: .infinity) }
                    .buttonStyle(SwiftAction(primary: true))
                    .disabled(primaryDisabled || locked)
                    .frame(maxWidth: width).padding(12)
            }
        }
        .background {
            if page { Palette.canvas }
            else if #unavailable(iOS 26.0) { Palette.canvas }
        }
        .interactiveDismissDisabled()
        .presentationDragIndicator(.hidden)
    }
}

struct RootView: View {
    let api: SwiftAPI
    @State private var settings = false

    var body: some View {
        Group {
            if let session = api.session, !settings {
                Workbench(api: api, session: session)
            } else {
                Gateway(api: api, settings: $settings)
            }
        }
        .background(Palette.canvas.ignoresSafeArea())
        .tint(Palette.accent)
    }
}

struct WorkspaceSettings: View {
    private enum Destination { case menu, account, connection, about }
    let api: SwiftAPI
    let session: Session
    let close: () -> Void
    @Environment(AppUpdates.self) private var updates
    @State private var destination = Destination.menu
    @State private var address = ""
    @State private var error: String?
    @State private var busy = false

    private var roleName: String {
        switch session.user.role {
        case "admin": "系统管理员"
        case "operator": "仓库作业员"
        default: "只读成员"
        }
    }

    var body: some View {
        switch destination {
        case .menu:
            NavigationStack {
                List {
                    Section {
                        settingsRow("连接设置", detail: api.address, icon: "server.rack") {
                            address = api.address
                            error = nil
                            destination = .connection
                        }
                        settingsRow("关于 SwiftERP", detail: updates.available.map { "发现新版本 \($0.version)" }
                            ?? "版本与更新日志", icon: "info.circle") { destination = .about }
                    } header: {
                        Text(session.organizationName)
                    }
                    Section("服务器时间") {
                        WorkspaceClock(api: api, timezone: session.timezone)
                    }
                    if let error { ErrorMessage(message: error) }
                }
                .listStyle(.insetGrouped)
                .safeAreaInset(edge: .bottom, spacing: 0) {
                    VStack(alignment: .leading, spacing: 4) {
                        Divider()
                        WorkspaceRow(title: "我的账户", value: session.user.name, icon: "person.crop.circle") {
                            destination = .account
                        }
                        if roleName != session.user.name {
                            Text(roleName).font(.footnote).foregroundStyle(.secondary).padding(.horizontal, 8)
                        }
                        Button(busy ? "正在退出…" : "退出登录", role: .destructive) { Task { await signOut() } }
                            .frame(minHeight: 44).padding(.horizontal, 8)
                    }
                    .padding(.horizontal, 18).padding(.bottom, 8)
                    .background(Palette.surface)
                }
                .disabled(busy)
                .navigationTitle("工作区菜单")
                .navigationBarTitleDisplayMode(.inline)
                .toolbar {
                    ToolbarItem(placement: .cancellationAction) { Button("关闭", action: close).disabled(busy) }
                }
            }
            .interactiveDismissDisabled(busy)
        case .about:
            AboutApp(close: { destination = .menu })
        case .account:
            AccountScreen(api: api, close: { destination = .menu })
        case .connection:
            SwiftSheet(title: "连接设置", locked: busy, width: 450, close: { destination = .menu },
                       primaryTitle: busy ? "正在验证…" : "验证并保存",
                       primaryDisabled: address.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
                            address.trimmingCharacters(in: .whitespacesAndNewlines) == api.address,
                       primaryAction: { Task { await connect() } }) {
                ErrorMessage(message: error)
                SwiftCard {
                    SwiftField(label: "服务端地址", value: $address, keyboard: .URL).disabled(busy)
                    Text("请输入完整地址。切换到其他服务端后，请重新登录。")
                        .font(.footnote).foregroundStyle(.secondary)
                }
            }
        }
    }

    private func settingsRow(_ title: String, detail: String, icon: String, select: @escaping () -> Void) -> some View {
        WorkspaceRow(title: title, value: detail, icon: icon, action: select)
    }

    private func connect() async {
        busy = true
        error = nil
        defer { busy = false }
        do { try await api.configure(address); close() }
        catch { self.error = error.localizedDescription }
    }

    private func signOut() async {
        busy = true
        error = nil
        defer { busy = false }
        do { try await api.signOut() }
        catch { self.error = error.localizedDescription }
    }
}

private struct WorkspaceClock: View {
    let api: SwiftAPI
    let timezone: String
    @State private var anchor: Date?
    @State private var uptime: TimeInterval = 0

    var body: some View {
        TimelineView(.periodic(from: .now, by: 1)) { _ in
            let current = anchor?.addingTimeInterval(ProcessInfo.processInfo.systemUptime - uptime)
            Text(current.map { format.string(from: $0) } ?? "同步服务器时间…")
                .font(.subheadline.monospacedDigit())
        }
        .task {
            while !Task.isCancelled {
                if let clock = try? await api.clock(), let date = ISO8601DateFormatter().date(from: clock.serverTime) {
                    uptime = ProcessInfo.processInfo.systemUptime
                    anchor = date
                }
                try? await Task.sleep(for: .seconds(60))
            }
        }
    }

    private var format: DateFormatter {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "zh_CN")
        formatter.calendar = Calendar(identifier: .gregorian)
        formatter.timeZone = TimeZone(identifier: timezone) ?? .gmt
        formatter.dateFormat = "yyyy年MM月dd日 HH:mm:ss"
        return formatter
    }
}

struct Gateway: View {
    let api: SwiftAPI
    @Binding var settings: Bool
    @State private var address = ""
    @State private var username = ""
    @State private var password = ""
    @State private var error: String?
    @State private var busy = false
    @State private var attempt: SignInReply?
    @State private var method = ""
    @State private var code = ""
    @State private var passkeyAvailable = false
    @State private var passkeyTask: Task<Void, Never>?
    private var configuring: Bool { settings || api.address.isEmpty }

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 16) {
                HStack(spacing: 12) {
                    Image(systemName: "shippingbox")
                        .font(.title3.weight(.semibold)).frame(width: 48, height: 48)
                        .foregroundStyle(Palette.accentInk)
                        .background(Palette.accent, in: RoundedRectangle(cornerRadius: 14))
                        .accessibilityHidden(true)
                    Text("SwiftERP").font(.title2.bold())
                }
                .padding(.horizontal, 4)
                SwiftCard {
                    Text(configuring ? "连接服务端" : attempt != nil ? "两步验证" : "登录工作台")
                        .font(.title.bold()).accessibilityAddTraits(.isHeader)
                    if configuring {
                        Text("输入管理员提供的服务端地址。").font(.subheadline).foregroundStyle(.secondary)
                    }
                    ErrorMessage(message: error ?? api.restoreMessage)
                    if api.unlockRequired && !configuring {
                        Button("解锁离线工作区") {
                            Task {
                                do {
                                    let context = LAContext()
                                    if try await context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: "访问 SwiftERP 离线工作区") {
                                        await api.restore(offlineUnlocked: true)
                                    }
                                } catch { self.error = error.localizedDescription }
                            }
                        }.buttonStyle(SwiftAction())
                    }
                    Group {
                        if configuring {
                            SwiftField(label: "服务端地址", value: $address, keyboard: .URL)
                        } else if let attempt {
                            FactorFields(methods: attempt.methods ?? [], selection: $method, code: $code)
                        } else {
                            SwiftField(label: "用户", value: $username)
                            SwiftField(label: "密码", value: $password, secret: true)
                        }
                    }.disabled(busy)
                    Button {
                        Task { await submit() }
                    } label: {
                        Text(busy ? (configuring ? "正在验证地址…" : "正在验证身份…") :
                            configuring ? "验证并保存" : attempt != nil ? "验证并登录" : "登录")
                            .frame(maxWidth: .infinity)
                    }
                    .buttonStyle(SwiftAction(primary: true))
                    .disabled(busy || (configuring ? address.isEmpty :
                        attempt != nil ? method.isEmpty || (method != "passkey" && code.isEmpty) : username.isEmpty || password.isEmpty))
                    if !configuring && attempt == nil && passkeyAvailable {
                        Button { beginPasskey(browser: false) } label: {
                            Label("使用 Passkey", systemImage: "person.badge.key").frame(maxWidth: .infinity)
                        }.buttonStyle(SwiftAction()).disabled(busy)
                    }
                    if !configuring && passkeyAvailable && (attempt == nil || attempt?.methods?.contains("passkey") == true) {
                        Button("在浏览器中使用 Passkey") { beginPasskey(browser: true) }
                            .frame(maxWidth: .infinity, minHeight: 44).disabled(busy)
                    }
                    if let passkeyTask {
                        Button("取消等待") { passkeyTask.cancel() }.frame(maxWidth: .infinity, minHeight: 44)
                    }
                    if attempt != nil && !configuring {
                        Button("返回登录") { attempt = nil; code = ""; error = nil }
                            .frame(maxWidth: .infinity, minHeight: 44).disabled(busy)
                    }
                }
                if !api.address.isEmpty && attempt == nil {
                    WorkspaceRow(title: configuring ? "返回登录" : "连接设置", value: api.address, icon: "server.rack") {
                        address = api.address
                        error = nil
                        settings = !configuring
                    }.disabled(busy)
                        .padding(.horizontal, 8)
                        .background(Palette.surface, in: RoundedRectangle(cornerRadius: 16))
                }
            }
            .frame(maxWidth: 440)
            .padding(24)
            .frame(maxWidth: .infinity)
        }
        .defaultScrollAnchor(.center)
        .scrollDismissesKeyboard(.interactively)
        .onAppear { address = api.address }
        .task(id: api.address) {
            if !api.address.isEmpty {
                let status: PasskeyAvailability? = try? await api.accountRequest("/passkeys", authenticated: false)
                passkeyAvailable = status?.available == true
            }
        }
    }

    private func beginPasskey(browser: Bool) {
        passkeyTask = Task {
            await usePasskey(browser: browser)
            passkeyTask = nil
        }
    }

    private func usePasskey(browser: Bool) async {
        busy = true; error = nil
        defer { busy = false }
        do {
            let reply = try await api.passkey(mode: attempt == nil ? "login" : "second", attempt: attempt?.attempt ?? "", browser: browser)
            try api.accept(reply)
        } catch is CancellationError {} catch { self.error = error.localizedDescription }
    }

    private func submit() async {
        if attempt != nil && method == "passkey" { beginPasskey(browser: false); return }
        busy = true
        error = nil
        defer { busy = false }
        do {
            if configuring {
                try await api.configure(address)
                settings = false
            } else {
                let reply: SignInReply
                if let pending = attempt?.attempt {
                    reply = try await api.accountRequest("/session/verify",
                        fields: ["attempt": pending, "client": "app", "method": method, "code": code], authenticated: false)
                } else {
                    reply = try await api.signIn(username, password: password)
                }
                if reply.attempt != nil { attempt = reply; method = reply.methods?.first ?? "" }
                else { try api.accept(reply) }
                password = ""
            }
        } catch {
            self.error = error.localizedDescription
        }
    }
}
