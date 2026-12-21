import SwiftUI

struct StandaloneAssistantChatView: View {
    @Bindable var chat: StandaloneAssistantChat
    let app: AppModel
    @FocusState private var focused: Bool

    var body: some View {
        GeometryReader { viewport in
            TranscriptScrollView {
                LazyVStack(alignment: .leading, spacing: 18) {
                    if chat.isActive == true, chat.turns.value != nil, chat.transcript.isEmpty {
                        ContentUnavailableView("Chat with \(chat.assistant.name)", systemImage: "person.crop.circle")
                            .frame(minHeight: max(0, viewport.size.height - 48))
                    } else {
                        status
                        ForEach(Array(chat.transcript.enumerated()), id: \.offset) { _, row in
                            AgentChatTurn(saved: row.saved, live: row.local, progressTitle: chat.progressTitle)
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
        .safeAreaBar(edge: .bottom) { composer }
        .navigationTitle(chat.assistant.name)
        .navigationSubtitle("Assistant Chat")
        .onChange(of: app.wantsComposerFocus, initial: true) { _, wantsFocus in
            if wantsFocus {
                focused = true
                app.wantsComposerFocus = false
            }
        }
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
                Text("Couldn’t load the saved messages.").foregroundStyle(.secondary)
                Text(reason).font(.callout).foregroundStyle(.secondary).textSelection(.enabled)
                Button("Try Again") { chat.reload() }.buttonStyle(.link)
            case .loaded:
                EmptyView()
            }
        }
    }

    private var composer: some View {
        HStack(alignment: .bottom, spacing: 8) {
            MessageField(placeholder: "Message \(chat.assistant.name)", draft: $chat.draft, focused: $focused) {
                chat.send()
            }
            .disabled(chat.isActive == false)
            if let reply = chat.reply, reply.isRunning {
                ComposerStopButton(stopping: reply.stopRequested) { chat.stop() }
            } else {
                SendMessageButton(canSend: chat.canSend) { chat.send() }
            }
        }
        .modifier(ConversationColumn())
        .padding(.top, 6)
        .padding(.bottom, 18)
    }
}
