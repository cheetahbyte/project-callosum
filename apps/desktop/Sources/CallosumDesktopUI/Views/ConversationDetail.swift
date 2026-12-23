import AppKit
import CallosumKit
import SwiftUI

struct ConversationDetail: View {
    @Bindable var model: AppModel
    /// The conversation shown, or nil for a new conversation.
    let id: String?

    private var session: FollowUpSession? {
        guard let session = model.followUp, session.checkout == model.selectedCheckout?.path else { return nil }
        if let id { return session.conversationID == id ? session : nil }
        return session.isStart ? session : nil
    }

    var body: some View {
        content
            .frame(maxWidth: .infinity, maxHeight: .infinity)
            .composerInset {
                Composer(model: model, own: session, conversationID: id)
            }
    }

    @ViewBuilder private var content: some View {
        if model.callosum == nil {
            ContentUnavailableView {
                Label("Callosum Not Found", systemImage: "exclamationmark.triangle")
            } description: {
                Text("Choose the location of Callosum in Settings to read or send messages.")
            } actions: {
                Button("Open Settings") { model.settingsPage = .general }
            }
        } else if let id {
            switch model.turns {
            case .idle, .loading:
                LoadingView(title: "Loading conversation…")
            case .failed:
                transcript([], historyError: true).id(id)
            case .loaded(let turns):
                transcript(turns).id(id)
            }
        } else if session != nil || model.composerHostedRun != nil {
            transcript([])
        } else {
            ContentUnavailableView {
                Label("New Conversation", systemImage: "square.and.pencil")
            } description: {
                Text("Send a message to get started.")
            }
        }
    }

    private func transcript(_ turns: [Turn], historyError: Bool = false) -> some View {
        let rows = TranscriptRow.rows(turns, session: session, hosted: model.composerHostedRun)
        return TranscriptScrollView {
            LazyVStack(alignment: .leading, spacing: 36) {
                if historyError, let id {
                    VStack(alignment: .leading, spacing: 6) {
                        Text("Couldn’t load the saved messages.").foregroundStyle(.secondary)
                        Button("Try Again") { model.selectDetail(.conversation(id)) }
                            .buttonStyle(.link)
                    }
                } else if rows.isEmpty {
                    Text("No messages yet.").foregroundStyle(.secondary)
                }
                ForEach(Array(rows.enumerated()), id: \.offset) { _, row in
                    if let local = row.local {
                        FollowUpPanel(model: model, session: local, saved: row.saved)
                    } else if let hosted = row.hosted {
                        HostedRunPanel(model: model, run: hosted, saved: row.saved)
                    } else if let turn = row.saved {
                        TurnView(model: model, turn: turn)
                    }
                }
            }
            .padding(.vertical, 24)
            .modifier(ConversationColumn())
        }
    }
}

struct ConversationColumn: ViewModifier {
    private static let textWidth: CGFloat = 720
    private static let inset: CGFloat = 24
    static let maximumWidth = textWidth + 2 * inset

    func body(content: Content) -> some View {
        content
            .frame(maxWidth: Self.textWidth, alignment: .leading)
            .padding(.horizontal, Self.inset)
            .frame(maxWidth: .infinity)
    }
}

/// The saved and live representations of a run share one transcript row.
struct TranscriptRow {
    let saved: Turn?
    var local: FollowUpSession? = nil
    var hosted: HostedRun? = nil

    var assistantAnswer: String {
        if let local, local.isRunning || saved?.answer.isEmpty != false {
            return TranscriptAnswer(local.answer, ends: local.work.commentaryEnds, tools: [], elapsedMS: nil).final
        }
        return TranscriptAnswer(saved: saved).final
    }

    static func rows(_ turns: [Turn], session: FollowUpSession?, hosted: HostedRun? = nil) -> [Self] {
        var rows = turns.map { Self(saved: $0) }
        if let session {
            if let id = session.runID, !id.isEmpty, let index = turns.firstIndex(where: { $0.runID == id }) {
                rows[index].local = session
            } else {
                rows.append(Self(saved: nil, local: session))
            }
        }
        if let hosted {
            if let id = hosted.runID, !id.isEmpty, let index = turns.firstIndex(where: { $0.runID == id }) {
                if rows[index].local == nil { rows[index].hosted = hosted }
            } else {
                rows.append(Self(saved: nil, hosted: hosted))
            }
        }
        return rows
    }
}

