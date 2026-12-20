import CallosumKit
import SwiftUI

/// A run in the checkout's host: the message, steering, the streaming
/// answer, and controls that act on the run only when asked. Leaving this
/// view, closing the window or quitting the app does not stop the run.
struct HostedRunPanel: View {
    let model: AppModel
    let run: HostedRun

    /// Whether to show `run` below a conversation's saved turns: not once it
    /// ended and its turn is listed.
    static func shows(_ run: HostedRun, after turns: [Turn]) -> Bool {
        !(run.hasEnded && turns.contains { $0.runID == run.runID })
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if let text = run.text { UserBubble(text: text) }
            ForEach(run.steering) { message in
                VStack(alignment: .trailing, spacing: 3) {
                    UserBubble(text: message.text, label: "Steering \u{00B7} \(Self.label(message.state))")
                    if case .uncertain(let reason) = message.state {
                        HStack(spacing: 6) {
                            Text(reason).lineLimit(2)
                            Button("Send Again") { model.retrySteering(run.id, message: message.id) }
                                .buttonStyle(.link)
                                .help("Resends with the same request ID, so the host applies it at most once.")
                        }
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .frame(maxWidth: .infinity, alignment: .trailing)
                    }
                }
            }
            VStack(alignment: .leading, spacing: 6) {
                phase
                if !run.answer.isEmpty {
                    Text(run.answer).textSelection(.enabled).frame(maxWidth: .infinity, alignment: .leading)
                } else if run.isActive {
                    ProgressView().controlSize(.small)
                }
                footer
                if let failure = run.result?.failure {
                    Label(failure.message, systemImage: "xmark.octagon").foregroundStyle(.red).textSelection(.enabled)
                }
                if let error = run.stopError {
                    Label(error, systemImage: "exclamationmark.triangle").font(.caption).foregroundStyle(.secondary)
                }
                if !run.tools.isEmpty {
                    DisclosureGroup("Tools") {
                        VStack(alignment: .leading, spacing: 3) {
                            ForEach(run.tools, id: \.operationID) { tool in
                                Text([tool.name, tool.phase, tool.outcome, tool.changedPath].compactMap { $0 }.joined(separator: " \u{00B7} "))
                                    .font(.caption.monospaced())
                                    .foregroundStyle(.secondary)
                                    .textSelection(.enabled)
                            }
                        }
                        .padding(.top, 4)
                    }
                    .font(.callout)
                }
            }
        }
    }

    @ViewBuilder private var phase: some View {
        switch run.phase {
        case .sending:
            Label("Sending to the checkout's host\u{2026}", systemImage: "paperplane").font(.caption).foregroundStyle(.secondary)
        case .uncertain(let reason):
            VStack(alignment: .leading, spacing: 4) {
                Label("The host did not confirm this message. It may be running.", systemImage: "questionmark.diamond")
                    .foregroundStyle(.purple)
                Text(reason).font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
                HStack {
                    Button("Send Again") { model.retryHostedStart(run.id) }
                        .help("Resends with the same request ID: if the first send arrived, the host reports that run and starts nothing.")
                    Button("Dismiss") { model.dismissHostedRun(run.id) }
                }
                .controlSize(.small)
            }
        case .refused(let code, let message):
            VStack(alignment: .leading, spacing: 4) {
                Label(message, systemImage: "xmark.octagon").foregroundStyle(.red).textSelection(.enabled)
                Text(code == .conversationBusy
                     ? "This conversation has an active run. Your text is back in the composer and steers that run."
                     : "Nothing ran. Your text is back in the composer.")
                    .font(.caption).foregroundStyle(.secondary)
            }
        case .accepted:
            EmptyView()
        }
    }

    private var footer: some View {
        HStack(spacing: 8) {
            if let id = run.runID {
                Button(id) { model.openRun(id) }
                    .buttonStyle(.link)
                    .font(.caption.monospaced())
                    .help("Open this run")
            }
            if run.phase == .accepted { Badge(text: "hosted") }
            if let state = run.state, run.isActive { Badge(text: state) }
            if let outcome = run.result?.outcome, outcome != "completed" { Badge(text: outcome) }
            connection
            Spacer()
            if run.canStop {
                Button(run.stopRequested ? "Stopping\u{2026}" : "Stop") { model.stopHostedRun(run.id) }
                    .controlSize(.small)
                    .disabled(run.stopRequested)
                    .help("Ask the host to stop this run")
            } else if run.phase != .sending, !run.isActive {
                Button { model.dismissHostedRun(run.id) } label: { Image(systemName: "xmark") }
                    .buttonStyle(.borderless)
                    .controlSize(.small)
                    .accessibilityLabel("Dismiss")
                    .help("Dismiss")
            }
        }
    }

    @ViewBuilder private var connection: some View {
        switch run.connection {
        case .reconnecting(let attempt):
            Text("Reconnecting (\(attempt))\u{2026}").font(.caption).foregroundStyle(.secondary)
        case .lost(let reason):
            HStack(spacing: 4) {
                Image(systemName: "bolt.horizontal").accessibilityHidden(true)
                Text("Not following").help(reason)
                if run.isActive && !run.notOwned {
                    Button("Reconnect") { model.reconnectHostedRun(run.id) }.buttonStyle(.link)
                }
            }
            .font(.caption)
            .foregroundStyle(.secondary)
        case .idle, .following:
            EmptyView()
        }
    }

    private static func label(_ state: HostedRun.SteeringMessage.State) -> String {
        switch state {
        case .sending: "sending"
        case .accepted: "sent"
        case .refused(let reason): "refused: \(reason)"
        case .uncertain: "unconfirmed"
        }
    }
}

