import CallosumKit
import Foundation
import Observation

@MainActor protocol HostSomaEnrollmentCommand {
    func enrollSoma(thumbprint: String, expiresAt: Int64) async throws -> SomaEnrollment
    func soma() async throws -> SomaStatus
    func cancelSomaSignIn(id: String) async throws -> SomaStatus
}

extension PersonalHostCommand: HostSomaEnrollmentCommand {}

@MainActor @Observable
final class HostSomaApproval: Identifiable {
    enum Phase: Equatable {
        case choice, starting, confirm, approving, waiting, cancelling, connected, ordinary, dismissed
        case failed(String)
    }

    let title: String
    let address: String
    let settings: SomaAuthoritySettings
    private(set) var phase: Phase = .choice
    private(set) var enrollment: SomaEnrollment?
    private let authority: any SomaAuthority
    private let command: any HostSomaEnrollmentCommand
    private let thumbprint: String
    private let retryDelay: Duration

    static func offer(authority: any SomaAuthority, command: any HostSomaEnrollmentCommand, title: String,
                      address: String, credential: Data, retryDelay: Duration) -> HostSomaApproval? {
        guard authority.unavailableReason == nil, let settings = authority.settings,
              let thumbprint = authority.commitment(address: address, credential: credential),
              thumbprint.range(of: "^sha256:[0-9a-f]{64}$", options: .regularExpression) != nil else { return nil }
        return HostSomaApproval(authority: authority, command: command, title: title, address: address,
                                settings: settings, thumbprint: thumbprint, retryDelay: retryDelay)
    }

    private init(authority: any SomaAuthority, command: any HostSomaEnrollmentCommand, title: String,
                 address: String, settings: SomaAuthoritySettings, thumbprint: String, retryDelay: Duration) {
        self.authority = authority
        self.command = command
        self.title = title
        self.address = address
        self.settings = settings
        self.thumbprint = thumbprint
        self.retryDelay = retryDelay
    }

    func skip() {
        guard phase == .choice else { return }
        phase = .dismissed
    }

    func start() async {
        guard phase == .choice else { return }
        phase = .starting
        do {
            let result = try await command.enrollSoma(thumbprint: thumbprint, expiresAt: 0)
            enrollment = result
            guard result.thumbprint == thumbprint else {
                await refuse("The host’s Soma key does not match the invitation.")
                return
            }
            guard !result.id.isEmpty, !result.approvalID.isEmpty, result.expiresAt > .now, result.credentialExpiresAt == 0 else {
                await refuse("The host returned invalid Soma enrollment details.")
                return
            }
            let status = try await command.soma()
            guard let signIn = status.signIn, signIn.isOpen, matches(signIn, result) else {
                await refuse("The host’s pending enrollment does not match the trusted Soma issuer and key.")
                return
            }
            phase = .confirm
        } catch CommandError.failed(status: 3, stderr: _) {
            phase = .ordinary
        } catch CommandError.failed(status: 4, stderr: _) {
            phase = .failed("The host’s Soma key does not match the invitation.")
        } catch {
            await refuse("Couldn’t verify the host’s Soma enrollment. Check Connected Apps before starting again.")
        }
    }

    func approve() async {
        guard phase == .confirm, let enrollment else { return }
        phase = .approving
        guard enrollment.expiresAt > .now else {
            await refuse("The Soma approval expired.")
            return
        }
        do {
            try await authority.approve(enrollment, for: settings, hostTitle: title, address: address)
        } catch is CancellationError {
            await cancelAttempt()
            return
        } catch {
            await refuse(error.localizedDescription)
            return
        }
        phase = .waiting
        do {
            let deadline = enrollment.expiresAt.addingTimeInterval(30)
            while phase == .waiting, Date.now < deadline {
                let status = try await command.soma()
                guard phase == .waiting else { return }
                guard let signIn = status.signIn, matches(signIn, enrollment) else { break }
                if signIn.state == .connected, status.state == .ready {
                    guard status.user == settings.user else {
                        phase = .failed("Soma account mismatch: this host is not connected as \(settings.user). Check Connected Apps.")
                        return
                    }
                    guard matchesIssuer(status.endpoint) else { break }
                    phase = .connected
                    return
                }
                if signIn.state != .connected, !signIn.isOpen {
                    phase = .failed(signIn.message ?? "The host did not complete Soma enrollment.")
                    return
                }
                try await Task.sleep(for: retryDelay)
            }
        } catch { /* The host may have completed after the connection failed. */ }
        if phase == .waiting {
            phase = .failed("The host did not confirm enrollment. Check Connected Apps for attempt \(enrollment.id) before starting again.")
        }
    }

    func cancel() async {
        guard phase == .confirm || phase == .waiting else { return }
        await cancelAttempt()
    }

    private func cancelAttempt() async {
        phase = .cancelling
        do {
            if let enrollment { _ = try await command.cancelSomaSignIn(id: enrollment.id) }
            phase = .dismissed
        } catch {
            phase = .failed("The host did not confirm cancellation. Check Connected Apps before starting again.")
        }
    }

    private func refuse(_ message: String) async {
        await cancelAttempt()
        let cancelled = phase == .dismissed
        phase = .failed(cancelled ? message : "\(message) The host did not confirm cancellation. Check Connected Apps.")
    }

    private func matches(_ signIn: SomaStatus.SignIn, _ grant: SomaEnrollment) -> Bool {
        signIn.id == grant.id && signIn.mode == "delegated" && signIn.thumbprint == thumbprint && matchesIssuer(signIn.endpoint)
    }

    private func matchesIssuer(_ endpoint: String?) -> Bool {
        guard var endpoint else { return false }
        while endpoint.hasSuffix("/") { endpoint.removeLast() }
        return settings.issuer.absoluteString == endpoint
    }
}
