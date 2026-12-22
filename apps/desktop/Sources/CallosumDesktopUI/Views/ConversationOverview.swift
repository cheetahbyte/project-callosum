import AppKit
import CallosumKit
import SwiftUI

/// What the displayed conversation is working with: the checkout's changes,
/// its context usage and its subagents. Lives in the conversation column, not
/// in the transcript or a popup window.
struct ConversationOverviewScope<Content: View>: View {
    let model: AppModel
    @ViewBuilder let content: () -> Content

    var body: some View {
        if let target = SubagentsTarget.displayed(in: model) {
            content().modifier(ConversationOverview(target: target, model: model))
        } else {
            content()
        }
    }
}

private struct ConversationOverview: ViewModifier {
    let target: SubagentsTarget
    let model: AppModel
    @State private var isHidden = false
    /// The user's choice. Nil opens the card only where it fits beside the transcript.
    @State private var expansion: Bool?
    @State private var snapshot: SubagentsRead?
    @State private var context: ContextUsage?
    @State private var displayedTarget: SubagentsTarget?
    @State private var readError: String?
    @State private var retry = 0
    @State private var changes: ChangeSummary?
    @State private var viewport = CGSize.zero
    @State private var cardSize = CGSize.zero
    @State private var rowsHeight: CGFloat = 0

    private static let width: CGFloat = 280

    private struct Refresh: Equatable {
        let target: SubagentsTarget
        let activeTurn: Bool
        let hidden: Bool
        let retry: Int
    }

    /// Assistant chats have no inspector or selected checkout of their own.
    private var review: ReviewSnapshot? {
        guard !model.showingAssistantChat, model.agentChats.selected == nil,
              case .loaded(.ready(let snapshot)) = model.review else { return nil }
        return snapshot
    }

    private var agents: [SavedSubagent] {
        guard displayedTarget == target, case .loaded(let roster) = snapshot else { return [] }
        return roster.agents
    }

    private var gutter: CGFloat { (viewport.width - ConversationColumn.maximumWidth) / 2 }
    private var expanded: Bool { expansion ?? (gutter >= Self.width + 32) }

    func body(content: Content) -> some View {
        let agents = agents, review = review
        let hasContent = review != nil || !agents.isEmpty || context != nil || readError != nil
        let visible = !isHidden && hasContent
        // Float in the free margin of the centered transcript when it fits.
        // Otherwise reserve the card's height above the messages.
        let inset = visible && gutter < cardSize.width + 16 ? cardSize.height + 16 : 0
        let activeTurn = SubagentsTarget.hasActiveTurn(in: model)
        let refresh = Refresh(target: target, activeTurn: activeTurn, hidden: isHidden, retry: retry)
        content
            .safeAreaPadding(.top, inset)
            .environment(\.isolatedTopInset, inset)
            .overlay(alignment: .topTrailing) {
                if visible {
                    card(review: review, agents: agents)
                        .onGeometryChange(for: CGSize.self, of: \.size) { cardSize = $0 }
                        .padding(.horizontal, 16)
                        .padding(.top, 8)
                }
            }
            .onGeometryChange(for: CGSize.self, of: \.size) { viewport = $0 }
            .toolbar {
                ToolbarItem(placement: .primaryAction) {
                    // A toggle, so the button stays highlighted while the card is showing.
                    Toggle("Overview", systemImage: "list.bullet.rectangle",
                           isOn: Binding(get: { visible }, set: { isHidden = !$0 }))
                    .toggleStyle(.button)
                    .labelStyle(.iconOnly)
                    .help(hasContent ? (visible ? "Hide Overview" : "Show Overview") : "Nothing to show yet")
                    .disabled(!hasContent)
                }
            }
            .onChange(of: target, initial: true) { old, new in
                displayedTarget = new
                snapshot = nil
                context = nil
                readError = nil
                if old != new { model.reloadReview() }
            }
            // The review otherwise loads only when a checkout is selected.
            .onChange(of: activeTurn) { _, active in if !active { model.reloadReview() } }
            .onReceive(NotificationCenter.default.publisher(for: NSApplication.didBecomeActiveNotification)) { _ in
                model.reloadReview()
            }
            .task(id: review) {
                guard let files = review?.files else { return changes = nil }
                let summary = await Task.detached { ChangeSummary(files) }.value
                if !Task.isCancelled { changes = summary }
            }
            .task(id: refresh) { await refreshRoster(refresh) }
    }

