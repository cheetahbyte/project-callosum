import BotMascot
import CallosumKit
import SwiftUI

extension AssistantAvatar {
    // The art's ID is metadata for the renderer, never the chat target.
    private struct Definition: Encodable {
        let version: Int
        let id, name: String?
        let body: Body
        let eyes: Eyes
        var palette: [String: String]?
        var features: [Feature]?
        var mouth: Mouth?

        /// Sorted, so the same look always is the same drawing request.
        var json: String? {
            let encoder = JSONEncoder()
            encoder.outputFormatting = .sortedKeys
            return (try? encoder.encode(self)).map { String(decoding: $0, as: UTF8.self) }
        }
    }

    /// A preset's ID, or unversioned geometry as the version 1 definition the renderer takes in its place.
    var mascotShape: String {
        guard shape == "custom", let body, let eyes else { return shape }
        return Definition(version: 1, id: "custom", name: name ?? "Custom", body: body, eyes: eyes).json ?? "chat"
    }

    /// The art of a Bot Mascot v2 look, without the material and color it is drawn in.
    var mascotDefinition: String? {
        guard let version, let body, let eyes else { return nil }
        return Definition(version: version, id: id, name: name, body: body, eyes: eyes,
                          palette: palette, features: features, mouth: mouth).json
    }
}

/// An assistant's bot-mascot avatar. Decorative: callers name the assistant in text.
struct AssistantAvatarView: View {
    let avatar: AssistantAvatar?
    var state: BotState = .idle
    /// A happy idle avatar hops in a loop, so the resting default is neutral.
    var mood: BotMood = .neutral
    var onError: (@MainActor (any Error) -> Void)? = nil

    var body: some View {
        let look = avatar ?? AssistantAvatar(shape: "chat", material: "soft", color: "#8e8e93", chosen: false)
        let material = BotMaterial(rawValue: look.material) ?? .soft
        Group {
            if let definition = look.mascotDefinition {
                BotAvatar(definition: definition, material: material, color: look.color,
                          state: state, mood: mood, onError: onError)
            } else {
                BotAvatar(shape: look.mascotShape, material: material, color: look.color,
                          state: state, mood: mood, onError: onError)
            }
        }
        .accessibilityHidden(true)
    }
}
