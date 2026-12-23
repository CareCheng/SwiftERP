import SwiftUI
import UIKit
import WebKit

private enum Section: String, CaseIterable, Identifiable {
    case overview, inventory, documents, finance, catalog
    var id: Self { self }
    var title: String {
        switch self {
        case .overview: "工作台"
        case .inventory: "库存"
        case .documents: "单据"
        case .catalog: "档案"
        case .finance: "财务"
        }
    }

    var icon: String {
        switch self {
        case .overview: "square.grid.2x2"
        case .inventory: "shippingbox"
        case .documents: "doc.text"
        case .catalog: "tray.full"
        case .finance: "chart.bar"
        }
    }
}

enum StockAction: String, Identifiable {
    case receipt, shipment, reversal, product, warehouse, supplier
    var id: Self { self }
    var title: String {
        switch self {
        case .receipt: "新建入库"
        case .shipment: "新建出库"
        case .reversal: "冲销库存单据"
        case .product: "新建商品"
        case .warehouse: "新建仓库"
        case .supplier: "新增供应商"
        }
    }
}

private enum Overlay: Identifiable {
    case preferences, warehouse, detail(String), statement, settlement(StockRecord?, String, String), edit(StockAction, StockRecord?), product(StockRecord), ship([StockRecord])
    var id: String {
        switch self {
        case .preferences: "preferences"
        case .warehouse: "warehouse"
        case .statement: "receipt-statement"
        case .settlement: "supplier-settlement"
        case .ship: "shipment-batch"
        case .detail(let id): "detail-\(id)"
        case .product(let record): "product-\(record.id)"
        case .edit(let action, let record): "edit-\(action.rawValue)-\(record?.id ?? "")"
        }
    }
}

func movementLabel(_ value: String?) -> String {
    switch value {
    case "receipt": "入库"
    case "shipment": "出库"
    case "reversal": "冲销"
    default: "库存调整"
    }
}

struct Workbench: View {
    let api: SwiftAPI
    let session: Session
    @State private var section: Section = .overview
    @State private var warehouse: StockRecord?
    @State private var overlay: Overlay?
    @State private var revision = 0
    @State private var catalog = "/products"
    @State private var notice: String?
    @State private var noticeSection: Section?
    @State private var settlement: StockRecord?
    @State private var payments = false
    @State private var serverAnchor: Date?
    @State private var uptimeAtSync: TimeInterval = 0

