import AppKit
import CallosumKit
import SwiftUI

struct ProjectAgentChatView: View {
    @Bindable var chat: ProjectAgentChatModel
    let app: AppModel
    @FocusState private var focused: Bool
    @State private var action: WorkAction?
    @State private var instructions = ""
    @State private var takeoverID = ""

    var body: some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 26) {
                transcript
                work
            }
            .padding(.vertical, 24)
            .modifier(ConversationColumn())
        }
        .defaultScrollAnchor(.bottom)
        .safeAreaBar(edge: .bottom) { composer }
        .navigationTitle(chat.entry.name)
        .navigationSubtitle("\(chat.entry.projectName) · Project Agent")
        .sheet(item: $action) { form($0) }
        .onChange(of: app.wantsComposerFocus) { _, wantsFocus in
            if wantsFocus {
                focused = true
                app.wantsComposerFocus = false
            }
        }
    }

    @ViewBuilder private var transcript: some View {
        switch chat.turns {
        case .idle, .loading:
            TranscriptWorking(title: "Loading messages…")
        case .failed(let reason):
            VStack(alignment: .leading, spacing: 6) {
                Text("Couldn’t load the saved messages.").foregroundStyle(.secondary)
                Button("Try Again") { chat.reloadTurns() }.buttonStyle(.link)
                TranscriptDetails { Text(reason) }
            }
        case .loaded(let turns) where turns.isEmpty && chat.reply == nil:
            Text("Send a message to start your dedicated chat with \(chat.entry.name).")
                .foregroundStyle(.secondary)
        case .loaded:
            EmptyView()
        }
        ForEach(Array(TranscriptRow.rows(chat.turns.value ?? [], session: chat.reply).enumerated()), id: \.offset) { _, row in
            AgentChatTurn(saved: row.saved, live: row.local)
        }
    }

    @ViewBuilder private var work: some View {
        switch chat.takeover {
        case .loading:
            TranscriptWorking(title: "Taking over the conversation…")
        case .loaded(let id):
            Label("\(chat.entry.name) took over the conversation.", systemImage: "checkmark.circle")
                .font(.callout)
            copyButton("Copy Conversation ID", value: id)
        case .failed(let reason):
            Text("Couldn’t take over the conversation.").font(.callout)
            TranscriptDetails { Text(reason) }
        case .idle:
            EmptyView()
        }

        if let assignment = chat.assignment {
            VStack(alignment: .leading, spacing: 12) {
                Divider()
                Label("Latest Assigned Work", systemImage: "arrow.up.right.square")
                    .font(.headline)
                    .accessibilityAddTraits(.isHeader)
                Text("This session is separate from the dedicated chat.")
                    .font(.caption).foregroundStyle(.secondary)
                AgentChatTurn(saved: nil, live: assignment)
                HStack {
                    if let id = assignment.conversationID { copyButton("Copy Conversation ID", value: id) }
                    if let id = assignment.runID { copyButton("Copy Run ID", value: id) }
                }
            }
        }
    }

    private var composer: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack(spacing: 8) {
                TextField("Message \(chat.entry.name)", text: $chat.draft, axis: .vertical)
                    .textFieldStyle(.plain)
                    .font(.system(size: 15))
                    .lineLimit(1...8)
                    .focused($focused)
                    .onKeyPress(.return, phases: .down) { key in
                        guard key.modifiers.isEmpty else { return .ignored }
                        chat.send()
                        return .handled
                    }
                    .padding(.horizontal, 14)
                    .padding(.vertical, 8)
                    .frame(minHeight: 36)
                    .glassEffect(.regular, in: RoundedRectangle(cornerRadius: 18))
                if let active = [chat.reply, chat.assignment].compactMap({ $0 }).first(where: \.isRunning) {
                    ComposerStopButton(stopping: active.stopRequested) { chat.stop() }
                } else {
                    Button { chat.send() } label: {
                        Label("Send Message", systemImage: "arrow.up").labelStyle(.iconOnly)
                    }
                    .buttonStyle(.glassProminent)
                    .disabled(!chat.canSend)
                    .help("Send Message (Return)")
                }
            }
            HStack {
                Button("Start Session…", systemImage: "plus.bubble") { action = .assign }
                Button("Take Over…", systemImage: "person.badge.key") { action = .takeover }
            }
            .buttonStyle(.borderless)
            .font(.caption)
            .foregroundStyle(.secondary)
            .disabled(chat.isBusy)
            .padding(.horizontal, 8)
        }
        .modifier(ConversationColumn())
        .padding(.top, 6)
        .padding(.bottom, 14)
    }

    private func form(_ action: WorkAction) -> some View {
        let isAssignment = action == .assign
        let field = isAssignment ? $instructions : $takeoverID
        return VStack(alignment: .leading, spacing: 14) {
            Text(isAssignment ? "Start a Separate Session" : "Take Over a Conversation").font(.headline)
            Text(isAssignment
                 ? "Give \(chat.entry.name) instructions for independent work in a new conversation. Your dedicated chat stays here."
                 : "Make \(chat.entry.name) responsible for an idle conversation in this workspace. This won’t start work or change your dedicated chat.")
                .foregroundStyle(.secondary)
            Text((chat.entry.workspace as NSString).abbreviatingWithTildeInPath)
                .font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
            TextField(isAssignment ? "Instructions" : "Full conversation ID", text: field,
                      axis: isAssignment ? .vertical : .horizontal)
                .lineLimit(isAssignment ? 3...8 : 1...1)
            HStack {
                Spacer()
                Button("Cancel", role: .cancel) { self.action = nil }
                Button(isAssignment ? "Start Session" : "Take Over") {
                    if isAssignment { chat.assign(instructions) } else { chat.takeOver(takeoverID) }
                    self.action = nil
                }
                .keyboardShortcut(.defaultAction)
                .disabled(chat.isBusy || field.wrappedValue.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            }
        }
        .padding(24)
        .frame(width: 440)
    }

    private func copyButton(_ title: String, value: String) -> some View {
        Button(title, systemImage: "doc.on.doc") {
            NSPasteboard.general.clearContents()
            NSPasteboard.general.setString(value, forType: .string)
        }
        .buttonStyle(.borderless)
        .font(.caption)
        .help(value)
    }

    private enum WorkAction: String, Identifiable {
        case assign, takeover
        var id: String { rawValue }
    }
}

