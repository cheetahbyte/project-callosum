import CallosumKit
import SwiftUI
import UniformTypeIdentifiers

struct IntegrationsPanel: View {
    let model: AppModel
    private var integrations: IntegrationsModel { model.integrations }
    @State private var choosingDefinition = false
    @State private var pickerContext: AssistantsContext?
    @State private var pickerError = false
    @State private var removal: IntegrationServer?

    var body: some View {
        let context = integrations.context
        Form {
            Section {
                Button("Add Server…", systemImage: "plus") {
                    pickerContext = context
                    choosingDefinition = true
                }
                .disabled(context == nil || integrations.isBusy)
            } header: {
                Text("MCP Servers")
            } footer: {
                Text("Choose a trusted JSON definition outside your workspace. Testing runs its program with your account’s access.")
            }
            Section("Registered Servers") {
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
        .formStyle(.grouped)
        .scrollContentBackground(.hidden)
        .frame(maxWidth: 680)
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
        .alert("Remove \(removal?.name ?? "server")?", isPresented: Binding(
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

    private func serverRow(_ server: IntegrationServer) -> some View {
        let context = integrations.context
        let names = server.assistantIDs.map { id in
            model.assistants.assistants.value?.first { $0.id == id }?.name ?? id
        }
        return LabeledContent {
            Button("Test") {
                Task {
                    guard integrations.context == context else { return }
                    await integrations.test(server.name)
                }
            }
            .accessibilityLabel("Test \(server.name)")
            .help("Discover tools by starting this server.")
            Button("Remove…") { removal = server }
                .accessibilityLabel("Remove \(server.name)")
        } label: {
            Text(verbatim: server.name)
            Text(verbatim: names.isEmpty ? "No assistants assigned" : names.joined(separator: ", "))
        }
        .disabled(integrations.isBusy)
    }
}
