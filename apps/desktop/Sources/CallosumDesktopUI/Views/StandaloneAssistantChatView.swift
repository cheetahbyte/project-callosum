import CallosumKit
import SwiftUI

struct StandaloneAssistantChatView: View {
    @Bindable var chat: StandaloneAssistantChat
    let app: AppModel
    @FocusState private var focused: Bool

    var body: some View {
        GeometryReader { viewport in
            TranscriptScrollView {
                // The bottom anchor needs measured heights. Lazy estimates can leave
                // the viewport past the last row when a tall reply changes.
                VStack(alignment: .leading, spacing: 18) {
                    if chat.isActive == true, chat.turns.value != nil, chat.transcript.isEmpty {
                        ContentUnavailableView {
                            Label {
                                Text("Chat with \(chat.assistant.name)")
                            } icon: {
                                AssistantAvatarView(avatar: avatar).frame(width: 96, height: 96)
                            }
                        }
                        .frame(maxWidth: .infinity, minHeight: max(0, viewport.size.height - 48))
                    } else {
                        status
                        ForEach(Array(chat.transcript.enumerated()), id: \.offset) { _, row in
                            let source = row.saved?.runID ?? row.local?.runID
                            let work = source.map { chat.work(for: $0) } ?? []
                            AgentChatTurn(saved: row.saved, live: row.local, hasWorkSession: work.isEmpty ? nil : true,
                                          isAssistantChat: true, replyIndicator: row.local == nil ? nil : replyIndicator,
                                          hostedFiles: chat.hostedFiles, evidence: chat.evidence)
                                .environment(\.avatarChat, AvatarChat(chat: chat, app: app))
                            ForEach(work, id: \.runID) { item in
                                workNotice(item)
                                // A host reports no details of the work it runs.
                                if item.isRunning, !item.activity.operations.isEmpty { LiveReplyWork(work: item.activity) }
                            }
                            if let source, let failure = chat.workFailures[source] {
                                Label(failure, systemImage: "exclamationmark.triangle")
                                    .font(.callout).foregroundStyle(.secondary).textSelection(.enabled)
                            }
                            if row.local != nil, let reason = chat.failureDetail {
                                Text(reason)
                                    .font(.callout)
                                    .foregroundStyle(.secondary)
                                    .textSelection(.enabled)
                            }
                        }
                    }
                }
                .padding(.vertical, 24)
                .modifier(ConversationColumn())
            }
        }
        .composerInset { composer }
        .modifier(AcceptsAttachments(attachments: $chat.attachments, focused: focused, enabled: chat.isActive != false))
        .modifier(MarksRepliesRead(chat: chat, viewer: .window))
        .sheet(item: Binding(get: { chat.projectResult }, set: { if $0 == nil { chat.closeProjectWork() } })) {
            HostedProjectWorkView(chat: chat, hostTitle: hostTitle, result: $0)
        }
        .onDisappear { chat.closeProjectWork() }
        .toolbar {
            ToolbarItem(placement: .navigation) {
                AssistantAvatarView(avatar: avatar, state: chat.toolbarMascotState)
                    .frame(width: 34, height: 34)
                    .allowsHitTesting(false)
            }
            .sharedBackgroundVisibility(.hidden)
        }
        .navigationTitle(chat.assistant.name)
        .navigationSubtitle([hostTitle, chat.replyActivity == nil && chat.hasRunningWork ? "Working…" : nil]
            .compactMap(\.self).joined(separator: " · "))
        .onChange(of: app.wantsComposerFocus, initial: true) { _, wantsFocus in
            if wantsFocus {
                focused = true
                app.wantsComposerFocus = false
            }
        }
    }

    private var hostTitle: String? { chat.host.map(app.personalHosts.title(of:)) }

    /// The latest listing wins: a look applied in chat shows without reopening the chat.
    private var avatar: AssistantAvatar? {
        guard chat.host == nil else { return chat.assistant.avatar }
        return app.assistants.assistants.value?.first { $0.id == chat.assistant.id }?.avatar ?? chat.assistant.avatar
    }

