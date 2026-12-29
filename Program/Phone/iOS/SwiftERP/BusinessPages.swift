import SwiftUI

enum FinanceScreen: String, CaseIterable, Identifiable {
    case report, statistics, settlements, movements, statement

    var id: Self { self }

    var title: String {
        switch self {
        case .report: "经营报表"
        case .statistics: "数据统计"
        case .settlements: "供应商结算"
        case .movements: "出入库明细"
        case .statement: "入库汇总制单"
        }
    }

    var icon: String {
        switch self {
        case .report: "doc.text"
        case .statistics: "chart.bar.xaxis"
        case .settlements: "wallet.bifold"
        case .movements: "arrow.left.arrow.right"
        case .statement: "printer"
        }
    }
}

struct FinanceSupplier: Hashable {
    let id, name: String

    init(_ row: StockRecord) {
        id = row.id
        name = row.name ?? ""
    }

    var record: StockRecord { StockRecord(id: id, name: name) }
}

struct FinanceDates: Hashable {
    var from = ""
    var to = ""
    var filters: [String: String] { ["from": from, "to": to] }
    var label: String { [from, to == from ? "" : to].filter { !$0.isEmpty }.joined(separator: " 至 ") }
}

enum FinancePreset: String, CaseIterable {
    case today, month, year

    var title: String {
        switch self {
        case .today: "今天"
        case .month: "本月"
        case .year: "本年"
        }
    }
}

struct FinancePeriod: Hashable {
    var preset: FinancePreset? = .month
    var dates = FinanceDates()

    var filters: [String: String] {
        if let preset { return ["period": preset.rawValue] }
        return dates.filters
    }
}

struct FinanceSelection: Hashable {
    let screen: FinanceScreen
    var period = FinancePeriod()
    var direction = ""
    var supplier: FinanceSupplier?
    var group = ReportGroup.day
}

@MainActor @Observable
private final class BusinessResult<Value> {
    var value: Value?
    var error: String?
    var retry = 0

    func load(_ request: @MainActor () async throws -> Value) async {
        value = nil
        error = nil
        do {
            let result = try await request()
            try Task.checkCancellation()
            value = result
        } catch is CancellationError {
        } catch {
            if !Task.isCancelled { self.error = error.localizedDescription }
        }
    }
}

@MainActor @ViewBuilder
private func resultContent<Value, Content: View>(_ result: BusinessResult<Value>,
                                                  @ViewBuilder content: (Value) -> Content) -> some View {
    if let error = result.error {
        SwiftCard {
            ErrorMessage(message: error)
            Button("重试") { result.retry += 1 }.buttonStyle(SwiftAction())
        }
    } else if let value = result.value {
        content(value)
    } else {
        ProgressView("正在加载")
    }
}

struct WorkbenchOverview: View {
    let api: SwiftAPI
    let warehouse: String
    let revision: Int
    let finance: (FinanceSelection) -> Void
    let inventory: () -> Void
    let documents: () -> Void
    let open: (String) -> Void
    @State private var result = BusinessResult<Summary>()
    private let columns = [GridItem(.adaptive(minimum: 138), spacing: 8)]

