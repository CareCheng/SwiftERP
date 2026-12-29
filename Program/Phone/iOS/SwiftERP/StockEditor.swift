import SwiftUI

private struct DraftLine: Identifiable {
    let id = UUID()
    let item: StockRecord
    var quantity: String
    var price = ""
    var serial = ""
    var batchNumber = ""
    var fields: [CustomEntry]
    let locked: Int

    init(_ item: StockRecord, receipt: Bool, full: Bool = false) {
        self.item = item
        quantity = full ? item.quantity ?? "1" : "1"
        fields = receipt ? item.receiptFields ?? [] : []
        locked = fields.count
    }

    init(_ line: LocalDraft.Line) {
        item = line.item
        quantity = line.quantity
        price = line.price
        serial = line.serial
        batchNumber = line.batchNumber ?? ""
        fields = line.fields
        locked = line.locked
    }

    var draft: LocalDraft.Line { LocalDraft.Line(item: item, quantity: quantity, price: price, serial: serial, fields: fields, locked: locked, batchNumber: batchNumber) }

    var sku: String { item.skuId ?? item.id }
    var serialLabel: String { item.serialLabel ?? "" }
    var quantityValue: Decimal { Decimal(string: decimalQuantity, locale: Locale(identifier: "en_US_POSIX")) ?? 0 }
    var priceValue: Decimal? { Decimal(string: price.replacingOccurrences(of: ",", with: "."), locale: Locale(identifier: "en_US_POSIX")) }
    var amount: Decimal {
        var raw = quantityValue * (priceValue ?? 0)
        var rounded = Decimal()
        NSDecimalRound(&rounded, &raw, 2, .plain)
        return rounded
    }
    var decimalQuantity: String { quantity.replacingOccurrences(of: ",", with: ".") }
    var valid: Bool {
        guard decimalQuantity.range(of: #"^[0-9]{1,10}(\.[0-9]{1,3})?$"#, options: .regularExpression) != nil,
            let number = Decimal(string: decimalQuantity), number > 0 else { return false }
        return item.quantity.flatMap { Decimal(string: $0) }.map { number <= $0 } ?? (number <= 1_000_000_000)
    }

    func payload(receipt: Bool, outputBatch: String?) -> [String: Any] {
        var values: [String: Any] = [receipt ? "skuId" : "sourceLineId": item.id, "quantity": decimalQuantity,
            "unitPrice": price.replacingOccurrences(of: ",", with: "."), "customFields": fields.map(\.payload)]
        if receipt {
            values["batchNumber"] = (outputBatch ?? batchNumber).trimmingCharacters(in: .whitespacesAndNewlines)
            if !serialLabel.isEmpty { values["serial"] = serial.trimmingCharacters(in: .whitespacesAndNewlines) }
        }
        return values
    }
}

struct StockEditor: View {
    let api: SwiftAPI
    let kind: StockAction
    let scopedWarehouse: String
    let defaultWarehouse: StockRecord?
    let original: StockRecord?
    var seed: [StockRecord] = []
    var offline: LocalOrder? = nil
    var production: ProductionDraft? = nil
    let close: () -> Void
    let saved: (WriteResult) -> Void

    @State private var warehouse: StockRecord?
    @State private var supplier: StockRecord?
    @State private var businessDate = ""
    @State private var dueDate = ""
    @State private var lines: [DraftLine] = []
    @State private var customFields: [CustomEntry] = []
    @State private var receiptFields: [CustomEntry] = []
    @State private var serialTracking = false
    @State private var serialLabel = ""
    @State private var expanded: UUID?
    @State private var contact = ""
    @State private var phone = ""
    @State private var note = ""
    @State private var name = ""
    @State private var code = ""
    @State private var unit = "件"
    @State private var itemKind = "goods"
    @State private var output: StockRecord?
    @State private var fee = ""
    @State private var outputBatch = ""
    @State private var address = ""
    @State private var variants = [ProductVariant()]
    @State private var productBarcode = ""
    @State private var accounts: [ReceivingAccount] = []
    @State private var profileVersion: Int?
    @State private var profileReady = false
    @State private var barcodeFilter = ""
    @State private var picker: String?
    @State private var initialized = false
    @State private var draftID = localDocumentID()
    @State private var confirmation = false
    @State private var busy = false
    @State private var error: String?
    @State private var errorAnchor = UUID()
    @State private var key = ""
    @State private var lastPayload: Data?

