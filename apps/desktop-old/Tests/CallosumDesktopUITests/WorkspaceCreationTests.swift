import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

/// A synthetic Git repository in the fixture checkout and a fixture
/// `callosum` whose `workspace create` adds a real linked worktree with the
/// installed git, as the command does, and prints its JSON.
@MainActor
private struct WorkspaceHarness {
    let fixture: Fixture
    let suite = "callosum-desktop-workspace-tests-\(UUID().uuidString)"
    let defaults: UserDefaults
    let git = URL(fileURLWithPath: "/usr/bin/git")
    /// Where the fixture command adds the worktree.
    var linked: String { fixture.root.appendingPathComponent("linked").path }

    init(create: String? = nil) throws {
        fixture = try Fixture()
        defaults = UserDefaults(suiteName: suite)!
        try gitFixture(["init", "-q", "-b", "main"])
        try "source\n".write(to: fixture.checkout.appendingPathComponent("README.md"), atomically: true, encoding: .utf8)
        try gitFixture(["add", "README.md"])
        try gitFixture(["commit", "-q", "-m", "initial"])
        let defaultCreate = #"""
            /usr/bin/git -c core.hooksPath=/dev/null worktree add --detach --quiet -- "$root/linked" HEAD >&2 || exit 1
            printf '{"version":1,"path":"%s","base":"%s","source":"%s"}\n' "$root/linked" "$(/usr/bin/git rev-parse HEAD)" "$(pwd -P)"
            """#
        try fixture.script("callosum", #"""
            root='\#(fixture.root.path)'
            if [ "$1" = workspace ] && [ "$2" = create ] && [ $# -eq 2 ]; then
              pwd -P > "$root/create.cwd"
              echo x >> "$root/create.count"
              \#(create ?? defaultCreate)
            elif [ "$1" = read ] && [ "$2" = conversations ] && [ $# -eq 2 ]; then
              printf '%s\n' '{"version":1,"conversations":[]}'
            elif [ "$1" = read ] && [ "$2" = threads ] && [ $# -eq 2 ]; then
              printf '%s\n' '{"version":1,"threads":[]}'
            else
              echo 'unexpected callosum invocation' >&2
              exit 2
            fi
            """#)
    }

    func model() -> AppModel {
        AppModel(defaults: defaults,
                 environment: ["PATH": "", "CALLOSUM_BIN": fixture.root.appendingPathComponent("callosum").path],
                 git: git)
    }

    /// The directory `workspace create` ran in, and how often it ran.
    var createdIn: String? {
        try? String(contentsOf: fixture.root.appendingPathComponent("create.cwd"), encoding: .utf8)
            .trimmingCharacters(in: .newlines)
    }

    var creations: Int {
        let log = try? String(contentsOf: fixture.root.appendingPathComponent("create.count"), encoding: .utf8)
        return log?.split(separator: "\n").count ?? 0
    }

    func gitFixture(_ arguments: [String]) throws {
        let process = Process()
        process.executableURL = git
        process.arguments = ["-C", fixture.checkout.path, "-c", "commit.gpgsign=false"] + arguments
        process.environment = [
            "PATH": "/usr/bin:/bin", "HOME": fixture.root.path, "GIT_CONFIG_GLOBAL": "/dev/null", "GIT_CONFIG_NOSYSTEM": "1",
            "GIT_AUTHOR_NAME": "Fixture", "GIT_AUTHOR_EMAIL": "fixture@example.invalid",
            "GIT_COMMITTER_NAME": "Fixture", "GIT_COMMITTER_EMAIL": "fixture@example.invalid",
        ]
        try process.run()
        process.waitUntilExit()
        if process.terminationStatus != 0 { throw CommandError.failed(status: process.terminationStatus, stderr: "git \(arguments)") }
    }

    func remove() {
        defaults.removePersistentDomain(forName: suite)
        fixture.remove()
    }
}

@MainActor
@Suite struct WorkspaceCreationTests {
    @Test func createsASecondCheckoutAndOpensANewConversationThere() async throws {
        let harness = try WorkspaceHarness()
        defer { harness.remove() }
        let model = harness.model()
        await model.addProject(harness.fixture.checkout).value
        #expect(model.selectedCheckout?.path == harness.fixture.checkout.path)
        #expect(model.canCreateWorkspace)
        await model.newConversation().value
        model.draft = "unsent in the source"
        model.isInspectorShown = true

        let task = try #require(model.createWorkspace())
        #expect(model.workspaceCreation == .loading)
        #expect(!model.canCreateWorkspace, "one creation at a time")
        #expect(model.createWorkspace() == nil)
        await task.value

        #expect(harness.creations == 1)
        #expect(harness.createdIn == harness.fixture.checkout.path)
        #expect(model.workspaceCreation.value?.path == harness.linked)
        #expect(model.workspaceCreation.value?.source == harness.fixture.checkout.path)
        #expect(model.checkouts.value?.map(\.path) == [harness.fixture.checkout.path, harness.linked])
        #expect(model.checkouts.value?.last?.isDetached == true)
        #expect(model.selectedCheckout?.path == harness.linked)
        #expect(model.detail == .newConversation)
        #expect(model.draft == "", "the new checkout's composer starts empty")
        #expect(model.wantsComposerFocus)
        #expect(model.isInspectorShown)
        #expect(model.conversations == .loaded([]))
        #expect(model.projectThreads == .loaded([]))
        let readme = try String(contentsOfFile: harness.linked + "/README.md", encoding: .utf8)
        #expect(readme == "source\n")

        // The source checkout's draft is still there.
        let source = try #require(model.checkouts.value?.first)
        await model.selectCheckout(source, detail: .newConversation).value
        #expect(model.draft == "unsent in the source")
    }

    @Test func aRefusalIsShownAndChangesNothing() async throws {
        let harness = try WorkspaceHarness(create: """
            echo 'callosum: unknown revision "HEAD"' >&2
            exit 1
            """)
        defer { harness.remove() }
        let model = harness.model()
        await model.addProject(harness.fixture.checkout).value

        await model.createWorkspace()?.value

        guard case .failed(let message) = model.workspaceCreation else {
            Issue.record("Expected the creation to fail, got \(model.workspaceCreation)")
            return
        }
        #expect(message.contains(#"unknown revision "HEAD""#))
        #expect(model.checkouts.value?.map(\.path) == [harness.fixture.checkout.path])
        #expect(model.selectedCheckout?.path == harness.fixture.checkout.path)
        #expect(model.detail == .newConversation, "the refusal leaves the project composer open")
        #expect(model.canCreateWorkspace, "it can be tried again")
        model.dismissWorkspaceCreation()
        #expect(model.workspaceCreation == .idle)
    }

    @Test func aSelectionChangedDuringCreationIsKept() async throws {
        let harness = try WorkspaceHarness(create: #"""
            sleep 0.3
            /usr/bin/git -c core.hooksPath=/dev/null worktree add --detach --quiet -- "$root/linked" HEAD >&2 || exit 1
            printf '{"version":1,"path":"%s","base":"%s","source":"%s"}\n' "$root/linked" "$(/usr/bin/git rev-parse HEAD)" "$(pwd -P)"
            """#)
        defer { harness.remove() }
        let model = harness.model()
        await model.addProject(harness.fixture.checkout).value

        let task = try #require(model.createWorkspace())
        model.selectProject(nil)
        await task.value

        #expect(model.workspaceCreation.value?.path == harness.linked, "the result is still reported")
        #expect(model.selectedProject == nil)
        #expect(model.selectedCheckout == nil)
        #expect(model.detail == nil)
    }

    @Test func anotherCheckoutChosenDuringCreationStaysSelected() async throws {
        let harness = try WorkspaceHarness(create: #"""
            sleep 0.3
            /usr/bin/git -c core.hooksPath=/dev/null worktree add --detach --quiet -- "$root/linked" HEAD >&2 || exit 1
            printf '{"version":1,"path":"%s","base":"%s","source":"%s"}\n' "$root/linked" "$(/usr/bin/git rev-parse HEAD)" "$(pwd -P)"
            """#)
        defer { harness.remove() }
        let other = harness.fixture.root.appendingPathComponent("other")
        try FileManager.default.createDirectory(at: other, withIntermediateDirectories: true)
        let model = harness.model()
        await model.addProject(harness.fixture.checkout).value

        let task = try #require(model.createWorkspace())
        await model.selectCheckout(Checkout(path: other.path)).value
        await task.value

        #expect(model.checkouts.value?.map(\.path) == [harness.fixture.checkout.path, harness.linked], "the new checkout is listed")
        #expect(model.selectedCheckout?.path == other.path)
        #expect(model.detail == nil)
    }

    @Test func nothingIsCreatedWithoutACheckoutOrCommand() async throws {
        let harness = try WorkspaceHarness()
        defer { harness.remove() }
        let model = harness.model()
        #expect(!model.canCreateWorkspace)
        #expect(model.createWorkspace() == nil)

        let noCommand = AppModel(defaults: harness.defaults, environment: ["PATH": ""], git: harness.git)
        await noCommand.addProject(harness.fixture.checkout).value
        #expect(noCommand.selectedCheckout != nil)
        #expect(!noCommand.canCreateWorkspace)
        #expect(noCommand.createWorkspace() == nil)
        #expect(harness.creations == 0)
    }
}
