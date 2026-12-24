import CallosumKit
import SwiftUI

/// Store-wide rather than checkout-scoped: several projects may be waiting in
/// the same assistant chat, including while another chat is selected.
struct UserQuestions: ViewModifier {
    let executable: URL?
    @State private var waiting: [UserQuestion] = []
    @State private var showing = false
    @State private var loadError: String?
    @State private var submissionError: String?

    private var command: Callosum? {
        executable.map { Callosum(executable: $0, checkout: FileManager.default.homeDirectoryForCurrentUser) }
    }

    func body(content: Content) -> some View {
        content
            .toolbar {
                if !waiting.isEmpty {
                    Button { submissionError = nil; showing = true } label: {
                        Label("Questions (\(waiting.count))", systemImage: "questionmark.bubble")
                    }
                    .help("Review questions waiting for your answer")
                }
            }
            .sheet(isPresented: $showing) {
                VStack(alignment: .leading, spacing: 16) {
                    HStack {
                        Text("Questions").font(.title2.bold())
                        Spacer()
                        Button("Done") { showing = false }.keyboardShortcut(.cancelAction)
                    }
                    if let loadError { Text(loadError).foregroundStyle(.secondary) }
                    if let submissionError { Text(submissionError).foregroundStyle(.red).textSelection(.enabled) }
                    if waiting.isEmpty {
                        Text("No questions waiting for an answer.").foregroundStyle(.secondary)
                        Spacer()
                    } else {
                        ScrollView {
                            VStack(alignment: .leading, spacing: 20) {
                                ForEach(waiting) { question in
                                    if let command {
                                        UserQuestionForm(question: question, command: command) { error in
                                            submissionError = error
                                            if error == nil { waiting.removeAll { $0.id == question.id } }
                                        }
                                    }
                                    Divider()
                                }
                            }
                        }
                    }
                }
                .padding(24)
                .frame(minWidth: 620, idealWidth: 720, minHeight: 420)
            }
            .task(id: executable) {
                waiting = []
                showing = false
                loadError = nil
                guard let command else { return }
                while !Task.isCancelled {
                    do {
                        let latest = try await command.userQuestions()
                        guard !Task.isCancelled else { return }
                        waiting = latest
                        loadError = nil
                    } catch {
                        guard !Task.isCancelled else { return }
                        loadError = "Couldn’t refresh questions. Retrying…"
                    }
                    try? await Task.sleep(for: .seconds(2))
                }
            }
    }
}

private struct UserQuestionForm: View {
    let question: UserQuestion
    let command: Callosum
    let onResult: (String?) -> Void
    @State private var choice: String?
    @State private var custom = ""
    @State private var submitting = false

    private var answer: UserQuestionAnswer? {
        if let choice { return .option(choice) }
        let text = custom.trimmingCharacters(in: .whitespacesAndNewlines)
        return text.isEmpty || text.utf8.count > 4000 ? nil : .custom(text)
    }

    var body: some View {
        VStack(alignment: .leading, spacing: 12) {
            Text([question.assistant, question.project].compactMap { $0 }.joined(separator: " · "))
                .font(.subheadline).foregroundStyle(.secondary)
                .help("Originating chat: \(question.conversationID)")
            Text(question.question).font(.headline).textSelection(.enabled)
            if question.options.contains(where: { $0.preview != nil }) {
                ScrollView(.horizontal) {
                    HStack(alignment: .top, spacing: 16) {
                        ForEach(question.options) { option in
                            VStack(alignment: .leading, spacing: 6) {
                                Text(option.label).fontWeight(.semibold)
                                Text(option.preview ?? "No preview").foregroundStyle(.secondary)
                                    .textSelection(.enabled)
                            }
                            .frame(width: 180, alignment: .leading)
                        }
                    }
                }
            }
            Picker("Answer", selection: $choice) {
                Text("Write your own").tag(nil as String?)
                ForEach(question.options) { option in
                    Text(option.label + (option.id == question.recommended ? " (Recommended)" : ""))
                        .tag(Optional(option.id))
                }
            }
            if let reason = question.reason {
                Text(reason).foregroundStyle(.secondary).textSelection(.enabled)
            }
            if choice == nil {
                TextField("Your answer", text: $custom, axis: .vertical).lineLimit(2...5)
                if custom.trimmingCharacters(in: .whitespacesAndNewlines).utf8.count > 4000 {
                    Text("Shorten your answer to 4,000 bytes or less.").foregroundStyle(.secondary)
                }
            }
            Button(submitting ? "Sending…" : "Send Answer") {
                guard let answer else { return }
                submitting = true
                Task {
                    defer { submitting = false }
                    do {
                        try await command.answerUserQuestion(question, with: answer)
                        onResult(nil)
                    } catch {
                        onResult(error.localizedDescription)
                    }
                }
            }
            .buttonStyle(.borderedProminent)
            .disabled(answer == nil || submitting)
        }
    }
}
