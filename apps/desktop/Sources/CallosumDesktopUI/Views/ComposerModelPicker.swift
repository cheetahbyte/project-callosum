import CallosumKit
import SwiftUI

/// Choose what the next start requests. Editing this never affects a run
/// that is already active or a start waiting for retry.
struct ComposerModelPicker: View {
    @Bindable var model: AppModel
    let isNew: Bool
    var body: some View {
        TurnModelPicker(choice: $model.composerModelChoice, isNew: isNew,
                        discover: { try await model.discoverModels() }, remember: { model.rememberComposerModelChoice() },
                        source: Source(checkout: model.selectedCheckout, tool: model.callosum,
                                       host: model.hostAvailability.host?.instanceID, detail: model.detail))
    }

    private struct Source: Hashable {
        let checkout: Checkout?
        let tool: URL?
        let host: String?
        let detail: Detail?
    }

}

struct TurnModelPicker: View {
    @Binding var choice: TurnModelChoice
    let isNew: Bool
    let discover: () async throws -> ModelCatalog
    var remember: (() -> Void)?
    var assistantDefault = false
    /// The default of a runtime's Soma connection.
    var hostDefault = false
    /// Whether that runtime can also follow the Soma account's default and
    /// keep an effort. Older hosts keep only a model.
    var accountDefault = false
    /// An open menu belongs to one source; it closes when that changes.
    var source: AnyHashable?
    @State private var isPresented = false

    var body: some View {
        Button { isPresented.toggle() } label: {
            if assistantDefault || hostDefault {
                Text("Choose Model…")
            } else {
                Image(systemName: "cpu")
                    .font(.system(size: 15, weight: .medium))
                    .frame(width: 24, height: 24)
            }
        }
        .buttonStyle(.glass)
        .buttonBorderShape(assistantDefault || hostDefault ? .capsule : .circle)
        .controlSize(hostDefault ? .regular : .large)
        .accessibilityLabel("Choose Model")
        .accessibilityValue(title)
        .help("Choose model and reasoning effort · \(title)")
        .onChange(of: source) { isPresented = false }
        .popover(isPresented: $isPresented, arrowEdge: .top) {
            ModelMenu(isNew: isNew, assistantDefault: assistantDefault, hostDefault: hostDefault, accountDefault: accountDefault, draft: .init(choice: choice.trimmed), discover: discover,
                      apply: { choice = $0 }, remember: remember)
        }
    }

    private var title: String {
        let choice = choice.trimmed
        let names = [choice.upstream, choice.model].filter { !$0.isEmpty }.joined(separator: "/")
        let target = names.isEmpty ? accountDefault ? "Account default" : (isNew ? "Configured model" : "Saved model") : names
        return choice.effort.map { "\(target) · \($0.rawValue)" } ?? target
    }
}

