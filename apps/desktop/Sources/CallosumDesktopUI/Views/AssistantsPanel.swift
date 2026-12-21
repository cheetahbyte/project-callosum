import CallosumKit
import SwiftUI

/// Persistent assistants of the selected checkout: list and create them,
/// read their memory and responsibilities, assign one and trigger it. Opening
/// it only reads; work starts only from the confirmation sheet.
struct AssistantsPanel: View {
    let model: AppModel
    private var assistants: AssistantsModel { model.assistants }

    @State private var removal: Assistant?

    var body: some View {
        @Bindable var assistants = model.assistants
        ScrollView {
            VStack(alignment: .leading, spacing: 20) {
                switch assistants.assistants {
                case .idle where !assistants.canLoad:
                    ContentUnavailableView {
                        Label("Callosum Unavailable", systemImage: "terminal")
                    } actions: {
                        Button("Open General Settings") { model.settingsPage = .general }
                    }
                case .idle, .loading:
                    LoadingView(title: "Loading assistants…")
                case .failed(let message):
                    FailureView(title: "Could Not Load Assistants", message: message) { assistants.reload() }
                case .loaded:
                    if assistants.selected == nil {
                        Label("New Assistant", systemImage: "person.crop.circle.badge.plus")
                            .font(.title2.bold()).accessibilityAddTraits(.isHeader)
                        HStack {
                            TextField("Assistant name", text: $assistants.newName)
                                .onSubmit { assistants.create() }
                            Button("Create Assistant") { assistants.create() }
                                .buttonStyle(.borderedProminent)
                                .disabled(!assistants.canCreate)
                        }
                    } else {
                        detail
                    }
                }
                if model.isOpeningAssistantResult {
                    ProgressView("Opening saved conversation…").controlSize(.small)
                }
                if let error = assistants.actionError ?? model.assistantResultError {
                    Label(error, systemImage: "exclamationmark.triangle").textSelection(.enabled)
                }
            }
            .frame(maxWidth: 820, alignment: .leading)
            .padding(32)
            .frame(maxWidth: .infinity)
        }
        .id(assistants.selected)
        .alert("Remove \(removal?.name ?? "assistant")?", isPresented: Binding(
            get: { removal != nil }, set: { if !$0 { removal = nil } }
        ), presenting: removal) { assistant in
            Button("Remove Assistant", role: .destructive) {
                guard assistants.detail.value?.assistant.id == assistant.id else { return }
                Task { await assistants.remove(assistant.name).value }
            }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("This archives the assistant. Saved history and memory are kept, and the name can’t be reused.")
        }
        .onDisappear { model.cancelAssistantResultOpen() }
        .onChange(of: assistants.selected) { model.cancelAssistantResultOpen() }
        .task(id: model.integrations.context) { await model.integrations.reload() }
        .sheet(item: $assistants.confirmation) { _ in
            ConfirmTriggerSheet(assistants: assistants)
        }
    }

