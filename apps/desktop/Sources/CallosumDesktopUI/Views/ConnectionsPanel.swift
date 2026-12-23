import AppKit
import CallosumKit
import SwiftUI

/// Everything this Mac is connected to: a map that chooses, and the settings of
/// what is chosen. Opening it only reads.
struct ConnectionsPanel: View {
    let model: AppModel
    @State private var selection = Topology.Selection.node(.thisMac)
    @State private var hostInvitation = ""
    @State private var hostName = ""
    @State private var removal: PersonalHost?
    @State private var address = ""
    @State private var computerName = ""
    @State private var change: ServiceChange?
    @State private var revocation: Revocation?
    /// The pasted invitation of a hub, in memory only.
    @State private var invitation = ""
    @State private var sharing: SharingRequest?

    /// Keeps the hub a Computer was listed by until the user confirms.
    private struct Revocation {
        let computers: PairedComputersModel
        let computer: PairedComputer
    }

    private var services: BackgroundServicesModel { model.background }
    private var hosts: PersonalHostsModel { model.personalHosts }

    var body: some View {
        let topology = Topology(model)
        GeometryReader { area in
            VStack(spacing: 0) {
                let limit = area.size.height * 0.6
                ScrollView([.horizontal, .vertical]) {
                    TopologyMap(topology: topology, width: area.size.width - 48, height: limit - 40,
                                selection: Binding { shown(in: topology) } set: { selection = $0 })
                        .padding(.horizontal, 24)
                        .padding(.vertical, 20)
                        .frame(minWidth: area.size.width)
                }
                .scrollBounceBehavior(.basedOnSize, axes: [.horizontal, .vertical])
                // Too many to fit start around this Mac.
                .defaultScrollAnchor(.center)
                .frame(maxHeight: limit)
                .fixedSize(horizontal: false, vertical: true)
                Form { settings(topology) }
                    .formStyle(.grouped)
                    .scrollContentBackground(.hidden)
                    .frame(maxWidth: 680)
            }
            .frame(maxWidth: .infinity)
        }
        // Services, hosts and connections also change outside the app.
        .task(id: services.context) {
            var isFirst = true
            while !Task.isCancelled {
                await model.refreshLocalTopology(discardingOld: isFirst)
                isFirst = false
                do { try await Task.sleep(for: .seconds(5)) } catch { return }
            }
        }
        .task(id: model.callosum) {
            while !Task.isCancelled {
                await model.refreshRemoteTopology()
                do { try await Task.sleep(for: .seconds(15)) } catch { return }
            }
        }
        .modifier(HostSomaApprovalPresentation(hosts: hosts))
        .onDisappear {
            invitation = ""
            hostInvitation = ""
            sharing = nil
            services.leave()
        }
        .alert("Remove \(removal.map { hosts.title(of: $0.address) } ?? "host")?", isPresented: Binding(
            get: { removal != nil }, set: { if !$0 { removal = nil } }
        ), presenting: removal) { host in
            Button("Remove", role: .destructive) { Task { await hosts.remove(host.address) } }
            Button("Cancel", role: .cancel) {}
        } message: { _ in
            Text("This deletes the credential from your Keychain. Work and chats stay on the host. To end this Mac’s access, also revoke it there.")
        }
        .alert(sharing?.title ?? "", isPresented: Binding(
            get: { sharing != nil }, set: { if !$0 { sharing = nil } }
        ), presenting: sharing) { request in
            Button("Connect This Mac") { connect(request) }
            Button("Cancel", role: .cancel) {}
        } message: { Text(verbatim: $0.message) }
        .alert(change?.title ?? "", isPresented: Binding(
            get: { change != nil }, set: { if !$0 { change = nil } }
        ), presenting: change) { change in
            Button(change.verb, role: change.isDestructive ? .destructive : nil) { _ = services.perform(change) }
            Button("Cancel", role: .cancel) {}
        } message: { Text(verbatim: $0.message) }
        .alert("Revoke \(revocation?.computer.name ?? "computer")?", isPresented: Binding(
            get: { revocation != nil }, set: { if !$0 { revocation = nil } }
        ), presenting: revocation) { revocation in
            Button("Revoke", role: .destructive) { _ = revocation.computers.revoke(revocation.computer) }
            Button("Cancel", role: .cancel) {}
        } message: { revocation in
            Text(verbatim: "Ends the access of \(revocation.computer.name) (\(revocation.computer.id)) to this Mac’s hub and interrupts work on it. Connecting it again needs a new invitation. Its connector and files stay on that computer.")
        }
    }

    // MARK: Selection

    /// The choice. A node that is gone, such as a removed host, gives way to this Mac.
    private func shown(in topology: Topology) -> Topology.Selection {
        if case .node(let id) = selection, topology.node(id) == nil { return .node(.thisMac) }
        return selection
    }

