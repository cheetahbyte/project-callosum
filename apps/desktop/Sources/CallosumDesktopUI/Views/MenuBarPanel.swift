import AppKit
import CallosumKit
import SwiftUI

/// Tells a chat whether it is on screen in the active window, so its replies count as read.
struct MarksRepliesRead: ViewModifier {
    let chat: StandaloneAssistantChat
    let viewer: StandaloneAssistantChat.Viewer
    @Environment(\.appearsActive) private var active

    func body(content: Content) -> some View {
        content
            .onChange(of: active, initial: true) { chat.setViewed(active, by: viewer) }
            .onDisappear { chat.setViewed(false, by: viewer) }
    }
}

/// The assistant's chat in a small panel. It is the main window's chat. The card grows
/// out of the menu bar icon and the avatar drops from it; closing runs the other way.
struct MenuBarPanel: View {
    static let cardWidth: CGFloat = 340
    /// Room around the card for its shadow, and above it for the menu bar.
    static let windowWidth: CGFloat = cardWidth + 80
    static let windowHeight: CGFloat = 660
    fileprivate static let avatarSize: CGFloat = 48
    fileprivate static let avatarTop: CGFloat = 10

    let model: AppModel
    let presentation: MenuBarPresentation
    let openMainWindow: () -> Void
    @AppStorage(MenuBarItem.assistantKey) private var chosen = ""
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @State private var chat: StandaloneAssistantChat?

    private struct Route: Equatable {
        let target: AppModel.MenuBarTarget?
        let executable: URL?
    }

    var body: some View {
        let target = model.menuBarTarget(chosen)
        let open = presentation.isOpen
        let inset = (Self.windowWidth - Self.cardWidth) / 2
        let shape = RoundedRectangle(cornerRadius: 28)
        // With Reduce Motion the panel only fades.
        let small = !open && !reduceMotion
        ZStack(alignment: .topLeading) {
            card(target)
                .frame(width: Self.cardWidth)
                // Glass alone takes on whatever is behind it, which can make text unreadable.
                .background(Color(nsColor: .windowBackgroundColor).opacity(0.9), in: shape)
                .clipShape(shape)
                .glassEffect(.regular, in: shape)
                .shadow(color: .black.opacity(0.22), radius: 16, y: 8)
                .scaleEffect(small ? 0.12 : 1, anchor: UnitPoint(x: (presentation.icon.x - inset) / Self.cardWidth, y: 0))
                .opacity(open ? 1 : 0)
                .offset(x: inset, y: presentation.cardTop)
            if let chat {
                let rest = CGPoint(x: Self.windowWidth / 2,
                                   y: presentation.cardTop + Self.avatarTop + Self.avatarSize / 2)
                AssistantAvatarView(avatar: chat.assistant.avatar, state: chat.toolbarMascotState)
                    .frame(width: Self.avatarSize, height: Self.avatarSize)
                    .scaleEffect(small ? 18 / Self.avatarSize : 1)
                    // Solid for most of the way; the icon takes over at the end.
                    .animation(open ? .easeOut(duration: 0.08) : .easeIn(duration: 0.18)) { $0.opacity(open ? 1 : 0) }
                    .position(small ? presentation.icon : rest)
                    .allowsHitTesting(false)
            }
        }
        .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: .topLeading)
        // Stops the avatar's drawing loop while nothing shows it, but keeps its last frame.
        .environment(\.scenePhase, presentation.isVisible ? .active : .background)
        .task { if model.assistants.assistants.value == nil { await model.reloadAssistantChats().value } }
        // Not in body: getting a chat creates it on first use.
        .task(id: Route(target: target, executable: model.callosum)) {
            chat = target.flatMap { model.menuBarChat($0) }
        }
    }

    @ViewBuilder private func card(_ target: AppModel.MenuBarTarget?) -> some View {
        if let target, let chat, chat.assistant.id == target.assistant.id, chat.host == target.host {
            MenuBarChat(chat: chat, open: presentation.isOpen) {
                openMainWindow()
                model.openMenuBarChat(target)
            }
            .id(ObjectIdentifier(chat))
        } else {
            VStack(spacing: 10) {
                if chosen.hasPrefix("host:") {
                    Text("Hosted assistant unavailable. Check Personal Hosts in Settings.")
                } else if !model.menuBarTargets.isEmpty {
                    Text("Choose a menu bar assistant in General Settings.")
                } else {
                    switch model.assistants.assistants {
                    case .loading: ProgressView("Loading assistants…").controlSize(.small)
                    case .failed(let reason): Text("Couldn’t load assistants.").help(reason)
                    case .idle, .loaded: Text(model.callosum == nil ? "Callosum was not found." : "No assistant yet.")
                    }
                }
                Button("Open Callosum", action: openMainWindow)
            }
            .foregroundStyle(.secondary)
            .frame(maxWidth: .infinity)
            .padding(20)
        }
    }
}

