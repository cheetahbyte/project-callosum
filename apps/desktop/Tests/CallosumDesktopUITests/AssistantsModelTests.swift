@testable import CallosumDesktopUI
import CallosumKit
import Foundation
import Testing

/// A fake `callosum` that keeps a tiny assistant store in the fixture
/// directory and appends every invocation to `calls.log`.
@MainActor
private struct Harness {
    let fixture: Fixture
    let tool: URL
    let box: ContextBox
    let model: AssistantsModel

    @MainActor final class ContextBox { var value: AssistantsContext? }

    init(createFails: Bool = false, removeFails: Bool = false, liveWork: Bool = false) throws {
        fixture = try Fixture()
        let root = fixture.root.path
        let workspace = fixture.checkout.path
        tool = try fixture.script("callosum", #"""
            root='\#(root)'
            printf '%s\n' "$(printf '%s|' "$@")" >> "$root/calls.log"
            case "$1 $2" in
            "read assistants")
              if [ -f "$root/created" ]; then
                printf '%s\n' '{"version":1,"assistants":[{"id":"a1","name":"amy","created":"2026-12-20T10:00:00Z"}]}'
              else
                printf '%s\n' '{"version":1,"assistants":[]}'
              fi ;;
            "read assistant")
              [ -f "$root/created" ] || { echo 'callosum: no assistant' >&2; exit 1; }
              work='[]'
              [ -f "$root/triggered" ] && work='[{"id":"w1","triggered":"2026-12-20T12:00:00Z","run_id":"run-9","conversation_id":"conv-9","outcome":"completed","live":false}]'
              \#(liveWork ? "work='[{\"id\":\"w-live\",\"triggered\":\"2026-12-20T12:00:00Z\",\"run_id\":\"run-live\",\"conversation_id\":\"conv-live\",\"outcome\":\"unfinished\",\"live\":true}]'" : "")
              projects='[]'
              [ -f "$root/in-crumble" ] && projects='[{"id":"p1","name":"crumble","workspace":"/checkouts/crumble"}]'
              mine=''
              [ -f "$root/assigned" ] && mine=',{"id":"r-new","workspace":"\#(workspace)","objective":"fresh","created":"2026-12-20T11:30:00Z","ended":null,"memory":[],"work":[]}'
              printf '%s\n' '{"version":1,"assistant":{"id":"a1","name":"amy","created":"2026-12-20T10:00:00Z"},"memory":[{"id":"m0","text":"be brief","created":"2026-12-20T10:01:00Z","forgotten":null}],"responsibilities":[{"id":"r-here","workspace":"\#(workspace)","objective":"run the checks","created":"2026-12-20T11:00:00Z","ended":null,"memory":[{"id":"m1","text":"only here","created":"2026-12-20T11:01:00Z","forgotten":null}],"work":'"$work"'},{"id":"r-away","workspace":"/elsewhere","objective":"other dir","created":"2026-12-20T11:10:00Z","ended":null,"memory":[],"work":[]},{"id":"r-ended","workspace":"\#(workspace)","objective":"old","created":"2026-12-20T11:20:00Z","ended":"2026-12-20T11:21:00Z","memory":[],"work":[]}'"$mine"'],"projects":'"$projects"'}' ;;
            "read projects")
              printf '%s\n' '{"version":1,"projects":[{"id":"p1","name":"crumble","created_at":"2026-12-20T10:00:00Z"},{"id":"p2","name":"cortex","created_at":"2026-12-20T10:00:00Z"}]}' ;;
            "project agent")
              case "$3|$4|$5|$6" in
              '--|add|amy|crumble') : > "$root/in-crumble" ;;
              '--|remove|amy|crumble') rm "$root/in-crumble" ;;
              *) exit 8 ;;
              esac ;;
            "assistant avatar") [ "$3|$4|$5|$6|$7" = '--|a1|mug|fluffy|#3b82f6' ] || exit 8 ;;
            "assistant create")
              \#(createFails ? "echo 'callosum: an assistant with that name exists' >&2; exit 1" : ": > \"$root/created\"") ;;
            "assistant remove")
              [ "$3|$4" = '--|amy' ] || exit 8
              \#(removeFails ? "echo 'callosum: assistant has active work' >&2; exit 1" : "rm \"$root/created\"") ;;
            "assistant remember") [ "$3|$4|$5" = '--|amy|prefer concise notes' ] || exit 8 ;;
            "assistant assign") : > "$root/assigned" ;;
            "assistant trigger")
              echo 'conversation=conv-9 run=run-9' >&2
              printf 'all green'
              : > "$root/triggered" ;;
            *) exit 2 ;;
            esac
            """#)
        box = ContextBox()
        box.value = AssistantsContext(executable: tool, checkout: Checkout(path: workspace))
        let box = box
        model = AssistantsModel(context: { box.value })
    }

    /// The recorded invocations, one per line, arguments separated by `|`.
    var calls: [String] {
        let text = (try? String(contentsOf: fixture.root.appendingPathComponent("calls.log"), encoding: .utf8)) ?? ""
        return text.split(separator: "\n").map(String.init)
    }

    var nonReadCalls: [String] { calls.filter { !$0.hasPrefix("read|") } }

    func opened() async throws {
        try fixture.create()
        await model.reload().value
    }
}

extension Fixture {
    /// Makes the store start with an existing assistant.
    fileprivate func create() throws {
        try Data().write(to: root.appendingPathComponent("created"))
    }
}

@MainActor @Suite struct AssistantsModelTests {
    @Test func openingOnlyReadsAndShowsScopedMemoryAndResponsibilities() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try await h.opened()
        await h.model.select("amy").value

        #expect(h.model.assistants.value?.map(\.name) == ["amy"])
        let detail = try #require(h.model.detail.value)
        let profileTarget = try #require(h.model.profileTarget)
        #expect(profileTarget.id == "a1")
        #expect(profileTarget.executable == h.tool)
        #expect(profileTarget.checkout.path == h.fixture.checkout.path)
        #expect(detail.memory.map(\.text) == ["be brief"])
        #expect(detail.responsibilities.map(\.id) == ["r-here", "r-away", "r-ended"])
        #expect(detail.responsibilities[0].memory.map(\.text) == ["only here"])
        #expect(h.nonReadCalls.isEmpty)
        #expect(h.model.session == nil)
    }

    @Test func remembersWithoutAProjectButCannotAssignWorkThere() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        h.box.value = AssistantsContext(executable: h.tool, checkout: Checkout(path: h.fixture.checkout.path), canWork: false)
        try await h.opened()
        await h.model.select("amy").value
        h.model.objective = "Check the build"
        h.model.memoryDraft = "prefer concise notes"
        #expect(!h.model.canAssign)
        let responsibility = try #require(h.model.detail.value?.responsibilities.first)
        #expect(!h.model.canTrigger(responsibility))
        await h.model.remember().value
        #expect(h.model.memoryDraft.isEmpty)
        #expect(h.model.actionError == nil)
        #expect(h.nonReadCalls == ["assistant|remember|--|amy|prefer concise notes|"])
    }

    @Test func noAssistantsIsAnEmptyListNotAnError() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.model.reload().value
        #expect(h.model.assistants.value == [])
    }

    @Test func createRecordsOnlyTheNameThenSelectsIt() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        h.model.newName = "  amy "
        await h.model.create().value

        #expect(h.nonReadCalls == ["assistant|create|--|amy|"])
        #expect(h.model.selected == "amy")
        #expect(h.model.assistants.value?.map(\.name) == ["amy"])
        #expect(h.model.newName.isEmpty)
        #expect(h.model.actionError == nil)
    }

    @Test func refusedCreateShowsTheCommandMessageAndKeepsTheName() async throws {
        let h = try Harness(createFails: true)
        defer { h.fixture.remove() }
        h.model.newName = "amy"
        await h.model.create().value

        #expect(h.model.actionError?.contains("name exists") == true)
        #expect(h.model.newName == "amy")
        #expect(h.model.selected == nil)
    }

    @Test func blankNameCannotBeCreated() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        h.model.newName = " \n"
        #expect(!h.model.canCreate)
        await h.model.create().value
        #expect(h.calls.isEmpty)
    }

    @Test func removingTheSelectedAssistantClearsItsDetailAndReloadsTheList() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        h.box.value = AssistantsContext(executable: h.tool, checkout: Checkout(path: h.fixture.checkout.path), canWork: false)
        try await h.opened()
        #expect(!h.model.canRemove)
        await h.model.select("amy").value
        #expect(h.model.canRemove)
        await h.model.remove("somebody-else").value
        #expect(h.nonReadCalls.isEmpty)

        let removed = h.model.remove("amy")
        #expect(!h.model.canRemove)
        await h.model.remove("amy").value
        await removed.value

        #expect(h.nonReadCalls == ["assistant|remove|--|amy|"])
        #expect(h.model.assistants.value == [])
        #expect(h.model.selected == nil)
        #expect(h.model.detail == .idle)
        #expect(h.model.actionError == nil)
    }

    @Test func knownLiveWorkPreventsRemoval() async throws {
        let h = try Harness(liveWork: true)
        defer { h.fixture.remove() }
        try await h.opened()
        await h.model.select("amy").value
        let work = try #require(h.model.detail.value?.responsibilities.first?.work.first)
        #expect(work.live)
        #expect(!h.model.canRemove)
        await h.model.remove("amy").value
        #expect(h.nonReadCalls.isEmpty)
    }

    @Test func refusedRemovalShowsTheCommandMessageAndKeepsTheSelection() async throws {
        let h = try Harness(removeFails: true)
        defer { h.fixture.remove() }
        try await h.opened()
        await h.model.select("amy").value

        await h.model.remove("amy").value

        #expect(h.model.actionError?.contains("active work") == true)
        #expect(h.model.selected == "amy")
        #expect(h.model.detail.value?.assistant.name == "amy")
        #expect(h.model.assistants.value?.map(\.name) == ["amy"])
        #expect(h.model.canRemove)
    }

    @Test func assignDoesNotStartWork() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try await h.opened()
        await h.model.select("amy").value
        h.model.objective = "fresh"
        await h.model.assign().value

        #expect(h.nonReadCalls == ["assistant|assign|--|amy|fresh|"])
        #expect(h.model.objective.isEmpty)
        #expect(h.model.detail.value?.responsibilities.map(\.id).contains("r-new") == true)
        #expect(h.model.session == nil)
    }

    @Test func triggerNeedsConfirmationAndRunsOnceInTheCheckout() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try await h.opened()
        await h.model.select("amy").value
        let here = try #require(h.model.detail.value?.responsibilities.first { $0.id == "r-here" })

        h.model.requestTrigger(here)
        let ask = try #require(h.model.confirmation)
        #expect(ask.checkout == h.fixture.checkout.path && ask.responsibilityID == "r-here" && ask.assistant == "amy")
        #expect(h.nonReadCalls.isEmpty, "requesting must launch nothing")

        h.model.cancelTrigger()
        #expect(h.model.confirmation == nil && h.model.confirmTrigger() == nil)
        #expect(h.nonReadCalls.isEmpty)

        h.model.requestTrigger(here)
        await h.model.confirmTrigger()?.value
        #expect(h.nonReadCalls == ["assistant|trigger|r-here|"])
        #expect(try h.fixture.directory(of: "callosum") == h.fixture.checkout.path)
        let session = try #require(h.model.session)
        #expect(session.answer == "all green" && session.runID == "run-9" && session.conversationID == "conv-9" && session.exitStatus == 0)
        let work = h.model.detail.value?.responsibilities.first { $0.id == "r-here" }?.work
        #expect(work?.map(\.runID) == ["run-9"], "the record is reloaded after the command exits")
    }

    @Test func responsibilitiesOfAnotherDirectoryOrEndedCannotBeTriggered() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try await h.opened()
        await h.model.select("amy").value
        let list = try #require(h.model.detail.value?.responsibilities)
        #expect(list.map { h.model.canTrigger($0) } == [true, false, false])
        h.model.requestTrigger(list[1])
        h.model.requestTrigger(list[2])
        #expect(h.model.confirmation == nil)
    }

    @Test func aSymlinkedCheckoutPathStillMatchesTheCanonicalWorkspace() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try await h.opened()
        await h.model.select("amy").value
        let link = h.fixture.root.appendingPathComponent("link")
        try FileManager.default.createSymbolicLink(at: link, withDestinationURL: h.fixture.checkout)
        h.box.value = AssistantsContext(executable: h.tool, checkout: Checkout(path: link.path))
        let here = try #require(h.model.detail.value?.responsibilities.first { $0.id == "r-here" })
        #expect(h.model.canTrigger(here))
    }

    @Test func switchingCheckoutBeforeConfirmingLaunchesNothing() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try await h.opened()
        await h.model.select("amy").value
        let here = try #require(h.model.detail.value?.responsibilities.first { $0.id == "r-here" })
        h.model.requestTrigger(here)
        h.box.value = AssistantsContext(executable: h.tool, checkout: Checkout(path: h.fixture.root.path))

        #expect(h.model.confirmTrigger() == nil)
        #expect(h.nonReadCalls.isEmpty)
        #expect(h.model.confirmation == nil)
    }

    @Test func withoutACheckoutNothingIsLoadedOrRun() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        h.box.value = nil
        await h.model.reload().value
        h.model.newName = "amy"
        #expect(!h.model.canCreate)
        #expect(h.calls.isEmpty)
        #expect(h.model.assistants.value == nil)
    }

    @Test func stoppingInterruptsTheTriggerSoTheCommandRecordsCancellation() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try await h.opened()
        await h.model.select("amy").value
        let here = try #require(h.model.detail.value?.responsibilities.first { $0.id == "r-here" })
        let slow = try h.fixture.script("callosum", """
            [ "$1 $2" = 'assistant trigger' ] || exit 1
            sleep 20 &
            child=$!
            trap 'kill $child; echo "callosum: interrupted" >&2; exit 130' INT
            echo 'conversation=c run=r' >&2
            wait $child
            """)
        h.box.value = AssistantsContext(executable: slow, checkout: Checkout(path: h.fixture.checkout.path))
        h.model.requestTrigger(here)
        let finished = try #require(h.model.confirmTrigger())
        while h.model.session?.runID == nil { try await Task.sleep(for: .milliseconds(20)) }
        #expect(h.model.isTriggerRunning)
        #expect(!h.model.canTrigger(here), "only one trigger runs at a time")
        #expect(!h.model.canRemove)
        await h.model.remove("amy").value
        #expect(h.model.actionError == nil, "removal must not call the command during a trigger")
        h.model.stopTrigger()
        await finished.value

        let session = try #require(h.model.session)
        #expect(session.exitStatus == 130 && session.stopRequested && !session.isRunning)
        #expect(session.messages.contains { $0.contains("interrupted") })
    }

    @Test func assigningAndRemovingProjectsStartsNoWork() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try Data().write(to: h.fixture.root.appendingPathComponent("created"))
        await h.model.reload().value
        await h.model.select("amy").value
        #expect(h.model.detail.value?.projects == [])
        #expect(h.model.unassignedProjects.map(\.name) == ["crumble", "cortex"])
        #expect(h.nonReadCalls.isEmpty)

        await h.model.setProject("crumble", assigned: true).value
        #expect(h.nonReadCalls == ["project|agent|--|add|amy|crumble|"])
        #expect(h.model.detail.value?.projects.map(\.workspace) == ["/checkouts/crumble"])
        #expect(h.model.unassignedProjects.map(\.name) == ["cortex"])

        await h.model.setProject("crumble", assigned: false).value
        #expect(h.nonReadCalls == ["project|agent|--|add|amy|crumble|", "project|agent|--|remove|amy|crumble|"])
        #expect(h.model.detail.value?.projects == [])
        #expect(h.model.actionError == nil)
    }

    @Test func aRefusedAvatarDoesNotSetAnErrorInSettings() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try await h.opened()
        await h.model.select("amy").value
        let look = AssistantAvatar(shape: "sprout", material: "glass", color: "#3b82f6")
        var failure: String?
        await h.model.setAvatar(look, for: "a1") { failure = $0 }.value
        #expect(h.nonReadCalls == ["assistant|avatar|--|a1|sprout|glass|#3b82f6|"])
        #expect(failure == "Exited with status 8")
        #expect(h.model.actionError == nil)
    }

    @Test func savingAnAvatarSendsTheStableIDAndStartsNoWork() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        try Data().write(to: h.fixture.root.appendingPathComponent("created"))
        await h.model.reload().value
        let look = AssistantAvatar(shape: "mug", material: "fluffy", color: "#3b82f6")
        #expect(h.model.selected == nil)
        var failure: String?
        await h.model.setAvatar(look, for: "missing") { failure = $0 }.value
        #expect(failure?.contains("Couldn’t apply the avatar") == true)
        #expect(h.nonReadCalls.isEmpty)
        await h.model.setAvatar(look, for: "a1") { Issue.record("Unexpected avatar failure: \($0)") }.value
        #expect(h.nonReadCalls == ["assistant|avatar|--|a1|mug|fluffy|#3b82f6|"])
        #expect(h.model.actionError == nil)
    }
}
