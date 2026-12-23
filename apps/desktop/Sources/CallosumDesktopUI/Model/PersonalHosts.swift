import CallosumKit
import Foundation
import Observation

/// A personal host this Mac is paired with. Its assistants and chats belong to
/// it, even when an ID also exists on this Mac or on another host.
@MainActor @Observable
final class PersonalHost: Identifiable {
    nonisolated let address: String
    nonisolated var id: String { address }
    /// The last listing that succeeded stays while the host is unreachable.
    private(set) var assistants: Loadable<[Assistant]> = .idle
    /// Why the latest listing failed.
    private(set) var failure: String?

    private var chats: [String: StandaloneAssistantChat] = [:]
    @ObservationIgnored private var command: PersonalHostCommand?
    private(set) var credential: Data?
    @ObservationIgnored private let store: any HostCredentialStore
    @ObservationIgnored private let retryDelay: Duration
    @ObservationIgnored private var reading: Task<Void, Never>?
    private var executable: URL?
    /// Why the latest assistant could not be created here.
    private(set) var creationError: String?
    private(set) var isCreating = false
    /// Settings editors by assistant ID. They keep unsaved drafts while the user looks elsewhere.
    @ObservationIgnored private var editors: [String: HostedAssistantEditor] = [:]
    /// The host's own MCP servers.
    @ObservationIgnored private(set) lazy var integrations = IntegrationsModel(host: address) { [weak self] in
        self?.executable
    } connection: { [weak self] in
        guard let self else { throw CancellationError() }
        return try await connection()
    }
    /// The host's own Soma account. Needs no assistant on the host.
    @ObservationIgnored private(set) lazy var soma = HostSoma(retryDelay: retryDelay * 2, suggestion: suggestion) { [weak self] in
        guard let self else { throw CancellationError() }
        return try await connection()
    }

    @ObservationIgnored private let suggestion: SomaServerSuggestion?

    init(address: String, store: any HostCredentialStore, retryDelay: Duration, suggestion: SomaServerSuggestion? = nil) {
        self.suggestion = suggestion
        self.address = address
        self.store = store
        self.retryDelay = retryDelay
    }

    @discardableResult
    func reload(executable: URL?) -> Task<Void, Never> {
        reading?.cancel()
        if self.executable != executable { self.executable = executable }
        if command?.executable != executable { drop() }
        if assistants.value == nil { assistants = .loading }
        let task = Task {
            do {
                let command = try await connection()
                let listed = try await command.assistants()
                guard !Task.isCancelled else { return }
                self.command = command
                assistants = .loaded(listed)
                failure = nil
                for assistant in listed { chats[assistant.id]?.update(assistant) }
            } catch {
                guard !Task.isCancelled else { return }
                failure = error.localizedDescription
                if assistants.value == nil { assistants = .failed(error.localizedDescription) }
            }
        }
        reading = task
        return task
    }

    func unreadReplies(for id: String) -> Int { chats[id]?.unread ?? 0 }
    func isWorking(_ id: String) -> Bool { chats[id]?.isWorking == true }
    @ObservationIgnored var onUnreadReply: ((StandaloneAssistantChat, Bool) -> Void)?

    /// The one chat of a listed assistant.
    func chat(for id: String) -> StandaloneAssistantChat? {
        guard let command, let assistant = assistants.value?.first(where: { $0.id == id }) else { return nil }
        if let chat = chats[id] { return chat }
        let chat = StandaloneAssistantChat(assistant: assistant, owner: .host(address, command), retryDelay: retryDelay) { [weak self] in
            self?.assistants.value
        }
        chat.onUnreadReply = { [weak self] in self?.onUnreadReply?($0, $1) }
        chats[id] = chat
        return chat
    }

    // MARK: Settings

    /// The one editor of a listed assistant. Getting it reads nothing.
    func editor(for id: String) -> HostedAssistantEditor? {
        guard assistants.value?.contains(where: { $0.id == id }) == true else { return nil }
        if let editor = editors[id] { return editor }
        let editor = HostedAssistantEditor(host: address, id: id) { [weak self] in
            guard let self else { throw CancellationError() }
            return try await connection()
        }
        editors[id] = editor
        return editor
    }

