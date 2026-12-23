import Foundation

/// A command the app runs.
public enum Binary: String, Sendable, CaseIterable {
    case callosum = "callosum"
    case review = "callosum-review"

    /// The environment variable that names this binary.
    public var environmentKey: String {
        switch self {
        case .callosum: "CALLOSUM_BIN"
        case .review: "CALLOSUM_REVIEW_BIN"
        }
    }

    var other: Binary { self == .callosum ? .review : .callosum }
}

/// Finds `callosum` and `callosum-review`: a path set in the app, then the
/// environment variable, a sibling of the other explicitly located binary,
/// the app bundle, then `PATH`.
/// Only executable files count.
public struct BinaryLocator: Sendable {
    /// Paths set in the app, by binary.
    public var configured: [Binary: String]
    public var environment: [String: String]
    private let bundledExecutables: URL?

    public init(configured: [Binary: String] = [:], environment: [String: String] = ProcessInfo.processInfo.environment) {
        self.init(configured: configured, environment: environment, bundle: .main)
    }

    init(configured: [Binary: String] = [:], environment: [String: String], bundle: Bundle) {
        self.configured = configured
        self.environment = environment
        bundledExecutables = bundle.bundleURL.pathExtension == "app" ? bundle.executableURL?.deletingLastPathComponent() : nil
    }

    public func locate(_ binary: Binary) -> URL? {
        var candidates = explicit(binary)
        candidates += explicit(binary.other).map { URL(fileURLWithPath: $0).deletingLastPathComponent().appendingPathComponent(binary.rawValue).path }
        if let bundledExecutables {
            candidates.append(bundledExecutables.appendingPathComponent(binary.rawValue).path)
        }
        candidates += (environment["PATH"] ?? "").split(separator: ":").map { "\($0)/\(binary.rawValue)" }
        return candidates.first(where: Self.isExecutableFile).map { URL(fileURLWithPath: $0) }
    }

    /// The `callosum-computer` packaged next to `callosum`. It is not looked up
    /// elsewhere, so that both helpers come from the same build.
    public static func computerTool(nextTo callosum: URL) -> URL? {
        let url = callosum.deletingLastPathComponent().appendingPathComponent("callosum-computer")
        return isExecutableFile(url.path) ? url : nil
    }

    /// The configured path and the environment variable, in that order.
    private func explicit(_ binary: Binary) -> [String] {
        [configured[binary], environment[binary.environmentKey]].compactMap { $0 }.filter { !$0.isEmpty }
    }

    private static func isExecutableFile(_ path: String) -> Bool {
        var isDirectory: ObjCBool = false
        return FileManager.default.fileExists(atPath: path, isDirectory: &isDirectory) && !isDirectory.boolValue
            && FileManager.default.isExecutableFile(atPath: path)
    }
}
