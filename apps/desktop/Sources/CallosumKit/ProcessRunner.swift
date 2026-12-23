import Foundation

/// Why a command did not produce a usable result.
public enum CommandError: Error, Sendable, Equatable, LocalizedError {
    /// The executable could not be started.
    case launchFailed(path: String, reason: String)
    /// A read-only command did not finish in time and was terminated.
    case timedOut(path: String, after: Duration)
    /// The command exited non-zero; `stderr` is bounded.
    case failed(status: Int32, stderr: String)
    /// The request was refused before anything was launched.
    case invalidRequest(String)

    public var errorDescription: String? {
        switch self {
        case .launchFailed(let path, let reason): "Cannot start \(path): \(reason)"
        case .timedOut(let path, let after): "\(path) did not finish within \(after) and was stopped"
        case .failed(let status, let stderr):
            stderr.isEmpty ? "Exited with status \(status)" : "Exited with status \(status): \(stderr)"
        case .invalidRequest(let reason): reason
        }
    }
}

/// The captured result of a finished process.
public struct ProcessOutput: Sendable, Equatable {
    /// The exit status, or 128 plus the signal number for a signalled process.
    public var status: Int32
    public var stdout: Data
    public var stderr: Data
    /// Whether stdout or stderr exceeded the capture limit and was cut.
    public var stdoutTruncated: Bool
    public var stderrTruncated: Bool

    public var stdoutText: String { String(decoding: stdout, as: UTF8.self) }
    public var stderrText: String { String(decoding: stderr, as: UTF8.self) }
}

/// An event of a streaming process. `exit` is always last.
public enum ProcessEvent: Sendable, Equatable {
    /// A chunk of stdout, split only at UTF-8 character boundaries.
    case stdout(String)
    /// One stderr line without its newline.
    case stderr(String)
    /// The exit status, or 128 plus the signal number.
    case exit(Int32)
}

/// A running process whose events arrive in `events`.
public final class RunningProcess<Event: Sendable>: Sendable {
    /// Stdout chunks and stderr lines, each stream in its own order, then the exit.
    public let events: AsyncStream<Event>
    private let child: Child

    init(events: AsyncStream<Event>, child: Child) {
        self.events = events
        self.child = child
    }

    /// Sends SIGINT, and terminates the process if it is still running after
    /// `grace`.
    public func interrupt(grace: Duration = .seconds(10)) {
        child.interrupt(grace: grace)
    }

    /// Sends SIGTERM.
    func terminate() {
        child.terminate()
    }
}

/// Launches executables directly, never through a shell, with the inherited
/// environment, plus any variables given. Stdin is /dev/null unless `input` is given, which
/// is written to stdin and then closed.
public enum ProcessRunner {
    /// Runs a process to completion and captures up to `limit` bytes of each
    /// output stream. A non-zero exit is returned, not thrown.
    /// - Throws: `CommandError.launchFailed`, `.timedOut`, or `CancellationError`.
    public static func run(
        _ executable: URL, arguments: [String], in directory: URL, input: Data? = nil,
        environment: [String: String] = [:], timeout: Duration = .seconds(30), limit: Int = 8 << 20
    ) async throws -> ProcessOutput {
        let child = Child(executable: executable, arguments: arguments, directory: directory, input: input, environment: environment)
        let capture = Capture(limit: limit)
        let completion = Completion<ProcessOutput>()
        return try await withTaskCancellationHandler {
            try await withCheckedThrowingContinuation { continuation in
                completion.attach(continuation)
                do {
                    try child.start(
                        stdout: { capture.append($0, to: \.stdout, truncated: \.stdoutTruncated) },
                        stderr: { capture.append($0, to: \.stderr, truncated: \.stderrTruncated) },
                        finished: { completion.resume(.success(capture.output(status: $0))) })
                } catch {
                    completion.resume(.failure(error))
                    return
                }
                DispatchQueue.global().asyncAfter(deadline: .now() + timeout.timeInterval) {
                    if completion.resume(.failure(CommandError.timedOut(path: executable.path, after: timeout))) {
                        child.terminate()
                    }
                }
            }
        } onCancel: {
            if completion.resume(.failure(CancellationError())) { child.terminate() }
        }
    }

    /// Starts a process and streams its output.
    /// - Throws: `CommandError.launchFailed`.
    public static func stream(_ executable: URL, arguments: [String], in directory: URL) throws -> RunningProcess<ProcessEvent> {
        try stream(executable, arguments: arguments, in: directory) { $0 }
    }

