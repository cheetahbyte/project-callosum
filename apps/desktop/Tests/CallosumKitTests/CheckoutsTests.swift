import CallosumKit
import Foundation
import Testing

@Suite struct CheckoutsTests {
    @Test func parsesWorktreeListPorcelain() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let git = try fixture.script("git", """
            cat <<'EOF'
            worktree /work/repo.git
            bare

            worktree /work/repo
            HEAD 1111111111111111111111111111111111111111
            branch refs/heads/main

            worktree /work/repo-detached
            HEAD 2222222222222222222222222222222222222222
            detached

            worktree /work/repo with space
            HEAD 3333333333333333333333333333333333333333
            branch refs/heads/feature/x
            locked
            prunable gitdir file points to non-existent location

            EOF
            """)
        let checkouts = await Checkouts.list(in: fixture.checkout, git: git)

        #expect(try fixture.arguments(of: "git") == ["worktree", "list", "--porcelain"])
        #expect(try fixture.directory(of: "git") == fixture.checkout.path)
        #expect(checkouts == [
            Checkout(path: "/work/repo.git", isBare: true),
            Checkout(path: "/work/repo", head: "1111111111111111111111111111111111111111", branch: "main"),
            Checkout(path: "/work/repo-detached", head: "2222222222222222222222222222222222222222", isDetached: true),
            Checkout(path: "/work/repo with space", head: "3333333333333333333333333333333333333333", branch: "feature/x",
                     isLocked: true, isPrunable: true),
        ])
    }

    @Test func nonRepositoryYieldsItself() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let git = try fixture.script("git", """
            echo 'fatal: not a git repository (or any of the parent directories): .git' >&2
            exit 128
            """)
        let checkouts = await Checkouts.list(in: fixture.checkout, git: git)
        #expect(checkouts == [Checkout(path: fixture.checkout.path)])
    }

    @Test func missingGitYieldsTheDirectory() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let checkouts = await Checkouts.list(in: fixture.checkout, git: fixture.root.appendingPathComponent("git"))
        #expect(checkouts == [Checkout(path: fixture.checkout.path)])
    }
}