    @ViewBuilder private var detail: some View {
        switch assistants.detail {
        case .idle:
            ContentUnavailableView("Choose an Assistant", systemImage: "person.crop.circle",
                                   description: Text("Its memory and responsibilities appear here. Nothing runs until you trigger a responsibility."))
        case .loading:
            LoadingView(title: "Loading\u{2026}")
        case .failed(let message):
            FailureView(title: "Could Not Load Assistant", message: message) { assistants.reload() }
        case .loaded(let value):
            @Bindable var assistants = model.assistants
            let choice = model.assistantModelChoice(value.assistant.id)
            let target = [choice.upstream, choice.model].filter { !$0.isEmpty }.joined(separator: "/")
            HStack(spacing: 14) {
                AssistantAvatarView(avatar: value.assistant.avatar).frame(width: 56, height: 56)
                VStack(alignment: .leading, spacing: 3) {
                    Text(value.assistant.name).font(.title.bold()).accessibilityAddTraits(.isHeader)
                    Text("Created \(value.assistant.created.formatted(date: .abbreviated, time: .omitted))")
                        .foregroundStyle(.secondary)
                }
                Spacer()
                Button("Remove Assistant…", role: .destructive) { removal = value.assistant }
                    .disabled(!assistants.canRemove)
            }
            Divider()
            AvatarSettings(assistants: assistants, avatar: value.assistant.avatar)
            Divider()
            HStack {
                VStack(alignment: .leading, spacing: 4) {
                    Text("Default Model").font(.headline)
                    Text(target.isEmpty ? "Runtime default" : target).foregroundStyle(.secondary)
                }
                Spacer()
                TurnModelPicker(choice: Binding(
                    get: { model.assistantModelChoice(value.assistant.id) },
                    set: { model.setAssistantModelChoice($0, for: value.assistant.id) }
                ), isNew: true, discover: { try await assistants.discoverModels() }, assistantDefault: true)
            }
            if let target = assistants.profileTarget {
                Divider()
                AssistantProfileSection(target: target).id(target)
            }
            Divider()
            AssistantProjects(assistants: assistants, projects: value.projects)
            Divider()
            AssistantIntegrations(model: model, assistant: value.assistant)
            Divider()
            VStack(alignment: .leading, spacing: 12) {
                Text("Memory").font(.headline).accessibilityAddTraits(.isHeader)
                if !value.memory.isEmpty { MemoryList(entries: value.memory) }
                HStack {
                    TextField("Remember something across projects", text: $assistants.memoryDraft, axis: .vertical)
                        .lineLimit(1...4)
                    Button("Remember") { assistants.remember() }.disabled(!assistants.canRemember)
                }
            }
            Divider()
            VStack(alignment: .leading, spacing: 12) {
                Text("Responsibilities").font(.headline).accessibilityAddTraits(.isHeader)
                ForEach(value.responsibilities) { ResponsibilityRow(model: model, responsibility: $0) }
                if let checkout = assistants.workCheckout {
                    HStack {
                        TextField("Objective in \(checkout.name)", text: $assistants.objective, axis: .vertical)
                            .lineLimit(1...4)
                        Button("Assign") { assistants.assign() }.disabled(!assistants.canAssign)
                    }
                    Text("Assigning doesn’t start work.").font(.caption).foregroundStyle(.secondary)
                } else {
                    Text("Select a checkout to assign or run a responsibility.").foregroundStyle(.secondary)
                }
            }
            if let session = assistants.session { TriggerSessionView(model: model, session: session) }
        }
    }
}

/// Shape, material and color, saved in the runtime so every client shows the same avatar.
private struct AvatarSettings: View {
    let assistants: AssistantsModel
    let avatar: AssistantAvatar?

    var body: some View {
        let current = avatar ?? AssistantAvatar(shape: "chat", material: "soft", color: AvatarPalette.colors[0].hex, chosen: false)
        VStack(alignment: .leading, spacing: 8) {
            Text("Avatar").font(.headline).accessibilityAddTraits(.isHeader)
            HStack(spacing: 16) {
                Picker("Shape", selection: binding(current, \.shape)) {
                    ForEach(AssistantAvatar.shapes, id: \.self) { Text(Self.title($0)).tag($0) }
                }
                Picker("Material", selection: binding(current, \.material)) {
                    ForEach(AssistantAvatar.materials, id: \.self) { Text(Self.title($0)).tag($0) }
                }
                Picker("Color", selection: binding(current, \.color)) {
                    ForEach(AvatarPalette.colors, id: \.hex) { color in
                        Label { Text(color.name) } icon: {
                            Image(systemName: "circle.fill").foregroundStyle(Color(hex: color.hex))
                        }
                        .tag(color.hex)
                    }
                    if !AvatarPalette.colors.contains(where: { $0.hex == current.color }) {
                        Text("Custom").tag(current.color)
                    }
                }
            }
            .fixedSize()
            .disabled(!assistants.canChangeProjects)
            if !current.chosen {
                Text("Derived from the assistant until you choose one.").font(.caption).foregroundStyle(.secondary)
            }
        }
    }

    private func binding(_ current: AssistantAvatar, _ key: WritableKeyPath<AssistantAvatar, String>) -> Binding<String> {
        Binding {
            current[keyPath: key]
        } set: { value in
            var next = current
            next[keyPath: key] = value
            next.chosen = true
            if next != current { assistants.setAvatar(next) }
        }
    }

