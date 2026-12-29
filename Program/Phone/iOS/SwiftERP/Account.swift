@preconcurrency import AuthenticationServices
import CoreImage
import CryptoKit
import SwiftUI
import UIKit

struct SignInReply: Decodable {
    var attempt: String?
    var methods: [String]?
    var token: String?
    var user: Session.Member?
    var organizationName: String?
    var timezone: String?
    var pending: Bool?
    var deviceId, instanceId, organizationId, refreshToken: String?
    var accessUntil, offlineUntil, serverTime: Int64?
}

struct PasskeyAvailability: Decodable { let available: Bool }
private struct BrowserTicket: Decodable { let ticket: String }
private struct PasskeyOptions: Decodable {
    struct Options: Decodable {
        struct RP: Decodable { let id: String }
        struct User: Decodable { let id, name, displayName: String }
        struct Entry: Decodable { let id: String }
        let challenge: String
        let rpId: String?
        let rp: RP?
        let user: User?
        let allowCredentials: [Entry]?
    }
    let attempt: String
    let publicKey: Options
}

private extension Data {
    init?(base64url: String) {
        let raw = base64url.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        self.init(base64Encoded: raw + String(repeating: "=", count: (4 - raw.count % 4) % 4))
    }
    var base64url: String {
        base64EncodedString().replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: "=", with: "")
    }
}

@MainActor
private final class PasskeyPrompt: NSObject, ASAuthorizationControllerDelegate, ASAuthorizationControllerPresentationContextProviding {
    private var continuation: CheckedContinuation<Data, Error>?
    private var controller: ASAuthorizationController?
    private let window: UIWindow

    init(window: UIWindow) { self.window = window }

    func perform(_ options: PasskeyOptions.Options) async throws -> Data {
        guard let rp = options.rp?.id ?? options.rpId, let challenge = Data(base64url: options.challenge)
        else { throw APIFailure(message: "Passkey 验证参数无效") }
        let provider = ASAuthorizationPlatformPublicKeyCredentialProvider(relyingPartyIdentifier: rp)
        let request: ASAuthorizationRequest
        if let user = options.user, let id = Data(base64url: user.id) {
            let registration = provider.createCredentialRegistrationRequest(challenge: challenge, name: user.name, userID: id)
            registration.userVerificationPreference = .required
            request = registration
        } else {
            let assertion = provider.createCredentialAssertionRequest(challenge: challenge)
            assertion.userVerificationPreference = .required
            assertion.allowedCredentials = (options.allowCredentials ?? []).compactMap {
                Data(base64url: $0.id).map { ASAuthorizationPlatformPublicKeyCredentialDescriptor(credentialID: $0) }
            }
            request = assertion
        }
        return try await withTaskCancellationHandler {
            try Task.checkCancellation()
            return try await withCheckedThrowingContinuation { continuation in
                self.continuation = continuation
                let controller = ASAuthorizationController(authorizationRequests: [request])
                self.controller = controller
                controller.delegate = self
                controller.presentationContextProvider = self
                controller.performRequests()
            }
        } onCancel: {
            Task { @MainActor in
                self.controller?.cancel()
                self.resolve(.failure(CancellationError()))
            }
        }
    }

    func presentationAnchor(for controller: ASAuthorizationController) -> ASPresentationAnchor { window }

    func authorizationController(controller: ASAuthorizationController, didCompleteWithAuthorization authorization: ASAuthorization) {
        let id: Data
        let payload: [String: Any]
        switch authorization.credential {
        case let registration as ASAuthorizationPlatformPublicKeyCredentialRegistration:
            guard let attestation = registration.rawAttestationObject else {
                resolve(.failure(APIFailure(message: "Passkey 注册结果无效"))); return
            }
            id = registration.credentialID
            payload = ["clientDataJSON": registration.rawClientDataJSON.base64url, "attestationObject": attestation.base64url]
        case let assertion as ASAuthorizationPlatformPublicKeyCredentialAssertion:
            id = assertion.credentialID
            payload = ["clientDataJSON": assertion.rawClientDataJSON.base64url, "authenticatorData": assertion.rawAuthenticatorData.base64url,
                       "signature": assertion.signature.base64url, "userHandle": assertion.userID.base64url]
        default:
            resolve(.failure(APIFailure(message: "未取得系统 Passkey"))); return
        }
        do {
            resolve(.success(try JSONSerialization.data(withJSONObject: [
                "id": id.base64url, "rawId": id.base64url, "type": "public-key", "response": payload,
                "clientExtensionResults": [:] as [String: String],
            ])))
        } catch { resolve(.failure(error)) }
    }

