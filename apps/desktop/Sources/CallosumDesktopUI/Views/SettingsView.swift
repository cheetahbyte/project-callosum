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

    private enum Destination: Hashable {
        case general, integrations, hosts, assistant(String), newAssistant
    }

    private var selection: Binding<Destination?> {
        Binding {
            switch model.settingsPage {
            case .integrations: return .integrations
            case .hosts: return .hosts
            case .assistants: return model.assistants.selected.map(Destination.assistant) ?? .newAssistant
            case .general, nil: return .general
            }
        } set: { destination in
            switch destination {
            case .general: model.settingsPage = .general
            case .integrations: model.settingsPage = .integrations
            case .hosts: model.settingsPage = .hosts
            case .assistant(let name): model.showAssistants(name)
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
                ForEach(model.assistants.assistants.value ?? []) { assistant in
                    Label(assistant.name, systemImage: "person.crop.circle")
                        .lineLimit(1).tag(Destination.assistant(assistant.name))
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
        .task(id: model.callosum) { await model.assistants.reload().value }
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
                if let shown = model.menuBarAssistant(menuBarAssistant) {
                    // Shows the assistant in use, also when the chosen one is gone.
                    Picker("Assistant", selection: Binding(get: { shown.id }, set: { menuBarAssistant = $0 })) {
                        ForEach(model.assistants.assistants.value ?? []) { Text($0.name).tag($0.id) }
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
