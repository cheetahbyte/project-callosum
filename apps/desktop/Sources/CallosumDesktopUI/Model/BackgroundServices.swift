import AppKit
import CallosumKit
import Foundation
import Observation

/// One background service of this Mac. Its command, and with it the checkout
/// or hub it belongs to, never changes, so a late answer cannot be shown for
/// another one.
@MainActor @Observable
final class BackgroundService {
    let command: BackgroundCommand
    private(set) var status: Loadable<ServiceStatus> = .idle
    /// The change in progress.
    private(set) var action: ServiceAction?
    /// Whether that change pairs this Mac with a hub.
    private(set) var isConnecting = false
    /// Why the latest change failed, or did not have its effect.
    private(set) var failure: String?
    @ObservationIgnored private var reading: Task<Void, Never>?

    init(_ command: BackgroundCommand) { self.command = command }

    /// Whether the connector's section has something to say.
    var isWorthShowing: Bool {
        if action != nil || failure != nil { return true }
        return switch status {
        case .idle, .loading: false
        case .loaded(let status): status.installed
        case .failed: true
        }
    }

    /// Reads the status. A failure replaces the old one, which may no longer hold.
    @discardableResult
    func reload(discardingOld: Bool = false) -> Task<Void, Never> {
        guard action == nil else { return Task {} }
        reading?.cancel()
        if discardingOld || status == .idle { status = .loading }
        let task = Task { await read() }
        reading = task
        return task
    }

    func stopReading() { reading?.cancel() }

    /// Runs to its end even if the caller is cancelled: an interrupted command
    /// could leave the service half installed.
    func perform(_ action: ServiceAction, listen: ListenAddress?) -> Task<Void, Never> {
        guard self.action == nil else { return Task {} }
        reading?.cancel()
        self.action = action
        failure = nil
        return Task {
            do {
                let status = try await command.perform(action, listen: listen)
                self.status = .loaded(status)
                failure = Self.shortfall(action, status)
            } catch {
                // It may have taken effect anyway, so the status is read again.
                await read()
                failure = error.localizedDescription
            }
            self.action = nil
        }
    }

    /// Pairs this Mac and runs its connector. Returns whether the command
    /// succeeded, and with it whether the invitations are used up.
    /// Like `perform`, it runs to its end.
    func connect(_ invitations: HubInvitations) -> Task<Bool, Never> {
        guard action == nil else { return Task { false } }
        reading?.cancel()
        action = .install
        isConnecting = true
        failure = nil
        return Task {
            defer {
                action = nil
                isConnecting = false
            }
            do {
                let status = try await command.connect(invitations)
                self.status = .loaded(status)
                failure = Self.shortfall(.install, status)
                return true
            } catch {
                await read()
                failure = error.localizedDescription
                if Self.isUnclear(error) {
                    failure? += " A hub may already have accepted its invitation. Check its list of computers before you try again."
                }
                return false
            }
        }
    }

    /// Whether setup may have paired this Mac without saying so.
    private static func isUnclear(_ error: any Error) -> Bool {
        if case .timedOut? = error as? CommandError { return true }
        return error as? BackgroundError == .unreadable
    }

    private func read() async {
        do {
            let status = try await command.perform(.status)
            guard !Task.isCancelled else { return }
            self.status = .loaded(status)
        } catch {
            guard !Task.isCancelled else { return }
            status = .failed(error.localizedDescription)
        }
    }

    private static func shortfall(_ action: ServiceAction, _ status: ServiceStatus) -> String? {
        switch action {
        case .install, .start, .restart: status.running ? nil : "The service isn’t running. It may have stopped right after it started."
        case .stop: status.running ? "The service is still running." : nil
        case .uninstall: status.installed ? "The service is still installed." : nil
        case .status: nil
        }
    }
}

/// An invitation for one Computer, in memory only.
struct ComputerInvitation {
    let name: String
    let token: PairingInvitation
    let expires: Date

    /// Copies the token for this Mac only, marked for clipboard managers to skip.
    func copy(to board: NSPasteboard) {
        board.prepareForNewContents(with: .currentHostOnly)
        board.setString(token.token, forType: .string)
        board.setString("", forType: .init("org.nspasteboard.ConcealedType"))
    }
}

/// The Computers paired with this Mac's hub, as the running hub reports them.
@MainActor @Observable
final class PairedComputersModel {
    let command: ComputerHubCommand
    private(set) var list: Loadable<[PairedComputer]> = .idle
    private(set) var invitation: ComputerInvitation?
    private(set) var isInviting = false
    /// The ID of the Computer being revoked.
    private(set) var revoking: String?
    /// Why the latest invitation or revocation failed.
    private(set) var failure: String?
    @ObservationIgnored private var reading: Task<Void, Never>?
    /// Tells an invitation nobody waits for any more.
    @ObservationIgnored private var request = UUID()

