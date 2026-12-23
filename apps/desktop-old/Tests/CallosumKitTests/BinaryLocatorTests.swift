@testable import CallosumKit
import Foundation
import Testing

@Suite struct BinaryLocatorTests {
    @Test func prefersTheConfiguredPath() throws {
        let fixture = try LookupFixture()
        defer { fixture.remove() }
        let configured = try fixture.executable("callosum", in: "configured")
        let env = try fixture.executable("callosum", in: "env")
        try fixture.executable("callosum", in: "path")
        let bundle = try appBundle(in: fixture, with: [.callosum])
        let locator = BinaryLocator(
            configured: [.callosum: configured.path],
            environment: ["CALLOSUM_BIN": env.path, "PATH": fixture.root.appendingPathComponent("path").path],
            bundle: bundle)
        #expect(locator.locate(.callosum)?.path == configured.path)
    }

    @Test func thenTheEnvironmentVariable() throws {
        let fixture = try LookupFixture()
        defer { fixture.remove() }
        let env = try fixture.executable("callosum-review", in: "env")
        try fixture.executable("callosum-review", in: "path")
        let bundle = try appBundle(in: fixture, with: [.review])
        let locator = BinaryLocator(
            configured: [.review: fixture.root.appendingPathComponent("missing/callosum-review").path],
            environment: ["CALLOSUM_REVIEW_BIN": env.path, "PATH": fixture.root.appendingPathComponent("path").path],
            bundle: bundle)
        #expect(locator.locate(.review)?.path == env.path)
    }

    @Test func thenASiblingOfTheOtherBinary() throws {
        let fixture = try LookupFixture()
        defer { fixture.remove() }
        let callosum = try fixture.executable("callosum", in: "bin")
        let review = try fixture.executable("callosum-review", in: "bin")
        try fixture.executable("callosum-review", in: "path")
        try fixture.executable("callosum", in: "path")
        let path = fixture.root.appendingPathComponent("path").path

        let bundle = try appBundle(in: fixture, with: Binary.allCases)
        let fromConfigured = BinaryLocator(configured: [.callosum: callosum.path], environment: ["PATH": path], bundle: bundle)
        #expect(fromConfigured.locate(.review)?.path == review.path)

        let fromEnvironment = BinaryLocator(environment: ["CALLOSUM_REVIEW_BIN": review.path, "PATH": path], bundle: bundle)
        #expect(fromEnvironment.locate(.callosum)?.path == callosum.path)
    }

    @Test func bundledHelpersWinOverPATHAndDoNotNeedIt() throws {
        let fixture = try LookupFixture()
        defer { fixture.remove() }
        let bundle = try appBundle(in: fixture, with: Binary.allCases)
        for binary in Binary.allCases {
            let bundled = fixture.root.appendingPathComponent("Callosum.app/Contents/MacOS/\(binary.rawValue)")
            try fixture.executable(binary.rawValue, in: "path")
            let path = fixture.root.appendingPathComponent("path").path

            #expect(BinaryLocator(environment: ["PATH": path], bundle: bundle).locate(binary)?.path == bundled.path)
            #expect(BinaryLocator(environment: [:], bundle: bundle).locate(binary)?.path == bundled.path)
        }
    }

    private func appBundle(in fixture: LookupFixture, with helpers: [Binary]) throws -> Bundle {
        let macOS = "Callosum.app/Contents/MacOS"
        try fixture.executable("CallosumDesktop", in: macOS)
        for binary in helpers {
            try fixture.executable(binary.rawValue, in: macOS)
        }
        let url = fixture.root.appendingPathComponent("Callosum.app")
        let info = try PropertyListEncoder().encode(["CFBundleExecutable": "CallosumDesktop"])
        try info.write(to: url.appendingPathComponent("Contents/Info.plist"))
        return try #require(Bundle(url: url))
    }

    @Test func thenPATHInOrder() throws {
        let fixture = try LookupFixture()
        defer { fixture.remove() }
        try fixture.executable("callosum", in: "first")
        let second = try fixture.executable("callosum-review", in: "second")
        try fixture.executable("callosum-review", in: "third")
        let notExecutable = fixture.root.appendingPathComponent("first/callosum-review")
        try "".write(to: notExecutable, atomically: true, encoding: .utf8)
        let path = ["first", "second", "third"].map { fixture.root.appendingPathComponent($0).path }.joined(separator: ":")

        let locator = BinaryLocator(environment: ["PATH": path])
        #expect(locator.locate(.review)?.path == second.path)
    }

    @Test func missingBinaryIsNil() throws {
        let fixture = try LookupFixture()
        defer { fixture.remove() }
        let locator = BinaryLocator(environment: ["PATH": fixture.root.path])
        #expect(locator.locate(.callosum) == nil)
    }
}
private struct LookupFixture {
    let root: URL

    init() throws {
        let base = ProcessInfo.processInfo.environment["TMPDIR"].map { URL(fileURLWithPath: $0) }
            ?? FileManager.default.temporaryDirectory
        root = base.resolvingSymlinksInPath().appendingPathComponent("binary-locator-\(UUID().uuidString)")
        try FileManager.default.createDirectory(at: root, withIntermediateDirectories: false)
    }

    @discardableResult
    func executable(_ name: String, in directory: String) throws -> URL {
        let dir = root.appendingPathComponent(directory)
        try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        let file = dir.appendingPathComponent(name)
        try "#!/bin/sh\n".write(to: file, atomically: true, encoding: .utf8)
        try FileManager.default.setAttributes([.posixPermissions: 0o755], ofItemAtPath: file.path)
        return file
    }

    func remove() {
        try? FileManager.default.removeItem(at: root)
    }
}
