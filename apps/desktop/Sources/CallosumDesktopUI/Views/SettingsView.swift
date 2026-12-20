import CallosumKit
import SwiftUI

struct SettingsView: View {
    let model: AppModel

    var body: some View {
        Form {
            ForEach(Binary.allCases, id: \.self) { binary in
                Section(binary.rawValue) {
                    TextField("Path", text: path(binary), prompt: Text("Found automatically"))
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
                Text("Each binary is looked up in this order: the path above, \(Binary.callosum.environmentKey) or \(Binary.review.environmentKey), next to the other binary, then PATH. An app opened from the Finder sees only a minimal PATH. Sending a follow-up needs the SOMA_* variables in the environment the app was started from.")
                    .font(.callout)
                    .foregroundStyle(.secondary)
            }
        }
        .formStyle(.grouped)
        .frame(width: 520)
        .fixedSize(horizontal: false, vertical: true)
    }

    private func path(_ binary: Binary) -> Binding<String> {
        Binding { model.binaryPaths[binary] ?? "" } set: { model.setBinaryPath(binary, $0) }
    }
}
