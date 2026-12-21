import CallosumKit
import SwiftUI

/// A conversation, or the composer of a new one, as a chat: the user's
/// messages as bubbles on the right, answers unboxed, the composer at the
/// bottom.
struct ConversationDetail: View {
    @Bindable var model: AppModel
    /// The conversation shown, or nil for a new conversation.
    let id: String?

    /// The follow-up of this conversation, or the start of a new one, in this
    /// checkout, if any.
    private var session: FollowUpSession? {
        guard let session = model.followUp, session.checkout == model.selectedCheckout?.path else { return nil }
        if let id { return session.conversationID == id ? session : nil }
        return session.isStart ? session : nil
    }

    var body: some View {
        VStack(spacing: 0) {
            content
                .frame(maxWidth: .infinity, maxHeight: .infinity)
            Composer(model: model, own: session, conversationID: id)
        }
        .navigationTitle(id.map { model.title(of: $0) } ?? "New Conversation")
    }

    @ViewBuilder private var content: some View {
        if model.callosum == nil {
            CallosumMissingView()
        } else if let id {
            switch model.turns {
            case .idle, .loading:
                LoadingView(title: "Loading conversation\u{2026}")
            case .failed(let message):
                FailureView(title: "Could Not Show Conversation", message: message) { model.selectDetail(.conversation(id)) }
            case .loaded(let turns):
                transcript {
                    if turns.isEmpty && session == nil && model.composerHostedRun == nil {
                        Text("This conversation has no turns.").foregroundStyle(.secondary)
                    }
                    ForEach(Array(turns.enumerated()), id: \.offset) { _, turn in
                        TurnView(model: model, turn: turn)
                    }
                    if let session { FollowUpPanel(model: model, session: session) }
                    if let hosted = model.composerHostedRun, HostedRunPanel.shows(hosted, after: turns) {
                        HostedRunPanel(model: model, run: hosted)
                    }
                }
                .id(id)
            }
        } else if let session {
            transcript { FollowUpPanel(model: model, session: session) }
        } else if let hosted = model.composerHostedRun {
            transcript { HostedRunPanel(model: model, run: hosted) }
        } else {
            ContentUnavailableView {
                Label("New Conversation", systemImage: "square.and.pencil")
            } description: {
                Text("The first message starts a saved conversation in \(model.selectedCheckout?.path ?? "this checkout").")
            }
        }
    }

    private func transcript(@ViewBuilder _ rows: () -> some View) -> some View {
        ScrollView {
            LazyVStack(alignment: .leading, spacing: 28) {
                rows()
            }
            .padding(.horizontal, 24)
            .padding(.vertical, 20)
            .frame(maxWidth: 760, alignment: .leading)
            .frame(maxWidth: .infinity)
        }
        .defaultScrollAnchor(.bottom)
    }
}

/// A message the user sent: a subtle bubble on the right.
struct UserBubble: View {
    let text: String
    var label: String?

    var body: some View {
        HStack {
            Spacer(minLength: 80)
            VStack(alignment: .trailing, spacing: 3) {
                if let label { Text(label).font(.caption).foregroundStyle(.secondary) }
                Text(text)
                    .textSelection(.enabled)
                    .padding(.horizontal, 12)
                    .padding(.vertical, 8)
                    .background(.fill.tertiary, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            }
        }
        .accessibilityElement(children: .combine)
        .accessibilityLabel("You: \(text)")
    }
}

private struct TurnView: View {
    let model: AppModel
    let turn: Turn

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            UserBubble(text: turn.prompt)
            ForEach(Array(turn.steering.enumerated()), id: \.offset) { _, message in
                UserBubble(text: message.content, label: "Steering \u{00B7} \(message.state)")
            }
            VStack(alignment: .leading, spacing: 6) {
                if turn.answer.isEmpty {
                    Text("No answer").foregroundStyle(.tertiary)
                } else {
                    Text(turn.answer).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
                }
                HStack(spacing: 8) {
                    if !turn.runID.isEmpty {
                        Button(turn.runID) { model.openRun(turn.runID) }
                            .buttonStyle(.link).font(.caption.monospaced()).help("Open this run")
                    }
                    if turn.outcome != "completed" { Badge(text: turn.outcome.isEmpty ? "no outcome" : turn.outcome) }
                }
            }
        }
    }
}

private struct Composer: View {
    @Bindable var model: AppModel
    /// The run of this conversation, or the start of this new one.
    let own: FollowUpSession?
    let conversationID: String?
    @FocusState private var focused: Bool

