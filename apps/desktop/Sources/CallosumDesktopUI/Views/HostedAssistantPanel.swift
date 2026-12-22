import CallosumKit
import SwiftUI

/// Settings of one assistant of a personal host, laid out like those of an
/// assistant of this Mac. Opening it only reads from the host.
struct HostedAssistantPanel: View {
    let model: AppModel
    let address: String
    let id: String

    var body: some View {
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                if let host = model.personalHosts.host(address) {
                    if let editor = host.editor(for: id) {
                        HostedAssistantSettings(model: model, host: host, editor: editor).id(ObjectIdentifier(editor))
                    } else {
                        unlisted(host)
                    }
                } else {
                    ContentUnavailableView("Host Not Paired", systemImage: "server.rack",
                                           description: Text("This Mac is no longer paired with \(address)."))
                }
            }
            .frame(maxWidth: 820, alignment: .leading)
            .padding(32)
            .frame(maxWidth: .infinity)
        }
    }

    @ViewBuilder private func unlisted(_ host: PersonalHost) -> some View {
        switch host.assistants {
        case .idle, .loading: LoadingView(title: "Loading assistants…")
        case .failed(let message):
            FailureView(title: "Could Not Reach \(address)", message: message) { host.reload(executable: model.callosum) }
        case .loaded:
            ContentUnavailableView("Assistant Unavailable", systemImage: "archivebox",
                                   description: Text("It was archived or is no longer on \(address)."))
        }
    }
}

private struct HostedAssistantSettings: View {
    let model: AppModel
    let host: PersonalHost
    @Bindable var editor: HostedAssistantEditor
    @State private var confirmsRemoval = false

    var body: some View {
        Group {
            switch editor.detail {
            case .idle, .loading: LoadingView(title: "Loading…")
            case .failed(let message):
                FailureView(title: "Could Not Load Assistant", message: message) { refresh() }
            case .loaded(let detail): settings(detail)
            }
        }
        .task {
            async let detail: Void = editor.reload().value
            async let servers: Void = host.integrations.reload()
            async let soma: Void = host.soma.reload().value
            _ = await (detail, servers, soma)
        }
    }

    private func refresh() {
        editor.reload()
        Task { await editor.profile.refresh() }
        Task { await host.integrations.reload() }
        host.soma.reload()
    }

    @ViewBuilder private func settings(_ detail: AssistantDetail) -> some View {
        // The listing also follows a look applied in the chat.
        let assistant = host.assistants.value?.first { $0.id == editor.id } ?? detail.assistant
        HStack(spacing: 14) {
            AssistantAvatarView(avatar: assistant.avatar).frame(width: 56, height: 56)
            VStack(alignment: .leading, spacing: 3) {
                Text(assistant.name).font(.title.bold()).accessibilityAddTraits(.isHeader)
                Text("On \(editor.host) · Created \(assistant.created.formatted(date: .abbreviated, time: .omitted))")
                    .foregroundStyle(.secondary).textSelection(.enabled)
            }
            Spacer()
            if editor.isChanging { ProgressView().controlSize(.small) }
            Button("Refresh", systemImage: "arrow.clockwise", action: refresh)
                .labelStyle(.iconOnly).help("Read these settings from \(editor.host) again")
            Button("Remove Assistant…", role: .destructive) { confirmsRemoval = true }
                .disabled(!editor.canRemove)
        }
        .alert("Remove \(assistant.name) from \(editor.host)?", isPresented: $confirmsRemoval) {
            Button("Remove Assistant", role: .destructive) { Task { await model.removeHostedAssistant(editor) } }
            Button("Cancel", role: .cancel) {}
        } message: {
            Text("This archives the assistant on the host. Saved history and memory are kept there, and the name can’t be reused.")
        }
        if let failure = editor.readFailure {
            Label("Showing the last settings read. \(failure)", systemImage: "exclamationmark.triangle").textSelection(.enabled)
        }
        if let error = editor.actionError {
            Label(error, systemImage: "exclamationmark.triangle").textSelection(.enabled)
        }
        Divider()
        defaultModel
        Divider()
        AssistantProfileSection(editor: editor.profile)
        Divider()
        AssistantProjects(projects: detail.projects, all: editor.allProjects, unassigned: editor.unassignedProjects,
                          canChange: editor.canChange) { project in
            Task { await editor.setProject(project.id, assigned: true) }
        } remove: { project in
            Task { await editor.setProject(project.id, assigned: false) }
        }
        Divider()
        AssistantIntegrations(integrations: host.integrations, assistantID: editor.id) { server, assigned in
            await host.integrations.setAssignment(server, assigned: assigned, assistantID: editor.id)
        } manage: { model.settingsPage = .integrations }
        Divider()
        memory(detail.memory)
        Divider()
        responsibilities(detail.responsibilities)
    }

