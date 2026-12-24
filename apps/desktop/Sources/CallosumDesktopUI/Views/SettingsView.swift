import CallosumKit
import SwiftUI

enum WorkspaceAppearance: String, CaseIterable {
    case system = "System", light = "Light", dark = "Dark"

    var scheme: ColorScheme? {
        switch self {
        case .system: nil
        case .light: .light
        case .dark: .dark
        }
    }

    static let initial: Self = UserDefaults.standard.object(forKey: "darkWorkspace") as? Bool == false ? .system : .dark
}

struct SettingsSidebar: View {
    let model: AppModel

    enum Destination: Hashable {
        case general, connections, integrations, assistant(String), hostedAssistant(host: String, id: String), newAssistant
    }

    /// The list merges rows that share an identity, so an assistant ID alone,
    /// which two runtimes may both use, cannot identify one.
    struct AssistantRow: Identifiable {
        let id: Destination
        let name: String
        let avatar: AssistantAvatar?
        /// What the user calls the host it belongs to, or nil for this Mac.
        var host: String?
    }

    var assistants: [AssistantRow] {
        (model.assistants.assistants.value ?? []).map { AssistantRow(id: .assistant($0.name), name: $0.name, avatar: $0.avatar) }
            + model.personalHosts.hosts.flatMap { host in
                (host.assistants.value ?? []).map {
                    AssistantRow(id: .hostedAssistant(host: host.address, id: $0.id), name: $0.name, avatar: $0.avatar,
                                 host: model.personalHosts.title(of: host.address))
                }
            }
    }

    private var selection: Binding<Destination?> {
        Binding {
            switch model.settingsPage {
            case .connections: return .connections
            case .integrations: return .integrations
            case .assistants: return model.assistants.selected.map(Destination.assistant) ?? .newAssistant
            case .hostedAssistant(let host, let id): return .hostedAssistant(host: host, id: id)
            case .general, nil: return .general
            }
        } set: { destination in
            switch destination {
            case .general: model.settingsPage = .general
            case .connections: model.settingsPage = .connections
            case .integrations: model.settingsPage = .integrations
            case .assistant(let name): model.showAssistants(name)
            case .hostedAssistant(let host, let id): model.settingsPage = .hostedAssistant(host: host, id: id)
            case .newAssistant:
                model.assistants.select(nil)
                model.showAssistants()
            case nil: break
            }
        }
    }

    var body: some View {
        List(selection: selection) {
            Label("General", systemImage: "gearshape").tag(Destination.general)
            Label("Connections", systemImage: "network").tag(Destination.connections)
            Label("Integrations", systemImage: "point.3.connected.trianglepath.dotted").tag(Destination.integrations)
            Section("Assistants") {
                ForEach(assistants) { row in
                    Label {
                        VStack(alignment: .leading, spacing: 1) {
                            Text(row.name).lineLimit(1)
                            if let host = row.host {
                                Text(verbatim: host).font(.caption).foregroundStyle(.secondary)
                                    .lineLimit(1).truncationMode(.middle)
                            }
                        }
                    } icon: {
                        AssistantAvatarView(avatar: row.avatar).frame(width: 18, height: 18)
                    }
                    .tag(row.id)
                }
                Label("New Assistant", systemImage: "plus").tag(Destination.newAssistant)
            }
        }
        .listStyle(.sidebar)
        .listItemTint(.monochrome)
    }
}

struct SettingsView: View {
    let model: AppModel

    var body: some View {
        Group {
            switch model.settingsPage {
            case .assistants:
                AssistantsPanel(model: model)
                    .navigationTitle("Assistants")
            case .hostedAssistant(let address, let id):
                HostedAssistantPanel(model: model, address: address, id: id)
                    .navigationTitle("Assistants")
            case .connections:
                ConnectionsPanel(model: model)
                    .navigationTitle("Connections")
            case .integrations:
                IntegrationsPanel(model: model)
                    .navigationTitle("Integrations")
            case .general, nil:
                GeneralSettings(model: model)
                    .formStyle(.grouped)
                    .scrollContentBackground(.hidden)
                    .frame(maxWidth: 620)
                    .navigationTitle("General")
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity)
        .task(id: model.callosum) {
            let hosts = model.personalHosts.reload()
            await model.assistants.reload().value
            await hosts.value
        }
    }
}

private struct GeneralSettings: View {
    @AppStorage("workspaceAppearance") private var appearance = WorkspaceAppearance.initial
    @AppStorage(MenuBarItem.shownKey) private var showsMenuBarItem = true
    @AppStorage(MenuBarItem.assistantKey) private var menuBarAssistant = ""
    @AppStorage(MenuBarItem.startsHereKey) private var startsInMenuBar = false
    @AppStorage(WorkNotifier.enabledKey) private var notifies = true
    let model: AppModel

    var body: some View {
        Form {
            Section("Appearance") {
                Picker("Workspace", selection: $appearance) {
                    ForEach(WorkspaceAppearance.allCases, id: \.self) { Text($0.rawValue) }
                }
                .pickerStyle(.menu)
            }
            Section {
                Toggle("Notify When Work Finishes", isOn: $notifies)
            } footer: {
                Text("Only for chats you aren’t looking at.").foregroundStyle(.secondary)
            }
            Section {
                Toggle("Show in Menu Bar", isOn: $showsMenuBarItem)
                if !model.menuBarTargets.isEmpty || menuBarAssistant.hasPrefix("host:") {
                    let shown = model.menuBarTarget(menuBarAssistant)
                    Picker("Assistant", selection: Binding(get: { shown?.id ?? menuBarAssistant }, set: { menuBarAssistant = $0 })) {
                        if shown == nil {
                            Text(menuBarAssistant.isEmpty ? "Choose Assistant" : "Assistant unavailable").tag(menuBarAssistant)
                        }
                        ForEach(model.menuBarTargets) { Text($0.label).tag($0.id) }
                    }
                    .pickerStyle(.menu)
                    .disabled(!showsMenuBarItem)
                }
                Toggle("Start Without Opening the Window", isOn: $startsInMenuBar)
                    .disabled(!showsMenuBarItem)
            } footer: {
                Text("Message your assistant from the menu bar. Callosum keeps running when you close its window.")
                    .foregroundStyle(.secondary)
            }
            Section {
                HostSomaRows(soma: model.soma, place: "this Mac")
            } header: {
                Text("Soma on This Mac")
            } footer: {
                Text("Each computer gets its own access, limited to inference. Callosum keeps it on that computer.")
                    .foregroundStyle(.secondary)
            }
            SomaApprovalsSettings(hosts: model.personalHosts)
            Section {
                ForEach(Binary.allCases, id: \.self) { binary in
                    TextField(binary.rawValue, text: path(binary), prompt: Text("Found automatically"))
                        .accessibilityLabel("\(binary.rawValue) path")
                        .help("Leave empty to find \(binary.rawValue) automatically.")
                        .font(.body.monospaced())
                    LabeledContent("Using") {
                        if let url = model.resolved[binary] {
                            Text(url.path).monospaced().textSelection(.enabled).lineLimit(1).truncationMode(.middle).help(url.path)
                        } else {
                            Text("Not found").foregroundStyle(.secondary)
                        }
                    }
                }
            } header: {
                Text("Command Paths")
            } footer: {
                Text("Leave paths blank to find commands automatically.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            }
        }
        .task(id: model.callosum) { await model.soma.reload().value }
    }

    private func path(_ binary: Binary) -> Binding<String> {
        Binding { model.binaryPaths[binary] ?? "" } set: { model.setBinaryPath(binary, $0) }
    }
}