    /// Creates an assistant on this host. Returns whether the host confirmed it.
    func create(named name: String) async -> Bool {
        guard !isCreating else { return false }
        isCreating = true
        creationError = nil
        defer { isCreating = false }
        var created = false
        do {
            try await connection().createAssistant(named: name)
            created = true
        } catch {
            creationError = error.localizedDescription
        }
        // After an error the host may have created it anyway.
        await relist()
        return created
    }

    /// Archives the assistant on this host. A refusal shows in its editor.
    func remove(_ editor: HostedAssistantEditor) async -> Bool {
        guard editors[editor.id] === editor, await editor.remove() else { return false }
        editors[editor.id] = nil
        await relist()
        return true
    }

    /// Lists again and waits for the newest listing, also one requested meanwhile.
    private func relist() async {
        reload(executable: executable)
        var awaited: Task<Void, Never>?
        while let latest = reading, latest != awaited {
            await latest.value
            awaited = latest
        }
    }

    /// Stops following every chat. Work on the host continues.
    func detach() {
        for chat in chats.values { chat.stopAll() }
        soma.stopFollowing()
    }

    fileprivate func connection() async throws -> PersonalHostCommand {
        guard let executable else { throw CommandError.invalidRequest("Choose Callosum in Settings.") }
        return PersonalHostCommand(executable: executable, credential: try await readCredential())
    }

    private func drop() {
        detach()
        chats.removeAll()
        command = nil
    }

    /// Reading the Keychain can wait for the user, so it stays off the main
    /// actor and happens once per launch.
    private func readCredential() async throws -> Data {
        if let credential { return credential }
        let store = store, address = address
        let read = try await Task.detached { try store.credential(for: address) }.value
        credential = read
        return read
    }
}

/// The personal hosts this Mac is paired with.
@MainActor @Observable
final class PersonalHostsModel {
    private(set) var hosts: [PersonalHost] = []
    /// Why the saved pairings could not be read or changed.
    private(set) var storeError: String?
    private(set) var pairingError: String?
    private(set) var isPairing = false
    private(set) var approval: HostSomaApproval?
    private var ordinarySomaHosts: Set<String> = []
    let authority = ProtectedSomaAuthority()
    private(set) var approvalSettings: SomaAuthoritySettings?

    func refreshApprovalSettings() { approvalSettings = authority.settings }

    func closeApproval() {
        if let approval {
            if approval.phase == .ordinary { ordinarySomaHosts.insert(approval.address) }
            if approval.enrollment != nil { host(approval.address)?.soma.reload() }
        }
        approval = nil
    }

    func canOfferApproval(for host: PersonalHost) -> Bool {
        guard approvalSettings != nil, !ordinarySomaHosts.contains(host.address), let credential = host.credential else { return false }
        return authority.commitment(address: host.address, credential: credential) != nil
    }

    func offerApproval(for host: PersonalHost) async {
        guard approval == nil, canOfferApproval(for: host), let command = try? await host.connection(),
              self.host(host.address) === host, approval == nil else { return }
        approval = HostSomaApproval.offer(authority: authority, command: command, title: title(of: host.address),
                                          address: host.address, credential: command.credential, retryDelay: retryDelay)
    }
    /// Without a credential store the app has no personal hosts.
    var isAvailable: Bool { store != nil }

    /// What the user calls each host, by address. Only this Mac knows them, and
    /// nothing is identified by them.
    private(set) var names: [String: String]
    private static let namesKey = "personalHostNames"
    @ObservationIgnored private let defaults: UserDefaults

    @ObservationIgnored private let store: (any HostCredentialStore)?
    @ObservationIgnored private let retryDelay: Duration
    @ObservationIgnored private let executable: @MainActor () -> URL?
    /// Called with a chat whose reply settled unseen, and whether it failed.
    @ObservationIgnored var onUnreadReply: ((StandaloneAssistantChat, Bool) -> Void)?
    /// Called with a host whose chats are no longer valid.
    @ObservationIgnored private let onDrop: @MainActor (String) -> Void

    @ObservationIgnored private let suggestion: SomaServerSuggestion?

