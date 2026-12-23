import AppKit
import CallosumKit
import SwiftUI

struct ProjectAgentChatView: View {
    @Bindable var chat: ProjectAgentChatModel
    let app: AppModel
    @FocusState private var focused: Bool
    @State private var action: WorkAction?
    @State private var instructions = ""
    @State private var takeoverTitle: String?

    var body: some View {
        GeometryReader { viewport in
            TranscriptScrollView {
                LazyVStack(alignment: .leading, spacing: 18) {
                    if isEmptyChat {
                        welcome.frame(minHeight: max(0, viewport.size.height - 48))
                    } else {
                        transcript
                        work
                    }
                }
                .padding(.vertical, 24)
                .modifier(ConversationColumn())
            }
        }
        .composerInset { composer }
        .modifier(AcceptsAttachments(attachments: $chat.attachments, focused: focused))
        .navigationTitle(chat.entry.name)
        .navigationSubtitle(chat.entry.projectName)
        .sheet(item: $action) { action in
            switch action {
            case .assign: assignmentForm
            case .takeover:
                ProjectAgentTakeoverSheet(chat: chat, dedicatedChats: Set(
                    (app.agentChats.entries.value ?? []).compactMap(\.conversationID)
                )) { title in
                    takeoverTitle = title
                }
            }
        }
        .onChange(of: app.wantsComposerFocus, initial: true) { _, wantsFocus in
            if wantsFocus {
                focused = true
                app.wantsComposerFocus = false
            }
        }
    }

    private var isEmptyChat: Bool {
        chat.turns.value != nil && chat.transcript.isEmpty && chat.assignmentCards.isEmpty && chat.takeover == .idle
    }

    private var welcome: some View {
        VStack(spacing: 12) {
            Image(systemName: "person.crop.circle")
                .font(.system(size: 42, weight: .light))
                .foregroundStyle(.secondary)
                .accessibilityHidden(true)
            Text("Chat with \(chat.entry.name)")
                .font(.title2.weight(.semibold))
                .accessibilityAddTraits(.isHeader)
            Text("Talk through what’s next for \(chat.entry.projectName), or hand off a conversation.")
                .foregroundStyle(.secondary)
                .multilineTextAlignment(.center)
                .frame(maxWidth: 350)
            ViewThatFits(in: .horizontal) {
                HStack { workActions }.fixedSize()
                VStack { workActions }
            }
            .disabled(chat.isBusy)
            .padding(.top, 4)
        }
        .frame(maxWidth: .infinity)
    }

    @ViewBuilder private var transcript: some View {
        switch chat.turns {
        case .idle, .loading:
            TranscriptWorking(title: "Loading messages…")
        case .failed:
            VStack(alignment: .leading, spacing: 6) {
                Text("Couldn’t load the saved messages.").foregroundStyle(.secondary)
                Button("Try Again") { chat.reloadTurns() }.buttonStyle(.link)
            }
        case .loaded:
            EmptyView()
        }
        ForEach(Array(chat.transcript.enumerated()), id: \.offset) { _, row in
            let source = row.saved?.runID ?? row.local?.runID
            let session = source.flatMap { chat.workSession(for: $0) }
            AgentChatTurn(saved: row.saved, live: row.local, hasWorkSession: session != nil, evidence: app.evidence)
            if let source, let session {
                workNotice(session, source: source)
            }
        }
    }

    private func workNotice(_ session: ProjectAgentChatModel.WorkSession, source: String) -> some View {
        let title: String = switch session.outcome {
        case .completed: "Work session completed"
        case .failed: "Work session failed"
        case .cancelled: "Work session cancelled"
        case nil where session.stopRequested && session.isMonitoring: "Stopping work session…"
        case nil where session.isMonitoring: "Work session in progress"
        case nil: "Work session status unavailable"
        }
        return VStack(alignment: .leading, spacing: 6) {
            HStack(spacing: 10) {
                Label(title, systemImage: "arrow.up.right.square")
                    .font(.callout.weight(.medium))
                Spacer(minLength: 0)
                Button("Open Session") { app.openProjectAgentSession(session.conversationID, from: chat) }
                if session.isMonitoring {
                    Button("Stop Work") { chat.stopWork(from: source) }
                        .disabled(session.stopRequested)
                }
            }
            if session.isMonitoring { LiveReplyWork(work: session.work, stopping: session.stopRequested) }
        }
        .controlSize(.small)
        .padding(.vertical, 4)
    }

