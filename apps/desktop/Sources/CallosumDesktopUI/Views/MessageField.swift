import CallosumKit
import SwiftUI

struct MessageField: View {
    let placeholder: String
    @Binding var draft: String
    var focused: FocusState<Bool>.Binding
    let skills: ComposerSkills?
    var steering = false
    var pickerScope: ComposerKey?
    let send: () -> Void
    @State private var selection: TextSelection?
    @State private var dismissedDraft: String?
    @State private var catalog: Loadable<[SkillSummary]> = .idle
    @State private var cursor = 0

    private var command: SkillCommand { SkillCommand(draft: draft) }
    private var pickerRoute: ComposerSkills? {
        guard focused.wrappedValue, command.query != nil, draft != dismissedDraft else { return nil }
        return skills
    }
    private var matches: [SkillSummary] { command.matches(in: catalog.value ?? []) }
    private var selectedSkill: SkillSummary? { matches.indices.contains(cursor) ? matches[cursor] : matches.first }

    var body: some View {
        TextField(placeholder, text: $draft, selection: $selection,
                  prompt: Text(placeholder).foregroundStyle(.secondary), axis: .vertical)
            .textFieldStyle(.plain)
            .font(.system(size: 13))
            .lineLimit(1...10)
            .focused(focused)
            .onKeyPress(.return, phases: .down) { key in
                if key.modifiers == .shift {
                    insertLineBreak()
                    return .handled
                }
                guard key.modifiers.isEmpty else { return .ignored }
                if pickerRoute != nil {
                    if let selectedSkill { choose(selectedSkill) }
                } else {
                    send()
                }
                return .handled
            }
            .onKeyPress(.upArrow, phases: [.down, .repeat]) { key in move(-1, key: key) }
            .onKeyPress(.downArrow, phases: [.down, .repeat]) { key in move(1, key: key) }
            .onKeyPress(.escape) {
                guard pickerRoute != nil else { return .ignored }
                dismissedDraft = draft
                return .handled
            }
            .padding(.vertical, 5)
            .frame(minHeight: 28)
            .help(composerHint)
            .accessibilityHint(pickerRoute == nil ? composerHint
                               : "Use the arrow keys to browse skills, Return to choose, or Escape to dismiss.")
            .overlay(alignment: .topLeading) {
                // Suggestions must not steal focus: the existing editor still owns typing and Return.
                if pickerRoute != nil {
                    picker.fixedSize().alignmentGuide(.top) { $0[.bottom] + 18 }
                }
            }
            .layoutPriority(1)
            .onChange(of: draft) { _, value in
                cursor = 0
                if value != dismissedDraft { dismissedDraft = nil }
            }
            .onChange(of: pickerScope) {
                dismissedDraft = draft
                cursor = 0
            }
            .onChange(of: skills) { catalog = .idle }
            .task(id: pickerRoute) {
                catalog = .idle
                guard let route = pickerRoute else { return }
                catalog = .loading
                do {
                    let skills = try await route.load()
                    guard !Task.isCancelled else { return }
                    catalog = .loaded(skills)
                } catch {
                    guard !Task.isCancelled else { return }
                    catalog = .failed(error.localizedDescription)
                }
            }
    }

    private var composerHint: String {
        if skills != nil, !steering {
            return "Type /skill to choose a skill. Return sends. Shift-Return adds a line."
        }
        return "Return sends. Shift-Return adds a line."
    }

    private var picker: some View {
        VStack(alignment: .leading, spacing: 6) {
            Text("Skills").font(.headline).accessibilityAddTraits(.isHeader)
            if steering {
                Text("Send after the current reply ends. Skills aren’t available for steering.")
                    .font(.caption).foregroundStyle(.secondary)
            }
            switch catalog {
            case .idle, .loading:
                ProgressView("Loading skills…").controlSize(.small)
            case .failed(let reason):
                Text("Couldn’t load skills").font(.subheadline)
                Text(reason).foregroundStyle(.secondary).font(.caption).lineLimit(4)
            case .loaded(let skills):
                if matches.isEmpty {
                    Text(skills.isEmpty ? "No available skills" : "No matching skills")
                        .foregroundStyle(.secondary)
                } else {
                    SkillPickerRows(matches: matches, selection: selectedSkill?.id, choose: choose)
                }
            }
        }
        .padding(10)
        .frame(width: 290, alignment: .leading)
        .background(.regularMaterial, in: .rect(cornerRadius: 12))
        .accessibilityElement(children: .contain)
        .accessibilityLabel("Skill picker")
    }

