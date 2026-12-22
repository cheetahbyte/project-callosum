import AppKit
import CallosumDesktopUI
import SwiftUI

@main
struct CallosumDesktopApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @State private var model: AppModel

    init() {
        let model = AppModel()
        _model = State(initialValue: model)
        delegate.model = model
    }

    var body: some Scene {
        CallosumScenes(model: model)
    }
}

@MainActor
final class AppDelegate: NSObject, NSApplicationDelegate {
    var model: AppModel?
    private var menuBar: MenuBarController?

    func applicationDidFinishLaunching(_ notification: Notification) {
        // `swift run` starts a bare executable, not a bundled app: make it a
        // regular app so the window appears in front and takes keyboard focus.
        NSApplication.shared.setActivationPolicy(.regular)
        NSApplication.shared.activate()
        menuBar = model.map(MenuBarController.init)
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
        !MenuBarItem.isShown
    }

    // Not in a view: the window may already be closed.
    func applicationWillTerminate(_ notification: Notification) { model?.prepareToQuit() }
}
