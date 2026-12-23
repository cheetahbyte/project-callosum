import CallosumKit
import Foundation

/// One observation the model runs for a hosted run.
struct HostedObserver {
    let token = UUID()
    var observation: HostObservation?
    var task: Task<Void, Never>?
}

// Hosted work: runs owned by a checkout's host, through `callosum host
// bridge`. The host owns each run. The app only starts, follows, steers and
// stops it, so nothing here cancels a run when a view, window or the app
// goes away; following ends with the process and resumes by cursor.
extension AppModel {
    // MARK: Host

    /// The selected checkout's host.
    public var hostAvailability: HostAvailability {
        selectedCheckout.flatMap { hosts[$0.path] } ?? .unknown
    }

    /// Why the selected checkout's host could not list its active runs, if
    /// its latest listing failed: runs started earlier are then not followed.
    public var hostListFailure: String? {
        selectedCheckout.flatMap { hostListFailures[$0.path] }
    }

    /// The selected checkout's hosted runs, newest first.
    public var checkoutHostedRuns: [HostedRun] {
        guard let path = selectedCheckout?.path else { return [] }
        return hostedRuns.filter { $0.checkout == path }.reversed()
    }

    public func hostedRun(_ id: String) -> HostedRun? {
        hostedRuns.first { $0.id == id }
    }

    /// The hosted run of the shown composer: the newest one continuing the
    /// shown conversation, or the newest unfinished start in this checkout
    /// for the new-conversation composer.
    public var composerHostedRun: HostedRun? {
        guard let path = selectedCheckout?.path else { return nil }
        switch detail {
        case .conversation(let id):
            return hostedRuns.last { Self.sameDirectory($0.checkout, path) && $0.conversationID == id }
        case .newConversation:
            return hostedRuns.last { $0.originCheckout == path && $0.isStart && !$0.hasEnded && Self.sameDirectory($0.checkout, path) }
        default:
            return nil
        }
    }

    /// Asks the selected checkout's host for its status and active runs, and
    /// follows any active run not yet followed. Starts no host. A repeated check
    /// is `quiet`: the last answer stays until there is a new one.
    @discardableResult
    public func refreshHost(quiet: Bool = false) -> Task<Void, Never> {
        guard !isQuitting, let checkout = selectedCheckout, checkout.isUsable, let tool = callosum else { return Task {} }
        let path = checkout.path
        hostTasks[path]?.cancel()
        if hosts[path] == nil || !quiet && hosts[path]?.host == nil { hosts[path] = .checking }
        let bridge = HostBridge(executable: tool, checkout: checkout.url)
        let task = Task {
            do {
                let info = try await bridge.status()
                guard !Task.isCancelled else { return }
                hosts[path] = .available(info)
                let runs: [HostedSnapshot]
                do {
                    runs = try await bridge.activeRuns()
                } catch let error as HostBridgeError where !Self.isUnavailable(error) {
                    // The host answered its status, so new work still runs
                    // there, but its earlier runs are not followed: show why.
                    guard !Task.isCancelled else { return }
                    hostListFailures[path] = error.localizedDescription
                    return
                }
                guard !Task.isCancelled else { return }
                hostListFailures[path] = nil
                for snapshot in runs { adopt(snapshot, checkout: path) }
            } catch is CancellationError {
                return
            } catch HostBridgeError.refused(.unavailable, let message) {
                guard !Task.isCancelled else { return }
                hosts[path] = .unavailable(message.isEmpty ? "No host serves this checkout." : message)
                hostListFailures[path] = nil
            } catch {
                guard !Task.isCancelled else { return }
                // A failed status keeps a host that answered before.
                if hosts[path]?.host == nil { hosts[path] = .failed(error.localizedDescription) }
            }
        }
        hostTasks[path] = task
        return task
    }

    /// Finds out again whether a host answers after its service was changed.
    /// What was known before the change is dropped.
    func hostServiceChanged(in path: String, running: Bool) async {
        hostTasks[path]?.cancel()
        hosts[path] = .unknown
        // A service that just started may need a moment to answer.
        for _ in 0..<5 {
            guard selectedCheckout?.path == path else { return }
            await refreshHost().value
            if !running || hosts[path]?.host != nil { return }
            try? await Task.sleep(for: hostReconnectDelay)
        }
    }

