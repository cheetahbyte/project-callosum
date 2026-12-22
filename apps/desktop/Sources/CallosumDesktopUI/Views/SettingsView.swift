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
        case general, integrations, hosts, assistant(String), hostedAssistant(host: String, id: String), newAssistant
    }

    /// The list merges rows that share an identity, so an assistant ID alone,
    /// which two runtimes may both use, cannot identify one.
    struct AssistantRow: Identifiable {
        let id: Destination
        let name: String
        var host: String?
    }

    var assistants: [AssistantRow] {
        (model.assistants.assistants.value ?? []).map { AssistantRow(id: .assistant($0.name), name: $0.name) }
            + model.personalHosts.hosts.flatMap { host in
                (host.assistants.value ?? []).map {
                    AssistantRow(id: .hostedAssistant(host: host.address, id: $0.id), name: $0.name, host: host.address)
                }
            }
    }

    private var selection: Binding<Destination?> {
        Binding {
            switch model.settingsPage {
            case .integrations: return .integrations
            case .hosts: return .hosts
            case .assistants: return model.assistants.selected.map(Destination.assistant) ?? .newAssistant
            case .hostedAssistant(let host, let id): return .hostedAssistant(host: host, id: id)
            case .general, nil: return .general
            }
        } set: { destination in
            switch destination {
            case .general: model.settingsPage = .general
            case .integrations: model.settingsPage = .integrations
            case .hosts: model.settingsPage = .hosts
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
            Label("Integrations", systemImage: "point.3.connected.trianglepath.dotted").tag(Destination.integrations)
            if model.personalHosts.isAvailable {
                Label("Personal Hosts", systemImage: "server.rack").tag(Destination.hosts)
            }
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
                        Image(systemName: "person.crop.circle")
                    }
                    .tag(row.id)
                }
                Label("New Assistant", systemImage: "plus").tag(Destination.newAssistant)
            }
        }
        .listStyle(.sidebar)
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
            case .integrations:
                IntegrationsPanel(model: model)
                    .navigationTitle("Integrations")
            case .hosts:
                PersonalHostsPanel(hosts: model.personalHosts)
                    .navigationTitle("Personal Hosts")
            case .general, nil:
                GeneralSettings(model: model)
                    .formStyle(.grouped)
                    .scrollContentBackground(.hidden)
                    .frame(maxWidth: 680)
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
    let model: AppModel
    @State private var provider = ProviderSetupModel()
    @State private var readinessRevision = 0

    var body: some View {
        let request = ProviderSetupModel.settingsRequest(for: model, revision: readinessRevision)
        Form {
            Section("Appearance") {
                Picker("Workspace", selection: $appearance) {
                    ForEach(WorkspaceAppearance.allCases, id: \.self) { Text($0.rawValue) }
                }
                .pickerStyle(.menu)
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
                providerStatus(provider.status(for: request))
                Button("Refresh Status", systemImage: "arrow.clockwise") { readinessRevision += 1 }
                    .help("Check local provider configuration again.")
                    .disabled(request.checkout == nil || request.executable == nil)
            } header: {
                Text("Provider Setup")
            } footer: {
                Text("Checks local settings only. No request is sent to the provider.")
                    .foregroundStyle(.secondary)
            }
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
        .task(id: request) { await provider.load(request) }
    }

    @ViewBuilder private func providerStatus(_ status: ProviderSetupModel.Status) -> some View {
        switch status {
        case .noCheckout:
            Text("Open a project agent chat or select a checkout to check provider setup.").foregroundStyle(.secondary)
        case .noExecutable:
            Text("Set a path to callosum below to check provider setup.").foregroundStyle(.secondary)
        case .checking:
            ProgressView("Checking provider setup…").controlSize(.small)
        case .unavailable:
            LabeledContent("Status", value: "Unavailable")
            Text("Check that the callosum command and desktop app are from the same build, then refresh.")
                .foregroundStyle(.secondary)
        case .loaded(let setup):
            LabeledContent("Status", value: setup.configured ? "Configured" : "Setup needed")
            if !setup.missing.isEmpty {
                LabeledContent("Missing") {
                    Text(setup.missing.map(\.rawValue).joined(separator: ", "))
                }
                Text("Set the missing variables in your shell and relaunch Callosum. Binary paths below don’t change provider settings.")
                    .foregroundStyle(.secondary)
            }
            if !setup.model.isEmpty { LabeledContent("Model", value: setup.model) }
            if !setup.upstream.isEmpty { LabeledContent("Upstream", value: setup.upstream) }
        }
    }

    private func path(_ binary: Binary) -> Binding<String> {
        Binding { model.binaryPaths[binary] ?? "" } set: { model.setBinaryPath(binary, $0) }
    }
}