private struct AgentChatTurn: View {
    let saved: Turn?
    let live: FollowUpSession?

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let prompt = live?.text ?? saved?.prompt { UserBubble(text: prompt) }
            if let saved {
                ForEach(Array(saved.steering.enumerated()), id: \.offset) { _, message in
                    SavedSteeringBubble(message: message)
                }
            }
            let reply = TranscriptAnswer(saved: saved, text: live?.answer ?? "", ends: live?.work.commentaryEnds,
                                         tools: live?.work.tools ?? [], elapsedMS: live?.work.elapsedMS)
            TranscriptReply(reply: reply, model: nil, runID: nil) {
                if let live, live.isRunning {
                    TranscriptWorking(title: live.stopRequested ? "Stopping…" : live.work.status(live.answer))
                } else if let saved {
                    TranscriptOutcome(outcome: saved.outcome, hasAnswer: !reply.final.isEmpty, linksToRun: false)
                } else if let live {
                    if live.exitStatus != 0 {
                        Text(live.exitStatus == 130 ? "Stopped." : "Couldn’t complete the request.")
                            .font(.callout).foregroundStyle(.secondary)
                    } else if live.conversationID == nil {
                        Text("Callosum didn’t report a saved conversation.").font(.callout).foregroundStyle(.secondary)
                    } else if reply.final.isEmpty {
                        Text("No answer was recorded.").font(.callout).foregroundStyle(.secondary)
                    }
                }
                if let live {
                    let details = [live.launchError].compactMap { $0 } + live.messages
                    if !details.isEmpty {
                        TranscriptDetails { Text(details.joined(separator: "\n")) }
                    }
                }
            }
        }
    }
}
