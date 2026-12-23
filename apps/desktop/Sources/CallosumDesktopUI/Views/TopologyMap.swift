import SwiftUI

/// Maps the runtimes and Computers this Mac is connected to, and chooses what
/// the page shows settings for.
struct TopologyMap: View {
    let topology: Topology
    /// The width to fill, if the nodes fit.
    let width: CGFloat
    /// The height to stay within, if the rows fit.
    let height: CGFloat
    @Binding var selection: Topology.Selection
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    private static let nodeWidth: CGFloat = 220
    private static let heading: CGFloat = 60
    /// Holds the button below a side's nodes.
    private static let footer: CGFloat = 40

    /// The distance between rows: roomy, or closer so that all fit `height`.
    /// Below the smallest one the map scrolls.
    private var pitch: CGFloat { min(max((height - Self.heading - Self.footer) / rows, 34), 80) }
    private var rows: CGFloat { (topology.positions.values.map(\.row).max() ?? 0) + 1 }
    private var node: CGSize { CGSize(width: Self.nodeWidth, height: pitch * 0.8) }

    private var columnGap: CGFloat { min(max((width - 3 * Self.nodeWidth) / 2, 40), 140) }

    private func center(_ position: Topology.Position) -> CGPoint {
        CGPoint(x: CGFloat(position.column + 1) * (Self.nodeWidth + columnGap) + Self.nodeWidth / 2,
                y: Self.heading + position.row * pitch + node.height / 2)
    }

    var body: some View {
        let positions = topology.positions
        let centers = positions.mapValues(center)
        let size = node
        ZStack {
            links(centers)
            side("Other Runtimes", "Assistants and work also run here", column: -1, positions,
                 add: topology.canPairHost ? ("Pair a Host…", .addHost) : nil)
            side("Other Computers", "Agents on this Mac can also use these", column: 1, positions,
                 add: topology.canAddComputer ? ("Add a Computer…", .addComputer) : nil, note: topology.computersNote)
            ForEach(topology.nodes) { node in
                TopologyNodeButton(node: node, isCompact: size.height < 44, isSelected: selection == .node(node.id)) { selection = .node(node.id) }
                    .frame(width: Self.nodeWidth, height: size.height)
                    .position(centers[node.id] ?? .zero)
            }
        }
        .frame(width: 3 * Self.nodeWidth + 2 * columnGap,
               height: Self.heading + rows * pitch - (pitch - node.height) + Self.footer)
    }

    /// The heading right above a side's nodes, and what adds to them right below.
    @ViewBuilder private func side(_ title: String, _ caption: String, column: Int, _ positions: [Topology.Node.ID: Topology.Position],
                                   add: (title: String, selection: Topology.Selection)?, note: String? = nil) -> some View {
        let rows = positions.values.filter { $0.column == column }.map(\.row)
        let middle = positions[.thisMac]?.row ?? 0
        if !rows.isEmpty || add != nil {
            let top = center(.init(column: column, row: rows.min() ?? middle))
            let bottom = center(.init(column: column, row: rows.max() ?? middle))
            VStack(spacing: 2) {
                Text(title).font(.headline)
                Text(note ?? caption).font(.callout).foregroundStyle(note == nil ? AnyShapeStyle(.secondary) : AnyShapeStyle(.orange))
            }
            .accessibilityElement(children: .combine)
            .accessibilityAddTraits(.isHeader)
            .fixedSize()
            .position(x: top.x, y: top.y - node.height / 2 - Self.heading / 2)
            if let add {
                Button(add.title, systemImage: "plus") { selection = add.selection }
                    .buttonStyle(.borderless)
                    .foregroundStyle(selection == add.selection ? AnyShapeStyle(.primary) : AnyShapeStyle(Color.accentColor))
                    .accessibilityAddTraits(selection == add.selection ? .isSelected : [])
                    .position(x: bottom.x, y: rows.isEmpty ? bottom.y : bottom.y + node.height / 2 + Self.footer / 2)
            }
        }
    }

