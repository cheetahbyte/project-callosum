import CallosumKit
@testable import CallosumDesktopUI
import Foundation
import Testing

private actor FirstRead {
    private var first = true

    func take() -> Bool {
        defer { first = false }
        return first
    }
}

@MainActor @Suite struct ProviderSetupModelTests {
    @Test func doesNotReadWithoutASelectedCheckoutOrExecutable() async {
        let model = ProviderSetupModel { _ in
            Issue.record("No readiness read should start without both inputs")
            throw ReadError.malformedJSON
        }
        let url = URL(fileURLWithPath: "/unused")
        let noCheckout = ProviderSetupModel.Request(checkout: nil, executable: url)
        await model.load(noCheckout)
        #expect(model.status(for: noCheckout) == .noCheckout)
        let noExecutable = ProviderSetupModel.Request(checkout: url, executable: nil)
        await model.load(noExecutable)
        #expect(model.status(for: noExecutable) == .noExecutable)
    }

    @Test func refreshRecoversFromUnavailableReadiness() async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try fixture.script("callosum", "exit 1")
        let model = ProviderSetupModel()
        var request = ProviderSetupModel.Request(checkout: fixture.checkout, executable: tool)
        await model.load(request)
        #expect(model.status(for: request) == .unavailable)

        _ = try configuredTool(in: fixture)
        request.revision += 1
        #expect(model.status(for: request) == .checking)
        await model.load(request)
        guard case .loaded(let setup) = model.status(for: request) else {
            Issue.record("Expected provider setup after refresh")
            return
        }
        #expect(setup.configured)
        #expect(setup.model == "fixture-model")
    }

    @Test(arguments: ["checkout", "executable", "refresh"])
    func supersededReadCannotOverwriteNewerProviderSetup(changed: String) async throws {
        let fixture = try Fixture()
        defer { fixture.remove() }
        let tool = try configuredTool(in: fixture)
        let otherTool = try configuredTool(in: fixture, named: "other")
        let otherCheckout = fixture.root
        let original = ProviderSetupModel.Request(checkout: fixture.checkout, executable: tool)
        let newer = ProviderSetupModel.Request(
            checkout: changed == "checkout" ? otherCheckout : fixture.checkout,
            executable: changed == "executable" ? otherTool : tool,
            revision: changed == "refresh" ? 1 : 0)

        let (started, didStart) = AsyncStream<Void>.makeStream()
        let (release, canFinish) = AsyncStream<Void>.makeStream()
        let startedCall = FirstRead()
        let model = ProviderSetupModel { command in
            // Gate the first call independently of cancellation, even when
            // both revisions use the same executable and checkout.
            if await startedCall.take() {
                didStart.finish()
                for await _ in release {}
                throw ReadError.malformedJSON
            }
            return try await command.readiness()
        }
        let oldLoad = Task { await model.load(original) }
        for await _ in started {}
        #expect(model.status(for: newer) == .checking)
        await model.load(newer)
        let latest = model.status(for: newer)
        guard case .loaded = latest else {
            canFinish.finish()
            await oldLoad.value
            Issue.record("Expected the newer read to succeed")
            return
        }
        canFinish.finish()
        await oldLoad.value
        #expect(model.status(for: newer) == latest)
    }

    private func configuredTool(in fixture: Fixture, named name: String = "callosum") throws -> URL {
        try fixture.script(name, #"""
            [ "$#" -eq 2 ] && [ "$1" = read ] && [ "$2" = readiness ] || exit 2
            printf '%s\n' '{"version":1,"configured":true,"missing":[],"model":"fixture-model","upstream":"fixture-upstream"}'
            """#)
    }
}
