import CallosumKit
@testable import CallosumDesktopUI
import Foundation
import Testing

/// Every runtime here starts with an assistant "Ada" under the same ID.
@Suite(.timeLimit(.minutes(1))) @MainActor struct HostedAssistantSettingsTests {
    @Test func openingSettingsOnlyReadsFromTheOwner() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        let editor = try await h.open("box-a:1")
        await editor.profile.refresh()
        let host = try h.host("box-a:1")
        await host.integrations.reload()

        #expect(editor.detail.value?.memory.text == "from box-a")
        #expect(editor.profile.instructions == "from box-a")
        #expect(editor.unassignedProjects.map(\.id) == ["p-1"])
        #expect(host.integrations.servers.value?.map(\.name) == ["demo"])
        #expect(Set(h.actions("box-a")) == ["detail", "projects", "profile", "integrations"])
        #expect(h.actions("box-b").isEmpty)
        #expect(h.localChanges.isEmpty)
    }

    @Test func theSidebarTellsCollidingAssistantsApart() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let rows = SettingsSidebar(model: h.app).assistants
        #expect(rows.map(\.name) == ["Ada", "Ada", "Ada"])
        #expect(rows.map(\.host) == [nil, "box-a:1", "box-b:1"])
        #expect(Set(rows.map(\.id)).count == 3, "a list merges rows with one identity")
    }

    @Test func editsReachOnlyTheSelectedOwnerOfACollidingID() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        let a = try await h.open("box-a:1"), b = try await h.open("box-b:1")
        #expect(a !== b)
        a.memoryDraft = "only on A"
        b.memoryDraft = "draft for B"
        await a.remember()
        await a.setProject("p-1", assigned: true)
        a.objective = "Watch it"
        await a.assign()
        let host = try h.host("box-a:1")
        await host.integrations.reload()
        await host.integrations.setAssignment("demo", assigned: true, assistantID: a.id)

        #expect(a.detail.value?.memory.text == "only on A")
        #expect(a.detail.value?.projects.map(\.id) == ["p-1"])
        #expect(a.unassignedProjects.isEmpty)
        #expect(a.detail.value?.responsibilities.map(\.objective) == ["Watch it"])
        #expect(host.integrations.servers.value?.first?.assistantIDs == ["assistant-1"])
        #expect(a.memoryDraft.isEmpty)
        #expect(a.objective.isEmpty)
        #expect(b.memoryDraft == "draft for B")

        await a.end(try #require(a.detail.value?.responsibilities.first))
        #expect(a.detail.value?.responsibilities.first?.isActive == false)
        await a.setProject("p-1", assigned: false)
        #expect(a.detail.value?.projects.isEmpty == true)
        #expect(h.changes("box-b").isEmpty)
        #expect(h.localChanges.isEmpty)
    }

    @Test func creatingUsesTheChosenDestination() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        h.app.assistants.select(nil)
        h.app.showAssistants()
        h.app.assistants.newName = " Bob "
        h.app.newAssistantHost = "box-b:1"
        await h.app.createAssistant()
        #expect(h.app.settingsPage == .hostedAssistant(host: "box-b:1", id: "new-Bob"))
        #expect(h.app.assistants.newName.isEmpty)
        #expect(h.changes("box-b") == ["create"])
        #expect(h.changes("box-a").isEmpty)
        #expect(h.localChanges.isEmpty)

        h.app.showAssistants()
        h.app.assistants.newName = "Cleo"
        h.app.newAssistantHost = nil
        await h.app.createAssistant()
        #expect(h.localChanges == ["assistant create -- Cleo"])
        #expect(h.changes("box-b") == ["create"])
        #expect(h.app.assistants.selected == "Cleo")
    }

    @Test func creationNeverFallsBackToThisMac() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        h.app.showAssistants()
        h.app.assistants.newName = "Bob"
        h.app.newAssistantHost = "box-b:1"
        try h.touch("box-b/offline")
        await h.app.createAssistant()
        #expect(try h.host("box-b:1").creationError?.contains("host unreachable") == true)
        #expect(h.app.assistants.newName == "Bob")
        #expect(h.app.settingsPage == .assistants)

        await h.app.personalHosts.remove("box-b:1")
        #expect(!h.app.canCreateAssistant)
        await h.app.createAssistant()
        #expect(h.localChanges.isEmpty)
        #expect(h.changes("box-a").isEmpty)
    }

    @Test func removingArchivesOnlyTheOwnersAssistant() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        let editor = try await h.open("box-a:1")
        h.app.settingsPage = .hostedAssistant(host: "box-a:1", id: "assistant-1")
        try h.touch("box-a/busy")
        await h.app.removeHostedAssistant(editor)
        #expect(editor.actionError?.contains("active work") == true)
        #expect(h.app.settingsPage == .hostedAssistant(host: "box-a:1", id: "assistant-1"))

        try FileManager.default.removeItem(at: h.url("box-a/busy"))
        await h.app.removeHostedAssistant(editor)
        #expect(h.app.settingsPage == .assistants)
        #expect(try h.host("box-a:1").assistants.value?.isEmpty == true)
        #expect(try h.host("box-a:1").editor(for: "assistant-1") == nil)
        #expect(try h.host("box-b:1").assistants.value?.map(\.id) == ["assistant-1"])
        #expect(h.app.assistants.assistants.value?.map(\.id) == ["assistant-1"])
        #expect(h.localChanges.isEmpty)
    }

    @Test func aStaleProfileDraftIsRefusedAndKept() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        let editor = try await h.open("box-a:1")
        await editor.profile.refresh()
        editor.profile.instructions = "my draft"
        try h.write("r2", to: "box-a/revision")
        try h.write("edited there", to: "box-a/instructions")

        await editor.profile.refresh()
        #expect(editor.profile.instructions == "my draft", "reopening keeps the draft")
        await editor.profile.save()
        #expect(editor.profile.saveError?.contains("profile changed") == true)
        #expect(editor.profile.instructions == "my draft")
        #expect(try h.host("box-a:1").editor(for: "assistant-1") === editor)

        editor.profile.revert()
        await editor.profile.refresh()
        #expect(editor.profile.instructions == "edited there")
        editor.profile.instructions = "after reading"
        await editor.profile.save()
        #expect(editor.profile.saveError == nil)
        #expect(try h.read("box-a/instructions") == "after reading")
    }

    @Test func aDisconnectKeepsTheRecordAndTheDraft() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        let editor = try await h.open("box-a:1")
        editor.memoryDraft = "keep me"
        try h.touch("box-a/offline")
        await editor.remember()
        #expect(editor.actionError?.contains("host unreachable") == true)
        #expect(editor.readFailure?.contains("host unreachable") == true)
        #expect(editor.detail.value?.memory.text == "from box-a")
        #expect(editor.memoryDraft == "keep me")
        #expect(h.localChanges.isEmpty)

        try FileManager.default.removeItem(at: h.url("box-a/offline"))
        await editor.remember()
        #expect(editor.actionError == nil)
        #expect(editor.readFailure == nil)
        #expect(editor.detail.value?.memory.text == "keep me")
    }

    @Test func aChangeWhoseAnswerWasLostIsReadAgain() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        let editor = try await h.open("box-a:1")
        let integrations = try h.host("box-a:1").integrations
        await integrations.reload()
        try h.touch("box-a/lost")
        await editor.setProject("p-1", assigned: true)
        #expect(editor.actionError?.contains("connection lost") == true)
        #expect(editor.detail.value?.projects.map(\.id) == ["p-1"])
        await integrations.setAssignment("demo", assigned: true, assistantID: "assistant-1")
        #expect(integrations.actionError?.contains("connection lost") == true)
        #expect(integrations.servers.value?.first?.assistantIDs == ["assistant-1"])
    }

    @Test func removingTheHostLeavesItsAssistantsSettings() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        _ = try await h.open("box-a:1")
        h.app.settingsPage = .hostedAssistant(host: "box-a:1", id: "assistant-1")
        await h.app.personalHosts.remove("box-b:1")
        #expect(h.app.settingsPage == .hostedAssistant(host: "box-a:1", id: "assistant-1"))
        await h.app.personalHosts.remove("box-a:1")
        #expect(h.app.settingsPage == .connections)
    }

    @Test func testingAHostsServerRunsThere() async throws {
        let h = try Harness()
        defer { h.fixture.remove() }
        await h.app.refresh().value
        let integrations = try h.host("box-a:1").integrations
        await integrations.reload()
        await integrations.test("demo")
        #expect(integrations.testResult?.tools == ["lookup"])
        #expect(h.actions("box-a") == ["integrations", "test-integration"])
        #expect(h.localChanges.isEmpty)
        #expect(h.actions("box-b").isEmpty)
    }

    private final class Credentials: HostCredentialStore, @unchecked Sendable {
        private let lock = NSLock()
        private var saved: [String: Data] = [:]
        func addresses() throws -> [String] { lock.withLock { saved.keys.sorted() } }
        func credential(for address: String) throws -> Data {
            guard let data = lock.withLock({ saved[address] }) else { throw CommandError.invalidRequest("no credential") }
            return data
        }
        func save(_ enrollment: HostEnrollment) throws { lock.withLock { saved[enrollment.address] = enrollment.data } }
        func remove(_ address: String) throws { lock.withLock { saved[address] = nil } }
    }

    @MainActor private struct Harness {
        let fixture: Fixture
        let app: AppModel

        init() throws {
            let f = try Fixture()
            fixture = f
            let store = Credentials()
            for name in ["local", "box-a", "box-b"] {
                try FileManager.default.createDirectory(at: f.root.appendingPathComponent(name), withIntermediateDirectories: true)
                try f.write("assistant-1 Ada\n", to: "\(name)/assistants")
                try f.write("from \(name)", to: "\(name)/memory")
                try f.write("from \(name)", to: "\(name)/instructions")
                try f.write("r1", to: "\(name)/revision")
            }
            for address in ["box-a:1", "box-b:1"] {
                try store.save(HostEnrollment(data: Data(#"{"token":"secret","address":"\#(address)"}"#.utf8)))
            }
            // Each runtime is a directory. Only the credential on stdin selects a host.
            let bin = try f.script("callosum", preamble: "PATH=/usr/bin:/bin", #"""
                root='\#(f.root.path)'
                list() {
                    rows=''
                    while read -r id name; do
                        rows="$rows${rows:+,}{\"id\":\"$id\",\"name\":\"$name\",\"created\":\"2026-12-20T10:00:00Z\"}"
                    done < "$home/assistants"
                    printf '{"version":1,"assistants":[%s]}\n' "$rows"
                }
                detail() {
                    name=$(sed -n "s/^$1 //p" "$home/assistants")
                    [ -n "$name" ] || { echo 'callosum: no active assistant has that ID' >&2; exit 1; }
                    projects=''; [ ! -f "$home/project" ] || projects='{"id":"p-1","name":"crumble","workspace":"/host/crumble"}'
                    work=''; [ ! -f "$home/objective" ] || work="{\"id\":\"r-1\",\"workspace\":\"/host\",\"objective\":\"$(cat "$home/objective")\",\"created\":\"2026-12-20T10:00:00Z\",\"ended\":$(cat "$home/ended" 2>/dev/null || echo null),\"work\":[]}"
                    printf '{"version":1,"assistant":{"id":"%s","name":"%s","created":"2026-12-20T10:00:00Z"},"memory":{"text":"%s","path":"/host/MEMORY.md","problem":""},"responsibilities":[%s],"projects":[%s]}\n' \
                        "$1" "$name" "$(cat "$home/memory")" "$work" "$projects"
                }
                home="$root/local"
                case "$1 $2" in
                'read assistants') list; exit ;;
                'read assistant') detail "$(sed -n "s/ $3\$//p" "$home/assistants")"; exit ;;
                'read projects') echo '{"version":1,"projects":[]}'; exit ;;
                'read project-agent-chats') echo '{"version":1,"agents":[]}'; exit ;;
                'assistant create') echo "$*" >> "$home/changes"; echo "new-$4 $4" >> "$home/assistants"; exit ;;
                'integration list') echo '{"version":1,"servers":[],"tools":[]}'; exit ;;
                'assistant '*|'project '*|'integration '*) echo "$*" >> "$home/changes"; exit ;;
                'host assistant') ;;
                *) exit 2 ;;
                esac
                input=$(cat)
                case "$input" in
                *'"address":"box-a:1"'*) home="$root/box-a" ;;
                *'"address":"box-b:1"'*) home="$root/box-b" ;;
                *) exit 8 ;;
                esac
                [ ! -f "$home/offline" ] || { echo 'callosum: host unreachable' >&2; exit 1; }
                [ "$5" != list ] || { list; exit; }
                [ "$5" = manage ] && [ $# -eq 5 ] || exit 8
                request=${input#*\"request\":}
                field() { printf '%s' "$request" | sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p"; }
                action=$(field action)
                id=$(field id)
                echo "$action" >> "$home/actions"
                profile() {
                    printf '{"instructions":"%s","skills":[],"available":[],"revision":"%s"}\n' "$(cat "$home/instructions")" "$(cat "$home/revision")"
                }
                servers() {
                    ids=''; [ ! -f "$home/server" ] || ids="\"$(cat "$home/server")\""
                    printf '{"version":1,"servers":[{"name":"demo","assistant_ids":[%s]}],"tools":[%s]}\n' "$ids" "$1"
                }
                case "$action" in
                detail) detail "$id"; exit ;;
                projects) echo '{"version":1,"projects":[{"id":"p-1","name":"crumble"}]}'; exit ;;
                profile) profile; exit ;;
                integrations) servers; exit ;;
                test-integration) servers '"lookup"'; exit ;;
                esac
                echo "$action" >> "$home/changes"
                case "$action" in
                create) echo "new-$(field name) $(field name)" >> "$home/assistants" ;;
                remove)
                    [ ! -f "$home/busy" ] || { echo 'callosum: assistant has active work' >&2; exit 1; }
                    sed -i '' "/^$id /d" "$home/assistants" ;;
                remember) field text > "$home/memory" ;;
                add-project) [ "$(field project_id)" = p-1 ] && : > "$home/project" ;;
                remove-project) rm "$home/project" ;;
                assign) field objective > "$home/objective" ;;
                end) [ "$(field responsibility_id)" = r-1 ] && echo '"2026-12-20T11:00:00Z"' > "$home/ended" ;;
                assign-integration) [ "$(field server)" = demo ] && echo "$id" > "$home/server" ;;
                set-profile)
                    [ "$(field revision)" = "$(cat "$home/revision")" ] || { echo 'callosum: the profile changed since it was loaded' >&2; exit 1; }
                    printf '%s' "$(field instructions)" > "$home/instructions"
                    printf r3 > "$home/revision" ;;
                *) exit 8 ;;
                esac || exit 8
                [ ! -f "$home/lost" ] || { echo 'callosum: connection lost' >&2; exit 1; }
                case "$action" in
                set-profile) profile ;;
                *-integration) servers ;;
                *) echo '{}' ;;
                esac
                """#)
            app = AppModel(defaults: UserDefaults(suiteName: "hosted-settings-\(UUID())")!,
                           environment: ["PATH": "", "CALLOSUM_BIN": bin.path],
                           hostReconnectDelay: .milliseconds(20), hostCredentials: store)
        }

        func host(_ address: String) throws -> PersonalHost { try #require(app.personalHosts.host(address)) }

        func open(_ address: String) async throws -> HostedAssistantEditor {
            if app.personalHosts.hosts.isEmpty { await app.refresh().value }
            let editor = try #require(try host(address).editor(for: "assistant-1"))
            await editor.reload().value
            return editor
        }

        func url(_ path: String) -> URL { fixture.root.appendingPathComponent(path) }
        func write(_ text: String, to path: String) throws { try fixture.write(text, to: path) }
        func touch(_ path: String) throws { try write("", to: path) }
        func read(_ path: String) throws -> String { try String(contentsOf: url(path), encoding: .utf8) }
        private func lines(_ path: String) -> [String] { ((try? read(path)) ?? "").split(separator: "\n").map(String.init) }
        func actions(_ runtime: String) -> [String] { lines("\(runtime)/actions") }
        func changes(_ runtime: String) -> [String] { lines("\(runtime)/changes") }
        /// Commands that would change this Mac's own runtime.
        var localChanges: [String] { lines("local/changes") }
    }
}
