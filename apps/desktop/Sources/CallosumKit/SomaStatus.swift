import Foundation

/// A runtime's Soma configuration, on this Mac or a personal host. It never contains the token.
public struct SomaStatus: Sendable, Equatable, Decodable {
    public enum Source: String, Sendable, Decodable {
        case none
        /// A sign-in the runtime keeps.
        case connection
        /// Configured by the runtime's environment or settings files.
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
        public let mode: String?
        public let thumbprint: String?
        public let expiresAt: Date?
        public let message: String?
        private let verificationURL: String?
        private let completeURL: String?

        public var isOpen: Bool { state == .starting || state == .pending }

        /// Where the user approves the sign-in, with the code filled in if Soma
        /// offers that. The runtime names it, so only a page of the Soma server
        /// being connected is accepted.
        public var approvalPage: URL? { mode == "delegated" ? nil : (codePage ?? typingPage) }

        /// Whether the user has to type the code on the approval page.
        public var needsCodeTyped: Bool { codePage == nil }

        private var typingPage: URL? {
            guard let page = verificationURL.flatMap(SomaStatus.webPage), let server = SomaStatus.webPage(endpoint),
                  page.scheme == server.scheme, page.host()?.lowercased() == server.host()?.lowercased(), page.port == server.port
            else { return nil }
            return page
        }

        private var codePage: URL? {
            guard let typingPage, let userCode, let completeURL, completeURL == "\(typingPage.absoluteString)?user_code=\(userCode)" else { return nil }
            return URL(string: completeURL)
        }

        private enum CodingKeys: String, CodingKey {
            case id, state, endpoint, message, mode, thumbprint
            case userCode = "user_code", verificationURL = "verification_url", completeURL = "verification_url_complete", expiresAt = "expires_at"
        }
    }

    public let source: Source
    public let state: State
    public let endpoint: String?
    public let user: String?
    public let upstream: String?
    public let model: String?
    /// The effort sent with the default model; "default" sends none.
    public let effort: String?
    /// The settings layer the model and effort come from. A host from before
    /// account defaults names none.
    public let modelSource: String?
    public let effortSource: String?
    public let access: String?
    public let message: String?
    public internal(set) var signIn: SignIn?

    /// Whether the connection predates tokens limited to inference.
    public var hasFullAccess: Bool { access == "full" }
    /// Whether the runtime can follow the Soma account's default model.
    public var knowsAccountDefault: Bool { modelSource != nil }

    /// The model and effort chosen for this runtime, empty while it follows
    /// the account or its settings files.
    public var ownChoice: TurnModelChoice {
        guard modelSource == nil || modelSource == "connection" else { return .init() }
        return TurnModelChoice(upstream: upstream ?? "", model: model ?? "",
                               effort: effortSource == "connection" ? effort.flatMap(TurnModelChoice.Effort.init(rawValue:)) : nil)
    }

    /// The account's own page for its default model and connected applications.
    public var accountPage: URL? {
        endpoint.flatMap(Self.webPage)?.appending(path: "dashboard/settings")
    }

    /// `address` as a URL without a credential: https, or http on this computer.
    public static func webPage(_ address: String) -> URL? {
        guard let url = URL(string: address), let host = url.host(), !host.isEmpty,
              url.user() == nil, url.password() == nil, url.query() == nil, url.fragment() == nil else { return nil }
        let isLoopback = ["localhost", "127.0.0.1", "::1"].contains(host)
        return url.scheme == "https" || (url.scheme == "http" && isLoopback) ? url : nil
    }

    private enum CodingKeys: String, CodingKey {
        case source, state, endpoint, user, upstream, model, effort, access, message
        case modelSource = "model_source", effortSource = "effort_source", signIn = "sign_in"
    }
}