    /// With `stdoutLines`, each `.stdout` event is one stdout line without
    /// its newline instead of an arbitrary chunk.
    static func stream<Event: Sendable>(
        _ executable: URL, arguments: [String], in directory: URL, input: Data? = nil, stdoutLines: Bool = false,
        environment: [String: String] = [:],
        transform: @escaping @Sendable (ProcessEvent) -> Event
    ) throws -> RunningProcess<Event> {
        let child = Child(executable: executable, arguments: arguments, directory: directory, input: input, environment: environment)
        let (events, continuation) = AsyncStream<Event>.makeStream()
        let text = TextDecoder()
        let outLines = LineSplitter()
        let lines = LineSplitter()
        try child.start(
            stdout: { data in
                if stdoutLines {
                    for line in outLines.split(data) { continuation.yield(transform(.stdout(line))) }
                    return
                }
                let chunk = text.decode(data)
                if !chunk.isEmpty { continuation.yield(transform(.stdout(chunk))) }
            },
            stderr: { data in
                for line in lines.split(data) { continuation.yield(transform(.stderr(line))) }
            },
            finished: { status in
                continuation.yield(transform(.exit(status)))
                continuation.finish()
            })
        continuation.onTermination = { reason in
            if case .cancelled = reason { child.interrupt(grace: .seconds(10)) }
        }
        return RunningProcess(events: events, child: child)
    }
}

/// One child process. Output handlers are called on a reader thread per
/// stream, with `nil` at end of file; `finished` runs once, after both
/// streams end and the process exits.
final class Child: @unchecked Sendable {
    private let process = Process()
    private let path: String
    private let lock = NSLock()
    private var open = 2
    private var status: Int32?
    private var started = false
    private var finished: (@Sendable (Int32) -> Void)?
    private let input: Data?

    init(executable: URL, arguments: [String], directory: URL, input: Data? = nil, environment: [String: String] = [:]) {
        path = executable.path
        self.input = input
        process.executableURL = executable
        process.arguments = arguments
        process.currentDirectoryURL = directory
        process.standardInput = FileHandle.nullDevice
        if !environment.isEmpty {
            process.environment = ProcessInfo.processInfo.environment.merging(environment) { $1 }
        }
    }

    func start(
        stdout: @escaping @Sendable (Data?) -> Void, stderr: @escaping @Sendable (Data?) -> Void,
        finished: @escaping @Sendable (Int32) -> Void
    ) throws {
        let out = Pipe(), err = Pipe()
        process.standardOutput = out
        process.standardError = err
        let inPipe = input.map { _ in Pipe() }
        if let inPipe { process.standardInput = inPipe }
        self.finished = finished
        process.terminationHandler = { [self] process in
            let status = process.terminationReason == .uncaughtSignal ? 128 + process.terminationStatus : process.terminationStatus
            process.terminationHandler = nil // break the cycle through self
            settle { $0.status = status }
        }
        do {
            try process.run()
        } catch {
            throw CommandError.launchFailed(path: path, reason: Self.reason(error))
        }
        settle { $0.started = true }
        try? out.fileHandleForWriting.close()
        try? err.fileHandleForWriting.close()
        if let inPipe, let input {
            try? inPipe.fileHandleForReading.close()
            write(input, to: inPipe.fileHandleForWriting)
        }
        read(out.fileHandleForReading, stdout)
        read(err.fileHandleForReading, stderr)
    }

    func interrupt(grace: Duration) {
        guard signal(SIGINT) else { return }
        DispatchQueue.global().asyncAfter(deadline: .now() + grace.timeInterval) { [self] in
            terminate()
        }
    }

    func terminate() {
        signal(SIGTERM)
    }

    /// Signals the child unless its exit has been observed, under the same
    /// lock as the exit status. Only the brief gap between reaping and the
    /// termination handler could hit a reused pid.
    @discardableResult
    private func signal(_ number: Int32) -> Bool {
        lock.lock()
        defer { lock.unlock() }
        guard started, status == nil else { return false }
        return kill(process.processIdentifier, number) == 0
    }

    /// Writes `data` on its own thread, so a child that does not read stdin
    /// cannot block the caller, then closes the pipe. A child that exits
    /// early gets EPIPE, not a SIGPIPE in this process.
    private func write(_ data: Data, to handle: FileHandle) {
        let fd = handle.fileDescriptor
        _ = fcntl(fd, F_SETNOSIGPIPE, 1)
        Thread.detachNewThread {
            let bytes = [UInt8](data)
            var offset = 0
            while offset < bytes.count {
                let count = bytes[offset...].withUnsafeBytes { Darwin.write(fd, $0.baseAddress, $0.count) }
                if count < 0 && errno == EINTR { continue }
                guard count > 0 else { break }
                offset += count
            }
            try? handle.close()
        }
    }

    private func read(_ handle: FileHandle, _ handler: @escaping @Sendable (Data?) -> Void) {
        Thread.detachNewThread { [self] in
            // read(2) returns what is available; FileHandle.read(upToCount:)
            // would wait for the full count and delay streaming.
            var buffer = [UInt8](repeating: 0, count: 64 << 10)
            while true {
                let count = buffer.withUnsafeMutableBytes { Darwin.read(handle.fileDescriptor, $0.baseAddress, $0.count) }
                if count < 0 && errno == EINTR { continue }
                guard count > 0 else { break }
                handler(Data(buffer[..<count]))
            }
            handler(nil)
            try? handle.close()
            settle { $0.open -= 1 }
        }
    }