    private static func isUnavailable(_ error: HostBridgeError) -> Bool {
        if case .refused(.unavailable, _) = error { true } else { false }
    }

    /// Tracks an active run the host reported and follows it.
    private func adopt(_ snapshot: HostedSnapshot, checkout: String) {
        if let existing = hostedRuns.first(where: { $0.runID == snapshot.runID }) {
            if observers[existing.id] == nil, !existing.hasEnded, !snapshot.notOwned {
                if existing.notOwned { update(existing.id) { $0.hostCheckout = checkout } }
                update(existing.id) { $0.apply(snapshot) }
                follow(existing.id)
            }
            return
        }
        var run = HostedRun(id: snapshot.runID, hostCheckout: checkout, requestID: nil, text: nil,
                            modelChoice: .init(), isStart: false, phase: .accepted)
        run.apply(snapshot)
        hostedRuns.append(run)
        follow(run.id)
    }

    // MARK: Start

    func startHosted(_ request: ComposerMessage, options: ConversationStartOptions) -> Task<Void, Never> {
        let key = ComposerKey(checkout: request.checkout, conversation: request.conversationID)
        if request.message.skill == nil { clearDraft(key) }
        let requestID = HostBridge.newRequestID()
        var run = HostedRun(id: requestID, hostCheckout: request.checkout, requestID: requestID, text: request.text,
                            modelChoice: request.modelChoice, isStart: request.conversationID == nil, phase: .sending)
        run.originCheckout = request.checkout
        run.originProject = selectedProject
        run.workspace = request.checkout
        run.options = options
        run.conversationID = request.conversationID
        run.skill = request.message.skill
        run.attachments = request.attachments
        if run.skill != nil { run.skillDraft = request.draft }
        hostedRuns.append(run)
        return sendStart(requestID)
    }

    /// Resends a start whose outcome is uncertain, with the same request ID,
    /// so the host reports the run if the first send reached it. Only on the
    /// user's request.
    @discardableResult
    public func retryHostedStart(_ id: String) -> Task<Void, Never> {
        guard case .uncertain = hostedRun(id)?.phase else { return Task {} }
        return sendStart(id)
    }

    private func sendStart(_ id: String) -> Task<Void, Never> {
        guard let run = hostedRun(id), let requestID = run.requestID, let text = run.text, let tool = callosum else {
            return Task {}
        }
        update(id) { $0.phase = .sending }
        let bridge = HostBridge(executable: tool, checkout: URL(fileURLWithPath: run.hostCheckout, isDirectory: true))
        let conversation = run.isStart ? nil : run.conversationID
        return Task {
            let started: HostedStart
            do {
                started = try await bridge.start(requestID: requestID, prompt: text, conversationID: conversation,
                                                 modelChoice: run.modelChoice, skill: run.skill,
                                                 attachments: run.attachments, options: run.options)
            } catch let error as HostBridgeError {
                if error.mayHaveStarted {
                    update(id) { $0.phase = .uncertain(error.localizedDescription) }
                    return
                }
                if case .refused(let code, _) = error {
                    update(id) { $0.phase = .refused(code: code, message: error.localizedDescription) }
                    if code == .unavailable { hosts[run.hostCheckout] = .unavailable(error.localizedDescription) }
                } else {
                    update(id) { $0.phase = .refused(code: nil, message: error.localizedDescription) }
                }
                await refused(id)
                return
            } catch {
                update(id) { $0.phase = .refused(code: nil, message: error.localizedDescription) }
                await refused(id)
                return
            }
            // A concurrent list may have found this run before the start replied.
            if let discovered = hostedRuns.first(where: { $0.id != id && $0.runID == started.run.runID }) {
                detach(discovered.id)
                hostedRuns.removeAll { $0.id == discovered.id }
            }
            let key = ComposerKey(checkout: run.originCheckout ?? run.checkout, conversation: conversation)
            if let original = run.skillDraft, drafts[key] == original { clearDraft(key) }
            update(id) {
                $0.skillDraft = nil
                $0.phase = .accepted
                $0.apply(started.run)
            }
            if run.isStart, let accepted = hostedRun(id), let conversation = accepted.conversationID {
                let name = run.options.name.trimmingCharacters(in: .whitespacesAndNewlines)
                remember(name.isEmpty ? text : name, as: conversation)
                if startOptions[key] == run.options { startOptions[key] = nil }
                if !Self.sameDirectory(accepted.checkout, key.checkout),
                   latestStart(from: key.checkout)?.id == id,
                   selectedProject == run.originProject, composerKey == key, !showingAssistantChat, !showingSettings {
                    let checkout = Checkout(path: accepted.checkout)
                    if Self.canEnter(checkout) {
                        moveDraft(from: key, to: ComposerKey(checkout: checkout.path, conversation: conversation))
                        _ = selectCheckout(checkout, detail: .conversation(conversation))
                    }
                }
            }
            if started.run.status == .ended {
                await finishHosted(id)
            } else {
                await follow(id).value
            }
        }
    }

