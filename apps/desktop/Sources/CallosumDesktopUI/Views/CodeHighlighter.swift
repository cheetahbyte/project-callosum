import AppKit
import SwiftUI

/// Colors code by lexical class only. Unknown languages stay plain, and the text never changes.
enum CodeHighlighter {
    enum Kind { case plain, comment, string, number, keyword, type, function, property, added, removed }

    struct Token: Equatable {
        let kind: Kind
        var text: String
    }

    private final class Cached {
        let text: AttributedString
        init(_ text: AttributedString) { self.text = text }
    }

    @MainActor private static let cache: NSCache<NSString, Cached> = {
        let cache = NSCache<NSString, Cached>()
        cache.countLimit = 100
        return cache
    }()

    @MainActor static func highlight(_ source: String, language: String?) -> AttributedString {
        let key = "\(language ?? "")\n\(source)" as NSString
        if let hit = cache.object(forKey: key) { return hit.text }
        var result = AttributedString()
        for token in tokens(source, language: language) {
            var part = AttributedString(token.text)
            if let color = color(token.kind) { part.foregroundColor = color }
            result.append(part)
        }
        cache.setObject(Cached(result), forKey: key)
        return result
    }

    static func tokens(_ source: String, language: String?) -> [Token] {
        // A streaming answer is colored again for every chunk.
        guard source.utf8.count <= 32 * 1024, let name = language?.lowercased() else { return [Token(kind: .plain, text: source)] }
        if name == "diff" || name == "patch" { return diff(source) }
        guard let syntax = Syntax.named(name) else { return [Token(kind: .plain, text: source)] }
        var scanner = Scanner(source: source, syntax: syntax)
        return scanner.scan()
    }

    private static func diff(_ source: String) -> [Token] {
        source.split(separator: "\n", omittingEmptySubsequences: false).enumerated().map { index, line in
            let kind: Kind = line.hasPrefix("+++") || line.hasPrefix("---") || line.hasPrefix("diff ") || line.hasPrefix("index ") ? .comment
                : line.hasPrefix("@@") ? .function : line.hasPrefix("+") ? .added : line.hasPrefix("-") ? .removed : .plain
            return Token(kind: kind, text: (index == 0 ? "" : "\n") + line)
        }
    }

    private static func color(_ kind: Kind) -> Color? {
        switch kind {
        case .plain: nil
        case .comment: .secondary
        case .string: string
        case .number: number
        case .keyword: keyword
        case .type: type
        case .function: function
        case .property: property
        case .added: added
        case .removed: removed
        }
    }

    private static let string = dynamic(light: 0x9A4A12, dark: 0xE8A87C)
    private static let number = dynamic(light: 0x7A5C00, dark: 0xE5C76B)
    private static let keyword = dynamic(light: 0xA3278F, dark: 0xF08BC3)
    private static let type = dynamic(light: 0x0B6E75, dark: 0x7FD4D0)
    private static let function = dynamic(light: 0x2557B8, dark: 0x8DB8FF)
    private static let property = dynamic(light: 0x5B3FB5, dark: 0xB9A5FF)
    private static let added = dynamic(light: 0x1F7A3A, dark: 0x7EDB98)
    private static let removed = dynamic(light: 0xB3261E, dark: 0xFF9A92)

    private static func dynamic(light: UInt32, dark: UInt32) -> Color {
        Color(nsColor: NSColor(name: nil) { appearance in
            let hex = appearance.bestMatch(from: [.aqua, .darkAqua]) == .darkAqua ? dark : light
            return NSColor(srgbRed: CGFloat(hex >> 16 & 0xFF) / 255, green: CGFloat(hex >> 8 & 0xFF) / 255,
                           blue: CGFloat(hex & 0xFF) / 255, alpha: 1)
        })
    }
}

