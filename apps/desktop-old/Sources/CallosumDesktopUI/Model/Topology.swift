import CallosumKit
import Foundation

/// The runtimes and Computers this Mac is connected to, as the latest checks
/// reported them. Every node but this Mac stands for the link to it.
struct Topology: Equatable {
    struct Node: Equatable, Identifiable {
        enum ID: Hashable {
            case thisMac, checkout
            case host(String), computer(String)
        }

        enum State: Equatable {
            /// The other end answered.
            case connected
            /// Paired or installed, but it did not answer.
            case unreachable
            case unknown
        }

        let id: ID
        let title: String
        let symbol: String
        let state: State
        /// What it is for while connected, else what is wrong.
        let summary: String
        /// Why it is not connected, in full.
        var problem: String?
        var facts: [Fact] = []
        /// Whether the app follows work across the link.
        var isWorking = false
    }

    struct Fact: Equatable {
        let name, value: String
    }

    /// A place in the drawing. Columns count from this Mac, negative to its left.
    struct Position: Equatable {
        let column: Int
        let row: Double
    }

    /// What the page shows settings for.
    enum Selection: Hashable {
        case node(Node.ID)
        case addHost, addComputer
    }

    private(set) var nodes: [Node]
    private(set) var canPairHost: Bool
    private(set) var canAddComputer: Bool
    /// Why Computers may be missing.
    private(set) var computersNote: String?

    func node(_ id: Node.ID?) -> Node? { nodes.first { $0.id == id } }

    /// Runtimes go left of this Mac, Computers right, each side centered.
    var positions: [Node.ID: Position] {
        var sides: [Int: [Node.ID]] = [:]
        for node in nodes {
            let column = switch node.id {
            case .checkout, .host: -1
            case .thisMac: 0
            case .computer: 1
            }
            sides[column, default: []].append(node.id)
        }
        let height = sides.values.map(\.count).max() ?? 0
        var result: [Node.ID: Position] = [:]
        for (column, ids) in sides {
            let top = Double(height - ids.count) / 2
            for (index, id) in ids.enumerated() { result[id] = Position(column: column, row: top + Double(index)) }
        }
        return result
    }
}

extension Topology {
    @MainActor init(_ model: AppModel) {
        let runtimes = [Self.checkout(model)].compactMap { $0 } + model.personalHosts.hosts.map {
            Self.host($0, title: model.personalHosts.title(of: $0.address))
        }
        let computers = (model.background.computers?.list.value ?? []).map(Self.computer)
        nodes = [Self.thisMac(model)] + runtimes + computers
        canPairHost = model.personalHosts.isAvailable
        canAddComputer = model.background.hub != nil
        computersNote = Self.computersNote(model.background)
    }

    /// Without an answer from the hub its Computers are missing from the map, so it says why.
    @MainActor private static func computersNote(_ services: BackgroundServicesModel) -> String? {
        guard let computers = services.computers, let hub = services.hub, case .failed = computers.list else { return nil }
        return switch hub.status {
        case .loaded(let service): service.installed ? "Computer hub isn’t answering" : nil
        case .idle, .loading: nil
        case .failed: "Computer hub can’t be checked"
        }
    }

    /// This Mac has both roles: it runs agents, and they use it directly.
    /// Agents of other runtimes need its connector.
    @MainActor private static func thisMac(_ model: AppModel) -> Node {
        let assistants = model.assistants.assistants.value ?? []
        var facts: [Fact] = []
        if !assistants.isEmpty { facts.append(Fact(name: "Assistants", value: names(assistants))) }
        facts.append(Fact(name: "Agents on this Mac", value: "Use its files and shell"))
        if let connector = model.background.connector?.status.value {
            facts.append(Fact(name: "Agents on other runtimes", value: !connector.installed ? "Can use it only if you share it"
                : connector.running ? "Can use it if you connected their runtime" : "Can’t use it while sharing is stopped"))
        }
        return Node(id: .thisMac, title: "This Mac", symbol: "desktopcomputer", state: .connected,
                    summary: "Runtime and computer", facts: facts)
    }