    init(store: (any HostCredentialStore)?, defaults: UserDefaults, retryDelay: Duration, suggestion: SomaServerSuggestion? = nil, executable: @escaping @MainActor () -> URL?,
         onDrop: @escaping @MainActor (String) -> Void) {
        self.store = store
        self.retryDelay = retryDelay
        self.executable = executable
        self.suggestion = suggestion
        self.onDrop = onDrop
        self.defaults = defaults
        names = defaults.dictionary(forKey: Self.namesKey) as? [String: String] ?? [:]
    }

    /// What to show for the host at `address`: its name, or the address if it
    /// has none. Hosts that share a name also show their addresses.
    func title(of address: String) -> String {
        guard let name = name(of: address) else { return address }
        let isShared = hosts.contains { $0.address != address && self.name(of: $0.address) == name }
        return isShared ? "\(name) (\(address))" : name
    }

    private func name(of address: String) -> String? {
        names[address]?.trimmingCharacters(in: .whitespacesAndNewlines)
    }

    /// Kept as typed, so that a name can be edited in place. A blank one removes it.
    func rename(_ address: String, to name: String) {
        names[address] = name.allSatisfy(\.isWhitespace) ? nil : name
        defaults.set(names, forKey: Self.namesKey)
    }

    /// The host paired under `address`; never another one.
    func host(_ address: String) -> PersonalHost? { hosts.first { $0.address == address } }

    /// Lists every host's assistants again. A host that does not answer delays no other.
    @discardableResult
    func reload() -> Task<Void, Never> {
        guard let store else { return Task {} }
        return Task {
            do {
                let saved = try await Task.detached { try store.addresses() }.value
                storeError = nil
                let known = Dictionary(uniqueKeysWithValues: hosts.map { ($0.address, $0) })
                hosts = saved.map { known[$0] ?? PersonalHost(address: $0, store: store, retryDelay: retryDelay, suggestion: suggestion) }
                for host in hosts { host.onUnreadReply = onUnreadReply }
            } catch {
                storeError = error.localizedDescription
            }
            let listings = hosts.map { $0.reload(executable: executable()) }
            for listing in listings { await listing.value }
        }
    }

    /// Redeems a single-use invitation and keeps the credential. Returns
    /// whether this Mac is now paired. A blank name keeps an earlier one.
    func pair(_ invitation: String, named name: String = "") async -> Bool {
        guard let store, !isPairing else { return false }
        guard let executable = executable() else {
            pairingError = "Choose Callosum in Settings."
            return false
        }
        isPairing = true
        pairingError = nil
        defer { isPairing = false }
        let enrollment: HostEnrollment
        do {
            enrollment = try await PersonalHostCommand.redeem(invitation, executable: executable)
        } catch {
            pairingError = error.localizedDescription
            // A command that failed says itself whether the host may have enrolled this Mac.
            if case .failed? = error as? CommandError { return false }
            pairingError? += " If callosum host list on the host shows this Mac, revoke it there and pair again under another name."
            return false
        }
        do {
            try await Task.detached { try store.save(enrollment) }.value
        } catch {
            pairingError = "\(enrollment.address) enrolled this Mac, but its credential couldn’t be saved. On the host, revoke this Mac, then pair again under another name. \(error.localizedDescription)"
            return false
        }
        do {
            try authority.saveCommitment(enrollment.somaKey, address: enrollment.address, credential: enrollment.data)
        } catch {
            pairingError = "Paired, but the Soma key couldn’t be saved. You can still use Connect Soma."
        }
        ordinarySomaHosts.remove(enrollment.address)
        forget(enrollment.address)
        if !name.allSatisfy(\.isWhitespace) { rename(enrollment.address, to: name) }
        await reload().value
        refreshApprovalSettings()
        if let host = host(enrollment.address) { await offerApproval(for: host) }
        return true
    }

    /// Forgets the credential on this Mac. The host still lists the device.
    func remove(_ address: String) async {
        guard let store else { return }
        do {
            try await Task.detached { try store.remove(address) }.value
            storeError = nil
            try? authority.saveCommitment(nil, address: address, credential: Data())
            forget(address)
            rename(address, to: "")
        } catch {
            storeError = error.localizedDescription
        }
    }

    func detach() {
        for host in hosts { host.detach() }
    }

    private func forget(_ address: String) {
        guard let index = hosts.firstIndex(where: { $0.address == address }) else { return }
        hosts.remove(at: index).detach()
        onDrop(address)
    }
}
