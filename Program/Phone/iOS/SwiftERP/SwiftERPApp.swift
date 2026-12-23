import SwiftUI
import UIKit

@main
struct SwiftERPApp: App {
    @State private var api = SwiftAPI()
    @State private var updates = AppUpdates()
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        WindowGroup {
            RootView(api: api)
                .environment(updates)
                .task(id: scenePhase) {
                    guard scenePhase == .active else { return }
                    while !Task.isCancelled {
                        await updates.check()
                        try? await Task.sleep(for: .seconds(6 * 60 * 60))
                    }
                }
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
            .contentShape(.capsule)
    }
}

private struct ActionMaterial: ViewModifier {
    let primary: Bool
    let solid: Bool

    func body(content: Content) -> some View {
        if primary {
            content.background(Palette.accent, in: Capsule())
        } else if solid {
            content.background(Palette.surface, in: Capsule())
                .overlay { Capsule().strokeBorder(Palette.border) }
        } else if #available(iOS 26.0, *) {
            content.glassEffect(.regular, in: Capsule())
        } else {
            content.background(Palette.field, in: Capsule())
                .overlay { Capsule().strokeBorder(Palette.border.opacity(0.35)) }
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
                .textFieldStyle(.roundedBorder)
                .frame(minHeight: 44)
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
    let close: () -> Void
    var primaryTitle: String? = nil
    var primaryDisabled = false
    var primaryAction: (() -> Void)? = nil
    var back: (label: String, action: () -> Void)? = nil
    @ViewBuilder var content: Content

    var body: some View {
        VStack(spacing: 0) {
            HStack(alignment: .center, spacing: 12) {
                if let back {
                    Button(action: back.action) { Image(systemName: "chevron.left").accessibilityHidden(true) }
                        .accessibilityLabel(back.label).buttonStyle(SwiftAction()).disabled(locked)
                }
                Text(title).font(.title3.weight(.semibold)).accessibilityAddTraits(.isHeader)
                    .frame(maxWidth: .infinity, alignment: .leading)
                Button(action: close) { Image(systemName: "xmark").accessibilityHidden(true) }
                    .accessibilityLabel("关闭").buttonStyle(SwiftAction()).disabled(locked)
            }
            .padding(.leading, 16).padding(.trailing, 5).padding(.vertical, 4)
            .modifier(GlassBar()).frame(maxWidth: width).padding(.horizontal, 12).padding(.vertical, 9)
            if scrolls {
                ScrollView {
                    VStack(alignment: .leading, spacing: 13) { content }
                        .frame(maxWidth: width, alignment: .leading)
                        .padding(.horizontal, 17).padding(.vertical, 12).frame(maxWidth: .infinity)
                }
                .scrollDismissesKeyboard(.interactively)
            } else {
                content.frame(maxWidth: width, maxHeight: .infinity)
            }
            if let primaryTitle, let primaryAction {
                Divider()
                Button(primaryTitle, action: primaryAction).buttonStyle(SwiftAction(primary: true))
                    .disabled(primaryDisabled || locked)
                    .frame(maxWidth: width, alignment: .trailing).padding(12)
            }
        }
        .background(Palette.canvas)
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
            SwiftSheet(title: "设置", locked: busy, width: 490, close: close) {
                SwiftCard {
                    Label(session.user.name, systemImage: "person.crop.circle.fill")
                        .font(.title3.weight(.semibold))
                    Text(roleName).foregroundStyle(.secondary)
                }
                settingsRow("我的账户", detail: "资料、密码和登录安全", icon: "person.crop.circle") {
                    destination = .account
                }
                settingsRow("连接设置", detail: api.address, icon: "server.rack") {
                    address = api.address
                    error = nil
                    destination = .connection
                }
                settingsRow("关于 SwiftERP", detail: updates.available.map { "发现新版本 \($0.version)" } ?? "版本与更新日志", icon: "info.circle") {
                    destination = .about
                }
                ErrorMessage(message: error)
                Button(busy ? "正在退出…" : "退出登录") { Task { await signOut() } }
                    .buttonStyle(SwiftAction()).disabled(busy)
            }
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
        Button(action: select) {
            HStack(spacing: 10) {
                Image(systemName: icon).frame(width: 28).foregroundStyle(Palette.accent)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 3) {
                    Text(title).font(.subheadline.weight(.semibold))
                    Text(detail).font(.caption).foregroundStyle(.secondary).lineLimit(2)
                }
                Spacer(minLength: 4)
                Image(systemName: "chevron.right").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                    .accessibilityHidden(true)
            }
            .frame(maxWidth: .infinity, minHeight: 44, alignment: .leading)
            .padding(.horizontal, 14).padding(.vertical, 6)
            .contentShape(.rect)
        }
        .buttonStyle(.plain)
        .background(Palette.surface, in: RoundedRectangle(cornerRadius: 17))
        .overlay { RoundedRectangle(cornerRadius: 17).strokeBorder(Palette.border.opacity(0.42)).allowsHitTesting(false) }
        .disabled(busy)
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
            SwiftCard {
                HStack(spacing: 10) {
                    Image(systemName: "shippingbox")
                        .font(.headline).frame(width: 39, height: 39)
                        .foregroundStyle(Palette.accentInk)
                        .background(Palette.accent, in: RoundedRectangle(cornerRadius: 13))
                        .accessibilityHidden(true)
                    Text("SwiftERP").font(.title3.bold())
                }
                Text(configuring ? "连接服务端" : attempt != nil ? "两步验证" : "登录工作台")
                    .font(.largeTitle.bold()).accessibilityAddTraits(.isHeader)
                Text(configuring ? "输入管理员提供的 SwiftERP 服务端地址。" : api.address)
                    .font(.subheadline).foregroundStyle(.secondary)
                ErrorMessage(message: error)
                if configuring {
                    SwiftField(label: "服务端地址", value: $address, keyboard: .URL)
                } else if let attempt {
                    FactorFields(methods: attempt.methods ?? [], selection: $method, code: $code)
                } else {
                    SwiftField(label: "用户", value: $username)
                    SwiftField(label: "密码", value: $password, secret: true)
                }
                Button {
                    Task { await submit() }
                } label: {
                    Text(busy ? "正在连接…" : configuring ? "验证并保存" : attempt != nil ? "验证并登录" : "登录")
                        .frame(maxWidth: .infinity)
                }
                .buttonStyle(SwiftAction(primary: true))
                .disabled(busy || (configuring ? address.isEmpty :
                    attempt != nil ? method.isEmpty || (method != "passkey" && code.isEmpty) : username.isEmpty || password.isEmpty))
                if !configuring && attempt == nil && passkeyAvailable {
                    Button("使用 Passkey") { beginPasskey(browser: false) }.buttonStyle(SwiftAction()).disabled(busy)
                }
                if !configuring && passkeyAvailable && (attempt == nil || attempt?.methods?.contains("passkey") == true) {
                    Button("在浏览器中使用 Passkey") { beginPasskey(browser: true) }.buttonStyle(SwiftAction()).disabled(busy)
                }
                if let passkeyTask { Button("取消等待") { passkeyTask.cancel() }.buttonStyle(SwiftAction()) }
                if attempt != nil {
                    Button("返回登录") { attempt = nil; code = ""; error = nil }.buttonStyle(SwiftAction()).disabled(busy)
                }
                if !api.address.isEmpty {
                    Button(configuring ? "返回" : "连接设置") {
                        address = api.address
                        error = nil
                        settings = !configuring
                    }
                    .buttonStyle(SwiftAction()).disabled(busy)
                }
            }
            .frame(maxWidth: 480)
            .padding(20)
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
