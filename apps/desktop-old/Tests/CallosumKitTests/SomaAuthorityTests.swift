@testable import CallosumKit
import CryptoKit
import Foundation
import Security
import Testing

struct SomaAuthorityTests {
    @Test func oldRegistrationsStayDirectAndProxyOptInPersists() throws {
        let old = Data(#"{"issuer":"https://soma.example","browser":"https://soma.example","user":"person","registrationID":"abc"}"#.utf8)
        let direct = try JSONDecoder().decode(SomaAuthoritySettings.self, from: old)
        #expect(!direct.proxyMode)
        let proxy = SomaAuthoritySettings(issuer: direct.issuer, browser: direct.browser, user: direct.user,
                                          registrationID: direct.registrationID, proxyMode: true)
        let restored = try JSONDecoder().decode(SomaAuthoritySettings.self, from: JSONEncoder().encode(proxy))
        #expect(restored.proxyMode)
        #expect(restored == proxy)
        #expect(restored != direct)
    }

    @Test func certificateContainsTheExpectedP256PublicKeyAndSignature() throws {
        let key = try P256.Signing.PrivateKey(rawRepresentation: Data(repeating: 0, count: 31) + Data([1]))
        let spki = SomaCertificate.subjectPublicKeyInfo(key.publicKey.x963Representation)
        #expect(spki == key.publicKey.derRepresentation)
        #expect(SomaCertificate.thumbprint(spki) == "sha256:5cd252fb0ce8932436faf8ccd1040981b89ee4ad6b9fe9e2a2b7e71aacb27cd3")
        var signed = Data()
        var signature = Data()
        let der = try SomaCertificate.encode(spki: spki, now: .now) {
            signed = $0
            signature = try key.signature(for: $0).derRepresentation
            return signature
        }
        let certificate = try #require(SecCertificateCreateWithData(nil, der as CFData))
        let publicKey = try #require(SecCertificateCopyKey(certificate))
        #expect(SecKeyCopyExternalRepresentation(publicKey, nil) as Data? == key.publicKey.x963Representation)
        #expect(SecKeyVerifySignature(publicKey, .ecdsaSignatureMessageX962SHA256, signed as CFData, signature as CFData, nil))
        #expect(der.suffix(signature.count) == signature)
    }

    @MainActor @Test func unsignedTestProcessCannotUseTheAuthorityStore() {
        let authority = ProtectedSomaAuthority()
        #expect(authority.unavailableReason != nil)
        #expect(authority.settings == nil)
    }
}

extension SomaAuthorityTests {
    @MainActor @Test func registrationUsesOnlyTrustedBrowserBaseAndUserCode() throws {
        let response = Data(#"{"thumbprint":"key","device_code":"private","interval":2,"expires_in":600,"user_code":"BCDF-2345"}"#.utf8)
        let grant = try JSONDecoder().decode(ProtectedSomaAuthority.DeviceGrant.self, from: response)
        let browser = try #require(URL(string: "https://browser.example/soma"))
        #expect(grant.approvalPage(browser: browser)?.absoluteString == "https://browser.example/soma/oauth/device?user_code=BCDF-2345")
        let invalid = Data(#"{"thumbprint":"key","device_code":"private","interval":2,"expires_in":600,"user_code":"BCDF-2345&next=evil","verification_uri_complete":"https://evil.example"}"#.utf8)
        let bad = try JSONDecoder().decode(ProtectedSomaAuthority.DeviceGrant.self, from: invalid)
        #expect(bad.approvalPage(browser: browser) == nil)
    }
}