private struct MenuBarChat: View {
    @Bindable var chat: StandaloneAssistantChat
    let open: Bool
    let openChat: () -> Void
    @FocusState private var focused: Bool
    @State private var contentHeight: CGFloat = 0

    private static let headerHeight: CGFloat = 100
    private static let maximumHeight: CGFloat = 480
    /// The panel is for the current exchange; Open Chat has the rest.
    private static let rowLimit = 30

    var body: some View {
        let rows = chat.transcript
        VStack(spacing: 0) {
            TranscriptScrollView {
                LazyVStack(spacing: 14) {
                    if rows.count > Self.rowLimit {
                        Button("Earlier Messages", action: openChat).buttonStyle(.link).font(.callout)
                    }
                    ForEach(Array(rows.enumerated().suffix(Self.rowLimit)), id: \.offset) { _, row in
                        MenuBarTurn(chat: chat, row: row)
                    }
                    if case .failed(let reason) = chat.turns {
                        HStack {
                            Text("Couldn’t load the chat.").foregroundStyle(.secondary).help(reason)
                            Button("Try Again") { chat.reload() }.buttonStyle(.link)
                        }
                        .font(.callout)
                    }
                }
                .padding(.horizontal, 14)
                .padding(.top, Self.headerHeight)
                .padding(.bottom, 10)
                .onGeometryChange(for: CGFloat.self, of: \.size.height) { contentHeight = $0 }
            }
            .scrollIndicators(.never)
            .frame(height: min(Self.maximumHeight, max(Self.headerHeight, contentHeight)))
            .overlay(alignment: .top) { edgeBlur }
            .overlay(alignment: .top) { header }
            composer
        }
        .onChange(of: open, initial: true) {
            focused = open
            chat.setViewed(open, by: .menuBar)
        }
        .onDisappear { chat.setViewed(false, by: .menuBar) }
        .modifier(AcceptsAttachments(attachments: $chat.attachments, focused: focused && open))
        .task { if chat.turns.value == nil { await chat.reload().value } }
    }

    /// Blurs messages only as they leave at the top; beside the avatar they stay readable.
    private var edgeBlur: some View {
        Rectangle()
            .fill(.ultraThinMaterial)
            .overlay(Color(nsColor: .windowBackgroundColor).opacity(0.4))
            .mask {
                LinearGradient(stops: [
                    .init(color: .black, location: 0),
                    .init(color: .black.opacity(0.7), location: 0.45),
                    .init(color: .clear, location: 1),
                ], startPoint: .top, endPoint: .bottom)
            }
            .frame(height: 64)
            .allowsHitTesting(false)
            .accessibilityHidden(true)
    }

    private var header: some View {
        VStack(spacing: 2) {
            // The avatar is drawn above the card, because it travels to and from the menu bar.
            Color.clear.frame(width: MenuBarPanel.avatarSize, height: MenuBarPanel.avatarSize)
            name
                .opacity(open ? 1 : 0)
                .animation(open ? .easeOut(duration: 0.2).delay(0.1) : .easeOut(duration: 0.1), value: open)
        }
        .frame(maxWidth: .infinity)
        .overlay(alignment: .topTrailing) {
            Button("Open Chat", systemImage: "macwindow", action: openChat)
                .labelStyle(.iconOnly)
                .buttonStyle(.glass)
                .buttonBorderShape(.circle)
                .controlSize(.large)
                .help("Open Chat")
        }
        .padding(.horizontal, 12)
        .padding(.top, MenuBarPanel.avatarTop)
    }

    private var composer: some View {
        VStack(alignment: .leading, spacing: 6) {
            DraftAttachments(attachments: $chat.attachments)
            controls
        }
        .padding(.horizontal, 12)
        .padding(.bottom, 12)
    }

    private var controls: some View {
        HStack(alignment: .bottom, spacing: 8) {
            AttachButton(attachments: $chat.attachments)
            // The panel is too small for the skill picker; a typed /skill still works.
            MessageField(placeholder: "Message \(chat.assistant.name)", draft: $chat.draft, focused: $focused,
                         skills: nil) { chat.send() }
                .modifier(RealignsTextAtFullSize())
            if let reply = chat.reply, reply.isRunning {
                ComposerStopButton(stopping: reply.stopRequested) { chat.stop() }
            } else {
                SendMessageButton(canSend: chat.canSend) { chat.send() }
            }
        }
    }

