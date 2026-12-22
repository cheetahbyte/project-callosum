import Foundation

/// A personal host's Soma configuration. It never contains the token.
public struct SomaStatus: Sendable, Equatable, Decodable {
    public enum Source: String, Sendable, Decodable {
        case none
        /// A sign-in the host keeps.
        case connection
        /// Configured by the host's operator.
        case manual
    }

    public enum State: String, Sendable, Decodable {
        case missing, ready, rejected, unavailable, unchecked
    }

    public struct SignIn: Sendable, Equatable, Decodable {
        public enum State: String, Sendable, Decodable {
            case starting, pending, connected, denied, expired, cancelled, failed
        }

        public let id: String
        public let state: State
        public let endpoint: String
        public let userCode: String?
        public let expiresAt: Date?
        public let message: String?
        private let verificationURL: String?

        public var isOpen: Bool { state == .starting || state == .pending }

        /// Where the user approves the code. The host names it, so only a web
        /// page is accepted.
        public var approvalPage: URL? {
            guard let url = verificationURL.flatMap(URL.init(string:)), let host = url.host(), !host.isEmpty, url.user() == nil else { return nil }
            let isLoopback = ["localhost", "127.0.0.1", "::1"].contains(host)
            return url.scheme == "https" || (url.scheme == "http" && isLoopback) ? url : nil
        }

        private enum CodingKeys: String, CodingKey {
            case id, state, endpoint, message
            case userCode = "user_code", verificationURL = "verification_url", expiresAt = "expires_at"
        }
    }

    public let source: Source
    public let state: State
    public let endpoint: String?
    public let user: String?
    public let upstream: String?
    public let model: String?
    public let message: String?
    public let signIn: SignIn?

    private enum CodingKeys: String, CodingKey {
        case source, state, endpoint, user, upstream, model, message
        case signIn = "sign_in"
    }
}
