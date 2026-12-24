import Foundation

/// A temporary directory holding executable fixture scripts and a checkout
/// directory. Each script records its arguments and `pwd -P` before running
/// its body, so tests can assert exactly how it was launched.
struct Fixture {
    /// The temporary directory, free of symlinks.
    let root: URL
    /// A directory standing in for the selected checkout.
    let checkout: URL

    init() throws {
        let temporaryDirectory = ProcessInfo.processInfo.environment["CALLOSUM_TEST_TMPDIR"]
            .map { URL(fileURLWithPath: $0, isDirectory: true) } ?? FileManager.default.temporaryDirectory
        let base = temporaryDirectory.appendingPathComponent("callosum-kit-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: base, withIntermediateDirectories: true)
        root = URL(fileURLWithPath: realpath(base.path))
        checkout = root.appendingPathComponent("checkout")
        try FileManager.default.createDirectory(at: checkout, withIntermediateDirectories: true)
    }

    /// Writes an executable `#!/bin/sh` script named `name` in `directory`
    /// (default: the fixture root) that records its invocation, then runs body.
    @discardableResult
    func script(_ name: String, in directory: String? = nil, _ body: String) throws -> URL {
        var dir = root
        if let directory {
            dir = root.appendingPathComponent(directory)
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        }
        let url = dir.appendingPathComponent(name)
        let log = root.appendingPathComponent("\(name).log").path
        let text = """
            #!/bin/sh
            pwd -P > '\(log).cwd'
            : > '\(log).argv'
            for arg in "$@"; do printf '%s\\000' "$arg" >> '\(log).argv'; done
            \(body)

            """
        try text.write(to: url, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: url.path)
        return url
    }

    /// Serves one response and rejects anything other than the expected read invocation.
    func readCommand(_ arguments: [String], json: String) throws -> URL {
        let checks = (["read"] + arguments).enumerated().map { index, argument in
            let escaped = argument.replacingOccurrences(of: "'", with: "'\\''")
            return "[ \"${\(index + 1)}\" = '\(escaped)' ]"
        }
        let matches = (["[ $# -eq \(arguments.count + 1) ]"] + checks).joined(separator: " && ")
        return try script("callosum", """
            \(matches) || { echo 'unexpected read invocation' >&2; exit 2; }
            cat <<'JSON'
            \(json)
            JSON
            """)
    }

    /// The arguments the script named `name` last received.
    func arguments(of name: String) throws -> [String] {
        let data = try Data(contentsOf: root.appendingPathComponent("\(name).log.argv"))
        var parts = data.split(separator: 0, omittingEmptySubsequences: false).map { String(decoding: $0, as: UTF8.self) }
        if parts.last == "" { parts.removeLast() }
        return parts
    }

    /// The physical working directory the script named `name` last ran in.
    func directory(of name: String) throws -> String {
        try String(contentsOf: root.appendingPathComponent("\(name).log.cwd"), encoding: .utf8)
            .trimmingCharacters(in: .newlines)
    }

    func remove() {
        try? FileManager.default.removeItem(at: root)
    }
}

private func realpath(_ path: String) -> String {
    guard let resolved = Darwin.realpath(path, nil) else { return path }
    defer { free(resolved) }
    return String(cString: resolved)
}
