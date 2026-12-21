import CallosumKit
import SwiftUI

/// Persistent assistants of the selected checkout: list and create them,
/// read their memory and responsibilities, assign one and trigger it. Opening
/// it only reads; work starts only from the confirmation sheet.
struct AssistantsPanel: View {
    let model: AppModel
    private var assistants: AssistantsModel { model.assistants }

    var body: some View {
        @Bindable var assistants = model.assistants
        VStack(spacing: 0) {
            HSplitView {
                sidebar.frame(minWidth: 180, idealWidth: 220, maxWidth: 280)
                detail.frame(minWidth: 300, maxWidth: .infinity)
            }
            if model.isOpeningAssistantResult {
                Divider()
                ProgressView("Opening saved conversation…").controlSize(.small).padding(8)
            } else if let error = model.assistantResultError {
                Divider()
                Text(error).font(.caption).foregroundStyle(.secondary).textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading).padding(8)
            }
        }
        .navigationTitle("Assistants")
        .task(id: model.callosum) { await assistants.reload().value }
        .onDisappear { model.cancelAssistantResultOpen() }
        .onChange(of: assistants.selected) { model.cancelAssistantResultOpen() }
        .sheet(item: $assistants.confirmation) { _ in
            ConfirmTriggerSheet(assistants: assistants)
        }
    }

    private var sidebar: some View {
        @Bindable var assistants = model.assistants
        return VStack(spacing: 0) {
            switch assistants.assistants {
            case .idle where !assistants.canLoad:
                ContentUnavailableView("Callosum Unavailable", systemImage: "exclamationmark.circle",
                                       description: Text("Choose the Callosum executable in Settings."))
            case .idle, .loading:
                LoadingView(title: "Loading assistants\u{2026}")
            case .failed(let message):
                FailureView(title: "Could Not Load Assistants", message: message) { assistants.reload() }
            case .loaded(let list):
                List(selection: Binding(get: { assistants.selected }, set: { assistants.select($0) })) {
                    ForEach(list) { Label($0.name, systemImage: "person.crop.circle").tag($0.name) }
                }
                .overlay {
                    if list.isEmpty {
                        ContentUnavailableView("No Assistants", systemImage: "person.crop.circle.badge.plus",
                                               description: Text("An assistant is optional. Create one by name when you want one."))
                    }
                }
            }
            Divider()
            HStack {
                TextField("New assistant name", text: $assistants.newName)
                    .accessibilityLabel("New assistant name")
                    .onSubmit { assistants.create() }
                Button("Create") { assistants.create() }
                    .disabled(!assistants.canCreate)
            }
            .padding(8)
            if let error = assistants.actionError {
                Text(error).font(.caption).foregroundStyle(.red).textSelection(.enabled).padding([.horizontal, .bottom], 8)
            }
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
            ScrollView {
                @Bindable var assistants = model.assistants
                VStack(alignment: .leading, spacing: 8) {
                    Text(value.assistant.name).font(.title2.bold())
                        .accessibilityAddTraits(.isHeader)
                    GroupBox("Default Model") {
                        VStack(alignment: .leading, spacing: 8) {
                            VStack(alignment: .leading, spacing: 4) {
                                let choice = model.assistantModelChoice(value.assistant.id)
                                let target = [choice.upstream, choice.model].filter { !$0.isEmpty }.joined(separator: "/")
                                Text(target.isEmpty ? "Use runtime defaults" : target)
                                    .font(.callout.weight(.medium))
                                Text("Applies to this assistant’s project chats and assignments on this Mac.")
                                    .font(.caption).foregroundStyle(.secondary)
                            }
                            TurnModelPicker(choice: Binding(
                                get: { model.assistantModelChoice(value.assistant.id) },
                                set: { model.setAssistantModelChoice($0, for: value.assistant.id) }
                            ), isNew: true, discover: { try await assistants.discoverModels() }, assistantDefault: true)
                            .id(value.assistant.id)
                        }
                        .padding(4)
                    }
                    SectionHeader(title: "Memory", count: value.memory.count)
                    MemoryList(entries: value.memory)
                    HStack(alignment: .top) {
                        TextField("What should this assistant remember?", text: $assistants.memoryDraft, axis: .vertical)
                            .lineLimit(1...4)
                        Button("Remember") { assistants.remember() }
                            .disabled(!assistants.canRemember)
                    }
                    Text("Memory applies to this assistant across projects.").font(.caption).foregroundStyle(.secondary)
                    SectionHeader(title: "Responsibilities", count: value.responsibilities.count)
                    if value.responsibilities.isEmpty {
                        Text("No responsibilities assigned yet.").foregroundStyle(.secondary)
                    }
                    ForEach(value.responsibilities) { ResponsibilityCard(model: model, responsibility: $0) }
                    if let checkout = assistants.workCheckout {
                        SectionHeader(title: "Assign in \(checkout.name)")
                        HStack(alignment: .top) {
                            TextField("Objective", text: $assistants.objective, axis: .vertical)
                                .lineLimit(1...4)
                            Button("Assign") { assistants.assign() }
                                .disabled(!assistants.canAssign)
                        }
                        Text("Assigning only records the responsibility. It starts no work.").font(.caption).foregroundStyle(.secondary)
                    } else {
                        Text("Select a checkout to assign or run a responsibility.").font(.caption).foregroundStyle(.secondary)
                    }
                    if let session = assistants.session { TriggerSessionView(model: model, session: session) }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                .padding()
            }
        }
    }
}

private struct MemoryList: View {
    let entries: [AssistantMemory]

    var body: some View {
        if entries.isEmpty {
            Text("Nothing remembered.").foregroundStyle(.secondary)
        }
        ForEach(entries) { entry in
            if entry.isForgotten {
                Label("Forgotten", systemImage: "eye.slash").foregroundStyle(.secondary)
            } else {
                Text(entry.text).textSelection(.enabled)
            }
        }
    }
}

private struct ResponsibilityCard: View {
    let model: AppModel
    let responsibility: Responsibility
    private var assistants: AssistantsModel { model.assistants }

    var body: some View {
        GroupBox {
            VStack(alignment: .leading, spacing: 6) {
                HStack {
                    Text(responsibility.objective).textSelection(.enabled)
                    Spacer()
                    Badge(text: responsibility.isActive ? "active" : "ended")
                }
                Text(responsibility.workspace).font(.caption.monospaced()).foregroundStyle(.secondary).textSelection(.enabled)
                MemoryList(entries: responsibility.memory)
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
        GroupBox("Check") {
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