    /// Nothing ran: give the text back to the composer it came from,
    /// wherever the user is now, and on `conversation_busy` look up the
    /// active run to steer.
    private func refused(_ id: String) async {
        guard let run = hostedRun(id) else { return }
        let key = ComposerKey(checkout: run.originCheckout ?? run.checkout, conversation: run.isStart ? nil : run.conversationID)
        if run.skill == nil, let text = run.text { restoreDraft(text, run.attachments, to: key) }
        update(id) { $0.skillDraft = nil }
        guard selectedCheckout?.path == run.checkout else { return }
        if case .refused(.conversationBusy, _) = run.phase { await refreshHost().value }
    }

    // MARK: Follow

    /// Follows a run from `cursor` until it ends. A broken stream is followed
    /// again after `hostReconnectDelay`, up to `hostReconnectAttempts` times
    /// in a row; following never sends a start or a cancel.
    @discardableResult
    func follow(_ id: String, attempt: Int = 0) -> Task<Void, Never> {
        guard !isQuitting, let run = hostedRun(id), let runID = run.runID, !run.hasEnded, let tool = callosum else { return Task {} }
        if run.notOwned {
            update(id) { $0.connection = .lost("The run is live in another process; this host cannot follow it.") }
            return Task {}
        }
        detach(id)
        update(id) { $0.connection = attempt == 0 ? .following : .reconnecting(attempt: attempt) }
        let bridge = HostBridge(executable: tool, checkout: URL(fileURLWithPath: run.hostCheckout, isDirectory: true))
        let observation: HostObservation
        do {
            observation = try bridge.observe(runID, after: run.cursor)
        } catch {
            update(id) { $0.connection = .lost(error.localizedDescription) }
            return Task {}
        }
        var observer = HostedObserver(observation: observation)
        let token = observer.token
        let delay = hostReconnectDelay
        let task = Task {
            var failure: HostBridgeError?
            var progressed = false
            for await event in observation.events {
                switch event {
                case .frame(let frame):
                    progressed = true
                    update(id) {
                        $0.apply(frame)
                        $0.connection = .following
                    }
                case .failed(let error):
                    failure = error
                }
            }
            guard !Task.isCancelled, observers[id]?.token == token else { return }
            observers[id] = nil
            if let failure {
                let next = progressed ? 1 : attempt + 1
                guard Self.mayReconnect(after: failure), next <= hostReconnectAttempts else {
                    update(id) { $0.connection = .lost(failure.localizedDescription) }
                    return
                }
                update(id) { $0.connection = .reconnecting(attempt: next) }
                try? await Task.sleep(for: delay)
                guard !Task.isCancelled, !isQuitting, hostedRun(id)?.connection == .reconnecting(attempt: next) else { return }
                await follow(id, attempt: next).value
                return
            }
            update(id) { $0.connection = .idle }
            await finishHosted(id)
        }
        observer.task = task
        observers[id] = observer
        return task
    }

    /// Follows a run again after following it was lost.
    @discardableResult
    public func reconnectHostedRun(_ id: String) -> Task<Void, Never> {
        guard let run = hostedRun(id), run.phase == .accepted, !run.hasEnded else { return Task {} }
        switch run.connection {
        case .lost, .idle: return follow(id)
        case .following, .reconnecting: return Task {}
        }
    }

    /// Stops following every hosted run, without stopping any: for when the
    /// app terminates. `refreshHost` or `reconnectHostedRun` follows again.
    public func detachHostedRuns() {
        for id in Array(observers.keys) {
            detach(id)
            update(id) { $0.connection = .lost("Not following: the app stopped following this run.") }
        }
    }