    init(_ command: ComputerHubCommand) { self.command = command }

    var isAnswering: Bool { list.value != nil }

    var summary: String {
        switch list {
        case .idle, .loading: return "Checking…"
        case .failed: return "Not answering"
        case .loaded(let computers):
            if computers.isEmpty { return "Answering. No computers paired." }
            return "Answering. \(computers.count(where: \.connected)) of \(computers.count) computers connected."
        }
    }

    @discardableResult
    func reload(discardingOld: Bool = false) -> Task<Void, Never> {
        reading?.cancel()
        if discardingOld || list == .idle { list = .loading }
        let task = Task {
            do {
                let computers = try await command.computers()
                guard !Task.isCancelled else { return }
                list = .loaded(computers)
            } catch {
                guard !Task.isCancelled else { return }
                list = .failed(error.localizedDescription)
            }
        }
        reading = task
        return task
    }

    func stopReading() { reading?.cancel() }

    /// Asks for a single-use invitation. The hub accepts it for ten minutes.
    func invite(_ name: String, lifetime: Duration = .seconds(600)) -> Task<Void, Never> {
        guard !isInviting else { return Task {} }
        let name = name.trimmingCharacters(in: .whitespacesAndNewlines)
        forgetInvitation()
        let request = request
        let expires = Date.now + TimeInterval(lifetime.components.seconds)
        isInviting = true
        failure = nil
        return Task {
            defer { isInviting = false }
            do {
                let token = try await command.invite(name)
                guard self.request == request else { return }
                invitation = ComputerInvitation(name: name, token: token, expires: expires)
                expire(request, after: lifetime)
            } catch {
                failure = error.localizedDescription
            }
        }
    }

    private func expire(_ request: UUID, after lifetime: Duration) {
        Task { [weak self] in
            try? await Task.sleep(for: lifetime)
            if let self, self.request == request { forgetInvitation() }
        }
    }

    func forgetInvitation() {
        request = UUID()
        invitation = nil
    }

    func revoke(_ computer: PairedComputer) -> Task<Void, Never> {
        guard revoking == nil else { return Task {} }
        revoking = computer.id
        failure = nil
        return Task {
            do { try await command.revoke(computer.id) } catch { failure = error.localizedDescription }
            // The hub decides what is still paired, also after a failure.
            await reload().value
            revoking = nil
        }
    }
}

/// A change to a service, with what the user must know before it is made. It
/// keeps the service it was described for.
struct ServiceChange {
    let command: BackgroundCommand
    let action: ServiceAction
    var listen: ListenAddress?

    var title: String {
        switch command.target {
        case .checkout: "\(verb) the checkout host?"
        case .hub: "\(verb) the Computer hub?"
        case .connector: "\(verb) the Computer connector?"
        }
    }

    var verb: String { action.rawValue.capitalized }

    /// Whether it may interrupt work.
    var isDestructive: Bool { [.stop, .restart, .uninstall].contains(action) }

    var message: String {
        switch command.target {
        case .checkout(let path):
            switch action {
            case .install: "Runs new work in \(path) in a background process as your user, also after you quit Callosum, and starts it when you log in. It opens no network port. Other checkouts are not affected. It uses the Soma connection of this Mac, not SOMA_ variables Callosum was started with."
            case .start: "Runs new work in \(path) in the background again. It opens no network port."
            case .restart: "Work running in the host of \(path) is interrupted. It does not resume by itself."
            case .uninstall: "Work running in the host of \(path) is interrupted. New work runs in Callosum and ends when you quit. History and files are kept."
            case .stop, .status: "Work running in the host of \(path) is interrupted. New work runs in Callosum and ends when you quit. The host stays installed and can start again when you log in."
            }
        case .hub(let state):
            switch action {
            case .install: "Opens a network port at \(listen?.text ?? "the entered address") now and when you log in. Any device that can reach it can try to connect, but only computers you invite are accepted. Pairings are kept in \(state)."
            case .start: "Opens the hub’s network port again. Paired computers can reconnect."
            case .restart: "All computers are disconnected and work on them is interrupted. Connectors that are running reconnect by themselves."
            case .uninstall: "Closes the network port. All computers are disconnected and work on them is interrupted. Pairings are kept."
            case .stop, .status: "Closes the network port. All computers are disconnected and work on them is interrupted. The hub stays installed and can open the port again when you log in."
            }
        case .connector:
            switch action {
            case .install, .start: "Lets the paired runtimes run commands, transfer files and use the desktop on this Mac as your user."
            case .restart: "This Mac is disconnected from all paired runtimes and their work here is interrupted. It then reconnects."
            case .uninstall: "This Mac is disconnected from all paired runtimes and their work here is interrupted. Pairings and files are kept."
            case .stop, .status: "This Mac is disconnected from all paired runtimes and their work here is interrupted. The connector stays installed and can start again when you log in."
            }
        }
    }
}