private struct Syntax {
    var keywords: Set<String> = []
    var lineComments: [String] = []
    var blockComment: (open: String, close: String)?
    var quotes: Set<Unicode.Scalar> = ["\""]
    var multilineQuotes: Set<Unicode.Scalar> = []
    var tripleQuotes = false
    var ignoresCase = false
    /// Capitalized names are types and `name(` is a call.
    var names = true
    /// What follows a key, as in `key: value`.
    var keySeparator: Unicode.Scalar?
    var variables = false
    var markup = false

    static func named(_ name: String) -> Syntax? {
        switch name {
        case "swift":
            c("actor any as associatedtype async await break case catch class continue default defer deinit do else enum extension fallthrough false fileprivate final for func guard if import in init inout internal is isolated lazy let mutating nil nonisolated open operator override package private protocol public repeat rethrows return self Self sending some static struct subscript super switch throw throws true try typealias unowned var weak where while", quotes: ["\""], triple: true)
        case "go", "golang":
            c("any append bool break byte case chan const continue default defer else error fallthrough false for func go goto if import int int64 interface iota len make map new nil package range return rune select string struct switch true type uint64 var", multiline: ["`"])
        case "js", "jsx", "javascript", "mjs", "cjs", "ts", "tsx", "typescript":
            c("abstract any as async await boolean break case catch class const continue debugger declare default delete do else enum export extends false finally for from function get if implements import in instanceof interface keyof let namespace never new null number of private protected public readonly return satisfies set static string super switch this throw true try type typeof undefined unknown var void while yield", multiline: ["`"])
        case "rust", "rs":
            c("as async await bool break const continue crate dyn else enum extern false fn for i32 i64 if impl in let loop match mod move mut pub ref return self Self static str struct super trait true type u8 u32 u64 unsafe use usize where while", quotes: ["\""])
        case "c", "h", "cpp", "c++", "cc", "hpp", "objc", "objective-c", "cs", "csharp", "c#", "java", "kotlin", "kt", "dart", "scala", "php", "zig":
            c("abstract auto bool boolean break byte case catch char class const constexpr continue data default delete do double else enum explicit export extends extern false final finally float fn for foreach fun function goto if implements import in inline int interface internal is let long namespace new null nullptr object operator override package private protected pub public return sealed short signed sizeof static string struct super switch template this throw throws true try typedef typename union unsigned using val var virtual void volatile when while yield")
        case "python", "py":
            Syntax(keywords: words("and as assert async await break case class continue def del elif else except False finally for from global if import in is lambda match None nonlocal not or pass raise return self True try while with yield"),
                   lineComments: ["#"], quotes: ["\"", "'"], tripleQuotes: true)
        case "ruby", "rb", "elixir", "ex", "exs":
            Syntax(keywords: words("alias and begin break case class cond def defmodule defp do else elsif end ensure false fn for if in module next nil not or raise require rescue return self super then true unless until use when while with yield"),
                   lineComments: ["#"], quotes: ["\"", "'"])
        case "sh", "bash", "zsh", "shell", "fish", "console", "dockerfile", "docker", "make", "makefile":
            Syntax(keywords: words("alias begin break case cd continue do done echo elif else end esac eval exec exit export fi for function if in local read return set shift source sudo then trap unset until while FROM RUN CMD COPY ADD ENV ARG WORKDIR ENTRYPOINT EXPOSE USER VOLUME LABEL"),
                   lineComments: ["#"], quotes: ["\"", "'"], multilineQuotes: ["\"", "'"], names: false, variables: true)
        case "json", "jsonc", "json5":
            Syntax(keywords: words("true false null"), lineComments: ["//"], blockComment: ("/*", "*/"), names: false, keySeparator: ":")
        case "yaml", "yml":
            Syntax(keywords: words("true false null yes no on off"), lineComments: ["#"], quotes: ["\"", "'"], names: false, keySeparator: ":")
        case "toml", "ini", "conf", "env", "dotenv", "properties":
            Syntax(keywords: words("true false"), lineComments: ["#", ";"], quotes: ["\"", "'"], tripleQuotes: true, names: false, keySeparator: "=")
        case "sql", "postgres", "postgresql", "sqlite", "mysql":
            Syntax(keywords: words("add all alter and as asc begin between by cascade case check column commit constraint create cross default delete desc distinct drop else end exists foreign from full group having if in index inner insert integer into is join key left like limit not null offset on or order outer primary references returning right rollback select set table text then transaction union unique update using values view when where with"),
                   lineComments: ["--"], blockComment: ("/*", "*/"), quotes: ["\"", "'"], ignoresCase: true)
        case "css", "scss", "less":
            Syntax(keywords: words("important media import keyframes supports layer container include mixin"), lineComments: name == "css" ? [] : ["//"],
                   blockComment: ("/*", "*/"), quotes: ["\"", "'"], names: false, keySeparator: ":")
        case "html", "xml", "svg", "vue", "svelte", "plist":
            Syntax(blockComment: ("<!--", "-->"), quotes: ["\"", "'"], multilineQuotes: ["\"", "'"], names: false, keySeparator: "=", markup: true)
        case "mermaid":
            Syntax(keywords: words("actor alt and as autonumber BT class classDef classDiagram click direction else end erDiagram flowchart graph linkStyle loop LR note opt over par participant RL section sequenceDiagram stateDiagram style subgraph TB TD title"),
                   lineComments: ["%%"], names: false)
        default: nil
        }
    }