    private var timeFormat: DateFormatter {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "zh_CN")
        formatter.calendar = Calendar(identifier: .gregorian)
        formatter.timeZone = TimeZone(identifier: session.timezone) ?? .gmt
        formatter.dateFormat = "yyyy年MM月dd日 HH:mm:ss"
        return formatter
    }

    private var warehouseID: String { session.user.warehouseId.isEmpty ? warehouse?.id ?? "" : session.user.warehouseId }

    var body: some View {
        TabView(selection: $section) {
            ForEach(Section.allCases) { tab in
                Tab(tab.title, systemImage: tab.icon, value: tab) {
                    NavigationStack {
                        workspacePage(tab) { pageContent(tab) }
                            .navigationTitle(tab.title)
                            .toolbar { warehouseToolbar }
                    }
                }
            }
        }
        .tabViewStyle(.sidebarAdaptable)
        .onChange(of: section) { _, next in
            if noticeSection != next { notice = nil }
        }
        .task(id: session.user.warehouseId) {
            guard !session.user.warehouseId.isEmpty else { return }
            warehouse = try? await api.list("/warehouses", warehouse: session.user.warehouseId).items.first
        }
        .task {
            while !Task.isCancelled {
                if let clock = try? await api.clock(), let date = ISO8601DateFormatter().date(from: clock.serverTime) {
                    uptimeAtSync = ProcessInfo.processInfo.systemUptime
                    serverAnchor = date
                }
                try? await Task.sleep(for: .seconds(60))
            }
        }
        .sheet(item: $overlay) { selection in
            switch selection {
            case .preferences:
                WorkspaceSettings(api: api, session: session, close: { overlay = nil })
            case .warehouse:
                SwiftSheet(title: "当前仓库", close: { overlay = nil }) {
                    ChoiceList(api: api, path: "/warehouses", warehouse: session.user.warehouseId) { warehouse = $0; overlay = nil }
                    if session.user.warehouseId.isEmpty {
                        Button("查看全部仓库") { warehouse = nil; overlay = nil }.buttonStyle(SwiftAction())
                    }
                }
            case .product(let record):
                SwiftSheet(title: record.name ?? "商品档案", close: { overlay = nil }) {
                    VisibleFields(entries: [("SKU", record.code), ("单位", record.unit), ("规格", record.specification), ("商品条码", record.barcode?.isEmpty == false ? record.barcode : record.productBarcode), ("录入 SN", record.serialLabel)]
                        + (record.customFields ?? []).map { ($0.name, Optional($0.displayedValue)) })
                }
            case .statement:
                StatementEditor(api: api, warehouse: warehouseID, initialSupplier: settlement,
                    pay: session.administrator ? { supplier, from, to in overlay = .settlement(supplier, from, to) } : nil, close: { overlay = nil })
            case .settlement(let supplier, let from, let to):
                SettlementEditor(api: api, warehouse: warehouseID, initialSupplier: supplier, from: from, to: to, close: { overlay = nil }) { result in
                    overlay = nil
                    notice = "付款已登记　\(result.number ?? "")"
                    noticeSection = .finance
                    revision += 1
                }
            case .detail(let id):
                Detail(api: api, id: id, session: session, finance: section == .finance, close: { overlay = nil; revision += 1 }) { record in
                    overlay = .edit(.reversal, record)
                }
            case .ship(let batch):
                StockEditor(api: api, kind: .shipment, scopedWarehouse: session.user.warehouseId, defaultWarehouse: warehouse,
                    original: nil, seed: batch, close: { overlay = nil }) { result in
                    overlay = nil; notice = result.number.map { "\($0) 已过账" }; revision += 1
                    noticeSection = .documents; section = .documents
                }
            case .edit(let kind, let record):
                StockEditor(api: api, kind: kind, scopedWarehouse: session.user.warehouseId, defaultWarehouse: warehouse,
                    original: record, close: { overlay = nil }) { result in
                    overlay = nil
                    let label = [.product, .warehouse, .supplier].contains(kind) ? "已保存" : "已过账"
                    notice = result.number.map { "\(label) · \($0)" } ?? label
                    revision += 1
                    let destination: Section = [.product, .warehouse, .supplier].contains(kind) ? .catalog : .documents
                    noticeSection = destination
                    section = destination
                }
            }
        }
    }

    @ToolbarContentBuilder
    private var warehouseToolbar: some ToolbarContent {
        ToolbarItemGroup(placement: .topBarTrailing) {
            Button {
                overlay = .warehouse
            } label: {
                Label(warehouse?.name ?? (warehouseID.isEmpty ? "全部仓库" : "指定仓库"),
                    systemImage: "building.2")
            }
            Button { overlay = .preferences } label: {
                Image(systemName: "person.crop.circle")
            }
            .accessibilityLabel("账户与设置")
        }
    }

    private func workspacePage<Content: View>(_ tab: Section, @ViewBuilder content: () -> Content) -> some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 15) {
                HStack(alignment: .firstTextBaseline, spacing: 10) {
                    Text(session.organizationName).font(.subheadline.weight(.semibold))
                        .foregroundStyle(.secondary)
                    Spacer(minLength: 4)
                    TimelineView(.periodic(from: .now, by: 1)) { _ in
                        let current = serverAnchor?.addingTimeInterval(ProcessInfo.processInfo.systemUptime - uptimeAtSync)
                        Text(current.map { timeFormat.string(from: $0) } ?? "同步服务器时间…")
                            .font(.caption.monospacedDigit()).foregroundStyle(.secondary)
                    }
                }
                if let notice, tab == section {
                    Label(notice, systemImage: "checkmark.circle.fill").foregroundStyle(Palette.accent)
                }
                content()
            }
            .frame(maxWidth: 760, alignment: .leading)
            .padding(.horizontal, 17).padding(.vertical, 12)
            .frame(maxWidth: .infinity)
        }
        .background(Palette.canvas)
        .scrollDismissesKeyboard(.interactively)
    }

    @ViewBuilder
    private func pageContent(_ tab: Section) -> some View {
        switch tab {
        case .overview:
            if session.canPost { actions }
            Overview(api: api, warehouse: warehouseID, revision: revision)
            Text("近期单据").font(.headline).accessibilityAddTraits(.isHeader)
            RecordList(api: api, path: "/documents", warehouse: warehouseID, revision: revision, searchEnabled: false, open: { open($0.id) })
        case .inventory:
            RecordList(api: api, path: "/inventory", warehouse: warehouseID, revision: revision,
                ship: session.canPost ? { overlay = .ship($0) } : nil, open: { if let source = $0.receiptId { open(source) } })
        case .documents:
            if session.canPost { actions }
            RecordList(api: api, path: "/documents", warehouse: warehouseID, revision: revision, open: { open($0.id) })
        case .catalog:
            Picker("档案类别", selection: $catalog) {
                Text("商品档案").tag("/products")
                Text("仓库档案").tag("/warehouses")
                Text("供应商").tag("/suppliers")
            }
            .pickerStyle(.segmented)
            if session.administrator {
                Button(catalogAction.title) {
                    overlay = .edit(catalogAction, nil)
                }.buttonStyle(SwiftAction(primary: true))
            }
            RecordList(api: api, path: catalog, warehouse: catalog == "/products" ? "" : warehouseID, revision: revision,
                settle: { settlement = $0; payments = true; section = .finance }, open: catalogOpen)
        case .finance:
            Picker("财务页面", selection: $payments) {
                Text("财务概览").tag(false)
                Text("供应商结算").tag(true)
            }.pickerStyle(.segmented)
            Button("制单 · 供应商入库汇总") { overlay = .statement }.buttonStyle(SwiftAction())
            if session.administrator {
                Button("登记供应商付款") { overlay = .settlement(settlement, "", "") }.buttonStyle(SwiftAction())
            }
            if payments {
                RecordList(api: api, path: "/documents", warehouse: warehouseID, revision: revision, finance: true,
                    initialSupplier: settlement, open: { open($0.id) }).id(settlement?.id ?? "")
            } else {
                FinanceView(api: api, warehouse: warehouseID, revision: revision)
            }

        }
    }

    private var catalogAction: StockAction {
        catalog == "/products" ? .product : catalog == "/suppliers" ? .supplier : .warehouse
    }

    private var catalogOpen: ((StockRecord) -> Void)? {
        if catalog != "/products" && !session.administrator { return nil }
        return { record in
            overlay = session.administrator ? .edit(catalogAction, record) : .product(record)
        }
    }

    private var actions: some View {
        HStack {
            Button("新建入库") { overlay = .edit(.receipt, nil) }.buttonStyle(SwiftAction(primary: true))
            Button("新建出库") { overlay = .edit(.shipment, nil) }.buttonStyle(SwiftAction())
        }
    }

    private func open(_ id: String) { overlay = .detail(id) }

}

private struct Overview: View {
    let api: SwiftAPI
    let warehouse: String
    let revision: Int
    @State private var data: Summary?
    @State private var error: String?
    @State private var refresh = 0

