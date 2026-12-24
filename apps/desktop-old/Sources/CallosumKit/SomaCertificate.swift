import CryptoKit
import Foundation

/// The self-signed leaf is only a TLS public-key container.
enum SomaCertificate {
    static func subjectPublicKeyInfo(_ point: Data) -> Data {
        let algorithm = Data([0x30, 0x13, 0x06, 0x07, 0x2a, 0x86, 0x48, 0xce, 0x3d, 0x02, 0x01,
                              0x06, 0x08, 0x2a, 0x86, 0x48, 0xce, 0x3d, 0x03, 0x01, 0x07])
        return der(0x30, algorithm + der(0x03, Data([0]) + point))
    }

    static func thumbprint(_ spki: Data) -> String {
        "sha256:" + SHA256.hash(data: spki).map { String(format: "%02x", $0) }.joined()
    }

    static func encode(spki: Data, now: Date, sign: (Data) throws -> Data) rethrows -> Data {
        let algorithm = Data([0x30, 0x0a, 0x06, 0x08, 0x2a, 0x86, 0x48, 0xce, 0x3d, 0x04, 0x03, 0x02])
        let name = der(0x30, der(0x31, der(0x30, Data([0x06, 0x03, 0x55, 0x04, 0x03])
            + der(0x0c, Data("Callosum Soma Authority".utf8)))))
        let formatter = DateFormatter()
        formatter.locale = Locale(identifier: "en_US_POSIX")
        formatter.timeZone = TimeZone(secondsFromGMT: 0)
        formatter.dateFormat = "yyyyMMddHHmmss'Z'"
        let validity = der(0x30, der(0x18, Data(formatter.string(from: now.addingTimeInterval(-3600)).utf8))
            + der(0x18, Data(formatter.string(from: now.addingTimeInterval(10 * 365 * 86400)).utf8)))
        var serial = UUID().uuid
        var bytes = withUnsafeBytes(of: &serial) { Data($0) }
        bytes[0] = (bytes[0] & 0x7f) | 0x01
        let tbs = der(0x30, der(0x02, bytes) + algorithm + name + validity + name + spki)
        return der(0x30, tbs + algorithm + der(0x03, Data([0]) + (try sign(tbs))))
    }

    private static func der(_ tag: UInt8, _ content: Data) -> Data {
        var size = content.count
        if size < 128 { return Data([tag, UInt8(size)]) + content }
        var length: [UInt8] = []
        while size > 0 {
            length.insert(UInt8(size & 0xff), at: 0)
            size >>= 8
        }
        return Data([tag, 0x80 | UInt8(length.count)] + length) + content
    }
}