    private func move(_ step: Int, key: KeyPress) -> KeyPress.Result {
        guard pickerRoute != nil, key.modifiers.isEmpty else { return .ignored }
        guard !matches.isEmpty else { return .handled }
        cursor = min(max(cursor + step, 0), matches.count - 1)
        return .handled
    }

    private func choose(_ skill: SkillSummary) {
        guard draft != dismissedDraft, let completed = command.completing(with: skill) else { return }
        dismissedDraft = completed
        draft = completed
        focused.wrappedValue = true
        selection = TextSelection(insertionPoint: completed.endIndex)
    }

    private func insertLineBreak() {
        var text = draft
        let range: Range<String.Index>
        if case .selection(let selected) = selection?.indices {
            range = selected
        } else {
            range = text.endIndex..<text.endIndex
        }
        let prefix = text.distance(from: text.startIndex, to: range.lowerBound)
        text.replaceSubrange(range, with: "\n")
        draft = text
        selection = TextSelection(insertionPoint: text.index(text.startIndex, offsetBy: prefix + 1))
    }
}

/// Keeps a focused message field's text in place in a panel that scales open.
/// AppKit rounds a new text editor's frame to screen pixels. At a scale of 0.12 that puts the
/// text and caret up to 4 points off, and they stay there until the field changes size.
/// So the field is a point narrower until the panel is at full size.
struct RealignsTextAtFullSize: ViewModifier {
    @State private var isFullSize = false

    func body(content: Content) -> some View {
        content
            .padding(.trailing, isFullSize ? 0 : 1)
            .onGeometryChange(for: Bool.self) { abs($0.frame(in: .global).width - $0.size.width) < 1e-6 }
                action: { isFullSize = $0 }
    }
}

private struct SkillPickerRows: View {
    let matches: [SkillSummary]
    let selection: String?
    let choose: (SkillSummary) -> Void

    var body: some View {
        ScrollViewReader { scroll in
            ScrollView {
                LazyVStack(spacing: 0) {
                    ForEach(matches) { skill in
                        Button { choose(skill) } label: {
                            VStack(alignment: .leading, spacing: 2) {
                                HStack {
                                    Text(skill.name).fontWeight(.medium)
                                    Spacer()
                                    Text(skill.source == .user ? "User" : "Project")
                                        .foregroundStyle(.secondary)
                                }
                                Text(skill.description)
                                    .foregroundStyle(.secondary)
                            }
                            .font(.caption)
                            .lineLimit(1)
                            .padding(.horizontal, 8)
                            .frame(height: 40)
                            .contentShape(Rectangle())
                            .background(selection == skill.id ? Color.accentColor.opacity(0.18) : .clear,
                                        in: .rect(cornerRadius: 6))
                        }
                        .buttonStyle(.plain)
                        .help(skill.description)
                        .accessibilityAddTraits(selection == skill.id ? .isSelected : [])
                        .id(skill.id)
                    }
                }
            }
            .frame(height: CGFloat(min(matches.count, 5) * 40))
            .onChange(of: selection) { _, selected in
                if let selected { scroll.scrollTo(selected) }
            }
        }
    }
}

struct SendMessageButton: View {
    let canSend: Bool
    var steering = false
    let send: () -> Void

    var body: some View {
        Button(action: send) { Image(systemName: "arrow.up") }
        .buttonStyle(ComposerButton(prominent: true))
        .disabled(!canSend)
        .accessibilityLabel(steering ? "Send steering message" : "Send message")
        .help(steering ? "Send steering message (Return). Shift-Return inserts a new line."
                       : "Send message (Return). Shift-Return inserts a new line.")
    }
}

/// One field that holds the message and its controls.
struct ComposerBox: ViewModifier {
    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: 12, style: .continuous)
        content
            .padding(.leading, 16)
            .padding(.trailing, 12)
            .padding(.vertical, 12)
            .background(Color.primary.opacity(0.07), in: shape)
            .overlay { shape.strokeBorder(Color.primary.opacity(0.13)).allowsHitTesting(false) }
    }
}

struct ComposerButton: ButtonStyle {
    var prominent = false
    @Environment(\.isEnabled) private var enabled

    func makeBody(configuration: Configuration) -> some View {
        let filled = prominent && enabled
        configuration.label
            .font(.system(size: 13, weight: .semibold))
            .foregroundStyle(filled ? AnyShapeStyle(.white) : AnyShapeStyle(.primary.opacity(enabled ? 0.8 : 0.35)))
            .frame(width: 28, height: 28)
            .background(filled ? Color.accentColor : Color.primary.opacity(0.07),
                        in: .rect(cornerRadius: 8, style: .continuous))
            .brightness(configuration.isPressed ? -0.08 : 0)
            .contentShape(Rectangle())
    }
}