    func authorizationController(controller: ASAuthorizationController, didCompleteWithError error: Error) {
        resolve(.failure(error))
    }

    private func resolve(_ result: Result<Data, Error>) {
        let pending = continuation
        continuation = nil
        controller = nil
        pending?.resume(with: result)
    }
}

extension SwiftAPI {
    func passkey(mode: String, attempt: String = "", label: String = "", browser: Bool = false) async throws -> SignInReply {
        let signedIn = mode == "register" || mode == "reauth"
        let origin = address
        let options: [String: String] = ["mode": mode, "attempt": attempt, "label": label]
        if !browser {
            let request: PasskeyOptions = try await accountRequest("/passkeys/start",
                fields: options.merging(["client": "app"]) { left, _ in left }, authenticated: signedIn)
            guard let window = UIApplication.shared.connectedScenes.compactMap({ ($0 as? UIWindowScene)?.keyWindow }).first
            else { throw APIFailure(message: "窗口尚未准备好") }
            let prompt = PasskeyPrompt(window: window)
            let payload = try await prompt.perform(request.publicKey)
            let response = try JSONSerialization.jsonObject(with: payload)
            return try await accountRequest("/passkeys/finish", fields: [
                "client": "app", "attempt": request.attempt, "credential": response,
            ], authenticated: signedIn)
        }
        let random = (0..<32).map { _ in UInt8.random(in: .min ... .max) }
        let verifier = random.map { String(format: "%02x", $0) }.joined()
        let proof = SHA256.hash(data: Data(verifier.utf8)).map { String(format: "%02x", $0) }.joined()
        let ticket: BrowserTicket = try await accountRequest("/passkeys/bridge",
            fields: options.merging(["proof": proof]) { left, _ in left }, authenticated: signedIn)
        guard var url = URLComponents(string: origin), url.scheme == "https" else { throw APIFailure(message: "需要 HTTPS 登录域名") }
        url.path = "/passkey"; url.fragment = "ticket=\(ticket.ticket)"
        guard let target = url.url, await UIApplication.shared.open(target) else { throw APIFailure(message: "无法打开系统浏览器") }
        for _ in 0..<145 {
            try await Task.sleep(for: .milliseconds(1600))
            guard origin == address else { throw APIFailure(message: "服务端地址已切换") }
            let reply: SignInReply = try await accountRequest("/passkeys/bridge/result",
                fields: ["ticket": ticket.ticket, "verifier": verifier], authenticated: signedIn)
            if reply.pending != true { return reply }
        }
        throw APIFailure(message: "浏览器验证已超时")
    }
}

struct FactorFields: View {
    let methods: [String]
    @Binding var selection: String
    @Binding var code: String
    var body: some View {
        Picker("验证方式", selection: $selection) {
            ForEach(methods, id: \.self) {
                Text($0 == "totp" ? "验证器验证码" : $0 == "recovery" ? "恢复码" : "Passkey").tag($0)
            }
        }
        .onChange(of: selection) { _, _ in code = "" }
        if selection == "totp" { SwiftField(label: "验证器验证码", value: $code, keyboard: .numberPad) }
        if selection == "recovery" { SwiftField(label: "恢复码", value: $code) }
    }
}

private struct AccountStatus: Decodable {
    struct Key: Decodable, Identifiable {
        let id, label: String
        let usable: Bool
    }
    let user: Session.Member
    let mfa, totp, passkeyAvailable: Bool
    let rpId: String
    let recoveryRemaining: Int
    let passkeys: [Key]
    var usableKeys: Int { passkeys.filter(\.usable).count }
}
private struct TOTPBinding: Decodable { let attempt, secret, uri: String }
private struct SecurityReply: Decodable { var recoveryCodes: [String]? }

private enum AccountMethod: String, CaseIterable {
    case authenticator = "验证器", passkey = "Passkey"
}

private struct AccountOperation {
    let message: String
    let perform: @MainActor () async throws -> Void
}

struct AccountScreen: View {
    let api: SwiftAPI
    let close: () -> Void
    @State private var profile: AccountStatus?
    @State private var securityView = false
    @State private var securityMethod = AccountMethod.authenticator
    @State private var username = ""
    @State private var name = ""
    @State private var newPassword = ""
    @State private var password = ""
    @State private var keyName = ""
    @State private var code = ""
    @State private var bindingCode = ""
    @State private var method = ""
    @State private var enrollment: TOTPBinding?
    @State private var recovery: [String] = []
    @State private var busy = false
    @State private var pending: AccountOperation?
    @State private var useBrowser = false
    @State private var passkeyPending = false
    @State private var report = ""
    @State private var error: String?
    @State private var operation: Task<Void, Never>?