    var body: some View {
        resultContent(result) { summary in
            if let today = summary.activity.last {
                HStack {
                    VStack(alignment: .leading, spacing: 4) {
                        SectionHeading("今日作业")
                        Text(summary.businessDate).font(.caption).foregroundStyle(.secondary)
                    }
                    Spacer()
                    Button("刷新") { result.retry += 1 }.buttonStyle(SwiftAction())
                }
                LazyVGrid(columns: columns, spacing: 8) {
                    tile("入库单据", "\(today.receipts) 张", "tray.and.arrow.down") { movements("receipt") }
                    tile("出库单据", "\(today.shipments) 张", "tray.and.arrow.up") { movements("shipment") }
                    tile("冲销单据", "\(today.reversals) 张", "arrow.uturn.backward")
                    tile("待付款单据", "\(summary.outstandingDocuments) 张", FinanceScreen.settlements.icon, action: settlements)
                }
                WorkbenchCharts(summary: summary) { date in
                    let dates = FinanceDates(from: date, to: date)
                    finance(FinanceSelection(screen: .movements, period: FinancePeriod(preset: nil, dates: dates)))
                }
                SectionHeading("库存与应付")
                ValuationChart(stocked: summary.stocked, unpriced: summary.unpricedBalances)
                LazyVGrid(columns: columns, spacing: 8) {
                    tile("库存已计价金额", "\(summary.stockValue) \(summary.currency)", "shippingbox", action: inventory)
                    tile("在库批次", "\(summary.stocked) 批", "square.stack.3d.up")
                    tile("库存待补价", "\(summary.unpricedBalances) 批", "exclamationmark.circle")
                    tile("当前供应商应付", "\(summary.outstanding) \(summary.currency)", "creditcard", action: settlements)
                }
            }
            SwiftCard {
                SectionHeading("常用入口")
                WorkspaceRow(title: "库存余额", icon: "shippingbox", action: inventory)
                WorkspaceRow(title: "出入库单据", icon: "doc.on.doc", action: documents)
                WorkspaceRow(title: "经营报表", icon: FinanceScreen.report.icon) { finance(FinanceSelection(screen: .report)) }
            }
            SwiftCard {
                SectionHeading("近期单据")
                if summary.recent.isEmpty {
                    Text("暂无过账单据").foregroundStyle(.secondary)
                }
                ForEach(summary.recent) { row in
                    let status = row.reversed ? " · 已冲销" : ""
                    let amount = row.amount.isEmpty ? "待计价" : "\(row.amount) \(summary.currency)"
                    WorkspaceRow(title: "\(row.number) · \(movementLabel(row.type))\(status)",
                        value: "\(row.businessDate) · \(row.warehouse) · \(amount)", icon: "doc.text") { open(row.id) }
                }
            }
        }
        .task(id: "\(warehouse)|\(revision)|\(result.retry)") {
            await result.load { try await api.summary(warehouse: warehouse) }
        }
    }

    private func movements(_ type: String) {
        finance(FinanceSelection(screen: .movements, period: FinancePeriod(preset: .today), direction: type))
    }

    private func settlements() { finance(FinanceSelection(screen: .settlements)) }

    @ViewBuilder
    private func tile(_ label: String, _ value: String, _ icon: String, action: (() -> Void)? = nil) -> some View {
        let body = SwiftCard {
            HStack {
                Image(systemName: icon).font(.body.weight(.semibold)).foregroundStyle(Palette.accent)
                    .frame(width: 34, height: 34).background(Palette.field, in: RoundedRectangle(cornerRadius: 9))
                    .accessibilityHidden(true)
                Spacer(minLength: 0)
                if action != nil {
                    Image(systemName: "chevron.right").font(.caption).foregroundStyle(.secondary).accessibilityHidden(true)
                }
            }
            Text(label).font(.caption).foregroundStyle(.secondary)
            Text(value).font(.headline).monospacedDigit()
        }
        if let action {
            Button(action: action) { body }.buttonStyle(.plain)
        } else {
            body.accessibilityElement(children: .combine)
        }
    }
}

struct FinanceTabs: View {
    let selected: FinanceScreen
    let change: (FinanceScreen) -> Void

    var body: some View {
        ScrollViewReader { reader in
            ScrollView(.horizontal) {
                HStack(spacing: 4) {
                    ForEach(FinanceScreen.allCases) { screen in
                        Button { change(screen) } label: {
                            Text(screen.title).font(.subheadline.weight(.semibold))
                                .fixedSize()
                                .padding(.horizontal, 13)
                                .frame(minHeight: 44)
                                .foregroundStyle(selected == screen ? Palette.accentInk : Color.primary)
                                .background(selected == screen ? Palette.accent : Color.clear, in: RoundedRectangle(cornerRadius: 15))
                                .contentShape(.rect)
                        }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(selected == screen ? .isSelected : [])
                        .id(screen)
                    }
                }.padding(4)
            }
            .scrollIndicators(.hidden)
            .onAppear { reader.scrollTo(selected, anchor: .center) }
            .onChange(of: selected) { _, next in reader.scrollTo(next, anchor: .center) }
        }
        .accessibilityLabel("财务页面")
    }
}

struct FinancePage: View {
    let api: SwiftAPI
    let warehouse: String
    let revision: Int
    let selection: FinanceSelection
    let change: (FinanceSelection) -> Void
    let rememberFilters: (FinanceSelection) -> Void
    let pay: ((StockRecord?, String, String) -> Void)?
    let open: (String, Bool) -> Void