    private static func title(_ id: String) -> String {
        id.split(separator: "-").map { $0.prefix(1).uppercased() + $0.dropFirst() }.joined(separator: " ")
    }
}

extension Color {
    /// `#rrggbb`; anything else is gray.
    init(hex: String) {
        let digits = hex.hasPrefix("#") ? String(hex.dropFirst()) : hex
        guard digits.count == 6, let value = UInt32(digits, radix: 16) else {
            self = .gray
            return
        }
        self = Color(red: Double(value >> 16 & 0xff) / 255, green: Double(value >> 8 & 0xff) / 255, blue: Double(value & 0xff) / 255)
    }
}

/// Where the assistant can start work from its main chat. Assigning starts nothing.
private struct AssistantProjects: View {
    let assistants: AssistantsModel
    let projects: [AssistantProject]

    var body: some View {
        VStack(alignment: .leading, spacing: 8) {
            HStack {
                Text("Projects").font(.headline).accessibilityAddTraits(.isHeader)
                Spacer()
                Menu {
                    switch assistants.allProjects {
                    case .failed(let message):
                        Text("Couldn’t load projects: \(message)")
                    case .loaded where assistants.unassignedProjects.isEmpty:
                        Text("No other projects")
                    case .loaded:
                        ForEach(assistants.unassignedProjects) { project in
                            Button(project.name) { assistants.setProject(project.name, assigned: true) }
                        }
                    case .idle, .loading:
                        Text("Loading projects…")
                    }
                } label: {
                    Image(systemName: "plus")
                }
                .menuStyle(.borderlessButton)
                .menuIndicator(.hidden)
                .fixedSize()
                .disabled(!assistants.canChangeProjects)
                .accessibilityLabel("Add Project")
                .help("Add Project")
            }
            if projects.isEmpty {
                Text("No projects. This assistant works outside any checkout.").foregroundStyle(.secondary)
            } else {
                ForEach(projects) { project in
                    HStack(alignment: .firstTextBaseline) {
                        VStack(alignment: .leading, spacing: 2) {
                            Text(verbatim: project.name)
                            Text(verbatim: project.workspace)
                                .font(.caption.monospaced()).foregroundStyle(.secondary)
                                .lineLimit(1).truncationMode(.middle)
                                .textSelection(.enabled)
                        }
                        Spacer()
                        Button {
                            assistants.setProject(project.name, assigned: false)
                        } label: {
                            Image(systemName: "minus")
                        }
                        .buttonStyle(.borderless)
                        .disabled(!assistants.canChangeProjects)
                        .accessibilityLabel("Remove \(project.name)")
                        .help("Remove from \(project.name)")
                    }
                }
            }
            Text("The assistant can start work in these projects from its chat. Changing them starts no work, and removing one keeps its conversations.")
                .font(.caption).foregroundStyle(.secondary)
        }
    }
}

private struct AssistantIntegrations: View {
    let model: AppModel
    let assistant: Assistant

