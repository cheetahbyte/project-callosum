import SwiftUI

struct ChatView: View {
    let store: Store
    let id: String
    @State private var draft = ""
    @State private var choice: String?
    @FocusState private var writing: Bool

    private var chat: Chat { store.chats.first { $0.id == id } ?? store.chats[0] }
    private var assistant: Assistant? { store.assistant(of: chat) }
    private var tint: Color { store.tint(of: chat) }
    private var answer: String {
        let text = draft.trimmingCharacters(in: .whitespacesAndNewlines)
        return text.isEmpty ? choice ?? "" : text
    }

    var body: some View {
        ScrollView {
            VStack(spacing: 6) {
                ForEach(chat.messages) { message($0) }
                if chat.state == .working { progress }
            }
            .padding(.horizontal, 16).padding(.vertical, 12)
        }
        .defaultScrollAnchor(.bottom, for: .initialOffset)
        .defaultScrollAnchor(.bottom, for: .sizeChanges)
        .scrollDismissesKeyboard(.interactively)
        .safeAreaBar(edge: .top) { if let assistant { header(assistant) } }
        .safeAreaBar(edge: .bottom) { reply }
        .navigationTitle(chat.title)
        .toolbarTitleDisplayMode(.inline)
        .navigationSubtitle(assistant == nil ? chat.project : "")
        .toolbar(removing: assistant == nil ? nil : .title)
        .sensoryFeedback(.selection, trigger: choice)
    }

    private func header(_ assistant: Assistant) -> some View {
        VStack(spacing: -4) {
            Mascot(assistant: assistant.id, state: chat.state).frame(width: 84, height: 84)
            VStack(spacing: 0) {
                Text(chat.title).font(.subheadline.weight(.semibold))
                if !chat.project.isEmpty { Text(chat.project).font(.caption2).foregroundStyle(.secondary) }
            }
            .padding(.horizontal, 14).padding(.vertical, 6)
            .glassEffect(.regular, in: .capsule)
        }
        .frame(maxWidth: .infinity).frame(height: 62, alignment: .bottom).padding(.bottom, 6)
        .accessibilityElement(children: .combine).accessibilityAddTraits(.isHeader)
    }

    @ViewBuilder private func message(_ m: Message) -> some View {
        switch m.kind {
        case .date:
            Text(m.text).font(.caption).foregroundStyle(.secondary).padding(.vertical, 8)
        case .mine:
            Text(m.text).foregroundStyle(assistant == nil ? Color.primary : .white)
                .padding(.horizontal, 16).padding(.vertical, 10)
                .background(assistant == nil ? Color.reply : tint, in: .rect(cornerRadius: 21))
                .padding(.leading, 56).padding(.vertical, 6)
                .frame(maxWidth: .infinity, alignment: .trailing)
        case .reply:
            if assistant == nil { plain(Text(m.text)) } else { bubble { Text(m.text) } }
        case .note:
            plain(Text(m.text).font(.subheadline).foregroundStyle(.secondary)).padding(.top, 8)
        case .failure:
            plain(Text(m.text).foregroundStyle(.red))
        case .work:
            Button { store.path.append(m.chat) } label: {
                bubble {
                    HStack(spacing: 12) {
                        VStack(alignment: .leading, spacing: 1) {
                            Text(m.text).fontWeight(.medium)
                            Text(m.detail).font(.footnote).foregroundStyle(.secondary)
                        }
                        Image(systemName: "chevron.right").font(.footnote.weight(.semibold)).foregroundStyle(.tertiary)
                    }
                }
            }.buttonStyle(PressStyle())
        }
    }

    private func bubble(@ViewBuilder _ content: () -> some View) -> some View {
        content()
            .padding(.horizontal, 16).padding(.vertical, 10)
            .background(Color.reply, in: .rect(cornerRadius: 21))
            .padding(.trailing, 40)
            .frame(maxWidth: .infinity, alignment: .leading)
    }

    private func plain(_ content: some View) -> some View {
        content.lineSpacing(3).frame(maxWidth: .infinity, alignment: .leading).padding(.vertical, 2)
    }

    @ViewBuilder private var progress: some View {
        let status = HStack(spacing: 10) {
            ProgressView().controlSize(.small)
            Text(chat.preview.isEmpty ? "Running commands" : chat.preview).foregroundStyle(.secondary)
        }
        if assistant == nil { plain(status).padding(.top, 8) } else { bubble { status } }
    }

    private var reply: some View {
        VStack(spacing: 10) {
            if let question = chat.question { card(question).transition(.move(edge: .bottom).combined(with: .opacity)) }
            HStack(alignment: .bottom, spacing: 8) {
                TextField(chat.question == nil ? assistant.map { "Message \($0.name)" } ?? "Message Callosum" : "Or write your own answer", text: $draft, axis: .vertical)
                    .lineLimit(1...5).focused($writing).padding(.vertical, 11)
                Button("Send", systemImage: "arrow.up", action: send)
                    .labelStyle(.iconOnly).font(.body.weight(.semibold))
                    .foregroundStyle(answer.isEmpty ? AnyShapeStyle(.tertiary) : AnyShapeStyle(.white))
                    .frame(width: 34, height: 34)
                    .background(answer.isEmpty ? AnyShapeStyle(.quaternary) : AnyShapeStyle(tint), in: .circle)
                    .frame(width: 44, height: 44).contentShape(.circle)
                    .disabled(answer.isEmpty)
            }
            .padding(.leading, 18).padding(.trailing, 1)
            .glassEffect(.regular.interactive(), in: .rect(cornerRadius: 23))
        }
        .padding(.horizontal, 16).padding(.bottom, 8)
    }

    private func card(_ question: Question) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            Text(question.text).font(.headline).fixedSize(horizontal: false, vertical: true)
                .padding(.horizontal, 10).padding(.top, 8).padding(.bottom, 8)
            ForEach(question.options) { option in
                let chosen = choice == option.label && draft.isEmpty
                Button {
                    draft = ""
                    choice = option.label
                } label: {
                    HStack(spacing: 12) {
                        Image(systemName: chosen ? "checkmark.circle.fill" : "circle")
                            .font(.title3).foregroundStyle(chosen ? AnyShapeStyle(tint) : AnyShapeStyle(.tertiary))
                            .contentTransition(.symbolEffect(.replace))
                        VStack(alignment: .leading, spacing: 1) {
                            Text(option.label)
                            if !option.reason.isEmpty { Text("Recommended: \(option.reason)").font(.footnote).foregroundStyle(.secondary) }
                        }
                        Spacer(minLength: 0)
                    }
                    .padding(.horizontal, 10).frame(minHeight: 48)
                    .background(chosen ? AnyShapeStyle(tint.opacity(0.14)) : AnyShapeStyle(.clear), in: .rect(cornerRadius: 16))
                    .contentShape(.rect)
                }
                .buttonStyle(.plain).accessibilityAddTraits(chosen ? .isSelected : [])
            }
        }
        .padding(10)
        .glassEffect(.regular, in: .rect(cornerRadius: 26))
    }

    private func send() {
        let text = answer
        guard !text.isEmpty else { return }
        draft = ""
        choice = nil
        writing = false
        store.send(text, to: id)
    }
}