    private func card(review: ReviewSnapshot?, agents: [SavedSubagent]) -> some View {
        Group {
            if expanded {
                let limit = max(120, viewport.height * 0.5)
                ScrollView {
                    VStack(alignment: .leading, spacing: 14) {
                        if let review { changesSection(review) }
                        if let context { contextSection(context) }
                        if !agents.isEmpty || readError != nil { subagentsSection(agents) }
                    }
                    .padding(14)
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .onGeometryChange(for: CGFloat.self, of: \.size.height) { rowsHeight = $0 }
                }
                .scrollBounceBehavior(.basedOnSize)
                .scrollIndicators(rowsHeight > limit ? .automatic : .never)
                .frame(width: min(Self.width, max(0, viewport.width - 32)), height: min(limit, rowsHeight))
                .overlay(alignment: .topTrailing) {
                    Button("Collapse Overview", systemImage: "chevron.up") { expansion = false }
                        .labelStyle(.iconOnly)
                        .buttonStyle(.plain)
                        .font(.system(size: 9, weight: .semibold))
                        .foregroundStyle(.secondary)
                        .frame(width: 28, height: 28)
                        .contentShape(Rectangle())
                        .padding(6)
                        .help("Collapse Overview")
                }
            } else {
                Button { expansion = true } label: { summary(agents: agents) }
                    .buttonStyle(.plain)
                    .accessibilityHint("Expand Overview")
                    .help("Expand Overview")
            }
        }
        .glassEffect(.regular, in: RoundedRectangle(cornerRadius: 16))
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Overview")
    }

    private func summary(agents: [SavedSubagent]) -> some View {
        HStack(spacing: 10) {
            if let changes { ChangeCounts(changes: changes) }
            if !agents.isEmpty {
                let running = agents.count { $0.status == .running }
                Label("\(running > 0 ? running : agents.count)", systemImage: "person.2")
                    .foregroundStyle(running > 0 ? AnyShapeStyle(.tint) : AnyShapeStyle(.secondary))
                    .accessibilityLabel(running > 0 ? "\(running) subagents running" : "\(agents.count) subagents")
            }
            if changes == nil && agents.isEmpty { Text("Overview").foregroundStyle(.secondary) }
            if readError != nil { Image(systemName: "exclamationmark.circle").foregroundStyle(.orange) }
            Image(systemName: "chevron.down")
                .font(.system(size: 9, weight: .semibold))
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
        }
        .font(.callout)
        .monospacedDigit()
        .lineLimit(1)
        .padding(.horizontal, 12)
        .frame(height: 32)
        .contentShape(Rectangle())
    }

    private func changesSection(_ review: ReviewSnapshot) -> some View {
        section("Changes") {
            Button {
                model.inspectorTab = .review
                model.isInspectorShown = true
            } label: {
                OverviewRow(title: Text(verbatim: review.branch.isEmpty ? "Detached HEAD" : review.branch),
                            symbol: "arrow.triangle.branch") {
                    if let changes { ChangeCounts(changes: changes) }
                }
            }
            .buttonStyle(.plain)
            .help("Review Changes (⇧⌘R)")
            if let changes, changes.untracked > 0 {
                OverviewRow(title: Text("^[\(changes.untracked) untracked file](inflect: true)"), symbol: "doc.badge.plus")
                    .help("Not included in the line counts")
            }
        }
    }

    private func contextSection(_ usage: ContextUsage) -> some View {
        section("Context") {
            HStack(spacing: 10) {
                ProgressView(value: usage.fraction)
                    .tint(usage.fraction >= 0.9 ? .red : usage.fraction >= 0.75 ? .orange : .accentColor)
                Text("\(usage.fraction.formatted(.percent.precision(.fractionLength(0)))) used")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .monospacedDigit()
                    .fixedSize()
            }
            .accessibilityElement(children: .combine)
            .help("How much of Callosum’s context limit this conversation fills. This is not the model’s token window.")
        }
    }

