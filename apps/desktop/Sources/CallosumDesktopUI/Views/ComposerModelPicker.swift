import CallosumKit
import SwiftUI

/// Choose what the next start requests. Editing this never affects a run
/// that is already active or a start waiting for confirmation or retry.
struct ComposerModelPicker: View {
    @Bindable var model: AppModel
    let isNew: Bool
    @State private var isPresented = false

    var body: some View {
        Button { isPresented.toggle() } label: {
            Label(title, systemImage: "slider.horizontal.3")
                .lineLimit(1)
                .truncationMode(.middle)
        }
        .controlSize(.small)
        .accessibilityLabel("Model: \(title)")
        .help("Choose the upstream, model and reasoning effort for the next run")
        .popover(isPresented: $isPresented, arrowEdge: .top) {
            VStack(alignment: .leading, spacing: 12) {
                HStack {
                    Text("Model for Next Run").font(.headline)
                    Spacer()
                    Button("Use Sol") {
                        model.composerModelChoice.upstream = "chatgpt"
                        model.composerModelChoice.model = "gpt-6.2-sol"
                    }
                    .help("Set upstream to chatgpt and model to gpt-6.2-sol")
                }
                Grid(alignment: .leading, horizontalSpacing: 12, verticalSpacing: 8) {
                    GridRow {
                        Text("Upstream")
                        TextField("Upstream", text: $model.composerModelChoice.upstream,
                                  prompt: Text("Inherit"))
                            .labelsHidden()
                    }
                    GridRow {
                        Text("Model")
                        TextField("Model", text: $model.composerModelChoice.model,
                                  prompt: Text("Inherit"))
                            .labelsHidden()
                    }
                    GridRow {
                        Text("Effort")
                        Picker("Effort", selection: $model.composerModelChoice.effort) {
                            Text("Inherit").tag(nil as TurnModelChoice.Effort?)
                            ForEach(TurnModelChoice.Effort.allCases, id: \.self) { effort in
                                Text(effort == .default ? "Upstream default" : effort.rawValue)
                                    .tag(Optional(effort))
                            }
                        }
                        .labelsHidden()
                        .pickerStyle(.menu)
                    }
                }
                Text(isNew
                     ? "Blank fields use the runtime’s configured defaults."
                     : "Leave upstream and model blank to keep the conversation’s saved target.")
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .fixedSize(horizontal: false, vertical: true)
                HStack {
                    Button("Reset") { model.composerModelChoice = .init() }
                        .help("Inherit upstream, model and effort")
                    Button("Remember Default") { model.rememberComposerModelChoice() }
                        .help("Use this choice in future new-conversation composers")
                    Spacer()
                    Button("Done") { isPresented = false }
                }
            }
            .padding(14)
            .frame(width: 350)
        }
    }

    private var title: String {
        let choice = model.composerModelChoice.trimmed
        let names = [choice.upstream, choice.model].filter { !$0.isEmpty }.joined(separator: "/")
        let target = names.isEmpty ? (isNew ? "Configured model" : "Saved model") : names
        return choice.effort.map { "\(target) · \($0.rawValue)" } ?? target
    }
}