struct UserBubble: View {
    let text: String
    var label: String?
    var attachments: [SentAttachment] = []

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 16)
        HStack {
            Spacer(minLength: 48)
            VStack(alignment: .trailing, spacing: 5) {
                if let label { Text(label).font(.caption).foregroundStyle(.secondary) }
                SentAttachments(files: attachments)
                Text(text)
                    .font(.system(size: 15))
                    .lineSpacing(3)
                    .textSelection(.enabled)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 10)
                    .background(.quaternary, in: shape)
                    .accessibilityLabel(label.map { "You, \($0): \(text)" } ?? "You: \(text)")
            }
        }
    }
}

struct SavedSteeringBubble: View {
    let message: Turn.Steering

    var body: some View {
        UserBubble(text: message.content, label: label)
    }

    private var label: String {
        switch message.state {
        case "pending": "Steering · Pending"
        case "undelivered": "Steering · Not delivered"
        default: "Steering"
        }
    }
}

private struct TurnView: View {
    let model: AppModel
    let turn: Turn

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            if let message = turn.userMessage { UserBubble(text: message, attachments: SentAttachment.of(saved: turn)) }
            ForEach(Array(turn.steering.enumerated()), id: \.offset) { _, message in
                SavedSteeringBubble(message: message)
            }
            if turn.outcome == "unfinished", let checkout = model.selectedCheckout,
               let chat = model.agentChats.monitor(runID: turn.runID, checkout: checkout.path),
               let live = chat.monitoredWork(runID: turn.runID) {
                LiveReplyWork(work: live.work, answer: live.answer, stopping: live.stopRequested) {
                    chat.stopMonitoredWork(runID: turn.runID)
                }
            } else {
                let reply = TranscriptAnswer(saved: turn)
                TranscriptReply(reply: reply, model: model, runID: turn.runID) {
                    TranscriptOutcome(outcome: turn.outcome, hasAnswer: !reply.final.isEmpty)
                }
            }
        }
    }
}

/// The same unboxed reply, original-text copy, and run actions for every source.
struct TranscriptReply<Status: View>: View {
    let reply: TranscriptAnswer
    private var text: String { reply.final }
    let model: AppModel?
    let runID: String?
    var dismiss: (() -> Void)?
    /// What the run did, while this app still holds it.
    var work: ReplyWork?
    @ViewBuilder let status: () -> Status

    private var hasRun: Bool { model != nil && runID?.isEmpty == false }

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            CompletedReplyWork(reply: reply, work: work)
                .padding(.bottom, text.isEmpty ? 0 : 4)
            if !text.isEmpty {
                AssistantMarkdown(text)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            status()
            TurnScreenshots(runID: runID, tools: reply.tools, source: model?.evidence)
            if !text.isEmpty || hasRun || dismiss != nil {
                HStack(spacing: 0) {
                    if !text.isEmpty {
                        TranscriptCopyButton(title: "Copy original answer", text: text)
                    }
                    if hasRun || dismiss != nil {
                        Menu {
                            if let model, let runID, hasRun {
                                Button("Open Run") { model.openRun(runID) }
                            }
                            if let dismiss { Button("Dismiss", action: dismiss) }
                        } label: {
                            Label("Reply actions", systemImage: "ellipsis")
                                .labelStyle(.iconOnly)
                                .frame(width: 28, height: 28)
                                .contentShape(Rectangle())
                        }
                        .menuStyle(.borderlessButton)
                        .menuIndicator(.hidden)
                        .fixedSize()
                        .help("Reply actions")
                    }
                }
                .font(.caption)
                .foregroundStyle(.secondary)
                .padding(.leading, -7) // aligns the first icon with the text
            }
        }
    }
}

