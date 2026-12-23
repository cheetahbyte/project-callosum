import CallosumKit
import SwiftUI

/// The saved transcript of project work on a personal host, read from that host.
struct HostedProjectWorkView: View {
    let chat: StandaloneAssistantChat
    let hostTitle: String?
    let result: StandaloneAssistantChat.ProjectResult

    var body: some View {
        VStack(alignment: .leading, spacing: 0) {
            HStack {
                VStack(alignment: .leading, spacing: 2) {
                    Text("Work in \(result.work.project)").font(.headline)
                    if let hostTitle { Text(verbatim: hostTitle).font(.callout).foregroundStyle(.secondary) }
                }
                Spacer()
                Button("Refresh", systemImage: "arrow.clockwise") { chat.openProjectWork(result.work) }
                    .labelStyle(.iconOnly)
                    .help("Refresh")
                    .disabled(result.turns == .loading)
                Button("Done") { chat.closeProjectWork() }.keyboardShortcut(.cancelAction)
            }
            .padding(16)
            Divider()
            content.frame(maxWidth: .infinity, maxHeight: .infinity)
        }
        .frame(width: 720, height: 560)
    }

    @ViewBuilder private var content: some View {
        switch result.turns {
        case .idle, .loading:
            ProgressView("Loading conversation…").controlSize(.small)
        case .failed(let reason):
            ContentUnavailableView {
                Label("Couldn’t Load the Conversation", systemImage: "exclamationmark.triangle")
            } description: {
                Text(reason).textSelection(.enabled)
            } actions: {
                Button("Try Again") { chat.openProjectWork(result.work) }
            }
        case .loaded(let turns):
            if turns.isEmpty {
                ContentUnavailableView("No Saved Messages", systemImage: "bubble.left.and.bubble.right")
            } else {
                TranscriptScrollView {
                    LazyVStack(alignment: .leading, spacing: 18) {
                        ForEach(turns, id: \.runID) {
                            // Its files are on the host, never at their path on this Mac.
                            AgentChatTurn(saved: $0, live: nil, hostedFiles: chat.hostedFiles, evidence: chat.evidence)
                        }
                    }
                    .padding(.vertical, 24)
                    .modifier(ConversationColumn())
                }
            }
        }
    }
}
