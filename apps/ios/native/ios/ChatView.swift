import SwiftUI

struct ChatView: View {
    let model: Model
    let id: String
    @State private var draft = ""
    @State private var choice: String?
    @FocusState private var writing: Bool

    private var chat: Chat? { model.chat(id) }
    private var open: OpenChat? { model.state.open?.id == id ? model.state.open : nil }
    private var isMain: Bool { id.hasPrefix("assistant:") }
    private var assistant: Assistant? { isMain ? chat.flatMap { model.assistant($0.assistant) } : nil }
    private var tint: Color { isMain ? model.tint(chat?.assistant ?? "") : .callosum }
    private var ink: Color { isMain ? model.ink(chat?.assistant ?? "") : .white }
    private var question: Question? { open?.questions.first }
    private var text: String { draft.trimmingCharacters(in: .whitespacesAndNewlines) }

    var body: some View {
        ScrollView {
            LazyVStack(spacing: 6) {
                ForEach(open?.messages ?? []) { message($0) }
                if let open, open.working, !open.activity.isEmpty { progress(open.activity) }
                if let open, !open.problem.isEmpty {
                    plain(Label(open.problem, systemImage: "exclamationmark.circle.fill").font(.subheadline).foregroundStyle(.red)).padding(.top, 6)
                }
            }
            .padding(.horizontal, 16).padding(.vertical, 12)
        }
        .overlay {
            if open?.loading != false {
                ProgressView()
            } else if open?.messages.isEmpty == true, let assistant {
                Text("Say hello to \(assistant.name).").foregroundStyle(.secondary)
            }
        }
        .defaultScrollAnchor(.bottom, for: .initialOffset)
        .defaultScrollAnchor(.bottom, for: .sizeChanges)
        .scrollDismissesKeyboard(.interactively)
        .safeAreaBar(edge: .top) { if isMain { header } }
        .safeAreaBar(edge: .bottom) { reply }
        .navigationTitle(chat?.title ?? "Chat")
        .navigationSubtitle(isMain ? "" : chat?.project ?? "")
        .toolbarTitleDisplayMode(.inline)
        .toolbar(removing: isMain ? .title : nil)
        .sensoryFeedback(.selection, trigger: choice)
        .onChange(of: open?.unsent) { _, unsent in if let unsent, !unsent.isEmpty, draft.isEmpty { draft = unsent } }
        .onChange(of: question?.id) { choice = nil }
    }

    private var header: some View {
        VStack(spacing: -4) {
            Mascot(look: chat.flatMap { model.state.looks[$0.assistant] }, state: open?.working == true && question == nil ? .working : .idle, size: 84)
            Text(chat?.title ?? "").font(.subheadline.weight(.semibold))
                .padding(.horizontal, 14).padding(.vertical, 6).glassEffect(.regular, in: .capsule)
        }
        .frame(maxWidth: .infinity).frame(height: 62, alignment: .bottom).padding(.bottom, 6)
        .accessibilityElement(children: .combine).accessibilityAddTraits(.isHeader)
    }

