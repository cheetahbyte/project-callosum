import AppKit
import CallosumDesktopUI
import CallosumKit
import SwiftUI

@main
struct CallosumDesktopApp: App {
    @NSApplicationDelegateAdaptor(AppDelegate.self) private var delegate
    @State private var model: AppModel

    init() {
        let model = AppModel(hostCredentials: KeychainHostCredentials())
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
    private var notifier: WorkNotifier?

    func applicationDidFinishLaunching(_ notification: Notification) {
        // `swift run` starts a bare executable, not a bundled app: make it a
        // regular app so the window appears in front and takes keyboard focus.
        // Started into the menu bar, it stays out of the Dock and the way until its window opens.
        NSApplication.shared.setActivationPolicy(MenuBarItem.startsHere ? .accessory : .regular)
        if !MenuBarItem.startsHere { NSApplication.shared.activate() }
        // Warm the same home-directory host used by local assistant chats.
        // A send also checks readiness, including after a failed warm-up.
        if let executable = model?.callosum {
            Task {
                _ = try? await ProcessRunner.run(executable, arguments: ["runtime", "ensure"],
                                                 in: FileManager.default.homeDirectoryForCurrentUser)
            }
        }
        menuBar = model.map(MenuBarController.init)
        notifier = model.flatMap(WorkNotifier.init)
    }

    func applicationShouldTerminateAfterLastWindowClosed(_ sender: NSApplication) -> Bool {
        !MenuBarItem.isShown
    }

    // Not in a view: the window may already be closed.
    func applicationWillTerminate(_ notification: Notification) { model?.prepareToQuit() }
}