    var body: some View {
        SwiftCard {
            HStack {
                Text("库存概况").font(.headline)
                Spacer()
                Button("刷新") { refresh += 1 }.buttonStyle(SwiftAction())
            }
            ErrorMessage(message: error)
            if let data {
                LazyVGrid(columns: [GridItem(.adaptive(minimum: 124), spacing: 8)], spacing: 8) {
                    metric("商品 SKU", data.products)
                    metric("仓库", data.warehouses)
                    metric("有库存记录", data.stocked)
                    metric("今日过账", data.today)
                }
            } else if error == nil {
                ProgressView("正在加载")
            }
        }
        .task(id: "\(warehouse):\(revision):\(refresh)") {
            error = nil
            data = nil
            do { data = try await api.summary(warehouse: warehouse) }
            catch is CancellationError {}
            catch { self.error = error.localizedDescription }
        }
    }

    private func metric(_ label: String, _ value: Int) -> some View {
        VStack(alignment: .leading, spacing: 5) {
            Text(label).font(.subheadline).foregroundStyle(.secondary)
            Text(value.formatted()).font(.title2.bold()).monospacedDigit()
        }
        .frame(maxWidth: .infinity, alignment: .leading)
        .padding(10)
        .background(Palette.field, in: RoundedRectangle(cornerRadius: 10))
    }
}

struct RecordList: View {
    let api: SwiftAPI
    let path: String
    let warehouse: String
    let revision: Int
    var searchEnabled = true
    var finance = false
    var initialSupplier: StockRecord?
    var ship: (([StockRecord]) -> Void)?
    var settle: ((StockRecord) -> Void)?
    var open: ((StockRecord) -> Void)?
    @State private var query = ""
    @State private var cursors = [""]
    @State private var page: RecordPage?
    @State private var error: String?
    @State private var retry = 0
    @State private var from = ""
    @State private var to = ""
    @State private var type = ""
    @State private var supplier: StockRecord?
    @State private var selectingSupplier = false
    @State private var outstanding = false
    @State private var sku: StockRecord?
    @State private var selectingSku = false
    @State private var selected = Set<String>()
    @State private var selectionError: String?
    @State private var selecting = false
    @State private var showFilters = false

    private var filterKey: String { [from, to, type, supplier?.id ?? "", sku?.id ?? "", String(outstanding)].joined(separator: "|") }

    var body: some View {
        if searchEnabled {
            SwiftField(label: "搜索", value: Binding(get: { query }, set: { query = $0; cursors = [""] }),
                scanLimit: path == "/products" || path == "/inventory" ? 240 : nil)
            if path == "/documents" || path == "/suppliers" || path == "/inventory" {
                DisclosureGroup("筛选", isExpanded: $showFilters) {
                    if path != "/inventory" {
                        DateInput(label: "开始日期", value: $from)
                        DateInput(label: "结束日期", value: $to)
                    }
                    if path == "/inventory" {
                        Button(sku?.nameAndCode ?? "全部商品") { selectingSku = true }.buttonStyle(SwiftAction())
                        Button(supplier?.nameAndCode ?? "全部供应商") { selectingSupplier = true }.buttonStyle(SwiftAction())
                    }
                    if path == "/documents" {
                        if !finance {
                            Picker("单据类型", selection: $type) {
                                Text("全部").tag("")
                                Text("入库").tag("receipt")
                                Text("出库").tag("shipment")
                                Text("冲销").tag("reversal")
                            }
                        }
                        Button(supplier?.nameAndCode ?? "全部供应商") { selectingSupplier = true }.buttonStyle(SwiftAction())
                        Toggle("仅待付款", isOn: $outstanding)
                    }
                    Button("清除筛选") {
                        query = ""; from = ""; to = ""; type = ""; supplier = nil; sku = nil; outstanding = false; cursors = [""]
                    }.buttonStyle(SwiftAction())
                }
            }
        }
        if ship != nil {
            ErrorMessage(message: selectionError)
            HStack {
                Button("出库所选（\(selected.count)）") { startShipment(page?.items.filter { selected.contains($0.id) } ?? []) }
                    .buttonStyle(SwiftAction(primary: true)).disabled(selected.isEmpty)
                Button("按筛选结果出库") { Task { await shipFiltered() } }
                    .buttonStyle(SwiftAction()).disabled(selecting || page?.items.isEmpty != false)
            }
        }
        Group {
            if let error {
                ErrorMessage(message: error)
                Button("重试") { retry += 1 }.buttonStyle(SwiftAction())
            } else if let page {
                if page.items.isEmpty { SwiftCard { Text("暂无记录").foregroundStyle(.secondary) } }
                ForEach(searchEnabled ? page.items : Array(page.items.prefix(6))) { item in
                    if path == "/inventory" || path == "/suppliers" {
                        row(item)
                    } else if let open {
                        Button { open(item) } label: { row(item) }.buttonStyle(.plain)
                    } else {
                        row(item)
                    }
                }
                if searchEnabled && (cursors.count > 1 || page.nextCursor != nil) {
                    HStack {
                        Button("上一页") { cursors.removeLast() }.buttonStyle(SwiftAction()).disabled(cursors.count == 1)
                        Button("下一页") { if let next = page.nextCursor { cursors.append(next) } }
                            .buttonStyle(SwiftAction()).disabled(page.nextCursor == nil)
                    }
                }
            } else {
                ProgressView("正在加载")
            }
        }
        .onAppear {
            if let initialSupplier { supplier = initialSupplier }
            if finance || initialSupplier != nil { outstanding = true; showFilters = true }
        }
        .onChange(of: path) { _, _ in query = ""; from = ""; to = ""; cursors = [""] }
        .onChange(of: filterKey) { _, _ in cursors = [""] }
        .onChange(of: warehouse) { _, _ in cursors = [""] }
        .sheet(isPresented: $selectingSupplier) {
            SwiftSheet(title: "选择供应商", close: { selectingSupplier = false }) {
                ChoiceList(api: api, path: "/suppliers", warehouse: warehouse) { supplier = $0; selectingSupplier = false }
            }
        }
        .sheet(isPresented: $selectingSku) {
            SwiftSheet(title: "选择商品", close: { selectingSku = false }) {
                ChoiceList(api: api, path: "/products", warehouse: "") { sku = $0; selectingSku = false }
            }
        }
        .task(id: "\(path)|\(warehouse)|\(query)|\(cursors.last ?? "")|\(revision)|\(retry)|\(filterKey)") {
            selected = []
            selectionError = nil
            page = nil
            error = nil
            do {
                try await Task.sleep(for: .milliseconds(150))
                page = try await api.list(path, search: query, cursor: cursors.last ?? "", warehouse: warehouse,
                    filters: ["from": from, "to": to, "type": finance ? "receipt" : type, "supplierId": supplier?.id ?? "", "skuId": sku?.id ?? "", "withSupplier": finance ? "true" : "", "outstanding": outstanding ? "true" : ""])
            } catch is CancellationError {}
            catch { self.error = error.localizedDescription }
        }
    }

