@testable import CallosumDesktopUI
import Foundation
import Testing

@MainActor @Suite struct IntegrationsSettingsTests {
    @Test func openingSettingsListsRegistrationsWithoutTestingAnyServer() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", #"""
            [ "$#" -eq 2 ] && [ "$1 $2" = 'integration list' ] || exit 2
            echo '{"version":1,"servers":[{"name":"demo","assistant_ids":[]},{"name":"notes","assistant_ids":["a1"]}],"tools":[]}'
            """#)
        let suite = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let app = AppModel(defaults: defaults, environment: ["CALLOSUM_BIN": tool.path])

        app.settingsPage = .integrations
        await app.integrations.reload()

        #expect(app.integrations.servers.value?.map(\.name) == ["demo", "notes"])
        #expect(app.integrations.servers.value?.last?.assistantIDs == ["a1"])
        #expect(try fixture.arguments(of: "callosum") == ["integration", "list"])
    }

    @Test func pickedDefinitionCanBeAddedTestedAndRemoved() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let fileName = "Trusted server #1.json"
        try fixture.write("{}", to: fileName)
        let file = fixture.root.appendingPathComponent(fileName)
        let tool = try fixture.script("callosum", #"""
            root='\#(fixture.root.path)'
            [ "$1" = integration ] || exit 2
            tools='[]'
            case "$2" in
              add)
                [ "$#" -eq 3 ] && [ "$3" = '\#(file.path)' ] || exit 2
                case "$3" in "$(pwd -P)"/*) echo 'Definition is inside the workspace' >&2; exit 1 ;; esac
                touch "$root/registered" ;;
              list) [ "$#" -eq 2 ] || exit 2 ;;
              test)
                [ "$#" -eq 3 ] && [ "$3" = demo ] && [ -f "$root/registered" ] || exit 2
                [ ! -f "$root/changed" ] || { echo 'Definition changed since registration' >&2; exit 1; }
                tools='["lookup","recent_notes"]' ;;
              remove) [ "$#" -eq 3 ] && [ "$3" = demo ] || exit 2; rm "$root/registered" ;;
              *) exit 2 ;;
            esac
            servers='[]'
            [ -f "$root/registered" ] && servers='[{"name":"demo","assistant_ids":[]}]'
            printf '{"version":1,"servers":%s,"tools":%s}\n' "$servers" "$tools"
            """#)
        let suite = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let app = AppModel(defaults: defaults, environment: ["CALLOSUM_BIN": tool.path])
        await app.integrations.reload()
        let model = app.integrations

        await model.add(file)
        #expect(model.servers.value?.map(\.name) == ["demo"])
        #expect(model.testResult == nil)

        let reopened = AppModel(defaults: defaults, environment: ["CALLOSUM_BIN": tool.path])
        await reopened.integrations.reload()
        #expect(reopened.integrations.servers.value?.map(\.name) == ["demo"])
        #expect(reopened.integrations.testResult == nil)
        await model.test("demo")
        #expect(model.testResult?.server == "demo")
        #expect(model.testResult?.tools == ["lookup", "recent_notes"])

        try fixture.write("", to: "changed")
        await model.test("demo")
        #expect(model.actionError?.contains("Definition changed") == true)
        #expect(model.testResult == nil)
        #expect(model.servers.value?.map(\.name) == ["demo"])

        await model.remove("demo")
        #expect(model.servers.value == [])
        #expect(model.actionError == nil)
    }

    @Test func switchingAssistantsKeepsAssignmentsIndependentAndUsesStableIDs() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", #"""
            root='\#(fixture.root.path)'
            amy='{"id":"a1","name":"Amy","created":"2026-12-20T10:00:00Z"}'
            sol='{"id":"a2","name":"Sol","created":"2026-12-20T10:00:00Z"}'
            case "$1 $2" in
              'read assistants') printf '{"version":1,"assistants":[%s,%s]}\n' "$amy" "$sol"; exit ;;
              'read assistant')
                case "$3" in Amy) person=$amy ;; Sol) person=$sol ;; *) exit 2 ;; esac
                printf '{"version":1,"assistant":%s,"memory":{"text":"","path":"","problem":""},"responsibilities":[]}\n' "$person"; exit ;;
              'integration list') [ "$#" -eq 2 ] || exit 2 ;;
              'integration assign'|'integration unassign')
                [ "$#" -eq 4 ] && [ "$3" = demo ] || exit 2
                case "$4" in a1|a2) ;; *) exit 2 ;; esac
                printf '%s %s\n' "$2" "$4" >> "$root/changes"
                if [ "$2" = assign ]; then touch "$root/$4"; else rm "$root/$4"; fi ;;
              *) exit 2 ;;
            esac
            ids=''
            [ -f "$root/a1" ] && ids='"a1"'
            if [ -f "$root/a2" ]; then ids="${ids:+$ids,}\"a2\""; fi
            printf '{"version":1,"servers":[{"name":"demo","assistant_ids":[%s]}],"tools":[]}\n' "$ids"
            """#)
        let suite = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: suite))
        defer { defaults.removePersistentDomain(forName: suite) }
        let app = AppModel(defaults: defaults, environment: ["CALLOSUM_BIN": tool.path])
        await app.assistants.reload().value
        await app.integrations.reload()
        let amy = try #require(app.assistants.assistants.value?.first)
        let sol = try #require(app.assistants.assistants.value?.last)

        await app.assistants.select("Amy").value
        await app.setIntegration("demo", assigned: true, for: amy)
        #expect(app.integrations.servers.value?.first?.assistantIDs == ["a1"])

        await app.assistants.select("Sol").value
        await app.setIntegration("demo", assigned: false, for: amy) // A stale control cannot edit Amy.
        await app.setIntegration("demo", assigned: true, for: sol)
        #expect(app.integrations.servers.value?.first?.assistantIDs == ["a1", "a2"])

        await app.assistants.select("Amy").value
        await app.setIntegration("demo", assigned: false, for: amy)
        await app.integrations.reload()
        #expect(app.integrations.servers.value?.first?.assistantIDs == ["a2"])
        let changes = try String(contentsOf: fixture.root.appendingPathComponent("changes"), encoding: .utf8)
        #expect(changes == "assign a1\nassign a2\nunassign a1\n")
    }
}
