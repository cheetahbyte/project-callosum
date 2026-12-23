import Foundation
import Security

/// Where this Mac keeps the credentials of its personal hosts.
public protocol HostCredentialStore: Sendable {
    /// The addresses of the paired hosts, sorted. Reads no secret.
    func addresses() throws -> [String]
    func credential(for address: String) throws -> Data
    /// Saves the enrollment, replacing an earlier one for the same address.
    func save(_ enrollment: HostEnrollment) throws
    func remove(_ address: String) throws
}

/// Keeps each credential as a generic password in the user's Keychain.
public struct KeychainHostCredentials: HostCredentialStore, @unchecked Sendable {
    private static let service = "CallosumDesktop.personal-host"
    private let keychain: SecKeychain?

    /// Uses the default keychain unless another one is given.
    public init(keychain: SecKeychain? = nil) { self.keychain = keychain }

    public func addresses() throws -> [String] {
        var query = query()
        query[kSecMatchLimit] = kSecMatchLimitAll
        query[kSecReturnAttributes] = true
        var found: CFTypeRef?
        let status = SecItemCopyMatching(query as CFDictionary, &found)
        if status == errSecItemNotFound { return [] }
        try Self.check(status)
        let items = found as? [[CFString: Any]] ?? []
        return items.compactMap { $0[kSecAttrAccount] as? String }.sorted()
    }

    public func credential(for address: String) throws -> Data {
        var query = query(address)
        query[kSecReturnData] = true
        var found: CFTypeRef?
        try Self.check(SecItemCopyMatching(query as CFDictionary, &found))
        guard let data = found as? Data else { throw KeychainError(status: errSecDecode) }
        return data
    }

    public func save(_ enrollment: HostEnrollment) throws {
        let secret: [CFString: Any] = [kSecValueData: enrollment.data]
        let status = SecItemUpdate(query(enrollment.address) as CFDictionary, secret as CFDictionary)
        guard status == errSecItemNotFound else { return try Self.check(status) }
        var item: [CFString: Any] = [
            kSecClass: kSecClassGenericPassword, kSecAttrService: Self.service, kSecAttrAccount: enrollment.address,
            kSecAttrLabel: "Callosum: \(enrollment.address)", kSecValueData: enrollment.data,
        ]
        if let keychain { item[kSecUseKeychain] = keychain }
        try Self.check(SecItemAdd(item as CFDictionary, nil))
    }

    public func remove(_ address: String) throws {
        let status = SecItemDelete(query(address) as CFDictionary)
        if status != errSecItemNotFound { try Self.check(status) }
    }

    private func query(_ address: String? = nil) -> [CFString: Any] {
        var query: [CFString: Any] = [kSecClass: kSecClassGenericPassword, kSecAttrService: Self.service]
        if let address { query[kSecAttrAccount] = address }
        if let keychain { query[kSecMatchSearchList] = [keychain] }
        return query
    }

    private static func check(_ status: OSStatus) throws {
        if status != errSecSuccess { throw KeychainError(status: status) }
    }
}

private struct KeychainError: LocalizedError {
    let status: OSStatus

    var errorDescription: String? {
        "Keychain: \(SecCopyErrorMessageString(status, nil) as String? ?? "error \(status)")"
    }
}