/// Preserve the live detail when available. Reopened turns use the safe summary.
struct CompletedReplyWork: View {
    let reply: TranscriptAnswer
    let work: ReplyWork?

    var body: some View {
        let hasDetails = work?.operations.isEmpty == false
        let updates = hasDetails ? reply.commentary : reply.updates
        if hasDetails || !updates.isEmpty {
            DisclosureGroup {
                VStack(alignment: .leading, spacing: 8) {
                    ForEach(Array(updates.enumerated()), id: \.offset) { _, update in
                        Text(update).textSelection(.enabled)
                    }
                    if let work, !work.operations.isEmpty { ReplyWorkDetails(work: work) }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding(.vertical, 8)
            } label: {
                Text(reply.title).monospacedDigit()
            }
            .disclosureGroupStyle(ReplyWorkDisclosure())
            .font(.callout)
            .foregroundStyle(.secondary)
        }
    }
}

/// A quiet text row whose small trailing chevron keeps the title aligned with the answer.
struct ReplyWorkDisclosure: DisclosureGroupStyle {
    var hint = "Earlier updates and tool activity"

    func makeBody(configuration: Configuration) -> some View {
        VStack(alignment: .leading, spacing: 0) {
            Button { configuration.isExpanded.toggle() } label: {
                HStack(spacing: 5) {
                    configuration.label
                    Image(systemName: configuration.isExpanded ? "chevron.down" : "chevron.forward")
                        .font(.system(size: 9, weight: .semibold))
                        .frame(width: 10)
                        .accessibilityHidden(true)
                }
                .frame(minHeight: 24)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityValue(configuration.isExpanded ? "Expanded" : "Collapsed")
            .accessibilityHint(hint)
            if configuration.isExpanded { configuration.content }
        }
    }
}

struct TranscriptWorking: View {
    let title: String
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    var body: some View {
        HStack(spacing: 8) {
            Group {
                if reduceMotion {
                    Image(systemName: "ellipsis")
                } else {
                    ProgressView().controlSize(.mini)
                }
            }
            .frame(width: 16, height: 16)
            .accessibilityHidden(true)
            Text(title).lineLimit(2)
        }
        .font(.callout)
        .foregroundStyle(.secondary)
    }
}

struct TranscriptOutcome: View {
    let outcome: String
    let hasAnswer: Bool
    var linksToRun = true

    var body: some View {
        if let message {
            Text(message).font(.callout).foregroundStyle(.secondary)
        }
    }

    private var message: String? {
        switch outcome {
        case "completed": hasAnswer ? nil : "No answer was recorded."
        case "cancelled", "stopped": "Stopped."
        case "interrupted", "incomplete": "The reply didn’t finish. Send a follow-up to continue."
        case "failed": linksToRun ? "The reply failed. Check Activity for the cause." : "The reply failed."
        default: hasAnswer ? "This reply may be incomplete." : "No finished reply was recorded."
        }
    }
}

private struct Composer: View {
    @Bindable var model: AppModel
    let own: FollowUpSession?
    let conversationID: String?
    @FocusState private var focused: Bool

    private var isNew: Bool { conversationID == nil }
    private var hosted: HostedRun? { model.composerHostedRun }

    private var canSend: Bool {
        if let hosted, case .uncertain = hosted.phase { return false }
        if hosted?.isActive == true {
            return model.composerSteersHostedRun && SkillCommand(draft: model.draft).steeringText != nil
        }
        return model.canRequestFollowUp
    }