    var body: some View {
        SwiftSheet(title: securityView ? "两步验证与 Passkey" : "我的账户",
                   locked: busy, width: 580, close: close, back: backToProfile) {
            accountFeedback
            accountContent
        }
        .task { await loadProfile() }
    }

    private var backToProfile: (label: String, action: () -> Void)? {
        guard securityView, pending == nil else { return nil }
        return ("返回账户资料", { returnToProfile() })
    }

    @ViewBuilder
    private var accountFeedback: some View {
        ErrorMessage(message: error)
        if passkeyPending {
            Button("取消验证") { operation?.cancel() }.buttonStyle(SwiftAction())
        }
        if !report.isEmpty {
            Label(report, systemImage: "checkmark.circle").foregroundStyle(Palette.accent)
        }
    }

    @ViewBuilder
    private var accountContent: some View {
        if let profile {
            if let pending { verification(profile, pending) }
            else if securityView { securityFields(profile) }
            else { profileFields(profile) }
        } else if error == nil {
            ProgressView("正在读取账户资料…")
        } else {
            Button("重试") { run { try await reload(resetDraft: true) } }
                .buttonStyle(SwiftAction()).disabled(busy)
        }
    }

    private func loadProfile() async {
        do { try await reload(resetDraft: true) }
        catch is CancellationError {} catch { self.error = error.localizedDescription }
    }

    private func returnToProfile() {
        securityView = false; report = ""; error = nil
    }

    private func profileFields(_ profile: AccountStatus) -> some View {
        Group {
            Text(profile.user.name).font(.title3.bold()).accessibilityAddTraits(.isHeader)
            Button {
                securityMethod = !profile.totp && profile.usableKeys > 0 ? .passkey : .authenticator
                securityView = true; report = ""; error = nil
            } label: {
                HStack(spacing: 12) {
                    Image(systemName: "checkmark.shield").foregroundStyle(Palette.accent).accessibilityHidden(true)
                    VStack(alignment: .leading, spacing: 3) {
                        Text("两步验证与 Passkey").font(.headline)
                        Text("两步验证\(profile.mfa ? "已开启" : "已关闭") · \(profile.usableKeys) 个可用 Passkey")
                            .font(.subheadline).foregroundStyle(.secondary)
                    }.frame(maxWidth: .infinity, alignment: .leading)
                    Image(systemName: "chevron.right").foregroundStyle(.secondary).accessibilityHidden(true)
                }
            }.buttonStyle(SwiftAction())
            SwiftCard {
                Text("账户资料").font(.headline)
                SwiftField(label: "显示名称", value: $name)
                SwiftField(label: "用户", value: $username)
                Button("保存资料") { save(profile, passwordOnly: false) }
                    .buttonStyle(SwiftAction(primary: true))
                    .disabled(name.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
                        username.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty ||
                        (name == profile.user.name && username == profile.user.username))
            }
            SwiftCard {
                Text("修改密码").font(.headline)
                SwiftField(label: "新密码", value: $newPassword, secret: true)
                Button("更新密码") { save(profile, passwordOnly: true) }
                    .buttonStyle(SwiftAction(primary: true)).disabled(newPassword.isEmpty)
            }
        }.disabled(busy)
    }

    private func securityFields(_ profile: AccountStatus) -> some View {
        let canEnable = profile.totp || profile.usableKeys > 0
        return Group {
            SwiftCard {
                Toggle("两步验证", isOn: Binding(get: { profile.mfa }, set: { security("mfa", enabled: $0) }))
                    .disabled(!canEnable && !profile.mfa)
                Text(canEnable || profile.mfa ? "用密码登录后须再验证一次。Passkey 也可直接登录。"
                    : "先绑定验证器或添加 Passkey，再开启两步验证。").font(.subheadline).foregroundStyle(.secondary)
                if !recovery.isEmpty {
                    Divider()
                    Text("请保存恢复码，每枚只能使用一次。")
                    ForEach(recovery, id: \.self) { Text($0).monospaced().textSelection(.enabled) }
                }
            }
            Picker("验证方式", selection: $securityMethod) {
                ForEach(AccountMethod.allCases, id: \.self) { Text($0.rawValue).tag($0) }
            }.pickerStyle(.segmented)
            if securityMethod == .authenticator { authenticatorFields(profile) }
            else { passkeyFields(profile) }
            if profile.mfa {
                SwiftCard {
                    Text("恢复码").font(.headline)
                    Text("剩余 \(profile.recoveryRemaining) 枚").font(.subheadline).foregroundStyle(.secondary)
                    Button("重新生成恢复码") { security("recovery") }.buttonStyle(SwiftAction())
                }
            }
        }.disabled(busy)
    }