    private var editing: Bool { original != nil && ([.product, .supplier, .warehouse].contains(kind)) }
    private var work: ProductionDraft? { offline?.form?.production ?? production }
    private var receipt: Bool { kind == .receipt }
    private var posting: Bool { receipt || kind == .shipment }
    private var source: StockRecord? { !receipt ? lines.first?.item : nil }
    private var chosenWarehouse: StockRecord? { warehouse ?? defaultWarehouse }
    private var warehouseID: String { source?.warehouseId ?? chosenWarehouse?.id ?? scopedWarehouse }
    private var warehouseName: String { source?.warehouse ?? chosenWarehouse?.name ?? "选择仓库" }
    private var heading: String {
        switch picker {
        case "/warehouses": "选择仓库"
        case "/suppliers": "选择供应商"
        case "/finished-product": "选择成品 SKU"
        case "/products": "选择商品"
        case "/inventory": "选择库存批次"
        default: confirmation ? "确认提交" : editing ? (kind == .product ? "编辑商品" : kind == .supplier ? "编辑供应商" : "编辑仓库") : work != nil ? (receipt ? "完工入库" : "生产领料") : kind.title
        }
    }

    private var draft: LocalDraft {
        LocalDraft(type: kind.rawValue, date: businessDate, dueDate: dueDate, note: note,
            supplier: supplier, warehouse: chosenWarehouse, lines: lines.map(\.draft), production: work, output: output, fee: fee, outputBatch: outputBatch)
    }

    var body: some View {
        let returning = picker != nil
        SwiftSheet(title: heading, locked: busy, width: picker != nil ? 485 : confirmation ? 690 : posting ? 780 : kind == .product ? 620 : 480, page: posting || kind == .reversal,
            close: { if returning { picker = nil; barcodeFilter = "" } else { close() } },
            primaryTitle: picker == nil ? (busy ? "正在提交…" : confirmation ? "确认提交" : posting ? "核对单据" : kind == .reversal ? "确认冲销" : "保存") : nil,
            primaryDisabled: editing && !profileReady, primaryAction: { Task { await submit() } },
            back: returning ? ("返回单据", { picker = nil; barcodeFilter = "" }) :
                confirmation ? ("返回编辑", { confirmation = false; error = nil }) : nil,
            scrollTarget: error != nil ? errorAnchor : picker == nil && !confirmation ? expanded : nil) {
            if let error { ErrorMessage(message: error).id(errorAnchor) }
            if let picker {
                if picker == "/suppliers" {
                    Text("供应商为选填项。").font(.subheadline).foregroundStyle(.secondary)
                    Button {
                        supplier = nil; dueDate = ""; self.picker = nil
                    } label: {
                        Text("不指定供应商").frame(maxWidth: .infinity)
                    }.buttonStyle(SwiftAction())
                }
                ChoiceList(api: api, path: picker == "/finished-product" ? "/products" : picker, warehouse: picker == "/warehouses" ? scopedWarehouse : picker == "/inventory" ? warehouseID : "", barcode: barcodeFilter, itemKind: picker == "/finished-product" ? "finished" : "",
                    chooseGroup: picker == "/inventory" ? { group in addGroup(group); self.picker = nil } : nil) {
                    switch picker {
                    case "/warehouses": warehouse = $0
                    case "/suppliers": supplier = $0
                    case "/finished-product": output = $0
                    default: add($0)
                    }
                    self.picker = nil
                    barcodeFilter = ""
                }
            } else {
                Group {
                    if confirmation { review }
                    else if posting { postingForm }
                    else if let original, kind == .reversal {
                        Text("\(original.number ?? "") · \(original.warehouse ?? "") · \(original.lines?.count ?? 0) 项商品").font(.headline)
                        SwiftField(label: "冲销原因", value: $note)
                    } else { catalogForm }
                }.disabled(busy)

            }
        }
        .onAppear {
            guard !initialized else { return }
            initialized = true
            if let offline, let saved = offline.form {
                draftID = offline.id
                warehouse = saved.warehouse
                supplier = saved.supplier
                businessDate = saved.date
                dueDate = saved.dueDate
                note = saved.note
                lines = saved.lines.map(DraftLine.init)
                output = saved.output
                fee = saved.fee ?? ""
                outputBatch = saved.outputBatch ?? ""
                return
            }
            lines = work?.item.map { [DraftLine($0, receipt: true)] } ?? seed.map { DraftLine($0, receipt: false, full: true) }
            if lines.count == 1 { expanded = lines.first?.id }
            guard editing, let original else { return }
            name = original.name ?? ""
            code = original.code ?? ""
            address = original.address ?? ""
            profileVersion = original.version
            unit = original.unit ?? "件"
            itemKind = original.kind ?? "goods"
            customFields = original.customFields ?? []
            receiptFields = original.receiptFields ?? []
            serialLabel = original.serialLabel ?? ""
            serialTracking = !serialLabel.isEmpty
            contact = original.contact ?? ""
            phone = original.phone ?? ""
            note = original.note ?? ""
        }
        .onChange(of: draft) { _, updated in
            guard posting, initialized, offline != nil || !updated.lines.isEmpty || !updated.note.isEmpty || updated.supplier != nil || updated.output != nil else { return }
            do { try api.saveDraft(id: draftID, draft: updated) } catch { self.error = error.localizedDescription }
        }
        .task {
            do {
                if posting {
                    let today = try await api.clock().today
                    if businessDate.isEmpty { businessDate = today }
                } else if let original, editing {
                    if kind == .product {
                        let profile = try await api.product(original.id)
                        let item = profile.item
                        variants = profile.variants
                        productBarcode = item.productBarcode ?? ""
                        name = item.name ?? ""
                        unit = item.unit ?? "件"
                        itemKind = item.kind ?? "goods"
                        serialLabel = item.serialLabel ?? ""
                        serialTracking = !serialLabel.isEmpty
                        customFields = item.customFields ?? []
                        receiptFields = item.receiptFields ?? []
                        profileVersion = item.version
                    } else if kind == .supplier {
                        let profile = try await api.receiving(original.id)
                        guard profile.version == original.version else { throw APIFailure(message: "供应商档案已更新，请关闭并刷新列表") }
                        accounts = profile.accounts
                    }
                    profileReady = true
                }
            } catch is CancellationError {}
            catch { self.error = error.localizedDescription }
        }
    }