    @ViewBuilder private func settings(_ topology: Topology) -> some View {
        if let error = hosts.storeError {
            Section { Label(error, systemImage: "exclamationmark.triangle").textSelection(.enabled) }
        }
        switch shown(in: topology) {
        case .addHost: pairSection
        case .addComputer:
            if services.computers?.isAnswering != true { hubSection }
            inviteSection
        case .node(let id):
            let node = topology.node(id) ?? topology.nodes[0]
            switch node.id {
            case .thisMac:
                aboutSection(node)
                checkoutSection
                if services.context?.computerTool == nil {
                    Section("Computer Hub") {
                        Text("callosum-computer was not found next to callosum. Install matching versions of both to connect computers.")
                            .foregroundStyle(.secondary)
                    }
                } else {
                    connectorSection
                    if services.hub == nil {
                        Section("Computer Hub") {
                            Text("CALLOSUM_HOME must be an absolute path.").foregroundStyle(.secondary)
                        }
                    } else {
                        hubSection
                    }
                }
            case .checkout: checkoutSection
            case .host(let address):
                if let host = hosts.host(address) { hostSections(node, host) }
            case .computer(let id):
                if let computers = services.computers, let computer = computers.list.value?.first(where: { $0.id == id }) {
                    computerSection(node, computer, of: computers)
                }
            }
        }
    }

    private func aboutSection(_ node: Topology.Node) -> some View {
        Section(node.title) { AboutRows(node: node) }
    }

    // MARK: Personal hosts

    private var pairSection: some View {
        Section {
            SecureField("Invitation", text: $hostInvitation, prompt: Text("Paste the invitation"))
                .onSubmit(pair)
                .disabled(hosts.isPairing)
            TextField("Name", text: $hostName, prompt: Text("Optional, such as Home server"))
                .onSubmit(pair)
                .disabled(hosts.isPairing)
            Button("Pair This Mac", action: pair)
                .disabled(hosts.isPairing || hostInvitation.allSatisfy(\.isWhitespace))
            if hosts.isPairing { ProgressView("Pairing…").controlSize(.small) }
            if let error = hosts.pairingError {
                Label(error, systemImage: "exclamationmark.triangle").textSelection(.enabled)
            }
        } header: {
            Text("Pair a Personal Host")
        } footer: {
            Text("Lets you chat with assistants that run on another computer. Use an invitation only from someone you trust. It works once. The credential is kept in your Keychain. Pairing gives the host no access to this Mac.")
                .foregroundStyle(.secondary)
        }
    }

    @ViewBuilder private func hostSections(_ node: Topology.Node, _ host: PersonalHost) -> some View {
        Section {
            TextField("Name", text: Binding { hosts.names[host.address] ?? "" } set: { hosts.rename(host.address, to: $0) },
                      prompt: Text(verbatim: host.address))
                .help("Only this Mac uses this name. Leave it empty to show the address.")
            LabeledContent("Address") { Text(verbatim: host.address).textSelection(.enabled) }
            AboutRows(node: node)
            HStack {
                Button("Check Again") {
                    host.reload(executable: model.callosum)
                    host.soma.reload()
                }
                Button("Remove…") { removal = host }
                    .accessibilityLabel("Remove \(node.title)")
            }
        } header: {
            Text(verbatim: node.title)
        }
        Section("Soma on This Host") {
            HostSomaApprovalButton(hosts: hosts, host: host)
            HostSomaRows(soma: host.soma, place: node.title,
                         browserTarget: hosts.authority.unavailableReason == nil ? nil : host.address)
                .id(ObjectIdentifier(host))
        }
        .task(id: host.address) { host.soma.reload() }
    }

    private func pair() {
        guard !hostInvitation.allSatisfy(\.isWhitespace) else { return }
        let known = hosts.hosts
        Task {
            guard await hosts.pair(hostInvitation, named: hostName) else { return }
            hostInvitation = ""
            hostName = ""
            if selection == .addHost, let new = hosts.hosts.first(where: { host in !known.contains { $0 === host } }) {
                selection = .node(.host(new.address))
            }
        }
    }

    // MARK: Checkout host

    @ViewBuilder private var checkoutSection: some View {
        Section {
            if let runtime = services.runtime, let checkout = model.selectedCheckout {
                LabeledContent("Checkout") {
                    Text(verbatim: checkout.path).textSelection(.enabled).lineLimit(1).truncationMode(.middle).help(checkout.path)
                }
                ServiceRows(service: runtime) { change = $0 }
                LabeledContent("Connection") { Text(hostConnection(runtime)).textSelection(.enabled) }
            } else {
                Text(model.callosum == nil ? "callosum was not found. Set its path in General." : "Select a checkout to manage its host.")
                    .foregroundStyle(.secondary)
            }
        } header: {
            Text("Checkout Host")
        } footer: {
            Text("Runs work in this checkout only, also after you quit Callosum. It uses a private socket on this Mac and opens no network port.")
                .foregroundStyle(.secondary)
        }
    }

