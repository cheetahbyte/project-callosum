import AppKit
import CallosumKit
import Observation
import SwiftUI

public enum MenuBarItem {
    static let shownKey = "showsMenuBarItem"
    static let assistantKey = "menuBarAssistant"
    static let startsHereKey = "startsInMenuBar"

    public static var isShown: Bool { UserDefaults.standard.object(forKey: shownKey) as? Bool ?? true }
    /// Whether to launch without the main window. Never without the item, which would leave no way in.
    public static var startsHere: Bool { isShown && UserDefaults.standard.bool(forKey: startsHereKey) }
    static var chosenAssistant: String { UserDefaults.standard.string(forKey: assistantKey) ?? "" }
}

/// Where the panel is and whether it is out. The controller drives it; the view animates.
@MainActor @Observable
final class MenuBarPresentation {
    fileprivate(set) var isOpen = false
    /// True until the closing animation ends.
    fileprivate(set) var isVisible = false
    /// The icon's center and the card's top, from the panel window's top-left corner.
    fileprivate(set) var icon = CGPoint(x: MenuBarPanel.windowWidth / 2, y: 15)
    fileprivate(set) var cardTop: CGFloat = 34
}

/// The menu bar item and its panel. `MenuBarExtra` can neither center its window
/// under the icon nor animate it closing.
@MainActor
public final class MenuBarController: NSObject, NSWindowDelegate {
    private let model: AppModel
    private let presentation = MenuBarPresentation()
    private var item: NSStatusItem?
    private var panel: MenuBarWindow?
    private var clicks: Any?
    private var icon: IconState?

    private struct IconState: Equatable {
        let assistant: Assistant?
        let unread: Int
        let open: Bool
    }

    public init(model: AppModel) {
        self.model = model
        super.init()
        NotificationCenter.default.addObserver(self, selector: #selector(settingsChanged),
                                               name: UserDefaults.didChangeNotification, object: nil)
        refresh()
        // Otherwise the main window loads them.
        if MenuBarItem.startsHere { model.reloadAssistantChats() }
        Task { [weak self, model] in
            let changes = Observations {
                let assistants = model.assistants.assistants.value ?? []
                return (assistants, assistants.map { model.unreadReplies(for: $0.id) })
            }
            for await _ in changes { self?.refresh() }
        }
    }

    // Posted on whichever thread changed a default.
    @objc nonisolated private func settingsChanged() { Task { @MainActor in refresh() } }

    private func refresh() {
        guard MenuBarItem.isShown else {
            if let item { NSStatusBar.system.removeStatusItem(item) }
            (item, icon) = (nil, nil)
            close()
            return
        }
        if item == nil {
            let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
            item.autosaveName = "assistant"
            item.button?.target = self
            item.button?.action = #selector(toggle)
            item.button?.sendAction(on: [.leftMouseDown, .rightMouseDown])
            self.item = item
        }
        let scheme = UserDefaults.standard.string(forKey: "workspaceAppearance")
            .flatMap(WorkspaceAppearance.init(rawValue:)) ?? .initial
        let appearance = scheme.scheme.flatMap { NSAppearance(named: $0 == .dark ? .darkAqua : .aqua) }
        if panel?.appearance != appearance { panel?.appearance = appearance }
        refreshIcon()
    }

    private func refreshIcon() {
        guard let button = item?.button else { return }
        let assistant = model.menuBarAssistant(MenuBarItem.chosenAssistant)
        let state = IconState(assistant: assistant, unread: assistant.map { model.unreadReplies(for: $0.id) } ?? 0,
                              open: presentation.isOpen)
        guard state != icon else { return }
        if icon?.open != state.open, icon != nil {
            button.wantsLayer = true
            let fade = CATransition()
            fade.duration = 0.18
            button.layer?.add(fade, forKey: "icon")
        }
        icon = state
        // The system's highlight doesn't outlast the click.
        button.layer?.cornerRadius = button.bounds.height / 2
        button.layer?.backgroundColor = state.open ? NSColor.white.withAlphaComponent(0.2).cgColor : nil
        let silhouette = AvatarSilhouette(assistant?.avatar).menuBarImage(unread: state.unread)
        if state.open {
            // Same size as the icon, so the item and its neighbors stay put.
            let chevron = NSImage(systemSymbolName: "chevron.up", accessibilityDescription: nil)?
                .withSymbolConfiguration(.init(pointSize: 11, weight: .bold))
            let image = NSImage(size: silhouette.size, flipped: false) { rect in
                guard let chevron else { return false }
                let size = chevron.size
                chevron.draw(in: CGRect(x: rect.midX - size.width / 2, y: rect.midY - size.height / 2,
                                        width: size.width, height: size.height))
                return true
            }
            image.isTemplate = true
            button.image = image
        } else {
            button.image = silhouette
        }
        button.setAccessibilityLabel(assistant.map { "Message \($0.name)" } ?? "Callosum")
        button.setAccessibilityValue(state.unread == 0 ? "" : "\(state.unread) unread")
    }

    @objc private func toggle() {
        if let event = NSApp.currentEvent, event.type == .rightMouseDown || event.modifierFlags.contains(.control) {
            showMenu()
            return
        }
        if presentation.isOpen { close() } else { open() }
    }