    private static func words(_ list: String) -> Set<String> { Set(list.split(separator: " ").map(String.init)) }

    private static func c(_ keywords: String, quotes: Set<Unicode.Scalar> = ["\"", "'"], multiline: Set<Unicode.Scalar> = [],
                          triple: Bool = false) -> Syntax {
        Syntax(keywords: words(keywords), lineComments: ["//"], blockComment: ("/*", "*/"),
               quotes: quotes.union(multiline), multilineQuotes: multiline, tripleQuotes: triple)
    }
}

private struct Scanner {
    typealias Kind = CodeHighlighter.Kind
    let text: [Unicode.Scalar]
    let syntax: Syntax
    private var tokens: [CodeHighlighter.Token] = []
    private var index = 0
    private var inTag = false

    init(source: String, syntax: Syntax) {
        text = Array(source.unicodeScalars)
        self.syntax = syntax
    }

    mutating func scan() -> [CodeHighlighter.Token] {
        while index < text.count {
            let scalar = text[index]
            if let end = comment() {
                emit(.comment, to: end)
            } else if syntax.quotes.contains(scalar), startsString {
                let end = string(scalar)
                emit(isKey(at: end) ? .property : .string, to: end)
            } else if syntax.variables, scalar == "$", let end = variable() {
                emit(.property, to: end)
            } else if syntax.markup, scalar == "<" || scalar == ">" {
                inTag = scalar == "<"
                var end = index + 1
                if inTag, end < text.count, text[end] == "/" { end += 1 }
                emit(.plain, to: end)
                if inTag { emit(.keyword, to: run(from: index) { Self.isName($0) || $0 == "-" || $0 == ":" || $0 == "!" }) }
            } else if Self.isDigit(scalar) {
                emit(syntax.markup ? .plain : .number, to: run(from: index) { Self.isName($0) || $0 == "." })
            } else if Self.isName(scalar) {
                name()
            } else {
                emit(.plain, to: index + 1)
            }
        }
        return tokens
    }

