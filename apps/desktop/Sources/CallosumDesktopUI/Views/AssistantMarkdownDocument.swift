import BotMascot
import CallosumKit
import Foundation

/// The renderer's content seam, independent of layout and the pasteboard.
struct AssistantMarkdownDocument {
    enum ColumnAlignment: Equatable { case leading, center, trailing }

    enum Block: Equatable {
        case prose(AttributedString)
        case literal(String)
        case heading(level: Int, text: AttributedString)
        case listItem(indent: Int, marker: String, text: AttributedString)
        case gap(Int)
        case mermaid(String)
        case avatar(AssistantAvatar, String)
        case code(language: String?, contents: String)
        case table(columns: [ColumnAlignment], header: [AttributedString], rows: [[AttributedString]])
    }

    private static func avatar(_ source: String) -> AssistantAvatar? {
        guard let look = AssistantAvatar.proposal(source) else { return nil }
        // The native check knows only version 1. A v2 preview reports what the renderer refuses.
        if look.shape == "custom", look.version == nil, !BotAvatar.isValidDefinition(look.mascotShape) { return nil }
        return look
    }

    let blocks: [Block]

    init(_ source: String) {
        // A stream may rebuild the view for every chunk. Cap Markdown work and the
        // number of potential views, but never cap the selectable answer itself.
        let byteLimit = 64 * 1024
        guard source.utf8.prefix(byteLimit + 1).count <= byteLimit,
              let lines = Self.lines(in: source) else {
            blocks = [.literal(source)]
            return
        }
        var result: [Block] = []
        var paragraphStart: Int?
        var index = 0

        func flushParagraph() {
            guard let start = paragraphStart else { return }
            let end = index == lines.count ? source.endIndex : lines[index - 1].endIndex
            let paragraph = Self.inline(String(source[lines[start].startIndex..<end]))
            // SwiftUI selection stops at a Text boundary. Parse Markdown separately
            // so formatting can't leak across paragraphs, then render them together.
            if result.count >= 2, case let .gap(lines) = result.last,
               case var .prose(text) = result[result.count - 2] {
                result.removeLast(2)
                text.append(AttributedString(String(repeating: "\n", count: lines + 1)))
                text.append(paragraph)
                result.append(.prose(text))
            } else {
                result.append(.prose(paragraph))
            }
            paragraphStart = nil
        }

        while index < lines.count {
            let line = lines[index]
            let indent = Self.indentation(of: line)
            let text = line.drop(while: Self.isPadding)
            if text.isEmpty {
                flushParagraph()
                if case let .gap(count) = result.last {
                    result[result.count - 1] = .gap(count + 1)
                } else {
                    result.append(.gap(1))
                }
            } else if indent <= 3, line.endIndex < source.endIndex, let fence = Fence(text) {
                flushParagraph()
                let start = source.index(after: line.endIndex)
                index += 1
                while index < lines.count, !fence.closes(with: lines[index]) { index += 1 }
                let end = index < lines.count ? lines[index].startIndex : source.endIndex
                let contents = String(source[start..<end])
                if index < lines.count, fence.language?.lowercased() == "mermaid" {
                    result.append(.mermaid(contents))
                } else if index < lines.count, fence.language?.lowercased() == "avatar",
                          let avatar = Self.avatar(contents) {
                    result.append(.avatar(avatar, contents))
                } else {
                    result.append(.code(language: fence.language, contents: contents))
                }
            } else if indent <= 3, let heading = Self.heading(text) {
                flushParagraph()
                result.append(heading)
            } else if indent <= 3, let table = Self.table(in: lines, startingAt: index) {
                flushParagraph()
                result.append(table.block)
                index = table.end
                continue
            } else if let item = Self.listMarker(text) {
                flushParagraph()
                var contents = String(item.text)
                let contentIndent = indent + item.width
                while index + 1 < lines.count {
                    let next = lines[index + 1]
                    let body = next.drop(while: Self.isPadding)
                    guard Self.indentation(of: next) >= contentIndent, !body.isEmpty,
                          Self.listMarker(body) == nil, Fence(body) == nil else { break }
                    contents.append(contentsOf: source[lines[index].endIndex..<next.startIndex])
                    var remaining = contentIndent
                    contents.append(contentsOf: next.drop(while: { character in
                        guard remaining > 0, Self.isPadding(character) else { return false }
                        remaining -= character == "\t" ? 4 : 1
                        return true
                    }))
                    index += 1
                }
                result.append(.listItem(indent: indent, marker: item.marker, text: Self.inline(contents)))
            } else if paragraphStart == nil {
                paragraphStart = index
            }
            index += 1
        }
        flushParagraph()
        blocks = result
    }

    private struct Fence {
        let marker: Character
        let length: Int
        let language: String?

        init?(_ line: Substring) {
            guard let marker = line.first, marker == "`" || marker == "~" else { return nil }
            let length = line.prefix { $0 == marker }.count
            let info = line.dropFirst(length)
            guard length >= 3, marker != "`" || !info.contains("`") else { return nil }
            self.marker = marker
            self.length = length
            let label = info.drop(while: AssistantMarkdownDocument.isPadding).prefix { !$0.isWhitespace }
            language = label.isEmpty ? nil : String(label)
        }