/// The composer's trailing controls while its hosted run is active: send
/// the text as steering, and stop the run.
struct HostedComposerControls: View {
    let model: AppModel
    let run: HostedRun

    var body: some View {
        HStack(spacing: 6) {
            if run.canStop {
                Button { model.stopHostedRun(run.id) } label: {
                    Image(systemName: "stop.fill").frame(width: 18, height: 18)
                }
                .buttonStyle(.bordered)
                .buttonBorderShape(.circle)
                .disabled(run.stopRequested)
                .accessibilityLabel(run.stopRequested ? "Stopping" : "Stop")
                .help(run.stopRequested ? "Stopping\u{2026}" : "Ask the host to stop the run")
            }
            Button { model.steerFromComposer() } label: {
                Image(systemName: "arrow.turn.down.right").fontWeight(.semibold).frame(width: 18, height: 18)
            }
            .buttonStyle(.borderedProminent)
            .buttonBorderShape(.circle)
            .keyboardShortcut(.return, modifiers: .command)
            .disabled(!model.composerSteersHostedRun || model.draft.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty)
            .accessibilityLabel("Steer")
            .help("Send as steering to the running agent (\u{2318}\u{21A9})")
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
                Label("Checking host\u{2026}", systemImage: "antenna.radiowaves.left.and.right")
            case .available where model.hostListFailure != nil:
                Label("Hosted, runs not listed", systemImage: "exclamationmark.triangle")
            case .available:
                Label("Hosted", systemImage: "server.rack")
            case .unavailable, .failed, .unknown:
                Label("Local", systemImage: "laptopcomputer")
            }
        }
        .labelStyle(.titleAndIcon)
        .disabled(model.selectedCheckout == nil)
        .help(help)
    }

    private var help: String {
        switch model.hostAvailability {
        case .available(let host) where model.hostListFailure != nil:
            "Work runs in this checkout's host (process \(host.pid)), but its active runs could not be listed, so runs started earlier are not followed: \(model.hostListFailure ?? "") Click to check again."
        case .available(let host):
            "Work runs in this checkout's host (process \(host.pid)) and continues if you close the window or quit the app. Click to check again."
        case .unavailable(let message):
            "\(message) Work runs as a child of this app and stops when you quit it. Start `callosum host serve` in the checkout for hosted work, then click to check again."
        case .failed(let message):
            "Could not reach a host: \(message) Work runs as a child of this app. Click to check again."
        case .checking:
            "Checking for this checkout's host."
        case .unknown:
            "Work runs as a child of this app."
        }
    }
}

/// The confirmation's statement of where the message runs and how long.
struct RunModeNote: View {
    let mode: RunMode

    var body: some View {
        Label(text, systemImage: mode == .hosted ? "server.rack" : "laptopcomputer")
            .font(.callout)
            .foregroundStyle(.secondary)
            .fixedSize(horizontal: false, vertical: true)
    }

    private var text: String {
        switch mode {
        case .hosted:
            "Runs in this checkout's host. It keeps running if you close the window or quit the app; stop it explicitly."
        case .local:
            "Runs locally as a child of this app: no host serves this checkout. Quitting the app stops it."
        }
    }
}
