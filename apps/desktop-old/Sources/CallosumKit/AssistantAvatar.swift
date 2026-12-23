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
    /// Set for a Bot Mascot v2 definition, with the fields below. `id` names the art, never an assistant.
    public let version: Int?
    public let id: String?
    public let palette: [String: String]?
    public let features: [Feature]?
    public let mouth: Mouth?

    public struct Body: Sendable, Hashable, Codable {
        public let path: String
    }

    public struct Eyes: Sendable, Hashable, Codable {
        public let x, y, spacing, scale: Double
    }

    public struct Feature: Sendable, Hashable, Codable {
        public let id, path, fill: String
        public let raise: Double?
    }

    public struct Mouth: Sendable, Hashable, Codable {
        public let x, y, width: Double
    }

    public init(shape: String, material: String, color: String, chosen: Bool = true) {
        self.shape = shape
        self.material = material
        self.color = color
        self.chosen = chosen
        name = nil
        body = nil
        eyes = nil
        version = nil
        id = nil
        palette = nil
        features = nil
        mouth = nil
    }

    /// The shapes and materials `callosum assistant avatar` accepts.
    public static let shapes = ["chat", "controller", "barbell", "lightbulb", "mug", "sprout", "watering-can"]
    public static let materials = ["flat", "fluffy", "glass", "matte", "metal", "soft"]

    /// A custom proposal. The runtime saves these fields, so none may get lost here.
    private struct Custom: Codable {
        var version: Int?
        var id, name: String?
        let body: Body
        let eyes: Eyes
        var palette: [String: String]?
        var features: [Feature]?
        var mouth: Mouth?
        var material, color: String?
    }

    private init(_ custom: Custom, material: String, color: String) {
        shape = "custom"
        name = custom.name ?? "Custom"
        body = custom.body
        eyes = custom.eyes
        version = custom.version
        id = custom.id
        palette = custom.palette
        features = custom.features
        mouth = custom.mouth
        self.material = material
        self.color = color.lowercased()
        chosen = true
    }

    /// Reads an `avatar` block: a preset, unversioned geometry, or a Bot Mascot v2 definition.
    /// None of them can name an assistant or supply persisted state.
    public static func proposal(_ source: String) -> Self? {
        guard source.utf8.count <= 8192,
              let fields = try? JSONSerialization.jsonObject(with: Data(source.utf8)) as? [String: Any] else { return nil }
        if fields["version"] != nil { return definition(fields, source) }
        guard let material = fields["material"] as? String, materials.contains(material),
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
        return Self(custom, material: material, color: color)
    }

    /// Checks fields and types only. The renderer checks the art when it draws the preview, and the
    /// runtime before it saves.
    private static func definition(_ fields: [String: Any], _ source: String) -> Self? {
        func has(_ value: Any?, _ required: Set<String>, optional: Set<String> = []) -> Bool {
            guard let object = value as? [String: Any], !object.values.contains(where: { $0 is NSNull }) else { return false }
            return required.isSubset(of: object.keys) && required.union(optional).isSuperset(of: object.keys)
        }
        guard has(fields, ["version", "id", "name", "body", "eyes"], optional: ["palette", "features", "mouth", "material", "color"]),
              has(fields["body"], ["path"]), has(fields["eyes"], ["x", "y", "spacing", "scale"]),
              fields["mouth"] == nil || has(fields["mouth"], ["x", "y", "width"]),
              (fields["features"] as? [Any] ?? []).allSatisfy({ has($0, ["id", "path", "fill"], optional: ["raise"]) }),
              let custom = try? JSONDecoder().decode(Custom.self, from: Data(source.utf8)), custom.version == 2,
              custom.material.map(materials.contains) ?? true,
              custom.color.map({ $0.wholeMatch(of: /#[a-fA-F0-9]{6}/) != nil }) ?? true,
              let bodyColor = bodyColor(custom.palette) else { return nil }
        return Self(custom, material: custom.material ?? defaultMaterial, color: custom.color ?? bodyColor)
    }

    private static let defaultMaterial = "soft"

    /// The color of a v2 definition without a render override, or nil if its palette has a malformed one.
    private static func bodyColor(_ palette: [String: String]?) -> String? {
        guard let color = palette?["body"] else { return "#8e8e93" }
        guard color.wholeMatch(of: /#([a-fA-F0-9]{3}|[a-fA-F0-9]{6})/) != nil else { return nil }
        return color.count == 7 ? color.lowercased() : "#" + color.lowercased().dropFirst().map { "\($0)\($0)" }.joined()
    }

    func proposalJSON() throws -> String {
        guard let body, let eyes else { throw CommandError.invalidRequest("Missing custom avatar geometry") }
        // Leave out what a v2 definition implies, so one at the size limit still fits when applied.
        let implied = version != nil
        let value = Custom(version: version, id: id, name: name, body: body, eyes: eyes, palette: palette,
                           features: features, mouth: mouth,
                           material: implied && material == Self.defaultMaterial ? nil : material,
                           color: implied && color == Self.bodyColor(palette) ? nil : color)
        let encoder = JSONEncoder()
        encoder.outputFormatting = .withoutEscapingSlashes
        return String(decoding: try encoder.encode(value), as: UTF8.self)
    }
}