    var body: some View {
        switch selection.screen {
        case .report, .statistics:
            ReportPage(api: api, warehouse: warehouse, revision: revision, selection: selection,
                change: change, rememberFilters: rememberFilters)
        case .movements:
            MovementPage(api: api, warehouse: warehouse, revision: revision, route: selection) { open($0, false) }
        case .settlements:
            SettlementsPage(api: api, warehouse: warehouse, revision: revision, initial: selection.supplier, pay: pay) { open($0, true) }
        case .statement:
            StatementPage(api: api, warehouse: warehouse, pay: pay)
        }
    }
}

private struct PeriodPicker: View {
    let period: FinancePeriod
    var resolved: FinanceDates?
    var timezone: String?
    let choose: (FinancePeriod) -> Void
    @State private var open = false
    @State private var draft = FinanceDates()

    var body: some View {
        SwiftCard {
            WorkspaceRow(title: "统计期间", value: resolved?.label ?? period.preset?.title ?? period.dates.label, icon: "calendar") {
                draft = resolved ?? period.dates
                open = true
            }
            if let timezone { Text(timezone).font(.caption).foregroundStyle(.secondary) }
        }
        .sheet(isPresented: $open) {
            SwiftSheet(title: "选择统计期间", width: 480, close: { open = false }, primaryTitle: "应用日期",
                primaryDisabled: draft.from.isEmpty || draft.to < draft.from,
                primaryAction: { apply(FinancePeriod(preset: nil, dates: draft)) }) {
                HStack(spacing: 8) {
                    ForEach(FinancePreset.allCases, id: \.self) { preset in
                        Button(preset.title) { apply(FinancePeriod(preset: preset)) }
                            .buttonStyle(SwiftAction(primary: period.preset == preset))
                    }
                }
                SwiftCard {
                    SectionHeading("自定义日期")
                    DateInput(label: "开始日期", value: $draft.from)
                    DateInput(label: "结束日期", value: $draft.to)
                }
            }
        }
    }

    private func apply(_ selection: FinancePeriod) { choose(selection); open = false }
}

enum ReportGroup: String, CaseIterable {
    case day, month, year

    var title: String {
        switch self {
        case .day: "按日"
        case .month: "按月"
        case .year: "按年"
        }
    }

    func label(_ date: String) -> String {
        switch self {
        case .day: date
        case .month: String(date.prefix(7))
        case .year: String(date.prefix(4))
        }
    }
}

private struct ReportPage: View {
    let api: SwiftAPI
    let warehouse: String
    let revision: Int
    let selection: FinanceSelection
    let change: (FinanceSelection) -> Void
    let rememberFilters: (FinanceSelection) -> Void
    @State private var period: FinancePeriod
    @State private var group: ReportGroup
    @State private var result = BusinessResult<FinancialReport>()

    init(api: SwiftAPI, warehouse: String, revision: Int, selection: FinanceSelection,
         change: @escaping (FinanceSelection) -> Void, rememberFilters: @escaping (FinanceSelection) -> Void) {
        self.api = api
        self.warehouse = warehouse
        self.revision = revision
        self.selection = selection
        self.change = change
        self.rememberFilters = rememberFilters
        _period = State(initialValue: selection.period)
        _group = State(initialValue: selection.group)
    }

    private var statistical: Bool { selection.screen == .statistics }

    var body: some View {
        PeriodPicker(period: period, resolved: result.value.map { FinanceDates(from: $0.from, to: $0.to) },
            timezone: result.value.map { "\($0.timezone) · \($0.currency)" }) { next in
            period = next
            if let preset = next.preset { group = preset == .year ? .month : .day }
            saveFilters()
        }
        if statistical {
            SwiftCard {
                Picker("汇总粒度", selection: Binding(get: { group }, set: { group = $0; saveFilters() })) {
                    ForEach(ReportGroup.allCases, id: \.self) { Text($0.title).tag($0) }
                }
            }
        }
        resultContent(result) { report in
            if statistical {
                SectionHeading("分期统计")
                Text("金额单位 \(report.currency) · 共 \(report.periods?.count ?? 0) 个期间")
                    .font(.caption).foregroundStyle(.secondary)
                ForEach(report.periods ?? []) { bucket in
                    SwiftCard {
                        WorkspaceRow(title: group.label(bucket.from), icon: "arrow.left.arrow.right") {
                            let dates = FinanceDates(from: bucket.from, to: bucket.to)
                            change(FinanceSelection(screen: .movements, period: FinancePeriod(preset: nil, dates: dates)))
                        }
                        AmountRows(amounts: bucket.amounts)
                    }
                }
            } else {
                SwiftCard {
                    SectionHeading("期间汇总")
                    Text("金额单位 \(report.currency) · 按业务日累计，含关联冲销")
                        .font(.caption).foregroundStyle(.secondary)
                    AmountRows(amounts: report.totals)
                }
                SwiftCard {
                    SectionHeading("当前余额")
                    AmountRow("库存已计价金额", "\(report.stockValue) \(report.currency)")
                    AmountRow("供应商应付余额", "\(report.outstanding) \(report.currency)")
                    AmountRow("库存待补价", "\(report.unpricedBalances) 批")
                }
            }
        }
        .task(id: queryID) {
            await result.load {
                let report = try await api.finance(warehouse: warehouse, group: statistical ? group.rawValue : "total", filters: period.filters)
                if statistical && report.periods == nil { throw APIFailure(message: "请升级服务端以使用分期统计") }
                return report
            }
        }
    }