    /// The selected checkout's host, once there is one.
    @MainActor private static func checkout(_ model: AppModel) -> Node? {
        guard let checkout = model.selectedCheckout, checkout.isUsable else { return nil }
        let name = URL(fileURLWithPath: checkout.path).lastPathComponent
        let isInstalled = model.background.runtime?.status.value?.installed == true
        let isWorking = model.hostAvailability.host != nil && model.checkoutHostedRuns.contains(where: \.isWorking)
        let state: Node.State, summary: String
        var problem: String?
        switch model.hostAvailability {
        case .available: (state, summary) = (.connected, isWorking ? "Working…" : "Runs work in \(name)")
        case .failed(let reason): (state, summary, problem) = (.unknown, "Can’t be checked", reason)
        case .unavailable where isInstalled: (state, summary, problem) = (.unreachable, "Not answering", "Its background service is installed, but the host doesn’t answer.")
        case .unavailable, .unknown, .checking: return nil
        }
        return Node(id: .checkout, title: "Checkout Host", symbol: "folder", state: state, summary: summary, problem: problem,
                    facts: [Fact(name: "Checkout", value: checkout.path)], isWorking: isWorking)
    }

    @MainActor private static func host(_ host: PersonalHost, title: String) -> Node {
        let assistants = host.assistants.value ?? []
        let (state, summary): (Node.State, String) = if host.failure != nil {
            (.unreachable, "Not answering")
        } else if host.assistants.value != nil {
            (.connected, assistants.isEmpty ? "No assistants yet" : "Runs \(names(assistants))")
        } else {
            (.unknown, "Checking…")
        }
        let working = assistants.filter { state == .connected && host.isWorking($0.id) }
        var facts: [Fact] = []
        for (name, list) in [("Assistants", assistants), ("Working now", working)] where !list.isEmpty {
            facts.append(Fact(name: name, value: names(list)))
        }
        return Node(id: .host(host.address), title: title, symbol: "server.rack", state: state,
                    summary: working.isEmpty ? summary : "\(names(working)) working…", problem: host.failure,
                    facts: facts, isWorking: !working.isEmpty)
    }

    private static func names(_ assistants: [Assistant]) -> String { assistants.map(\.name).formatted(.list(type: .and)) }

    private static func computer(_ computer: PairedComputer) -> Node {
        let capabilities = computer.capabilities ?? []
        let uses = Self.uses(Set(capabilities.map(\.name)))
        let workspaces = Set(capabilities.map(\.workspace)).filter { !$0.isEmpty }.sorted()
        var facts: [Fact] = []
        if !uses.isEmpty { facts.append(Fact(name: "Agents can use", value: uses.formatted(.list(type: .and)))) }
        if !workspaces.isEmpty { facts.append(Fact(name: "Workspaces", value: workspaces.joined(separator: ", "))) }
        return Node(id: .computer(computer.id), title: computer.name, symbol: "display",
                    state: computer.connected ? .connected : .unreachable,
                    summary: !computer.connected ? "Not connected" : uses.isEmpty ? "Connected" : uses.joined(separator: ", "),
                    problem: computer.connected ? nil : "It may be off, asleep or not sharing. It reconnects by itself.",
                    facts: facts)
    }

    /// Capabilities in the user's words. One this app does not know keeps its name.
    private static func uses(_ capabilities: Set<String>) -> [String] {
        var known: [String] = []
        if capabilities.contains(where: { $0.hasPrefix("fs.") }) { known.append("Files") }
        if capabilities.contains("process.shell") { known.append("Shell") }
        if capabilities.contains("desktop.control") { known.append("Desktop") }
        return known + capabilities.filter { !$0.hasPrefix("fs.") && $0 != "process.shell" && $0 != "desktop.control" }.sorted()
    }
}

extension AppModel {
    /// Checks what runs on this Mac: its services, hub and checkout host.
    /// A running process may not answer, so the host itself is always asked.
    func refreshLocalTopology(discardingOld: Bool = false) async {
        let services = background.refresh(discardingOld: discardingOld)
        await refreshHost(quiet: true).value
        await services.value
    }

    /// Asks every personal host. Returns once all answered or timed out, so
    /// that repeating it never cuts a slow one off.
    func refreshRemoteTopology() async {
        let reads = personalHosts.hosts.map { $0.reload(executable: callosum) }
        for read in reads { await read.value }
    }
}