    /// Stops following a run in this app, without stopping the run.
    func detach(_ id: String) {
        guard let observer = observers.removeValue(forKey: id) else { return }
        observer.task?.cancel()
        observer.observation?.detach()
    }

    private static func mayReconnect(after failure: HostBridgeError) -> Bool {
        switch failure {
        case .disconnected, .exited, .timedOut: true
        case .refused(let code, _): code == .disconnected || code == .unavailable || code == .shuttingDown
        case .launchFailed, .protocolViolation: false
        }
    }

    private func latestStart(from checkout: String) -> HostedRun? {
        hostedRuns.last { $0.isStart && $0.originCheckout == checkout }
    }

    /// A run ended: record it and reload what shows it.
    private func finishHosted(_ id: String) async {
        guard let run = hostedRun(id), run.hasEnded else { return }
        if let runID = run.runID { addRun(runID, checkout: run.checkout) }
        invalidateTurns(ComposerKey(checkout: run.checkout, conversation: run.conversationID))
        // Work the user stopped is no news.
        if !run.stopRequested, run.result?.outcome != "cancelled" {
            noteFinished(conversation: run.conversationID, isStart: run.isStart, checkout: run.checkout,
                         prompt: run.text, failed: run.result.map { $0.outcome != "completed" } ?? false)
        }
        guard let selected = selectedCheckout?.path, Self.sameDirectory(selected, run.checkout) else {
            if run.originProject == selectedProject { await reloadProjectThreads().value }
            return
        }
        let conversationsLoad = reloadConversations()
        let timelineLoad = reloadTimeline()
        let list = Task {
            await conversationsLoad.value
            await timelineLoad.value
        }
        if let conversation = run.conversationID, detail == .conversation(conversation) {
            await reloadDetail().value
            await list.value
            return
        }
        await list.value
        // Open the new conversation once it is listed, if the user is still
        // on the composer in that checkout; typed text stays the draft.
        guard !showingAssistantChat, !showingSettings, run.isStart, latestStart(from: selected)?.id == id,
              let conversation = run.conversationID,
              conversations.value?.contains(where: { $0.id == conversation }) == true,
              selectedCheckout?.path == run.checkout, detail == .newConversation else { return }
        moveDraft(from: ComposerKey(checkout: selected, conversation: nil),
                  to: ComposerKey(checkout: selected, conversation: conversation))
        await selectDetail(.conversation(conversation)).value
    }

    // MARK: Stop and steer

    /// Asks the host to stop the run; the outcome arrives as the run's end.
    @discardableResult
    public func stopHostedRun(_ id: String) -> Task<Void, Never> {
        guard let run = hostedRun(id), run.canStop, !run.stopRequested, let runID = run.runID, let tool = callosum else {
            return Task {}
        }
        update(id) {
            $0.stopRequested = true
            $0.stopError = nil
        }
        let bridge = HostBridge(executable: tool, checkout: URL(fileURLWithPath: run.hostCheckout, isDirectory: true))
        return Task {
            do {
                let snapshot = try await bridge.cancel(runID)
                update(id) { $0.applyIfNewer(snapshot) }
                if snapshot.status == .ended, observers[id] == nil { await finishHosted(id) }
            } catch {
                update(id) {
                    $0.stopRequested = false
                    $0.stopError = error.localizedDescription
                }
            }
        }
    }

    /// Sends a steering message to an active run.
    @discardableResult
    public func steerHostedRun(_ id: String, text: String) -> Task<Void, Never> {
        guard hostedRun(id)?.canSteer == true, !text.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty else {
            return Task {}
        }
        let requestID = HostBridge.newRequestID()
        update(id) { $0.steering.append(.init(id: requestID, text: text, state: .sending)) }
        return sendSteering(id, requestID)
    }

    /// Whether the composer's text would steer its active hosted run rather
    /// than start another.
    public var composerSteersHostedRun: Bool {
        composerHostedRun?.canSteer == true
    }

    /// Sends the composer's text as steering to its active hosted run and
    /// clears the draft without starting another run.
    @discardableResult
    public func steerFromComposer() -> Task<Void, Never> {
        guard let run = composerHostedRun, run.canSteer,
              let text = SkillCommand(draft: draft).steeringText else { return Task {} }
        draft = ""
        return steerHostedRun(run.id, text: text)
    }

