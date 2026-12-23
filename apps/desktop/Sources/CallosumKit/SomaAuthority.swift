import AppKit
import AuthenticationServices
import CryptoKit
import Foundation
import LocalAuthentication
import Security

public struct SomaAuthoritySettings: Codable, Equatable, Sendable {
    public let issuer: URL
    public let browser: URL
    public let user: String
    public let registrationID: String
    private let requestProof: Bool?
    public var proxyMode: Bool { requestProof == true }

    public init(issuer: URL, browser: URL, user: String, registrationID: String, proxyMode: Bool = false) {
        self.issuer = issuer
        self.browser = browser
        self.user = user
        self.registrationID = registrationID
        self.requestProof = proxyMode ? true : nil
    }
}

@MainActor public protocol SomaAuthority {
    var unavailableReason: String? { get }
    var settings: SomaAuthoritySettings? { get }
    func saveCommitment(_ thumbprint: String?, address: String, credential: Data) throws
    func commitment(address: String, credential: Data) -> String?
    func approve(_ enrollment: SomaEnrollment, for settings: SomaAuthoritySettings, hostTitle: String, address: String) async throws
}

@MainActor public final class ProtectedSomaAuthority: SomaAuthority {
    private struct Registration: Codable {
        let settings: SomaAuthoritySettings
        let label: String
    }

    private struct Commitment: Codable {
        let thumbprint: String
        let credentialDigest: Data
    }

    private let group: String?
    public let unavailableReason: String?
    private var bootstrapping = false

    public init() {
        group = Self.accessGroup()
        unavailableReason = if group == nil {
            "Soma approvals require a signed, hardened Callosum app with protected keychain access."
        } else if !SecureEnclave.isAvailable {
            "The Secure Enclave is not available on this Mac."
        } else { nil }
    }

    private static func accessGroup() -> String? {
        var code: SecCode?
        var staticCode: SecStaticCode?
        var info: CFDictionary?
        guard SecCodeCopySelf([], &code) == errSecSuccess, let code,
              SecCodeCheckValidity(code, [], nil) == errSecSuccess,
              SecCodeCopyStaticCode(code, [], &staticCode) == errSecSuccess, let staticCode,
              SecCodeCopySigningInformation(staticCode, SecCSFlags(rawValue: kSecCSSigningInformation), &info) == errSecSuccess,
              let fields = info as? [String: Any],
              let flags = fields[kSecCodeInfoFlags as String] as? UInt32,
              flags & 0x2 == 0, flags & 0x10000 != 0, // CS_ADHOC and CS_RUNTIME
              let team = fields[kSecCodeInfoTeamIdentifier as String] as? String, !team.isEmpty,
              let task = SecTaskCreateFromSelf(nil) else { return nil }
        let group = "\(team).CallosumDesktop.soma-authority"
        let groups = SecTaskCopyValueForEntitlement(task, "keychain-access-groups" as CFString, nil) as? [String]
        return groups?.contains(group) == true ? group : nil
    }

    public var settings: SomaAuthoritySettings? { registration?.settings }

    private var registration: Registration? {
        guard let data = try? read(item("registration")) as? Data else { return nil }
        return try? JSONDecoder().decode(Registration.self, from: data)
    }

    public func saveCommitment(_ thumbprint: String?, address: String, credential: Data) throws {
        guard unavailableReason == nil else { return }
        let query = item("host:\(address)")
        if let thumbprint {
            let value = Commitment(thumbprint: thumbprint, credentialDigest: Data(SHA256.hash(data: credential)))
            try save(try JSONEncoder().encode(value), query: query)
        } else {
            let status = SecItemDelete(query as CFDictionary)
            guard status == errSecSuccess || status == errSecItemNotFound else { throw Failure.storage }
        }
    }

    public func commitment(address: String, credential: Data) -> String? {
        guard let data = try? read(item("host:\(address)")) as? Data,
              let value = try? JSONDecoder().decode(Commitment.self, from: data),
              value.credentialDigest == Data(SHA256.hash(data: credential)) else { return nil }
        return value.thumbprint
    }

