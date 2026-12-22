import AppKit
@testable import CallosumDesktopUI
import Foundation
import SwiftUI
import Testing

@Suite struct AssistantMarkdownTests {
    @MainActor @Test func selectionContinuesThroughHeadingsAndLists() throws {
        let source = "First.\n\nSecond.\n\n### The vision\n\n- **Agency**\n- Connectivity\n\n### Architecture\n\nLast."
        let blocks = AssistantMarkdown(source).regions
        try #require(blocks.count == 1)
        guard case let .text(text) = blocks[0] else {
            Issue.record("Expected one continuous selection")
            return
        }
        #expect(String(text.characters) == "First.\n\nSecond.\n\nThe vision\n\n• Agency\n• Connectivity\n\nArchitecture\n\nLast.")
        #expect(text.runs.contains { $0.inlinePresentationIntent?.contains(.stronglyEmphasized) == true })
    }

    @Test func oneSelectionSpansFormattedParagraphs() throws {
        let source = "First **paragraph**.\n\nSecond [link](https://example.com).\n\nThird."
        let blocks = AssistantMarkdownDocument(source).blocks
        try #require(blocks.count == 1)
        guard case let .prose(text) = blocks[0] else {
            Issue.record("Expected selectable prose")
            return
        }
        #expect(String(text.characters) == "First paragraph.\n\nSecond link.\n\nThird.")
        #expect(text.runs.contains { $0.inlinePresentationIntent?.contains(.stronglyEmphasized) == true })
        #expect(text.runs.compactMap(\.link) == [URL(string: "https://example.com")!])
    }

