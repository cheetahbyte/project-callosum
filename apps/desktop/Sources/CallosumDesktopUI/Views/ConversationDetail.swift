import CallosumKit
import SwiftUI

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
            Divider()
            Composer(model: model, session: model.followUp, isNew: id == nil)
        }
        .navigationTitle(id ?? "New Conversation")
    }

    @ViewBuilder private var content: some View {
        if model.callosum == nil {
            CallosumMissingView()
        } else if id == nil {
            ScrollView {
                VStack(alignment: .leading, spacing: 24) {
                    if let session {
                        FollowUpPanel(model: model, session: session)
                    } else {
                        Text("The first message starts a saved conversation in \(model.selectedCheckout?.path ?? "this checkout").")
                            .foregroundStyle(.secondary)
                    }
                }
                .padding(20)
                .frame(maxWidth: 760, alignment: .leading)
                .frame(maxWidth: .infinity)
            }
            .defaultScrollAnchor(.bottom)
        } else if let id {
            switch model.turns {
            case .idle, .loading:
                LoadingView(title: "Loading conversation\u{2026}")
            case .failed(let message):
                FailureView(title: "Could Not Show Conversation", message: message) { model.selectDetail(.conversation(id)) }
            case .loaded(let turns):
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 24) {
                        if turns.isEmpty && session == nil {
                            Text("This conversation has no turns.").foregroundStyle(.secondary)
                        }
                        ForEach(Array(turns.enumerated()), id: \.offset) { _, turn in
                            TurnView(model: model, turn: turn)
                        }
                        if let session {
                            FollowUpPanel(model: model, session: session)
                        }
                    }
                    .padding(20)
                    .frame(maxWidth: 760, alignment: .leading)
                    .frame(maxWidth: .infinity)
                }
                .defaultScrollAnchor(.bottom)
            }
        }
    }
}

private struct TurnView: View {
    let model: AppModel
    let turn: Turn

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            VStack(alignment: .leading, spacing: 4) {
                Text("You").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                Text(turn.prompt).textSelection(.enabled)
            }
            ForEach(Array(turn.steering.enumerated()), id: \.offset) { _, message in
                VStack(alignment: .leading, spacing: 4) {
                    HStack(spacing: 6) {
                        Text("Steering").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                        Badge(text: message.state)
                    }
                    Text(message.content).textSelection(.enabled)
                }
            }
            VStack(alignment: .leading, spacing: 4) {
                HStack(spacing: 6) {
                    Text("Assistant").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                    if !turn.runID.isEmpty {
                        Button(turn.runID) { model.openRun(turn.runID) }
                            .buttonStyle(.link).font(.caption.monospaced()).help("Open this run")
                    }
                    if turn.outcome != "completed" { Badge(text: turn.outcome.isEmpty ? "no outcome" : turn.outcome) }
                }
                if turn.answer.isEmpty {
                    Text("No answer").foregroundStyle(.tertiary)
                } else {
                    Text(turn.answer).textSelection(.enabled)
                }
            }
        }
    }
}

private struct Composer: View {
    @Bindable var model: AppModel
    let session: FollowUpSession?
    let isNew: Bool

    private var hint: String? {
        if model.callosum == nil { return "callosum was not found." }
        if let session, session.isRunning {
            return "A run is in progress in \(session.conversationID ?? "a new conversation") (\(session.checkout))."
        }
        return nil
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            HStack(alignment: .bottom, spacing: 8) {
                TextField(isNew ? "Message" : "Follow-up", text: $model.draft, axis: .vertical)
                    .textFieldStyle(.plain)
                    .lineLimit(1...8)
                    .padding(.horizontal, 10)
                    .padding(.vertical, 7)
                    .background(.background, in: RoundedRectangle(cornerRadius: 8))
                    .overlay(RoundedRectangle(cornerRadius: 8).strokeBorder(.separator))
                Button("Send\u{2026}") { model.requestFollowUp() }
                    .keyboardShortcut(.return, modifiers: .command)
                    .disabled(!model.canRequestFollowUp)
                    .help("Review and confirm before anything runs (\u{2318}\u{21A9})")
            }
            if let hint {
                Text(hint).font(.caption).foregroundStyle(.secondary)
            }
        }
        .padding(12)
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
                }
                Text("This message runs an agent that can edit files and run native shell commands in this checkout without approval prompts. The checkout is not a sandbox.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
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

private struct FollowUpPanel: View {
    let model: AppModel
    let session: FollowUpSession

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            VStack(alignment: .leading, spacing: 4) {
                Text("You").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
                Text(session.text).textSelection(.enabled)
            }
            VStack(alignment: .leading, spacing: 6) {
                header
                if session.answer.isEmpty {
                    if session.isRunning { ProgressView().controlSize(.small) }
                } else {
                    Text(session.answer).textSelection(.enabled)
                }
            }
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
        .padding(12)
        .background(.quinary, in: RoundedRectangle(cornerRadius: 10))
    }

    private var header: some View {
        HStack(spacing: 8) {
            Text("Assistant").font(.caption.weight(.semibold)).foregroundStyle(.secondary)
            if let run = session.runID {
                Button(run) { model.openRun(run) }
                    .buttonStyle(.link)
                    .font(.caption.monospaced())
                    .help("Open this run")
            }
            if let state = session.state, session.isRunning { Badge(text: state) }
            Spacer()
            if session.isRunning {
                Button(session.stopRequested ? "Stopping\u{2026}" : "Stop") { model.stopFollowUp() }
                    .disabled(session.stopRequested)
            } else {
                Button { model.dismissFollowUp() } label: { Image(systemName: "xmark") }
                    .buttonStyle(.borderless)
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
