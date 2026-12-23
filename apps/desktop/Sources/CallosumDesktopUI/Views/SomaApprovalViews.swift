import AppKit
import CallosumKit
import SwiftUI

struct SomaApprovalsSettings: View {
    let hosts: PersonalHostsModel
    @State private var issuer = ""
    @State private var browser = ""
    @State private var proxyMode = false
    @State private var enabling: Task<Void, Never>?
    @State private var failure: String?

    var body: some View {
        Section("Soma approvals") {
            if let reason = hosts.authority.unavailableReason {
                Text(reason).foregroundStyle(.secondary)
            } else if let settings = hosts.approvalSettings {
                LabeledContent("Enabled as", value: settings.user)
                LabeledContent(settings.proxyMode ? "Proxy HTTPS origin" : "Direct HTTPS listener", value: settings.issuer.absoluteString)
                LabeledContent("Browser listener", value: settings.browser.absoluteString)
            } else {
                TextField(proxyMode ? "Proxy HTTPS origin" : "Direct HTTPS listener", text: $issuer)
                TextField("Browser listener", text: $browser)
                Toggle("Use a TLS-terminating proxy", isOn: $proxyMode)
                    .disabled(enabling != nil)
                if let enabling {
                    HStack {
                        ProgressView().controlSize(.small)
                        Text("Waiting for Soma consent…")
                        Spacer()
                        Button("Cancel") { enabling.cancel() }
                    }
                } else {
                    Button("Enable approvals", action: enable).disabled(issuer.isEmpty || browser.isEmpty)
                }
                if let failure { Label(failure, systemImage: "exclamationmark.triangle") }
            }
        }
        .task { hosts.refreshApprovalSettings() }
        .onDisappear { enabling?.cancel() }
    }

    private func enable() {
        guard enabling == nil, let window = NSApp.keyWindow else { return }
        failure = nil
        let issuer = issuer, browser = browser, proxyMode = proxyMode
        enabling = Task {
            defer { enabling = nil; hosts.refreshApprovalSettings() }
            do { try await hosts.authority.enable(issuer: issuer, browser: browser, proxyMode: proxyMode, anchor: window) }
            catch is CancellationError { }
            catch { failure = error.localizedDescription }
        }
    }
}

struct HostSomaApprovalButton: View {
    let hosts: PersonalHostsModel
    let host: PersonalHost

    var body: some View {
        if hosts.canOfferApproval(for: host), host.soma.openSignIn == nil, host.soma.status?.state != .ready {
            Button("Use my Soma account") { Task { await hosts.offerApproval(for: host) } }
        }
    }
}

struct HostSomaApprovalPresentation: ViewModifier {
    let hosts: PersonalHostsModel

    func body(content: Content) -> some View {
        content
            .task { hosts.refreshApprovalSettings() }
            .sheet(item: Binding(get: { hosts.approval }, set: { if $0 == nil { hosts.closeApproval() } })) { flow in
                HostSomaApprovalSheet(flow: flow, close: hosts.closeApproval)
            }
    }
}

private struct HostSomaApprovalSheet: View {
    let flow: HostSomaApproval
    let close: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 16) {
            Text("Soma on \(flow.title)").font(.headline)
            switch flow.phase {
            case .choice:
                Text("Use your Soma account to grant this host inference access, or connect it later.")
                actions {
                    Button("Skip", role: .cancel) { flow.skip() }
                    Button("Use my Soma account") { Task { await flow.start() } }
                }
            case .confirm:
                if let grant = flow.enrollment {
                    Grid(alignment: .leading, horizontalSpacing: 16, verticalSpacing: 8) {
                        row("Issuer", flow.settings.issuer.absoluteString)
                        row("Account", flow.settings.user)
                        row("Host", "\(flow.title) (\(flow.address))")
                        row("Fingerprint", grant.thumbprint)
                        row("Access", "Inference only")
                        row("Approve by", grant.expiresAt.formatted())
                        row("Credential expires", grant.credentialExpiresAt == 0 ? "Never" : Date(timeIntervalSince1970: Double(grant.credentialExpiresAt)).formatted())
                    }
                }
                actions {
                    Button("Cancel", role: .cancel) { Task { await flow.cancel() } }
                    Button("Approve") { Task { await flow.approve() } }
                }
            case .starting, .approving, .cancelling:
                ProgressView("\(flow.phase == .starting ? "Checking the host…" : flow.phase == .approving ? "Approving…" : "Cancelling…")")
            case .waiting:
                ProgressView("Waiting for the host to connect…")
                actions { Button("Cancel", role: .cancel) { Task { await flow.cancel() } } }
            case .ordinary:
                Text("This host doesn’t support Soma approvals. Use Connect Soma to sign in separately.")
                actions { Button("Done", action: close) }
            case .failed(let reason):
                Label(reason, systemImage: "exclamationmark.triangle")
                actions { Button("Done", action: close) }
            case .connected:
                Text("Connected as \(flow.settings.user).")
                actions { Button("Done", action: close) }
            case .dismissed:
                EmptyView()
            }
        }
        .padding(24)
        .frame(width: 520, alignment: .leading)
        .fixedSize(horizontal: false, vertical: true)
        .interactiveDismissDisabled()
        .onChange(of: flow.phase) { _, phase in if phase == .dismissed { close() } }
    }

    private func row(_ title: String, _ value: String) -> some View {
        GridRow {
            Text(title).foregroundStyle(.secondary)
            Text(verbatim: value).textSelection(.enabled)
        }
    }

    private func actions(@ViewBuilder _ buttons: () -> some View) -> some View {
        HStack { Spacer(); buttons() }
    }
}
