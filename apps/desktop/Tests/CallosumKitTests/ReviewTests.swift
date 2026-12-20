import CallosumKit
import Foundation
import Testing

@Suite struct ReviewTests {
    @Test func decodesHelperJSONIgnoringExtraFields() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let helper = try fixture.script("callosum-review", """
            cat <<'EOF'
            {"root":"/work/repo","head":"1111111","branch":"main","extra":1,"files":[
             {"path":"a.txt","status":"modified","diff":"@@ -1 +1 @@\\n-a\\n+b\\n","truncated":false,"mode":"100644"},
             {"path":"big.bin","status":"added","diff":"@@ ...","truncated":true}]}
            EOF
            """)
        let result = await Review.load(helper: helper, checkout: fixture.checkout)

        #expect(try fixture.arguments(of: "callosum-review") == ["--cwd", fixture.checkout.path])
        #expect(try fixture.directory(of: "callosum-review") == fixture.checkout.path)
        #expect(result == .ready(ReviewSnapshot(root: "/work/repo", head: "1111111", branch: "main", files: [
            ReviewFile(path: "a.txt", status: "modified", diff: "@@ -1 +1 @@\n-a\n+b\n", truncated: false),
            ReviewFile(path: "big.bin", status: "added", diff: "@@ ...", truncated: true),
        ])))
    }

    @Test func missingHelperIsDistinct() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let absent = fixture.root.appendingPathComponent("callosum-review")
        #expect(await Review.load(helper: nil, checkout: fixture.checkout) == .missing(path: nil))
        #expect(await Review.load(helper: absent, checkout: fixture.checkout) == .missing(path: absent.path))
    }

    @Test func failingHelperKeepsStatusAndStderr() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let helper = try fixture.script("callosum-review", """
            echo 'callosum-review: not a git repository' >&2
            exit 2
            """)
        let result = await Review.load(helper: helper, checkout: fixture.checkout)
        #expect(result == .failed(.failed(status: 2, stderr: "callosum-review: not a git repository\n")))
    }

    @Test func malformedOutputIsDistinct() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        for output in ["not json", #"{"root":"/r","head":"h","branch":"b","files":[{"path":"a"}]}"#, "[]"] {
            let helper = try fixture.script("callosum-review", "printf '%s' '\(output)'")
            let result = await Review.load(helper: helper, checkout: fixture.checkout)
            guard case .malformed = result else {
                Issue.record("expected malformed for \(output), got \(result)")
                continue
            }
        }
    }
}