    private var isNew: Bool { conversationID == nil }

    /// A run of another conversation, which blocks sending here.
    private var elsewhere: FollowUpSession? {
        guard let session = model.followUp, session.isRunning, session != own else { return nil }
        return session
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            VStack(alignment: .leading, spacing: 4) {
                TextField(isNew ? "Message" : "Follow-up", text: $model.draft, axis: .vertical)
                    .textFieldStyle(.plain)
                    .lineLimit(1...10)
                    .focused($focused)
                    .padding(.horizontal, 12)
                    .padding(.top, 10)
                HStack(spacing: 8) {
                    if let checkout = model.selectedCheckout {
                        Label(checkout.branch ?? checkout.name, systemImage: "arrow.triangle.branch")
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                            .help("Runs in \(checkout.path)")
                        ComposerModelPicker(model: model, isNew: isNew)
                            .id(ComposerKey(checkout: checkout.path, conversation: conversationID))
                    }
                    Spacer()
                    if let own, own.isRunning {
                        Button { model.stopFollowUp() } label: {
                            Image(systemName: "stop.fill").frame(width: 18, height: 18)
                        }
                        .buttonStyle(.bordered)
                        .buttonBorderShape(.circle)
                        .disabled(own.stopRequested)
                        .accessibilityLabel(own.stopRequested ? "Stopping" : "Stop")
                        .help(own.stopRequested ? "Stopping\u{2026}" : "Stop the run")
                    } else if let hosted = model.composerHostedRun, hosted.isActive {
                        HostedComposerControls(model: model, run: hosted)
                    } else {
                        Button { model.requestFollowUp() } label: {
                            Image(systemName: "arrow.up").fontWeight(.semibold).frame(width: 18, height: 18)
                        }
                        .buttonStyle(.borderedProminent)
                        .buttonBorderShape(.circle)
                        .keyboardShortcut(.return, modifiers: .command)
                        .disabled(!model.canRequestFollowUp)
                        .accessibilityLabel("Send\u{2026}")
                        .help("Review and confirm before anything runs (\u{2318}\u{21A9})")
                    }
                }
                .padding(.horizontal, 10)
                .padding(.bottom, 8)
            }
            .background(.background, in: RoundedRectangle(cornerRadius: 14, style: .continuous))
            .overlay(RoundedRectangle(cornerRadius: 14, style: .continuous).strokeBorder(.separator))
            .contentShape(Rectangle())
            .onTapGesture { focused = true }
            if model.callosum == nil {
                Text("callosum was not found.").font(.caption).foregroundStyle(.secondary)
            } else if let elsewhere {
                HStack(spacing: 6) {
                    Text("A run is in progress in \(elsewhere.conversationID.map { model.title(of: $0) } ?? "a new conversation") (\(elsewhere.checkout)).")
                        .lineLimit(1)
                        .truncationMode(.middle)
                    Button("Stop") { model.stopFollowUp() }
                        .buttonStyle(.link)
                        .disabled(elsewhere.stopRequested)
                }
                .font(.caption)
                .foregroundStyle(.secondary)
            }
        }
        .frame(maxWidth: 760)
        .padding(.horizontal, 24)
        .padding(.bottom, 16)
        .padding(.top, 6)
        .frame(maxWidth: .infinity)
        .onChange(of: model.wantsComposerFocus, initial: true) { _, wants in
            guard wants else { return }
            focused = true
            model.wantsComposerFocus = false
        }
    }
}

struct ConfirmFollowUpSheet: View {
    let model: AppModel