    private func startShipment(_ items: [StockRecord]) {
        guard !items.isEmpty else { selectionError = "没有可用的库存批次"; return }
        guard Set(items.compactMap(\.warehouseId)).count == 1 else { selectionError = "请选择同一仓库的批次"; return }
        selectionError = nil
        ship?(items)
    }

    private func shipFiltered() async {
        selecting = true
        defer { selecting = false }
        do {
            let result = try await api.list(path, search: query, warehouse: warehouse,
                filters: ["supplierId": supplier?.id ?? "", "skuId": sku?.id ?? ""], limit: 50)
            if result.nextCursor != nil { selectionError = "单据最多 50 个批次，请缩小筛选范围" }
            else { startShipment(result.items) }
        } catch { selectionError = error.localizedDescription }
    }

    private func row(_ item: StockRecord) -> some View {
        SwiftCard {
            Text(item.number.map { "\($0) · \(movementLabel(item.type))" } ?? item.catalogName).font(.headline)
            if let lines = item.lines, let line = lines.first {
                Text(lines.count > 1 ? "\(line.name) · 共 \(lines.count) 项" : "\(line.name) · \(line.quantity) \(line.unit)")
            }
            if let warehouse = item.warehouse { Text(warehouse).foregroundStyle(.secondary) }
            if let amount = item.quantity { Text("可用 \(amount) \(item.unit ?? "")").monospacedDigit().foregroundStyle(Palette.accent) }
            if let businessDate = item.businessDate { Text(businessDate).font(.caption).foregroundStyle(.secondary) }
            VisibleFields(entries: [("编码", item.code), ("地址", item.address),
                ("商品条码", item.barcode?.isEmpty == false ? item.barcode : item.productBarcode), ("入库批次", item.receiptNumber), ("供应商", item.supplier), ("金额（CNY）", item.amount),
                ("库存金额（CNY）", item.priced == false ? "待补价格" : item.stockValue), ("联系人", item.contact), ("电话", item.phone),
                ("备注", path == "/suppliers" ? item.note : nil), ("当前未付（CNY）", path == "/suppliers" || finance ? item.outstanding : nil),
                (item.serialLabel ?? "SN", item.serial)]
                + (item.customFields ?? []).map { ($0.name, Optional($0.displayedValue)) })
            if path == "/inventory" {
                if let ship {
                    let related = (page?.items ?? []).filter { $0.skuId == item.skuId && $0.warehouseId == item.warehouseId }
                    if item.serial?.isEmpty == false && related.count > 1 {
                        Button("选同商品（\(related.count)）") { selected.formUnion(related.map(\.id)) }.buttonStyle(SwiftAction())
                    }
                    Toggle("选择批次", isOn: Binding(get: { selected.contains(item.id) }, set: {
                        if $0 { selected.insert(item.id) } else { selected.remove(item.id) }
                    }))
                    Button("出库") { ship([item]) }.buttonStyle(SwiftAction(primary: true))
                }
                Button("查看入库单") { open?(item) }.buttonStyle(SwiftAction())
            }
            if path == "/suppliers" {
                if let open { Button("编辑供应商") { open(item) }.buttonStyle(SwiftAction()) }
                if let settle, (Decimal(string: item.outstanding ?? "") ?? 0) > 0 {
                    Button("查看待付款") { settle(item) }.buttonStyle(SwiftAction())
                }
            }
        }
    }
}

struct ChoiceList: View {
    let api: SwiftAPI
    let path: String
    let warehouse: String
    var barcode = ""
    var chooseGroup: (([StockRecord]) -> Void)? = nil
    let choose: (StockRecord) -> Void
    @State private var search = ""
    @State private var cursor = ""
    @State private var result: RecordPage?
    @State private var error: String?

