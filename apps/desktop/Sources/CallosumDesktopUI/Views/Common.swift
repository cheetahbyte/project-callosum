import AppKit
import CallosumKit
import SwiftUI

/// Copies the displayed image or original text, with brief, non-animated confirmation.
struct TranscriptCopyButton: View {
    let title: String
    let text: String
    var image: CGImage? = nil
    @State private var copied: UUID?

    func copy(to board: NSPasteboard) -> Bool {
        if let image {
            guard let png = NSBitmapImageRep(cgImage: image).representation(using: .png, properties: [:]) else {
                return false
            }
            board.clearContents()
            return board.setData(png, forType: .png)
        }
        board.clearContents()
        return board.setString(text, forType: .string)
    }

    var body: some View {
        Button {
            copied = copy(to: .general) ? UUID() : nil
        } label: {
            Label(copied == nil ? title : "Copied", systemImage: copied == nil ? "doc.on.doc" : "checkmark")
                .labelStyle(.iconOnly)
                .frame(width: 28, height: 28)
                .contentShape(Rectangle())
        }
        .buttonStyle(.borderless)
        .help(copied == nil ? title : "Copied")
        .disabled(text.isEmpty)
        .task(id: copied) {
            guard copied != nil else { return }
            do { try await Task.sleep(for: .seconds(1.5)) } catch { return }
            copied = nil
        }
        .onChange(of: text) { copied = nil }
        .onChange(of: title) { copied = nil }
    }
}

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
    let model: AppModel

    var body: some View {
        ContentUnavailableView {
            Label("callosum Not Found", systemImage: "terminal")
        } description: {
            Text("Set its path in Settings, set CALLOSUM_BIN in the environment the app starts from, or put it on PATH. An app opened from the Finder sees only a minimal PATH.")
        } actions: {
            Button("Open Settings") { model.settingsPage = .general }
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

/// The hairline box that code, diffs and record facts share.
struct DetailBox: ViewModifier {
    func body(content: Content) -> some View {
        let shape = RoundedRectangle(cornerRadius: 10, style: .continuous)
        content
            .background(Color.primary.opacity(0.03), in: shape)
            .clipShape(shape)
            .overlay { shape.strokeBorder(.separator.opacity(0.6)).allowsHitTesting(false) }
    }
}
