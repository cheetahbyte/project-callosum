import AppKit
@testable import CallosumDesktopUI
import CallosumKit
import Foundation
import SwiftUI
import Testing

@Suite(.timeLimit(.minutes(1))) @MainActor struct TurnEvidenceTests {
    /// Serves one chat with a turn that used a desktop and one that did not, as
    /// this Mac's own (`local`) or as the host's (`host`). Each owner keeps
    /// its own screenshots `<owner>-<run>-<operation>.png` in the fixture root.
    private func tool(_ f: Fixture) throws -> URL {
        try f.script("callosum", #"""
            root='\#(f.root.path)'
            if [ "$1" = host ]; then
              /bin/cat > /dev/null
              [ "$2 $3 $4" = 'assistant --credential-file -' ] || exit 8
              owner=host; op=$5; shift 5
              if [ "$op" != list ]; then [ "$1" = ada ] || exit 1; shift; fi
            elif [ "$1 $2" = 'assistant chat-show' ]; then
              owner=local; op=chat-show; shift 3
            else
              owner=local; op=$2; shift 2
            fi
            echo "$owner $op $*" >> "$root/calls"
            case "$op" in
            chat-show)
              echo '{"version":1,"id":"c","turns":[{"run_id":"run-1","prompt":"Test it","steering":[],"outcome":"completed","answer":"Works","activity":["shell","computer_desktop"]},{"run_id":"run-2","prompt":"Thanks","steering":[],"outcome":"completed","answer":"Sure","activity":["shell"]}]}' ;;
            screenshots)
              [ ! -f "$root/offline" ] || { echo 'callosum: unreachable' >&2; exit 1; }
              printf '{"version":1,"run_id":"%s","screenshots":[' "$1"
              sep=''
              for n in 1 2 3 4 5 6; do
                [ -f "$root/$owner-$1-op$n.png" ] || continue
                printf '%s{"operation_id":"op%s","size":1,"captured_at":"2026-12-22T10:00:0%sZ"}' "$sep" "$n" "$n"; sep=,
              done
              echo ']}' ;;
            screenshot) /bin/cat "$root/$owner-$1-$2.png" ;;
            *) exit 8 ;;
            esac
            """#)
    }

    private func png(width: Int) throws -> Data {
        let bitmap = try #require(NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: width, pixelsHigh: 2, bitsPerSample: 8,
                                                   samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
                                                   colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0))
        return try #require(bitmap.representation(using: .png, properties: [:]))
    }

    private func calls(_ f: Fixture, _ op: String) throws -> [String] {
        try String(contentsOf: f.root.appendingPathComponent("calls"), encoding: .utf8)
            .split(separator: "\n").map(String.init).filter { $0.split(separator: " ")[1] == op }
    }

    /// A chat as it is after the app was reopened: nothing but its saved turns.
    private func reopened(_ f: Fixture, onHost: Bool) async throws -> StandaloneAssistantChat {
        let executable = try tool(f)
        let ada = Assistant(id: "ada", name: "Ada", created: .now)
        let owner: StandaloneAssistantChat.Owner = onHost
            ? .host("box:1", PersonalHostCommand(executable: executable, credential: Data("{}".utf8)))
            : .local(Callosum(executable: executable, checkout: f.checkout))
        let chat = StandaloneAssistantChat(assistant: ada, owner: owner, activeAssistants: { [ada] })
        await chat.reload().value
        return chat
    }

    @Test(arguments: [false, true])
    func aReopenedChatShowsItsTurnsScreenshotsFromTheirOwnerOnDemand(onHost: Bool) async throws {
        let f = try Fixture()
        defer { f.remove() }
        let (own, other) = onHost ? ("host", "local") : ("local", "host")
        let image = try png(width: 3)
        try image.write(to: f.root.appendingPathComponent("\(own)-run-1-op1.png"))
        try png(width: 5).write(to: f.root.appendingPathComponent("\(other)-run-1-op1.png"))
        let chat = try await reopened(f, onHost: onHost)
        let rows = chat.transcript.compactMap(\.saved).map {
            TurnScreenshots(runID: $0.runID, tools: TranscriptAnswer(saved: $0).tools, source: chat.evidence)
        }
        #expect(rows.map { $0?.runID } == ["run-1", nil], "only the turn that used a desktop offers screenshots")
        #expect(try calls(f, "screenshots").isEmpty, "nothing is read before the user asks")

        let row = try #require(rows[0])
        let evidence = TurnEvidence()
        await evidence.load(runID: row.runID, from: row.source)
        #expect(evidence.images["op1"]?.value == image)
        #expect(try calls(f, "screenshot") == ["\(own) screenshot run-1 op1"], "the other owner is never asked")

        if onHost {
            chat.stopAll() // its host was removed
            #expect(chat.evidence == nil)
        }
    }

    @Test func anExpandedRowDrawsTheSavedImage() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let bitmap = try #require(NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: 200, pixelsHigh: 100, bitsPerSample: 8,
                                                   samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
                                                   colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0))
        for x in 0..<200 { for y in 0..<100 { bitmap.setColor(NSColor(deviceRed: 1, green: 0, blue: 1, alpha: 1), atX: x, y: y) } }
        try #require(bitmap.representation(using: .png, properties: [:])).write(to: f.root.appendingPathComponent("local-run-1-op1.png"))
        let source = try #require(try await reopened(f, onHost: false).evidence)
        var row = try #require(TurnScreenshots(runID: "run-1", tools: [TurnEvidence.tool], source: source))
        row.startsExpanded = true
        _ = NSApplication.shared
        let view = NSHostingView(rootView: row.frame(width: 400, height: 300, alignment: .topLeading))
        // Off screen, and without activating the test process.
        let window = NSWindow(contentRect: NSRect(x: -5000, y: -5000, width: 400, height: 300), styleMask: .borderless,
                              backing: .buffered, defer: false)
        window.isReleasedWhenClosed = false
        window.contentView = view
        window.orderFrontRegardless()
        defer { window.orderOut(nil) }
        func magenta() throws -> Int {
            let drawn = try #require(view.bitmapImageRepForCachingDisplay(in: view.bounds))
            view.cacheDisplay(in: view.bounds, to: drawn)
            var count = 0
            for x in stride(from: 0, to: drawn.pixelsWide, by: 8) {
                for y in stride(from: 0, to: drawn.pixelsHigh, by: 8) {
                    guard let color = drawn.colorAt(x: x, y: y) else { continue }
                    if color.redComponent > 0.8, color.greenComponent < 0.4, color.blueComponent > 0.8 { count += 1 }
                }
            }
            return count
        }
        let deadline = ContinuousClock.now + .seconds(10)
        while try magenta() < 50, ContinuousClock.now < deadline { try await Task.sleep(for: .milliseconds(50)) }
        #expect(try magenta() >= 50)
    }

    @Test func theLatestComeFirstAndEarlierOnesOnlyOnRequest() async throws {
        let f = try Fixture()
        defer { f.remove() }
        for n in 1...6 { try png(width: n).write(to: f.root.appendingPathComponent("local-run-1-op\(n).png")) }
        let source = try #require(try await reopened(f, onHost: false).evidence)
        let evidence = TurnEvidence()
        await evidence.load(runID: "run-1", from: source)
        #expect(evidence.visible.map(\.id) == ["op3", "op4", "op5", "op6"])
        #expect(evidence.hidden == 2)
        #expect(evidence.images.count == 4)
        evidence.showEarlier()
        await evidence.load(runID: "run-1", from: source)
        #expect(evidence.visible.count == 6 && evidence.hidden == 0)
        #expect(evidence.images.values.allSatisfy { $0.value != nil })
        #expect(try calls(f, "screenshot").count == 6, "no image is read twice")
        #expect(try calls(f, "screenshots").count == 1)
    }

    @Test func aFailureIsShownAndTryingAgainReadsWhatIsMissing() async throws {
        let f = try Fixture()
        defer { f.remove() }
        try f.write("", to: "offline")
        try png(width: 1).write(to: f.root.appendingPathComponent("local-run-1-op1.png"))
        try f.write("broken", to: "local-run-1-op2.png")
        let source = try #require(try await reopened(f, onHost: false).evidence)
        let evidence = TurnEvidence()
        await evidence.load(runID: "run-1", from: source)
        guard case .failed(let reason) = evidence.screenshots else {
            Issue.record("Expected the failure to be shown")
            return
        }
        #expect(reason.contains("unreachable"))
        try FileManager.default.removeItem(at: f.root.appendingPathComponent("offline"))
        await evidence.load(runID: "run-1", from: source)
        #expect(evidence.images["op1"]?.value != nil)
        guard case .failed? = evidence.images["op2"] else {
            Issue.record("A broken image must not hide the others or look loaded")
            return
        }
        try png(width: 2).write(to: f.root.appendingPathComponent("local-run-1-op2.png"))
        await evidence.load(runID: "run-1", from: source)
        #expect(evidence.images["op2"]?.value != nil)
    }
}