    private var elsewhere: FollowUpSession? {
        guard model.runMode == .local, let session = model.followUp, session.isRunning, session != own else { return nil }
        return session
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 6) {
            if let elsewhere {
                HStack(spacing: 8) {
                    Text(elsewhere.stopRequested ? "Stopping the other reply…" : "A reply is in progress in another conversation.")
                    Spacer(minLength: 0)
                    Button("Stop Other Reply") { model.stopFollowUp() }
                        .buttonStyle(.link)
                        .disabled(elsewhere.stopRequested)
                }
                .font(.caption)
                .foregroundStyle(.secondary)
                .padding(.horizontal, 12)
            }
            // Steering is text only.
            if hosted?.isActive != true { DraftAttachments(attachments: $model.attachments) }
            HStack(alignment: .bottom, spacing: 8) {
                if hosted?.isActive != true { AttachButton(attachments: $model.attachments) }
                if model.selectedCheckout != nil {
                    ComposerModelPicker(model: model, isNew: isNew)
                }
                MessageField(placeholder: placeholder, draft: $model.draft, focused: $focused,
                             skills: model.composerSkills, steering: hosted?.isActive == true,
                             pickerScope: model.composerKey, send: send)
                HStack(spacing: 4) {
                    if let own, own.isRunning {
                        ComposerStopButton(stopping: own.stopRequested) { model.stopFollowUp() }
                    } else {
                        if let hosted, hosted.canStop {
                            ComposerStopButton(stopping: hosted.stopRequested || hosted.status == .stopping) {
                                model.stopHostedRun(hosted.id)
                            }
                        }
                        SendMessageButton(canSend: canSend, steering: hosted?.isActive == true, send: send)
                    }
                }
            }
        }
        .modifier(ConversationColumn())
        .padding(.top, 6)
        .padding(.bottom, 18)
        .modifier(AcceptsAttachments(attachments: $model.attachments, focused: focused, enabled: hosted?.isActive != true))
        .onChange(of: model.wantsComposerFocus, initial: true) { _, wants in
            guard wants else { return }
            focused = true
            model.wantsComposerFocus = false
        }
    }

    private var placeholder: String {
        if hosted?.canSteer == true { return "Steer this reply" }
        return "Message Callosum"
    }

    private func send() {
        guard canSend, own?.isRunning != true else { return }
        if hosted?.isActive == true {
            model.steerFromComposer()
        } else {
            model.requestFollowUp()
        }
    }
}

struct ComposerStopButton: View {
    let stopping: Bool
    let stop: () -> Void

    var body: some View {
        Button(action: stop) {
            Image(systemName: "stop.fill").font(.body.weight(.semibold))
                .frame(width: 24, height: 24)
        }
        .buttonStyle(.glass)
        .buttonBorderShape(.circle)
        .controlSize(.large)
        .disabled(stopping)
        .accessibilityLabel(stopping ? "Stopping" : "Stop reply")
        .help(stopping ? "Stopping…" : "Stop this reply")
    }
}

struct FollowUpPanel: View {
    let model: AppModel
    let session: FollowUpSession
    let saved: Turn?

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            UserBubble(text: saved?.prompt ?? session.text,
                       attachments: SentAttachment.of(saved: saved, sending: session.attachments))
            ForEach(Array((saved?.steering ?? []).enumerated()), id: \.offset) { _, message in
                SavedSteeringBubble(message: message)
            }
            if session.isRunning {
                LiveReplyWork(work: session.work, answer: session.answer, stopping: session.stopRequested)
            } else {
                let reply = TranscriptAnswer(saved: saved, text: session.answer, ends: session.work.commentaryEnds,
                                             tools: session.work.tools, elapsedMS: session.work.elapsedMS)
                TranscriptReply(reply: reply, model: model, runID: session.runID ?? saved?.runID,
                                dismiss: { model.dismissFollowUp() }, work: session.work) {
                    if let message {
                        Text(message).font(.callout).foregroundStyle(.secondary).textSelection(.enabled)
                    } else if let saved {
                        TranscriptOutcome(outcome: saved.outcome, hasAnswer: !reply.final.isEmpty)
                    }
                }
            }
        }
    }

    private var message: String? {
        if session.exitStatus == 130 { return "Stopped." }
        if session.launchError != nil || (session.exitStatus ?? 0) != 0 {
            if let cause = session.failureCause {
                return "\(session.runID == nil ? "The message couldn’t start" : "The reply didn’t finish"): \(cause)"
            }
            if session.runID == nil {
                return "The message couldn’t start. Check Settings and try again."
            }
            return "The reply didn’t finish. Check Activity before continuing."
        }
        if saved == nil && session.answer.isEmpty { return "No answer was recorded." }
        return nil
    }
}
