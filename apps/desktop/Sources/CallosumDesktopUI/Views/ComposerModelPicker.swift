import CallosumKit
import SwiftUI

/// Choose what the next start requests. Editing this never affects a run
/// that is already active or a start waiting for retry.
struct ComposerModelPicker: View {
    @Bindable var model: AppModel
    let isNew: Bool
    @State private var isPresented = false

    var body: some View {
        Button { isPresented.toggle() } label: {
            Image(systemName: "slider.horizontal.3")
                .frame(width: 32, height: 32)
                .background(.quaternary, in: RoundedRectangle(cornerRadius: 10))
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Model: \(title)")
        .help("\(title) — Choose model and reasoning effort")
        .popover(isPresented: $isPresented, arrowEdge: .top) {
            ModelMenu(model: model, isNew: isNew, draft: .init(choice: model.composerModelChoice.trimmed))
                .id(Source(checkout: model.selectedCheckout, tool: model.callosum,
                            host: model.hostAvailability.host?.instanceID, detail: model.detail))
        }
    }

    private struct Source: Hashable {
        let checkout: Checkout?
        let tool: URL?
        let host: String?
        let detail: Detail?
    }

    private var title: String {
        let choice = model.composerModelChoice.trimmed
        let names = [choice.upstream, choice.model].filter { !$0.isEmpty }.joined(separator: "/")
        let target = names.isEmpty ? (isNew ? "Configured model" : "Saved model") : names
        return choice.effort.map { "\(target) · \($0.rawValue)" } ?? target
    }
}

/// Stage edits so dismissing the popover can never commit an incompatible pair.
private struct ModelMenu: View {
    let model: AppModel
    let isNew: Bool
    @State var draft: ModelPickerState
    @State private var failure: String?
    @State private var refresh = 0
    @Environment(\.dismiss) private var dismiss
    @FocusState private var searching: Bool

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text("Model for Next Run").font(.headline)
                Spacer()
                Button {
                    draft.replaceCatalog(nil)
                    failure = nil
                    refresh += 1
                } label: { Label("Refresh Models", systemImage: "arrow.clockwise") }
                .labelStyle(.iconOnly)
                .help("Refresh Models")
                .disabled(loading)
            }
            TextField("Search models or upstreams", text: $draft.query)
                .textFieldStyle(.roundedBorder)
                .focused($searching)
                .onKeyPress(.downArrow) { draft.move(1); return .handled }
                .onKeyPress(.upArrow) { draft.move(-1); return .handled }
                .onSubmit { if let entry = draft.cursor { draft.choose(entry) } }
            ZStack {
                if let failure {
                    VStack {
                        Text(failure).foregroundStyle(.secondary)
                        Button("Try Again") { refresh += 1 }
                    }
                } else if let catalog = draft.catalog {
                    results(catalog)
                } else {
                    ProgressView("Loading models…").controlSize(.small)
                }
            }
            .frame(maxWidth: .infinity)
            .frame(height: 220)
            Divider()
            Text(target).lineLimit(2).truncationMode(.middle).help(target)
            effortPicker
            if draft.incompatible {
                Text("This effort isn’t supported. Choose another effort to apply this model.")
                    .font(.caption).foregroundStyle(.orange)
            } else if draft.unavailable && !loading {
                Text("This model is unavailable. Refresh, choose another model or reset.")
                    .font(.caption).foregroundStyle(.orange)
            }
            HStack {
                Button("Reset") { draft.reset(); searching = true }
                    .help("Inherit upstream, model and effort")
                Button("Remember Default") {
                    model.composerModelChoice = draft.choice
                    model.rememberComposerModelChoice()
                    dismiss()
                }
                .help("Apply and remember for future new conversations")
                .disabled(!draft.canApply || loading)
                Spacer()
                Button("Done") {
                    model.composerModelChoice = draft.choice
                    dismiss()
                }
                .buttonStyle(.borderedProminent)
                .disabled(!draft.canApply || loading)
            }
        }
        .padding(14)
        .frame(width: 400)
        .onExitCommand { dismiss() }
        .task(id: refresh) {
            failure = nil
            searching = true
            do {
                let result = try await model.discoverModels()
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
        return names.isEmpty ? (isNew ? "Configured model" : "Saved model") : names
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
                                    .padding(5).contentShape(Rectangle())
                                    .background(draft.cursor == entry ? Color.accentColor.opacity(0.18) : .clear,
                                                in: RoundedRectangle(cornerRadius: 5))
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