/// Stage edits so dismissing the popover can never commit an incompatible pair.
private struct ModelMenu: View {
    let isNew: Bool
    let assistantDefault: Bool
    let hostDefault: Bool
    let accountDefault: Bool
    @State var draft: ModelPickerState
    let discover: () async throws -> ModelCatalog
    let apply: (TurnModelChoice) -> Void
    let remember: (() -> Void)?
    @State private var failure: String?
    @State private var refresh = 0
    @Environment(\.dismiss) private var dismiss
    @FocusState private var searching: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            HStack(spacing: 10) {
                Image(systemName: "cpu")
                    .font(.system(size: 16, weight: .medium))
                    .frame(width: 34, height: 34)
                    .background(.quaternary, in: RoundedRectangle(cornerRadius: 10))
                    .accessibilityHidden(true)
                VStack(alignment: .leading, spacing: 3) {
                    Text("Choose Model").font(.headline)
                    Text(hostDefault ? "Default for this runtime" : assistantDefault ? "Default for this assistant" : "For the next run").font(.caption).foregroundStyle(.secondary)
                }
                Spacer()
                Button {
                    draft.replaceCatalog(nil)
                    failure = nil
                    refresh += 1
                } label: { Label("Refresh Models", systemImage: "arrow.clockwise") }
                .labelStyle(.iconOnly)
                .buttonStyle(.borderless)
                .help("Refresh Models")
                .disabled(loading)
            }
            HStack(spacing: 8) {
                Image(systemName: "magnifyingglass").foregroundStyle(.secondary)
                    .accessibilityHidden(true)
                TextField("Search models or upstreams", text: $draft.query)
                    .textFieldStyle(.plain)
                    .focused($searching)
                    .onKeyPress(.downArrow) { draft.move(1); return .handled }
                    .onKeyPress(.upArrow) { draft.move(-1); return .handled }
                    .onSubmit { if let entry = draft.cursor { draft.choose(entry) } }
                if !draft.query.isEmpty {
                    Button("Clear Search", systemImage: "xmark.circle.fill") { draft.query = "" }
                        .labelStyle(.iconOnly)
                        .buttonStyle(.borderless)
                        .foregroundStyle(.secondary)
                }
            }
            .padding(9)
            .background(.quaternary.opacity(0.65), in: .capsule)
            ZStack {
                if let failure {
                    VStack(spacing: 8) {
                        Image(systemName: "exclamationmark.circle").font(.title3)
                            .accessibilityHidden(true)
                        Text("Models Unavailable").font(.subheadline.weight(.semibold))
                        Text(failure).font(.caption).foregroundStyle(.secondary)
                            .multilineTextAlignment(.center)
                            .textSelection(.enabled)
                        Button("Try Again") { refresh += 1 }
                            .buttonStyle(.glass)
                    }
                    .padding(12)
                } else if let catalog = draft.catalog {
                    results(catalog)
                } else {
                    ProgressView("Loading models…").controlSize(.small)
                }
            }
            .frame(maxWidth: .infinity)
            .frame(height: draft.catalog == nil ? 132 : 220)
            .padding(6)
            .background(.quaternary.opacity(0.45), in: RoundedRectangle(cornerRadius: 12))
            VStack(alignment: .leading, spacing: 8) {
                LabeledContent("Model") {
                    Text(target).lineLimit(1).truncationMode(.middle).help(target)
                }
                if !hostDefault || accountDefault { effortPicker.disabled(hostDefault && draft.choice.model.isEmpty) }
            }
            .padding(.horizontal, 4)
            if draft.incompatible {
                Text("This effort isn’t supported. Choose another effort to apply this model.")
                    .font(.caption).foregroundStyle(.orange)
            } else if draft.unavailable && !loading {
                Text("This model is unavailable. Refresh, choose another model or reset.")
                    .font(.caption).foregroundStyle(.orange)
            }
            HStack {
                if !hostDefault || accountDefault {
                    Button(accountDefault ? "Use Account Default" : "Reset") { draft.reset(); searching = true }
                        .help(accountDefault ? "Follow the default model of your Soma account" : "Inherit upstream, model and effort")
                }
                if let remember {
                    Button("Remember Default") {
                        apply(draft.choice)
                        remember()
                        dismiss()
                    }
                    .help("Apply and remember for future new conversations")
                    .disabled(!draft.canApply || loading)
                }
                Spacer()
                Button(assistantDefault || hostDefault ? "Save Default" : "Done") {
                    apply(draft.choice)
                    dismiss()
                }
                .buttonStyle(.glassProminent)
                .disabled(!draft.canApply || loading)
            }
        }
        .padding(16)
        .frame(width: 380)
        .onExitCommand { dismiss() }
        .task(id: refresh) {
            failure = nil
            searching = true
            do {
                let result = try await discover()
                guard !Task.isCancelled else { return }
                draft.replaceCatalog(result)
            } catch {
                guard !Task.isCancelled else { return }
                failure = error.localizedDescription
            }
        }
    }

    private var loading: Bool { draft.catalog == nil && failure == nil }

    private var target: String {
        let choice = draft.choice
        let names = [choice.upstream, choice.model].filter { !$0.isEmpty }.joined(separator: "/")
        return names.isEmpty ? accountDefault ? "Account default" : (isNew ? "Configured model" : "Saved model") : names
    }

    private var effortPicker: some View {
        Picker("Reasoning effort", selection: $draft.effort) {
            Text("Inherit").tag(nil as TurnModelChoice.Effort?)
            Text("Upstream default").tag(Optional(TurnModelChoice.Effort.default))
            ForEach(draft.selected?.efforts ?? [], id: \.self) { effort in
                Text(effort.rawValue).tag(Optional(effort))
            }
            if let effort = draft.effort, effort != .default, draft.selected?.efforts.contains(effort) != true {
                Text("\(effort.rawValue) (\(draft.incompatible ? "unsupported" : "unverified"))")
                    .tag(Optional(effort)).disabled(true)
            }
        }.pickerStyle(.menu)
    }

    @ViewBuilder private func results(_ catalog: ModelCatalog) -> some View {
        VStack(alignment: .leading, spacing: 6) {
            if draft.matches.isEmpty {
                Text(catalog.upstreams.isEmpty ? "No upstreams configured." :
                        (catalog.models.isEmpty ? "No models available." : "No matching models."))
                    .foregroundStyle(.secondary)
            } else {
                modelRows(catalog)
            }
            if !catalog.failures.isEmpty {
                ScrollView {
                    VStack(alignment: .leading) {
                        ForEach(catalog.failures, id: \.upstream) { item in
                            Text("\(item.upstream): \(item.message)").font(.caption)
                        }
                    }.frame(maxWidth: .infinity, alignment: .leading)
                }.frame(maxHeight: 50)
            }
        }
    }

    private func modelRows(_ catalog: ModelCatalog) -> some View {
        ScrollViewReader { reader in
            ScrollView {
                LazyVStack(alignment: .leading, spacing: 3) {
                    ForEach(catalog.upstreams, id: \.self) { name in
                        if let entries = draft.groups[name] {
                            Text(name).font(.caption.bold()).foregroundStyle(.secondary)
                            ForEach(entries, id: \.self) { entry in
                                Button { draft.choose(entry) } label: {
                                    HStack {
                                        Text(entry.id).lineLimit(1).truncationMode(.middle)
                                        Spacer()
                                        if draft.selected == entry { Image(systemName: "checkmark") }
                                    }
                                    .padding(.horizontal, 8).padding(.vertical, 6).contentShape(Rectangle())
                                    .background(draft.cursor == entry ? Color.accentColor.opacity(0.18) : .clear,
                                                in: RoundedRectangle(cornerRadius: 7))
                                }.buttonStyle(.plain)
                                .help("\(entry.upstream)/\(entry.id)")
                                .id(entry)
                            }
                        }
                    }
                }
            }
            .onChange(of: draft.cursor, initial: true) {
                if let cursor = draft.cursor { reader.scrollTo(cursor) }
            }
        }
    }
}