    /// Without the main window there is no Dock icon or app menu to do these from.
    private func showMenu() {
        close()
        guard let button = item?.button else { return }
        let menu = NSMenu()
        menu.autoenablesItems = false
        menu.addItem(ActionMenuItem("Open Callosum") { [weak self] in self?.showMainWindow() })
        menu.addItem(ActionMenuItem("Settings…") { [weak self] in
            self?.showMainWindow()
            self?.model.settingsPage = .general
        })
        menu.addItem(.separator())
        menu.addItem(ActionMenuItem("Quit Callosum") { NSApp.terminate(nil) })
        menu.popUp(positioning: nil, at: NSPoint(x: 0, y: button.isFlipped ? button.bounds.maxY + 6 : -6), in: button)
    }

    private func showMainWindow() {
        // Launched into the menu bar, the app has no Dock icon until it has a window.
        NSApp.setActivationPolicy(.regular)
        model.openMainWindow?()
        NSApp.activate()
    }

    /// Pressing the icon also counts as a click outside the panel and takes its
    /// focus. Closing for that would make `toggle` open it again.
    private var isPressingIcon: Bool {
        guard NSEvent.pressedMouseButtons & 1 != 0, let frame = item?.button?.window?.frame else { return false }
        return frame.insetBy(dx: 0, dy: -4).contains(NSEvent.mouseLocation)
    }

    /// The open panel for attachments takes focus and clicks, and returns to the chat.
    private var isChoosingFiles: Bool { NSApp.windows.contains { $0 is NSOpenPanel && $0.isVisible } }

    private func dismiss() { if !isPressingIcon && !isChoosingFiles { close() } }

    private func open() {
        guard let button = item?.button, let bar = button.window, let screen = bar.screen else { return }
        let panel = panel ?? makePanel()
        self.panel = panel
        refresh()

        let icon = bar.convertToScreen(button.convert(button.bounds, to: nil))
        let half = MenuBarPanel.cardWidth / 2 + 8
        let center = min(max(icon.midX, screen.frame.minX + half), screen.frame.maxX - half)
        let size = NSSize(width: MenuBarPanel.windowWidth, height: min(MenuBarPanel.windowHeight, screen.frame.height))
        panel.setFrame(NSRect(x: center - size.width / 2, y: screen.frame.maxY - size.height,
                              width: size.width, height: size.height), display: true)
        presentation.icon = CGPoint(x: icon.midX - panel.frame.minX, y: screen.frame.maxY - icon.midY)
        presentation.cardTop = screen.frame.maxY - bar.frame.minY + 4
        presentation.isVisible = true
        panel.makeKeyAndOrderFront(nil)
        clicks = clicks ?? NSEvent.addGlobalMonitorForEvents(matching: [.leftMouseDown, .rightMouseDown]) { [weak self] _ in
            MainActor.assumeIsolated { self?.dismiss() }
        }
        // Lay out the closed state first, so that there is something to animate from.
        DispatchQueue.main.async { [self] in
            withAnimation(.smooth(duration: 0.3)) { presentation.isOpen = true }
            refreshIcon()
        }
    }

    private func close() {
        guard presentation.isOpen else { return }
        if let clicks { NSEvent.removeMonitor(clicks) }
        clicks = nil
        withAnimation(.easeOut(duration: 0.22), completionCriteria: .logicallyComplete) {
            presentation.isOpen = false
        } completion: { [self] in
            guard !presentation.isOpen else { return } // reopened meanwhile
            presentation.isVisible = false
            panel?.orderOut(nil)
        }
        refreshIcon()
    }

    private func makePanel() -> MenuBarWindow {
        let panel = MenuBarWindow(contentRect: .zero, styleMask: [.borderless, .nonactivatingPanel],
                                  backing: .buffered, defer: false)
        panel.isOpaque = false
        panel.backgroundColor = .clear
        panel.hasShadow = false // The card draws its own, which scales with it.
        panel.level = .popUpMenu
        panel.collectionBehavior = [.canJoinAllSpaces, .fullScreenAuxiliary, .transient]
        panel.isReleasedWhenClosed = false
        panel.hidesOnDeactivate = false
        panel.animationBehavior = .none
        panel.delegate = self
        panel.onCancel = { [weak self] in self?.close() }
        panel.isInMenuBar = { [presentation] in $0 < presentation.cardTop }
        let view = NSHostingView(rootView: MenuBarPanel(model: model, presentation: presentation) { [weak self] in
            self?.close()
            self?.showMainWindow()
        })
        view.sizingOptions = []
        view.safeAreaRegions = []
        panel.contentView = view
        return panel
    }

    public func windowDidResignKey(_ notification: Notification) {
        dismiss()
    }
}

private final class MenuBarWindow: NSPanel {
    var onCancel: (() -> Void)?
    /// Takes a distance from the top of the window.
    var isInMenuBar: ((CGFloat) -> Bool)?

    // Clicks normally pass through the clear area over the icon. If one lands here, it means the same.
    override func sendEvent(_ event: NSEvent) {
        if event.type == .leftMouseDown, isInMenuBar?(frame.height - event.locationInWindow.y) == true {
            onCancel?()
        } else {
            super.sendEvent(event)
        }
    }

    override var canBecomeKey: Bool { true }
    override func cancelOperation(_ sender: Any?) { onCancel?() }
    // The avatar comes out of the menu bar, so the window covers it.
    override func constrainFrameRect(_ frameRect: NSRect, to screen: NSScreen?) -> NSRect { frameRect }
}