    private var replyIndicator: AssistantReplyIndicator? {
        chat.replyActivity.map { AssistantReplyIndicator(avatar: avatar, name: chat.assistant.name, activity: $0) }
    }

    @ViewBuilder private var status: some View {
        if chat.isActive == false {
            Label("This assistant is archived or no longer available.", systemImage: "archivebox")
                .foregroundStyle(.secondary)
        } else if chat.isActive == nil {
            Label("Couldn’t verify that this assistant is active.", systemImage: "exclamationmark.circle")
                .foregroundStyle(.secondary)
            Button("Refresh Assistants") { app.reloadAssistantChats() }.buttonStyle(.link)
        } else {
            switch chat.turns {
            case .idle, .loading:
                ProgressView("Loading chat…").controlSize(.small)
            case .failed(let reason):
                Text(hostTitle.map { "Couldn’t reach \($0). A reply in progress may still be running there." }
                     ?? "Couldn’t load the saved messages.").foregroundStyle(.secondary)
                Text(reason).font(.callout).foregroundStyle(.secondary).textSelection(.enabled)
                Button("Try Again") { chat.reload() }.buttonStyle(.link)
            case .loaded:
                EmptyView()
            }
        }
    }

    private func workNotice(_ work: StandaloneAssistantChat.ProjectWorkItem) -> some View {
        let state: String = switch work.outcome {
        case .completed: "completed"
        case .failed: "failed"
        case .cancelled: "cancelled"
        case nil: work.isRunning ? "in progress" : "status unavailable"
        }
        return HStack(spacing: 10) {
            Label {
                Text("Work in \(work.project) \(state)")
            } icon: {
                if work.isRunning {
                    ProgressView().controlSize(.mini)
                } else {
                    Image(systemName: work.outcome == .completed ? "checkmark.circle" : "exclamationmark.circle")
                }
            }
            .font(.callout.weight(.medium))
            Spacer(minLength: 0)
            // A host’s checkout path means nothing on this Mac.
            if chat.host != nil {
                Button("Open Conversation") { chat.openProjectWork(work) }.disabled(chat.isActive != true)
            } else if let workspace = work.workspace {
                Button("Open Conversation") {
                    app.selectCheckout(Checkout(path: workspace), detail: .conversation(work.conversationID))
                }
            }
        }
        .controlSize(.small)
        .padding(.vertical, 2)
        .accessibilityElement(children: .combine)
    }

    private var composer: some View {
        VStack(alignment: .leading, spacing: 6) {
            if let failure = chat.stopFailure {
                Label("Couldn’t stop the reply. \(failure)", systemImage: "exclamationmark.triangle")
                    .font(.callout).foregroundStyle(.secondary).textSelection(.enabled)
            }
            DraftAttachments(attachments: $chat.attachments)
            composerControls
        }
        .modifier(ConversationColumn())
        .padding(.top, 6)
        .padding(.bottom, 12)
    }

    private var composerControls: some View {
        HStack(alignment: .bottom, spacing: 8) {
            MessageField(placeholder: "Message \(chat.assistant.name)", draft: $chat.draft, focused: $focused, skills: chat.composerSkills) {
                chat.send()
            }
            .disabled(chat.isActive == false)
            if chat.host != nil {
                TurnModelPicker(choice: $chat.modelChoice, isNew: true, discover: { try await chat.models() })
                    .disabled(chat.isActive != true)
            }
            AttachButton(attachments: $chat.attachments).disabled(chat.isActive == false)
            if let reply = chat.reply, reply.isRunning {
                ComposerStopButton(stopping: reply.stopRequested) { chat.stop() }
                    .disabled(!chat.canStop)
            } else {
                SendMessageButton(canSend: chat.canSend) { chat.send() }
            }
        }
        .modifier(ComposerBox())
    }
}

struct AssistantReplyIndicator: View {
    let avatar: AssistantAvatar?
    let name: String
    let activity: StandaloneAssistantChat.ReplyActivity

    var body: some View {
        AssistantAvatarView(avatar: avatar, state: activity.mascotState)
            .frame(width: 32, height: 32)
            .accessibilityRepresentation { Text("\(name): \(activity.rawValue)") }
            .help(activity.rawValue)
    }
}