    private func hostConnection(_ service: BackgroundService) -> String {
        switch model.hostAvailability {
        case .unknown, .checking: "Checking…"
        case .available:
            service.status.value?.installed == false
                ? "Answering. This host was started outside Settings; stop it there before installing."
                : "Answering. New work here runs in the host."
        case .unavailable: "Not answering. New work here runs in Callosum."
        case .failed(let reason): reason
        }
    }

    // MARK: Computers

    @ViewBuilder private var hubSection: some View {
        Section {
            if let hub = services.hub {
                let listen = ListenAddress(address)
                if hub.status.value?.installed == false {
                    TextField("Listen on", text: $address, prompt: Text("IP address:port"))
                        .autocorrectionDisabled()
                        .disabled(hub.action != nil)
                    if listen == nil, !address.trimmingCharacters(in: .whitespaces).isEmpty {
                        Text("Enter one of this Mac’s IP addresses and a port. Computers cannot be invited to 0.0.0.0 or [::].")
                            .font(.callout).foregroundStyle(.secondary)
                    }
                }
                ServiceRows(service: hub, listen: listen, needsAddress: true) { change = $0 }
            }
            if let computers = services.computers {
                LabeledContent {
                    Text(computers.summary)
                } label: {
                    Text("Connection")
                    if case .failed(let reason) = computers.list, services.hub?.status.value?.running == true {
                        Text(reason).textSelection(.enabled)
                    }
                }
                LabeledContent("Pairings") {
                    Text(verbatim: computers.command.state).textSelection(.enabled).lineLimit(1).truncationMode(.middle)
                        .help(computers.command.state)
                }
            }
        } header: {
            Text("Computer Hub")
        } footer: {
            Text("The other direction: lets agents on this Mac use computers you invite. While it runs, it accepts connections from the network at the address you enter. One hub serves all checkouts.")
                .foregroundStyle(.secondary)
        }
    }

    private func computerSection(_ node: Topology.Node, _ computer: PairedComputer, of computers: PairedComputersModel) -> some View {
        Section {
            AboutRows(node: node)
            LabeledContent("ID") { Text(verbatim: computer.id).textSelection(.enabled) }
            HStack {
                Button("Revoke…") { revocation = Revocation(computers: computers, computer: computer) }
                    .accessibilityLabel("Revoke \(computer.name)")
                    .disabled(computers.revoking != nil)
                if computers.revoking == computer.id { ProgressView().controlSize(.small) }
            }
            if let failure = computers.failure {
                Label(failure, systemImage: "exclamationmark.triangle").textSelection(.enabled)
            }
        } header: {
            Text(verbatim: computer.name)
        }
    }

    /// Only a hub that answers can invite.
    @ViewBuilder private var inviteSection: some View {
        if let computers = services.computers, computers.isAnswering {
            Section {
                if let invitation = computers.invitation {
                    LabeledContent {
                        Button("Copy Invitation") { invitation.copy(to: .general) }
                        Button("Done") { computers.forgetInvitation() }
                    } label: {
                        Text(verbatim: "Invitation for \(invitation.name)")
                        Text("On that Mac, paste it in Settings → Connections → Connect This Mac. Without the app, run callosum-computer setup there. It works once.")
                        if invitation.expires > .now {
                            Text("Expires in \(Text(timerInterval: .now...invitation.expires))").monospacedDigit()
                        }
                    }
                } else {
                    TextField("Name", text: $computerName, prompt: Text("Name of the computer"))
                        .onSubmit { invite(computers) }
                        .disabled(computers.isInviting)
                    Button("Create Invitation") { invite(computers) }
                        .disabled(computers.isInviting || computerName.trimmingCharacters(in: .whitespaces).isEmpty)
                }
                if let failure = computers.failure {
                    Label(failure, systemImage: "exclamationmark.triangle").textSelection(.enabled)
                }
            } header: {
                Text("Add a Computer")
            } footer: {
                Text("Agents on this Mac can use it once it is paired. Anyone with an invitation can pair one computer. Send it privately. Callosum keeps it in memory only and forgets it when you leave this page.")
                    .foregroundStyle(.secondary)
            }
        }
    }

    private func invite(_ computers: PairedComputersModel) {
        let name = computerName
        guard !name.trimmingCharacters(in: .whitespaces).isEmpty else { return }
        Task {
            await computers.invite(name).value
            if computers.invitation != nil, computerName == name { computerName = "" }
        }
    }