    public func enable(issuer: String, browser: String, proxyMode: Bool = false, anchor: ASPresentationAnchor) async throws {
        guard unavailableReason == nil, !bootstrapping, registration == nil else { throw Failure.unavailable }
        guard let issuer = Self.base(issuer), issuer.scheme == "https", let browser = Self.base(browser) else { throw Failure.address }
        bootstrapping = true
        defer { bootstrapping = false }
        let context = LAContext()
        defer { context.invalidate() }
        try await presence(context, reason: "Enable Soma approvals at \(issuer.absoluteString)")
        let label = "Callosum Soma Authority \(UUID().uuidString)"
        var saved = false
        defer {
            if !saved {
                SecItemDelete(keyQuery(label) as CFDictionary)
                SecItemDelete(certificateQuery(label) as CFDictionary)
            }
        }
        let key = try createKey(label, context: context)
        let spki = try SomaRequestSigner(key: key).spki
        if !proxyMode { try saveCertificate(label, key: key, spki: spki) }
        let thumbprint = SomaCertificate.thumbprint(spki)
        let (body, status) = try await post(label, context: context, proxyMode: proxyMode, issuer, "oauth/device/register", [
            "role": "enroll", "client_id": "callosum", "label": "Callosum for Mac", "credential_expires_at": 0,
        ])
        guard status == 200, let start = try? JSONDecoder().decode(DeviceGrant.self, from: body),
              start.thumbprint == thumbprint, let page = start.approvalPage(browser: browser),
              start.interval > 0, start.interval <= 900, start.expiresIn > 0, start.expiresIn <= 3600 else { throw Failure.bootstrap }
        let deadline = ContinuousClock.now + .seconds(start.expiresIn)
        let login = BrowserLogin(anchor: anchor, page: page)
        try login.start()
        defer { login.cancel() }
        var interval = start.interval
        while ContinuousClock.now < deadline {
            try await Task.sleep(until: min(deadline, .now + .seconds(interval)), clock: .continuous)
            try Task.checkCancellation()
            guard !login.closed else { throw CancellationError() }
            guard ContinuousClock.now < deadline else { break }
            let (body, status) = try await post(label, context: context, proxyMode: proxyMode, issuer, "oauth/device/complete", ["device_code": start.deviceCode])
            try Task.checkCancellation()
            if status == 200 {
                guard let done = try? JSONDecoder().decode(Registered.self, from: body), done.role == "enroll",
                      done.thumbprint == thumbprint, !done.user.isEmpty, !done.registrationID.isEmpty else { throw Failure.bootstrap }
                let settings = SomaAuthoritySettings(issuer: issuer, browser: browser, user: done.user, registrationID: done.registrationID, proxyMode: proxyMode)
                try save(try JSONEncoder().encode(Registration(settings: settings, label: label)), query: item("registration"))
                saved = true
                return
            }
            switch (try? JSONDecoder().decode(OAuthError.self, from: body))?.error {
            case "authorization_pending": continue
            case "slow_down": interval += 5
            case "access_denied": throw CancellationError()
            default: throw Failure.bootstrap
            }
        }
        throw Failure.expired
    }

    public func approve(_ enrollment: SomaEnrollment, for settings: SomaAuthoritySettings, hostTitle: String, address: String) async throws {
        guard let registration, registration.settings == settings else { throw Failure.unavailable }
        let context = LAContext()
        defer { context.invalidate() }
        try await presence(context, reason: "Allow \(settings.user) to grant inference access to \(hostTitle) (\(address)), key \(enrollment.thumbprint)")
        guard self.settings == settings, Date.now < enrollment.expiresAt else { throw Failure.expired }
        let (session, request) = try preparePost(registration.label, context: context, proxyMode: settings.proxyMode,
                                                 settings.issuer, "oauth/enroll", [
            "approval_id": enrollment.approvalID, "thumbprint": enrollment.thumbprint,
            "credential_expires_at": enrollment.credentialExpiresAt,
        ])
        defer { session.invalidateAndCancel() }
        let status: Int
        do { (_, status) = try await send(request, over: session) }
        catch { throw Failure.uncertain }
        guard status == 204 else { throw status >= 500 ? Failure.uncertain : Failure.refused }
    }

