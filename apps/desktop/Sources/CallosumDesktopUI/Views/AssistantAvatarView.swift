import BotMascot
import CallosumKit
import SwiftUI

/// An assistant's bot-mascot avatar. Decorative: callers name the assistant in text.
struct AssistantAvatarView: View {
    let avatar: AssistantAvatar?
    var state: BotState = .idle
    /// A happy idle avatar hops in a loop, so the resting default is neutral.
    var mood: BotMood = .neutral

    var body: some View {
        let look = avatar ?? AssistantAvatar(shape: "chat", material: "soft", color: "#8e8e93", chosen: false)
        BotAvatar(shape: look.shape, material: BotMaterial(rawValue: look.material) ?? .soft,
                  color: look.color, state: state, mood: mood)
            .accessibilityHidden(true)
    }
}

/// Named colors offered in settings. The runtime accepts any `#rrggbb`.
enum AvatarPalette {
    static let colors: [(name: String, hex: String)] = [
        ("Orange", "#ff6a1a"), ("Blue", "#3b82f6"), ("Green", "#10b981"), ("Purple", "#a855f7"),
        ("Amber", "#f59e0b"), ("Pink", "#ec4899"), ("Teal", "#14b8a6"),
    ]
}