    private var review: some View {
        VStack(alignment: .leading, spacing: 10) {
            SwiftCard {
                SectionHeading("单据信息")
                LabeledContent("仓库", value: warehouseName)
                LabeledContent("业务日期", value: businessDate.isEmpty ? "组织当天" : businessDate)
                if work == nil {
                    if receipt { LabeledContent("供应商", value: supplier?.name ?? "未指定") }
                    totals
                } else if receipt {
                    LabeledContent("生产单", value: work?.number ?? "")
                    LabeledContent("加工费", value: fee.isEmpty ? "¥0.00" : "¥" + fee)
                } else { LabeledContent("成品", value: output?.catalogName ?? "") }
            }
            let groups = Dictionary(grouping: lines) { line in
                [line.sku, line.priceValue.map { NSDecimalNumber(decimal: $0).stringValue } ?? ""]
            }
            ForEach(groups.values.sorted { ($0.first?.item.nameAndCode ?? "", $0.first?.price ?? "") <
                ($1.first?.item.nameAndCode ?? "", $1.first?.price ?? "") }.compactMap(\.first)) { line in
                let key = [line.sku, line.priceValue.map { NSDecimalNumber(decimal: $0).stringValue } ?? ""]
                let group = groups[key, default: []]
                let quantity = group.reduce(Decimal.zero) { $0 + $1.quantityValue }
                let references = group.map {
                    let parts = receipt ? [work == nil ? $0.batchNumber : outputBatch, $0.serial] : [$0.item.batchNumber, $0.item.receiptNumber, $0.item.serial]
                    return parts.compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " / ")
                }.filter { !$0.isEmpty }.joined(separator: "、")
                SwiftCard {
                    Text("\(line.item.nameAndCode) · \(NSDecimalNumber(decimal: quantity).stringValue) \(line.item.unit ?? "")").font(.headline)
                    VisibleFields(entries: [("批次 / 按件码", references),
                        ("单价（CNY）", work == nil ? (line.price.isEmpty ? "待补" : line.price) : nil)])
                }
            }
        }
    }