    private func presence(_ context: LAContext, reason: String) async throws {
        let accepted: Bool
        do { accepted = try await context.evaluatePolicy(.deviceOwnerAuthentication, localizedReason: reason) }
        catch { throw CancellationError() }
        guard accepted else { throw CancellationError() }
        try Task.checkCancellation()
    }

    private static func base(_ value: String) -> URL? {
        guard let url = SomaStatus.webPage(value.trimmingCharacters(in: .whitespacesAndNewlines)),
              var parts = URLComponents(url: url, resolvingAgainstBaseURL: false),
              !parts.path.split(separator: "/").contains(where: { $0 == "." || $0 == ".." }) else { return nil }
        parts.host = parts.host?.lowercased()
        if parts.port == (parts.scheme == "https" ? 443 : 80) { parts.port = nil }
        while parts.percentEncodedPath.hasSuffix("/") { parts.percentEncodedPath.removeLast() }
        return parts.url
    }

    private func item(_ account: String) -> [String: Any] {
        query(kSecClassGenericPassword, [kSecAttrService as String: "Callosum Soma Authority", kSecAttrAccount as String: account])
    }

    private func keyQuery(_ label: String) -> [String: Any] {
        query(kSecClassKey, [kSecAttrApplicationTag as String: Data(label.utf8), kSecAttrKeyType as String: kSecAttrKeyTypeECSECPrimeRandom,
                             kSecAttrKeyClass as String: kSecAttrKeyClassPrivate])
    }

    private func certificateQuery(_ label: String) -> [String: Any] {
        query(kSecClassCertificate, [kSecAttrLabel as String: label])
    }

    private func query(_ kind: CFString, _ fields: [String: Any]) -> [String: Any] {
        var result = fields
        result[kSecClass as String] = kind
        result[kSecUseDataProtectionKeychain as String] = true
        result[kSecAttrAccessGroup as String] = group
        return result
    }

    private func read(_ query: [String: Any], reference: Bool = false) throws -> AnyObject {
        guard unavailableReason == nil else { throw Failure.unavailable }
        var query = query
        query[(reference ? kSecReturnRef : kSecReturnData) as String] = true
        var value: CFTypeRef?
        guard SecItemCopyMatching(query as CFDictionary, &value) == errSecSuccess, let value else { throw Failure.storage }
        return value
    }

    private func save(_ data: Data, query: [String: Any]) throws {
        guard unavailableReason == nil else { throw Failure.unavailable }
        let attributes: [String: Any] = [kSecValueData as String: data, kSecAttrAccessible as String: kSecAttrAccessibleWhenUnlockedThisDeviceOnly]
        let status = SecItemUpdate(query as CFDictionary, attributes as CFDictionary)
        if status == errSecSuccess { return }
        guard status == errSecItemNotFound,
              SecItemAdd(query.merging(attributes) { _, value in value } as CFDictionary, nil) == errSecSuccess else { throw Failure.storage }
    }