    private func saveFilters() {
        rememberFilters(FinanceSelection(screen: selection.screen, period: period, group: group))
    }

    private var queryID: [String] { [warehouse, String(revision), period.preset?.rawValue ?? "", period.dates.from,
        period.dates.to, group.rawValue, String(result.retry)] }
}

private struct AmountRows: View {
    let amounts: FinancialAmounts

    var body: some View {
        AmountRow("入库金额", amounts.receipts)
        AmountRow("出库金额", amounts.shipments)
        AmountRow("出库成本", amounts.shipmentCost)
        AmountRow("销售毛利", amounts.grossProfit.isEmpty ? "待核算" : amounts.grossProfit, emphasized: true)
        AmountRow("供应商净付款", amounts.payments)
        if amounts.unpricedReceipts > 0 || amounts.incompleteShipments > 0 {
            Divider()
            Text("待补价入库 \(amounts.unpricedReceipts) 行 · 售价或成本不全的出库 \(amounts.incompleteShipments) 行")
                .font(.caption).foregroundStyle(.secondary)
        }
    }
}

private struct AmountRow: View {
    let label, value: String
    let emphasized: Bool

    init(_ label: String, _ value: String, emphasized: Bool = false) {
        self.label = label
        self.value = value
        self.emphasized = emphasized
    }

    var body: some View {
        LabeledContent {
            Text(value).multilineTextAlignment(.trailing).monospacedDigit().fontWeight(.semibold)
                .foregroundStyle(emphasized ? Palette.accent : Color.primary)
        } label: {
            Text(label).foregroundStyle(.secondary)
        }.font(.subheadline)
    }
}

private struct LedgerResult<Row> {
    let items: [Row]
    let next: String?
    var dates: FinanceDates?
    var scope: String?

    init(_ ledger: FinancialLedger<Row>) where Row: Decodable {
        items = ledger.items
        next = ledger.nextCursor
        dates = FinanceDates(from: ledger.from, to: ledger.to)
        scope = "\(ledger.timezone) · \(ledger.currency)"
    }

    init(items: [Row], next: String?) {
        self.items = items
        self.next = next
    }
}

private struct LedgerList<Row: Identifiable, Controls: View, Content: View>: View {
    let searchLabel: String
    var empty = "该范围内暂无记录"
    let key: [String: String]
    let load: @MainActor (String, String) async throws -> LedgerResult<Row>
    @ViewBuilder let controls: (LedgerResult<Row>?) -> Controls
    @ViewBuilder let row: (Row) -> Content
    @State private var search = ""
    @State private var savedCursors = [""]
    @State private var pagingKey: [String: String] = [:]
    @State private var result = BusinessResult<LedgerResult<Row>>()

    private var filterKey: [String: String] { key.merging(["search": search]) { _, new in new } }
    private var cursors: [String] { filterKey == pagingKey ? savedCursors : [""] }

    var body: some View {
        controls(result.value)
        SwiftField(label: searchLabel, value: $search)
        resultContent(result) { page in
            if page.items.isEmpty { SwiftCard { Text(empty).foregroundStyle(.secondary) } }
            ForEach(page.items, content: row)
            if cursors.count > 1 || page.next != nil {
                HStack {
                    Button("上一页") { move(Array(cursors.dropLast())) }.buttonStyle(SwiftAction()).disabled(cursors.count == 1)
                    Spacer()
                    Text("第 \(cursors.count) 页").font(.caption).foregroundStyle(.secondary)
                    Spacer()
                    Button("下一页") { if let next = page.next { move(cursors + [next]) } }
                        .buttonStyle(SwiftAction()).disabled(page.next == nil)
                }
            }
        }
        .task(id: filterKey.merging(["cursor": cursors.last ?? "", "retry": String(result.retry)]) { _, new in new }) {
            await result.load {
                try await Task.sleep(for: .milliseconds(150))
                return try await load(search, cursors.last ?? "")
            }
        }
    }