    private var name: some View {
        Text(chat.assistant.name)
            .font(.callout.weight(.semibold))
            .padding(.horizontal, 12)
            .padding(.vertical, 5)
            // Messages pass behind it, and glass alone lets their text through.
            .background(Color(nsColor: .windowBackgroundColor).opacity(0.75), in: .capsule)
            .glassEffect(.regular, in: .capsule)
            .accessibilityAddTraits(.isHeader)
    }
}

/// One exchange as message bubbles.
private struct MenuBarTurn: View {
    let chat: StandaloneAssistantChat
    let row: TranscriptRow

    private var message: String? { row.saved.map(\.userMessage) ?? row.local?.text }

    private var answer: String {
        if let local = row.local, local.isRunning || row.saved?.answer.isEmpty != false {
            return TranscriptAnswer(local.answer, ends: local.work.commentaryEnds, tools: [], elapsedMS: nil).final
        }
        return TranscriptAnswer(saved: row.saved).final
    }

    /// What is worth saying below the messages.
    private var note: String? {
        if let local = row.local {
            if local.isRunning { return answer.isEmpty ? chat.replyActivity?.rawValue : nil }
            if let status = local.exitStatus, status != 0 { return status == 130 ? "Stopped" : "The reply failed" }
            return local.launchError == nil ? nil : "The reply failed"
        }
        return switch row.saved?.outcome {
        case "failed": "The reply failed"
        case "cancelled": "Stopped"
        default: nil
        }
    }

    var body: some View {
        let source = row.saved?.runID ?? row.local?.runID
        VStack(alignment: .leading, spacing: 8) {
            SentAttachments(files: SentAttachment.of(saved: row.saved, sending: row.local?.attachments ?? [], hosted: chat.hostedFiles))
            if let message, !message.isEmpty {
                Text(message)
                    .font(.system(size: 15))
                    .textSelection(.enabled)
                    .foregroundStyle(.white)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 9)
                    .background(BubbleTint(hex: chat.assistant.avatar?.color).color, in: .rect(cornerRadius: 18))
                    .frame(maxWidth: .infinity, alignment: .trailing)
                    .padding(.leading, 40)
                    .accessibilityLabel("You: \(message)")
            }
            if !answer.isEmpty {
                AssistantMarkdown(answer)
                    .foregroundStyle(Color.primary)
                    .padding(.horizontal, 14)
                    .padding(.vertical, 10)
                    .background(.quaternary.opacity(0.6), in: .rect(cornerRadius: 18))
                    .frame(maxWidth: .infinity, alignment: .leading)
                    .padding(.trailing, 20)
            }
            if let note {
                Text(note).help(row.local == nil ? "" : chat.failureDetail ?? "")
            }
            ForEach(source.map { chat.work(for: $0) } ?? [], id: \.runID) { work in
                HStack(spacing: 6) {
                    if work.isRunning { ProgressView().controlSize(.mini) }
                    Text(work.isRunning ? "Working in \(work.project)…"
                         : "Work in \(work.project) \(work.outcome?.rawValue ?? "ended")")
                }
            }
        }
        .font(.callout)
        .foregroundStyle(.secondary)
    }
}

/// The fill of the user's bubbles: the avatar's color, darkened as far as white text needs.
struct BubbleTint {
    static let minimumContrast = 3.5
    let color: Color

    init(hex: String?) {
        guard let hex, let rgb = Self.fill(hex: hex) else {
            color = .accentColor
            return
        }
        color = Color(.sRGB, red: rgb[0], green: rgb[1], blue: rgb[2])
    }

    static func fill(hex: String) -> [Double]? {
        guard hex.count == 7, hex.first == "#", let value = UInt32(hex.dropFirst(), radix: 16) else { return nil }
        var rgb = [16, 8, 0].map { Double(value >> $0 & 0xFF) / 255 }
        // Scaling every channel keeps the hue.
        while whiteContrast(rgb) < minimumContrast { rgb = rgb.map { $0 * 0.98 } }
        return rgb
    }

    /// WCAG contrast of white text on the color.
    static func whiteContrast(_ rgb: [Double]) -> Double {
        let linear = rgb.map { $0 <= 0.04045 ? $0 / 12.92 : pow(($0 + 0.055) / 1.055, 2.4) }
        return 1.05 / (0.2126 * linear[0] + 0.7152 * linear[1] + 0.0722 * linear[2] + 0.05)
    }
}