    private func createKey(_ label: String, context: LAContext) throws -> SecKey {
        guard let group, let access = SecAccessControlCreateWithFlags(nil, kSecAttrAccessibleWhenUnlockedThisDeviceOnly,
                                                                      [.privateKeyUsage, .userPresence], nil) else { throw Failure.storage }
        let attributes: [String: Any] = [
            kSecAttrKeyType as String: kSecAttrKeyTypeECSECPrimeRandom, kSecAttrKeySizeInBits as String: 256,
            kSecAttrTokenID as String: kSecAttrTokenIDSecureEnclave, kSecUseDataProtectionKeychain as String: true,
            kSecUseAuthenticationContext as String: context,
            kSecPrivateKeyAttrs as String: [
                kSecAttrIsPermanent as String: true, kSecAttrApplicationTag as String: Data(label.utf8),
                kSecAttrAccessGroup as String: group, kSecAttrAccessControl as String: access,
            ],
        ]
        guard let key = SecKeyCreateRandomKey(attributes as CFDictionary, nil) else { throw Failure.storage }
        return key
    }

    private func saveCertificate(_ label: String, key: SecKey, spki: Data) throws {
        let der = try SomaCertificate.encode(spki: spki, now: .now) { tbs in
            guard let signature = SecKeyCreateSignature(key, .ecdsaSignatureMessageX962SHA256, tbs as CFData, nil) else { throw Failure.storage }
            return signature as Data
        }
        guard let certificate = SecCertificateCreateWithData(nil, der as CFData) else { throw Failure.storage }
        var item = certificateQuery(label)
        item[kSecValueRef as String] = certificate
        item[kSecAttrAccessible as String] = kSecAttrAccessibleWhenUnlockedThisDeviceOnly
        guard SecItemAdd(item as CFDictionary, nil) == errSecSuccess else { throw Failure.storage }
    }

    private func preparePost(_ label: String, context: LAContext, proxyMode: Bool,
                             _ issuer: URL, _ path: String, _ body: [String: Any]) throws -> (URLSession, URLRequest) {
        var query = keyQuery(label)
        query[kSecUseAuthenticationContext as String] = context
        let value = try read(query, reference: true)
        guard CFGetTypeID(value) == SecKeyGetTypeID() else { throw Failure.storage }
        let key = value as! SecKey
        let payload = try JSONSerialization.data(withJSONObject: body)
        let identity: SecIdentity?
        let request: URLRequest
        if proxyMode {
            identity = nil
            request = try SomaRequestSigner(key: key).request(issuer: issuer, path: path, body: payload)
        } else {
            let certificate = try read(certificateQuery(label), reference: true)
            guard CFGetTypeID(certificate) == SecCertificateGetTypeID(),
                  let directIdentity = SecIdentityCreate(nil, certificate as! SecCertificate, key) else { throw Failure.storage }
            identity = directIdentity
            var direct = URLRequest(url: issuer.appending(path: path))
            direct.httpMethod = "POST"
            direct.setValue("application/json", forHTTPHeaderField: "Content-Type")
            direct.httpBody = payload
            request = direct
        }
        let config = URLSessionConfiguration.ephemeral
        config.tlsMinimumSupportedProtocolVersion = .TLSv13
        config.httpShouldSetCookies = false
        config.httpCookieStorage = nil
        config.urlCache = nil
        config.urlCredentialStorage = nil
        config.timeoutIntervalForRequest = 15
        config.timeoutIntervalForResource = 20
        return (URLSession(configuration: config, delegate: AuthoritySession(identity), delegateQueue: nil), request)
    }

    private func post(_ label: String, context: LAContext, proxyMode: Bool,
                      _ issuer: URL, _ path: String, _ body: [String: Any]) async throws -> (Data, Int) {
        let (session, request) = try preparePost(label, context: context, proxyMode: proxyMode, issuer, path, body)
        defer { session.invalidateAndCancel() }
        return try await send(request, over: session)
    }

    private func send(_ request: URLRequest, over session: URLSession) async throws -> (Data, Int) {
        do {
            let (data, response) = try await session.data(for: request)
            guard let response = response as? HTTPURLResponse else { throw Failure.network }
            return (data, response.statusCode)
        } catch is CancellationError { throw CancellationError() }
        catch { throw Failure.network }
    }

