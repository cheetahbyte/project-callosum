import CallosumKit
import Foundation
import Security
import Testing

@Suite struct PersonalHostTests {
    private static let credential = #"{"name":"mac","token":"secret-token","fingerprint":"ab","address":"box.example:8443","later":1}"# + "\n"

    @Test func redeemsAnInvitationOverStdinAndKeepsTheCredentialUnchanged() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum", """
            /bin/cat > '\(f.root.path)/stdin'
            printf '%s\\n' '\(Self.credential.trimmingCharacters(in: .newlines))'
            """)
        let enrollment = try await PersonalHostCommand.redeem("  invite-secret\n", executable: tool)
        #expect(try f.arguments(of: "callosum") == ["device", "redeem"])
        #expect(try String(contentsOf: f.root.appendingPathComponent("stdin"), encoding: .utf8) == "invite-secret")
        #expect(enrollment.data == Data(Self.credential.utf8))
        #expect(enrollment.address == "box.example:8443")
    }

    @Test func refusesABlankInvitationAndAnEnrollmentWithoutAnAddress() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum", "echo '{\"name\":\"mac\",\"token\":\"secret-token\"}'")
        await #expect(throws: CommandError.self) { try await PersonalHostCommand.redeem(" \n", executable: tool) }
        #expect(!FileManager.default.fileExists(atPath: f.root.appendingPathComponent("callosum.log.argv").path))
        do {
            _ = try await PersonalHostCommand.redeem("invite", executable: tool)
            Issue.record("Expected an unusable enrollment to be refused")
        } catch {
            #expect(!error.localizedDescription.contains("secret-token"))
        }
    }

    @Test func readsAndStopsWithTheCredentialOnStdinOnly() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum", """
            /bin/cat > '\(f.root.path)/stdin'
            case "$5" in
            list) echo '{"version":1,"assistants":[{"id":"a-1","name":"Ada","created":"2026-12-20T10:00:00Z"}]}' ;;
            chat-show) echo '{"version":1,"id":"c","turns":[{"run_id":"r-1","prompt":"Hi","steering":[],"outcome":"unfinished","answer":""}]}' ;;
            stop) ;;
            *) exit 8 ;;
            esac
            """)
        let host = PersonalHostCommand(executable: tool, credential: Data(Self.credential.utf8))
        let prefix = ["host", "assistant", "--credential-file", "-"]
        #expect(try await host.assistants().map(\.id) == ["a-1"])
        #expect(try f.arguments(of: "callosum") == prefix + ["list"])
        #expect(try await host.turns(assistantID: "a-1").map(\.outcome) == ["unfinished"])
        #expect(try f.arguments(of: "callosum") == prefix + ["chat-show", "a-1"])
        try await host.stop(assistantID: "a-1")
        #expect(try f.arguments(of: "callosum") == prefix + ["stop", "a-1"])
        #expect(try Data(contentsOf: f.root.appendingPathComponent("stdin")) == host.credential)
    }

    @Test func chatNamesTheRequestAndStreamsLikeALocalChat() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum", """
            /bin/cat > '\(f.root.path)/stdin'
            echo 'conversation=c run=r-1' >&2
            printf 'Hello'
            """)
        let host = PersonalHostCommand(executable: tool, credential: Data(Self.credential.utf8))
        var answer = "", run: String?, status: Int32?
        for await event in try host.chat(assistantID: "a-1", message: "-Hi", requestID: "req-1").events {
            switch event {
            case .answer(let chunk): answer += chunk
            case .progress(let progress): run = progress.runID
            case .activity: break
            case .exit(let code): status = code
            case .stderr: break
            }
        }
        #expect(try f.arguments(of: "callosum") == ["host", "assistant", "--credential-file", "-", "chat", "--request-id", "req-1", "a-1", "-Hi"])
        #expect(answer == "Hello")
        #expect(run == "r-1")
        #expect(status == 0)
        #expect(try Data(contentsOf: f.root.appendingPathComponent("stdin")) == host.credential)
    }

    @Test func chatNamesItsFilesBeforeTheAssistant() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let host = PersonalHostCommand(executable: try f.script("callosum", "/bin/cat > /dev/null"), credential: Data(Self.credential.utf8))
        let files = ["shot one.png", "-notes.txt"].map { f.root.appendingPathComponent($0) }
        for await _ in try host.chat(assistantID: "a-1", message: "-Hi", requestID: "req-1", attachments: files).events {}
        #expect(try f.arguments(of: "callosum") == ["host", "assistant", "--credential-file", "-", "chat", "--request-id", "req-1",
                                                    "--attach", files[0].path, "--attach", files[1].path, "a-1", "-Hi"])
    }

    @Test func readsAnAttachmentAsRawBytesUpToTheLargestFile() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum", """
            /bin/cat > '\(f.root.path)/stdin'
            /bin/cat '\(f.root.path)/file'
            """)
        let host = PersonalHostCommand(executable: tool, credential: Data(Self.credential.utf8))
        let file = f.root.appendingPathComponent("file")
        let largest = Data([0x00, 0xFF, 0x0A, 0x0D]) + Data(repeating: 0xC3, count: 20 * 1024 * 1024 - 4)
        try largest.write(to: file)
        #expect(try await host.attachment(assistantID: "a-1", runID: "r-1", index: 2) == largest)
        #expect(try f.arguments(of: "callosum") == ["host", "assistant", "--credential-file", "-", "attachment", "a-1", "r-1", "2"])
        #expect(try Data(contentsOf: f.root.appendingPathComponent("stdin")) == host.credential)

        try (largest + Data([1])).write(to: file)
        await #expect(throws: CommandError.self, "a cut file is not the file") {
            try await host.attachment(assistantID: "a-1", runID: "r-1", index: 2)
        }
    }

    @Test func aRefusedAttachmentIsAnErrorNotAFile() async throws {
        let f = try Fixture()
        defer { f.remove() }
        let tool = try f.script("callosum", "/bin/cat > /dev/null; printf 'part'; echo 'callosum: no such attachment' >&2; exit 1")
        let host = PersonalHostCommand(executable: tool, credential: Data(Self.credential.utf8))
        await #expect(throws: CommandError.failed(status: 1, stderr: "callosum: no such attachment\n")) {
            try await host.attachment(assistantID: "a-1", runID: "r-1", index: 0)
        }
    }

    @Test func keychainKeepsOneCredentialPerAddress() throws {
        let f = try Fixture()
        defer { f.remove() }
        // A temporary keychain: the user's own is never read or written.
        var created: SecKeychain?
        try #require(SecKeychainCreate(f.root.appendingPathComponent("test.keychain").path, 4, "test", false, nil, &created) == errSecSuccess)
        let keychain = try #require(created)
        defer { SecKeychainDelete(keychain) }
        let store = KeychainHostCredentials(keychain: keychain)
        #expect(try store.addresses() == [])

        func enrollment(_ address: String, _ token: String) throws -> HostEnrollment {
            try HostEnrollment(data: Data(#"{"token":"\#(token)","address":"\#(address)"}"#.utf8))
        }
        let second = try enrollment("b:2", "two")
        try store.save(enrollment("b:2", "old"))
        try store.save(enrollment("a:1", "one"))
        try store.save(second)
        #expect(try KeychainHostCredentials(keychain: keychain).addresses() == ["a:1", "b:2"])
        #expect(try store.credential(for: "b:2") == second.data)
        try store.remove("a:1")
        #expect(try store.addresses() == ["b:2"])
        #expect(throws: (any Error).self) { try store.credential(for: "a:1") }
    }
}
