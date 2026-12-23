import Foundation

/// The space-separated tokens of one output line: bare words and
/// `key=value` pairs, where a word or value may be a Go `%q` quoted string.
struct Fields {
    /// Bare words in order, unquoted.
    var words: [String] = []
    /// Values by key; the first occurrence wins.
    var values: [String: String] = [:]
    /// Keys in order of appearance.
    var keys: [String] = []

    subscript(key: String) -> String? { values[key] }

    /// Tokenizes `line`, or returns nil when a quoted string is malformed.
    init?(_ line: some StringProtocol) {
        var bytes = Array(line.utf8)[...]
        while true {
            while bytes.first == UInt8(ascii: " ") { bytes.removeFirst() }
            guard let first = bytes.first else { break }
            if first == UInt8(ascii: "\"") {
                guard let word = Self.unquote(&bytes), Self.atBoundary(bytes) else { return nil }
                words.append(word)
                continue
            }
            let end = bytes.firstIndex { $0 == UInt8(ascii: " ") || $0 == UInt8(ascii: "=") } ?? bytes.endIndex
            let name = String(decoding: bytes[..<end], as: UTF8.self)
            bytes = bytes[end...]
            guard bytes.first == UInt8(ascii: "=") else {
                words.append(name)
                continue
            }
            bytes.removeFirst()
            let value: String
            if bytes.first == UInt8(ascii: "\"") {
                guard let quoted = Self.unquote(&bytes), Self.atBoundary(bytes) else { return nil }
                value = quoted
            } else {
                let stop = bytes.firstIndex(of: UInt8(ascii: " ")) ?? bytes.endIndex
                value = String(decoding: bytes[..<stop], as: UTF8.self)
                bytes = bytes[stop...]
            }
            if values[name] == nil {
                values[name] = value
                keys.append(name)
            }
        }
    }

    private static func atBoundary(_ rest: ArraySlice<UInt8>) -> Bool {
        rest.isEmpty || rest.first == UInt8(ascii: " ")
    }

    /// Consumes a Go double-quoted string from the front of `bytes`.
    private static func unquote(_ bytes: inout ArraySlice<UInt8>) -> String? {
        bytes.removeFirst() // opening quote
        var out: [UInt8] = []
        while let byte = bytes.popFirst() {
            switch byte {
            case UInt8(ascii: "\""):
                return String(decoding: out, as: UTF8.self)
            case UInt8(ascii: "\\"):
                guard let escape = bytes.popFirst() else { return nil }
                switch escape {
                case UInt8(ascii: "a"): out.append(0x07)
                case UInt8(ascii: "b"): out.append(0x08)
                case UInt8(ascii: "f"): out.append(0x0C)
                case UInt8(ascii: "n"): out.append(0x0A)
                case UInt8(ascii: "r"): out.append(0x0D)
                case UInt8(ascii: "t"): out.append(0x09)
                case UInt8(ascii: "v"): out.append(0x0B)
                case UInt8(ascii: "\\"), UInt8(ascii: "\""), UInt8(ascii: "'"): out.append(escape)
                case UInt8(ascii: "x"):
                    guard let value = hex(&bytes, digits: 2) else { return nil }
                    out.append(UInt8(value))
                case UInt8(ascii: "u"), UInt8(ascii: "U"):
                    guard let value = hex(&bytes, digits: escape == UInt8(ascii: "u") ? 4 : 8),
                          let scalar = Unicode.Scalar(value) else { return nil }
                    out.append(contentsOf: Array(String(Character(scalar)).utf8))
                case UInt8(ascii: "0")...UInt8(ascii: "7"):
                    let rest = bytes.prefix(2)
                    guard rest.count == 2, rest.allSatisfy({ (UInt8(ascii: "0")...UInt8(ascii: "7")).contains($0) }) else { return nil }
                    bytes.removeFirst(2)
                    let value = [escape, rest[rest.startIndex], rest[rest.startIndex + 1]].reduce(0) { $0 * 8 + Int($1 - UInt8(ascii: "0")) }
                    guard value <= 0xFF else { return nil }
                    out.append(UInt8(value))
                default: return nil
                }
            default:
                out.append(byte)
            }
        }
        return nil // unterminated
    }

    private static func hex(_ bytes: inout ArraySlice<UInt8>, digits: Int) -> UInt32? {
        let text = String(decoding: bytes.prefix(digits), as: UTF8.self)
        guard text.utf8.count == digits, let value = UInt32(text, radix: 16) else { return nil }
        bytes.removeFirst(digits)
        return value
    }
}