    private mutating func name() {
        let hyphenated = syntax.keySeparator != nil || syntax.variables
        let end = run(from: index) { Self.isName($0) || (hyphenated && $0 == "-") }
        let word = String(String.UnicodeScalarView(text[index..<end]))
        let kind: Kind
        if syntax.markup {
            kind = inTag && isKey(at: end) ? .property : .plain
        } else if isKey(at: end) {
            kind = .property
        } else if syntax.keywords.contains(syntax.ignoresCase ? word.lowercased() : word) {
            kind = .keyword
        } else if syntax.names, !syntax.ignoresCase, let first = word.unicodeScalars.first, first.properties.isUppercase {
            kind = .type
        } else if syntax.names, end < text.count, text[end] == "(" {
            kind = .function
        } else {
            kind = .plain
        }
        emit(kind, to: end)
    }

    private func comment() -> Int? {
        if let block = syntax.blockComment, matches(block.open, at: index) {
            var end = index + block.open.unicodeScalars.count
            while end < text.count, !matches(block.close, at: end) { end += 1 }
            return min(text.count, end + block.close.unicodeScalars.count)
        }
        guard let marker = syntax.lineComments.first(where: { matches($0, at: index) }) else { return nil }
        // `$#`, `${x#y}` and `page#anchor` are not comments.
        if marker == "#" || marker == ";", index > 0, !text[index - 1].properties.isWhitespace { return nil }
        return run(from: index) { !Self.isNewline($0) }
    }

    /// An apostrophe inside markup text or a plain YAML value is not a quote.
    private var startsString: Bool {
        if syntax.markup { return inTag }
        return syntax.keySeparator == nil || index == 0 || !Self.isName(text[index - 1])
    }

    private func string(_ quote: Unicode.Scalar) -> Int {
        let triple = String(repeating: Character(quote), count: 3)
        if syntax.tripleQuotes, matches(triple, at: index) {
            var end = index + 3
            while end < text.count, !matches(triple, at: end) { end += text[end] == "\\" ? 2 : 1 }
            return min(text.count, end + 3)
        }
        var end = index + 1
        while end < text.count, text[end] != quote {
            if Self.isNewline(text[end]), !syntax.multilineQuotes.contains(quote) { return end }
            end += text[end] == "\\" && !syntax.markup ? 2 : 1
        }
        return min(text.count, end + 1)
    }

    private func variable() -> Int? {
        guard index + 1 < text.count else { return nil }
        if text[index + 1] == "{" {
            let end = run(from: index) { $0 != "}" && !Self.isNewline($0) }
            return min(text.count, end + 1)
        }
        let end = run(from: index + 1, while: Self.isName)
        return end > index + 1 ? end : nil
    }

    private func isKey(at end: Int) -> Bool {
        guard let separator = syntax.keySeparator else { return false }
        let next = run(from: end) { $0 == " " || $0 == "\t" }
        guard next < text.count, text[next] == separator else { return false }
        // `https://` in a plain value is not a key.
        return separator != ":" || next + 1 >= text.count || text[next + 1] != "/"
    }

    private func matches(_ value: String, at start: Int) -> Bool {
        var position = start
        for scalar in value.unicodeScalars {
            guard position < text.count, text[position] == scalar else { return false }
            position += 1
        }
        return true
    }

    private func run(from start: Int, while condition: (Unicode.Scalar) -> Bool) -> Int {
        var end = start
        while end < text.count, condition(text[end]) { end += 1 }
        return end
    }

    private mutating func emit(_ kind: Kind, to end: Int) {
        guard end > index else { return }
        let part = String(String.UnicodeScalarView(text[index..<end]))
        if tokens.last?.kind == kind {
            tokens[tokens.count - 1].text.unicodeScalars.append(contentsOf: part.unicodeScalars)
        } else {
            tokens.append(.init(kind: kind, text: part))
        }
        index = end
    }

    private static func isDigit(_ scalar: Unicode.Scalar) -> Bool { ("0"..."9").contains(scalar) }
    private static func isNewline(_ scalar: Unicode.Scalar) -> Bool { scalar == "\n" || scalar == "\r" }
    private static func isName(_ scalar: Unicode.Scalar) -> Bool {
        scalar == "_" || isDigit(scalar) || scalar.properties.isAlphabetic
    }
}
