import CallosumKit
import Foundation

/// This Mac's copies of the files in one chat of a personal host. The host
/// names a file by run and index; its own path means nothing here. A file is
/// fetched only when something shows or opens it, and the copies go with the app.
@MainActor final class HostedFiles {
    struct Reference: Equatable {
        let store: HostedFiles
        let runID: String
        let index: Int
        let size: Int64
        /// Whether the host treats it as an image, which bounds its size.
        let isImage: Bool

        nonisolated static func == (a: Self, b: Self) -> Bool {
            a.store === b.store && a.runID == b.runID && a.index == b.index && a.size == b.size && a.isImage == b.isImage
        }
    }

    private let command: PersonalHostCommand
    private let assistantID: String
    private let directory = FileManager.default.temporaryDirectory.appendingPathComponent("callosum-host-files-\(UUID().uuidString)")
    private var fetches: [URL: Task<Void, Error>] = [:]

    init(command: PersonalHostCommand, assistantID: String) {
        self.command = command
        self.assistantID = assistantID
    }

    /// Where this Mac keeps its copy: a folder per file, so a name cannot clash.
    func destination(runID: String, index: Int, name: String) -> URL {
        let run = runID.addingPercentEncoding(withAllowedCharacters: .alphanumerics) ?? "run"
        return directory.appendingPathComponent("\(run)-\(index)").appendingPathComponent(Self.safeName(name))
    }

    /// Fetches the file to `url` unless it is there. Concurrent calls share one fetch.
    func fetch(_ file: Reference, to url: URL) async throws {
        if let running = fetches[url] { return try await running.value }
        if FileManager.default.fileExists(atPath: url.path) { return }
        let task = Task {
            defer { fetches[url] = nil }
            let data = try await command.attachment(assistantID: assistantID, runID: file.runID, index: file.index)
            try Task.checkCancellation()
            guard data.count == file.size else { throw CommandError.invalidRequest("The host did not send the whole file.") }
            try FileManager.default.createDirectory(at: url.deletingLastPathComponent(), withIntermediateDirectories: true,
                                                    attributes: [.posixPermissions: 0o700])
            do {
                try data.write(to: url, options: .atomic)
                try FileManager.default.setAttributes([.posixPermissions: 0o600], ofItemAtPath: url.path)
            } catch {
                try? FileManager.default.removeItem(at: url)
                throw error
            }
        }
        fetches[url] = task
        try await task.value
    }

    func removeAll() {
        for fetch in fetches.values { fetch.cancel() }
        try? FileManager.default.removeItem(at: directory)
    }

    /// The host's name as one path component.
    private static func safeName(_ name: String) -> String {
        let unsafe = CharacterSet(charactersIn: "/\\:").union(.controlCharacters)
        let clean = name.components(separatedBy: unsafe).joined(separator: "_")
        return ["", ".", ".."].contains(clean) ? "file" : clean
    }
}