    var body: some View {
        SwiftField(label: path == "/products" ? "搜索名称、SKU 或条码" : path == "/suppliers" ? "搜索名称、联系人或电话" : path == "/inventory" ? "搜索商品、供应商或入库单号" : "搜索仓库",
            value: Binding(get: { search }, set: { search = $0; cursor = "" }))
        VStack(alignment: .leading, spacing: 8) {
            ErrorMessage(message: error)
            if let result {
                if result.items.isEmpty { Text("暂无选项") }
                if let chooseGroup {
                    let groups = Dictionary(grouping: result.items.filter { $0.serial?.isEmpty == false }) {
                        ($0.warehouseId ?? "") + ($0.skuId ?? "")
                    }
                    ForEach(groups.keys.sorted(), id: \.self) { key in
                        if let group = groups[key], group.count > 1, let first = group.first {
                            Button("添加本页 \(first.name ?? "") · \(first.warehouse ?? "") · \(group.count) 件") {
                                chooseGroup(group)
                            }.buttonStyle(SwiftAction())
                        }
                    }
                }
                ForEach(result.items) { item in
                    Button { choose(item) } label: {
                        VStack(alignment: .leading, spacing: 3) {
                            Text(item.name ?? "").font(.headline)
                            let detail = choiceDetail(item)
                            if !detail.isEmpty { Text(detail).font(.caption).foregroundStyle(.secondary).lineLimit(1) }
                        }.frame(maxWidth: .infinity, alignment: .leading)
                    }.buttonStyle(SwiftAction())
                }
                if !cursor.isEmpty { Button("首页") { cursor = "" }.buttonStyle(SwiftAction()) }
                if let next = result.nextCursor { Button("下一页") { cursor = next }.buttonStyle(SwiftAction()) }
            } else if error == nil {
                ProgressView("正在加载")
            }
        }
        .task(id: search + "|" + cursor) {
            error = nil
            result = nil
            do {
                try await Task.sleep(for: .milliseconds(150))
                result = try await api.list(path, search: search, cursor: cursor, warehouse: warehouse, filters: ["barcode": barcode])
            } catch is CancellationError {}
            catch { self.error = error.localizedDescription }
        }
    }
    private func choiceDetail(_ row: StockRecord) -> String {
        let parts: [String?]
        switch path {
        case "/products":
            let code = row.barcode?.isEmpty == false ? row.barcode : row.productBarcode
            parts = [row.specification, code, row.unit]
        case "/inventory":
            parts = [row.specification, row.serial?.isEmpty == false ? row.serial : row.receiptNumber,
                     "可用 \(row.quantity ?? "") \(row.unit ?? "")"]
        case "/suppliers": parts = [row.contact, row.phone]
        default: parts = [row.address]
        }
        return parts.compactMap { $0 }.filter { !$0.isEmpty }.joined(separator: "　")
    }

}

struct Detail: View {
    let api: SwiftAPI
    let id: String
    let session: Session
    let finance: Bool
    let close: () -> Void
    let reverse: (StockRecord) -> Void
    @State private var selected: String?
    @State private var row: StockRecord?
    @State private var error: String?
    @State private var revision = 0
    @State private var printing = false
    @State private var preview: PrintableDocument?
    @State private var editing = false
    @State private var saving = false
    @State private var paying = false
    @State private var paper = "continuous"
    @State private var prices = true
    @State private var fields = true
    @State private var signature = true

    var body: some View {
        SwiftSheet(title: row?.number ?? "库存单据", locked: saving || printing || paying, width: 860, close: close) {
            ErrorMessage(message: error)
            if let row {
                SwiftCard {
                    Text(movementLabel(row.type) + (row.reversedById?.isEmpty == false ? " · 已冲销" : " · 已过账")).font(.headline)
                    Text("\(row.businessDate ?? "") · \(row.warehouse ?? "") · 经办 \(row.actor ?? "")")
                    VisibleFields(entries: [("供应商", row.supplier), ("付款到期日", row.dueDate),
                        ("单据金额（CNY）", row.amount), ("备注", row.note)])
                }
                if editing {
                    CorrectionView(api: api, document: row, locked: $saving, close: { editing = false }) {
                        editing = false; revision += 1
                    }
                } else {
                    if finance, row.type == "receipt", row.supplierId?.isEmpty == false {
                        PaymentView(api: api, document: row, admin: session.administrator, revision: revision,
                            lock: { paying = $0 }) { revision += 1 }.id(row.id)
                    }
                    ForEach(row.lines ?? []) { line in
                        SwiftCard {
                            Text("\(line.name) · \(line.code)").font(.headline)
                            Text("\(line.quantity) \(line.unit) · 单价 \(line.unitPrice.isEmpty ? "待补" : line.unitPrice)").monospacedDigit()
                            VisibleFields(entries: [(line.serialLabel, line.serial), ("金额（CNY）", line.amount), ("来源供应商", line.sourceSupplier), ("过账后批次余量", line.balanceAfter)]
                                + line.customFields.map { ($0.name, Optional($0.displayedValue)) })
                            if !line.sourceDocumentId.isEmpty {
                                Button("查看来源 \(line.sourceNumber)") { selected = line.sourceDocumentId }.buttonStyle(SwiftAction())
                            }
                        }
                    }
                    ForEach(row.relatedShipments ?? []) { shipment in
                        Button("\(shipment.number) · 关联出库\(shipment.reversed ? "（已冲销）" : "")") {
                            selected = shipment.id
                        }.buttonStyle(SwiftAction())
                    }
                    if let original = row.reversesId, !original.isEmpty {
                        Button("查看原单") { selected = original }.buttonStyle(SwiftAction())
                    }
                    if let reversed = row.reversedById, !reversed.isEmpty {
                        Button("查看冲销单") { selected = reversed }.buttonStyle(SwiftAction())
                    } else if row.type != "reversal", session.canPost {
                        HStack {
                            Button("更正资料 / 价格") { editing = true }.buttonStyle(SwiftAction()).disabled(paying)
                            Button("冲销") { reverse(row) }.buttonStyle(SwiftAction()).disabled(paying)
                        }
                    }
                    if let amendments = row.amendments, !amendments.isEmpty {
                        DisclosureGroup("修改记录") {
                            ForEach(amendments, id: \.version) { entry in
                                Text("版本 \(entry.version) · \(entry.actor) · \(entry.reason)")
                            }
                        }
                    }
                    DisclosureGroup("打印设置") {
                        Picker("纸张", selection: $paper) {
                            Text("241 × 93 mm 连续纸").tag("continuous")
                            Text("A4").tag("a4")
                        }
                        Toggle("显示价格", isOn: $prices)
                        Toggle("显示自定义字段", isOn: $fields)
                        Toggle("显示签字栏", isOn: $signature)
                    }
                    Button("预览打印") { Task { await printRecord(row.id) } }.buttonStyle(SwiftAction(primary: true)).disabled(printing)
                }
            } else if error == nil { ProgressView("正在加载") }
        }
        .sheet(item: $preview) { document in
            PrintSheet(document: document, close: { preview = nil })
        }
        .task(id: "\(selected ?? id)|\(revision)") {
            error = nil
            if row?.id != (selected ?? id) { row = nil }
            do { row = try await api.document(selected ?? id) }
            catch is CancellationError {}
            catch { self.error = error.localizedDescription }
        }
    }