    // MARK: Connector

    @ViewBuilder private var connectorSection: some View {
        if let connector = services.connector {
            let isInstalled = connector.status.value?.installed == true
            Section {
                if connector.isWorthShowing {
                    ServiceRows(service: connector, canInstall: false) { change = $0 }
                }
                SecureField("Invitation", text: $invitation, prompt: Text("Paste the invitation from the hub"))
                    .onSubmit { review(connector) }
                    .disabled(connector.action != nil)
                if !invitation.allSatisfy(\.isWhitespace), HubInvitations(invitation) == nil {
                    Text("This isn’t an invitation from a Computer hub. To use an invitation to a personal host, click Pair a Host above.")
                        .font(.callout).foregroundStyle(.secondary)
                }
                Button(isInstalled ? "Connect to Another Hub…" : "Connect This Mac…") { review(connector) }
                    .disabled(!canReview(connector))
                LabeledContent {} label: {
                    Text("Local Network")
                    Text("If a hub doesn’t list this Mac as connected, open System Settings → Privacy & Security → Local Network on this Mac. Allow Callosum or callosum-computer, whichever is listed. A connector can run without this access.")
                        .textSelection(.enabled)
                }
            } header: {
                Text("Connect This Mac")
            } footer: {
                Text("Shares this Mac with agents of a runtime you trust. You confirm that once for each invitation. macOS controls Local Network, Accessibility and Screen Recording access separately. Process shows only that the connector runs; each hub’s list of computers shows whether it is connected. To chat with assistants on another computer without sharing this Mac, click Pair a Host instead.")
                    .foregroundStyle(.secondary)
            }
        }
    }

    /// The status decides what the confirmation says, so it must be known.
    private func canReview(_ connector: BackgroundService) -> Bool {
        connector.action == nil && connector.status.value != nil && HubInvitations(invitation) != nil
    }

    private func review(_ connector: BackgroundService) {
        guard canReview(connector), let invitations = HubInvitations(invitation) else { return }
        sharing = SharingRequest(connector: connector, invitations: invitations)
    }

    private func connect(_ request: SharingRequest) {
        let pasted = invitation
        Task {
            // After a failure it stays, so that setup can be tried again.
            if await request.connector.connect(request.invitations).value, invitation == pasted { invitation = "" }
        }
    }
}

/// What the map says about a node, in full.
private struct AboutRows: View {
    let node: Topology.Node

    var body: some View {
        if node.id != .thisMac {
            LabeledContent {
                Text(verbatim: node.state == .connected ? "Connected" : node.summary)
            } label: {
                Text("Status")
                if let problem = node.problem { Text(verbatim: problem).textSelection(.enabled) }
            }
        }
        ForEach(node.facts, id: \.name) { fact in
            LabeledContent(fact.name) { Text(verbatim: fact.value).textSelection(.enabled) }
        }
    }
}

/// The process state of one service and the changes it allows.
private struct ServiceRows: View {
    let service: BackgroundService
    var listen: ListenAddress?
    var needsAddress = false
    var canInstall = true
    let ask: (ServiceChange) -> Void

    var body: some View {
        LabeledContent {
            if service.action != nil { ProgressView().controlSize(.small) }
            Text(summary)
        } label: {
            Text("Process")
            if case .failed(let reason) = service.status { Text(reason).textSelection(.enabled) }
        }
        if let status = service.status.value, status.installed || canInstall {
            HStack {
                if !status.installed {
                    button(.install).disabled(needsAddress && listen == nil)
                } else {
                    if status.running {
                        button(.restart)
                        button(.stop)
                    } else {
                        button(.start)
                    }
                    button(.uninstall)
                }
            }
            .disabled(service.action != nil)
        }
        if let failure = service.failure {
            Label(failure, systemImage: "exclamationmark.triangle").textSelection(.enabled)
        }
    }

    private func button(_ action: ServiceAction) -> some View {
        let change = ServiceChange(command: service.command, action: action, listen: action == .install ? listen : nil)
        return Button("\(change.verb)…") { ask(change) }
    }

    private var summary: String {
        if service.isConnecting { return "Connecting this Mac…" }
        if let action = service.action {
            return switch action {
            case .install: "Installing…"
            case .start: "Starting…"
            case .stop: "Stopping…"
            case .restart: "Restarting…"
            case .uninstall: "Uninstalling…"
            case .status: "Checking…"
            }
        }
        return switch service.status {
        case .idle, .loading: "Checking…"
        case .failed: "Unknown"
        case .loaded(let status): !status.installed ? "Not installed" : status.running ? "Running" : "Installed, not running"
        }
    }
}