    private func authenticatorFields(_ profile: AccountStatus) -> some View {
        Group {
            SwiftCard {
                Text("验证器验证码").font(.headline)
                Text(profile.totp ? "已绑定" : "未绑定").font(.subheadline).foregroundStyle(.secondary)
                ViewThatFits(in: .horizontal) {
                    HStack { authenticatorActions(profile) }
                    VStack(alignment: .leading) { authenticatorActions(profile) }
                }
                if let enrollment { enrollmentFields(enrollment) }
            }
        }
    }

    @ViewBuilder
    private func authenticatorActions(_ profile: AccountStatus) -> some View {
        Button(profile.totp ? "更换验证器" : "绑定验证器") {
            run { enrollment = try await api.accountRequest("/account/totp", fields: [:]); bindingCode = "" }
        }.buttonStyle(SwiftAction()).disabled(enrollment != nil)
        if profile.totp {
            Button("移除验证器") { security("totp.remove") }.buttonStyle(SwiftAction()).disabled(enrollment != nil)
        }
    }

    @ViewBuilder
    private func enrollmentFields(_ setup: TOTPBinding) -> some View {
        Text("用验证器 App 扫码或手动添加密钥。").font(.subheadline)
        if let image = qr(setup.uri) {
            Image(uiImage: image).interpolation(.none).resizable().frame(width: 178, height: 178)
                .accessibilityLabel("验证器绑定二维码")
        }
        Text(setup.secret).monospaced().textSelection(.enabled)
        SwiftField(label: "新验证器的验证码", value: $bindingCode, keyboard: .numberPad)
        ViewThatFits(in: .horizontal) {
            HStack { bindingActions(setup) }
            VStack(alignment: .leading) { bindingActions(setup) }
        }
    }

    @ViewBuilder
    private func bindingActions(_ setup: TOTPBinding) -> some View {
        Button("取消绑定") { enrollment = nil; bindingCode = "" }.buttonStyle(SwiftAction())
        Button("确认绑定") {
            run("验证器已绑定") {
                let _: ResponseEmpty = try await api.accountRequest("/account/totp", fields: ["attempt": setup.attempt, "code": bindingCode])
                enrollment = nil; bindingCode = ""; try await reload()
            }
        }.buttonStyle(SwiftAction(primary: true)).disabled(bindingCode.isEmpty)
    }