    /// Resends an uncertain steering message with the same request ID.
    @discardableResult
    public func retrySteering(_ id: String, message: String) -> Task<Void, Never> {
        guard case .uncertain = hostedRun(id)?.steering.first(where: { $0.id == message })?.state else { return Task {} }
        return sendSteering(id, message)
    }

    private func sendSteering(_ id: String, _ requestID: String) -> Task<Void, Never> {
        guard let run = hostedRun(id), let runID = run.runID, let tool = callosum,
              let message = run.steering.first(where: { $0.id == requestID }) else { return Task {} }
        setSteering(id, requestID, .sending)
        let bridge = HostBridge(executable: tool, checkout: URL(fileURLWithPath: run.hostCheckout, isDirectory: true))
        return Task {
            do {
                let steeringID = try await bridge.steer(runID, requestID: requestID, message: message.text)
                setSteering(id, requestID, .accepted(steeringID: steeringID))
            } catch let error as HostBridgeError where error.mayHaveStarted {
                setSteering(id, requestID, .uncertain(error.localizedDescription))
            } catch {
                setSteering(id, requestID, .refused(error.localizedDescription))
            }
        }
    }

    private func setSteering(_ id: String, _ requestID: String, _ state: HostedRun.SteeringMessage.State) {
        update(id) { run in
            if let index = run.steering.firstIndex(where: { $0.id == requestID }) { run.steering[index].state = state }
        }
    }

    /// Removes a run from the app's list once nothing is in flight: ended,
    /// refused or uncertain. Removing an uncertain start does not stop a run
    /// it may have started; the host reports that run as active.
    public func dismissHostedRun(_ id: String) {
        guard let run = hostedRun(id) else { return }
        switch run.phase {
        case .sending: return
        case .accepted where !run.hasEnded: return
        default: break
        }
        detach(id)
        hostedRuns.removeAll { $0.id == id }
    }

    private func update(_ id: String, _ change: (inout HostedRun) -> Void) {
        guard let index = hostedRuns.firstIndex(where: { $0.id == id }) else { return }
        change(&hostedRuns[index])
    }
}

extension HostedRun {
    /// Adopts a snapshot: it replaces everything known up to its cursor.
    mutating func apply(_ snapshot: HostedSnapshot) {
        runID = snapshot.runID
        if let workspace = snapshot.workspace { self.workspace = workspace }
        if let owner = snapshot.ownerWorkspace { hostCheckout = owner }
        diagnostics = snapshot.diagnostics
        if let conversation = snapshot.conversationID { conversationID = conversation }
        cursor = snapshot.cursor
        status = snapshot.status
        state = snapshot.state
        work.replaceSnapshot(snapshot.text)
        answer = snapshot.text
        result = snapshot.result
        saved = snapshot.saved
        notOwned = snapshot.notOwned
    }

    /// Adopts a snapshot unless frames after it were already applied.
    mutating func applyIfNewer(_ snapshot: HostedSnapshot) {
        if snapshot.cursor >= (cursor ?? 0) {
            apply(snapshot)
        } else if status != .ended, snapshot.status != .ended {
            status = snapshot.status
        }
    }

    mutating func apply(_ frame: HostedFrame) {
        if let snapshot = frame.snapshot {
            apply(snapshot)
            return
        }
        guard let event = frame.event else { return }
        cursor = frame.cursor
        switch event.kind {
        case "started":
            if status == nil { status = .active }
        case "state":
            state = event.state
            work.phase = event.state
        case "text":
            answer += event.text ?? ""
        case "request":
            work.advance(after: answer)
            work.noteRequest(number: event.request?.number)
        case "tool":
            guard let tool = event.tool else { break }
            work.advance(after: answer, tool: tool.name)
            work.apply(operation: tool.operationID, tool: tool.name, phase: tool.phase, outcome: tool.outcome, path: tool.changedPath,
                       elapsedMS: tool.elapsedMS, shellStatus: tool.shellStatus, exitCode: tool.exitCode)
            if let index = tools.firstIndex(where: { $0.operationID == tool.operationID }) {
                tools[index] = tool
            } else {
                tools.append(tool)
            }
        case "diagnostic":
            if let diagnostic = event.diagnostic {
                diagnostics.append(diagnostic)
                if diagnostics.count > 64 { diagnostics.removeFirst() }
            }
        case "outcome":
            result = event.result
            status = .ended
            state = nil
            work.finish()
        default:
            break
        }
    }
}