    /// The host has one default for all its assistants; a chat can choose another model per message.
    private var defaultModel: some View {
        let soma = host.soma
        let names = [soma.status?.upstream, soma.status?.model].compactMap { $0 }.filter { !$0.isEmpty }
        return HStack {
            VStack(alignment: .leading, spacing: 4) {
                Text("Default Model").font(.headline)
                Text(names.isEmpty ? soma.summary : names.joined(separator: "/")).foregroundStyle(.secondary)
                Text("Shared by every assistant on \(editor.host).").font(.caption).foregroundStyle(.secondary)
                if let failure = soma.failure {
                    Label(failure, systemImage: "exclamationmark.triangle").textSelection(.enabled)
                }
            }
            Spacer()
            if soma.canChooseModel {
                TurnModelPicker(choice: Binding {
                    TurnModelChoice(upstream: soma.status?.upstream ?? "", model: soma.status?.model ?? "")
                } set: { choice in
                    Task { await soma.choose(choice) }
                }, isNew: true, discover: { try await soma.models() }, hostDefault: true, source: editor.host)
            }
        }
    }

    private func memory(_ memory: AssistantMemory) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Memory").font(.headline).accessibilityAddTraits(.isHeader)
            MemoryText(memory: memory, isOnThisMac: false)
            HStack {
                TextField("Remember something across projects", text: $editor.memoryDraft, axis: .vertical)
                    .lineLimit(1...4)
                Button("Remember") { Task { await editor.remember() } }.disabled(!editor.canRemember)
            }
        }
    }

    private func responsibilities(_ items: [Responsibility]) -> some View {
        VStack(alignment: .leading, spacing: 12) {
            Text("Responsibilities").font(.headline).accessibilityAddTraits(.isHeader)
            ForEach(items) { item in
                VStack(alignment: .leading, spacing: 6) {
                    HStack {
                        Text(item.objective).textSelection(.enabled)
                        Spacer()
                        Badge(text: item.isActive ? "active" : "ended")
                        if item.isActive {
                            Button("End") { Task { await editor.end(item) } }
                                .disabled(!editor.canChange)
                                .accessibilityLabel("End \(item.objective)")
                                .help("Accept no new work for this responsibility")
                        }
                    }
                    Text(verbatim: item.workspace).font(.caption.monospaced()).foregroundStyle(.secondary).textSelection(.enabled)
                    ForEach(item.work) { work in
                        HStack(spacing: 6) {
                            Image(systemName: "bolt").foregroundStyle(.secondary)
                            Text(work.triggered.formatted(date: .abbreviated, time: .shortened))
                            Badge(text: work.live ? "live" : work.outcome == "not_accepted" ? "not accepted" : work.outcome)
                        }
                        .font(.caption)
                    }
                }
            }
            HStack {
                TextField("Objective in the workspace of \(editor.host)", text: $editor.objective, axis: .vertical)
                    .lineLimit(1...4)
                Button("Assign") { Task { await editor.assign() } }.disabled(!editor.canAssign)
            }
            Text("The host works in its own workspace, never in a checkout of this Mac. Assigning doesn’t start work.")
                .font(.caption).foregroundStyle(.secondary)
        }
    }
}
