import BotMascot
import CallosumKit
import SwiftUI

extension AssistantAvatar {
    // Use fixed identity metadata. A proposal only controls the art, never the chat target.
    private struct Definition: Encodable {
        let version = 1
        let id = "custom"
        let name: String
        let body: Body
        let eyes: Eyes
    }

    var mascotShape: String {
        guard shape == "custom", let body, let eyes else { return shape }
        let value = Definition(name: name ?? "Custom", body: body, eyes: eyes)
        let encoder = JSONEncoder()
        encoder.outputFormatting = .sortedKeys
        guard let data = try? encoder.encode(value) else { return "chat" }
        return String(decoding: data, as: UTF8.self)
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
        BotAvatar(shape: look.mascotShape, material: BotMaterial(rawValue: look.material) ?? .soft,
                  color: look.color, state: state, mood: mood, onError: onError)
            .accessibilityHidden(true)
    }
}