    var body: some View {
        let integrations = model.integrations
        let context = integrations.context
        VStack(alignment: .leading, spacing: 8) {
            Text("Integrations").font(.headline).accessibilityAddTraits(.isHeader)
            switch integrations.servers {
            case .idle, .loading:
                ProgressView("Loading servers…").controlSize(.small)
            case .failed(let message):
                Label(message, systemImage: "exclamationmark.triangle")
                Button("Retry") { Task { await integrations.reload() } }
                    .disabled(integrations.isBusy)
            case .loaded(let servers):
                if servers.isEmpty {
                    Text("No servers registered.").foregroundStyle(.secondary)
                } else {
                    ForEach(servers) { server in
                        Toggle(isOn: Binding {
                            integrations.servers.value?.first { $0.name == server.name }?
                                .assistantIDs.contains(assistant.id) == true
                        } set: { assigned in
                            Task {
                                guard integrations.context == context else { return }
                                await model.setIntegration(server.name, assigned: assigned, for: assistant)
                            }
                        }) {
                            Text(verbatim: server.name)
                        }
                        .disabled(integrations.isBusy)
                    }
                    Text("Assigned servers are available in this assistant’s chats. Changing assignments starts no work.")
                        .font(.caption).foregroundStyle(.secondary)
                }
                Button("Manage Servers…") { model.settingsPage = .integrations }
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

private struct MemoryList: View {
    let entries: [AssistantMemory]

    var body: some View {
        ForEach(entries) { entry in
            if entry.isForgotten {
                Label("Forgotten", systemImage: "eye.slash").foregroundStyle(.secondary)
            } else {
                Text(entry.text).textSelection(.enabled)
            }
        }
    }
}

private struct ResponsibilityRow: View {
    let model: AppModel
    let responsibility: Responsibility
    private var assistants: AssistantsModel { model.assistants }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            VStack(alignment: .leading, spacing: 6) {
                HStack {
                    Text(responsibility.objective).textSelection(.enabled)
                    Spacer()
                    Badge(text: responsibility.isActive ? "active" : "ended")
                }
                Text(responsibility.workspace).font(.caption.monospaced()).foregroundStyle(.secondary).textSelection(.enabled)
                if !responsibility.memory.isEmpty { MemoryList(entries: responsibility.memory) }
                ForEach(responsibility.work) { work in
                    let unavailable = model.assistantResultUnavailable(work, in: responsibility)
                    VStack(alignment: .leading, spacing: 4) {
                        HStack(spacing: 6) {
                            Image(systemName: "bolt").foregroundStyle(.secondary)
                            Text(work.triggered.formatted(date: .abbreviated, time: .shortened))
                            Badge(text: work.live ? "live" : work.outcome == "not_accepted" ? "not accepted" : work.outcome)
                        }
                        if unavailable == nil {
                            Button("Open Conversation") { model.openAssistantResult(work, in: responsibility) }
                                .disabled(model.isOpeningAssistantResult)
                        }
                    }
                    .font(.caption)
                    if let unavailable {
                        Text(unavailable).font(.caption).foregroundStyle(.secondary)
                    }
                }
                HStack {
                    Button("Trigger\u{2026}") { assistants.requestTrigger(responsibility) }
                        .disabled(!assistants.canTrigger(responsibility))
                    if responsibility.isActive, !assistants.canTrigger(responsibility), !assistants.isTriggerRunning {
                        Text("Assigned in another directory. Select that checkout to trigger it.")
                            .font(.caption).foregroundStyle(.secondary)
                    }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

private struct TriggerSessionView: View {
    let model: AppModel
    let session: FollowUpSession

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            Divider()
            Text("Check").font(.headline).accessibilityAddTraits(.isHeader)
            VStack(alignment: .leading, spacing: 6) {
                if session.isRunning {
                    HStack {
                        TranscriptWorking(title: session.work.status(session.answer))
                        Spacer()
                        Button("Stop") { model.assistants.stopTrigger() }
                    }
                } else {
                    let reply = TranscriptAnswer(session.answer, ends: session.work.commentaryEnds,
                                                 tools: session.work.tools, elapsedMS: session.work.elapsedMS)
                    TranscriptReply(reply: reply, model: model, runID: session.runID) {
                        if session.exitStatus != 0 {
                            Text(session.exitStatus == 130 ? "Stopped." : "The check didn’t finish.")
                        }
                    }
                    Button("Dismiss") { model.assistants.dismissSession() }
                }
            }
            .frame(maxWidth: .infinity, alignment: .leading)
        }
    }
}

private struct ConfirmTriggerSheet: View {
    let assistants: AssistantsModel

    var body: some View {
        if let request = assistants.confirmation {
            VStack(alignment: .leading, spacing: 12) {
                Text("Trigger \(request.assistant)?").font(.title3.bold())
                Text(request.objective).textSelection(.enabled)
                LabeledContent("Checkout") { Text(request.checkout).monospaced().textSelection(.enabled) }
                Text("This runs an agent with file editing and native shell, without approval prompts. The checkout is not a sandbox.")
                    .foregroundStyle(.secondary)
                HStack {
                    Spacer()
                    Button("Cancel", role: .cancel) { assistants.cancelTrigger() }
                        .keyboardShortcut(.cancelAction)
                    Button("Run Check") { assistants.confirmTrigger() }
                        .keyboardShortcut(.defaultAction)
                }
            }
            .padding(20)
            .frame(minWidth: 320, idealWidth: 460, maxWidth: 460)
        }
    }
}
