import CoreImage.CIFilterBuiltins
import PhotosUI
import SwiftUI
import UIKit
import Vision

let receivingMethods = ["bank": "银行卡转账", "wechat": "微信", "alipay": "支付宝", "unionpay": "云闪付"]
let settlementMethods = receivingMethods.merging(["cash": "现金", "other": "其他"]) { a, _ in a }

private struct PaymentCode: View {
    let payload: String

    var body: some View {
        if let image = codeImage {
            Image(uiImage: image)
                .interpolation(.none)
                .resizable()
                .scaledToFit()
                .frame(width: 220, height: 220)
                .padding(12)
                .background(.white, in: RoundedRectangle(cornerRadius: 12))
                .accessibilityLabel("供应商收款码")
        } else { Text("无法显示收款码，请重新导入") }
    }

    private var codeImage: UIImage? {
        let filter = CIFilter.qrCodeGenerator()
        filter.message = Data(payload.utf8)
        filter.correctionLevel = "M"
        guard let output = filter.outputImage,
              let image = CIContext().createCGImage(output, from: output.extent) else { return nil }
        return UIImage(cgImage: image)
    }
}

struct ReceivingFields: View {
    @Binding var accounts: [ReceivingAccount]

    var body: some View {
        Text("收款方式").font(.headline)
        ForEach($accounts) { row in
            let id = row.wrappedValue.id
            ReceivingRow(account: row, defaultChanged: { enabled in
                if enabled {
                    for i in accounts.indices where accounts[i].id != id { accounts[i].preferred = false }
                }
            }, remove: { accounts.removeAll { $0.id == id } })
        }
        Button("添加收款方式") { accounts.append(ReceivingAccount(preferred: accounts.isEmpty)) }
            .buttonStyle(SwiftAction()).disabled(accounts.count >= 12)
    }
}

private struct ReceivingRow: View {
    @Binding var account: ReceivingAccount
    let defaultChanged: (Bool) -> Void
    let remove: () -> Void
    @State private var photo: PhotosPickerItem?
    @State private var preview = false
    @State private var problem: String?

    var body: some View {
        SwiftCard {
            Picker("渠道", selection: Binding(get: { account.method }, set: { method in
                account.method = method
                account.bank = ""
                account.account = ""
                account.qr = ""
                preview = false
            })) {
                ForEach(receivingMethods.keys.sorted(), id: \.self) { method in Text(receivingMethods[method] ?? method).tag(method) }
            }
            SwiftField(label: "收款人或户名", value: $account.name)
            SwiftField(label: account.method == "bank" ? "银行卡号" : "收款账号（可留空）", value: $account.account)
            if account.method == "bank" {
                SwiftField(label: "开户行", value: $account.bank)
            } else {
                HStack {
                    ScanButton(label: "扫描官方收款码", maxBytes: 1024, qrOnly: true) { accept($0) }
                    PhotosPicker(selection: $photo, matching: .images) { Text("从相册导入") }.buttonStyle(SwiftAction())
                }
                if !account.qr.isEmpty {
                    Button(preview ? "收起二维码" : "查看二维码") { preview.toggle() }.buttonStyle(SwiftAction())
                    Button("移除二维码") { account.qr = ""; preview = false }.buttonStyle(SwiftAction())
                    if preview { PaymentCode(payload: account.qr) }
                }
            }
            ErrorMessage(message: problem)
            Toggle("启用收款方式", isOn: Binding(get: { !account.disabled }, set: { enabled in
                account.disabled = !enabled
                if !enabled { account.preferred = false }
            }))
            if !account.disabled {
                Toggle("默认收款方式", isOn: Binding(get: { account.preferred }, set: { enabled in
                    account.preferred = enabled
                    defaultChanged(enabled)
                }))
            }
            Button("移除此方式", action: remove).buttonStyle(SwiftAction())
        }
        .task(id: photo) {
            guard let photo else { return }
            do {
                guard let data = try await photo.loadTransferable(type: Data.self), data.count <= 12 * 1024 * 1024 else {
                    throw APIFailure(message: "请选择小于 12 MB 的图片")
                }
                let request = VNDetectBarcodesRequest()
                request.symbologies = [.qr]
                try VNImageRequestHandler(data: data).perform([request])
                guard !Task.isCancelled else { return }
                guard let matches = request.results, matches.count == 1, let value = matches.first?.payloadStringValue else {
                    throw APIFailure(message: "请选择仅含一个收款二维码的图片")
                }
                accept(value)
            } catch is CancellationError {}
            catch { if !Task.isCancelled { problem = error.localizedDescription } }
        }
    }