    private func passkeyFields(_ profile: AccountStatus) -> some View {
        SwiftCard {
            Text("通行密钥").font(.headline)
            if profile.passkeyAvailable {
                Text("登录域名 \(profile.rpId) · \(profile.usableKeys) 个可用").font(.subheadline).foregroundStyle(.secondary)
            }
            if profile.passkeys.isEmpty { Text("还没有添加 Passkey。").foregroundStyle(.secondary) }
            ForEach(profile.passkeys) { item in
                VStack(alignment: .leading, spacing: 9) {
                    Divider()
                    PasskeyRow(item: item,
                        rename: { security("passkey.rename", id: item.id, label: $0) },
                        remove: { security("passkey.remove", id: item.id) })
                }
            }
            if profile.passkeyAvailable {
                VStack(alignment: .leading, spacing: 9) {
                    SwiftField(label: "新 Passkey 名称", value: $keyName)
                    Toggle("使用系统浏览器", isOn: $useBrowser)
                    Button("添加 Passkey") {
                        run("Passkey 已添加") {
                            try await passkey("register", label: keyName)
                            keyName = ""; try await reload()
                        }
                    }.buttonStyle(SwiftAction(primary: true)).disabled(keyName.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
                }
            } else { Text("当前服务端尚未配置 Passkey 登录域名。").foregroundStyle(.secondary) }
        }
    }

    private func verification(_ profile: AccountStatus, _ task: AccountOperation) -> some View {
        SwiftCard {
            Text("验证身份").font(.headline)
            Text("验证后将继续执行刚才的操作。").font(.subheadline).foregroundStyle(.secondary)
            let methods = (profile.totp ? ["totp"] : []) + (profile.usableKeys > 0 ? ["passkey"] : [])
                + (profile.recoveryRemaining > 0 ? ["recovery"] : [])
            let selected = methods.contains(method) ? method : methods.first ?? ""
            if profile.mfa { FactorFields(methods: methods, selection: Binding(get: { selected }, set: { method = $0 }), code: $code) }
            if !profile.mfa || selected != "passkey" { SwiftField(label: "当前密码", value: $password, secret: true) }
            Button("验证并继续") { verify(task, factor: profile.mfa ? selected : "") }
                .buttonStyle(SwiftAction(primary: true))
                .disabled((!profile.mfa || selected != "passkey") && (password.isEmpty || (profile.mfa && code.isEmpty)))
            if !profile.mfa && profile.usableKeys > 0 {
                Button("用 Passkey 验证") { verify(task, factor: "passkey") }.buttonStyle(SwiftAction())
            }
            Button("返回", action: clearVerification).buttonStyle(SwiftAction())
        }.disabled(busy)
    }

    private func clearVerification() {
        pending = nil; code = ""; password = ""; error = nil
    }

    private func verify(_ task: AccountOperation, factor: String) {
        run(requireVerification: false) {
            if factor == "passkey" { try await passkey("reauth") }
            else {
                let _: ResponseEmpty = try await api.accountRequest("/account/verify", fields: ["password": password, "method": factor, "code": code])
            }
            clearVerification()
            do { try await task.perform(); report = task.message }
            catch let failure as APIFailure where failure.code == "verification_required" { pending = task }
        }
    }

    private func reload(resetDraft: Bool = false) async throws {
        let updated: AccountStatus = try await api.accountRequest("/account")
        profile = updated
        if resetDraft { username = updated.user.username; name = updated.user.name }
    }

    private func passkey(_ mode: String, label: String = "") async throws {
        passkeyPending = true
        defer { passkeyPending = false }
        _ = try await api.passkey(mode: mode, label: label, browser: useBrowser)
    }

    private func save(_ profile: AccountStatus, passwordOnly: Bool) {
        run(passwordOnly ? "密码已更新" : "账户资料已保存") {
            let result: SignInReply = try await api.accountRequest("/account", fields: [
                "name": passwordOnly ? profile.user.name : name,
                "username": passwordOnly ? profile.user.username : username,
                "password": passwordOnly ? newPassword : "",
            ], version: profile.user.version)
            try api.refreshProfile(result)
            if passwordOnly { newPassword = "" }
            try await reload(resetDraft: !passwordOnly)
        }
    }

    private func security(_ action: String, id: String = "", label: String = "", enabled: Bool = false) {
        run("安全设置已保存") {
            let result: SecurityReply = try await api.accountRequest("/account/security",
                fields: ["action": action, "id": id, "label": label, "enabled": enabled])
            if let codes = result.recoveryCodes { recovery = codes }
            if action == "mfa" && !enabled { recovery = [] }
            try await reload()
        }
    }

    private func run(_ message: String = "", requireVerification: Bool = true, _ action: @escaping @MainActor () async throws -> Void) {
        operation = Task {
            busy = true; error = nil; report = ""
            defer { busy = false; operation = nil }
            do { try await action(); if !message.isEmpty { report = message } }
            catch is CancellationError {}
            catch let failure as APIFailure where requireVerification && failure.code == "verification_required" {
                pending = AccountOperation(message: message, perform: action)
            }
            catch { self.error = error.localizedDescription }
        }
    }

    private func qr(_ value: String) -> UIImage? {
        guard let filter = CIFilter(name: "CIQRCodeGenerator") else { return nil }
        filter.setValue(Data(value.utf8), forKey: "inputMessage")
        guard let output = filter.outputImage?.transformed(by: CGAffineTransform(scaleX: 6, y: 6)),
              let image = CIContext().createCGImage(output, from: output.extent) else { return nil }
        return UIImage(cgImage: image)
    }
}

private struct PasskeyRow: View {
    let item: AccountStatus.Key
    let rename: (String) -> Void
    let remove: () -> Void
    @State private var draft = ""
    var body: some View {
        SwiftField(label: "Passkey 名称", value: $draft)
            .onAppear { draft = item.label }
        if !item.usable {
            Text("此 Passkey 在当前访问地址不可用。").font(.subheadline).foregroundStyle(.secondary)
        }
        HStack {
            Button("保存名称") { rename(draft) }.buttonStyle(SwiftAction()).disabled(draft.isEmpty || draft == item.label)
            Button("撤销", action: remove).buttonStyle(SwiftAction())
        }
    }
}
