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
        let base = temporaryDirectory.appendingPathComponent("callosum-desktop-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: base, withIntermediateDirectories: true)
        root = URL(fileURLWithPath: realpath(base.path))
        checkout = root.appendingPathComponent("checkout")
        try FileManager.default.createDirectory(at: checkout, withIntermediateDirectories: true)
    }

    /// Writes an executable `#!/bin/sh` script named `name` in `directory`
    /// (default: the fixture root) that runs `preamble`, records its
    /// invocation, then runs body.
    @discardableResult
    func script(_ name: String, in directory: String? = nil, preamble: String = "", _ body: String) throws -> URL {
        var dir = root
        if let directory {
            dir = root.appendingPathComponent(directory)
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        }
        let url = dir.appendingPathComponent(name)
        let log = root.appendingPathComponent("\(name).log").path
        let text = """
            #!/bin/sh
            \(preamble)
            pwd -P > '\(log).cwd'
            : > '\(log).argv'
            for arg in "$@"; do printf '%s\\000' "$arg" >> '\(log).argv'; done
            \(body)

            """
        // Each script is created before any subprocess can read it.
        try text.write(to: url, atomically: false, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: url.path)
        return url
    }

    /// Serves saved work via `read`; a successful follow-up adds another turn
    /// and conversation. With `empty`, the checkout has no conversations until
    /// a start creates `$root/started`, which lists conv-new.
    /// `host bridge` runs `$root/bridge` when it exists (see `bridge()`),
    /// else reports that no host serves the checkout; either way it is not
    /// recorded as the last `callosum` invocation.
    func callosum(followUp: String, start: String = "exit 2", empty: Bool = false) throws -> URL {
        try script("callosum", preamble: #"""
            if [ "$1" = host ] && [ "$2" = bridge ] && [ $# -eq 2 ]; then
              if [ -x '\#(root.path)/bridge' ]; then exec '\#(root.path)/bridge'; fi
              cat > /dev/null
              echo '{"version":1,"error":{"code":"unavailable","message":"No host serves this checkout."}}'
              exit 1
            fi
            """#, #"""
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
            case "$1" in
              --upstream|--model|--effort)
                record model-turn "$@"
                while [ "$1" = --upstream ] || [ "$1" = --model ] || [ "$1" = --effort ]; do shift 2; done
                ;;
            esac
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
              if [ -f "$root/started" ] && [ "$(pwd -P)" = "$(cat "$root/started")" ]; then
                printf '%s' '{"run_id":"run-checkout","conversation_id":"conv-new","started_at":"2026-12-20T14:00:00Z","finished_at":"2026-12-20T14:00:05Z","status":"completed","live":false,"tools":true,"side_kind":"","delegated_by":"","changes":0,"unknown":0,"paths":[]},'
              fi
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

    /// Installs a controllable `callosum host bridge`, driven by files in the
    /// root so a test decides what the host does and when:
    ///
    /// - `host`: present while a host serves every checkout.
    /// - `runs.json`: the active runs `list` reports (default none).
    /// - `list.mode`: when present, `list` is refused with that code.
    /// - `start.mode`: `ok` (default) accepts as `run-<checkout name>` in the
    ///   request's conversation or `conv-new`; `silent` exits without a
    ///   reply; any other word is refused with that code. While `start.hold`
    ///   exists, the reply waits.
    /// - `steer.mode`: `ok` (default) or `silent`.
    /// - `frames-<checkout name>`: frames `observe` streams, one JSON frame
    ///   per line, appended to while it runs. Frames with a cursor at or below
    ///   the request's `after` are skipped. A `DROP` line ends that one stream
    ///   without the run's end, once; `DISCONNECT` does so with the bridge's
    ///   `disconnected` error. The stream ends after an end frame.
    ///
    /// `cancel` appends a `cancelled` outcome to the checkout's frames. Every
    /// request is appended to `requests.ndjson`.
    func bridge(onStart: String = "", refusal: String? = nil) throws {
        try script("bridge", #"""
            root='\#(root.path)'
            req=$(cat)
            printf '%s\n' "$req" >> "$root/requests.ndjson"
            printf '%s\n' "$(pwd -P)" >> "$root/$(printf '%s' "$req" | sed -n 's/.*"op":"\([^" ]*\)".*/\1/p').cwd"
            field() { printf '%s' "$req" | sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p"; }
            name=$(basename "$(pwd -P)")
            frames="$root/frames-$name"
            case "$(field op)" in
            status)
              if [ -f "$root/host" ]; then
                echo '{"version":1,"host":{"instance_id":"i-1","pid":1,"durable":true,"workspace":"/w"}}'
              else
                echo '{"version":1,"error":{"code":"unavailable","message":"No host serves this checkout."}}'
                exit 1
              fi ;;
            list)
              if [ -f "$root/list.mode" ]; then
                printf '{"version":1,"error":{"code":"%s","message":"list refused: %s"}}\n' "$(cat "$root/list.mode")" "$(cat "$root/list.mode")"
                exit 1
              fi
              runs='[]'
              [ -f "$root/runs.json" ] && runs=$(cat "$root/runs.json")
              printf '{"version":1,"runs":%s}\n' "$runs" ;;
            start)
              while [ -f "$root/start.hold" ] && [ -d "$root" ]; do sleep 0.02; done
              mode=ok
              [ -f "$root/host" ] || mode=unavailable
              [ -f "$root/start.mode" ] && mode=$(cat "$root/start.mode")
              case "$mode" in
              ok)
                conv=$(field conversation_id)
                run="run-$name"
                if [ -z "$conv" ]; then first=true; conv=conv-new; else first=false; fi
                workspace=$(pwd -P)
                status=active
                \#(onStart)
                printf '{"version":1,"run":{"run_id":"%s","conversation_id":"%s","workspace":"%s","cursor":0,"status":"%s"},"duplicate":false}\n' "$run" "$conv" "$workspace" "$status" ;;
              silent) exit 1 ;;
              *)
                printf '{"version":1,"error":{"code":"%s","message":"%s"}}\n' "$mode" "\#(refusal ?? "refused: $mode")"
                exit 1 ;;
              esac ;;
            observe)
              after=$(printf '%s' "$req" | sed -n 's/.*"after":\([0-9]*\).*/\1/p')
              [ -n "$after" ] || after=0
              n=0
              while :; do
                [ -d "$root" ] || exit 0
                total=0
                [ -f "$frames" ] && total=$(wc -l < "$frames" | tr -d ' ')
                while [ "$n" -lt "$total" ]; do
                  n=$((n + 1))
                  line=$(sed -n "${n}p" "$frames")
                  if [ "$line" = DROP ] || [ "$line" = DISCONNECT ]; then
                    [ -f "$frames.dropped.$n" ] && continue
                    : > "$frames.dropped.$n"
                    [ "$line" = DROP ] && exit 0
                    echo '{"version":1,"error":{"code":"disconnected","message":"lost the host while observing"}}'
                    exit 1
                  fi
                  c=$(printf '%s' "$line" | sed -n 's/^{"cursor":\([0-9]*\).*/\1/p')
                  [ -n "$c" ] && [ "$c" -le "$after" ] && continue
                  printf '{"version":1,"frame":%s}\n' "$line"
                  case "$line" in *'"kind":"outcome"'*|*'"status":"ended"'*) exit 0 ;; esac
                done
                sleep 0.02
              done ;;
            cancel)
              printf '%s\n' '{"cursor":99,"event":{"kind":"outcome","result":{"outcome":"cancelled"}}}' >> "$frames"
              printf '{"version":1,"run":{"run_id":"%s","cursor":0,"status":"stopping"}}\n' "$(field run_id)" ;;
            steer)
              [ "$(cat "$root/steer.mode" 2>/dev/null)" = silent ] && exit 1
              echo '{"version":1,"steering_id":"st-1"}' ;;
            *)
              echo '{"version":1,"error":{"code":"invalid_request","message":"unknown op"}}'
              exit 1 ;;
            esac
            """#)
    }

    /// The requests the bridge received, decoded, in order.
    func bridgeRequests() -> [[String: AnyHashable]] {
        guard let text = try? String(contentsOf: root.appendingPathComponent("requests.ndjson"), encoding: .utf8) else { return [] }
        return text.split(separator: "\n").compactMap {
            try? JSONSerialization.jsonObject(with: Data($0.utf8)) as? [String: AnyHashable]
        }
    }

    /// Appends lines to a bridge control file such as `frames-checkout`.
    func append(_ lines: [String], to name: String) throws {
        let url = root.appendingPathComponent(name)
        if !FileManager.default.fileExists(atPath: url.path) { FileManager.default.createFile(atPath: url.path, contents: nil) }
        let handle = try FileHandle(forWritingTo: url)
        defer { try? handle.close() }
        try handle.seekToEnd()
        try handle.write(contentsOf: Data(lines.map { $0 + "\n" }.joined().utf8))
    }

    func write(_ text: String, to name: String) throws {
        try text.write(to: root.appendingPathComponent(name), atomically: true, encoding: .utf8)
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