    private enum Failure: String, LocalizedError {
        case unavailable = "Protected Soma approvals are unavailable."
        case address = "Enter Soma’s direct HTTPS address and its separate browser address."
        case storage = "The protected Soma keychain item could not be used."
        case bootstrap = "Soma didn’t complete setup. Check Connected Apps before starting again."
        case expired = "The Soma approval expired."
        case network = "Couldn’t reach Soma securely. Check Connected Apps before starting again."
        case uncertain = "Soma did not confirm approval. Check Connected Apps before starting again."
        case refused = "Soma did not accept the approval."
        var errorDescription: String? { rawValue }
    }

    struct DeviceGrant: Decodable {
        let thumbprint: String
        let interval: Int
        let expiresIn: Int
        let deviceCode: String
        let userCode: String

        func approvalPage(browser: URL) -> URL? {
            guard !deviceCode.isEmpty, userCode.wholeMatch(of: /[A-Z2-9]{4}-[A-Z2-9]{4}/) != nil else { return nil }
            return browser.appending(path: "oauth/device").appending(queryItems: [URLQueryItem(name: "user_code", value: userCode)])
        }

        enum CodingKeys: String, CodingKey {
            case thumbprint, interval, expiresIn = "expires_in", deviceCode = "device_code", userCode = "user_code"
        }
    }

    private struct Registered: Decodable {
        let user: String
        let role: String
        let thumbprint: String
        let registrationID: String
        enum CodingKeys: String, CodingKey { case user, role, thumbprint, registrationID = "registration_id" }
    }

    private struct OAuthError: Decodable { let error: String }

    private final class AuthoritySession: NSObject, URLSessionTaskDelegate, @unchecked Sendable {
        let identity: SecIdentity?
        init(_ identity: SecIdentity?) { self.identity = identity }

        func urlSession(_ session: URLSession, didReceive challenge: URLAuthenticationChallenge,
                        completionHandler: @escaping @Sendable (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
            authenticate(challenge, completionHandler: completionHandler)
        }

        func urlSession(_ session: URLSession, task: URLSessionTask, didReceive challenge: URLAuthenticationChallenge,
                        completionHandler: @escaping @Sendable (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
            authenticate(challenge, completionHandler: completionHandler)
        }

        private func authenticate(_ challenge: URLAuthenticationChallenge,
                                  completionHandler: (URLSession.AuthChallengeDisposition, URLCredential?) -> Void) {
            if let identity, challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodClientCertificate,
               challenge.previousFailureCount == 0 {
                completionHandler(.useCredential, URLCredential(identity: identity, certificates: nil, persistence: .none))
            } else if challenge.protectionSpace.authenticationMethod == NSURLAuthenticationMethodServerTrust {
                completionHandler(.performDefaultHandling, nil)
            } else {
                completionHandler(.cancelAuthenticationChallenge, nil)
            }
        }

        func urlSession(_ session: URLSession, task: URLSessionTask, willPerformHTTPRedirection response: HTTPURLResponse,
                        newRequest request: URLRequest, completionHandler: @escaping @Sendable (URLRequest?) -> Void) {
            completionHandler(nil)
        }
    }

    @MainActor private final class BrowserLogin: NSObject, ASWebAuthenticationPresentationContextProviding {
        private let anchor: ASPresentationAnchor
        private let page: URL
        private var session: ASWebAuthenticationSession?
        private(set) var closed = false

        init(anchor: ASPresentationAnchor, page: URL) { self.anchor = anchor; self.page = page }

        func start() throws {
            let session = ASWebAuthenticationSession(url: page, callback: .customScheme("callosum-soma-enrollment")) { [weak self] _, _ in
                Task { @MainActor in self?.closed = true }
            }
            session.presentationContextProvider = self
            session.prefersEphemeralWebBrowserSession = true
            guard session.start() else { throw Failure.bootstrap }
            self.session = session
        }

        func cancel() { session?.cancel() }
        func presentationAnchor(for session: ASWebAuthenticationSession) -> ASPresentationAnchor { anchor }
    }
}
