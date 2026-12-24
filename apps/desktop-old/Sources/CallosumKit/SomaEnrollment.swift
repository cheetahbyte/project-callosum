import Foundation

/// The public details of one pending inference grant. The host keeps the device code.
public struct SomaEnrollment: Decodable, Equatable, Sendable {
    public let id: String
    public let approvalID: String
    public let thumbprint: String
    public let expiresAt: Date
    public let credentialExpiresAt: Int64

    enum CodingKeys: String, CodingKey {
        case id, thumbprint, approvalID = "approval_id", expiresAt = "expires_at", credentialExpiresAt = "credential_expires_at"
    }
}