    var body: some View {
        if let confirmation = model.confirmation {
            VStack(alignment: .leading, spacing: 16) {
                Text(confirmation.conversationID == nil ? "Start Conversation" : "Send Follow-up").font(.title3.weight(.semibold))
                Grid(alignment: .leadingFirstTextBaseline, horizontalSpacing: 12, verticalSpacing: 10) {
                    GridRow {
                        Text("Conversation").foregroundStyle(.secondary).gridColumnAlignment(.trailing)
                        if let id = confirmation.conversationID {
                            Text(id).monospaced().textSelection(.enabled)
                        } else {
                            Text("New")
                        }
                    }
                    GridRow {
                        Text("Checkout").foregroundStyle(.secondary)
                        Text(confirmation.checkout).monospaced().textSelection(.enabled).fixedSize(horizontal: false, vertical: true)
                    }
                    let choice = confirmation.modelChoice
                    let inherited = confirmation.conversationID == nil ? "Configured" : "Saved"
                    GridRow {
                        Text("Upstream").foregroundStyle(.secondary)
                        Text(choice.upstream.isEmpty ? inherited : choice.upstream).textSelection(.enabled)
                    }
                    GridRow {
                        Text("Model").foregroundStyle(.secondary)
                        Text(choice.model.isEmpty ? inherited : choice.model).textSelection(.enabled)
                    }
                    GridRow {
                        Text("Effort").foregroundStyle(.secondary)
                        Text(choice.effort?.rawValue ?? "Inherited").textSelection(.enabled)
                    }
                }
                if confirmation.conversationID != nil, !confirmation.modelChoice.upstream.isEmpty {
                    Text("The selected upstream may receive earlier messages from this conversation.")
                        .font(.callout)
                        .foregroundStyle(.secondary)
                        .fixedSize(horizontal: false, vertical: true)
                }
                Text("This message runs an agent that can edit files and run native shell commands in this checkout without approval prompts. The checkout is not a sandbox.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                RunModeNote(mode: confirmation.mode)
                GroupBox("Message") {
                    ScrollView {
                        Text(confirmation.text)
                            .textSelection(.enabled)
                            .frame(maxWidth: .infinity, alignment: .leading)
                    }
                    .frame(maxHeight: 120)
                }
                HStack {
                    Spacer()
                    Button("Cancel", role: .cancel) { model.cancelFollowUp() }
                        .keyboardShortcut(.cancelAction)
                    Button("Send") { model.confirmFollowUp() }
                        .keyboardShortcut(.defaultAction)
                }
            }
            .padding(20)
            .frame(width: 500)
        }
    }
}


/// The run this app started here: the message, the streaming answer, and
/// what the command reported.
private struct FollowUpPanel: View {
    let model: AppModel
    let session: FollowUpSession

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            UserBubble(text: session.text)
            VStack(alignment: .leading, spacing: 6) {
                if session.answer.isEmpty {
                    if session.isRunning { ProgressView().controlSize(.small) }
                } else {
                    Text(session.answer).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
                }
                footer
                if let error = session.launchError {
                    Label(error, systemImage: "xmark.octagon").foregroundStyle(.red).textSelection(.enabled)
                } else if let status = session.exitStatus, status != 0 {
                    VStack(alignment: .leading, spacing: 4) {
                        Label(status == 130 ? "Stopped (exit status 130)" : "callosum exited with status \(status)",
                              systemImage: status == 130 ? "stop.circle" : "xmark.octagon")
                            .foregroundStyle(status == 130 ? Color.secondary : Color.red)
                        if session.runID == nil {
                            Text("No run was accepted, so nothing was recorded.").font(.caption).foregroundStyle(.secondary)
                        }
                    }
                }
                if !session.lines.isEmpty {
                    DisclosureGroup("Progress") {
                        VStack(alignment: .leading, spacing: 3) {
                            ForEach(Array(session.lines.enumerated()), id: \.offset) { _, line in
                                ProgressLineView(line: line)
                            }
                        }
                        .padding(.top, 4)
                    }
                    .font(.callout)
                }
            }
        }
    }

    private var footer: some View {
        HStack(spacing: 8) {
            if let run = session.runID {
                Button(run) { model.openRun(run) }
                    .buttonStyle(.link)
                    .font(.caption.monospaced())
                    .help("Open this run")
            }
            if let state = session.state, session.isRunning { Badge(text: state) }
            if session.isRunning && session.stopRequested { Text("Stopping\u{2026}").font(.caption).foregroundStyle(.secondary) }
            Spacer()
            if !session.isRunning {
                Button { model.dismissFollowUp() } label: { Image(systemName: "xmark") }
                    .buttonStyle(.borderless)
                    .controlSize(.small)
                    .accessibilityLabel("Dismiss")
                    .help("Dismiss")
            }
        }
    }
}

private struct ProgressLineView: View {
    let line: FollowUpSession.Line

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            switch line.style {
            case .unknownEffect:
                Image(systemName: "questionmark.diamond").foregroundStyle(.purple).accessibilityLabel("effect unknown")
            case .notice:
                Image(systemName: "info.circle").foregroundStyle(.secondary).accessibilityLabel("notice")
            case .progress, .verbatim:
                Image(systemName: "circle.fill").font(.system(size: 4)).foregroundStyle(.tertiary).accessibilityHidden(true)
            }
            Text(line.text)
                .font(.caption.monospaced())
                .foregroundStyle(line.style == .unknownEffect ? AnyShapeStyle(.purple) : AnyShapeStyle(.secondary))
                .textSelection(.enabled)
        }
    }
}
