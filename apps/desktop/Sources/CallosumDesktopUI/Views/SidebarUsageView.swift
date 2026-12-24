import SwiftUI

struct SidebarUsageView: View {
    let rows: [SidebarUsageRow]

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 10, style: .continuous)
        VStack(spacing: 3) {
            ForEach(rows) { row in
                HStack(spacing: 5) {
                    mark(for: row.mark)
                        .frame(width: 16)
                        .accessibilityHidden(true)
                    Text(row.label)
                        .lineLimit(1)
                        .truncationMode(.tail)
                        .foregroundStyle(.primary)
                        .frame(maxWidth: .infinity, alignment: .leading)
                    meter(for: row).frame(width: 42)
                    // Allow two fractional digits without moving the percentage column.
                    Text(verbatim: 99.99.formatted(.percent.scale(1).precision(.fractionLength(0...2))))
                        .hidden()
                        .overlay(alignment: .trailing) {
                            Text(row.percent)
                                .foregroundStyle(row.isWarning ? AnyShapeStyle(.orange) : AnyShapeStyle(.primary))
                        }
                        .monospacedDigit()
                        .fixedSize()
                }
                .font(.system(size: 11, weight: .medium))
                .foregroundStyle(.secondary)
                .frame(minHeight: 18)
                .contentShape(Rectangle())
                .help(Text(verbatim: row.detail))
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(Text(verbatim: row.label))
                .accessibilityValue(Text(verbatim: row.detail))
            }
        }
        .padding(.horizontal, 9)
        .padding(.vertical, 7)
        .background(Color.primary.opacity(0.05), in: shape)
        .overlay { shape.strokeBorder(Color.primary.opacity(0.08)) }
        .padding(.horizontal, 8)
        .padding(.bottom, 8)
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
