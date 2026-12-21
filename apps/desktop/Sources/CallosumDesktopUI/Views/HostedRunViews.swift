import CallosumKit
import SwiftUI

/// The hosted turn, optionally paired with its saved history. Leaving the view
/// stops neither the run nor its host.
struct HostedRunPanel: View {
    let model: AppModel
    let run: HostedRun
    let saved: Turn?

    private var answer: String {
        if let saved, !saved.answer.isEmpty, run.hasEnded || run.answer.isEmpty { return saved.answer }
        return run.answer
    }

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
            if let text = saved?.prompt ?? run.text { UserBubble(text: text) }
            ForEach(Array((saved?.steering ?? []).enumerated()), id: \.offset) { _, message in
                SavedSteeringBubble(message: message)
            }
            ForEach(liveSteering) { message in
                steeringBubble(message)
            }
            TranscriptReply(text: answer, model: model, runID: run.runID,
                            dismiss: canDismissFromMenu ? { model.dismissHostedRun(run.id) } : nil) {
                status
                if let error = run.stopError {
                    if run.canStop {
                        Text("Couldn’t stop the reply. Try the stop button again.")
                            .font(.callout)
                            .foregroundStyle(.secondary)
                    }
                    TranscriptDetails(title: "Stop Error Details") { Text(error) }
                }
                if !run.tools.isEmpty || run.result?.failure != nil {
                    TranscriptDetails(title: "Run Progress and Details") {
                        VStack(alignment: .leading, spacing: 4) {
                            if let failure = run.result?.failure { Text(failure.message) }
                            ForEach(run.tools, id: \.operationID) { tool in
                                Text([tool.name, tool.phase, tool.outcome, tool.changedPath]
                                    .compactMap { $0 }.joined(separator: " · "))
                            }
                        }
                    }
                }
            }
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
            case .uncertain(let reason):
                Button("Send Again") { model.retrySteering(run.id, message: message.id) }
                    .buttonStyle(.link)
                    .font(.caption)
                    .help("Retries the same steering message without applying it twice.")
                TranscriptDetails { Text(reason) }
            case .refused(let reason):
                TranscriptDetails { Text(reason) }
            case .sending, .accepted:
                EmptyView()
            }
        }
    }

    @ViewBuilder private var status: some View {
        switch run.phase {
        case .sending:
            TranscriptWorking(title: "Sending…")
        case .uncertain(let reason):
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
                TranscriptDetails { Text(reason) }
            }
        case .refused(let code, let message):
            Text(code == .conversationBusy
                 ? "This conversation is already working. Use the composer to steer the active reply."
                 : "The message couldn’t start. Check the details, then try sending it again.")
                .font(.callout)
                .foregroundStyle(.secondary)
            TranscriptDetails { Text(message) }
        case .accepted:
            if run.isActive {
                activeStatus
            } else if let outcome = saved?.outcome ?? run.result?.outcome {
                TranscriptOutcome(outcome: outcome, hasAnswer: !answer.isEmpty)
            }
        }
    }

    @ViewBuilder private var activeStatus: some View {
        switch run.connection {
        case .reconnecting:
            TranscriptWorking(title: "Reconnecting…")
        case .lost(let reason):
            HStack(spacing: 8) {
                Text("Live updates disconnected.")
                if !run.notOwned {
                    Button("Reconnect") { model.reconnectHostedRun(run.id) }.buttonStyle(.link)
                }
            }
            .font(.callout)
            .foregroundStyle(.secondary)
            TranscriptDetails { Text(reason) }
        case .idle, .following:
            TranscriptWorking(title: run.stopRequested || run.status == .stopping ? "Stopping…" : "Working…")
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

/// Where new work in the selected checkout runs. Clicking checks again.
struct HostStatusLabel: View {
    let model: AppModel

    var body: some View {
        Button { model.refreshHost() } label: {
            switch model.hostAvailability {
            case .checking:
                Label("Checking host", systemImage: "antenna.radiowaves.left.and.right")
            case .available where model.hostListFailure != nil:
                Label("Host run list unavailable", systemImage: "exclamationmark.triangle")
            case .available:
                Label("Hosted", systemImage: "server.rack")
            case .unavailable, .failed, .unknown:
                Label("Local", systemImage: "laptopcomputer")
            }
        }
        .labelStyle(.iconOnly)
        .disabled(model.selectedCheckout == nil)
        .help(help)
    }

    private var help: String {
        switch model.hostAvailability {
        case .available where model.hostListFailure != nil:
            "New replies are hosted, but active replies could not be listed. Click to check again."
        case .available:
            "Hosted replies continue after you close the app. Click to check again."
        case .checking:
            "Checking for a host…"
        case .unavailable, .failed, .unknown:
            "Local replies stop when you quit the app. Click to check for a host."
        }
    }
}
