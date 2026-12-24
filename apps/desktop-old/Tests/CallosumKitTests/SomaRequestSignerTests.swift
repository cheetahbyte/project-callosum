@testable import CallosumKit
import CryptoKit
import Foundation
import Security
import Testing

struct SomaRequestSignerTests {
    @Test(arguments: ["oauth/device/register", "oauth/device/complete", "oauth/enroll"])
    func signsEachAuthorityPost(path: String) throws {
        let key = try makeKey()
        let signer = try SomaRequestSigner(key: key)
        let issuer = try #require(URL(string: "https://soma.example:8443/team%20space"))
        let body = Data("{}".utf8)
        let request = try signer.request(issuer: issuer, path: path, body: body,
                                         now: Date(timeIntervalSince1970: 1_800_000_000.75))
        let target = "https://soma.example:8443/team%20space/\(path)"
        #expect(request.url?.absoluteString == target)
        #expect(request.httpMethod == "POST")
        #expect(request.httpBody == body)
        #expect(request.value(forHTTPHeaderField: "Authorization") == nil)
        let digest = "sha-256=:RBNvo1WzZ4oRRq0W9+hknpT7T8If536DEMBg9hyq/4o=:"
        #expect(request.value(forHTTPHeaderField: "Content-Digest") == digest)

        let input = try #require(request.value(forHTTPHeaderField: "Signature-Input"))
        let parsed = try #require(input.wholeMatch(of: /soma=\("@method" "@target-uri" "content-digest"\);created=1800000000;nonce="([A-Za-z0-9_-]{43})";keyid="([A-Za-z0-9_-]+)";alg="ecdsa-p256-sha256";tag="soma-request-v1"/))
        let publicKey = try #require(SecKeyCopyPublicKey(key))
        let point = try #require(SecKeyCopyExternalRepresentation(publicKey, nil) as Data?)
        let verifier = try P256.Signing.PublicKey(x963Representation: point)
        let keyID = parsed.2.replacingOccurrences(of: "-", with: "+").replacingOccurrences(of: "_", with: "/")
        #expect(Data(base64Encoded: keyID + String(repeating: "=", count: (4 - keyID.count % 4) % 4)) == verifier.derRepresentation)
        let second = try signer.request(issuer: issuer, path: path, body: body)
        #expect(second.value(forHTTPHeaderField: "Signature-Input")?.contains("nonce=\"\(parsed.1)\"") == false)

        let field = try #require(request.value(forHTTPHeaderField: "Signature"))
        let wire = try #require(field.wholeMatch(of: /soma=:([A-Za-z0-9+\/]{86}==):/))
        let raw = try #require(Data(base64Encoded: String(wire.1)))
        let signature = try P256.Signing.ECDSASignature(rawRepresentation: raw)
        let signatureBase = "\"@method\": POST\n\"@target-uri\": \(target)\n\"content-digest\": \(digest)\n\"@signature-params\": \(input.dropFirst(5))"
        #expect(verifier.isValidSignature(signature, for: Data(signatureBase.utf8)))
    }

    @Test(arguments: ["http://soma.example", "https://soma.example?alternate=1", "https://soma.example#fragment", "https://user:password@soma.example"])
    func rejectsNonHTTPSOrAmbiguousIssuer(address: String) throws {
        let signer = try SomaRequestSigner(key: makeKey())
        let issuer = try #require(URL(string: address))
        #expect(throws: SomaRequestSigner.Failure.self) {
            try signer.request(issuer: issuer, path: "oauth/enroll", body: Data())
        }
    }

    @Test func swiftSignatureBaseVerifiesSomaGoClientVector() throws {
        // Captured from Soma's NewSigningTransport with POST /oauth/enroll and body {}.
        let target = try #require(URL(string: "https://soma.example/oauth/enroll"))
        let digest = "sha-256=:RBNvo1WzZ4oRRq0W9+hknpT7T8If536DEMBg9hyq/4o=:"
        let keyID = "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEaxfR8uEsQkf4vOblY6RA8ncDfYEt6zOg9KE5RdiYwpZP40Li_hp_m47n60p8D54WK84zV2sxXs7LtkBoN79R9Q"
        let params = #"("@method" "@target-uri" "content-digest");created=1798031145;nonce="jW1mYDyuovDNJ0hakGp40fs6c7dPQBaLxvWB7ANHMUw";keyid="\#(keyID)";alg="ecdsa-p256-sha256";tag="soma-request-v1""#
        let spki = try #require(Data(base64Encoded: keyID.replacingOccurrences(of: "_", with: "/") + "=="))
        let raw = try #require(Data(base64Encoded: "yeGq5VBQtloAVP0Hjzu0eJDbke6IFmNi3Cs2iebH8rqKDr/Qv3ayTF6Qg8dDBUgc2GVYZFAJTG3mKC5EMA4JOg=="))
        let key = try P256.Signing.PublicKey(derRepresentation: spki)
        let signature = try P256.Signing.ECDSASignature(rawRepresentation: raw)
        #expect(key.isValidSignature(signature, for: SomaRequestSigner.signatureBase(target: target, digest: digest, params: params)))
    }

    private func makeKey() throws -> SecKey {
        try #require(SecKeyCreateRandomKey([
            kSecAttrKeyType as String: kSecAttrKeyTypeECSECPrimeRandom,
            kSecAttrKeySizeInBits as String: 256,
        ] as CFDictionary, nil))
    }
}