    private func move(_ pages: [String]) { pagingKey = filterKey; savedCursors = pages }
}

private func entryStatus(_ status: String, payment: Bool = false) -> String {
    switch status {
    case "reversed": "已冲销"
    case "reversal": "冲销"
    default: payment ? "已登记" : "已过账"
    }
}

private struct MovementPage: View {
    let api: SwiftAPI
    let warehouse: String
    let revision: Int
    let open: (String) -> Void
    @State private var period: FinancePeriod
    @State private var direction: String

    init(api: SwiftAPI, warehouse: String, revision: Int, route: FinanceSelection, open: @escaping (String) -> Void) {
        self.api = api
        self.warehouse = warehouse
        self.revision = revision
        self.open = open
        _period = State(initialValue: route.period)
        _direction = State(initialValue: route.direction)
    }

    var body: some View {
        let filters = period.filters.merging(["type": direction]) { _, new in new }
        LedgerList(searchLabel: "搜索单号、商品、SKU 或 SN",
            key: filters.merging(["warehouse": warehouse, "revision": String(revision)]) { _, new in new }) { search, cursor in
            let ledger: FinancialLedger<FinancialMovement> = try await api.ledger("/finance/movements",
                warehouse: warehouse, search: search, cursor: cursor, filters: filters)
            return LedgerResult(ledger)
        } controls: { ledger in
            PeriodPicker(period: period, resolved: ledger?.dates, timezone: ledger?.scope) { period = $0 }
            SwiftCard {
                Picker("出入库类型", selection: $direction) {
                    Text("全部").tag("")
                    Text("入库").tag("receipt")
                    Text("出库").tag("shipment")
                }
            }
        } row: { item in
            SwiftCard {
                WorkspaceRow(title: item.name, value: item.number, icon: FinanceScreen.movements.icon) { open(item.documentId) }
                Text("\(item.businessDate) · \(item.warehouse) · \(productionMovementLabel(item.type, item.purpose)) · \(entryStatus(item.status))")
                    .font(.caption).foregroundStyle(.secondary)
                Text([item.code, item.serial, item.supplier].filter { !$0.isEmpty }.joined(separator: " · "))
                    .font(.caption).foregroundStyle(.secondary)
                let quantity = item.quantity.hasPrefix("-") ? item.quantity : "+\(item.quantity)"
                AmountRow("库存增减", "\(quantity) \(item.unit)")
                AmountRow("单价（CNY）", item.unitPrice.isEmpty ? "待补价" : item.unitPrice)
                AmountRow("金额（CNY）", item.amount.isEmpty ? "待补价" : item.amount)
                if item.type == "shipment" {
                    AmountRow(item.purpose == "production_issue" ? "原料领用成本（CNY）" : "出库成本（CNY）", item.shipmentCost.isEmpty ? "待核算" : item.shipmentCost)
                }
            }
        }
    }
}

private struct SettlementsPage: View {
    let api: SwiftAPI
    let warehouse: String
    let revision: Int
    let pay: ((StockRecord?, String, String) -> Void)?
    let open: (String) -> Void
    @State private var history = false
    @State private var supplier: StockRecord?
    @State private var choosing = false
    @State private var pendingDates = FinanceDates()
    @State private var editingDates = false
    @State private var draft = FinanceDates()
    @State private var paymentPeriod = FinancePeriod()

    init(api: SwiftAPI, warehouse: String, revision: Int, initial: FinanceSupplier?,
         pay: ((StockRecord?, String, String) -> Void)?, open: @escaping (String) -> Void) {
        self.api = api
        self.warehouse = warehouse
        self.revision = revision
        self.pay = pay
        self.open = open
        _supplier = State(initialValue: initial?.record)
    }

