import AppKit
import CallosumKit
import ImageIO
import QuickLook
import SwiftUI
import UniformTypeIdentifiers

/// Files waiting to be sent with a draft, added by choosing, pasting or dropping.
@MainActor
enum AttachmentSource {
    static let limit = 10

    /// An open panel rather than `fileImporter`, which would close the menu bar panel.
    static func choose() async -> [URL] {
        let panel = NSOpenPanel()
        panel.allowsMultipleSelection = true
        panel.canChooseDirectories = false
        panel.prompt = "Attach"
        NSApp.activate()
        return await panel.begin() == .OK ? panel.urls : []
    }

    /// Files, or an image without text, from a pasteboard. Empty means the
    /// pasteboard holds something to paste as text.
    static func files(on board: NSPasteboard) -> [URL] {
        let options: [NSPasteboard.ReadingOptionKey: Any] = [.urlReadingFileURLsOnly: true]
        if let urls = board.readObjects(forClasses: [NSURL.self], options: options) as? [URL], !urls.isEmpty { return urls }
        guard board.string(forType: .string) == nil, let image = pngData(on: board) else { return [] }
        let directory = FileManager.default.temporaryDirectory.appendingPathComponent("callosum-paste-\(UUID().uuidString)")
        let file = directory.appendingPathComponent("Pasted image.png")
        do {
            try FileManager.default.createDirectory(at: directory, withIntermediateDirectories: true,
                                                    attributes: [.posixPermissions: 0o700])
            try image.write(to: file)
            return [file]
        } catch {
            return []
        }
    }

    private static func pngData(on board: NSPasteboard) -> Data? {
        if let png = board.data(forType: .png) { return png }
        guard let tiff = board.data(forType: .tiff) else { return nil }
        return NSBitmapImageRep(data: tiff)?.representation(using: .png, properties: [:])
    }

    /// Appends regular files not attached yet, up to the runtime's limit.
    static func add(_ urls: [URL], to attachments: inout [URL]) {
        for url in urls where attachments.count < limit && !attachments.contains(url) {
            guard (try? url.resourceValues(forKeys: [.isRegularFileKey]))?.isRegularFile == true else { continue }
            attachments.append(url)
        }
    }
}

struct AttachButton: View {
    @Binding var attachments: [URL]

    var body: some View {
        Button {
            Task { AttachmentSource.add(await AttachmentSource.choose(), to: &attachments) }
        } label: {
            Image(systemName: "paperclip").font(.body.weight(.medium)).frame(width: 24, height: 24)
        }
        .buttonStyle(.glass)
        .buttonBorderShape(.circle)
        .controlSize(.large)
        .disabled(attachments.count >= AttachmentSource.limit)
        .accessibilityLabel("Attach Files")
        .help("Attach files or images. You can also paste or drop them.")
    }
}

/// The draft's files above the message field.
struct DraftAttachments: View {
    @Binding var attachments: [URL]

    var body: some View {
        if !attachments.isEmpty {
            ScrollView(.horizontal) {
                HStack(spacing: 8) {
                    ForEach(attachments, id: \.self) { url in
                        AttachmentTile(file: SentAttachment(name: url.lastPathComponent, url: url), height: 52)
                            .overlay(alignment: .topTrailing) {
                                Button { attachments.removeAll { $0 == url } } label: {
                                    Image(systemName: "xmark.circle.fill")
                                        .symbolRenderingMode(.palette)
                                        .foregroundStyle(.white, .black.opacity(0.65))
                                }
                                .buttonStyle(.plain)
                                .padding(3)
                                .accessibilityLabel("Remove \(url.lastPathComponent)")
                                .help("Remove")
                            }
                    }
                }
                .padding(.vertical, 2)
            }
            .scrollIndicators(.never)
            .scrollBounceBehavior(.basedOnSize)
            .fixedSize(horizontal: false, vertical: true)
        }
    }
}

/// The files of a sent message.
struct SentAttachments: View {
    let files: [SentAttachment]

    var body: some View {
        if !files.isEmpty {
            VStack(alignment: .trailing, spacing: 6) {
                ForEach(files) { AttachmentTile(file: $0, height: 140) }
            }
            .frame(maxWidth: .infinity, alignment: .trailing)
        }
    }
}

struct SentAttachment: Identifiable, Equatable {
    let name: String
    /// On this Mac. A host's file is there only once fetched; see `local()`.
    let url: URL
    var hosted: HostedFiles.Reference?
    var id: URL { url }

    /// The file on this Mac, fetched from its host first if needed.
    @MainActor func local() async throws -> URL {
        if let hosted { try await hosted.store.fetch(hosted, to: url) }
        return url
    }

    /// Callosum's own copies once saved, else the files being sent. With
    /// `hosted`, a host keeps the saved ones.
    @MainActor
    static func of(saved: Turn?, sending: [URL] = [], hosted: HostedFiles? = nil) -> [Self] {
        if let saved, let hosted {
            return (saved.attachments ?? []).enumerated().map { index, file in
                Self(name: file.name, url: hosted.destination(runID: saved.runID, index: index, name: file.name),
                     hosted: .init(store: hosted, runID: saved.runID, index: index, size: file.size, isImage: file.image == true))
            }
        }
        if let saved {
            return (saved.attachments ?? []).compactMap { file in
                file.path.map { Self(name: file.name, url: URL(fileURLWithPath: $0)) }
            }
        }
        return sending.map { Self(name: $0.lastPathComponent, url: $0) }
    }
}