    private func links(_ centers: [Topology.Node.ID: CGPoint]) -> some View {
        let isMoving = !reduceMotion && topology.nodes.contains(where: \.isWorking)
        return TimelineView(.animation(minimumInterval: 1 / 30, paused: !isMoving)) { timeline in
            Canvas { context, _ in
                for node in topology.nodes {
                    guard node.id != .thisMac, let from = centers[.thisMac], let to = centers[node.id] else { continue }
                    let link = Link(from: from, to: to, nodeWidth: Self.nodeWidth)
                    let isConnected = node.state == .connected
                    context.stroke(link.path, with: .color(node.isWorking ? .accentColor : .secondary.opacity(isConnected ? 0.9 : 0.5)),
                                   style: StrokeStyle(lineWidth: node.isWorking ? 2.5 : 1.5, dash: isConnected ? [] : [6, 5]))
                    guard node.isWorking, isMoving else { continue }
                    let phase = timeline.date.timeIntervalSinceReferenceDate.truncatingRemainder(dividingBy: 1.6) / 1.6
                    let dot = link.point(at: phase)
                    context.fill(Path(ellipseIn: CGRect(x: dot.x - 4, y: dot.y - 4, width: 8, height: 8)), with: .color(.accentColor))
                }
            }
        }
        .accessibilityHidden(true)
    }

    /// A curve between the facing edges of two nodes.
    private struct Link {
        let start, end: CGPoint
        private var middle: CGFloat { (start.x + end.x) / 2 }

        init(from: CGPoint, to: CGPoint, nodeWidth: CGFloat) {
            let side: CGFloat = to.x < from.x ? -1 : 1
            start = CGPoint(x: from.x + side * nodeWidth / 2, y: from.y)
            end = CGPoint(x: to.x - side * nodeWidth / 2, y: to.y)
        }

        var path: Path {
            Path {
                $0.move(to: start)
                $0.addCurve(to: end, control1: CGPoint(x: middle, y: start.y), control2: CGPoint(x: middle, y: end.y))
            }
        }

        func point(at t: Double) -> CGPoint {
            let u = 1 - t
            let a = u * u * u, b = 3 * u * u * t, c = 3 * u * t * t, d = t * t * t
            return CGPoint(x: a * start.x + (b + c) * middle + d * end.x, y: (a + b) * start.y + (c + d) * end.y)
        }
    }
}

private struct TopologyNodeButton: View {
    let node: Topology.Node
    /// Leaves out what a connected node is for, which its settings show too.
    let isCompact: Bool
    let isSelected: Bool
    let select: () -> Void

    var body: some View {
        Button(action: select) {
            HStack(spacing: 12) {
                Image(systemName: node.symbol)
                    .font(isCompact ? .body : .title2)
                    .foregroundStyle(node.state == .connected ? .primary : .secondary)
                    .frame(width: 28)
                VStack(alignment: .leading, spacing: 2) {
                    Text(verbatim: node.title).fontWeight(.medium).lineLimit(1).truncationMode(.middle)
                    if !isCompact {
                        HStack(spacing: 4) {
                            warning
                            Text(verbatim: node.summary).foregroundStyle(.secondary).lineLimit(1)
                        }
                        .font(.callout)
                    }
                }
                Spacer(minLength: 0)
                if isCompact { warning }
            }
            .padding(.horizontal, 12)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            // The node is an object on a canvas, so its edge is where links end.
            .background(isSelected ? AnyShapeStyle(Color.accentColor.opacity(0.2)) : AnyShapeStyle(.quaternary.opacity(0.6)),
                        in: .rect(cornerRadius: isCompact ? 8 : 12))
            .contentShape(.rect(cornerRadius: 12))
        }
        .buttonStyle(.plain)
        .help(isCompact ? node.summary : "")
        .accessibilityLabel(Text(verbatim: node.title))
        .accessibilityValue(Text(verbatim: node.summary))
        .accessibilityHint("Shows its settings below")
        .accessibilityAddTraits(isSelected ? .isSelected : [])
    }
    @ViewBuilder private var warning: some View {
        if node.state == .unreachable {
            Image(systemName: "exclamationmark.triangle.fill").foregroundStyle(.orange).imageScale(.small)
        }
    }
}
