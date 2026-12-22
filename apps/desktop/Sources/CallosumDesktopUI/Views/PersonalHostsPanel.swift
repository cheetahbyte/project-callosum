import SwiftUI

/// Pairs this Mac with personal hosts and forgets them.
struct PersonalHostsPanel: View {
    let hosts: PersonalHostsModel
    @State private var invitation = ""
    @State private var removal: PersonalHost?

    var body: some View {
        Form {
            Section {
                SecureField("Invitation", text: $invitation, prompt: Text("Paste the invitation"))
                    .onSubmit(pair)
                    .disabled(hosts.isPairing)
                Button("Pair This Mac", action: pair)
                    .disabled(hosts.isPairing || isBlank)
                if hosts.isPairing { ProgressView("Pairing…").controlSize(.small) }
                if let error = hosts.pairingError {
                    Label(error, systemImage: "exclamationmark.triangle").textSelection(.enabled)
                }
            } header: {
                Text("Pair a Host")
            } footer: {
                Text("Use an invitation only from someone you trust. It works once. The credential is kept in your Keychain. Pairing gives the host no access to this Mac.")
                    .foregroundStyle(.secondary)
            }
            Section("Paired Hosts") {
                if hosts.hosts.isEmpty { Text("No hosts paired.").foregroundStyle(.secondary) }
                if let error = hosts.storeError {
                    Label(error, systemImage: "exclamationmark.triangle").textSelection(.enabled)
                }
                Button("Refresh", systemImage: "arrow.clockwise") {
                    hosts.reload()
                    for host in hosts.hosts { host.soma.reload() }
                }
            }
            ForEach(hosts.hosts) { host in
                Section {
                    LabeledContent {
                        Button("Remove…") { removal = host }
                            .accessibilityLabel("Remove \(host.address)")
                    } label: {
                        Text(verbatim: host.address)
                        Text(status(of: host)).textSelection(.enabled)
                    }
                    HostSomaRows(soma: host.soma, address: host.address)
                }
            }
        }
        .formStyle(.grouped)
        .scrollContentBackground(.hidden)
        .frame(maxWidth: 680)
        .task(id: hosts.hosts.map(\.address)) { for host in hosts.hosts { host.soma.reload() } }
        .alert("Remove \(removal?.address ?? "host")?", isPresented: Binding(
            get: { removal != nil }, set: { if !$0 { removal = nil } }
        ), presenting: removal) { host in
            Button("Remove", role: .destructive) { Task { await hosts.remove(host.address) } }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("This deletes the credential from your Keychain. Work and chats stay on the host. To end this Mac’s access, also revoke it there.")
        }
    }

    private var isBlank: Bool { invitation.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }

    private func pair() {
        guard !isBlank else { return }
        Task { if await hosts.pair(invitation) { invitation = "" } }
    }

    private func status(of host: PersonalHost) -> String {
        if let failure = host.failure { return failure }
        return switch host.assistants {
        case .idle, .loading: "Connecting…"
        case .failed(let reason): reason
        case .loaded(let assistants): assistants.isEmpty ? "Connected, no assistants" : assistants.map(\.name).joined(separator: ", ")
        }
    }
}
