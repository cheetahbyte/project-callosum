import CryptoKit
import Foundation
import Security

/// Soma's fixed RFC 9421 profile. Only the public key leaves Security.framework.
struct SomaRequestSigner {
    enum Failure: Error { case issuer, key, nonce, signature }

    private let key: SecKey
    let spki: Data

    init(key: SecKey) throws {
        guard let publicKey = SecKeyCopyPublicKey(key),
              let point = SecKeyCopyExternalRepresentation(publicKey, nil) as Data?,
              point.count == 65, point.first == 4 else { throw Failure.key }
        self.key = key
        spki = SomaCertificate.subjectPublicKeyInfo(point)
    }

    func request(issuer: URL, path: String, body: Data, now: Date = .now) throws -> URLRequest {
        guard let base = URLComponents(url: issuer, resolvingAgainstBaseURL: false),
              base.scheme == "https", let host = base.host, !host.isEmpty,
              base.user == nil, base.password == nil, base.query == nil, base.fragment == nil else {
            throw Failure.issuer
        }
        var nonce = Data(count: 32)
        let status = nonce.withUnsafeMutableBytes {
            SecRandomCopyBytes(kSecRandomDefault, $0.count, $0.baseAddress!)
        }
        guard status == errSecSuccess else { throw Failure.nonce }

        let url = issuer.appending(path: path)
        let digest = "sha-256=:\(Data(SHA256.hash(data: body)).base64EncodedString()):"
        let created = Int64(now.timeIntervalSince1970.rounded(.down))
        let params = #"("@method" "@target-uri" "content-digest");created=\#(created);nonce="\#(Self.base64URL(nonce))";keyid="\#(Self.base64URL(spki))";alg="ecdsa-p256-sha256";tag="soma-request-v1""#
        let signatureBase = Self.signatureBase(target: url, digest: digest, params: params)
        guard let der = SecKeyCreateSignature(key, .ecdsaSignatureMessageX962SHA256, signatureBase as CFData, nil) else {
            throw Failure.signature
        }
        let raw = try P256.Signing.ECDSASignature(derRepresentation: der as Data).rawRepresentation
        var request = URLRequest(url: url)
        request.httpMethod = "POST"
        request.httpBody = body
        request.setValue("application/json", forHTTPHeaderField: "Content-Type")
        request.setValue(digest, forHTTPHeaderField: "Content-Digest")
        request.setValue("soma=\(params)", forHTTPHeaderField: "Signature-Input")
        request.setValue("soma=:\(raw.base64EncodedString()):", forHTTPHeaderField: "Signature")
        return request
    }

    static func signatureBase(target: URL, digest: String, params: String) -> Data {
        Data("""
            "@method": POST
            "@target-uri": \(target.absoluteString)
            "content-digest": \(digest)
            "@signature-params": \(params)
            """.utf8)
    }

    private static func base64URL(_ data: Data) -> String {
        data.base64EncodedString().replacingOccurrences(of: "+", with: "-")
            .replacingOccurrences(of: "/", with: "_").replacingOccurrences(of: "=", with: "")
    }
}
