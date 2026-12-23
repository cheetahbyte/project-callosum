import AppKit
@testable import CallosumDesktopUI
import CallosumKit
import Foundation
import SwiftUI
import Testing
import Vision

@Suite(.serialized) @MainActor struct AssistantChatVisibilityTests {
    enum History: CaseIterable {
        case short, tallFirst, tallLast, long

        var paragraphs: [Int] {
            switch self {
            case .short: [1]
            case .tallFirst: [150, 1, 1, 1, 1]
            case .tallLast: [1, 1, 1, 1, 150]
            case .long: (0..<80).map { $0 % 9 == 4 ? 60 : 1 + $0 % 3 }
            }
        }
    }

    @Test(arguments: History.allCases, [1, 12])
    func messagesStayVisibleWhileFollowingAReply(history: History, draftLines: Int) async throws {
        let screen = try await ChatScreen(paragraphs: history.paragraphs)
        defer { screen.close() }
        try await screen.expectMessages("opened", following: true)
        try await screen.exchange(draftLines: draftLines) { phase in
            try await screen.expectMessages(phase, following: true)
        }
    }

    @Test(arguments: [History.tallFirst, .tallLast, .long])
    func readingPositionStaysVisibleDuringAReply(history: History) async throws {
        let screen = try await ChatScreen(paragraphs: history.paragraphs)
        defer { screen.close() }
        try await screen.scrollBack()
        let reading = try screen.pixels()
        try await screen.expectMessages("reading", following: false)
        try await screen.exchange { phase in
            try await screen.expectMessages(phase, following: false)
            #expect(ChatScreen.difference(reading, try screen.pixels()) == 0, "\(phase): the text being read moved")
        }
        try await screen.scrollBack()
        #expect(ChatScreen.difference(reading, try screen.pixels()) > 0, "the comparison must notice movement")
    }
}

@MainActor private final class ChatScreen {
    private static let size = NSSize(width: 1000, height: 700)
    private static let column = NSRect(x: 140, y: 20, width: 720, height: 540)

    private let fixture: Fixture
    private let chat: StandaloneAssistantChat
    private let view: NSView
    private let panel: NSPanel
    private let history: [[String: Any]]

