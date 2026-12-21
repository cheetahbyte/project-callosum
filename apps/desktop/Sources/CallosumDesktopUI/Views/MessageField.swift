import SwiftUI

struct MessageField: View {
    let placeholder: String
    @Binding var draft: String
    var focused: FocusState<Bool>.Binding
    let send: () -> Void
    @State private var selection: TextSelection?

    var body: some View {
        let shape = RoundedRectangle(cornerRadius: 20)
        TextField(placeholder, text: $draft, selection: $selection,
                  prompt: Text(placeholder).foregroundStyle(.secondary), axis: .vertical)
            .textFieldStyle(.plain)
            .font(.system(size: 15))
            .lineLimit(1...10)
            .focused(focused)
            .onKeyPress(.return, phases: .down) { key in
                if key.modifiers == .shift {
                    insertLineBreak()
                    return .handled
                }
                guard key.modifiers.isEmpty else { return .ignored }
                send()
                return .handled
            }
            .padding(.horizontal, 14)
            .padding(.vertical, 8)
            .frame(minHeight: 40)
            .glassEffect(.regular, in: shape)
            .overlay {
                if focused.wrappedValue {
                    shape.strokeBorder(Color.accentColor.opacity(0.75))
                        .allowsHitTesting(false)
                }
            }
            .accessibilityHint("Return sends. Shift-Return adds a line.")
            .layoutPriority(1)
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

struct SendMessageButton: View {
    let canSend: Bool
    var steering = false
    let send: () -> Void

    var body: some View {
        let button = Button(action: send) {
            Image(systemName: "arrow.up").font(.body.weight(.semibold))
                .frame(width: 24, height: 24)
        }
        return Group {
            if canSend {
                button.buttonStyle(.glassProminent)
            } else {
                button.buttonStyle(.glass).disabled(true)
            }
        }
        .buttonBorderShape(.circle)
        .controlSize(.large)
        .accessibilityLabel(steering ? "Send steering message" : "Send message")
        .help(steering ? "Send steering message (Return). Shift-Return inserts a new line."
                       : "Send message (Return). Shift-Return inserts a new line.")
    }
}