    private func printRecord(_ id: String) async {
        printing = true
        defer { printing = false }
        do {
            preview = try await api.printable(id, paper: paper, prices: prices, fields: fields, signature: signature)
        } catch { self.error = error.localizedDescription }
    }
}

private struct CorrectionView: View {
    struct Line: Identifiable {
        let id, name: String
        var price: String
        var fields: [CustomEntry]
    }

    let api: SwiftAPI
    let document: StockRecord
    @Binding var locked: Bool
    let close: () -> Void
    let saved: () -> Void
    @State private var lines: [Line] = []
    @State private var reason = ""
    @State private var note = ""
    @State private var due = ""
    @State private var error: String?
    @State private var key = ""
    @State private var prior: Data?

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            ErrorMessage(message: error)
            SwiftField(label: "修改原因", value: $reason)
            SwiftField(label: "单据备注", value: $note)
            if document.supplierId?.isEmpty == false { DateInput(label: "付款到期日", value: $due) }
            ForEach($lines) { $line in
                SwiftCard {
                    Text(line.name).font(.headline)
                    SwiftField(label: "更正单价（CNY）", value: $line.price, keyboard: .decimalPad)
                        .disabled(document.paid != "0.00")
                    CustomFieldInputs(fields: $line.fields)
                }
            }
            HStack {
                Button("取消修改", action: close).buttonStyle(SwiftAction())
                Button("保存修改") { Task { await commit() } }.buttonStyle(SwiftAction(primary: true))
            }
        }.disabled(locked)
        .onAppear {
            note = document.note ?? ""; due = document.dueDate ?? ""
            lines = (document.lines ?? []).map { Line(id: $0.id, name: $0.name, price: $0.unitPrice, fields: $0.customFields) }
        }
    }

    private func commit() async {
        guard let version = document.version else { return }
        let payload: [String: Any] = ["reason": reason, "note": note, "dueDate": due,
            "lines": lines.map { ["id": $0.id, "unitPrice": $0.price.replacingOccurrences(of: ",", with: "."),
                "customFields": $0.fields.map(\.payload)] as [String: Any] }]
        locked = true
        error = nil
        defer { locked = false }
        do {
            let fingerprint = try JSONSerialization.data(withJSONObject: payload, options: .sortedKeys)
            if prior != fingerprint { prior = fingerprint; key = UUID().uuidString }
            _ = try await api.write("/documents/\(document.id)", payload, key: key, version: version)
            saved()
        } catch { self.error = error.localizedDescription }
    }
}

struct VisibleFields: View {
    let entries: [(String, String?)]

    var body: some View {
        ForEach(entries.indices, id: \.self) { index in
            let (label, value) = entries[index]
            if let value, !value.isEmpty {
                Text("\(label) · \(value)").monospacedDigit()
            }
        }
    }
}

struct DateInput: View {
    let label: String
    @Binding var value: String

    private var formatter: DateFormatter {
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = .gmt
        formatter.dateFormat = "yyyy-MM-dd"
        return formatter
    }

    var body: some View {
        HStack {
            if value.isEmpty {
                Button(label) { value = formatter.string(from: .now) }.buttonStyle(SwiftAction())
            } else {
                DatePicker(label, selection: Binding(get: { formatter.date(from: value) ?? .now },
                    set: { value = formatter.string(from: $0) }), displayedComponents: .date)
                    .environment(\.timeZone, .gmt)
                Button("清除") { value = "" }.buttonStyle(SwiftAction())
                    .accessibilityLabel("清除\(label)")
            }
        }
    }
}

struct CustomFieldInputs: View {
    @Binding var fields: [CustomEntry]
    var title = "自定义字段"
    var locked = 0

    var body: some View {
        Text(title).font(.headline)
        ForEach(fields.indices, id: \.self) { index in
            SwiftCard {
                if index < locked {
                    Text(fields[index].name).font(.headline)
                } else {
                    SwiftField(label: "字段名称", value: $fields[index].name)
                    HStack {
                        Picker("类型", selection: $fields[index].type) {
                            Text("文本").tag("text")
                            Text("日期").tag("date")
                            Text("开关").tag("switch")
                            Text("下拉").tag("select")
                        }.onChange(of: fields[index].type) { _, _ in
                            fields[index].value = ""; fields[index].options = nil
                        }
                        Button("移除") { fields.remove(at: index) }.buttonStyle(SwiftAction())
                    }
                    if fields[index].type == "select" {
                        SwiftField(label: "选项（逗号分隔）", value: Binding(
                            get: { fields[index].options?.joined(separator: ",") ?? "" },
                            set: { fields[index].options = $0.components(separatedBy: ","); fields[index].value = "" }))
                    }
                }
                FieldContent(field: $fields[index], label: index < locked ? fields[index].name : "内容")
            }
        }
        Button("添加字段") { fields.append(CustomEntry()) }.buttonStyle(SwiftAction()).disabled(fields.count >= 16)
    }
}

private struct FieldContent: View {
    @Binding var field: CustomEntry
    let label: String

