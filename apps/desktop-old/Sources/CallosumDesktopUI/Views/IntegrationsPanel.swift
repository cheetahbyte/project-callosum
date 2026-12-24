import CallosumKit
import SwiftUI
import UniformTypeIdentifiers

/// The MCP servers of this Mac and of every paired host. Each registry belongs
/// to the runtime that starts its servers.
struct IntegrationsPanel: View {
    let model: AppModel

    var body: some View {
        Form {
            IntegrationServers(integrations: model.integrations, assistants: model.assistants.assistants.value ?? [], host: nil)
            ForEach(model.personalHosts.hosts) { host in
                IntegrationServers(integrations: host.integrations, assistants: host.assistants.value ?? [],
                                   host: model.personalHosts.title(of: host.address))
            }
        }
        .formStyle(.grouped)
        .scrollContentBackground(.hidden)
        .frame(maxWidth: 680)
    }
}

private struct IntegrationServers: View {
    let integrations: IntegrationsModel
    let assistants: [Assistant]
    /// What the user calls the personal host that owns the servers; nil for this Mac.
    let host: String?
    @State private var choosingDefinition = false
    @State private var pickerContext: IntegrationsSource?
    @State private var pickerError = false
    @State private var removal: IntegrationServer?

    var body: some View {
        let context = integrations.context
        Group {
            Section {
                Button("Add Server…", systemImage: "plus") {
                    pickerContext = context
                    choosingDefinition = true
                }
                .disabled(context == nil || integrations.isBusy)
                .accessibilityHint(host.map { "Adds a server on \($0)" } ?? "")
                // The dialogs hang on one control: a modifier of a group repeats for each section.
                .modifier(dialogs(context))
            } header: {
                Text(host.map { "MCP Servers on \($0)" } ?? "MCP Servers")
            } footer: {
                if let host {
                    Text("Choose a trusted JSON definition on this Mac. Its content is sent to \(host), where its program must be installed. Testing runs the program there with the host’s access.")
                } else {
                    Text("Choose a trusted JSON definition outside your workspace. Testing runs its program with your account’s access.")
                }
            }
            Section(host.map { "Registered on \($0)" } ?? "Registered Servers") {
                if context == nil {
                    Text("Choose a callosum executable in General Settings.").foregroundStyle(.secondary)
                } else {
                    switch integrations.servers {
                    case .idle, .loading:
                        ProgressView("Loading servers…").controlSize(.small)
                    case .failed(let message):
                        Label(message, systemImage: "exclamationmark.triangle")
                    case .loaded(let servers):
                        if servers.isEmpty {
                            Text("No servers registered.").foregroundStyle(.secondary)
                        }
                        ForEach(servers) { server in
                            serverRow(server)
                            if let result = integrations.testResult, result.server == server.name {
                                LabeledContent("Discovered Tools") {
                                    Text(verbatim: result.tools.isEmpty ? "No tools reported" : result.tools.joined(separator: "\n"))
                                        .textSelection(.enabled)
                                }
                            }
                        }
                    }
                    Button("Refresh", systemImage: "arrow.clockwise") { Task { await integrations.reload() } }
                        .disabled(integrations.isBusy)
                }
                if integrations.isBusy, integrations.servers.value != nil {
                    ProgressView("Working…").controlSize(.small)
                }
                if let error = integrations.actionError {
                    Label(error, systemImage: "exclamationmark.triangle").textSelection(.enabled)
                }
            }
        }
    }

    private func dialogs(_ context: IntegrationsSource?) -> some ViewModifier {
        IntegrationDialogs(integrations: integrations, context: context, host: host, choosingDefinition: $choosingDefinition,
                           pickerContext: pickerContext, pickerError: $pickerError, removal: $removal)
    }

    private func serverRow(_ server: IntegrationServer) -> some View {
        let context = integrations.context
        let names = server.assistantIDs.map { id in
            assistants.first { $0.id == id }?.name ?? id
        }
        return LabeledContent {
            Button("Test") {
                Task {
                    guard integrations.context == context else { return }
                    await integrations.test(server.name)
                }
            }
            .accessibilityLabel("Test \(server.name)")
            .help(host.map { "Discover tools by starting this server on \($0)." } ?? "Discover tools by starting this server.")
            Button("Remove…") { removal = server }
                .accessibilityLabel("Remove \(server.name)")
        } label: {
            Text(verbatim: server.name)
            Text(verbatim: names.isEmpty ? "No assistants assigned" : names.joined(separator: ", "))
        }
        .disabled(integrations.isBusy)
    }
}

private struct IntegrationDialogs: ViewModifier {
    let integrations: IntegrationsModel
    let context: IntegrationsSource?
    let host: String?
    @Binding var choosingDefinition: Bool
    let pickerContext: IntegrationsSource?
    @Binding var pickerError: Bool
    @Binding var removal: IntegrationServer?

    func body(content: Content) -> some View {
        content
            .task(id: context) { await integrations.reload() }
            .fileImporter(isPresented: $choosingDefinition, allowedContentTypes: [.json]) { result in
                switch result {
                case .success(let file):
                    let pickedIn = pickerContext
                    Task {
                        guard integrations.context == pickedIn else { return }
                        await integrations.add(file)
                    }
                case .failure: pickerError = true
                }
            }
            .alert("Could Not Choose Definition", isPresented: $pickerError) {
                Button("OK", role: .cancel) {}
            }
            .alert("Remove \(removal?.name ?? "server")\(host.map { " from \($0)" } ?? "")?", isPresented: Binding(
                get: { removal != nil }, set: { if !$0 { removal = nil } }
            ), presenting: removal) { server in
                Button("Remove", role: .destructive) {
                    Task {
                        guard integrations.context == context else { return }
                        await integrations.remove(server.name)
                    }
                }
                Button("Cancel", role: .cancel) {}
            } message: { _ in
                Text("This removes the registration and all its assistant assignments. It does not delete the file.")
            }
            .onChange(of: context) { removal = nil }
    }
}
