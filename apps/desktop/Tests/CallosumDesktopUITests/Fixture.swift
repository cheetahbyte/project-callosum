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
        let base = FileManager.default.temporaryDirectory
            .appendingPathComponent("callosum-desktop-\(UUID().uuidString)")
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

    /// Serves saved work via `read`; a successful follow-up adds another turn
    /// and conversation. With `empty`, the checkout has no conversations until
    /// a start creates `$root/started`, which lists conv-new.
    func callosum(followUp: String, start: String = "exit 2", empty: Bool = false) throws -> URL {
        try script("callosum", #"""
            root='\#(root.path)'
            # Records this invocation as NAME.log.* without sharing a file with
            # concurrent invocations, which overwrite callosum.log.*.
            record() {
              name=$1; shift
              pwd -P > "$root/$name.log.cwd.$$" && mv "$root/$name.log.cwd.$$" "$root/$name.log.cwd"
              : > "$root/$name.log.argv.$$"
              for arg in "$@"; do printf '%s\000' "$arg" >> "$root/$name.log.argv.$$"; done
              mv "$root/$name.log.argv.$$" "$root/$name.log.argv"
            }
            if [ "$1" = read ] && [ "$2" = conversations ] && [ $# -eq 2 ]; then
              record conversations "$@"
              if [ -f "$root/started" ] && [ "$(pwd -P)" = "$(cat "$root/started")" ]; then
                printf '%s\n' '{"version":1,"conversations":[{"id":"conv-new","state":"completed","updated":"2026-12-20T13:00:00Z"}]}'
                exit 0
              fi
              if \#(empty ? "true" : "false"); then
                printf '%s\n' '{"version":1,"conversations":[]}'
                exit 0
              fi
              printf '%s' '{"version":1,"conversations":[{"id":"conv-a","state":"completed","updated":"2026-12-20T12:00:00Z"}'
              if [ -f "$root/sent" ]; then
                printf '%s' ',{"id":"conv-b","state":"completed","updated":"2026-12-20T11:00:00Z"}'
              fi
              printf ']}\n'
            elif [ "$1" = read ] && [ "$2" = conversation ] && [ "$3" = conv-new ] && [ $# -eq 3 ]; then
              printf '%s\n' '{"version":1,"id":"conv-new","turns":[{"run_id":"run-n","prompt":"started","steering":[],"outcome":"completed","answer":"Hi"}]}'
            elif [ "$1" = read ] && [ "$2" = conversation ] && [ "$3" = conv-a ] && [ $# -eq 3 ]; then
              printf '%s' '{"version":1,"id":"conv-a","turns":[{"run_id":"run-7","prompt":"first","steering":[],"outcome":"completed","answer":"one"}'
              if [ -f "$root/sent" ]; then
                printf '%s' ',{"run_id":"run-9","prompt":"again","steering":[],"outcome":"cancelled","answer":"two"}'
              fi
              printf ']}\n'
            elif [ "$1" = read ] && [ "$2" = timeline ] && [ $# -eq 2 ]; then
              printf '%s' '{"version":1,"truncated":false,"runs":['
              if [ -f "$root/sent" ]; then
                printf '%s' '{"run_id":"run-9","conversation_id":"conv-a","started_at":"2026-12-20T13:00:00Z","finished_at":"2026-12-20T13:00:05Z","status":"cancelled","live":false,"tools":true,"side_kind":"","delegated_by":"","changes":0,"unknown":0,"paths":[]},'
              fi
              printf '%s' '{"run_id":"run-b1","conversation_id":"conv-b","started_at":"2026-12-20T11:30:00Z","finished_at":null,"status":"interrupted","live":false,"tools":true,"side_kind":"","delegated_by":"","changes":1,"unknown":1,"paths":["a.txt"]},'
              printf '%s\n' '{"run_id":"run-7","conversation_id":"conv-a","started_at":"2026-12-20T10:00:00Z","finished_at":"2026-12-20T10:00:02Z","status":"completed","live":false,"tools":true,"side_kind":"","delegated_by":"","changes":1,"unknown":0,"paths":["a.txt"]}]}'
            elif [ "$1" = read ] && [ "$2" = changes ] && [ "$3" = a.txt ] && [ $# -eq 3 ]; then
              cat <<'JSON'
            {"version":1,"changes":[
                {"run_id":"run-7","conversation_id":"conv-a","operation_id":"op-1","created":true,"after":{"sha256":"ab","size":3},"at":"2026-12-19T10:00:00Z"},
                {"run_id":"run-6","conversation_id":"conv-a","operation_id":"op-0","created":false,"after":{"sha256":"cd","size":2},"at":"2026-12-20T10:00:00Z"}
            ]}
            JSON
            elif [ "$1" = read ] && [ "$2" = run ] && [ "$3" = run-6 ] && [ $# -eq 3 ]; then
              cat <<'JSON'
            {"version":1,"run":{
              "run_id":"run-6","conversation_id":"conv-a","state":"streaming","outcome":"","live":false,
              "initiator":"user","workspace":"/r","provider":"soma","upstream":"up-1","model":"model-1",
              "started_at":"2026-12-20T10:00:00Z","finished_at":null,"tools":true,"retained":false,
              "follows_run_id":"","side_of":"","side_kind":"","handoff_of":"","delegated_by":"","depth":0,
              "legacy_grant":null,"requests":[],"operations":[],"changes":[],"calls":[],"steering":[],"children":[],"recovery":null
            }}
            JSON
            elif [ "$1" = resume ] && [ "$2" = conv-a ] && [ $# -eq 3 ]; then
              record followup "$@"
              \#(followUp)
            elif [ "$1" = -- ] && [ $# -eq 2 ]; then
              record start "$@"
              echo x >> "$root/start.count"
              \#(start)
            else
              echo 'unexpected callosum invocation' >&2
              exit 2
            fi
            """#)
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