    private func accept(_ value: String) {
        guard !value.isEmpty, value.utf8.count <= 1024, value.trimmingCharacters(in: .whitespacesAndNewlines) == value,
              value.rangeOfCharacter(from: .controlCharacters) == nil else {
            problem = "收款码内容无效，请重新导入"
            return
        }
        account.qr = value
        problem = nil
        preview = true
    }
}

struct SettlementEditor: View {
    let api: SwiftAPI
    let warehouse: String
    let initialSupplier: StockRecord?
    var from = ""
    var to = ""
    let close: () -> Void
    let saved: (WriteResult) -> Void

    @State private var supplier: StockRecord?
    @State private var choosing = false
    @State private var receipts: [StockRecord] = []
    @State private var selected: Set<String> = []
    @State private var cursor: String?
    @State private var details: ReceivingDetails?
    @State private var method = "bank"
    @State private var accountIndex = -1
    @State private var entered: String?
    @State private var stage = false
    @State private var busy = false
    @State private var problem: String?
    @State private var copied: String?
    @State private var reference = ""
    @State private var note = ""
    @State private var key = UUID().uuidString
    @State private var fingerprint: Data?

    private var picked: [StockRecord] {
        receipts.filter { selected.contains($0.id) }.sorted {
            let a = $0.businessDate ?? ""
            let b = $1.businessDate ?? ""
            return a == b ? number($0) < number($1) : a < b
        }
    }

