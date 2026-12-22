import Foundation

/// A bot-mascot look. `chosen` is false for the runtime's default.
public struct AssistantAvatar: Sendable, Equatable, Hashable, Decodable {
    public var shape: String
    public var material: String
    public var color: String
    public var chosen: Bool
    public let name: String?
    public let body: Body?
    public let eyes: Eyes?

    public struct Body: Sendable, Hashable, Codable {
        public let path: String
    }

    public struct Eyes: Sendable, Hashable, Codable {
        public let x, y, spacing, scale: Double
    }

    public init(shape: String, material: String, color: String, chosen: Bool = true) {
        self.shape = shape
        self.material = material
        self.color = color
        self.chosen = chosen
        name = nil
        body = nil
        eyes = nil
    }

    /// The shapes and materials `callosum assistant avatar` accepts.
    public static let shapes = ["chat", "controller", "barbell", "lightbulb", "mug", "sprout", "watering-can"]
    public static let materials = ["flat", "fluffy", "glass", "matte", "metal", "soft"]

    private struct Custom: Codable {
        let name: String?
        let body: Body
        let eyes: Eyes
        let material: String
        let color: String
    }

    private init(_ custom: Custom) {
        shape = "custom"
        name = custom.name ?? "Custom"
        body = custom.body
        eyes = custom.eyes
        material = custom.material
        color = custom.color.lowercased()
        chosen = true
    }

    /// Proposals never supply identity, version, or persisted state.
    public static func proposal(_ source: String) -> Self? {
        guard source.utf8.count <= 8192,
              let fields = try? JSONSerialization.jsonObject(with: Data(source.utf8)) as? [String: Any],
              let material = fields["material"] as? String, materials.contains(material),
              let color = fields["color"] as? String, color.wholeMatch(of: /#[a-fA-F0-9]{6}/) != nil else { return nil }
        if let shape = fields["shape"] as? String, shapes.contains(shape), fields.count == 3 {
            return Self(shape: shape, material: material, color: color.lowercased())
        }
        guard Set(fields.keys).isSubset(of: ["name", "body", "eyes", "material", "color"]),
              fields["name"] == nil || fields["name"] is String,
              (fields["body"] as? [String: Any])?.count == 1,
              (fields["eyes"] as? [String: Any])?.count == 4,
              let custom = try? JSONDecoder().decode(Custom.self, from: Data(source.utf8)) else { return nil }
        let path = custom.body.path.trimmingCharacters(in: .whitespacesAndNewlines)
        guard custom.body.path.utf8.count <= 4096, path.first == "M", path.last == "Z",
              path.wholeMatch(of: /M[LQC0-9.,+eE\s-]+Z/) != nil,
              path.filter({ "MLQCZ".contains($0) }).count <= 128 else { return nil }
        return Self(custom)
    }

    func proposalJSON() throws -> String {
        guard let body, let eyes else { throw CommandError.invalidRequest("Missing custom avatar geometry") }
        let value = Custom(name: name, body: body, eyes: eyes, material: material, color: color)
        return String(decoding: try JSONEncoder().encode(value), as: UTF8.self)
    }
}