    @ViewBuilder private func message(_ m: Message) -> some View {
        switch m.kind {
        case .date:
            Text(m.at?.longLabel ?? "").font(.caption).foregroundStyle(.secondary).padding(.vertical, 8)
        case .mine:
            VStack(alignment: .trailing, spacing: 4) {
                Text(m.text).textSelection(.enabled).foregroundStyle(isMain ? ink : .primary)
                    .padding(.horizontal, 16).padding(.vertical, 10)
                    .background(isMain ? tint : .reply, in: .rect(cornerRadius: 21))
                if !m.detail.isEmpty { Label(m.detail, systemImage: "paperclip").font(.footnote).foregroundStyle(.secondary) }
            }
            .padding(.leading, 56).padding(.vertical, 6).frame(maxWidth: .infinity, alignment: .trailing)
        case .reply:
            if isMain { bubble { Markdown(text: m.text) } } else { plain(Markdown(text: m.text)) }
        case .note:
            plain(Text(m.text).font(.subheadline).foregroundStyle(m.state == .failed ? AnyShapeStyle(.red) : AnyShapeStyle(.secondary))).padding(.top, 8)
        case .failure:
            plain(Text(m.text).foregroundStyle(.red))
        case .work:
            Button { model.path.append(m.chat) } label: {
                bubble {
                    HStack(spacing: 12) {
                        VStack(alignment: .leading, spacing: 1) {
                            Text(model.chat(m.chat)?.title ?? m.text).fontWeight(.medium).lineLimit(2).multilineTextAlignment(.leading)
                            Text("\(m.text), \(m.detail.lowercased())").font(.footnote).foregroundStyle(.secondary)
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
            .padding(.trailing, 32).frame(maxWidth: .infinity, alignment: .leading)
    }

    private func plain(_ content: some View) -> some View {
        content.lineSpacing(3).frame(maxWidth: .infinity, alignment: .leading).padding(.vertical, 2)
    }

    @ViewBuilder private func progress(_ activity: String) -> some View {
        let status = HStack(spacing: 10) {
            ProgressView().controlSize(.small)
            Text(activity).foregroundStyle(.secondary).contentTransition(.opacity)
        }
        if isMain { bubble { status } } else { plain(status).padding(.top, 8) }
    }

    @ViewBuilder private var reply: some View {
        VStack(spacing: 10) {
            if let question { card(question).id(question.id).transition(.move(edge: .bottom).combined(with: .opacity)) }
            if question != nil || open?.canSend == true {
                composer
            } else if open?.loading == false {
                Text("Continue this chat on your computer.").font(.footnote).foregroundStyle(.secondary).padding(.vertical, 8)
            }
        }
        .padding(.horizontal, 16).padding(.bottom, 8)
    }

    private var ready: Bool { question.map { !$0.sending && (choice != nil || !text.isEmpty) } ?? !text.isEmpty }
    private var stops: Bool { question == nil && text.isEmpty && open?.working == true && open?.canSend == true }

    private var composer: some View {
        HStack(alignment: .bottom, spacing: 8) {
            TextField(question == nil ? "Message \(chat?.title ?? "")" : "Or write your own answer", text: $draft, axis: .vertical)
                .lineLimit(1...5).focused($writing).padding(.vertical, 11)
            Button(stops ? "Stop" : "Send", systemImage: stops ? "stop.fill" : "arrow.up", action: stops ? { act("stop") } : send)
                .labelStyle(.iconOnly).font(.body.weight(.semibold)).contentTransition(.symbolEffect(.replace))
                .foregroundStyle(ready || stops ? AnyShapeStyle(ink) : AnyShapeStyle(.tertiary))
                .frame(width: 34, height: 34)
                .background(ready || stops ? AnyShapeStyle(tint) : AnyShapeStyle(.quaternary), in: .circle)
                .frame(width: 44, height: 44).contentShape(.circle)
                .disabled((!ready && !stops) || (stops && open?.stopping == true))
        }
        .padding(.leading, 18).padding(.trailing, 1)
        .glassEffect(.regular.interactive(), in: .rect(cornerRadius: 23))
    }

    private func card(_ question: Question) -> some View {
        VStack(alignment: .leading, spacing: 4) {
            HStack(alignment: .firstTextBaseline) {
                Text(question.question).font(.headline).fixedSize(horizontal: false, vertical: true)
                Spacer(minLength: 8)
                Button("Skip") { act("answer", ["question": question.id]) }
                    .font(.subheadline).foregroundStyle(.secondary).frame(minHeight: 44).disabled(question.sending)
            }.padding(.leading, 10).padding(.trailing, 8)
            ScrollView {
                VStack(spacing: 4) { ForEach(question.options) { option(question, $0) } }
            }.scrollBounceBehavior(.basedOnSize).frame(maxHeight: 320).fixedSize(horizontal: false, vertical: true)
            if !question.problem.isEmpty { Text(question.problem).font(.footnote).foregroundStyle(.red).padding(.horizontal, 10).padding(.bottom, 6) }
        }
        .padding(10).glassEffect(.regular, in: .rect(cornerRadius: 26))
    }

    private func option(_ question: Question, _ option: Question.Option) -> some View {
        let chosen = choice == option.id && text.isEmpty
        return Button {
            draft = ""
            choice = option.id
        } label: {
            HStack(spacing: 12) {
                Image(systemName: chosen ? "checkmark.circle.fill" : "circle")
                    .font(.title3).foregroundStyle(chosen ? AnyShapeStyle(tint) : AnyShapeStyle(.tertiary)).contentTransition(.symbolEffect(.replace))
                VStack(alignment: .leading, spacing: 2) {
                    Text(option.label).multilineTextAlignment(.leading)
                    if question.recommended == option.id {
                        Text("Recommended: \(question.reason ?? "")").font(.footnote).foregroundStyle(.secondary).multilineTextAlignment(.leading)
                    }
                    if let preview = option.preview, !preview.isEmpty { Text(preview).font(.caption.monospaced()).foregroundStyle(.secondary).multilineTextAlignment(.leading) }
                }
                Spacer(minLength: 0)
            }
            .padding(.horizontal, 10).padding(.vertical, 6).frame(minHeight: 48)
            .background(chosen ? AnyShapeStyle(tint.opacity(0.14)) : AnyShapeStyle(.clear), in: .rect(cornerRadius: 16))
            .contentShape(.rect)
        }
        .buttonStyle(.plain).disabled(question.sending).accessibilityAddTraits(chosen ? .isSelected : [])
    }

    private func send() {
        guard ready else { return }
        if let question {
            act("answer", ["question": question.id, "option": choice ?? "", "text": text])
        } else {
            act("send", ["text": text])
        }
        draft = ""
        writing = false
    }
}