    private func settle(_ change: (Child) -> Void) {
        lock.lock()
        change(self)
        var done: (@Sendable (Int32) -> Void)?
        var result: Int32 = 0
        if open == 0, let status, let finished {
            done = finished
            result = status
            self.finished = nil
        }
        lock.unlock()
        done?(result)
    }

    private static func reason(_ error: Error) -> String {
        let ns = error as NSError
        if let underlying = ns.userInfo[NSUnderlyingErrorKey] as? NSError, underlying.domain == NSPOSIXErrorDomain,
           let code = POSIXErrorCode(rawValue: Int32(underlying.code)) {
            return String(cString: strerror(code.rawValue))
        }
        return ns.localizedDescription
    }
}

/// Collects bounded output from both reader threads.
private final class Capture: @unchecked Sendable {
    private let lock = NSLock()
    private let limit: Int
    private var value = ProcessOutput(status: 0, stdout: Data(), stderr: Data(), stdoutTruncated: false, stderrTruncated: false)

    init(limit: Int) { self.limit = limit }

    func append(_ data: Data?, to buffer: WritableKeyPath<ProcessOutput, Data>, truncated: WritableKeyPath<ProcessOutput, Bool>) {
        guard let data else { return }
        lock.lock()
        defer { lock.unlock() }
        let room = limit - value[keyPath: buffer].count
        if data.count > room { value[keyPath: truncated] = true }
        if room > 0 { value[keyPath: buffer].append(data.prefix(room)) }
    }

    func output(status: Int32) -> ProcessOutput {
        lock.lock()
        defer { lock.unlock() }
        var output = value
        output.status = status
        return output
    }
}

/// Resumes a continuation exactly once, whichever comes first: a result or
/// the continuation itself.
private final class Completion<Value: Sendable>: @unchecked Sendable {
    private let lock = NSLock()
    private var continuation: CheckedContinuation<Value, Error>?
    private var result: Result<Value, Error>?
    private var done = false

    func attach(_ continuation: CheckedContinuation<Value, Error>) {
        lock.lock()
        if let result {
            lock.unlock()
            continuation.resume(with: result)
            return
        }
        self.continuation = continuation
        lock.unlock()
    }

    /// Returns whether this call delivered the result.
    @discardableResult
    func resume(_ result: Result<Value, Error>) -> Bool {
        lock.lock()
        guard !done else {
            lock.unlock()
            return false
        }
        done = true
        let continuation = self.continuation
        if continuation == nil { self.result = result }
        lock.unlock()
        continuation?.resume(with: result)
        return true
    }
}

/// Decodes a byte stream as UTF-8 without splitting a character. Used from
/// one reader thread only.
private final class TextDecoder: @unchecked Sendable {
    private var pending = Data()

    func decode(_ data: Data?) -> String {
        guard let data else {
            defer { pending = Data() }
            return String(decoding: pending, as: UTF8.self)
        }
        pending.append(data)
        let cut = Self.completePrefix(pending)
        let text = String(decoding: pending.prefix(cut), as: UTF8.self)
        pending = Data(pending.suffix(from: pending.startIndex + cut))
        return text
    }

    /// The length of the longest prefix that does not end inside a character.
    private static func completePrefix(_ data: Data) -> Int {
        let bytes = [UInt8](data.suffix(4))
        for (back, byte) in bytes.reversed().enumerated() {
            if byte & 0b1100_0000 == 0b1000_0000 { continue } // continuation byte
            let length = byte < 0xC0 ? 1 : byte >= 0xF0 ? 4 : byte >= 0xE0 ? 3 : 2
            return length > back + 1 ? data.count - back - 1 : data.count
        }
        return data.count
    }
}

/// Splits a byte stream into lines without their newline; the remainder is
/// returned at end of file. Used from one reader thread only.
private final class LineSplitter: @unchecked Sendable {
    private var pending = Data()

    func split(_ data: Data?) -> [String] {
        guard let data else {
            defer { pending = Data() }
            return pending.isEmpty ? [] : [String(decoding: pending, as: UTF8.self)]
        }
        pending.append(data)
        var lines: [String] = []
        while let newline = pending.firstIndex(of: UInt8(ascii: "\n")) {
            lines.append(String(decoding: pending[pending.startIndex..<newline], as: UTF8.self))
            pending = Data(pending[(newline + 1)...])
        }
        return lines
    }
}

extension Duration {
    var timeInterval: TimeInterval {
        let (seconds, attoseconds) = components
        return TimeInterval(seconds) + TimeInterval(attoseconds) / 1e18
    }
}