    var body: some View {
        switch field.type {
        case "date": DateInput(label: label, value: $field.value)
        case "switch":
            Toggle(label, isOn: Binding(get: { field.value == "true" }, set: { field.value = String($0) }))
            Button(field.value.isEmpty ? "设为关闭" : "留空") {
                field.value = field.value.isEmpty ? "false" : ""
            }.buttonStyle(SwiftAction())
        case "select":
            Picker(label, selection: $field.value) {
                Text("留空").tag("")
                ForEach(Array(Set((field.options ?? []).map { $0.trimmingCharacters(in: .whitespaces) }.filter { !$0.isEmpty })).sorted(), id: \.self) { value in
                    Text(value).tag(value)
                }
            }
        default: SwiftField(label: label, value: $field.value)
        }
    }
}

private struct StatementEditor: View {
    let api: SwiftAPI
    let warehouse: String
    let initialSupplier: StockRecord?
    let pay: ((StockRecord, String, String) -> Void)?
    let close: () -> Void

    @State private var supplier: StockRecord?
    @State private var choosing = false
    @State private var from = ""
    @State private var to = ""
    @State private var paper = "continuous"
    @State private var busy = false
    @State private var error: String?
    @State private var preview: PrintableDocument?

    var body: some View {
        SwiftSheet(title: choosing ? "选择供应商" : "制单 · 供应商入库汇总", locked: busy, width: 530,
            close: { if choosing { choosing = false } else { close() } },
            primaryTitle: choosing ? nil : busy ? "生成中…" : "生成预览",
            primaryDisabled: supplier == nil || from.isEmpty || to.isEmpty,
            primaryAction: { Task { await prepare() } }) {
            ErrorMessage(message: error)
            if choosing {
                ChoiceList(api: api, path: "/suppliers", warehouse: warehouse) { supplier = $0; choosing = false }
            } else {
                Button(supplier?.nameAndCode ?? "选择供应商") { choosing = true }.buttonStyle(SwiftAction()).disabled(busy)
                DateInput(label: "开始日期", value: $from).disabled(busy)
                DateInput(label: "结束日期", value: $to).disabled(busy)
                Picker("纸张", selection: $paper) {
                    Text("241 × 93 mm 连续纸").tag("continuous")
                    Text("A4").tag("a4")
                }.disabled(busy)
            }
        }
        .sheet(item: $preview) { document in PrintSheet(document: document, settle: pay.map { callback in
            { if let supplier { preview = nil; callback(supplier, from, to) } }
        }, close: { preview = nil }) }
        .task {
            if supplier == nil { supplier = initialSupplier }
            do {
                let date = try await api.clock().today
                if from.isEmpty { from = date }
                if to.isEmpty { to = date }
            } catch is CancellationError {}
            catch { self.error = error.localizedDescription }
        }
    }

    private func prepare() async {
        guard let supplier else { return }
        busy = true
        error = nil
        defer { busy = false }
        do { preview = try await api.receiptStatement(warehouse: warehouse, supplier: supplier.id, from: from, to: to, paper: paper) }
        catch { self.error = error.localizedDescription }
    }
}

private struct PrintSheet: View {
    let document: PrintableDocument
    var settle: (() -> Void)? = nil
    let close: () -> Void
    @State private var error: String?

    var body: some View {
        SwiftSheet(title: document.title, width: 860, scrolls: false, close: close,
            primaryTitle: "打印", primaryAction: printSheet) {
            VStack(alignment: .leading, spacing: 8) {
                ErrorMessage(message: error)
                if let settle { Button("去结算", action: settle).buttonStyle(SwiftAction()) }
                PrintPage(html: document.html)
            }.padding(.horizontal, 12)
        }
    }

    private func printSheet() {
        let controller = UIPrintInteractionController.shared
        let info = UIPrintInfo(dictionary: nil)
        info.jobName = document.title
        info.outputType = .general
        controller.printInfo = info
        controller.printFormatter = UIMarkupTextPrintFormatter(markupText: document.html)
        let presented: Bool
        if UIDevice.current.userInterfaceIdiom == .pad {
            guard let window = UIApplication.shared.connectedScenes
                .compactMap({ $0 as? UIWindowScene })
                .first(where: { $0.activationState == .foregroundActive })?.keyWindow else {
                error = "无法定位系统打印界面"
                return
            }
            let anchor = CGRect(x: window.bounds.midX, y: window.bounds.midY, width: 1, height: 1)
            presented = controller.present(from: anchor, in: window, animated: true, completionHandler: nil)
        } else {
            presented = controller.present(animated: true, completionHandler: nil)
        }
        if !presented { error = "无法打开系统打印界面" }
    }
}

private struct PrintPage: UIViewRepresentable {
    let html: String

    func makeUIView(context: Context) -> WKWebView {
        let configuration = WKWebViewConfiguration()
        configuration.defaultWebpagePreferences.allowsContentJavaScript = false
        let view = WKWebView(frame: .zero, configuration: configuration)
        view.loadHTMLString(html, baseURL: nil)
        return view
    }

    func updateUIView(_ view: WKWebView, context: Context) {}
}

private struct FinanceView: View {
    let api: SwiftAPI
    let warehouse: String
    let revision: Int
    @State private var from = ""
    @State private var to = ""
    @State private var queryFrom = ""
    @State private var queryTo = ""
    @State private var refresh = 0
    @State private var report: FinancialReport?
    @State private var error: String?

    var body: some View {
        SwiftCard {
            DateInput(label: "开始日期", value: $from)
            DateInput(label: "结束日期", value: $to)
            HStack {
                Button("查询") { queryFrom = from; queryTo = to; refresh += 1 }.buttonStyle(SwiftAction(primary: true))
                Button("今天") { from = ""; to = ""; queryFrom = ""; queryTo = ""; refresh += 1 }.buttonStyle(SwiftAction())
            }
            ErrorMessage(message: error)
            if let report {
                Text("\(report.from) 至 \(report.to) · \(report.currency)").font(.headline)
                Text("组织时区 \(report.timezone)").font(.caption)
                Text("当前已计价库存 · \(report.stockValue)")
                Text("当前供应商欠款 · \(report.outstanding)")
                Text("未计价库存项 · \(report.unpricedBalances)")
                values(report.totals)
            } else if error == nil { ProgressView("正在加载") }
        }
        if let report, report.days.count > 1 {
            ForEach(report.days, id: \.date) { day in
                SwiftCard {
                    Text(day.date).font(.headline)
                    values(day)
                }
            }
        }
        Color.clear.frame(height: 0)
            .task(id: "\(warehouse)|\(revision)|\(refresh)") {
                report = nil
                error = nil
                do { report = try await api.finance(warehouse: warehouse, from: queryFrom, to: queryTo) }
                catch is CancellationError {}
                catch { self.error = error.localizedDescription }
            }
    }