    @Test func onlyWebLinksAreInteractiveAndImagesBecomeText() throws {
        let source = "[web](https://example.com) [file](file:///tmp/x) [app](callosum:open) "
            + "[relative](./note) [nohost](https:note) ![alt](https://example.com/remote.png)"
        guard case let .prose(text) = try #require(AssistantMarkdownDocument(source).blocks.first) else {
            Issue.record("Expected prose with link labels")
            return
        }
        #expect(String(text.characters) == "web file app relative nohost alt")
        #expect(text.runs.compactMap(\.link) == [URL(string: "https://example.com")!])
        #expect(text.runs.allSatisfy { $0.imageURL == nil })
    }

    @Test(arguments: [true, false])
    func oversizedAnswersStaySelectableAsUnmodifiedLiteralText(byteLimitExceeded: Bool) {
        let source = byteLimitExceeded
            ? "# Title\n" + String(repeating: "字", count: 25_000)
            : String(repeating: "- item\n", count: 600)
        let blocks = AssistantMarkdownDocument(source).blocks
        guard case let .literal(text) = blocks.first else {
            Issue.record("Expected the literal fallback, not partial Markdown")
            return
        }
        #expect(blocks.count == 1)
        #expect(text == source)
    }

    @Test func pipeTablesKeepColumnAlignmentCellContentAndFollowingProse() {
        let source = "| Key | Count | Status |\n| :--- | ---: | :---: |\n| a\\|b | 2 | **OK** |\nAfter."
        let blocks = AssistantMarkdownDocument(source).blocks
        guard case let .table(columns, header, rows) = blocks.first else {
            Issue.record("Expected a pipe table")
            return
        }
        #expect(columns == [.leading, .trailing, .center])
        #expect(header == ["Key", "Count", "Status"])
        #expect(rows.map { $0.map { String($0.characters) } } == [["a|b", "2", "OK"]])
        #expect(rows.first?.last?.runs.first?.inlinePresentationIntent == .stronglyEmphasized)
        #expect(blocks.dropFirst() == [.prose("After.")])
    }

    @MainActor @Test func tableRowsGrowToFitWrappedCells() {
        func height(_ cell: String) -> CGFloat {
            let answer = AssistantMarkdown("| Finding | Implication |\n| --- | --- |\n| \(cell) | Short |")
            return NSHostingController(rootView: answer).sizeThatFits(in: CGSize(width: 700, height: 2_000)).height
        }
        let oneLine = height("Weak assertions")
        let wrapped = height("Weak assertions miss significant numbers of bugs in applications")
        #expect(wrapped >= oneLine + 13) // At least one more line of 13 pt text.
    }

    @MainActor @Test func paragraphGapIsSmallerThanABlankLine() {
        func height(_ source: String) -> CGFloat {
            NSHostingController(rootView: AssistantMarkdown(source))
                .sizeThatFits(in: CGSize(width: 700, height: 2_000)).height
        }
        let line = height("One\nTwo") - height("One")
        let gap = height("One\n\nTwo") - height("One\nTwo")
        #expect(gap > 0)
        #expect(gap < line * 0.8)
    }

    @Test func pipeTextWithoutAValidSeparatorRemainsProse() {
        let source = "A | B\n:-- | not a divider\nLeft | Right"
        #expect(AssistantMarkdownDocument(source).blocks == [.prose(AttributedString(source))])
    }

    @Test func originalMascotUsesCustomPathAndEyes() {
        let source = ##"{"name":"Nimbus","body":{"path":"M20 60 Q6 30 35 25 Q50 8 70 25 Q94 25 90 60 Q85 90 50 85 Q15 90 20 60 Z"},"eyes":{"x":50,"y":45,"spacing":18,"scale":1.1},"material":"fluffy","color":"#8b5cf6"}"##
        let block = AssistantMarkdownDocument("```avatar\n" + source + "\n```").blocks.first
        guard case let .avatar(look, text) = block else {
            Issue.record("Expected an original mascot preview")
            return
        }
        #expect(look.shape == "custom")
        #expect(look.name == "Nimbus")
        #expect(look.eyes?.spacing == 18)
        #expect(look.eyes?.scale == 1.1)
        #expect(look.body?.path.hasPrefix("M20 60 Q6") == true)
        #expect(text == source + "\n")
        for invalid in [source.replacing("50,", with: "1,"), source.replacing("1.1", with: "0.01"),
                        source.replacing("M20", with: "<svg>M20"), source.replacing(" Z", with: ""),
                        source.replacing("Nimbus", with: "<script>"), source.replacing("fluffy", with: "shader")] {
            let answer = "```avatar\n" + invalid + "\n```"
            #expect(AssistantMarkdownDocument(answer).blocks == [.code(language: "avatar", contents: invalid + "\n")])
        }
    }

    @Test func onlyCompleteValidAvatarProposalsGetPreviews() throws {
        let json = ##"{"shape":"sprout","material":"glass","color":"#02AABB"}"##
        let partial = "```avatar\n" + json + "\n"
        #expect(AssistantMarkdownDocument(partial).blocks == [.code(language: "avatar", contents: json + "\n")])
        guard case let .avatar(look, source) = AssistantMarkdownDocument(partial + "```").blocks.first else {
            Issue.record("Expected avatar preview")
            return
        }
        #expect(look.shape == "sprout" && look.material == "glass" && look.color == "#02aabb")
        #expect(source == json + "\n")
        for invalid in ["{}", json.replacing("glass", with: "paper"), json.replacing("sprout", with: "other"),
                        json.replacing("#02AABB", with: "#zz0011"), json.replacing("{", with: #"{"id":"other","#)] {
            let answer = "```avatar\n" + invalid + "\n```"
            #expect(AssistantMarkdownDocument(answer).blocks == [.code(language: "avatar", contents: invalid + "\n")])
        }
    }

    @Test func onlyClosedMermaidFencesBecomeDiagrams() {
        let body = "flowchart TD\r\n    A --> B  \r\n"
        let partial = "~~~Mermaid\r\n" + body
        #expect(AssistantMarkdownDocument(partial).blocks == [.code(language: "Mermaid", contents: body)])
        #expect(AssistantMarkdownDocument(partial + "~~~").blocks == [.mermaid(body)])
    }

    @Test func rendersFlowchartLocallyAndRejectsUnsupportedSyntax() async throws {
        let source = "flowchart TD\n  A[Start] --> B[Finish]"
        for dark in [false, true] {
            let image = try #require(await DiagramRenderer.shared.render(source, dark: dark))
            #expect(image.height > image.width)
        }
        #expect(await DiagramRenderer.shared.render("not a diagram", dark: false) == nil)
    }

    @Test func diagramsHaveNoWideEmptyMargin() async throws {
        let image = try #require(await DiagramRenderer.shared.render("flowchart LR\n  A[You] --> B[Tools]", dark: true))
        #expect(image.height < 100) // 2x pixels; the library's default margin alone is 160
    }

    @Test(arguments: ["swift", "go", "ts", "python", "sh", "json", "yaml", "toml", "sql", "css", "html", "mermaid", "diff", "unknown", nil])
    func highlightingNeverChangesTheCode(language: String?) {
        for source in ["", "\"open\\", "/* open", "'", "a\r\n\t# é👩‍👩‍👧 \u{301}\n", "<a href='x'>don't</a>", "$", "${x", "\"\"\"a\\", "+a\n-b\n\n@@"] {
            let tokens = CodeHighlighter.tokens(source, language: language)
            #expect(tokens.map(\.text).joined() == source)
        }
    }

    @Test func highlightsByLanguage() {
        func kinds(_ source: String, _ language: String?) -> [String: CodeHighlighter.Kind] {
            Dictionary(CodeHighlighter.tokens(source, language: language).map { ($0.text, $0.kind) }, uniquingKeysWith: { first, _ in first })
        }
        let swift = kinds("let x = Foo(42) // let\nrun(\"let\")", "Swift")
        #expect(swift["let"] == .keyword)
        #expect(swift["42"] == .number)
        #expect(swift["// let"] == .comment)
        #expect(swift["run"] == .function)
        #expect(swift["\"let\""] == .string)
        let json = kinds(#"{"key": "value"}"#, "json")
        #expect(json["\"key\""] == .property)
        #expect(json["\"value\""] == .string)
        #expect(kinds("url: https://x.y # note", "yaml")["# note"] == .comment)
        #expect(kinds("echo $HOME", "bash")["$HOME"] == .property)
        #expect(kinds("+new", "diff")["+new"] == .added)
        #expect(kinds("let x", nil) == ["let x": .plain])
    }

    @MainActor @Test func copyUsesTheDisplayedDiagramOrOriginalCode() async throws {
        let source = "flowchart LR\n  A --> B  \n"
        let image = try #require(await DiagramRenderer.shared.render(source, dark: false))
        let board = NSPasteboard.withUniqueName()
        defer { board.releaseGlobally() }
        let button = TranscriptCopyButton(title: "Copy diagram", text: source, image: image)
        #expect(button.copy(to: board))
        let data = try #require(board.data(forType: .png))
        let bitmap = try #require(NSBitmapImageRep(data: data))
        #expect(bitmap.pixelsWide == image.width)
        #expect(bitmap.pixelsHigh == image.height)
        #expect(board.string(forType: .string) == nil)
        #expect(TranscriptCopyButton(title: "Copy code", text: source).copy(to: board))
        #expect(board.string(forType: .string) == source)
        #expect(board.data(forType: .png) == nil)
    }

    @Test func fencedCodeKeepsIndentationBlankLinesAndOriginalLineEndings() {
        let source = "````swift\r\n\tlet x = 1  \r\n\r\n```\r\n`````\r\nAfter."
        #expect(AssistantMarkdownDocument(source).blocks == [
            .code(language: "swift", contents: "\tlet x = 1  \r\n\r\n```\r\n"), .prose("After.")
        ])
    }

    @Test func unfinishedFenceCanDisplayStreamingCodeWithoutDroppingText() {
        let source = "~~~sh\n  printf x\n\n"
        #expect(AssistantMarkdownDocument(source).blocks == [.code(language: "sh", contents: "  printf x\n\n")])
        #expect(AssistantMarkdownDocument("```sw").blocks == [.prose("```sw")])
    }

    @Test func indentedListContinuationStaysInItsItem() {
        let source = "1. First line\n   continuation  \n   - Child\n2. Next item"
        #expect(AssistantMarkdownDocument(source).blocks == [
            .listItem(indent: 0, marker: "1.", text: "First line\ncontinuation  "),
            .listItem(indent: 3, marker: "•", text: "Child"),
            .listItem(indent: 0, marker: "2.", text: "Next item")
        ])
    }

    @Test func headingsAndListItemsKeepOrderAndNesting() {
        let source = "## Summary\n\n3. First\n   - Nested\n4. Second\n\nThen prose."
        #expect(AssistantMarkdownDocument(source).blocks == [
            .heading(level: 2, text: "Summary"), .gap(1),
            .listItem(indent: 0, marker: "3.", text: "First"),
            .listItem(indent: 3, marker: "•", text: "Nested"),
            .listItem(indent: 0, marker: "4.", text: "Second"), .gap(1),
            .prose("Then prose.")
        ])
    }

    @Test func proseKeepsWhitespaceAndRendersInlineStyles() throws {
        let document = AssistantMarkdownDocument("  Hello **world** and *friends*.\nUse `x  +  y`.  ")
        let block = try #require(document.blocks.first)
        guard case let .prose(text) = block else {
            Issue.record("Expected one prose block")
            return
        }
        #expect(document.blocks.count == 1)
        #expect(String(text.characters) == "  Hello world and friends.\nUse x  +  y.  ")
        #expect(text.runs.contains { $0.inlinePresentationIntent == .stronglyEmphasized })
        #expect(text.runs.contains { $0.inlinePresentationIntent == .emphasized })
        #expect(text.runs.contains { $0.inlinePresentationIntent == .code })
    }
}
