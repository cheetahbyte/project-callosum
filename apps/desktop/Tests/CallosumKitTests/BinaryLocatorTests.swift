import CallosumKit
import Foundation
import Testing

@Suite struct BinaryLocatorTests {
    @Test func prefersTheConfiguredPath() throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let configured = try fixture.script("callosum", in: "configured", "")
        let env = try fixture.script("callosum", in: "env", "")
        try fixture.script("callosum", in: "path", "")
        let locator = BinaryLocator(
            configured: [.callosum: configured.path],
            environment: ["CALLOSUM_BIN": env.path, "PATH": fixture.root.appendingPathComponent("path").path])
        #expect(locator.locate(.callosum)?.path == configured.path)
    }

    @Test func thenTheEnvironmentVariable() throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let env = try fixture.script("callosum-review", in: "env", "")
        try fixture.script("callosum-review", in: "path", "")
        let locator = BinaryLocator(
            configured: [.review: fixture.root.appendingPathComponent("missing/callosum-review").path],
            environment: ["CALLOSUM_REVIEW_BIN": env.path, "PATH": fixture.root.appendingPathComponent("path").path])
        #expect(locator.locate(.review)?.path == env.path)
    }

    @Test func thenASiblingOfTheOtherBinary() throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let callosum = try fixture.script("callosum", in: "bin", "")
        let review = try fixture.script("callosum-review", in: "bin", "")
        try fixture.script("callosum-review", in: "path", "")
        try fixture.script("callosum", in: "path", "")
        let path = fixture.root.appendingPathComponent("path").path

        let fromConfigured = BinaryLocator(configured: [.callosum: callosum.path], environment: ["PATH": path])
        #expect(fromConfigured.locate(.review)?.path == review.path)

        let fromEnvironment = BinaryLocator(environment: ["CALLOSUM_REVIEW_BIN": review.path, "PATH": path])
        #expect(fromEnvironment.locate(.callosum)?.path == callosum.path)
    }

    @Test func thenPATHInOrder() throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        try fixture.script("callosum", in: "first", "")
        let second = try fixture.script("callosum-review", in: "second", "")
        try fixture.script("callosum-review", in: "third", "")
        let notExecutable = fixture.root.appendingPathComponent("first/callosum-review")
        try "".write(to: notExecutable, atomically: true, encoding: .utf8)
        let path = ["first", "second", "third"].map { fixture.root.appendingPathComponent($0).path }.joined(separator: ":")

        let locator = BinaryLocator(environment: ["PATH": path])
        #expect(locator.locate(.review)?.path == second.path)
    }

    @Test func missingBinaryIsNil() throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let locator = BinaryLocator(environment: ["PATH": fixture.root.path])
        #expect(locator.locate(.callosum) == nil)
    }
}
