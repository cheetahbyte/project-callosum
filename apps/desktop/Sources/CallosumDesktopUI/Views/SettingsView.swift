import CallosumKit
import SwiftUI

struct SettingsView: View {
    @AppStorage("darkWorkspace") private var darkWorkspace = true
    let model: AppModel
    @State private var provider = ProviderSetupModel()
    @State private var readinessRevision = 0

    var body: some View {
        let request = ProviderSetupModel.settingsRequest(for: model, revision: readinessRevision)
        Form {
            Section("Appearance") {
                Toggle("Use dark workspace regardless of system appearance", isOn: $darkWorkspace)
            }
            Section {
                providerStatus(provider.status(for: request))
                Button("Refresh Status") { readinessRevision += 1 }
                    .help("Check local provider configuration again.")
                    .disabled(request.checkout == nil || request.executable == nil)
            } header: {
                Text("Provider Setup")
            } footer: {
                Text("Checks local settings for the open project agent chat or selected checkout. It doesn’t contact the provider.")
                    .foregroundStyle(.secondary)
            }
            ForEach(Binary.allCases, id: \.self) { binary in
                Section(binary.rawValue) {
                    TextField("Path", text: path(binary), prompt: Text("Found automatically"))
                        .accessibilityLabel("\(binary.rawValue) path")
                        .help("Leave empty to find \(binary.rawValue) automatically.")
                        .font(.body.monospaced())
                    LabeledContent("Using") {
                        if let url = model.resolved[binary] {
                            Text(url.path).monospaced().textSelection(.enabled).lineLimit(1).truncationMode(.middle)
                        } else {
                            Text("Not found").foregroundStyle(.secondary)
                        }
                    }
                }
            }
            Section {
                Text("A path set here takes priority over automatic lookup. To provide environment settings, start Callosum from your shell.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            }
        }
        .formStyle(.grouped)
        .frame(minWidth: 380, idealWidth: 520, minHeight: 320, idealHeight: 560)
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
