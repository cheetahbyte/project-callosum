import CallosumKit
import SwiftUI

/// A small neutral capsule for a state or outcome.
struct Badge: View {
    let text: String

    var body: some View {
        Text(text)
            .font(.caption.weight(.medium))
            .foregroundStyle(.secondary)
            .padding(.horizontal, 6)
            .padding(.vertical, 1)
            .background(.quaternary, in: Capsule())
    }
}

/// Marks an operation that may or may not have taken effect: neither a
/// failure nor a success.
struct EffectUnknownBadge: View {
    var body: some View {
        Label("effect unknown", systemImage: "questionmark.diamond")
            .font(.caption.weight(.medium))
            .foregroundStyle(.purple)
            .help("The operation may or may not have taken effect. Verify before retrying.")
    }
}

/// A failure with its bounded message, selectable and scrollable.
struct FailureView: View {
    let title: String
    var systemImage = "exclamationmark.triangle"
    let message: String
    var retry: (() -> Void)?

    var body: some View {
        ContentUnavailableView {
            Label(title, systemImage: systemImage)
        } description: {
            ScrollView {
                Text(message)
                    .font(.callout.monospaced())
                    .textSelection(.enabled)
                    .frame(maxWidth: .infinity, alignment: .leading)
            }
            .frame(maxHeight: 160)
        } actions: {
            if let retry { Button("Try Again", action: retry) }
        }
    }
}

struct CallosumMissingView: View {
    var body: some View {
        ContentUnavailableView {
            Label("callosum Not Found", systemImage: "terminal")
        } description: {
            Text("Set its path in Settings, set CALLOSUM_BIN in the environment the app starts from, or put it on PATH. An app opened from the Finder sees only a minimal PATH.")
        } actions: {
            SettingsLink { Text("Open Settings\u{2026}") }
        }
    }
}

struct LoadingView: View {
    let title: String

    var body: some View {
        ProgressView(title)
            .controlSize(.small)
            .frame(maxWidth: .infinity, maxHeight: .infinity)
    }
}

/// A section heading for detail panes.
struct SectionHeader: View {
    let title: String
    var count: Int?

    var body: some View {
        HStack(alignment: .firstTextBaseline, spacing: 6) {
            Text(title).font(.headline)
            if let count {
                Text(count.formatted()).font(.subheadline).foregroundStyle(.secondary).monospacedDigit()
            }
        }
        .padding(.top, 8)
    }
}

extension Checkout {
    var shortHead: String? { head.map { String($0.prefix(7)) } }
    var name: String { (path as NSString).lastPathComponent }
}

func shortHash(_ text: String) -> String { String(text.prefix(7)) }
