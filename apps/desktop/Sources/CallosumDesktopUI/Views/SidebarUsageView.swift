import SwiftUI

struct SidebarUsageView: View {
    let rows: [SidebarUsageRow]

    var body: some View {
        VStack(spacing: 4) {
            ForEach(rows) { row in
                HStack(spacing: 5) {
                    mark(for: row.mark)
                        .frame(width: 16)
                        .accessibilityHidden(true)
                    Text(row.label)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .frame(width: 70, alignment: .leading)
                    meter(for: row)
                    // Allow two fractional digits without moving the percentage column.
                    Text(verbatim: 99.99.formatted(.percent.scale(1).precision(.fractionLength(0...2))))
                        .hidden()
                        .overlay(alignment: .trailing) {
                            Text(row.percent)
                                .foregroundStyle(.primary)
                        }
                        .monospacedDigit()
                        .fixedSize()
                }
                .font(.caption)
                .foregroundStyle(.secondary)
                .frame(minHeight: 18)
                .contentShape(Rectangle())
                .help(Text(verbatim: row.detail))
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(Text(verbatim: row.label))
                .accessibilityValue(Text(verbatim: row.detail))
            }
        }
        .padding(.leading, 19)
        .padding(.trailing, 11)
    }

    @ViewBuilder private func mark(for mark: SidebarUsageRow.Mark) -> some View {
        switch mark {
        case .claudeSpark:
            SidebarUsageBrandMark.claudeSpark.fill(.secondary)
                .frame(width: 14, height: 14)
        case .openAIBlossom:
            SidebarUsageBrandMark.openAIBlossom.fill(.secondary)
                .frame(width: 14, height: 14)
        case .generic:
            Image(systemName: "gauge")
        }
    }

    private func meter(for row: SidebarUsageRow) -> some View {
        GeometryReader { proxy in
            ZStack(alignment: .leading) {
                Capsule().fill(Color.secondary.opacity(0.18))
                if row.selected.usedPercent > 0 {
                    Capsule().fill(row.isWarning ? Color.orange : Color.secondary)
                        .frame(width: proxy.size.width * row.selected.usedPercent / 100)
                }
            }
        }
        .frame(height: 4)
    }
}
