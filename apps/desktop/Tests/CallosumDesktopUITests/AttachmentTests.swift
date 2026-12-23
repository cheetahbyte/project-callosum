import AppKit
@testable import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

@MainActor
@Suite struct AttachmentTests {
    private func board() -> NSPasteboard { NSPasteboard(name: .init("callosum-test-\(UUID().uuidString)")) }

    @Test func copiedFilesAreAttachedAndTextIsLeftToTheField() throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let file = fixture.root.appendingPathComponent("notes.txt")
        try Data("x".utf8).write(to: file)
        let board = board()
        defer { board.releaseGlobally() }

        board.clearContents()
        board.writeObjects([file as NSURL])
        #expect(AttachmentSource.files(on: board).map(\.path) == [file.path])

        board.clearContents()
        board.setString("just text", forType: .string)
        #expect(AttachmentSource.files(on: board).isEmpty)
    }

    @Test func aCopiedImageBecomesAPrivateFile() throws {
        let board = board()
        defer { board.releaseGlobally() }
        let bitmap = try #require(NSBitmapImageRep(bitmapDataPlanes: nil, pixelsWide: 2, pixelsHigh: 2, bitsPerSample: 8,
                                                   samplesPerPixel: 4, hasAlpha: true, isPlanar: false,
                                                   colorSpaceName: .deviceRGB, bytesPerRow: 0, bitsPerPixel: 0))
        board.clearContents()
        board.setData(bitmap.tiffRepresentation, forType: .tiff)

        let file = try #require(AttachmentSource.files(on: board).first)
        defer { try? FileManager.default.removeItem(at: file.deletingLastPathComponent()) }
        #expect(try Data(contentsOf: file).starts(with: [0x89, 0x50, 0x4E, 0x47]))
        let folder = try FileManager.default.attributesOfItem(atPath: file.deletingLastPathComponent().path)
        #expect(folder[.posixPermissions] as? Int == 0o700)
    }

    @Test func onlyRegularFilesAreAddedOnceUpToTheLimit() throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let files = try (0..<12).map { index in
            let url = fixture.root.appendingPathComponent("\(index).txt")
            try Data("x".utf8).write(to: url)
            return url
        }
        var attachments: [URL] = []
        AttachmentSource.add([fixture.checkout, files[0], files[0]], to: &attachments)
        #expect(attachments == [files[0]])
        AttachmentSource.add(files, to: &attachments)
        #expect(attachments == Array(files.prefix(10)))
    }

    @Test func aSavedTurnShowsTheKeptCopy() throws {
        let turn = try JSONDecoder().decode(Turn.self, from: Data(#"""
        {"run_id":"a","prompt":"look","steering":[],"outcome":"completed","answer":"ok",
         "attachments":[{"name":"shot.png","mime":"image/png","size":3,"path":"/data/attachments/abc/shot.png","image":true}]}
        """#.utf8))
        let original = URL(fileURLWithPath: "/Users/me/shot.png")
        #expect(SentAttachment.of(saved: turn, sending: [original]).map(\.url.path) == ["/data/attachments/abc/shot.png"])
        #expect(SentAttachment.of(saved: nil, sending: [original]).map(\.name) == ["shot.png"])
    }

    @Test func eachComposerKeepsItsOwnFilesAndSendsThem() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        try fixture.write("", to: "host")
        try fixture.write("invalid_request", to: "start.mode")
        try fixture.bridge()
        let model = AppModel(defaults: UserDefaults(suiteName: "callosum-attach-\(UUID().uuidString)")!,
                             environment: ["PATH": "", "CALLOSUM_BIN": try fixture.script("callosum", #"""
            case "$1" in
              read) echo '{"version":1,"conversations":[],"threads":[],"runs":[],"truncated":false}'; exit 0 ;;
              host) exec '\#(fixture.root.path)/bridge' ;;
            esac
            for arg in "$@"; do printf '%s\n' "$arg"; done > '\#(fixture.root.path)/sent'
            echo 'callosum: refused' >&2
            exit 1
            """#).path])
        let file = fixture.root.appendingPathComponent("a.txt")
        await model.selectCheckout(Checkout(path: fixture.checkout.path), detail: .conversation("one")).value
        model.attachments = [file]
        await model.newConversation().value
        #expect(model.attachments.isEmpty)
        model.attachments = [file]
        model.draft = "Look"
        await model.requestFollowUp()?.value
        let request = try #require(fixture.bridgeRequests().first { $0["op"] == AnyHashable("start") })
        #expect(request["attachments"] == AnyHashable([file.path]))
        #expect(request["prompt"] == AnyHashable("Look") && request["conversation_id"] == nil)
        #expect(model.attachments == [file], "a refused message returns whole")
        #expect(model.draft == "Look")
    }
}