    @ViewBuilder private var work: some View {
        if case .loaded(let id) = chat.takeover {
            HStack(spacing: 9) {
                Image(systemName: "checkmark.circle").foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 2) {
                    Text("Conversation handed off").font(.callout.weight(.medium))
                    if let takeoverTitle {
                        Text(takeoverTitle).font(.caption).foregroundStyle(.secondary).lineLimit(1)
                    }
                }
                Spacer(minLength: 0)
                Menu("Conversation Options", systemImage: "ellipsis.circle") {
                    copyButton("Copy Conversation ID", value: id)
                }
                .labelStyle(.iconOnly)
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
            }
            .padding(.vertical, 4)
        }

        ForEach(Array(chat.assignmentCards.enumerated()), id: \.offset) { index, assignment in
            VStack(alignment: .leading, spacing: 12) {
                Divider()
                HStack {
                    Label("Separate Work Session", systemImage: "arrow.up.right.square")
                        .font(.callout.weight(.semibold))
                        .accessibilityAddTraits(.isHeader)
                    Spacer(minLength: 0)
                    if let id = assignment.conversationID, assignment.runID != nil {
                        Button("Open Session") { app.openProjectAgentSession(id, from: chat) }
                        if assignment.isRunning {
                            Button("Stop Work") { chat.stopAssignment(at: index) }
                                .disabled(assignment.stopRequested)
                        }
                    }
                    if assignment.conversationID != nil || assignment.runID != nil {
                        Menu("Session Options", systemImage: "ellipsis.circle") {
                            if let id = assignment.conversationID { copyButton("Copy Conversation ID", value: id) }
                            if let id = assignment.runID { copyButton("Copy Run ID", value: id) }
                        }
                        .labelStyle(.iconOnly)
                        .menuStyle(.borderlessButton)
                        .menuIndicator(.hidden)
                        .fixedSize()
                    }
                }
                .controlSize(.small)
                AgentChatTurn(saved: nil, live: assignment, isAssignment: true, evidence: app.evidence)
            }
            .padding(.bottom, 12)
        }
    }

    private var composer: some View {
        VStack(alignment: .leading, spacing: 6) {
            if chat.needsModelSelection {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Choose a default model for \(chat.entry.name), then resend your draft.")
                        .foregroundStyle(.secondary)
                    Button("Open Assistant Settings") { app.showAssistants(chat.entry.name) }
                        .buttonStyle(.link)
                }
                .font(.callout)
            }
            DraftAttachments(attachments: $chat.attachments)
            composerControls
        }
        .modifier(ConversationColumn())
        .padding(.top, 6)
        .padding(.bottom, 18)
    }

    @ViewBuilder private var workActions: some View {
        Button("Start Session…", systemImage: "plus.bubble") { action = .assign }
        Button("Take Over…", systemImage: "person.badge.key") { action = .takeover }
    }

    private var composerControls: some View {
        return HStack(alignment: .bottom, spacing: 8) {
            Menu {
                workActions
            } label: {
                Image(systemName: "plus").font(.body.weight(.medium))
                    .frame(width: 24, height: 24)
            }
            .menuIndicator(.hidden)
            .menuStyle(.button)
            .buttonStyle(.glass)
            .buttonBorderShape(.circle)
            .controlSize(.large)
            .fixedSize()
            .disabled(chat.isBusy)
            .accessibilityLabel("Project actions")
            .help("Start a session or take over a conversation")

            AttachButton(attachments: $chat.attachments)
            MessageField(placeholder: "Message \(chat.entry.name)", draft: $chat.draft, focused: $focused, skills: chat.composerSkills) {
                chat.send()
            }

            if let active = chat.foregroundTurn {
                ComposerStopButton(stopping: active.stopRequested) { chat.stop() }
            } else {
                SendMessageButton(canSend: chat.canSend) { chat.send() }
            }
        }
    }

    private var assignmentForm: some View {
        VStack(alignment: .leading, spacing: 14) {
            Text("Start a Separate Session").font(.headline)
            Text("Give \(chat.entry.name) a task. They’ll work on it in a new conversation.")
                .foregroundStyle(.secondary)
            TextField("What should \(chat.entry.name) work on?", text: $instructions, axis: .vertical)
                .lineLimit(3...8)
            HStack {
                Spacer()
                Button("Cancel", role: .cancel) { action = nil }
                Button("Start Session") {
                    chat.assign(instructions)
                    instructions = ""
                    action = nil
                }
                .keyboardShortcut(.defaultAction)
                .disabled(chat.isBusy || instructions.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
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
    }

    private enum WorkAction: String, Identifiable {
        case assign, takeover
        var id: String { rawValue }
    }
}

private struct ProjectAgentTakeoverSheet: View {
    let chat: ProjectAgentChatModel
    let dedicatedChats: Set<String>
    let didTakeOver: (String) -> Void
    @Environment(\.dismiss) private var dismiss
    @State private var targets: Loadable<[ProjectThread]> = .idle
    @State private var search = ""
    @State private var selection: String?
    @State private var reload = 0
    @State private var submitted = false
    @FocusState private var searchFocused: Bool

    private var matches: [ProjectThread] {
        let query = search.trimmingCharacters(in: .whitespacesAndNewlines)
        return (targets.value ?? []).filter { query.isEmpty || $0.title.localizedStandardContains(query) }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Take Over a Conversation").font(.headline)
            Text("Choose a conversation for \(chat.entry.name) to lead. This doesn’t start a new turn.")
                .foregroundStyle(.secondary)
            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                TextField("Search conversations", text: $search)
                    .textFieldStyle(.plain)
                    .focused($searchFocused)
            }
            .padding(9)
            .background(.primary.opacity(0.06), in: RoundedRectangle(cornerRadius: 8))
            results.frame(height: 220)
            if submitted, case .failed(let reason) = chat.takeover {
                Label(reason, systemImage: "exclamationmark.circle")
                    .font(.callout).foregroundStyle(.secondary).textSelection(.enabled)
            }
            HStack {
                Spacer()
                Button("Cancel", role: .cancel) { dismiss() }
                Button(chat.takeover == .loading ? "Taking Over…" : "Take Over") {
                    guard let target = matches.first(where: { $0.id == selection }) else { return }
                    submitted = true
                    Task {
                        await chat.takeOver(target.id).value
                        if chat.takeover.value == target.id {
                            didTakeOver(target.title)
                            dismiss()
                        }
                    }
                }
                .keyboardShortcut(.defaultAction)
                .disabled(chat.isBusy || !matches.contains { $0.id == selection })
            }
        }
        .padding(24)
        .frame(width: 460)
        .task(id: reload) {
            targets = .loading
            do {
                let rows = try await chat.takeoverTargets(excluding: dedicatedChats)
                guard !Task.isCancelled else { return }
                targets = .loaded(rows)
            } catch {
                guard !Task.isCancelled else { return }
                targets = .failed(error.localizedDescription)
            }
        }
        .defaultFocus($searchFocused, true)
        .onChange(of: search) { _, _ in
            if !matches.contains(where: { $0.id == selection }) { selection = nil }
        }
    }

    @ViewBuilder private var results: some View {
        switch targets {
        case .idle, .loading:
            ProgressView("Loading conversations…")
                .frame(maxWidth: .infinity, maxHeight: .infinity)
        case .failed(let reason):
            ContentUnavailableView {
                Label("Couldn’t load conversations", systemImage: "exclamationmark.circle")
            } description: {
                Text(reason)
            } actions: {
                Button("Try Again") { reload += 1 }
            }
        case .loaded(let rows) where rows.isEmpty:
            ContentUnavailableView("No conversations in this checkout", systemImage: "bubble")
        case .loaded where matches.isEmpty:
            ContentUnavailableView.search(text: search)
        case .loaded:
            List(matches, selection: $selection) { thread in
                HStack(spacing: 10) {
                    Image(systemName: "bubble.left").foregroundStyle(.secondary)
                        .accessibilityHidden(true)
                    Text(thread.title).lineLimit(1)
                    Spacer(minLength: 8)
                    Text(thread.updated, style: .relative)
                        .font(.caption).foregroundStyle(.secondary).lineLimit(1)
                }
                .frame(minHeight: 34)
                .tag(thread.id)
            }
            .listStyle(.inset)
            .accessibilityLabel("Conversations")
        }
    }
}