/// An image as itself, any other file as its icon and name. Clicking previews it.
private struct AttachmentTile: View {
    let file: SentAttachment
    let height: CGFloat
    @State private var image: CGImage?
    @State private var opening = false
    @State private var failure: String?
    @State private var preview: URL?
    @Environment(\.displayScale) private var scale

    private var name: String { file.name }

    var body: some View {
        Button(action: open) {
            if let image {
                Image(decorative: image, scale: scale)
                    .resizable()
                    .scaledToFill()
                    // The picture's own shape, cropped only when it is very wide or narrow.
                    .frame(width: min(height * 2, max(height / 2, height * CGFloat(image.width) / CGFloat(image.height))),
                           height: height)
                    .clipShape(.rect(cornerRadius: 10))
                    .overlay { RoundedRectangle(cornerRadius: 10).strokeBorder(.separator) }
            } else {
                HStack(spacing: 8) {
                    Image(nsImage: NSWorkspace.shared.icon(for: UTType(filenameExtension: file.url.pathExtension) ?? .data))
                        .resizable()
                        .frame(width: 28, height: 28)
                    // Only a long name needs a limit; a frame would pad a short one.
                    Text(name)
                        .font(.callout)
                        .foregroundStyle(Color.primary)
                        .lineLimit(1)
                        .truncationMode(.middle)
                        .frame(width: name.count > 24 ? 170 : nil)
                    if opening {
                        ProgressView().controlSize(.mini)
                    } else if failure != nil {
                        Image(systemName: "exclamationmark.triangle").foregroundStyle(.secondary)
                    }
                }
                .padding(.leading, 10)
                .padding(.trailing, 20)
                .frame(height: 52)
                .background(.quaternary, in: .rect(cornerRadius: 10))
            }
        }
        .buttonStyle(.plain)
        .accessibilityLabel("Attachment \(name)")
        .accessibilityValue(failure ?? "")
        .help(failure.map { "Couldn’t load \(name). Click to try again. \($0)" } ?? name)
        .quickLookPreview($preview)
        .task(id: file.id) {
            // Of a host's files only images are fetched to be shown, once their tile appears.
            guard file.hosted?.isImage != false else { return }
            await load()
        }
    }

    private func open() {
        guard !opening else { return }
        Task {
            opening = true
            if let url = await load() { preview = url }
            opening = false
        }
    }

    @discardableResult
    private func load() async -> URL? {
        do {
            let url = try await file.local()
            failure = nil
            if image == nil { image = await Self.thumbnail(url, pixels: height * 2 * scale) }
            return url
        } catch {
            failure = error.localizedDescription
            return nil
        }
    }

    private nonisolated static func thumbnail(_ url: URL, pixels: CGFloat) async -> CGImage? {
        guard let source = CGImageSourceCreateWithURL(url as CFURL, nil) else { return nil }
        return CGImageSourceCreateThumbnailAtIndex(source, 0, [
            kCGImageSourceCreateThumbnailFromImageAlways: true, kCGImageSourceCreateThumbnailWithTransform: true,
            kCGImageSourceThumbnailMaxPixelSize: pixels,
        ] as CFDictionary)
    }
}

/// Accepts files dropped anywhere on a chat, and pasted while its field is focused.
struct AcceptsAttachments: ViewModifier {
    @Binding var attachments: [URL]
    let focused: Bool
    var enabled = true
    @State private var targeted = false
    @State private var monitor: Any?

    func body(content: Content) -> some View {
        content
            .dropDestination(for: URL.self) { urls, _ in
                let files = urls.filter(\.isFileURL)
                guard enabled, !files.isEmpty else { return false }
                AttachmentSource.add(files, to: &attachments)
                return true
            } isTargeted: { targeted = $0 && enabled }
            .overlay {
                if targeted {
                    RoundedRectangle(cornerRadius: 14)
                        .strokeBorder(Color.accentColor, style: StrokeStyle(lineWidth: 2, dash: [6]))
                        .padding(6)
                        .allowsHitTesting(false)
                }
            }
            .onChange(of: focused && enabled, initial: true) { _, watch in setMonitor(watch) }
            .onDisappear { setMonitor(false) }
    }

    /// A text field takes Command-V for itself and ignores files and images.
    private func setMonitor(_ on: Bool) {
        if let monitor { NSEvent.removeMonitor(monitor) }
        monitor = !on ? nil : NSEvent.addLocalMonitorForEvents(matching: .keyDown) { event in
            guard event.modifierFlags.intersection([.command, .shift, .option, .control]) == .command,
                  event.charactersIgnoringModifiers == "v" else { return event }
            let files = MainActor.assumeIsolated { AttachmentSource.files(on: .general) }
            guard !files.isEmpty else { return event }
            MainActor.assumeIsolated { AttachmentSource.add(files, to: &attachments) }
            return nil
        }
    }
}