/// Sharing this Mac with the hubs that issued the invitations, with what the
/// user must know before confirming it.
@MainActor struct SharingRequest {
    let connector: BackgroundService
    let invitations: HubInvitations
    let title: String
    let message: String

    init(connector: BackgroundService, invitations: HubInvitations) {
        self.connector = connector
        self.invitations = invitations
        let access = "Agents of the runtime behind each invitation can run commands, transfer files and use the desktop on this Mac as your user, also outside the workspace folder. Continue only if you trust that runtime with everything your account can access."
        if connector.status.value?.installed == true {
            title = "Connect this Mac to another hub?"
            message = access + " Existing pairings and workspaces are kept. Work that connected runtimes do here may be interrupted."
        } else {
            title = "Share this Mac?"
            message = access + " The connector starts now and when you log in. A new connector uses the Work folder in your home folder and creates it if needed."
        }
    }
}

/// The background services this Mac's user can manage. They follow the
/// selected checkout and the resolved commands. Nothing here changes a
/// service without `perform`.
@MainActor @Observable
final class BackgroundServicesModel {
    struct Context: Equatable {
        let callosum: URL
        let checkout: String?
        /// The hub state directory runs of this Mac use, if the data directory is usable.
        let hubState: String?

        var computerTool: URL? { BinaryLocator.computerTool(nextTo: callosum) }
    }

    @ObservationIgnored private let read: @MainActor () -> Context?
    /// Called when the host of a checkout was changed, with whether it should answer.
    @ObservationIgnored private let hostChanged: @MainActor (String, Bool) async -> Void
    @ObservationIgnored private let retryDelay: Duration
    @ObservationIgnored private var services: [BackgroundCommand: BackgroundService] = [:]
    @ObservationIgnored private var hubs: [ComputerHubCommand: PairedComputersModel] = [:]

    init(retryDelay: Duration, context: @escaping @MainActor () -> Context?, hostChanged: @escaping @MainActor (String, Bool) async -> Void) {
        self.retryDelay = retryDelay
        read = context
        self.hostChanged = hostChanged
    }

    var context: Context? { read() }

    var runtime: BackgroundService? {
        context.flatMap { context in context.checkout.map { service(.init(executable: context.callosum, target: .checkout($0))) } }
    }

    var hub: BackgroundService? {
        guard let context, let tool = context.computerTool, let state = context.hubState else { return nil }
        return service(.init(executable: tool, target: .hub(state: state)))
    }

    var connector: BackgroundService? {
        context?.computerTool.map { service(.init(executable: $0, target: .connector)) }
    }

    /// The hub's inventory. It also answers for a hub started in a terminal.
    var computers: PairedComputersModel? {
        guard let context, let tool = context.computerTool, let state = context.hubState else { return nil }
        return computers(.init(executable: tool, state: state))
    }

    private func service(_ command: BackgroundCommand) -> BackgroundService {
        if let service = services[command] { return service }
        let service = BackgroundService(command)
        services[command] = service
        return service
    }

    private func computers(_ command: ComputerHubCommand) -> PairedComputersModel {
        if let hub = hubs[command] { return hub }
        let hub = PairedComputersModel(command)
        hubs[command] = hub
        return hub
    }

    /// Reads every status. With `discardingOld`, as when the page opens, none
    /// from before is shown meanwhile.
    @discardableResult
    func refresh(discardingOld: Bool = false) -> Task<Void, Never> {
        let reads = [runtime, hub, connector].compactMap { $0?.reload(discardingOld: discardingOld) }
            + [computers?.reload(discardingOld: discardingOld)].compactMap { $0 }
        return Task { for read in reads { await read.value } }
    }

    func perform(_ change: ServiceChange) -> Task<Void, Never> {
        let service = service(change.command)
        guard service.action == nil else { return Task {} }
        var inventory: PairedComputersModel?
        if case .hub(let state) = change.command.target {
            inventory = computers(.init(executable: change.command.executable, state: state))
            inventory?.forgetInvitation()
        }
        let work = service.perform(change.action, listen: change.listen)
        return Task {
            await work.value
            let running = service.status.value?.running == true
            if case .checkout(let path) = change.command.target { await hostChanged(path, running) }
            guard let inventory else { return }
            // A service that just started may need a moment to answer.
            for _ in 0..<5 {
                await inventory.reload().value
                if !running || inventory.isAnswering { return }
                try? await Task.sleep(for: retryDelay)
            }
        }
    }

    /// Forgets invitations and every status, so that none is shown as current
    /// when the page opens again. A change in progress continues.
    func leave() {
        for hub in hubs.values {
            hub.stopReading()
            hub.forgetInvitation()
        }
        for service in services.values where service.action == nil { service.stopReading() }
        hubs = [:]
        services = services.filter { $0.value.action != nil }
    }
}