struct AgentChatTurn: View {
    // The assistant avatar already conveys activity. Keep the disclosure for
    // inspectable operations, including completed and failed ones.
    static func showsLiveWork(_ work: ReplyWork, hasReplyIndicator: Bool) -> Bool {
        !hasReplyIndicator || !work.operations.isEmpty
    }

    let saved: Turn?
    let live: FollowUpSession?
    // A standalone reply does not have a project work session to start.
    var hasWorkSession: Bool?
    var isAssignment = false
    var replyIndicator: AssistantReplyIndicator?
    /// Set when a host keeps the saved files.
    var hostedFiles: HostedFiles?
    /// The runtime that keeps the turn's screenshots.
    var evidence: EvidenceSource?

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            if let prompt = live?.text ?? saved?.userMessage {
                UserBubble(text: prompt, attachments: SentAttachment.of(saved: saved, sending: live?.attachments ?? [],
                                                                      hosted: hostedFiles))
            }
            if let saved {
                ForEach(Array(saved.steering.enumerated()), id: \.offset) { _, message in
                    SavedSteeringBubble(message: message)
                }
            }
            if let live, live.isRunning {
                if let replyIndicator {
                    replyIndicator
                    if Self.showsLiveWork(live.work, hasReplyIndicator: true) {
                        DisclosureGroup("Activity") {
                            ReplyWorkDetails(work: live.work).padding(.top, 8)
                        }
                        .disclosureGroupStyle(ReplyWorkDisclosure(hint: "Shows the current command, its output and recent activity"))
                    }
                    let message = TranscriptRow(saved: saved, local: live).assistantAnswer
                    if !message.isEmpty {
                        AssistantMarkdown(message)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                } else {
                    LiveReplyWork(work: live.work, answer: live.answer, stopping: live.stopRequested)
                }
            } else {
                let answer = TranscriptAnswer(saved: saved, text: live?.answer ?? "",
                                              ends: live?.work.commentaryEnds, tools: live?.work.tools ?? [],
                                             elapsedMS: live?.work.elapsedMS)
                CompletedReplyWork(reply: answer, work: live?.work)
                let message = answer.final
                if !message.isEmpty {
                    AssistantMarkdown(message)
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contextMenu {
                            Button("Copy Message", systemImage: "doc.on.doc") {
                                NSPasteboard.general.clearContents()
                                NSPasteboard.general.setString(message, forType: .string)
                            }
                        }
                }
                TurnScreenshots(runID: saved?.runID ?? live?.runID, tools: answer.tools, source: evidence)
                if let saved {
                    TranscriptOutcome(outcome: saved.outcome, hasAnswer: !message.isEmpty, linksToRun: false)
                    if saved.outcome == "completed", hasWorkSession == false,
                       let status = live?.exitStatus, status != 0 {
                        Text("Work session didn’t start. You can try again.")
                            .font(.callout).foregroundStyle(.secondary)
                    }
                } else if let live {
                    if live.exitStatus != 0 {
                        Text(live.exitStatus == 130 ? "Stopped." : (isAssignment
                             ? (live.runID == nil ? "Couldn’t start the work session" : "Work session failed")
                             : "Couldn’t get a reply") + (live.failureCause.map { ": \($0)" } ?? "."))
                            .font(.callout).foregroundStyle(.secondary).textSelection(.enabled)
                    } else if live.conversationID == nil {
                        Text("This conversation may not have been saved.").font(.callout).foregroundStyle(.secondary)
                    } else if message.isEmpty && hasWorkSession != true {
                        Text(isAssignment ? "Work session completed." : "No reply received.")
                            .font(.callout).foregroundStyle(.secondary)
                    }
                }
            }
        }
    }
}
