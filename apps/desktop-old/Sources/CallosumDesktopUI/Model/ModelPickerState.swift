import CallosumKit

/// A popover-local draft. Navigating results never changes the next run.
struct ModelPickerState {
    private let original: TurnModelChoice
    private(set) var choice: TurnModelChoice
    private(set) var catalog: ModelCatalog?
    private(set) var selected: ModelCatalog.Model?
    private(set) var matches: [ModelCatalog.Model] = []
    private(set) var groups: [String: [ModelCatalog.Model]] = [:]
    private(set) var cursor: ModelCatalog.Model?
    var query = "" { didSet { filter() } }

    init(choice: TurnModelChoice) {
        original = choice
        self.choice = choice
    }

    var effort: TurnModelChoice.Effort? {
        get { choice.effort }
        set { choice.effort = newValue }
    }

    var incompatible: Bool {
        guard let selected, let effort, effort != .default else { return false }
        return !selected.efforts.contains(effort)
    }

    // Preserve pre-existing overrides on discovery failure, but never apply
    // a newly staged row that has disappeared since it was chosen.
    var unavailable: Bool {
        selected == nil && !choice.model.isEmpty &&
            (choice.model != original.model || choice.upstream != original.upstream)
    }

    var canApply: Bool { !incompatible && !unavailable }

    mutating func replaceCatalog(_ result: ModelCatalog?) {
        catalog = result
        selected = result?.models.first { $0.upstream == choice.upstream && $0.id == choice.model }
        filter()
        if let selected, matches.contains(selected) { cursor = selected }
    }

    private mutating func filter() {
        matches = catalog?.matching(query) ?? []
        groups = Dictionary(grouping: matches, by: \.upstream)
        cursor = matches.first
    }

    mutating func move(_ step: Int) {
        guard !matches.isEmpty else { return }
        let index = cursor.flatMap { matches.firstIndex(of: $0) } ?? 0
        cursor = matches[min(max(0, index + step), matches.count - 1)]
    }

    mutating func choose(_ entry: ModelCatalog.Model) {
        guard matches.contains(entry) else { return }
        cursor = entry
        selected = entry
        choice.upstream = entry.upstream
        choice.model = entry.id
    }

    mutating func reset() {
        choice = .init()
        selected = nil
        query = ""
    }
}