    private func number(_ row: StockRecord) -> Int { Int((row.number ?? "").dropFirst(3)) ?? 0 }
    private func balance(_ row: StockRecord) -> Decimal { Decimal(string: row.outstanding ?? "") ?? 0 }
    private var total: Decimal { picked.reduce(0) { $0 + balance($1) } }
    private var amount: String { entered ?? formatted(total) }
    private var value: Decimal {
        guard amount.range(of: #"^[0-9]{1,11}(\.[0-9]{1,2})?$"#, options: .regularExpression) != nil else { return 0 }
        return Decimal(string: amount, locale: Locale(identifier: "en_US_POSIX")) ?? 0
    }
    private var valid: Bool { details != nil && value > 0 && value <= total }
    private var account: ReceivingAccount? {
        guard let details, details.accounts.indices.contains(accountIndex) else { return nil }
        return details.accounts[accountIndex]
    }
    private var allocations: [(StockRecord, Decimal)] {
        var remaining = value
        return picked.compactMap { row in
            let allocation = min(remaining, balance(row))
            remaining -= allocation
            return allocation > 0 ? (row, allocation) : nil
        }
    }

    var body: some View {
        SwiftSheet(title: choosing ? "选择供应商" : stage ? "核对付款资料" : "供应商结算", locked: busy, width: 670,
            close: { if choosing { choosing = false } else { close() } },
            primaryTitle: choosing ? nil : stage ? "确认已付款并登记" : "查看付款资料", primaryDisabled: !valid,
            primaryAction: { if stage { Task { await register() } } else { stage = true } },
            back: choosing ? ("返回结算", { choosing = false }) : stage ? ("返回核对", { stage = false }) : nil) {
            ErrorMessage(message: problem)
            if choosing {
                ChoiceList(api: api, path: "/suppliers", warehouse: warehouse) { record in
                    choosing = false
                    if supplier?.id != record.id {
                        supplier = record
                        receipts = []
                        selected = []
                        entered = nil
                        details = nil
                        cursor = nil
                    }
                }
            } else if stage {
                payment
            } else {
                selection
            }
        }
        .onAppear { if supplier == nil { supplier = initialSupplier } }
        .task(id: supplier?.id) { await load() }
    }

    private var selection: some View {
        VStack(alignment: .leading, spacing: 12) {
            SwiftCard {
                WorkspaceRow(title: "供应商", value: supplier?.name ?? "选择供应商", icon: "person.crop.circle") { choosing = true }
            }
            if let supplier {
                if !selected.isEmpty {
                    SwiftCard {
                        SectionHeading("已选 \(picked.count) 张入库单")
                        SwiftField(label: "本次付款金额（CNY）", value: Binding(get: { amount }, set: { entered = $0 }))
                    }
                }
                SwiftCard {
                    SectionHeading("待付款入库单")
                    if receipts.isEmpty {
                        if busy { ProgressView("正在加载 \(supplier.name ?? "") 的入库单") }
                        else if problem == nil { Text("所选范围没有待付款入库单。").foregroundStyle(.secondary) }
                    } else {
                        Button("选择前 \(min(receipts.count, 50)) 张入库单") {
                            selected = Set(receipts.prefix(50).map(\.id))
                            entered = nil
                        }.frame(minHeight: 44)
                    }
                    ForEach(receipts) { row in
                        Divider()
                        Toggle(isOn: Binding(get: { selected.contains(row.id) }, set: { checked in
                            if checked { selected.insert(row.id) } else { selected.remove(row.id) }
                            entered = nil
                        })) {
                            VStack(alignment: .leading, spacing: 4) {
                                Text("\(row.number ?? "") · ¥\(row.outstanding ?? "")").font(.subheadline.weight(.semibold)).monospacedDigit()
                                Text([row.businessDate, row.warehouse].compactMap { $0 }.joined(separator: " · "))
                                    .font(.caption).foregroundStyle(.secondary)
                            }
                        }.disabled(selected.count >= 50 && !selected.contains(row.id))
                    }
                    if let cursor { Button("加载更多") { Task { await load(after: cursor) } }.frame(minHeight: 44) }
                }
            }
        }.disabled(busy)
    }

    private var payment: some View {
        VStack(alignment: .leading, spacing: 12) {
            SwiftCard {
                SectionHeading("本次付款")
                Text("¥\(amount)").font(.title.bold().monospacedDigit()).foregroundStyle(Palette.accent)
                Button("复制金额") { copy("金额", amount) }.frame(minHeight: 44)
                Divider()
                SectionHeading("金额分摊")
                ForEach(allocations.indices, id: \.self) { index in
                    let (row, total) = allocations[index]
                    LabeledContent(row.number ?? "", value: "¥\(formatted(total))").monospacedDigit()
                }
            }
            SwiftCard {
                SectionHeading("收款资料")
                Picker("收款账户", selection: $accountIndex) {
                    Text("手动选择付款方式").tag(-1)
                    ForEach(Array((details?.accounts ?? []).enumerated()), id: \.offset) { index, row in
                        if !row.disabled { Text("\(receivingMethods[row.method] ?? row.method) · \(row.name)").tag(index) }
                    }
                }
                if let account {
                    Text(account.name).font(.headline)
                    if !account.bank.isEmpty { Text(account.bank) }
                    if !account.account.isEmpty {
                        Text(account.account).monospacedDigit().textSelection(.enabled)
                        Button("复制账号") { copy("账号", account.account) }.frame(minHeight: 44)
                    }
                    if !account.qr.isEmpty { PaymentCode(payload: account.qr) }
                } else {
                    Picker("付款方式", selection: $method) {
                        ForEach(settlementMethods.keys.sorted(), id: \.self) { name in Text(settlementMethods[name] ?? name).tag(name) }
                    }
                }
                if let copied { Text(copied).foregroundStyle(.secondary) }
            }
            SwiftCard {
                SectionHeading("付款登记")
                SwiftField(label: "付款流水号", value: $reference)
                SwiftField(label: "备注", value: $note)
                Text("在付款 App 核对收款人和金额。确认已付款后再登记。").font(.footnote)
            }
        }.disabled(busy)
    }

    private func copy(_ label: String, _ value: String) {
        UIPasteboard.general.string = value
        copied = "\(label)已复制"
    }

    private func formatted(_ value: Decimal) -> String {
        value.formatted(.number.locale(Locale(identifier: "en_US_POSIX")).grouping(.never).precision(.fractionLength(2)))
    }

    private func load(after: String = "") async {
        guard let supplier else { return }
        busy = true
        problem = nil
        defer { busy = false }
        do {
            if after.isEmpty {
                let profile = try await api.receiving(supplier.id)
                details = profile
                accountIndex = profile.accounts.firstIndex { $0.preferred && !$0.disabled } ?? profile.accounts.firstIndex { !$0.disabled } ?? -1
            }
            let page = try await api.list("/documents", cursor: after, warehouse: warehouse,
                filters: ["type": "receipt", "supplierId": supplier.id, "outstanding": "true", "from": from, "to": to], limit: 50)
            let previous = Set(receipts.map(\.id))
            receipts += page.items.filter { !previous.contains($0.id) }
            cursor = page.nextCursor
        } catch is CancellationError {}
        catch { problem = error.localizedDescription }
    }

    private func register() async {
        guard valid, let supplier else { return }
        var fields: [String: Any] = ["supplierId": supplier.id, "warehouseId": warehouse, "documentIds": selected.sorted(),
            "amount": amount, "method": account?.method ?? method, "reference": reference, "note": note]
        if account != nil, let details {
            fields["accountIndex"] = accountIndex
            fields["supplierVersion"] = details.version
        }
        busy = true
        problem = nil
        defer { busy = false }
        do {
            let data = try JSONSerialization.data(withJSONObject: fields, options: .sortedKeys)
            if data != fingerprint { fingerprint = data; key = UUID().uuidString }
            saved(try await api.write("/finance/settlements", fields, key: key))
        } catch { problem = error.localizedDescription }
    }
}