    var body: some View {
        Picker("结算页面", selection: $history) {
            Text("待付款").tag(false)
            Text("付款流水").tag(true)
        }.pickerStyle(.segmented)
        if !history, let pay {
            Button {
                pay(supplier, pendingDates.from, pendingDates.to)
            } label: {
                Label("登记供应商付款", systemImage: "plus").frame(maxWidth: .infinity)
            }.buttonStyle(SwiftAction(primary: true))
        }
        SwiftCard {
            WorkspaceRow(title: "供应商", value: supplier?.nameAndCode ?? "全部供应商", icon: "person.crop.circle") { choosing = true }
            if supplier != nil { Button("清除供应商") { supplier = nil }.buttonStyle(SwiftAction()) }
        }
        .sheet(isPresented: $choosing) {
            SwiftSheet(title: "选择供应商", close: { choosing = false }) {
                ChoiceList(api: api, path: "/suppliers", warehouse: warehouse) { supplier = $0; choosing = false }
            }
        }
        if history { paymentLedger } else { pendingLedger }
    }

    private var scope: [String: String] { ["warehouse": warehouse, "revision": String(revision), "supplierId": supplier?.id ?? ""] }

    private var paymentLedger: some View {
        let filters = paymentPeriod.filters.merging(["supplierId": supplier?.id ?? ""]) { _, new in new }
        return LedgerList(searchLabel: "搜索结算单号、供应商或参考号",
            key: filters.merging(scope) { _, new in new }) { search, cursor in
            let ledger: FinancialLedger<FinancialPayment> = try await api.ledger("/finance/payments",
                warehouse: warehouse, search: search, cursor: cursor, filters: filters)
            return LedgerResult(ledger)
        } controls: { ledger in
            PeriodPicker(period: paymentPeriod, resolved: ledger?.dates, timezone: ledger?.scope) { paymentPeriod = $0 }
        } row: { item in
            SwiftCard {
                WorkspaceRow(title: item.settlementNumber, value: item.number, icon: FinanceScreen.settlements.icon) { open(item.documentId) }
                Text("\(item.businessDate) · \(item.supplier) · \(item.warehouse)").font(.caption).foregroundStyle(.secondary)
                Text([settlementMethods[item.method], entryStatus(item.status, payment: true),
                    item.reference.isEmpty ? nil : item.reference].compactMap { $0 }.joined(separator: " · "))
                    .font(.caption).foregroundStyle(.secondary)
                AmountRow("分摊金额（CNY）", item.amount, emphasized: true)
            }
        }
    }

    private var pendingLedger: some View {
        let filters = pendingDates.filters.merging(["supplierId": supplier?.id ?? "", "type": "receipt", "outstanding": "true"]) { _, new in new }
        return LedgerList(searchLabel: "搜索入库单号、供应商或商品", empty: "没有符合条件的待付款单据",
            key: filters.merging(scope) { _, new in new }) { search, cursor in
            let page = try await api.list("/documents", search: search, cursor: cursor, warehouse: warehouse, filters: filters, limit: 15)
            return LedgerResult(items: page.items, next: page.nextCursor)
        } controls: { _ in pendingDateOptions } row: { item in
            SwiftCard {
                WorkspaceRow(title: item.number ?? "入库单", value: item.supplier, icon: "doc.text") { open(item.id) }
                Text([item.businessDate, item.warehouse].compactMap { $0 }.joined(separator: " · "))
                    .font(.caption).foregroundStyle(.secondary)
                AmountRow("应付（CNY）", item.amount ?? "—")
                AmountRow("已付（CNY）", item.paid ?? "—")
                AmountRow("未付（CNY）", item.outstanding ?? "—", emphasized: true)
            }
        }
    }

    private var pendingDateOptions: some View {
        SwiftCard {
            WorkspaceRow(title: "入库日期", value: pendingDates.label.isEmpty ? "全部日期" : pendingDates.label, icon: "calendar") {
                draft = pendingDates
                editingDates = true
            }
        }
        .sheet(isPresented: $editingDates) {
            SwiftSheet(title: "筛选入库日期", width: 480, close: { editingDates = false }, primaryTitle: "应用日期",
                primaryDisabled: !draft.from.isEmpty && !draft.to.isEmpty && draft.to < draft.from,
                primaryAction: { pendingDates = draft; editingDates = false }) {
                DateInput(label: "开始日期", value: $draft.from)
                DateInput(label: "结束日期", value: $draft.to)
                Button("全部日期") { pendingDates = FinanceDates(); editingDates = false }.buttonStyle(SwiftAction())
            }
        }
    }
}