    private func values(_ day: FinancialDay) -> some View {
        VisibleFields(entries: [("入库金额", day.receipts), ("出库金额", day.shipments), ("已计价出库成本", day.shipmentCost),
            ("销售毛利", day.grossProfit.isEmpty ? "成本或售价缺失" : day.grossProfit), ("供应商净付款", day.payments),
            ("未定价入库笔数", String(day.unpricedReceipts)), ("金额或成本不全的出库笔数", String(day.incompleteShipments))])
    }
}

private struct PaymentView: View {
    let api: SwiftAPI
    let document: StockRecord
    let admin: Bool
    let revision: Int
    let lock: (Bool) -> Void
    let changed: () -> Void
    @State private var page: RecordPage?
    @State private var cursor = ""
    @State private var edit: String?
    @State private var amount = ""
    @State private var note = ""
    @State private var reference = ""
    @State private var date = ""
    @State private var method = "bank"
    @State private var today = ""
    @State private var error: String?
    @State private var busy = false
    @State private var key = ""
    @State private var lastTarget = ""
    @State private var lastFields: [String: String] = [:]

    private var path: String { "/documents/\(document.id)/payments" }
    private let methods = settlementMethods
    private var settlementSummary: String {
        if document.reversedById?.isEmpty == false { return "入库单已冲销" }
        if document.amount?.isEmpty != false { return "补齐入库商品价格后可登记付款" }
        return "应付 \(document.amount ?? "") CNY · 已付 \(document.paid ?? "0.00") CNY · 未付 \(document.outstanding ?? "0.00") CNY"
    }

    var body: some View {
        SwiftCard {
            Text("供应商结算").font(.headline)
            Text(settlementSummary).monospacedDigit()
            ErrorMessage(message: error)
            if let page {
                ForEach(page.items) { payment in
                    Text("\(payment.businessDate ?? "") · \(payment.amount ?? "") CNY").monospacedDigit()
                    VisibleFields(entries: [("方式", payment.reversesId?.isEmpty == false ? "付款冲销" : methods[payment.method ?? ""]),
                        ("结算单", payment.settlementNumber), ("收款人", payment.receivingName), ("账号尾号", payment.receivingTail),
                        ("付款参考号", payment.reference), ("备注", payment.note)])
                    if payment.reversedById?.isEmpty == false {
                        Text("已冲销").foregroundStyle(.secondary)
                    } else if admin, edit == nil, payment.reversesId?.isEmpty != false {
                        Button("冲销付款") { note = ""; edit = payment.id; error = nil }.buttonStyle(SwiftAction())
                    }
                }
                if !cursor.isEmpty {
                    Button("最新付款") { cursor = "" }.buttonStyle(SwiftAction())
                }
                if let next = page.nextCursor {
                    Button("更早付款") { cursor = next }.buttonStyle(SwiftAction())
                }
            }
            if admin, edit == nil, (Decimal(string: document.outstanding ?? "") ?? 0) > 0 {
                Button("登记付款") {
                    amount = document.outstanding ?? ""
                    reference = ""; note = ""; date = today; method = "bank"; error = nil; edit = "new"
                }.buttonStyle(SwiftAction(primary: true))
            }
            if let edit {
                if edit == "new" {
                    SwiftField(label: "付款金额（CNY）", value: $amount, keyboard: .decimalPad).disabled(busy)
                    Picker("付款方式", selection: $method) {
                        ForEach(methods.keys.sorted(), id: \.self) { name in Text(methods[name] ?? name).tag(name) }
                    }.disabled(busy)
                    SwiftField(label: "付款参考号（可选）", value: $reference).disabled(busy)
                    DateInput(label: "付款日期", value: $date).disabled(busy)
                }
                SwiftField(label: edit == "new" ? "付款备注" : "付款冲销原因", value: $note).disabled(busy)
                HStack {
                    Button("取消") { self.edit = nil }.buttonStyle(SwiftAction()).disabled(busy)
                    Button(edit == "new" ? "确认付款" : "确认冲销付款") { Task { await submit(edit) } }
                        .buttonStyle(SwiftAction(primary: true)).disabled(busy)
                }
            }
        }
        .task(id: "\(path)|\(revision)|\(cursor)") {
            do { page = try await api.list(path, cursor: cursor); today = try await api.clock().today }
            catch is CancellationError {}
            catch { self.error = error.localizedDescription }
        }
    }

    private func submit(_ edit: String) async {
        let newPayment = edit == "new"
        let target = newPayment ? path : "\(path)/\(edit)/reverse"
        let fields = newPayment ? ["amount": amount.replacingOccurrences(of: ",", with: "."), "reference": reference,
            "businessDate": date, "note": note, "method": method] : ["note": note]
        if target != lastTarget || fields != lastFields {
            lastTarget = target
            lastFields = fields
            key = UUID().uuidString
        }
        busy = true
        lock(true)
        error = nil
        defer { busy = false; lock(false) }
        do {
            _ = try await api.write(target, fields, key: key)
            key = ""
            lastTarget = ""
            self.edit = nil
            cursor = ""
            changed()
        } catch { self.error = error.localizedDescription }
    }
}
