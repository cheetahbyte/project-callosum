import CallosumKit
import SwiftUI

/// The hosted turn, optionally paired with its saved history. Leaving the view
/// stops neither the run nor its host.
struct HostedRunPanel: View {
    let model: AppModel
    let run: HostedRun
    let saved: Turn?

    /// Saved steering has no message ID. Match one occurrence of each accepted
    /// live message against history, leaving unconfirmed sends visible for retry.
    private var liveSteering: [HostedRun.SteeringMessage] {
        var recorded = Dictionary(grouping: saved?.steering ?? [], by: \.content).mapValues(\.count)
        return run.steering.filter { message in
            guard case .accepted = message.state, recorded[message.text, default: 0] > 0 else { return true }
            recorded[message.text, default: 0] -= 1
            return false
        }
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            if let text = saved?.prompt ?? run.text {
                UserBubble(text: text, attachments: SentAttachment.of(saved: saved, sending: run.attachments))
            }
            ForEach(Array((saved?.steering ?? []).enumerated()), id: \.offset) { _, message in
                SavedSteeringBubble(message: message)
            }
            ForEach(liveSteering) { message in
                steeringBubble(message)
            }
            ForEach(Array(run.diagnostics.compactMap(Self.diagnosticMessage).enumerated()), id: \.offset) { _, message in
                Text(verbatim: message).font(.callout).foregroundStyle(.secondary).textSelection(.enabled)
            }
            if run.isActive {
                activeStatus
            } else {
                let reply = TranscriptAnswer(saved: saved, text: run.answer, ends: run.result?.commentaryEnds,
                                             tools: run.work.tools, elapsedMS: run.result?.elapsedMS)
                TranscriptReply(reply: reply, model: model, runID: run.runID,
                                dismiss: canDismissFromMenu ? { model.dismissHostedRun(run.id) } : nil,
                                work: run.work) {
                    status(hasAnswer: !reply.final.isEmpty)
                }
            }
            if run.stopError != nil && run.canStop {
                Text("Couldn’t stop the reply. Try the stop button again.")
                    .font(.callout).foregroundStyle(.secondary)
            }
        }
    }

    private static func diagnosticMessage(_ notice: HostedDiagnostic) -> String? {
        if let message = notice.message, !message.isEmpty { return message }
        switch notice.kind {
        case "unknown_effect", "unconfirmed":
            let operation = notice.operationID.map { " (\($0))" } ?? ""
            return "The \(notice.tool ?? "tool") operation\(operation) may have taken effect. Verify before retrying."
        case "recovery_failed":
            return notice.reason.map { "Couldn’t recover earlier work: \($0)" } ?? "Couldn’t recover earlier work."
        case "guidance" where notice.loaded != true && notice.reason != "absent":
            return notice.reason.map { "Couldn’t load project guidance: \($0)" }
        default:
            return nil
        }
    }

    private var canDismissFromMenu: Bool {
        if case .uncertain = run.phase { return false } // Dismiss is next to Send Again.
        return run.phase != .sending && !run.isActive
    }

    private func steeringBubble(_ message: HostedRun.SteeringMessage) -> some View {
        VStack(alignment: .trailing, spacing: 5) {
            UserBubble(text: message.text, label: Self.steeringLabel(message.state))
            switch message.state {
            case .uncertain:
                Button("Send Again") { model.retrySteering(run.id, message: message.id) }
                    .buttonStyle(.link)
                    .font(.caption)
                    .help("Retries the same steering message without applying it twice.")
            case .refused, .sending, .accepted:
                EmptyView()
            }
        }
    }

    @ViewBuilder private func status(hasAnswer: Bool) -> some View {
        switch run.phase {
        case .sending:
            TranscriptWorking(title: "Sending…")
        case .uncertain:
            VStack(alignment: .leading, spacing: 6) {
                Text("Delivery is unconfirmed. The reply may already be running.")
                    .foregroundStyle(.secondary)
                HStack {
                    Button("Send Again") { model.retryHostedStart(run.id) }
                        .help("Retries the same message without starting a second reply.")
                    Button("Dismiss") { model.dismissHostedRun(run.id) }
                        .help("Clears this notice without stopping any reply that started.")
                }
                .controlSize(.small)
            }
        case .refused(let code, let message):
            Text(code == .conversationBusy
                 ? "This conversation is already working. Use the composer to steer the active reply."
                 : "The message couldn’t start: \(message)")
                .font(.callout)
                .foregroundStyle(.secondary)
        case .accepted:
            if let failure = run.result?.failure {
                Text("The reply failed: \(failure.message)")
                    .font(.callout).foregroundStyle(.secondary).textSelection(.enabled)
            } else if let outcome = saved?.outcome ?? run.result?.outcome {
                TranscriptOutcome(outcome: outcome, hasAnswer: hasAnswer)
            }
        }
    }

    @ViewBuilder private var activeStatus: some View {
        switch run.connection {
        case .reconnecting:
            TranscriptWorking(title: "Reconnecting…")
        case .lost:
            HStack(spacing: 8) {
                Text("Live updates disconnected.")
                if !run.notOwned {
                    Button("Reconnect") { model.reconnectHostedRun(run.id) }.buttonStyle(.link)
                }
            }
            .font(.callout)
            .foregroundStyle(.secondary)
        case .idle, .following:
            LiveReplyWork(work: run.work, answer: run.answer, stopping: run.stopRequested || run.status == .stopping)
        }
    }

    private static func steeringLabel(_ state: HostedRun.SteeringMessage.State) -> String {
        switch state {
        case .sending: "Steering · Sending…"
        case .accepted: "Steering · Sent"
        case .refused: "Steering · Not sent"
        case .uncertain: "Steering · Unconfirmed"
        }
    }
}
