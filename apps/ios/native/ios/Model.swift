import SwiftUI

struct AppState: Decodable {
    enum Phase: String, Decodable { case unpaired, connecting, ready, offline, refused }

    var phase = Phase.connecting
    var host = ""
    var problem = ""
    var outdated = false
    var assistants: [Assistant] = []
    var looks: [String: Look] = [:]
    var chats: [Chat] = []
    var open: OpenChat?

    init() {}

    init(json: [String: Any]) throws {
        let decoder = JSONDecoder()
        decoder.keyDecodingStrategy = .convertFromSnakeCase
        decoder.dateDecodingStrategy = .custom { decoder in
            let text = try decoder.singleValueContainer().decode(String.self)
            let whole = text.replacing(#/\.\d+/#, with: "")
            return try Date(whole, strategy: .iso8601)
        }
        self = try decoder.decode(AppState.self, from: JSONSerialization.data(withJSONObject: json))
    }
}

struct Assistant: Decodable, Identifiable {
    let id, name: String
}

struct Look: Decodable {
    let bubble, ink, mascot: String
}

enum ChatState: String, Decodable { case none = "", idle, waiting, working, failed, done }

struct Chat: Decodable, Identifiable {
    let id, title, project, assistant, preview: String
    let state: ChatState
    let updated: Date
}

struct OpenChat: Decodable {
    let id: String
    let loading, working, stopping, canSend: Bool
    let messages: [Message]
    let activity, problem, unsent: String
    let questions: [Question]
}

struct Message: Decodable, Identifiable {
    enum Kind: String, Decodable { case date, mine, reply, work, note, failure }

    let id, text, detail, chat: String
    let kind: Kind
    let state: ChatState
    let at: Date?
}

struct Question: Decodable, Identifiable {
    struct Option: Decodable, Identifiable {
        let id, label: String
        let preview: String?
    }

    let id, question: String
    let options: [Option]
    let recommended, reason, project: String?
    let sending: Bool
    let problem: String
}

@MainActor @Observable final class Model {
    private(set) var state = AppState()
    var path: [String] = [] {
        didSet {
            guard path.last != oldValue.last else { return }
            if let chat = path.last { act("open", ["chat": chat]) } else { act("close") }
        }
    }

    nonisolated init() {}

    func take(_ next: AppState) {
        let quick = next.open?.messages.count == state.open?.messages.count
        withAnimation(quick ? nil : .snappy) { state = next }
        if next.phase == .unpaired { path = [] }
    }

    func chat(_ id: String) -> Chat? { state.chats.first { $0.id == id } }
    func assistant(_ id: String) -> Assistant? { state.assistants.first { $0.id == id } }
    func tint(_ assistant: String) -> Color { state.looks[assistant].map { Color(hex: $0.bubble) } ?? .callosum }
    func ink(_ assistant: String) -> Color { state.looks[assistant].map { Color(hex: $0.ink) } ?? .white }
}

extension Color {
    init(hex: String) {
        let v = UInt32(hex.dropFirst(), radix: 16) ?? 0
        self.init(red: Double(v >> 16 & 255) / 255, green: Double(v >> 8 & 255) / 255, blue: Double(v & 255) / 255)
    }

    static let callosum = Color(hex: "#0485FF")
    static let reply = Color(uiColor: UIColor { $0.userInterfaceStyle == .dark ? UIColor(white: 0.17, alpha: 1) : UIColor(white: 0.945, alpha: 1) })
}

extension Date {
    var shortLabel: String {
        if timeIntervalSince1970 < 0 { return "" }
        let calendar = Calendar.current
        if calendar.isDateInToday(self) { return formatted(date: .omitted, time: .shortened) }
        if calendar.isDateInYesterday(self) { return "Yesterday" }
        if timeIntervalSinceNow > -6 * 86400 { return formatted(.dateTime.weekday(.wide)) }
        return formatted(.dateTime.day().month(.abbreviated))
    }

    var longLabel: String {
        let time = formatted(date: .omitted, time: .shortened)
        let calendar = Calendar.current
        if calendar.isDateInToday(self) { return "Today \(time)" }
        if calendar.isDateInYesterday(self) { return "Yesterday \(time)" }
        if timeIntervalSinceNow > -6 * 86400 { return "\(formatted(.dateTime.weekday(.wide))) \(time)" }
        return formatted(.dateTime.day().month(.wide)) + " \(time)"
    }
}
