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
            Label(title, systemImage: "slider.horizontal.3")
                .lineLimit(1)
                .truncationMode(.middle)
        }
        .controlSize(.small)
        .accessibilityLabel("Model: \(title)")
        .help("Choose the upstream, model and reasoning effort for the next run")
        .popover(isPresented: $isPresented, arrowEdge: .top) {
            ModelMenu(model: model, isNew: isNew, choice: model.composerModelChoice.trimmed)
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
    @State var choice: TurnModelChoice
    @State private var catalog: ModelCatalog?
    @State private var failure: String?
    @State private var query = ""
    @State private var refresh = 0
    @State private var cursor: ModelCatalog.Model?
    @Environment(\.dismiss) private var dismiss
    @FocusState private var searching: Bool

    private var selected: ModelCatalog.Model? {
        catalog?.models.first { $0.upstream == choice.upstream && $0.id == choice.model }
    }

    private var incompatible: Bool {
        guard let selected, let effort = choice.effort, effort != .default else { return false }
        return !selected.efforts.contains(effort)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 10) {
            HStack {
                Text("Model for Next Run").font(.headline)
                Spacer()
                Button { refresh += 1 } label: { Label("Refresh Models", systemImage: "arrow.clockwise") }
                    .labelStyle(.iconOnly)
            }
            if let failure {
                Text(failure).foregroundStyle(.secondary)
            }
            if let catalog {
                results(catalog)
            } else if failure == nil {
                ProgressView("Loading models…").controlSize(.small)
            }
            Divider()
            Text(target).lineLimit(2).truncationMode(.middle)
            effortPicker
            if incompatible {
                Text("This effort isn’t supported. Choose another effort to apply this model.")
                    .font(.caption).foregroundStyle(.orange)
            }
            HStack {
                Button("Reset") { choice = .init(); cursor = nil }
                Button("Remember Default") {
                    model.composerModelChoice = choice
                    model.rememberComposerModelChoice()
                }.disabled(incompatible)
                Spacer()
                Button("Done") {
                    model.composerModelChoice = choice
                    dismiss()
                }.disabled(incompatible)
            }
        }
        .padding(14)
        .frame(width: 380)
        .onExitCommand { dismiss() }
        .task(id: refresh) {
            failure = nil
            do {
                let result = try await model.discoverModels()
                guard !Task.isCancelled else { return }
                catalog = result
                let matches = result.matching(query)
                cursor = selected.flatMap { matches.contains($0) ? $0 : nil } ?? matches.first
                searching = true
            } catch {
                guard !Task.isCancelled else { return }
                failure = error.localizedDescription
            }
        }
    }

    private var target: String {
        let names = [choice.upstream, choice.model].filter { !$0.isEmpty }.joined(separator: "/")
        return names.isEmpty ? (isNew ? "Configured model" : "Saved model") : names
    }

    private var effortPicker: some View {
        Picker("Reasoning effort", selection: $choice.effort) {
            Text("Inherit").tag(nil as TurnModelChoice.Effort?)
            Text("Upstream default").tag(Optional(TurnModelChoice.Effort.default))
            ForEach(selected?.efforts ?? [], id: \.self) { effort in
                Text(effort.rawValue).tag(Optional(effort))
            }
            if let effort = choice.effort, effort != .default, selected?.efforts.contains(effort) != true {
                Text("\(effort.rawValue) (\(incompatible ? "unsupported" : "unverified"))")
                    .tag(Optional(effort)).disabled(true)
            }
        }.pickerStyle(.menu)
    }

    @ViewBuilder private func results(_ catalog: ModelCatalog) -> some View {
        let matches = catalog.matching(query)
        let groups = Dictionary(grouping: matches, by: \.upstream)
        TextField("Search models or upstreams", text: $query)
            .focused($searching)
            .onChange(of: query) { cursor = catalog.matching(query).first }
            .onKeyPress(.downArrow) { move(1, in: matches); return .handled }
            .onKeyPress(.upArrow) { move(-1, in: matches); return .handled }
            .onSubmit {
                if let entry = cursor ?? matches.first { choose(entry) }
            }
        if matches.isEmpty {
            Text(catalog.upstreams.isEmpty ? "No upstreams configured." :
                    (catalog.models.isEmpty ? "No models available." : "No matching models."))
                .foregroundStyle(.secondary)
        } else {
            ScrollViewReader { reader in
                ScrollView {
                    LazyVStack(alignment: .leading, spacing: 3) {
                        ForEach(catalog.upstreams, id: \.self) { name in
                            if let entries = groups[name] {
                                Text(name).font(.caption.bold()).foregroundStyle(.secondary)
                                ForEach(entries, id: \.self) { entry in
                                    Button { choose(entry) } label: {
                                        HStack {
                                            Text(entry.id).lineLimit(1).truncationMode(.middle)
                                            Spacer()
                                            if selected == entry { Image(systemName: "checkmark") }
                                        }
                                        .padding(5).contentShape(Rectangle())
                                        .background(cursor == entry ? Color.accentColor.opacity(0.18) : .clear,
                                                    in: RoundedRectangle(cornerRadius: 5))
                                    }.buttonStyle(.plain).id(entry)
                                }
                            }
                        }
                    }
                }
                .onChange(of: cursor, initial: true) { if let cursor { reader.scrollTo(cursor) } }
            }.frame(height: 206)
        }
        if !catalog.failures.isEmpty {
            ScrollView {
                ForEach(catalog.failures, id: \.upstream) { item in
                    Text("\(item.upstream): \(item.message)").font(.caption)
                }
            }.frame(maxHeight: 50)
        }
    }

    private func move(_ step: Int, in entries: [ModelCatalog.Model]) {
        guard !entries.isEmpty else { return }
        let index = cursor.flatMap { entries.firstIndex(of: $0) } ?? (step > 0 ? -1 : entries.count)
        cursor = entries[min(max(0, index + step), entries.count - 1)]
    }

    private func choose(_ entry: ModelCatalog.Model) {
        cursor = entry
        choice.upstream = entry.upstream
        choice.model = entry.id
    }
}