    private func subagentsSection(_ agents: [SavedSubagent]) -> some View {
        section("Subagents") {
            ForEach(agents) { agent in
                OverviewRow(title: Text(verbatim: agent.label), symbol: "person") {
                    if agent.status == .running {
                        ProgressView().controlSize(.mini)
                    } else {
                        Image(systemName: agent.status.symbol)
                            .foregroundStyle(agent.status == .completed ? AnyShapeStyle(.tertiary) : AnyShapeStyle(agent.status.tint))
                    }
                }
                .padding(.leading, CGFloat(min(max(agent.depth, 1), 4) - 1) * 14)
                .accessibilityElement(children: .ignore)
                .accessibilityLabel(agent.label)
                .accessibilityValue(agent.status.title)
                .help("\(agent.status.title): \(agent.brief)")
            }
            if let readError {
                HStack {
                    Text("Couldn’t refresh subagents.").foregroundStyle(.secondary)
                    Spacer(minLength: 0)
                    Button("Try Again") { retry += 1 }.buttonStyle(.link)
                }
                .font(.callout)
                .help(readError)
            }
        }
    }

    private func section(_ title: LocalizedStringKey, @ViewBuilder rows: () -> some View) -> some View {
        VStack(alignment: .leading, spacing: 8) {
            Text(title)
                .font(.callout)
                .foregroundStyle(.secondary)
                .accessibilityAddTraits(.isHeader)
            rows()
        }
    }

    private func refreshRoster(_ refresh: Refresh) async {
        guard !refresh.hidden else { return }
        // A task is scoped to this target. It restarts on a turn starting or
        // settling, so a running root can admit delegates after an empty read.
        while !Task.isCancelled {
            let shouldPoll: Bool
            do {
                let next = try await refresh.target.read()
                guard !Task.isCancelled, displayedTarget == refresh.target else { return }
                if snapshot != next.subagents { snapshot = next.subagents }
                if context != next.context { context = next.context }
                readError = nil
                shouldPoll = next.subagents.shouldPoll(activeTurn: refresh.activeTurn)
            } catch {
                guard !Task.isCancelled, displayedTarget == refresh.target else { return }
                readError = error.localizedDescription
                shouldPoll = refresh.activeTurn
            }
            guard shouldPoll else { return }
            do { try await Task.sleep(for: .seconds(2)) } catch { return }
        }
    }
}

private struct OverviewRow<Trailing: View>: View {
    let title: Text
    let symbol: String
    let trailing: Trailing

    init(title: Text, symbol: String, @ViewBuilder trailing: () -> Trailing = { EmptyView() }) {
        self.title = title
        self.symbol = symbol
        self.trailing = trailing()
    }

    var body: some View {
        HStack(spacing: 8) {
            Image(systemName: symbol)
                .foregroundStyle(.secondary)
                .frame(width: 18)
                .accessibilityHidden(true)
            title.lineLimit(1).truncationMode(.tail)
            Spacer(minLength: 4)
            trailing.fixedSize()
        }
        .contentShape(Rectangle())
    }
}

private struct ChangeCounts: View {
    let changes: ChangeSummary

    var body: some View {
        let bound = changes.truncated ? "≥" : ""
        HStack(spacing: 4) {
            if changes.added + changes.removed == 0 {
                Text(changes.untracked == 0 ? "No changes" : "\(changes.untracked) new").foregroundStyle(.secondary)
            } else {
                Text("\(bound)+\(changes.added.formatted())").foregroundStyle(Color(nsColor: .systemGreen))
                Text("−\(changes.removed.formatted())").foregroundStyle(Color(nsColor: .systemRed))
            }
        }
        .monospacedDigit()
        .accessibilityElement(children: .ignore)
        .accessibilityLabel("\(changes.truncated ? "At least " : "")\(changes.added) lines added, \(changes.removed) removed")
    }
}

private extension SavedSubagent.Status {
    var title: String {
        switch self {
        case .running: "Running"
        case .completed: "Done"
        case .failed: "Failed"
        case .cancelled: "Cancelled"
        case .interrupted: "Interrupted"
        case .stopped: "Stopped"
        case .unknown: "Unresolved"
        }
    }

    var symbol: String {
        switch self {
        case .running: "bolt.circle.fill"
        case .completed: "checkmark.circle.fill"
        case .failed: "xmark.octagon.fill"
        case .cancelled: "minus.circle.fill"
        case .interrupted: "exclamationmark.triangle.fill"
        case .stopped: "stop.circle.fill"
        case .unknown: "questionmark.circle"
        }
    }

    var tint: Color {
        switch self {
        case .running: Color(nsColor: .systemBlue)
        case .completed: Color(nsColor: .systemGreen)
        case .failed: Color(nsColor: .systemRed)
        case .cancelled: Color(nsColor: .systemGray)
        case .interrupted: Color(nsColor: .systemOrange)
        case .stopped: Color(nsColor: .systemPurple)
        case .unknown: .secondary
        }
    }
}
