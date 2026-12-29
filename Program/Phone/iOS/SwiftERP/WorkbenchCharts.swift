import Charts
import SwiftUI

private enum ChartSeries: String, Identifiable {
    case receipts, shipments, reversals, receiptAmount, shipmentAmount, paymentAmount

    var id: Self { self }

    var name: String {
        switch self {
        case .receipts: "入库"
        case .shipments: "出库"
        case .reversals: "冲销"
        case .receiptAmount: "入库净额"
        case .shipmentAmount: "出库净额"
        case .paymentAmount: "供应商净付款"
        }
    }

    var color: Color {
        switch self {
        case .receipts, .receiptAmount: Palette.accent
        case .shipments, .shipmentAmount: .teal
        case .reversals, .paymentAmount: .orange
        }
    }

    var dash: [CGFloat] {
        switch self {
        case .shipmentAmount: [6, 3]
        case .paymentAmount: [2, 3]
        default: []
        }
    }

    func value(_ day: Summary.Activity) -> String {
        switch self {
        case .receipts: String(day.receipts)
        case .shipments: String(day.shipments)
        case .reversals: String(day.reversals)
        case .receiptAmount: day.receiptAmount
        case .shipmentAmount: day.shipmentAmount
        case .paymentAmount: day.paymentAmount
        }
    }
}

struct WorkbenchCharts: View {
    let summary: Summary
    let open: (String) -> Void
    @State private var window = 7
    @State private var date: String?

    var body: some View {
        let days = Array(summary.activity.suffix(window))
        if let selected = days.first(where: { $0.date == date }) ?? days.last {
            SwiftCard {
                SectionHeading("业务趋势")
                Picker("趋势范围", selection: $window) {
                    Text("近 7 日").tag(7)
                    Text("近 30 日").tag(30)
                }.pickerStyle(.segmented)
                Picker("查看业务日", selection: Binding(get: { selected.date }, set: { date = $0 })) {
                    ForEach(days) { day in Text(day.date).tag(day.date) }
                }
            }
            TrendCard(days: days, series: [.receipts, .shipments, .reversals], selected: selected, date: $date, unit: "张", isCount: true)
            TrendCard(days: days, series: [.receiptAmount, .shipmentAmount, .paymentAmount],
                selected: selected, date: $date, unit: summary.currency, isCount: false, detail: { open(selected.date) })
        }
    }
}

private struct TrendCard: View {
    let days: [Summary.Activity]
    let series: [ChartSeries]
    let selected: Summary.Activity
    @Binding var date: String?
    let unit: String
    let isCount: Bool
    var detail: (() -> Void)?

    var body: some View {
        SwiftCard {
            SectionHeading(isCount ? "仓库作业量" : "金额走势")
            Text(isCount ? "按业务日统计单据张数" : "已计价净额，含冲销 · \(unit)")
                .font(.caption).foregroundStyle(.secondary)
            plot
            ViewThatFits(in: .horizontal) {
                HStack(alignment: .top, spacing: 14) { readouts }
                VStack(alignment: .leading, spacing: 6) { readouts }
            }
            if let detail {
                Button(action: detail) {
                    Label("查看当日明细", systemImage: "arrow.right")
                }.buttonStyle(SwiftAction())
            }
        }
    }

    private var tickDates: [String] {
        if days.count < 8 { return days.map(\.date) }
        return days.indices.filter { ($0 % 7 == 0 && $0 < days.count - 3) || $0 == days.count - 1 }.map { days[$0].date }
    }

    private var plot: some View {
        Chart {
            RuleMark(x: .value("选中业务日", selected.date))
                .foregroundStyle(Palette.border)
                .accessibilityHidden(true)
            if !isCount {
                RuleMark(y: .value("零线", 0)).foregroundStyle(Palette.border).accessibilityHidden(true)
            }
            ForEach(days) { day in
                ForEach(series) { item in
                    if isCount {
                        BarMark(x: .value("业务日", day.date), y: .value(item.name, Int(item.value(day)) ?? 0))
                            .position(by: .value("单据类型", item.name))
                            .foregroundStyle(item.color)
                    } else {
                        LineMark(x: .value("业务日", day.date),
                            y: .value(item.name, Double(item.value(day)) ?? 0), series: .value("金额科目", item.name))
                            .foregroundStyle(item.color)
                            .lineStyle(StrokeStyle(lineWidth: 2, dash: item.dash))
                    }
                }
            }
        }
        .chartXScale(domain: days.map(\.date))
        .chartXAxis {
            AxisMarks(values: tickDates) { value in
                AxisTick()
                AxisValueLabel {
                    if let day = value.as(String.self) {
                        Text(String(day.suffix(5)).replacingOccurrences(of: "-", with: "/"))
                    }
                }
            }
        }
        .chartXSelection(value: $date)
        .chartLegend(.hidden)
        .frame(height: 155)
        .accessibilityLabel(isCount ? "仓库作业量柱状图" : "金额走势折线图")
    }

    private var readouts: some View {
        ForEach(series) { item in
            VStack(alignment: .leading, spacing: 4) {
                PlotLegend(text: item.name, color: item.color)
                Text("\(item.value(selected)) \(unit)").monospacedDigit().font(.subheadline.weight(.semibold))
            }
        }
    }
}

struct ValuationChart: View {
    let stocked: Int
    let unpriced: Int

    private struct BatchStatus: Identifiable {
        let name: String
        let count: Int
        let color: Color
        var id: String { name }
    }

    var body: some View {
        let portions = [
            BatchStatus(name: "已计价", count: stocked - unpriced, color: .teal),
            BatchStatus(name: "待补价", count: unpriced, color: .orange),
        ]
        SwiftCard {
            SectionHeading("库存计价构成")
            if stocked == 0 {
                Text("暂无在库批次").font(.caption).foregroundStyle(.secondary)
            } else {
                HStack(spacing: 18) {
                    ZStack {
                        Chart(portions.filter { $0.count > 0 }) { status in
                            SectorMark(angle: .value("库存批次", status.count), innerRadius: .ratio(0.69))
                                .foregroundStyle(status.color)
                        }
                        .chartLegend(.hidden)
                        .accessibilityLabel("库存计价构成环形图")
                        VStack {
                            Text(stocked.formatted()).font(.title3.bold()).monospacedDigit()
                            Text("在库批次").font(.caption2).foregroundStyle(.secondary)
                        }.accessibilityHidden(true)
                    }.frame(width: 105, height: 105)
                    VStack(alignment: .leading, spacing: 8) {
                        ForEach(portions) { status in
                            let ratio = Double(status.count) / Double(stocked)
                            PlotLegend(text: "\(status.name) \(status.count) 批 · \(ratio.formatted(.percent.precision(.fractionLength(0...1))))",
                                color: status.color)
                        }
                    }
                }
            }
        }
    }
}

private struct PlotLegend: View {
    let text: String
    let color: Color

    var body: some View {
        HStack(spacing: 5) {
            RoundedRectangle(cornerRadius: 2).fill(color).frame(width: 8, height: 8).accessibilityHidden(true)
            Text(text).font(.caption).foregroundStyle(.secondary)
        }
    }
}
