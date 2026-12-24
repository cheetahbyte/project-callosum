import SwiftUI

struct Sample: Decodable {
    let assistants: [Assistant]
    let chats: [Chat]
}

struct Assistant: Decodable, Identifiable {
    let id, name, color: String
    var tint: Color { Color(hex: color) }
}

struct Chat: Decodable, Identifiable {
    enum State: String, Decodable { case idle, waiting, working, failed, done }

    let id: String
    var title: String
    let project, assistant: String
    var state: State
    var status, preview: String
    var messages: [Message]
    var question: Question?
}

struct Message: Decodable, Identifiable {
    enum Kind: String, Decodable { case date, mine, reply, work, note, failure }
    enum CodingKeys: CodingKey { case kind, text, detail, chat }

    let id = UUID()
    let kind: Kind
    let text: String
    var detail = ""
    var chat = ""
}

struct Question: Decodable {
    let text: String
    let options: [Option]
}

struct Option: Decodable, Identifiable {
    let label, reason, step, reply: String
    var id: String { label }
}

@Observable final class Store {
    let assistants: [Assistant]
    var chats: [Chat]
    var path: [String] = []

    init(_ sample: Sample) {
        assistants = sample.assistants
        chats = sample.chats
        if let open = UserDefaults.standard.string(forKey: "open"), chats.contains(where: { $0.id == open }) { path = [open] }
    }

    var projects: [String] {
        chats.reduce(into: []) { if !$1.project.isEmpty && !$0.contains($1.project) { $0.append($1.project) } }
    }

    func assistant(of chat: Chat) -> Assistant? { assistants.first { $0.id == chat.assistant } }
    func tint(of chat: Chat) -> Color { assistant(of: chat)?.tint ?? Color(hex: "#0485FF") }

    func newChat(in project: String) {
        let chat = Chat(id: UUID().uuidString, title: "New chat", project: project, assistant: "", state: .done, status: "Now", preview: "No messages yet", messages: [])
        chats.insert(chat, at: chats.firstIndex { $0.project == project } ?? chats.count)
        path = [chat.id]
    }

    func send(_ text: String, to id: String) {
        guard let i = chats.firstIndex(where: { $0.id == id }) else { return }
        let option = chats[i].question?.options.first { $0.label == text }
        let before = chats[i]
        let reply = option?.reply ?? "This is a design mock, so nobody is reading this yet."
        withAnimation(.snappy) {
            if before.messages.isEmpty { chats[i].title = text }
            chats[i].messages.append(Message(kind: .mine, text: text))
            chats[i].question = nil
            chats[i].state = .working
            chats[i].status = before.project.isEmpty ? "Working" : "Now"
            chats[i].preview = option?.step ?? "Thinking"
        }
        Task { @MainActor in
            try? await Task.sleep(for: .seconds(2.6))
            guard let i = chats.firstIndex(where: { $0.id == id }) else { return }
            withAnimation(.snappy) {
                if before.assistant.isEmpty { chats[i].messages.append(Message(kind: .note, text: "Worked for 3s")) }
                chats[i].messages.append(Message(kind: .reply, text: reply))
                let working = before.state == .working
                chats[i].state = working ? .working : before.project.isEmpty ? .idle : .done
                chats[i].status = working ? before.status : "Now"
                chats[i].preview = working ? before.preview : reply
            }
        }
    }
}

extension Color {
    init(hex: String) {
        let v = UInt32(hex.dropFirst(), radix: 16) ?? 0
        self.init(red: Double(v >> 16 & 255) / 255, green: Double(v >> 8 & 255) / 255, blue: Double(v & 255) / 255)
    }

    init(light: UInt32, dark: UInt32) {
        self.init(uiColor: UIColor { traits in
            let v = traits.userInterfaceStyle == .dark ? dark : light
            return UIColor(red: CGFloat(v >> 16 & 255) / 255, green: CGFloat(v >> 8 & 255) / 255, blue: CGFloat(v & 255) / 255, alpha: 1)
        })
    }

    static let reply = Color(light: 0xF1F1F2, dark: 0x2A2B2C)
}