        func closes(with line: Substring) -> Bool {
            let spaces = line.prefix { $0 == " " }.count
            guard spaces <= 3 else { return false }
            let text = line.dropFirst(spaces)
            let markers = text.prefix { $0 == marker }.count
            return markers >= length && text.dropFirst(markers).allSatisfy(AssistantMarkdownDocument.isPadding)
        }
    }

    private static func table(in lines: [Substring], startingAt start: Int) -> (block: Block, end: Int)? {
        guard start + 1 < lines.count, lines[start + 1].contains("-"),
              let header = cells(in: lines[start]), let separator = cells(in: lines[start + 1]),
              header.count == separator.count else { return nil }
        let columns = separator.compactMap(columnAlignment)
        guard columns.count == header.count else { return nil }

        var rows: [[AttributedString]] = []
        var end = start + 2
        // Leave irregular or incomplete rows to prose rather than padding, truncating or hiding them.
        while end < lines.count, let cells = cells(in: lines[end]), cells.count == columns.count {
            rows.append(cells.map(inline))
            end += 1
        }
        return (.table(columns: columns, header: header.map(inline), rows: rows), end)
    }

    private static func columnAlignment(_ separator: String) -> ColumnAlignment? {
        let left = separator.first == ":"
        let right = separator.last == ":"
        let dashes = separator.dropFirst(left ? 1 : 0).dropLast(right ? 1 : 0)
        guard dashes.count >= 3, dashes.allSatisfy({ $0 == "-" }) else { return nil }
        return right ? (left ? .center : .trailing) : .leading
    }

    private static func cells(in line: Substring) -> [String]? {
        guard line.contains("|") else { return nil }
        let trimmed = line.trimmingCharacters(in: .whitespaces)
        var cells: [String] = []
        var cell = ""
        var escaped = false
        var endedWithPipe = false
        for character in trimmed {
            endedWithPipe = character == "|" && !escaped
            if endedWithPipe {
                cells.append(cell.trimmingCharacters(in: .whitespaces))
                cell = ""
                if cells.count > 17 { return nil } // 16 columns plus an optional leading pipe
            } else {
                if character == "|", escaped { cell.removeLast() }
                cell.append(character)
            }
            escaped = character == "\\" && !escaped
        }
        guard !cells.isEmpty else { return nil }
        if !endedWithPipe { cells.append(cell.trimmingCharacters(in: .whitespaces)) }
        if trimmed.first == "|" { cells.removeFirst() }
        return (1...16).contains(cells.count) ? cells : nil
    }

    private static func lines(in source: String) -> [Substring]? {
        let lineLimit = 512
        var lines: [Substring] = []
        var start = source.startIndex
        for index in source.indices where source[index].isNewline {
            guard lines.count < lineLimit else { return nil }
            lines.append(source[start..<index])
            start = source.index(after: index)
        }
        if start != source.endIndex {
            guard lines.count < lineLimit else { return nil }
            lines.append(source[start...])
        }
        return lines
    }

    private static func isPadding(_ character: Character) -> Bool {
        character == " " || character == "\t"
    }

    private static func heading(_ line: Substring) -> Block? {
        let level = line.prefix(while: { $0 == "#" }).count
        guard (1...6).contains(level), let space = line.dropFirst(level).first, isPadding(space) else { return nil }
        var text = line.dropFirst(level + 1)
        // An optional closing run of hashes must be preceded by whitespace.
        let trimmed = text.reversed().drop(while: isPadding)
        let closing = trimmed.prefix { $0 == "#" }.count
        if closing > 0, let space = trimmed.dropFirst(closing).first, isPadding(space) {
            text = text.dropLast(text.count - trimmed.count + closing + 1)
        }
        return .heading(level: level, text: inline(String(text)))
    }

    private static func indentation(of line: Substring) -> Int {
        line.prefix(while: isPadding).reduce(0) { $0 + ($1 == "\t" ? 4 : 1) }
    }

    private static func listMarker(_ line: Substring) -> (marker: String, width: Int, text: Substring)? {
        if let first = line.first, "-*+".contains(first), let following = line.dropFirst().first, isPadding(following) {
            return ("•", following == "\t" ? 4 : 2, line.dropFirst(2))
        }
        let digits = line.prefix { $0.isASCII && $0.isNumber }
        guard (1...9).contains(digits.count) else { return nil }
        let suffix = line.dropFirst(digits.count)
        guard let delimiter = suffix.first, ".)".contains(delimiter),
              let following = suffix.dropFirst().first, isPadding(following) else { return nil }
        let marker = String(digits) + String(delimiter)
        return (marker, marker.count + (following == "\t" ? 4 : 1), suffix.dropFirst(2))
    }

    private static func inline(_ source: String) -> AttributedString {
        guard var text = try? AttributedString(markdown: source, options: .init(interpretedSyntax: .inlineOnlyPreservingWhitespace)) else {
            return AttributedString(source)
        }
        // Snapshot the runs before changing attributes; adjacent runs may merge.
        for run in Array(text.runs) {
            if run.imageURL != nil {
                text[run.range].imageURL = nil
                text[run.range].link = nil
            } else if let url = run.link, !allowsLink(url) {
                text[run.range].link = nil
            }
        }
        return text
    }

    static func allowsLink(_ url: URL) -> Bool {
        guard let scheme = url.scheme?.lowercased(), scheme == "https" || scheme == "http" else { return false }
        return url.host?.isEmpty == false && url.user == nil && url.password == nil
    }
}