    private var postingForm: some View {
        VStack(alignment: .leading, spacing: 12) {
            SwiftCard {
                SectionHeading("单据信息")
                if work != nil && !receipt {
                    WorkspaceRow(title: "成品 SKU", value: output?.catalogName ?? "选择成品") { picker = "/finished-product" }
                }
                if work != nil && receipt {
                    LabeledContent("生产单", value: work?.number ?? "")
                    SwiftField(label: "成品批次号", value: $outputBatch, scanLimit: 100)
                    SwiftField(label: "加工费（CNY）", value: $fee, keyboard: .decimalPad)
                }
                if receipt && work == nil {
                    WorkspaceRow(title: "供应商（选填）", value: supplier?.name ?? "未指定供应商", icon: "person.crop.circle") {
                        picker = "/suppliers"
                    }
                    Divider()
                }
                WorkspaceRow(title: receipt ? "入库仓库" : "出库仓库", value: warehouseName, icon: "building.2",
                    action: receipt || lines.isEmpty ? { picker = "/warehouses" } : nil)
                Divider()
                DateInput(label: "业务日期", value: $businessDate)
            }
            SectionHeading(receipt ? "商品明细" : "出库明细")
            if !lines.isEmpty && work == nil { totals }
            HStack(spacing: 8) {
                Button {
                    if let item = work?.item { add(item) }
                    else { barcodeFilter = ""; picker = receipt ? "/products" : "/inventory" }
                } label: {
                    Label(work?.item != nil ? "添加成品明细" : receipt ? "添加商品" : "添加库存批次", systemImage: "plus").frame(maxWidth: .infinity)
                }.buttonStyle(SwiftAction())
                    .disabled(work?.item != nil && work?.item?.serialLabel?.isEmpty != false && !lines.isEmpty)
                if receipt && work == nil { ScanButton(label: "扫码匹配商品", maxBytes: 100) { barcode in Task { await scan(barcode) } } }
            }.disabled(lines.count >= 50)
            ForEach($lines) { $line in
                let detail = (receipt ? [line.item.code, line.batchNumber, line.serial] : [line.item.batchNumber, line.item.receiptNumber, line.item.serial])
                    .compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: " · ")
                SwiftCard {
                    DisclosureGroup(isExpanded: Binding(get: { expanded == line.id }, set: { expanded = $0 ? line.id : nil })) {
                        VStack(alignment: .leading, spacing: 10) {
                            Divider()
                            VisibleFields(entries: [("来源供应商", line.item.supplier), ("可用量", line.item.quantity)])
                            ViewThatFits(in: .horizontal) {
                                HStack(alignment: .top, spacing: 12) { lineInputs($line) }.fixedSize(horizontal: true, vertical: false)
                                VStack(alignment: .leading, spacing: 10) { lineInputs($line) }
                            }
                            CustomFieldInputs(fields: $line.fields, title: receipt ? "入库信息" : "附加信息", locked: line.locked)
                            HStack(spacing: 8) {
                                Button("移除明细", role: .destructive) {
                                    let id = line.id
                                    lines.removeAll { $0.id == id }
                                    expanded = nil
                                }.frame(minHeight: 44)
                                if receipt {
                                    Button { expanded = nil } label: { Text("确定").frame(maxWidth: .infinity) }
                                        .buttonStyle(SwiftAction(primary: true))
                                }
                            }
                        }.padding(.top, 8)
                    } label: {
                        VStack(alignment: .leading, spacing: 4) {
                            Text(line.item.catalogName).font(.headline)
                            Text("\(line.quantity) \(line.item.unit ?? "")" + (work == nil ? " · " + (line.price.isEmpty ? "待补价格" : "¥" + line.price) : ""))
                                .font(.subheadline).monospacedDigit()
                            if !detail.isEmpty { Text(detail).font(.caption).foregroundStyle(.secondary) }
                        }.frame(minHeight: 44, alignment: .leading)
                    }
                }.id(line.id)
            }
            SwiftCard {
                SectionHeading("附加信息")
                if supplier != nil { DateInput(label: "付款到期日", value: $dueDate) }
                SwiftField(label: "单据备注", value: $note)
            }
        }
    }

    private var totals: some View {
        let count = Set(lines.map(\.sku)).count
        let amount = lines.reduce(Decimal.zero) { $0 + $1.amount }
        let missing = lines.filter { $0.priceValue == nil }.count
        return Text("\(count) 种商品 · \(lines.count) 条明细 · 已计价 ¥\(amount.formatted(.number.precision(.fractionLength(2))))" +
            (missing > 0 ? " · \(missing) 条待补价" : "")).font(.subheadline.weight(.semibold)).monospacedDigit()
    }

    @ViewBuilder
    private func lineInputs(_ line: Binding<DraftLine>) -> some View {
        let item = line.wrappedValue
        if item.serialLabel.isEmpty {
            SwiftField(label: "数量（\(item.item.unit ?? "")）", value: line.quantity, keyboard: .decimalPad).frame(maxWidth: 190)
        } else if receipt {
            SwiftField(label: item.serialLabel, value: line.serial, scanLimit: 120).frame(maxWidth: 300)
        }
        if receipt && work == nil { SwiftField(label: "批次号", value: line.batchNumber, scanLimit: 100) }
        if work == nil { SwiftField(label: receipt ? "入库单价（CNY）" : "出库单价（CNY）", value: line.price, keyboard: .decimalPad).frame(maxWidth: 210) }
    }

    private var catalogForm: some View {
        VStack(alignment: .leading, spacing: 12) {
            SwiftCard {
                SectionHeading("基本资料")
                SwiftField(label: kind == .product ? "商品名称" : kind == .supplier ? "供应商名称" : "仓库名称", value: $name)
                if kind != .product { Text(code.isEmpty ? "编码由系统生成" : "编码 \(code)").foregroundStyle(.secondary) }
                if kind == .warehouse { SwiftField(label: "仓库地址", value: $address) }
                if kind == .supplier {
                    SwiftField(label: "联系人", value: $contact)
                    SwiftField(label: "电话", value: $phone, keyboard: .phonePad)
                    SwiftField(label: "备注", value: $note)
                }
                if kind == .product {
                    SwiftField(label: "基本单位", value: $unit)
                    Picker("商品用途", selection: $itemKind) {
                        ForEach(ItemKind.allCases, id: \.self) { Text($0.label).tag($0.rawValue) }
                    }
                    Toggle("入库时录入每件 SN", isOn: $serialTracking).onChange(of: serialTracking) { _, enabled in
                        if enabled && serialLabel.isEmpty { serialLabel = "SN 码" }
                    }
                    if serialTracking { SwiftField(label: "按件码名称", value: $serialLabel) }
                }
            }
            if kind == .product {
                SectionHeading("商品规格")
                if !editing { Text("保存后自动生成 SKU").font(.subheadline).foregroundStyle(.secondary) }
                if variants.count > 1 || !productBarcode.isEmpty {
                    SwiftField(label: "商品通用码", value: $productBarcode, scanLimit: 100)
                }
                ForEach(variants.indices, id: \.self) { index in
                    SwiftCard {
                        if let code = variants[index].code { Text("SKU \(code)").font(.caption) }
                        if variants.count > 1 || !variants[index].specification.isEmpty {
                            SwiftField(label: "规格名称", value: $variants[index].specification)
                        }
                        SwiftField(label: "商品条码", value: $variants[index].barcode, scanLimit: 100)
                        if variants.count > 1 {
                            Button("移除规格") { variants.remove(at: index) }.buttonStyle(SwiftAction())
                        }
                    }
                }
                Button("添加规格") { variants.append(ProductVariant()) }.buttonStyle(SwiftAction()).disabled(variants.count >= 50)
                CustomFieldInputs(fields: $customFields, title: "商品自定义字段")
                CustomFieldInputs(fields: $receiptFields, title: "入库信息模板")
            } else if kind == .supplier {
                ReceivingFields(accounts: $accounts).disabled(editing && !profileReady)
                CustomFieldInputs(fields: $customFields)
            }
        }
    }

    private func add(_ item: StockRecord) {
        guard lines.count < 50 else { error = "单据最多 50 项商品"; return }
        guard receipt || !lines.contains(where: { $0.item.id == item.id }) else { error = "该批次已在单据内"; return }
        if !receipt, !warehouseID.isEmpty, item.warehouseId != warehouseID { error = "请选择同一仓库的批次"; return }
        let line = DraftLine(item, receipt: receipt)
        lines.append(line)
        expanded = line.id
        error = nil
    }

    private func addGroup(_ group: [StockRecord]) {
        let ids = Set(lines.map { $0.item.id })
        let fresh = group.filter { !ids.contains($0.id) }
        guard let first = fresh.first else { error = "这些批次已在单据内"; return }
        guard lines.count + fresh.count <= 50 else { error = "单据最多 50 条明细，请缩小筛选范围"; return }
        guard warehouseID.isEmpty || first.warehouseId == warehouseID else { error = "请选择同一仓库的批次"; return }
        lines.append(contentsOf: fresh.map { DraftLine($0, receipt: false, full: true) })
        expanded = nil
        error = nil
    }

    private func scan(_ barcode: String) async {
        busy = true
        defer { busy = false }
        do {
            let matches = try await api.list("/products", filters: ["barcode": barcode], limit: 2).items
            if matches.count == 1, let item = matches.first { add(item) }
            else if matches.count > 1 { barcodeFilter = barcode; picker = "/products" }
            else { error = "没有匹配的商品，请核对条码或手动选择" }
        } catch { self.error = error.localizedDescription }
    }

    private func submit() async {
        error = nil
        let path: String
        var fields: [String: Any]
        if posting {
            guard !warehouseID.isEmpty, !lines.isEmpty, lines.allSatisfy(\.valid) else {
                error = "请选择仓库并检查商品数量与批次可用量"
                return
            }
            if work != nil && !receipt && output == nil { error = "请选择生产后的成品"; return }
            if work != nil && receipt && !fee.isEmpty && fee.range(of: #"^[0-9]+([.,][0-9]{1,2})?$"#, options: .regularExpression) == nil {
                error = "请输入有效的加工费"
                return
            }
            let tagged = receipt ? lines.filter { !$0.serialLabel.isEmpty } : []
            let codes = tagged.map { $0.serial.trimmingCharacters(in: .whitespacesAndNewlines) }
            guard !codes.contains(where: \.isEmpty), Set(codes).count == codes.count else {
                error = "请填写各件商品的 SN 或按件码，按件码须唯一"
                return
            }
            guard lines.allSatisfy({ line in
                line.price.isEmpty || line.price.replacingOccurrences(of: ",", with: ".")
                    .range(of: #"^[0-9]+(\.[0-9]{1,2})?$"#, options: .regularExpression) != nil
            }) else { error = "请输入有效的单价（最多两位小数）"; return }
            if !confirmation { confirmation = true; return }
            path = "/documents"
            fields = ["type": kind.rawValue, "warehouseId": warehouseID, "supplierId": supplier?.id ?? "",
                "businessDate": businessDate, "dueDate": dueDate, "note": note, "lines": lines.map { $0.payload(receipt: receipt, outputBatch: work != nil ? outputBatch : nil) }]
            if let work {
                fields["production"] = receipt ? ["issueId": work.issueId ?? "", "processingCost": fee.replacingOccurrences(of: ",", with: ".")]
                    : ["outputSkuId": output?.id ?? ""]
            }
        } else if kind == .reversal, let original {
            path = "/documents/\(original.id)/reverse"
            fields = ["note": note]
        } else if kind == .product {
            path = original.map { "/products/\($0.id)" } ?? "/products"
            guard !serialTracking || !serialLabel.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
                error = "请填写按件码名称"
                return
            }
            fields = ["name": name, "unit": unit, "kind": itemKind, "customFields": customFields.map(\.payload),
                "receiptFields": receiptFields.map(\.payload), "serialLabel": serialTracking ? serialLabel : "",
                "productBarcode": productBarcode, "variants": variants.map(\.payload)]
        } else if kind == .supplier {
            path = original.map { "/suppliers/\($0.id)" } ?? "/suppliers"
            fields = ["name": name, "contact": contact, "phone": phone, "note": note, "customFields": customFields.map(\.payload),
                "receivingAccounts": accounts.map(\.payload)]
        } else {
            path = original.map { "/warehouses/\($0.id)" } ?? "/warehouses"
            fields = ["name": name, "address": address]
        }
        busy = true
        defer { busy = false }
        do {
            if posting {
                saved(try await api.submitStock(id: draftID, fields: fields, draft: draft))
                return
            }
            let fingerprint = try JSONSerialization.data(withJSONObject: fields, options: .sortedKeys)
            if lastPayload != fingerprint { lastPayload = fingerprint; key = UUID().uuidString }
            saved(try await api.write(path, fields, key: key, version: editing ? profileVersion : nil))
        } catch { self.error = error.localizedDescription }
    }
}