    init(paragraphs: [Int]) async throws {
        _ = NSApplication.shared
        fixture = try Fixture()
        history = paragraphs.enumerated().map { index, count in
            Self.turn("run-\(index)", "Question \(index)", Self.answer(count))
        }
        try Self.save(history, to: fixture.root.appendingPathComponent("turns.json"))
        let bin = try fixture.script("callosum", #"""
            root='\#(fixture.root.path)'
            gate() { for n in $(/usr/bin/seq 1 3000); do [ -f "$root/$1" ] && return; /bin/sleep 0.01; done; exit 9; }
            case "$1 $2" in
            'read assistants') echo '{"version":1,"assistants":[{"id":"assistant-ada","name":"Ada","created":"2026-07-12T10:00:00Z"}]}' ;;
            'read project-agent-chats') echo '{"version":1,"agents":[]}' ;;
            'assistant chat-show') /bin/cat "$root/turns.json" ;;
            'assistant chat')
                gate accept
                printf 'conversation=conversation-ada run=run-new\nstate=streaming\n' >&2
                for i in $(/usr/bin/seq 0 39); do
              if [ "$i" = 5 ]; then gate more; fi
              printf 'Paragraph %s with several words in it.\n\n' "$i"
              /bin/sleep 0.01
            done
                gate finish
                /bin/cp "$root/final.json" "$root/turns.json" ;;
            *) exit 2 ;;
            esac
            """#)
        let app = AppModel(defaults: UserDefaults(suiteName: "chat-visibility-\(UUID())")!,
                           environment: ["PATH": "", "CALLOSUM_BIN": bin.path])
        await app.refresh().value
        await app.openStandaloneChat("assistant-ada").value
        chat = try #require(app.standaloneChat)
        // An opaque background gives Vision the same contrast as the window.
        let host = NSHostingView(rootView: StandaloneAssistantChatView(chat: chat, app: app)
            .background(Color.white).environment(\.colorScheme, .light))
        host.sizingOptions = []
        view = host
        panel = NSPanel(contentRect: NSRect(origin: NSPoint(x: 100, y: 100), size: Self.size),
                        styleMask: [.borderless, .nonactivatingPanel], backing: .buffered, defer: false)
        panel.alphaValue = 0
        panel.ignoresMouseEvents = true
        panel.contentView = view
        panel.orderFrontRegardless()
        try await wait { self.findScrollView(in: self.view) != nil }
        try await Task.sleep(for: .milliseconds(300))
    }

    func close() {
        panel.orderOut(nil)
        fixture.remove()
    }

    func exchange(draftLines: Int = 1, check: (String) async throws -> Void) async throws {
        let prompt = (0..<draftLines).map { "Question line \($0)" }.joined(separator: "\n")
        chat.draft = prompt
        try await Task.sleep(for: .milliseconds(300))
        let sending = chat.send()
        try await check("sent")
        try fixture.write("", to: "accept")
        try await wait { self.chat.reply?.answer.contains("Paragraph 4 ") == true }
        try await check("streaming")
        try fixture.write("", to: "more")
        try await wait { self.chat.reply?.answer.contains("Paragraph 39 ") == true }
        try await check("streamed")
        try Self.save(history + [Self.turn("run-new", prompt, Self.answer(40))],
                      to: fixture.root.appendingPathComponent("final.json"))
        try fixture.write("", to: "finish")
        await sending.value
        try #require(chat.turns.value?.last?.runID == "run-new")
        try await check("completed")
    }

    func expectMessages(_ phase: String, following: Bool) async throws {
        try await Task.sleep(for: .milliseconds(200))
        let image = try #require(view.bitmapImageRepForCachingDisplay(in: view.bounds))
        view.cacheDisplay(in: view.bounds, to: image)
        let cg = try #require(image.cgImage)
        let request = VNRecognizeTextRequest()
        request.recognitionLevel = .accurate
        request.recognitionLanguages = ["en-US"]
        request.usesLanguageCorrection = false
        try VNImageRequestHandler(cgImage: cg).perform([request])
        let text = (request.results ?? []).compactMap { $0.topCandidates(1).first?.string }.joined(separator: " ")
        // A blank viewport can still show the composer, indicator or jump button.
        // Match actual message glyphs, not a scroll offset or the presence of a row.
        let expected: String
        switch phase {
        case "sent" where following: expected = "Question line"
        case "streaming" where following: expected = "Paragraph 4 "
        case "streamed" where following, "completed" where following: expected = "Paragraph 39 "
        default: expected = "Paragraph "
        }
        #expect(text.contains(expected), "\(phase): expected \(expected), saw \(text)")
    }

    func scrollBack() async throws {
        let scroll = try scrollView()
        let start = scroll.contentView.bounds.minY
        for _ in 0..<12 {
            let wheel = try #require(CGEvent(scrollWheelEvent2Source: nil, units: .pixel, wheelCount: 1,
                                             wheel1: 120, wheel2: 0, wheel3: 0))
            scroll.scrollWheel(with: try #require(NSEvent(cgEvent: wheel)))
            try await Task.sleep(for: .milliseconds(16))
        }
        try await Task.sleep(for: .milliseconds(300))
        try #require(scroll.contentView.bounds.minY < start - 80, "the wheel must scroll the transcript")
    }

    func pixels() throws -> [UInt8] {
        let image = try #require(view.bitmapImageRepForCachingDisplay(in: view.bounds))
        view.cacheDisplay(in: view.bounds, to: image)
        let data = try #require(image.bitmapData)
        let scale = CGFloat(image.pixelsWide) / view.bounds.width
        let bytes = image.bitsPerPixel / 8
        try #require(bytes == 4)
        let area = Self.column
        var result: [UInt8] = []
        for y in stride(from: Int(area.minY * scale), to: Int(area.maxY * scale), by: 2) {
            for x in stride(from: Int(area.minX * scale), to: Int(area.maxX * scale), by: 2) {
                let pixel = data + y * image.bytesPerRow + x * bytes
                result.append(contentsOf: UnsafeBufferPointer(start: pixel, count: bytes))
            }
        }
        return result
    }

    static func difference(_ before: [UInt8], _ after: [UInt8]) -> Int {
        guard before.count == after.count else { return max(before.count, after.count) }
        var total = 0
        for index in before.indices where abs(Int(before[index]) - Int(after[index])) > 24 { total += 1 }
        return total
    }

    private func scrollView() throws -> NSScrollView {
        try #require(findScrollView(in: view))
    }

    private func findScrollView(in view: NSView) -> NSScrollView? {
        if let scroll = view as? NSScrollView, scroll.frame.height > 300 { return scroll }
        return view.subviews.lazy.compactMap { self.findScrollView(in: $0) }.first
    }

    private func wait(until condition: () -> Bool) async throws {
        for _ in 0..<1000 where !condition() { try await Task.sleep(for: .milliseconds(10)) }
        try #require(condition())
    }

    private static func answer(_ count: Int) -> String {
        (0..<count).map { "Paragraph \($0) with several words in it." }.joined(separator: "\n\n")
    }

    private static func turn(_ id: String, _ prompt: String, _ answer: String) -> [String: Any] {
        ["run_id": id, "prompt": prompt, "steering": [String](), "outcome": "completed", "answer": answer]
    }

    private static func save(_ turns: [[String: Any]], to url: URL) throws {
        try JSONSerialization.data(withJSONObject: ["version": 1, "id": "conversation-ada", "turns": turns])
            .write(to: url, options: .atomic)
    }
}
